// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package injection

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/omkhar/workcell/internal/host/hoststate"
	"github.com/omkhar/workcell/internal/injectionpolicy"
	"github.com/omkhar/workcell/internal/runtimeutil"
	"golang.org/x/sys/unix"
)

// hostInputMountPrefix is the only mount root that may be staged for the
// container via direct mounts.  Matches the bash guard "/opt/workcell/host-inputs/*".
const hostInputMountPrefix = injectionpolicy.HostInputRoot + "/"

// StageDirectMounts replicates the legacy prepare_injection_direct_mounts helper
// in Go.  It reads the mount spec produced by extract_direct_mounts, validates
// each entry, stages the host source into ${bundleRoot}/direct-mounts/${hash},
// and returns the docker "-v src:dst:ro" arguments interleaved (as bash did).
//
// The function returns an empty slice when the mount-spec file is missing
// (bash returned 0 in that case).  It returns a usage-style error when the
// bundle root is empty.
func StageDirectMounts(bundleRoot, mountSpecPath string) ([]string, error) {
	mounts, err := runtimeutil.ListDirectMounts(mountSpecPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	if bundleRoot == "" {
		return nil, errors.New("Direct input staging requires an injection bundle root.")
	}

	stagedRoot := filepath.Join(bundleRoot, "direct-mounts")
	if err := os.MkdirAll(stagedRoot, 0o755); err != nil {
		return nil, err
	}

	// One budget spans every mount in the specification so a set of
	// individually legal sources cannot add up to an unbounded staging copy.
	budget := newInjectionTreeBudget()
	args := make([]string, 0, len(mounts)*2)
	for _, mount := range mounts {
		if mount.Source == "" {
			continue
		}
		if err := validateDirectMount(mount.Source, mount.MountPath); err != nil {
			return nil, err
		}
		entryHash := hoststate.DirectMountCacheKey(mount.Source, mount.MountPath)
		stagedSource := filepath.Join(stagedRoot, entryHash)
		if err := stageDirectMountEntry(mount.Source, stagedSource, budget); err != nil {
			return nil, err
		}
		// bash: chmod -R go-rwx — best effort; ignore errors as bash did.
		_ = chmodRecursiveGoNoAccess(stagedSource)
		args = append(args, "-v", fmt.Sprintf("%s:%s:ro", stagedSource, mount.MountPath))
	}
	return args, nil
}

// validateDirectMount mirrors the bash entry validation: source must be an
// absolute path that points at a regular file or directory, and the mount
// path must be inside /opt/workcell/host-inputs/.
//
// Both inputs are normalised via filepath.Clean before the prefix check so
// a `..` segment cannot escape the managed host-input root.  Concretely,
// `strings.HasPrefix("/opt/workcell/host-inputs/../etc/foo", "/opt/workcell/host-inputs/")`
// returns true on raw strings — filepath.Clean collapses the `..` first so
// the resulting `/opt/etc/foo` fails the prefix test, matching the bash
// invariant that the container only sees content explicitly staged under
// the host-inputs root.
//
// The prefix is re-checked against `cleaned + "/"` to handle the edge case
// where the cleaned mount path is exactly the host-input root (no trailing
// slash); HasPrefix on the bare path would let an attacker mount the root
// itself, which has no defensible meaning for a per-entry direct mount.
func validateDirectMount(hostSource, mountPath string) error {
	// Bound both pathnames before any filesystem work: every later step walks
	// the source component by component and joins the mount path.
	if len(hostSource) > maxInjectionMountPathBytes {
		return fmt.Errorf("Direct input source exceeds the path length limit of %d bytes", maxInjectionMountPathBytes)
	}
	if len(mountPath) > maxInjectionMountPathBytes {
		return fmt.Errorf("Direct input mount path exceeds the path length limit of %d bytes", maxInjectionMountPathBytes)
	}
	if !filepath.IsAbs(hostSource) {
		return fmt.Errorf("Direct input source is missing, not absolute, or not a regular file/directory: %s", hostSource)
	}
	cleanedSource := filepath.Clean(hostSource)
	if !filepath.IsAbs(cleanedSource) {
		return fmt.Errorf("Direct input source is missing, not absolute, or not a regular file/directory: %s", hostSource)
	}
	// Reject symlinked sources up front: a symlink anywhere in the
	// path under the user's host-inputs root that points at /etc/passwd
	// would dereference through every subsequent stat/open and leak
	// the target's content into the staged bundle. copyDirContents
	// already skips symlinks encountered inside a directory source;
	// this closes the matching escape for the top-level source path
	// itself.
	//
	// Intermediate-component-symlink defense (Sec-r2-1, PR-FIX-10):
	// the prior FIX-8 implementation only Lstat'd the leaf component,
	// so an attacker who planted a symlink at any *parent* component
	// (e.g., `bundle/userdir/parent-link -> /etc`) could route the
	// staging copy through the swapped-out directory and harvest
	// arbitrary host content. We now walk every component from the
	// filesystem root down to the leaf and Lstat each step.
	//
	// Allowing macOS system symlinks: `/var -> private/var`,
	// `/etc -> private/etc`, `/tmp -> private/tmp` are *legitimate*
	// system-level symlinks that any `t.TempDir()` traversal crosses
	// on macOS. We allow only those exact platform links. Every
	// operator-controlled symlink in the source chain is rejected,
	// including relative non-escaping targets like `link -> child`.
	//
	// `os.Root` (Go 1.24+) was evaluated as an alternative but it
	// follows relative symlinks transparently as long as the resolved
	// path stays within the root, which means a relative-target attacker
	// link (`parent-link -> ../etc`) is not flagged. Component-walk
	// with target-shape inspection catches both absolute and
	// relative-escape attacks while preserving the macOS system path.
	offender, inspectErr := findUnsafeSymlinkInPathChain(cleanedSource)
	if inspectErr != nil {
		return fmt.Errorf("Direct input source could not be inspected: %s: %v", cleanedSource, inspectErr)
	}
	if offender != "" {
		return fmt.Errorf("Direct input source must not be a symbolic link: %s", cleanedSource)
	}
	info, err := os.Stat(cleanedSource)
	if err != nil || !(info.Mode().IsRegular() || info.IsDir()) {
		return fmt.Errorf("Direct input source is missing, not absolute, or not a regular file/directory: %s", hostSource)
	}
	// filepath.Clean strips trailing slashes, so the cleaned form of a
	// legal entry is `/opt/workcell/host-inputs/<leaf>`.  Checking the
	// cleaned path directly against the prefix (which still has a
	// trailing slash) rejects both `/opt/workcell/host-inputs/../etc/foo`
	// (cleans to `/opt/etc/foo`) and the bare root
	// `/opt/workcell/host-inputs` (no trailing component) — both of
	// which the old raw-string HasPrefix accepted.
	cleanedMount := filepath.Clean(mountPath)
	if !strings.HasPrefix(cleanedMount, hostInputMountPrefix) {
		return fmt.Errorf("Direct input mount path is outside the managed host-input root: %s", mountPath)
	}
	return nil
}

// stageDirectMountEntry copies a host source into stagedSource, replicating
// "cp -R ${src}/." for directories and "cp -f ${src}" for files.
func stageDirectMountEntry(hostSource, stagedSource string, budget *injectionTreeBudget) error {
	source, mode, kind, err := openDirectMountSource(hostSource)
	if err != nil {
		return err
	}
	defer source.Close()
	if err := budget.addEntries(hostSource, 1); err != nil {
		return err
	}

	switch kind {
	case directMountSourceDir:
		if err := validateInjectionDirectoryDescendants(source, hostSource, budget); err != nil {
			return err
		}
		if err := os.Mkdir(stagedSource, 0o700); err != nil {
			return err
		}
		return copyDirContentsWithState(source, filepath.Clean(hostSource), stagedSource, newInjectionDestinationState(), budget)
	case directMountSourceRegular:
		if err := os.MkdirAll(filepath.Dir(stagedSource), 0o755); err != nil {
			return err
		}
		return copyOpenFileWithMode(source, stagedSource, hostSource, mode, budget)
	default:
		return fmt.Errorf("Direct input source is missing, not absolute, or not a regular file/directory: %s", hostSource)
	}
}

// validateInjectionDirectoryDescendants checks each descendant through an
// opened directory descriptor. It never builds a path from an unchecked name.
//
// The walk runs before the copy that charges the shared budget, so it carries a
// private counter seeded with the shared remaining allowance. That stops the
// metadata walk at the same entry limit without charging the tree twice.
func validateInjectionDirectoryDescendants(source *os.File, display string, budget *injectionTreeBudget) error {
	fd, err := unix.Openat(int(source.Fd()), ".", unix.O_RDONLY|unix.O_CLOEXEC|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	copy := os.NewFile(uintptr(fd), "")
	if copy == nil {
		_ = unix.Close(fd)
		return errors.New("cannot inspect injection source directory")
	}
	defer copy.Close()
	return validateInjectionDirectoryEntries(copy, display, &injectionTreeBudget{entries: budget.entries})
}

func validateInjectionDirectoryEntries(source *os.File, display string, walk *injectionTreeBudget) error {
	return validateInjectionDirectoryEntriesWith(source, display, walk, classifyDirectMountChild, openDirectMountChild)
}

func validateInjectionDirectoryEntriesWith(
	source *os.File,
	display string,
	walk *injectionTreeBudget,
	classifyChild func(*os.File, string) (os.FileMode, directMountSourceKind, error),
	openChild func(*os.File, string, string) (*os.File, os.FileMode, directMountSourceKind, error),
) error {
	// Read one entry past the remaining allowance so an oversized directory is
	// refused without materialising its whole listing.
	entries, err := source.ReadDir(walk.remainingEntries() + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if err := walk.addEntries(display, len(entries)); err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if err := validateInjectionDescendantName(name); err != nil {
			return err
		}
		if entry.Type()&fs.ModeSymlink != 0 {
			continue
		}
		_, kind, err := classifyChild(source, name)
		if err != nil {
			return fmt.Errorf("%w: %q", err, filepath.Join(display, name))
		}
		if kind == directMountSourceOther {
			continue
		}
		child, _, kind, err := openChild(source, name, "")
		if errors.Is(err, unix.ELOOP) || isSkippableDirectMountOpenError(err) {
			continue
		}
		if err != nil {
			return err
		}
		if kind == directMountSourceDir {
			err = validateInjectionDirectoryEntriesWith(child, display, walk, classifyChild, openChild)
		}
		closeErr := child.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

// copyDirContentsWithState mirrors "cp -R src/. dst" with one cautious-staging
// divergence: symlinks under src are skipped with a log warning rather
// than being dereferenced.  The legacy bash helper relied on `cp -R`
// which would have followed the link target, but a symlink inside a
// host-input source can escape the staging root entirely
// (e.g. `~/.aws/credentials -> /etc/passwd`) and surface arbitrary
// host files inside the container.  Skipping matches the cautious-
// staging discipline applied elsewhere in injection: validate strictly
// and refuse anything that cannot be vouched for.  The warning gives
// the operator enough signal to notice that an expected file did not
// land in the container.
//
// Source traversal is anchored to opened directory descriptors. Each child is
// opened with openat(O_NOFOLLOW), so a parent path swapped after validation
// cannot redirect staging to a different host tree. The destination
// reservations and the input budget are shared with every recursive level.
func copyDirContentsWithState(src *os.File, srcDisplay, dst string, state *injectionDestinationState, budget *injectionTreeBudget) error {
	// Read one entry past the remaining allowance so an oversized directory is
	// refused without materialising its whole listing.
	entries, err := src.ReadDir(budget.remainingEntries() + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if err := budget.addEntries(srcDisplay, len(entries)); err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if err := validateInjectionDescendantName(name); err != nil {
			return err
		}
		mode := entry.Type()
		displayPath := filepath.Join(srcDisplay, name)
		if mode&fs.ModeSymlink != 0 {
			log.Printf("workcell injection: skipping symlink under host-input source: %q", displayPath)
			continue
		}
		childMode, kind, err := classifyDirectMountChild(src, name)
		if err != nil {
			return fmt.Errorf("%w: %q", err, displayPath)
		}
		if kind == directMountSourceOther {
			continue
		}
		target := filepath.Join(dst, name)
		child, childMode, kind, err := openDirectMountChild(src, name, displayPath)
		if err != nil {
			if errors.Is(err, unix.ELOOP) || isSkippableDirectMountOpenError(err) {
				log.Printf("workcell injection: skipping non-regular entry under host-input source: %q", displayPath)
				continue
			}
			return err
		}
		switch kind {
		case directMountSourceDir:
			if err := state.reserve(target, "directory"); err != nil {
				child.Close()
				return err
			}
			if err := os.Mkdir(target, childMode); err != nil {
				child.Close()
				return err
			}
			if err := copyDirContentsWithState(child, displayPath, target, state, budget); err != nil {
				child.Close()
				return err
			}
			if err := child.Close(); err != nil {
				return err
			}
		case directMountSourceRegular:
			if err := state.reserve(target, "regular file"); err != nil {
				child.Close()
				return err
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				child.Close()
				return err
			}
			if err := copyOpenFileWithMode(child, target, displayPath, childMode, budget); err != nil {
				child.Close()
				return err
			}
			if err := child.Close(); err != nil {
				return err
			}
		default:
			if err := child.Close(); err != nil {
				return err
			}
		}
	}
	return nil
}

func copyFileWithMode(src, dst string, _ os.FileMode) error {
	in, sourceMode, kind, err := openDirectMountSource(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if kind != directMountSourceRegular {
		return fmt.Errorf("Direct input source is missing, not absolute, or not a regular file/directory: %s", src)
	}
	return copyOpenFileWithMode(in, dst, src, sourceMode, nil)
}

// copyOpenFileWithMode is the single choke point for every direct-mount file
// copy, so the injection input limits are charged here — before the destination
// is created, which keeps an over-limit input from leaving partial output.
//
// The reported size only pre-screens the input. A regular file can grow after
// the stat, and a pseudo-file can report an undersized st_size, so the copy
// itself stops one byte past the live allowance and removes partial output.
func copyOpenFileWithMode(in *os.File, dst, source string, mode os.FileMode, budget *injectionTreeBudget) error {
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if err := accountInjectionFileSize(info.Size(), source, budget); err != nil {
		return err
	}
	allowance := maxInjectionFileBytes
	if budget != nil {
		// accountInjectionFileSize already charged the reported size to this
		// file, so the live allowance adds it back to what the tree has left.
		if live := budget.remainingBytes() + info.Size(); live < allowance {
			allowance = live
		}
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL|unix.O_NOFOLLOW, mode)
	if err != nil {
		return err
	}
	written, err := io.Copy(out, io.LimitReader(in, allowance+1))
	if err == nil && written > allowance {
		err = fmt.Errorf("injection input %s exceeds the byte limit accounted for it of %d bytes", source, allowance)
	}
	if err == nil {
		err = out.Close()
	} else {
		out.Close()
	}
	if err != nil {
		_ = os.Remove(dst)
		return err
	}
	if budget != nil {
		// Charge what the copy actually read, not the stale reported size.
		budget.bytes += written - info.Size()
	}
	return os.Chmod(dst, mode)
}

type directMountSourceKind int

const (
	directMountSourceOther directMountSourceKind = iota
	directMountSourceRegular
	directMountSourceDir
)

func openDirectMountSource(src string) (*os.File, os.FileMode, directMountSourceKind, error) {
	cleanedSource := canonicalizeAllowedSystemPath(filepath.Clean(src))
	if !filepath.IsAbs(cleanedSource) {
		return nil, 0, directMountSourceOther, fmt.Errorf("Direct input source is missing, not absolute, or not a regular file/directory: %s", src)
	}
	fd, err := unix.Open(string(filepath.Separator), unix.O_RDONLY|unix.O_CLOEXEC|unix.O_DIRECTORY, 0)
	if err != nil {
		return nil, 0, directMountSourceOther, err
	}
	if cleanedSource != string(filepath.Separator) {
		components := strings.Split(strings.TrimPrefix(cleanedSource, string(filepath.Separator)), string(filepath.Separator))
		for index, component := range components {
			nextFD, err := unix.Openat(fd, component, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
			_ = unix.Close(fd)
			if err != nil {
				if errors.Is(err, unix.ELOOP) {
					return nil, 0, directMountSourceOther, fmt.Errorf("Direct input source must not be a symbolic link: %s", cleanedSource)
				}
				return nil, 0, directMountSourceOther, err
			}
			fd = nextFD
			if index < len(components)-1 {
				kind, _, err := classifyDirectMountFD(fd)
				if err != nil {
					_ = unix.Close(fd)
					return nil, 0, directMountSourceOther, err
				}
				if kind != directMountSourceDir {
					_ = unix.Close(fd)
					return nil, 0, directMountSourceOther, fmt.Errorf("Direct input source is missing, not absolute, or not a regular file/directory: %s", src)
				}
			}
		}
	}
	file := os.NewFile(uintptr(fd), cleanedSource)
	if file == nil {
		_ = unix.Close(fd)
		return nil, 0, directMountSourceOther, fmt.Errorf("Direct input source is missing, not absolute, or not a regular file/directory: %s", src)
	}
	kind, mode, err := classifyDirectMountFD(fd)
	if err != nil {
		file.Close()
		return nil, 0, directMountSourceOther, fmt.Errorf("%w: %s", err, cleanedSource)
	}
	if kind == directMountSourceOther {
		file.Close()
		return nil, 0, directMountSourceOther, fmt.Errorf("Direct input source is missing, not absolute, or not a regular file/directory: %s", src)
	}
	return file, mode, kind, nil
}

func openDirectMountChild(parent *os.File, name, displayPath string) (*os.File, os.FileMode, directMountSourceKind, error) {
	fd, err := unix.Openat(int(parent.Fd()), name, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, 0, directMountSourceOther, err
	}
	file := os.NewFile(uintptr(fd), displayPath)
	if file == nil {
		_ = unix.Close(fd)
		return nil, 0, directMountSourceOther, fmt.Errorf("Direct input source is missing, not absolute, or not a regular file/directory: %q", displayPath)
	}
	kind, mode, err := classifyDirectMountFD(fd)
	if err != nil {
		file.Close()
		return nil, 0, directMountSourceOther, fmt.Errorf("%w: %q", err, displayPath)
	}
	return file, mode, kind, nil
}

func classifyDirectMountChild(parent *os.File, name string) (os.FileMode, directMountSourceKind, error) {
	var stat unix.Stat_t
	if err := unix.Fstatat(int(parent.Fd()), name, &stat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return 0, directMountSourceOther, err
	}
	return classifyDirectMountStat(stat)
}

func classifyDirectMountFD(fd int) (directMountSourceKind, os.FileMode, error) {
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		return directMountSourceOther, 0, err
	}
	mode, kind, err := classifyDirectMountStat(stat)
	return kind, mode, err
}

// errMultiplyLinkedInjectionSource refuses a regular file with more than one
// hard link. The host credential denylist compares paths, so a second name
// for a file under ~/.ssh or ~/.vault-token would otherwise pass it.
var errMultiplyLinkedInjectionSource = errors.New("injection source must not be a file with more than one hard link; copy the file instead")

func classifyDirectMountStat(stat unix.Stat_t) (os.FileMode, directMountSourceKind, error) {
	modeBits := uint32(stat.Mode)
	mode := os.FileMode(modeBits & 0o777)
	switch modeBits & uint32(unix.S_IFMT) {
	case uint32(unix.S_IFREG):
		if uint64(stat.Nlink) != 1 {
			return mode, directMountSourceOther, errMultiplyLinkedInjectionSource
		}
		return mode, directMountSourceRegular, nil
	case uint32(unix.S_IFDIR):
		return mode, directMountSourceDir, nil
	default:
		return mode, directMountSourceOther, nil
	}
}

func isSkippableDirectMountOpenError(err error) bool {
	return errors.Is(err, unix.ENXIO) || errors.Is(err, unix.ENODEV)
}

// chmodRecursiveGoNoAccess strips group/other rwx bits from every entry under
// root, mirroring "chmod -R go-rwx".  Errors are returned to the caller; the
// bash original masked them with "|| true", which the caller can mimic.
//
// Uses entry.Info() from the DirEntry to avoid a second Stat per file.
func chmodRecursiveGoNoAccess(root string) error {
	return filepath.WalkDir(root, func(current string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			return infoErr
		}
		return os.Chmod(current, info.Mode().Perm()&^0o077)
	})
}
