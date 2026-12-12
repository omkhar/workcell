// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

//go:build linux || (darwin && arm64 && cgo)

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/omkhar/workcell/v2/internal/audit"
	"github.com/omkhar/workcell/v2/internal/fileserve"
	"github.com/omkhar/workcell/v2/internal/guest"
	"github.com/omkhar/workcell/v2/internal/proxy"
	"github.com/omkhar/workcell/v2/internal/relay"
	"github.com/omkhar/workcell/v2/internal/resolver"
	"github.com/omkhar/workcell/v2/internal/secret"
	"github.com/omkhar/workcell/v2/internal/vmm"
	"github.com/omkhar/workcell/v2/internal/wire"
	"github.com/omkhar/workcell/v2/internal/workspace"
	"golang.org/x/sys/unix"
)

const bootLimit, frameLimit = 20 * time.Second, 5 * time.Second // from Start to the guest's connection; one frame, once it has begun
const paceFrames, paceEvery = 1 << 16, 64 * time.Millisecond    // about a million frames a second: 64 KiB frames at that rate are far past any vsock, so only a flood of small ones waits

// run is `workcell run [--mount] [--cpus N] [--memory SIZE] [--disk SIZE] [--allow HOST]... [--cache NAME[:rw]]... [--] <cmd> [args...]`: it boots a guest with a copy of the current directory in it, or with the directory itself served live (`--mount`, A5), runs the command there and exits as the command did. This process is the session's supervisor (A9): it owns the VM, the channel and the proxy, and the VM dies with it. The policy (SPEC section 5) is read first: a file it cannot take is refused like a bad argument, before anything boots.
func run(args []string, stderr io.Writer) int {
	caps, mount, extra, caches, args, ok := parseRun(args, stderr)
	if !ok {
		return 2
	}
	allow, secrets, _, _, err := loadPolicy(extra, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "workcell run:", err)
		return 2
	}
	a, err := loadArtifacts()
	var in installer
	if err == nil {
		in = startup(stderr)
		a.layers, err = findLayers(a.dir)
	}
	if err == nil {
		var release func()
		a.caches, release, err = openCaches(a.dir, caches, caps.disk())
		defer release() // the locks last as long as the session
	}
	r := result{err: err}
	if err == nil {
		r = session(args, caps, mount, a, allow, secrets)
		if r.first { // the init's own word that it could not start the command, before anything ran in the guest (I12)
			in.fail(filepath.Base(args[0]), stderr)
		}
	}
	if r.err != nil {
		fmt.Fprintln(stderr, "workcell:", r.err)
		if r.code == 0 {
			r.code = 125 // the session itself failed, not the command
		}
	}
	return r.code
}

// session boots a guest and runs argv in it, with the current directory copied in, or served live when mount holds, with the network allow names (nil for none) and the secret bindings, of which the guest gets each placeholder alone, in the variable its row names (I5, A4). It returns how the session ended: the command's code, or with an error, which alone means the session failed and with a nonzero code that the command could not run.
func session(argv []string, caps limits, mount bool, a artifacts, allow *proxy.Allowlist, secrets []binding) (r result) {
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigs)
	signal.Ignore(syscall.SIGHUP) // a closed terminal detaches the session; it does not end it
	cwd, err := os.Getwd()
	if err == nil { // judge: before a session directory, the key or the export exists (I7, I9, I13); the paths the host trusts, SSL_CERT_FILE and the SSL_CERT_DIR entries and members among them, are judged there (I6, I5; C86, C93), the [update] ca not (the installer's, newInstaller)
		if err = judge(cwd, false); err == nil && mount && within(cwd, os.TempDir()) { // the VMM's sockets would lie in the guest's view, for it to swap for a link to any host socket of the operator's (I1, I4)
			err = fmt.Errorf("%q holds the temp directory %s, where the VMM's sockets would lie in the guest's view: set TMPDIR elsewhere or run without --mount", cwd, os.TempDir())
		} else if err == nil { // the export and the live mount take this process's own directory, ".", so the name judged must still be its own (C61)
			err = named(unix.AT_FDCWD, cwd)
		}
	}
	if err != nil {
		return result{err: err}
	}
	dir, lock, log, err := newSession(a, cwd) // the lock is held until the session ends
	if err != nil {
		return result{err: err}
	}
	defer lock.Close()
	defer func() { // the last record of the session, whatever way it ended
		end := "exit " + strconv.Itoa(r.code)
		if r.err != nil && r.code == 0 {
			end = "failed"
		}
		if err := log.Record(audit.Record{Event: audit.SessionEnd, Result: end}); err != nil {
			fmt.Fprintln(os.Stderr, "workcell: "+err.Error())
		}
		log.Close()
	}()
	// A clone session copies the directory into the session directory: the image the guest gets as /workspace. The image lives in the data directory, not under TMPDIR, because a reflink only works within one filesystem and the data directory shares the home filesystem with most repositories. It is as big as the repository plus the room the guest may write, which is --disk or 1 GiB (I10). It stays when the session ends, for diff and pull.
	image, live := filepath.Join(dir, "workspace.ext4"), ""
	if mount {
		image, live = "", "." // the record alone: the work lands in the directory itself
	} else if st, err := workspace.Export(context.Background(), ".", image, caps.disk()); err != nil { // Export takes its image away; the session directory stays, for its failed end to be recorded (I9, C83)
		return result{err: fmt.Errorf("copy %q for the guest: %w", cwd, err)}
	} else if err = os.WriteFile(filepath.Join(dir, "inodes"), []byte(strconv.FormatUint(uint64(st.Inodes), 10)), 0o600); err != nil { // the most entries the image can ever hold, for pull (I10): written before the guest runs, so nothing it does grows it
		return result{err: errors.Join(err, os.Remove(image))} // an image without its count is not kept: pull would boot it
	}
	b, code, err := boot(a, caps, sigs, dir, log, image, live, allow, secrets)
	if b == nil {
		return result{code: code, err: err}
	}
	defer b.close()
	_, path := layerArgs(a.layers, 0)
	req := guest.Exec{Argv: argv, Env: []string{path, "HOME=/root", "LANG=C.UTF-8"}, Dir: "/workspace", CA: b.ca}
	if b.ca != nil {
		req.Env = append(req.Env, guest.TrustEnv(guest.TrustDir)...)
	}
	req.Env = append(append(req.Env, cacheEnv(a.caches)...), placeholderEnv(secrets)...)
	restore, tty := rawMode(unix.Stdin)
	defer restore()
	if tty {
		req.PTY = true
		req.Rows, req.Cols = windowSize(unix.Stdin)
		if term := os.Getenv("TERM"); term != "" {
			req.Env = append(req.Env, "TERM="+term)
		}
	}
	c := wire.New(b.conn, frameLimit)
	ln, err := net.Listen("unix", filepath.Join(b.dir, "attach")) // closeAll removes it with the directory
	if err != nil {
		return result{err: err}
	}
	defer ln.Close()
	if err := c.WriteFrame(wire.Frame{Type: guest.TypeExec, Payload: guest.EncodeExec(req)}); err != nil {
		return result{err: err}
	}
	s := &seat{window: make(chan struct{}, guest.StdinWindow), in: make(chan wire.Frame)}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			s.sit(conn)
		}
	}()
	ours, theirs := net.Pipe() // this terminal is the first client; attach brings others
	s.sit(ours)
	go client(theirs, restore, tty)
	done := make(chan result, 1)
	go output(c, s, done)
	probe, signalled := time.Tick(probeEvery), false // the probe is nil, so never ready, where the VMM itself ends with a guest that restarts
	for {
		var err error
		select {
		case f := <-s.in:
			err = c.WriteFrame(f)
		case <-probe: // a guest that restarted answers the write by closing the channel, which output reports (I12)
			err = c.WriteFrame(wire.Frame{Type: guest.TypePing})
		case sig := <-sigs:
			if signalled { // the command ignored the first one: stop waiting for it
				return result{code: 128 + int(sig.(syscall.Signal))}
			}
			signalled = true
			err = c.WriteFrame(wire.Frame{Type: guest.TypeSignal, Payload: guest.EncodeSignal(int(sig.(syscall.Signal)))})
		case r = <-done:
			return end(theirs, r)
		}
		if err != nil {
			return result{err: fmt.Errorf("guest channel: %w", err)}
		}
	}
}

// end closes this terminal's client and returns r without waiting for it: a client parked in a write the terminal does not take must not hold the VM, the lock and the session_end record (C50). The last output still came first: the client sits on a net.Pipe, so seat.send of the Exit returned only once the client had read it, after its earlier stdout writes returned. When no Exit came, the close is what ends the client.
func end(theirs net.Conn, r result) result { theirs.Close(); return r }

// booted is a guest whose init has connected. close ends the VM and removes its files; it returns only once the VMM process is gone, so the next boot may reuse the CID.
type booted struct {
	conn  net.Conn
	dir   string        // holds the VMM's sockets and the session's attach socket; close removes it
	took  time.Duration // from just before the VMM started to the guest's connection
	ca    []byte        // the session CA's certificate, PEM, when the proxy terminates TLS; its key stays in the proxy
	close func()
}

// newSession records a session of the directory repo: <data>/sessions/<id>/ holding a file repo that names the directory, so that diff and pull find the newest session of a directory later, and the session's audit record, signed with the host's key in the data directory, with its first line written: a session that cannot be recorded does not start (I9). A mount session leaves this record alone, so that pull and diff know the work went into the directory itself; a clone session adds its image. rm removes it (I7). The returned file holds the session's lock until it is closed, which ls and stop read as "running".
func newSession(a artifacts, repo string) (dir string, lock *os.File, log *audit.Log, err error) {
	var r [4]byte
	_, _ = rand.Read(r[:]) // crypto/rand never fails
	dir = filepath.Join(a.dir, "sessions", time.Now().UTC().Format(sessionTime)+"-"+hex.EncodeToString(r[:]))
	key, err := audit.LoadKey(a.dir)
	if err == nil {
		err = os.MkdirAll(dir, 0o700)
	}
	if err == nil {
		lock, err = holdSession(dir)
	}
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, "repo"), []byte(repo+"\n"), 0o600)
	}
	if err == nil {
		log, err = audit.Create(dir, key, time.Now)
	}
	if err == nil {
		if err = log.Record(audit.Record{Event: audit.SessionStart}); err != nil {
			log.Close()
		}
	}
	if err != nil {
		lock.Close() // a nil file closes harmlessly
		os.RemoveAll(dir)
	}
	return dir, lock, log, err
}

// boot starts a guest and waits for its init to dial in. The guest's /workspace is the ext4 image at image (clone mode), or the directory mount itself, served live over vsock (mount mode, ADR-005), or empty when both are "". The guest's network is the proxy for allow, or none when allow is nil (A3); every name allowed on port 443 is terminated with a CA made here, for this session alone (I6, A9), and each secret binding is swapped in there (bind). close ends the VM and removes its files; the image stays, and the mounted directory is never anything but the user's own tree. A nil result means the session goes no further: code and err say how it ended (see accept). The VMM's sockets and config live in a directory under TMPDIR, since a unix socket path has 108 bytes and the data directory may be deep. The path is recorded in session, a session directory ("" for none), so that rm removes it even after the supervisor was killed (I7).
func boot(a artifacts, caps limits, sigs <-chan os.Signal, session string, log *audit.Log, image, mount string, allow *proxy.Allowlist, secrets []binding) (*booted, int, error) {
	if !filepath.IsAbs(os.TempDir()) { // a relative TMPDIR would put the sockets under the directory a session may mount (I13)
		return nil, 0, fmt.Errorf("TMPDIR %q is not an absolute path", os.TempDir())
	}
	l, err := list(filepath.Join(a.dir, "sessions")) // a running mount session serves its directory live: a VMM directory under it would hand that guest the sockets, to swap for a link to any host socket of the operator's (I1, I4, I7)
	for _, s := range l {
		if _, noImage := os.Stat(filepath.Join(a.dir, "sessions", s.id, "workspace.ext4")); s.state == "running" && noImage != nil && within(s.repo, os.TempDir()) {
			return nil, 0, fmt.Errorf("the temp directory %s lies inside %q, which the running mount session %s serves live: set TMPDIR elsewhere or workcell stop %s first", os.TempDir(), s.repo, s.id, s.id)
		}
	}
	if err != nil {
		return nil, 0, err
	}
	dir, err := os.MkdirTemp("", "wc") // short names: see above
	if err == nil && session != "" {
		if err = recordBoot(session, dir); err != nil {
			os.RemoveAll(dir)
		}
	}
	if err != nil {
		return nil, 0, err
	}
	cmdline, first := caps.cmdline(), 'b' // the first layer's drive comes after the root and, in clone mode, the workspace
	switch {
	case mount != "":
		cmdline += " workcell.mount=1"
	case image != "":
		cmdline += " workcell.workspace=/dev/vdb"
		first = 'c'
	}
	args, _ := layerArgs(a.layers, first)
	cmdline += args + cacheArgs(a.caches, first+rune(len(a.layers)))
	var ports []uint16 // the TCP ports the guest relays and the proxy serves; UDP 53 is relayed regardless
	var names []string // the names the resolver answers: every host the proxy would admit (I3)
	if allow != nil {
		ports, names = allow.Ports(), allow.Hosts()
	}
	console := &tail{}
	m := newMachine(a, vmm.Config{Kernel: a.kernel, Initrd: a.initrd, Image: a.image, Layers: a.layers, Caches: a.caches,
		Workspace: image, Cmdline: cmdline + " " + portsArg(ports), CPUs: caps.CPUs, MemoryMiB: caps.MemoryMiB, CID: 3, Console: console, Dir: dir})
	var served mountService
	closeAll := func() { // kills the VM on every path out; the export's descriptors go with it
		m.Close()
		if served != nil {
			served.Close()
		}
		os.RemoveAll(dir)
	}
	fail := func(code int, err error) (*booted, int, error) { closeAll(); return nil, code, err }
	ln, err := m.Listen(guest.Port)
	if err != nil {
		return fail(0, err)
	}
	streams, err := m.Listen(relay.Port)
	if err != nil {
		return fail(0, err)
	}
	// The relay runs until Close closes its listener, and closes the adapters then, which ends Serve.
	listeners := newAdapters(ports)
	var ca []byte
	p := proxy.New(allow, log) // with no allowlist it serves nothing, and still records what the relay and the resolver refuse
	if allow != nil {
		if hosts := allow.TLSHosts(); len(hosts) > 0 {
			sessionCA, err := proxy.NewSessionCA(hosts, time.Now().Add(proxy.MaxCALifetime))
			if err == nil {
				err = bind(p, sessionCA, secrets, log)
			}
			if err != nil {
				return fail(0, err)
			}
			ca = sessionCA.CertPEM()
		}
		for port, l := range listeners {
			go func() { _ = p.Serve(l, port) }()
		}
	}
	deny := func(host string, port uint16, reason string) { _ = p.Deny(host, port, reason) } // a refusal of the relay's or the resolver's is closed either way
	go serveRelay(streams, listeners, resolver.New(names, func(name string) { deny(name, dnsPort, "name_not_allowed") }), deny, headerWait)
	if mount != "" {
		files, err := m.Listen(fileserve.Port)
		if err == nil {
			served, err = openMount(mount, caps.disk())
		}
		if err != nil {
			return fail(0, err)
		}
		go serveMount(once{files}, served)
	}
	start := time.Now()
	if err := m.Start(context.Background()); err != nil {
		return fail(0, err)
	}
	raw, code, err := accept(once{ln}, m, sigs, console)
	if raw == nil {
		return fail(code, err)
	}
	return &booted{conn: raw, dir: dir, took: time.Since(start), ca: ca, close: func() { raw.Close(); closeAll() }}, 0, nil
}

// bind makes p terminate every allowed name with ca and swap each binding's placeholder for the value its broker releases on the host, which it does only once the use is durable in the session's audit log (I9): the host, header and name of each use, never a byte of the value. With no binding there is no broker and nothing is swapped.
func bind(p *proxy.Proxy, ca *proxy.SessionCA, secrets []binding, log *audit.Log) error {
	if len(secrets) == 0 {
		return p.Terminate(ca, nil, nil)
	}
	if log == nil {
		return errors.New("a secret needs a session directory for its ledger")
	}
	grants, rules := make([]secret.Grant, len(secrets)), make([]proxy.TerminateRule, len(secrets))
	for i, s := range secrets {
		grants[i], rules[i] = s.grant, s.rule
	}
	broker, err := secret.NewBroker(grants, log)
	if err != nil {
		return err
	}
	return p.Terminate(ca, broker, rules)
}

// once is the channel's listener: it takes exactly one connection, the init's, then closes, so the backend refuses every later guest connection to the port instead of queuing each one, and whatever the guest writes on it, for the whole session (I12).
type once struct{ net.Listener }

func (l once) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err == nil {
		_ = l.Listener.Close()
	}
	return c, err
}

// mountService is the host side of mount mode (ADR-005): it answers the guest's FUSE stream from the export. openMount makes one where the OS has it.
type mountService interface {
	Serve(wire.Stream) error
	Close()
}

// serveMount answers the guest's FUSE stream, the one connection to fileserve.Port, from the export until either side ends. Nothing is left to release but what close releases.
func serveMount(ln net.Listener, s mountService) {
	if c, err := ln.Accept(); err == nil { // an error: the session ended before the guest dialled
		defer c.Close()
		_ = s.Serve(c)
	}
}

// accept waits for the guest to dial in. A guest that never does is reported with the end of its console. A non-nil conn means the session goes on; otherwise code and err are the result.
func accept(ln net.Listener, m vmm.Machine, sigs <-chan os.Signal, console *tail) (net.Conn, int, error) {
	type accepted struct {
		c   net.Conn
		err error
	}
	got, died := make(chan accepted, 1), make(chan error, 1)
	go func() { c, err := ln.Accept(); got <- accepted{c, err} }()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { died <- m.Wait(ctx) }()
	why := ""
	select {
	case r := <-got:
		if r.err == nil {
			return r.c, 0, nil
		}
		why = r.err.Error()
	case err := <-died:
		why = fmt.Sprint("the VMM ended: ", err)
	case <-time.After(bootLimit):
		why = "no connection from the guest in " + bootLimit.String()
	case s := <-sigs:
		return nil, 128 + int(s.(syscall.Signal)), nil
	}
	return nil, 0, fmt.Errorf("guest did not boot (%s)\n%s", why, lastLines(console.bytes(), 10))
}

// result is how the session ended: the command's code, or an error. first holds for an Exit with Err that was the guest's first frame: the init could not start the command, so nothing ran in the guest; a process there that forged one spoke before it (I12, A1). Only that ends the command's layer (fail).
type result struct {
	code  int
	err   error
	first bool
}

// output passes the guest's output to the seat and gives back a window slot for every Ack, until the command's Exit or an error ends the session. It decodes
// bytes the guest chose, so every payload is checked. Adjacent Stdout, or Stderr, frames the channel already holds reach the seat as one frame of at most
// wire.MaxPayload: each is a byte stream, so no byte order changes, and a flood of small frames costs one send a batch, not one a frame (I10).
func output(c *wire.Conn, s *seat, done chan<- result) {
	first, held := true, wire.Frame{} // held: the output not yet sent
	flush := func(now bool) {
		if now && len(held.Payload) > 0 {
			s.send(held)
			held.Payload = held.Payload[:0] // WriteFrame copied it
		}
	}
	for n, mark := 1, time.Now(); ; n++ {
		if n%paceFrames == 0 { // a guest is served no faster than paceFrames a paceEvery: past that a faster host only takes a bigger flood (I10)
			time.Sleep(paceEvery - time.Since(mark))
			mark = time.Now()
		}
		f, err := c.ReadFrame()
		flush(err != nil || f.Type != held.Type || len(held.Payload)+len(f.Payload) > wire.MaxPayload) // output comes before whatever follows it: an Exit's order holds
		if err != nil {
			done <- result{err: fmt.Errorf("guest channel: %w", err)}
			return
		}
		switch f.Type {
		case guest.TypeStdout, guest.TypeStderr:
			held.Type, held.Payload = f.Type, append(held.Payload, f.Payload...)
			flush(c.Buffered() == 0) // more is here already: the next frame may merge in
		case guest.TypeAck:
			if _, err := guest.DecodeAck(f.Payload); err != nil {
				done <- result{err: err}
				return
			}
			select {
			case <-s.window:
			default: // an Ack nobody was waiting for: harmless
			}
		case guest.TypeExit:
			s.send(f)
			done <- exitResult(f.Payload, first)
			return
		default:
			done <- result{err: fmt.Errorf("frame type %d from the guest", f.Type)}
			return
		}
		first = false
	}
}

// errNoExec is the guest's word that the command could not run: exit status 126.
var errNoExec = errors.New("the command could not run")

// exitResult is how the command ended, from the payload of its Exit frame; first says that frame was the guest's first (result).
func exitResult(payload []byte, first bool) result {
	e, err := guest.DecodeExit(payload)
	switch {
	case err != nil:
		return result{err: err}
	case e.Err != "":
		return result{code: 126, err: fmt.Errorf("%w: %q", errNoExec, e.Err), first: first}
	case e.Signal != 0:
		return result{code: 128 + e.Signal}
	}
	return result{code: e.Code}
}

// seat is the supervisor's end of the terminal: the one client that holds it, or nobody, in which case the output is dropped and the command goes on. A client
// that sits down turns out the one before. Clients speak the guest's frames (Stdin and Resize to the guest; Stdout, Stderr and Exit from it), so the guest
// channel stays the supervisor's alone.
type seat struct {
	mu     sync.Mutex
	raw    net.Conn
	c      *wire.Conn
	window chan struct{}   // one token per Stdin frame the init has not acknowledged
	in     chan wire.Frame // what the client sends on to the guest
}

// sit seats the client on raw and relays its input until it leaves.
func (s *seat) sit(raw net.Conn) {
	c := wire.New(raw, frameLimit)
	s.mu.Lock()
	if s.raw != nil {
		s.raw.Close()
	}
	s.raw, s.c = raw, c
	s.mu.Unlock()
	go func() {
		defer raw.Close()
		for {
			f, err := c.ReadFrame()
			if err != nil {
				return
			}
			switch f.Type {
			case guest.TypeStdin:
				s.window <- struct{}{} // at most guest.StdinWindow frames are unacknowledged
				fallthrough
			case guest.TypeResize:
				s.in <- f
			}
		}
	}()
}

// send shows f to the client, or drops it. A client that cannot take it in frameLimit loses the seat.
func (s *seat) send(f wire.Frame) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.c != nil && s.c.WriteFrame(f) != nil {
		s.raw.Close()
		s.raw, s.c = nil, nil
	}
}

// attachLimit is how long a client may wait to hand over a frame: the supervisor takes none while the command has not read the input it was sent.
const attachLimit = time.Hour

// client shows the session's terminal over raw until the command ends, the terminal goes away or another client takes the seat. restore puts the terminal back; tty says there is one. Without a terminal the end of input closes the command's stdin; with one it means the terminal is gone.
func client(raw net.Conn, restore func(), tty bool) (int, error) {
	defer raw.Close()
	defer restore()
	signal.Ignore(syscall.SIGPIPE) // a reader of the terminal's output that has gone (`| head -1`) detaches this client; it does not end the process (I9)
	c := wire.New(raw, attachLimit)
	var mu sync.Mutex
	send := func(typ uint8, p []byte) error {
		mu.Lock()
		defer mu.Unlock()
		return c.WriteFrame(wire.Frame{Type: typ, Payload: p})
	}
	if tty {
		winch := make(chan os.Signal, 1)
		signal.Notify(winch, syscall.SIGWINCH)
		defer signal.Stop(winch)
		winch <- syscall.SIGWINCH // the size of this terminal, which may not be that of the one before
		go func() {
			for range winch {
				rows, cols := windowSize(unix.Stdin)
				_ = send(guest.TypeResize, guest.EncodeResize(guest.Resize{Rows: rows, Cols: cols}))
			}
		}()
	}
	go func() {
		buf := make([]byte, guest.MaxStdin)
		for {
			n, err := os.Stdin.Read(buf)
			if n > 0 && send(guest.TypeStdin, buf[:n]) != nil {
				return
			}
			if err != nil {
				if tty {
					raw.Close()
				} else {
					_ = send(guest.TypeStdin, nil)
				}
				return
			}
		}
	}()
	for {
		f, err := c.ReadFrame()
		if err == nil {
			switch f.Type {
			case guest.TypeStdout:
				_, err = os.Stdout.Write(f.Payload)
			case guest.TypeStderr:
				_, err = os.Stderr.Write(f.Payload)
			case guest.TypeExit:
				r := exitResult(f.Payload, false)
				return r.code, r.err
			}
		}
		if err != nil { // the seat went to another client, or the session ended, or the terminal is gone
			restore()
			fmt.Fprintln(os.Stderr, "workcell: detached")
			return 0, nil
		}
	}
}

// attach is `workcell attach [id]`: it takes the terminal of a running session, by default the newest run in this directory, from whoever has it. Closing the terminal detaches; the session goes on.
func attach(args []string, stderr io.Writer) int {
	dir, err := logSession(strings.Join(args, " ")) // two words name no session
	var listed []byte
	if err == nil {
		listed, err = os.ReadFile(filepath.Join(dir, "vmm")) // the first directory it names holds the socket
	}
	var raw net.Conn
	if err == nil {
		tmp, _, _ := strings.Cut(string(listed), "\n")
		raw, err = net.Dial("unix", filepath.Join(tmp, "attach"))
	}
	if err != nil {
		fmt.Fprintln(stderr, "workcell attach:", err)
		return 1
	}
	restore, tty := rawMode(unix.Stdin)
	if !tty {
		raw.Close()
		fmt.Fprintln(stderr, "workcell attach: stdin is not a terminal")
		return 1
	}
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	go func() { <-sigs; raw.Close() }() // so that the terminal is restored
	code, err := client(raw, restore, true)
	if err != nil {
		fmt.Fprintln(stderr, "workcell attach:", err)
	}
	return code
}

// tail keeps the end of the guest's console: enough to say why a boot failed, and bounded however much the guest writes (I10).
type tail struct {
	mu sync.Mutex
	b  []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)[max(0, len(t.b)+len(p)-4096):]
	return len(p), nil
}

func (t *tail) bytes() []byte { t.mu.Lock(); defer t.mu.Unlock(); return slices.Clone(t.b) }

// lastLines is the last n lines of console output, safe to print on a terminal: the guest chose these bytes, so anything but printable ASCII becomes '?', and carriage returns go.
func lastLines(b []byte, n int) string {
	s := strings.Map(func(r rune) rune {
		switch {
		case r == '\r':
			return -1
		case r == '\n' || r >= ' ' && r < 0x7f:
			return r
		}
		return '?'
	}, string(b))
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	return strings.Join(lines[max(0, len(lines)-n):], "\n")
}

// minFree is the room doctor asks of the data directory's volume: its images, and a session's clone at the default 1GiB cap.
const minFree = 4 << 30

// doctor is `workcell doctor`: "ok" or "FAIL" and a fix line for the hypervisor, the artifacts and the disk space a session needs. It exits 1 if any fails, and only reports: `workcell update` fills the data directory.
func doctor(args []string, stdout, stderr io.Writer) int {
	dir, err := dataDir()
	if err != nil || len(args) != 0 {
		fmt.Fprintln(stderr, "usage: workcell doctor\n  says whether this host can run a session, and how to fix what it cannot")
		return 2
	}
	a, imageErr := findArtifacts(dir)
	cfg := vmm.Config{Kernel: a.kernel, Initrd: a.initrd, CPUs: 1, MemoryMiB: 512} // proves the entitlement too
	if imageErr != nil {
		a, cfg = artifacts{}, vmm.Config{}
	}
	var st unix.Statfs_t
	var diskErr error = unix.ENOENT
	for p := dir; diskErr == unix.ENOENT; p = filepath.Dir(p) { // the data directory does not exist before the first update
		diskErr = unix.Statfs(p, &st)
	}
	free := int64(st.Bavail) * int64(st.Bsize)
	if diskErr == nil && free < minFree {
		diskErr = errors.New("too little room")
	}
	rc := 0
	row := func(name, fix string, err error) {
		if err == nil {
			fmt.Fprintln(stdout, "ok  ", name)
			return
		}
		rc = 1
		fmt.Fprintf(stdout, "FAIL %s: %v\n     fix: %s\n", name, err, fix)
	}
	row("hypervisor", "Linux: add your user to the kvm group (sudo usermod -aG kvm $USER) and log in again; Mac: use Apple silicon and a binary signed for virtualization", newMachine(a, cfg).Check(context.Background()))
	row("image", "the pinned artifacts arrive in "+dir+" with workcell update", imageErr)
	row(fmt.Sprintf("disk (%d MiB free in %s, %d MiB needed)", free>>20, dir, minFree>>20), "free space on the volume that holds "+dir, diskErr)
	return rc
}
