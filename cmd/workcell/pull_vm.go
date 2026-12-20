// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

//go:build linux || (darwin && arm64 && cgo)

package main

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/omkhar/workcell/v2/internal/guest"
	"github.com/omkhar/workcell/v2/internal/wire"
	"golang.org/x/sys/unix"
)

// stallLimit is how long the host waits for the guest's next frame of a tree (I12).
const stallLimit = time.Minute

// pull is `workcell pull [dir]`: it brings the work tree of the newest session run in the current directory into dir, which is the current directory by default. It exits 0 when the tree is in, 1 with one line on stderr when the tree was refused or could not be read.
func pull(args []string, stderr io.Writer) int {
	if len(args) > 1 || len(args) == 1 && strings.HasPrefix(args[0], "-") {
		fmt.Fprintln(stderr, "usage: workcell pull [dir]\n  writes the work tree of the newest session run here into dir (default: here);\n  what the guest deleted stays, and workcell diff shows it")
		return 2
	}
	code, err := fetch(append(args, ".")[0], write) // dir, or the current directory
	if err != nil {
		fmt.Fprintln(stderr, "workcell pull:", err)
		return 1
	}
	return code
}

// diff is `workcell diff`: one line per difference between the work tree of the newest session run in the current directory and the directory itself. It exits 0 when nothing differs, 1 when something does and 2 when it could not tell, as diff(1) does.
func diff(args []string, stderr io.Writer) int {
	if len(args) != 0 {
		fmt.Fprintln(stderr, "usage: workcell diff\n  lists what the newest session run here changed: A added, M modified, D deleted")
		return 2
	}
	differs := false
	code, err := fetch(".", func(root int, m *manifest, data source) (err error) {
		differs, err = compare(root, m, data, os.Stdout)
		return err
	})
	if err != nil {
		fmt.Fprintln(stderr, "workcell diff:", err)
		return 2
	}
	return cmp.Or(code, map[bool]int{true: 1}[differs]) // a signal's code first
}

// source hands out the next bytes of the files, at most n and at least one, in manifest order.
type source func(n int) ([]byte, error)

// fetch boots the newest session of the current directory, asks its init for the work tree and gives use the directory dest open as root, the judged manifest and the files' bytes. A dest that holds workcell's own directory is refused first (holds), and so is one whose name names another directory after the judgement than the one opened (named, C61). The whole tree must follow, and the Exit after it, or the result is an error. SIGINT and SIGTERM end the VM, as in run, and give a code of 128 plus the signal.
func fetch(dest string, use func(int, *manifest, source) error) (int, error) {
	root, err := unix.Open(dest, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	defer unix.Close(root) // nothing, when the open failed
	if err = cmp.Or(err, holds(dest)); err != nil {
		return 0, err
	} else if within(dest, os.TempDir()) { // the VMM's sockets, of a session running now or of one begun during the pull, would lie under it, for the guest's tree to swap for a link to any host socket of the operator's (I1, I4, I7)
		return 0, fmt.Errorf("%q holds the temp directory %s, where the VMM's sockets lie, which no pull may write over: set TMPDIR elsewhere", dest, os.TempDir())
	}
	a, err := loadArtifacts()
	if err = cmp.Or(named(root, dest), err); err != nil {
		return 0, err
	}
	cwd, err := os.Getwd()
	session, serr := newest(filepath.Join(a.dir, "sessions"), cwd)
	if err = cmp.Or(err, serr); err != nil {
		return 0, err
	}
	lock, err := lockSession(session, unix.LOCK_EX|unix.LOCK_NB) // held for the pull's whole life, as a run holds its own: ls reads the session as running, rm refuses it and stop ends this process; a run that still holds it is refused here, before any boot (C63)
	if err != nil {
		return 0, err
	}
	defer lock.Close()
	image := filepath.Join(session, "workspace.ext4")
	st, err := os.Stat(image)
	if errors.Is(err, fs.ErrNotExist) { // a mount session has no image, its work being in the directory itself (ADR-005), and neither has a start that failed before its copy was made (C83)
		return 0, fmt.Errorf("the newest session run in %q, %s, has no copy to bring back: it ran with --mount, so the agent wrote to the directory itself, or it failed before its copy was made (workcell rm %s drops it)", cwd, filepath.Base(session), filepath.Base(session))
	}
	rec, rerr := os.ReadFile(filepath.Join(session, "inodes")) // how many inodes the export gave the image, before the guest ran
	inodes, perr := strconv.ParseInt(string(rec), 10, 64)
	if err = cmp.Or(err, rerr, perr); err != nil {
		return 0, err
	}
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigs)
	b, code, err := boot(a, defaults(), sigs, session, nil, image, "", nil, nil) // no network: nothing to pull from but the image
	if b == nil {
		return code, err
	}
	defer b.close()
	c := wire.New(b.conn, frameLimit)
	if err := c.WriteFrame(wire.Frame{Type: guest.TypePull}); err != nil {
		return 0, fmt.Errorf("guest channel: %w", err)
	}
	p := &pulled{frames: make(chan framed), sigs: sigs}
	go func() {
		for err := error(nil); err == nil; { // up to the first error, which is the last frame
			var f wire.Frame
			f, err = c.ReadFrame()
			p.frames <- framed{f, err}
		}
	}()
	m, err := p.manifest(st.Size() + inodes*block) // what the image holds: its bytes, and a block for each entry an inode could be
	if err == nil {
		err = use(root, m, p.data)
	}
	if err == nil {
		err = p.end()
	}
	if p.sig != 0 {
		return 128 + int(p.sig), nil
	}
	return 0, err
}

// named is the error for a directory, open as dir (unix.AT_FDCWD for this process's own), that name does not name now. holds and the TMPDIR rule judge the name; a guest that renamed the directory away and put a link under its name in between would have had another directory judged than the one taken (C61).
func named(dir int, name string) error {
	if opened := id(dir, ".", 0); opened == [2]uint64{} || opened != id(unix.AT_FDCWD, name, 0) { // a name gone for the instant is refused with the rest
		return fmt.Errorf("%q no longer names the directory it did a moment ago: it was renamed or replaced", name)
	}
	return nil
}

// newest is the directory of the newest session whose repo file names dir: session directories sort by time.
func newest(sessions, dir string) (string, error) {
	l, err := list(sessions)
	for i := len(l) - 1; err == nil && i >= 0; i-- {
		if l[i].repo == dir {
			return filepath.Join(sessions, l[i].id), nil
		}
	}
	return "", cmp.Or(err, fmt.Errorf("no session has run in %q: workcell run one first", dir))
}

type framed struct {
	f   wire.Frame
	err error
}

// pulled is the init's answer as it arrives, on a goroutine so that a signal or a stalled guest ends a wait (I12).
type pulled struct {
	frames chan framed
	sigs   <-chan os.Signal
	rest   []byte         // the unread bytes of the last Data frame
	sig    syscall.Signal // the signal that ended the wait for the guest, if one did
}

func (p *pulled) frame() (wire.Frame, error) {
	select {
	case fr := <-p.frames:
		if fr.err != nil {
			return wire.Frame{}, fmt.Errorf("guest channel: %w", fr.err)
		}
		return fr.f, nil
	case s := <-p.sigs:
		p.sig = s.(syscall.Signal)
		return wire.Frame{}, fmt.Errorf("interrupted by %s", s)
	case <-time.After(stallLimit):
		return wire.Frame{}, fmt.Errorf("no frame from the guest in %s", stallLimit)
	}
}

// manifest reads the entries up to the empty one that ends them, judging each as it arrives.
func (p *pulled) manifest(limit int64) (*manifest, error) {
	m := &manifest{limit: limit}
	for {
		f, err := p.frame()
		if err != nil {
			return nil, err
		} else if f.Type != guest.TypeEntry {
			return nil, p.odd(f)
		} else if len(f.Payload) == 0 {
			return m, nil
		}
		e, err := guest.DecodeEntry(f.Payload)
		if err == nil {
			err = m.add(e)
		}
		if err != nil {
			return nil, fmt.Errorf("refused the guest's tree: %w", err)
		}
	}
}

// odd is the error for a frame out of place: an Exit there says the init stopped, with its reason if any.
func (p *pulled) odd(f wire.Frame) error {
	if e, err := guest.DecodeExit(f.Payload); f.Type != guest.TypeExit {
		return fmt.Errorf("frame type %d from the guest", f.Type)
	} else if err != nil {
		return err
	} else if e.Err != "" {
		return fmt.Errorf("the guest could not read its tree: %q", e.Err)
	}
	return errors.New("the guest ended its tree early")
}

// data is a source: the files' bytes, from the Data frames in order.
func (p *pulled) data(n int) ([]byte, error) {
	for len(p.rest) == 0 {
		f, err := p.frame()
		if err != nil {
			return nil, err
		} else if f.Type != guest.TypeData {
			return nil, p.odd(f)
		} else if len(f.Payload) == 0 {
			return nil, errors.New("an empty data frame from the guest")
		}
		p.rest = f.Payload
	}
	n = min(n, len(p.rest))
	b := p.rest[:n]
	p.rest = p.rest[n:]
	return b, nil
}

// end takes the Exit that follows the last byte: the tree is whole only then.
func (p *pulled) end() error {
	long := errors.New("the guest sent more bytes than its tree holds")
	if len(p.rest) > 0 {
		return long
	}
	f, err := p.frame()
	if err != nil || f.Type == guest.TypeData {
		return cmp.Or(err, long)
	}
	if e, err := guest.DecodeExit(f.Payload); f.Type == guest.TypeExit && err == nil && e == (guest.Exit{}) {
		return nil
	}
	return p.odd(f)
}

// write puts the tree into the directory open as root, in manifest order, so that each directory is there before what it holds. Every path is the guest's (R6): it is opened beneath root one component at a time, through no symlink (dirBeneath, createBeneath), and no component may be a .git of the destination or what one names (I8). Every .git beneath root is read first (gits), since a gitfile names any directory, beside it as well as below (C91, C99), and so is the commondir of each directory named, since git goes on from a linked worktree's git directory to the common one it names (C100); what each names is resolved again after every entry, so an entry that makes or redirects one is taken away again. What is there already is kept when both are directories, removed first otherwise and never written through. A directory that is not empty is not removed: that is refused, with the error of unlinkat. What is on the host and not in the tree is left alone, and a directory with no .git before the pull has none after.
func write(root int, m *manifest, data source) error {
	g := gits{known: map[[2]uint64]bool{}, bare: map[[2]uint64]bool{}}
	err := g.walk(root, ".", ".")
	for _, p := range g.paths { // the common directory each names, absolute as is or relative from the named directory, is named too and may name nothing yet; git reads one commondir, not the common directory's own
		if c := text(root, p+"/commondir", 0); c != "" {
			g.paths = append(g.paths, map[bool]string{true: c, false: p + "/" + c}[c[0] == '/'])
		}
	}
	for _, p := range g.paths {
		i := id(root, p, 0)
		g.was, g.known[i] = append(g.was, i), i != [2]uint64{} // the zero identity, of a path that names nothing yet, is never known: a name not there yet has it too
	}
	for i := 0; err == nil && i < len(m.entries); i++ {
		if err = put(root, m.entries[i], data, &g); err != nil {
			err = fmt.Errorf("%s: %w", shown(m.entries[i].Path), err)
		}
	}
	return err
}

// gits is every .git of the destination, read once before the write (walk): known holds their identities taken without following (C44: HFS+ ignores some code points, so a name is judged by inode) and those of what they name; paths lead from root to what each names, for the kernel to follow as git does, a link's own name or a gitfile's "gitdir: " path from the directory that holds it, and the commondir path of each from the directory it names (C100); was is what each path named before the write, and put refuses what changes it. bare holds the identities of the directories that were git directories by shape before the write, and halves the stores (store) of those with a HEAD git accepts and a commondir or a link, which an entry elsewhere could complete, or, where the commondir is a link to a file not there yet, the directory itself, marked by its "/." end: git finds either from any directory beneath it, before the .git of the work tree (C101), so put refuses the entry that makes or completes one (made).
type gits struct {
	known  map[[2]uint64]bool
	paths  []string
	was    [][2]uint64
	bare   map[[2]uint64]bool
	halves []string
}

// id is the identity of name in the directory open as dir, its device and inode, flags as for fstatat; the zero identity where name names nothing, since fstatat writes nothing then and no file has inode 0.
func id(dir int, name string, flags int) [2]uint64 {
	var st unix.Stat_t
	unix.Fstatat(dir, name, &st, flags)
	return [2]uint64{uint64(st.Dev), st.Ino}
}

// walk takes the .git of the directory name in the one open as parent, and of every directory beneath it, dir being its path from root. Only a regular file is read (text); without the prefix the whole text is taken, looser than git, so it refuses more.
func (g *gits) walk(parent int, name, dir string) error {
	fd, err := dirBeneath(parent, name)
	if err != nil {
		return fmt.Errorf("open %s to read its .git: %w", dir, err)
	}
	d := os.NewFile(uintptr(fd), dir)
	defer d.Close()
	var git unix.Stat_t // zero, of no kind, where there is no .git
	unix.Fstatat(fd, ".git", &git, unix.AT_SYMLINK_NOFOLLOW)
	g.known[[2]uint64{uint64(git.Dev), git.Ino}] = git.Ino != 0 // the zero identity, of no .git, is never known
	for _, c := range guest.Controls[1:] {                      // the other tools obey their directory as git obeys a hook: each is known like a .git, and what it names as a link with it; none has a gitfile
		if i := id(fd, c, unix.AT_SYMLINK_NOFOLLOW); i != ([2]uint64{}) {
			g.known[i], g.paths = true, append(g.paths, dir+"/"+c)
		}
	}
	if kind := uint32(git.Mode) & unix.S_IFMT; kind == unix.S_IFLNK {
		g.paths = append(g.paths, dir+"/.git")
	} else if kind == unix.S_IFREG {
		if path, _ := strings.CutPrefix(text(fd, ".git", unix.O_NOFOLLOW), "gitdir: "); path != "" { // a gitfile that names nothing names nothing here either
			g.paths = append(g.paths, map[bool]string{true: path, false: dir + "/" + path}[path[0] == '/'])
		}
	}
	if headref(fd, "HEAD") { // a git directory already, which the operator made (bare), or half of one with a commondir or a link, which an entry elsewhere could complete (halves); one whose objects or refs are plainly missing is completed only by an entry in it, which made judges there. A commondir that cannot be read yet, a link to a file to come, leaves the directory itself as the half, for its store to be read again at each look
		if c := store(fd, "."); has(fd, c, 0) {
			g.bare[id(fd, ".", 0)] = true
		} else if c != "." || id(fd, "commondir", unix.AT_SYMLINK_NOFOLLOW) != [2]uint64{} || has(fd, c, unix.AT_SYMLINK_NOFOLLOW) {
			g.halves = append(g.halves, map[bool]string{true: c, false: dir + "/" + c}[c[0] == '/'])
		}
	}
	entries, err := d.ReadDir(-1)
	for _, de := range entries {
		if err == nil && de.IsDir() {
			err = g.walk(fd, de.Name(), dir+"/"+de.Name())
		}
	}
	return err
}

// text is what the file at path, from the directory open as dir, holds, less its line ends, or "" where there is none: the way to it is followed as git and id follow it, its last name is opened through no link when flags holds O_NOFOLLOW (R6: a .git or a HEAD the guest chose) and with no wait on a FIFO, and it is read, if what was opened is a regular file, for as many bytes as a path can hold (I12, C98).
func text(dir int, path string, flags int) string {
	var b []byte
	if fd, err := unix.Openat(dir, path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC|flags, 0); err == nil {
		f := os.NewFile(uintptr(fd), path)
		if fi, err := f.Stat(); err == nil && fi.Mode().IsRegular() { // a FIFO with a silent writer, or a device, would park the read
			b, _ = io.ReadAll(io.LimitReader(f, unix.PathMax+16))
		}
		f.Close()
	}
	return strings.TrimRight(string(b), "\r\n")
}

// A git directory, by git's own test of one (is_git_directory), is a directory whose HEAD git accepts (headref) and whose store (store) holds objects and refs (has). Git started in any directory beneath one finds it before the .git of the work tree and obeys the config and hooks of its store (C101).

// store is the directory whose objects, refs, config and hooks git reads for the git directory d, from the one open as dir: d itself, or what d's commondir names, from d (get_common_dir), read through a link as git reads it. It is called on the operator's directories alone (walk, and the halves it keeps): made refuses a guest's commondir of any kind unread.
func store(dir int, d string) string {
	if c := text(dir, d+"/commondir", 0); c != "" {
		return map[bool]string{true: c, false: d + "/" + c}[c[0] == '/']
	}
	return d
}

// has reports whether the store c, from the directory open as dir, holds objects and refs: an entry of any kind where git asks for a searchable directory, and with AT_SYMLINK_NOFOLLOW a link wherever it leads, both looser than git, so they refuse more.
func has(dir int, c string, flags int) bool {
	return id(dir, c+"/objects", flags) != [2]uint64{} && id(dir, c+"/refs", flags) != [2]uint64{}
}

// headref reports whether the HEAD at path, from the directory open as dir, is one git accepts (validate_headref): a symbolic link into refs/, or a file that names a ref, "ref:" and refs/ after any blanks, or an object by at least forty hex digits.
func headref(dir int, path string) bool {
	var b [256]byte
	if n, err := unix.Readlinkat(dir, path, b[:]); err == nil {
		return strings.HasPrefix(string(b[:n]), "refs/")
	}
	t := text(dir, path, unix.O_NOFOLLOW)
	ref, named := strings.CutPrefix(t, "ref:")
	return named && strings.HasPrefix(strings.TrimLeft(ref, " \t\r\n\f\v"), "refs/") || len(t)-len(strings.TrimLeft(t, "0123456789abcdefABCDEF")) >= 40
}

// made reports whether the entry name, just made in the directory open as pfd, has made that directory a git directory that was none before the write (bare), or completed one the destination held half of (halves). Only the four names of the shape can make the entry's own directory one, and it is judged as soon as one lands: a HEAD beside a commondir of any kind, file, link or directory, whatever it holds or names, or beside objects and refs that are links wherever they lead, is refused then, since the writer does not follow where a guest's commondir or links lead after every later entry (I10). Any entry can complete a half kept as its own directory (own), whose commondir is a link to a file still to come, so its store is read again after each; any directory or link, or an unlinked one (way), can change where the commondir or a link of a half leads, so every half's store is looked at again after each: they are the operator's, and few.
func (g *gits) made(root, pfd int, name string, way bool) bool {
	if slices.ContainsFunc([]string{"HEAD", "commondir", "objects", "refs"}, func(s string) bool { return strings.EqualFold(s, name) }) {
		if headref(pfd, "HEAD") && (id(pfd, "commondir", unix.AT_SYMLINK_NOFOLLOW) != [2]uint64{} || has(pfd, ".", unix.AT_SYMLINK_NOFOLLOW)) && !g.bare[id(pfd, ".", 0)] {
			return true
		}
		way = true
	}
	return slices.ContainsFunc(g.halves, func(c string) bool {
		return (way || strings.HasSuffix(c, "/.")) && has(root, map[bool]string{true: store(root, c), false: c}[strings.HasSuffix(c, "/.")], 0)
	})
}

// changed reports whether a path that named nothing before the write names something now, and, when all, whether any path names something else. A fresh name cannot bend a way that was whole, since no lookup on it ever asked for that name, and nor can the loss of a regular file, which can only end a way, not lie on it; so all is needed only after a directory or a link was unlinked (I10: the paths that resolved, the many of a tree of submodules, are not read again for every entry).
func (g *gits) changed(root int, all bool) bool {
	for i, p := range g.paths {
		if (all || g.was[i] == [2]uint64{}) && id(root, p, 0) != g.was[i] {
			return true
		}
	}
	return false
}

// put writes one entry: no component of its path may be in g.known, and after the make the .git of its directory may not be what was made (C44), nor may what any .git names have changed (changed), by the entry being it or a link on its way.
func put(root int, e guest.Entry, data source, g *gits) error {
	refused := errors.New("a component is a version-control directory (.git, .hg and the like) or what one names, or the entry would make or redirect one, or make or complete a git directory (HEAD beside objects and refs, or a commondir)")
	pfd, err := dirBeneath(root, ".")
	name, rest, deeper := strings.Cut(e.Path, "/")
	for ; err == nil && deeper && !g.known[id(pfd, name, unix.AT_SYMLINK_NOFOLLOW)]; name, rest, deeper = strings.Cut(rest, "/") {
		up := pfd
		pfd, err = dirBeneath(up, name)
		unix.Close(up)
	}
	if err != nil {
		return fmt.Errorf("open its directory: %w", err)
	}
	defer unix.Close(pfd)
	if g.known[id(pfd, name, unix.AT_SYMLINK_NOFOLLOW)] { // the last name, or the directory at which the walk stopped
		return refused
	}
	st, bent := unix.Stat_t{}, false // bent: a directory or a link was unlinked, which can change where a path that resolved leads (changed)
	if unix.Fstatat(pfd, name, &st, unix.AT_SYMLINK_NOFOLLOW) == nil {
		kind := uint32(st.Mode) & unix.S_IFMT
		if bent = kind != unix.S_IFREG; kind == unix.S_IFDIR && e.Kind == guest.KindDir {
			return nil
		}
		if err := unix.Unlinkat(pfd, name, map[bool]int{true: unix.AT_REMOVEDIR}[kind == unix.S_IFDIR]); err != nil {
			return fmt.Errorf("remove what is there: %w", err)
		}
	}
	mode, fd, rm := map[bool]uint32{false: 0o644, true: 0o755}[e.Exec], -1, 0
	switch e.Kind {
	case guest.KindDir:
		err, rm = unix.Mkdirat(pfd, name, 0o755), unix.AT_REMOVEDIR
	case guest.KindLink:
		err = unix.Symlinkat(e.Target, pfd, name)
	default:
		fd, err = createBeneath(pfd, name, mode)
	}
	if err == nil && (slices.ContainsFunc(guest.Controls, func(c string) bool {
		return id(pfd, c, unix.AT_SYMLINK_NOFOLLOW) == id(pfd, name, unix.AT_SYMLINK_NOFOLLOW)
	}) || g.changed(root, bent) || fd < 0 && g.made(root, pfd, name, true)) { // no .git or other control directory was here and this name has just made one (C44), or what a .git names has changed, this name being it or a link on its way, or a directory or link made or completed a git directory (C101): take it away again
		unix.Close(fd) // -1 unless a file was made
		unix.Unlinkat(pfd, name, rm)
		return refused
	}
	if err != nil || fd < 0 {
		return err
	}
	f := os.NewFile(uintptr(fd), shown(e.Path))
	defer f.Close()
	err = unix.Fchmod(fd, mode)
	for left := e.Size; left > 0 && err == nil; {
		var b []byte
		if b, err = data(int(min(left, wire.MaxPayload))); err == nil {
			_, err = f.Write(b)
		}
		left -= int64(len(b))
	}
	if err == nil && g.made(root, pfd, name, bent) { // a file is judged by what it holds, a HEAD or a commondir by its text, once that is in (C101): take it away again
		unix.Unlinkat(pfd, name, 0)
		return refused
	}
	return err
}

// compare writes one line per difference between the tree and the directory open as root: A for what only the guest has, M for what differs in kind, executable bit, link target or bytes, D for what only the host has. The host's directory is walked by the rules the init walked the guest's. The bytes are compared here, file by file as they arrive; nothing the guest says about sameness counts.
func compare(root int, m *manifest, data source, out io.Writer) (differs bool, err error) {
	wfd, err := unix.Dup(root)
	if err != nil {
		return false, err
	}
	host := map[string]guest.Entry{}
	if err := guest.Walk(wfd, func(e guest.Entry) error { host[e.Path] = e; return nil }); err != nil {
		return false, err
	}
	for _, e := range m.entries {
		h, there := host[e.Path]
		delete(host, e.Path)
		same := there && h == e
		if e.Kind == guest.KindFile {
			if same, err = sameBytes(root, e, data, same); err != nil {
				return false, err
			}
		}
		if there && same {
			continue
		}
		fmt.Fprintln(out, map[bool]string{true: "A", false: "M"}[!there], shown(e.Path))
		differs = true
	}
	for _, p := range slices.Sorted(maps.Keys(host)) {
		fmt.Fprintln(out, "D", shown(p))
		differs = true
	}
	return differs, nil
}

// sameBytes takes e.Size bytes of the stream and, when check holds, compares them with the host's file at e.Path, which is as long: it reports whether they are the same.
func sameBytes(root int, e guest.Entry, data source, check bool) (bool, error) {
	var f *os.File
	if check {
		fd, err := fileBeneath(root, e.Path)
		if err != nil {
			return false, fmt.Errorf("%s: %w", shown(e.Path), err)
		}
		f = os.NewFile(uintptr(fd), shown(e.Path))
		defer f.Close()
		fi, err := f.Stat() // what took the name since the walk and is not a regular file differs, and is never read: a FIFO with a silent writer would park the read (I12, C87)
		check = err == nil && fi.Mode().IsRegular()
	}
	mine := make([]byte, wire.MaxPayload)
	for left := e.Size; left > 0; {
		b, err := data(int(min(left, wire.MaxPayload)))
		if err != nil {
			return false, err
		}
		left -= int64(len(b))
		if check {
			_, err := io.ReadFull(f, mine[:len(b)])
			check = err == nil && bytes.Equal(mine[:len(b)], b)
		}
	}
	return check, nil
}
