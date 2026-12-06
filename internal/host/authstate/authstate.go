// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package authstate

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"syscall"

	"github.com/omkhar/workcell/internal/pathutil"
)

var forbiddenCredentialSourceRoots = []string{
	".codex",
	".claude",
	".claude.json",
	".copilot",
	".gemini",
	".config/claude-code",
	".config/gh",
	".config/gcloud",
	".config/git",
	".config/github-copilot",
	".config/op",
	".cache/github-copilot",
	".ssh",
	".aws",
	".vault-token",
	".docker",
	".kube",
	".gnupg",
	".git-credentials",
	".mcp.json",
	".netrc",
	"Library/Keychains",
}

func RejectCredentialSource(source string, label string) error {
	if root, ok, err := ForbiddenCredentialSourceRoot(source); err != nil {
		return fmt.Errorf("cannot check host provider/auth state: %w", err)
	} else if ok {
		return fmt.Errorf("%s must not point inside host provider/auth state: %s", label, root)
	}
	return nil
}

func RejectCredentialDirectorySource(source string, label string) error {
	if root, ok, err := ForbiddenCredentialDirectorySourceRoot(source); err != nil {
		return fmt.Errorf("cannot check host provider/auth state: %w", err)
	} else if ok {
		return fmt.Errorf("%s must not include host provider/auth state: %s", label, root)
	}
	return nil
}

func ForbiddenCredentialSourceRoot(source string) (string, bool, error) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		if err != nil {
			return "", false, fmt.Errorf("get user home: %w", err)
		}
		return "", false, fmt.Errorf("get user home: empty path")
	}
	root, ok, err := forbiddenCredentialSourceRoot(source, home, hostPathComparisonCaseInsensitive())
	if err != nil || ok {
		return root, ok, err
	}
	return forbiddenCredentialSourceRootByIdentity(source, home, false)
}

func ForbiddenCredentialDirectorySourceRoot(source string) (string, bool, error) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		if err != nil {
			return "", false, fmt.Errorf("get user home: %w", err)
		}
		return "", false, fmt.Errorf("get user home: empty path")
	}
	root, ok, err := forbiddenCredentialDirectorySourceRoot(source, home, hostPathComparisonCaseInsensitive())
	if err != nil || ok {
		return root, ok, err
	}
	return forbiddenCredentialSourceRootByIdentity(source, home, true)
}

func forbiddenCredentialSourceRoot(source, home string, caseInsensitive bool) (string, bool, error) {
	var err error

	home, err = filepath.Abs(home)
	if err != nil {
		return "", false, fmt.Errorf("resolve user home: %w", err)
	}
	source, err = filepath.Abs(source)
	if err != nil {
		return "", false, fmt.Errorf("resolve source path: %w", err)
	}
	source = filepath.Clean(source)

	for _, rel := range forbiddenCredentialSourceRoots {
		root := filepath.Clean(filepath.Join(home, filepath.FromSlash(rel)))
		inside, err := pathutil.WithinOrEqual(root, source, caseInsensitive)
		if err != nil {
			return "", false, err
		}
		if inside {
			return root, true, nil
		}
	}
	return "", false, nil
}

func forbiddenCredentialDirectorySourceRoot(source, home string, caseInsensitive bool) (string, bool, error) {
	var err error

	home, err = filepath.Abs(home)
	if err != nil {
		return "", false, fmt.Errorf("resolve user home: %w", err)
	}
	source, err = filepath.Abs(source)
	if err != nil {
		return "", false, fmt.Errorf("resolve source path: %w", err)
	}
	source = filepath.Clean(source)

	for _, rel := range forbiddenCredentialSourceRoots {
		root := filepath.Clean(filepath.Join(home, filepath.FromSlash(rel)))
		inside, err := pathutil.WithinOrEqual(source, root, caseInsensitive)
		if err != nil {
			return "", false, err
		}
		if inside {
			return root, true, nil
		}
	}
	return "", false, nil
}

func hostPathComparisonCaseInsensitive() bool {
	switch runtime.GOOS {
	case "darwin", "windows":
		return true
	default:
		return false
	}
}

// forbiddenRoot is a denied root that exists on this host.
type forbiddenRoot struct {
	path string
	info os.FileInfo
}

// pathIdentity is one existing path in a source's chain of ancestors.
type pathIdentity struct {
	path string
	info os.FileInfo
}

// existingForbiddenRoots stats each denied root under home. A root that does
// not exist is skipped; any other error fails closed.
func existingForbiddenRoots(home string) ([]forbiddenRoot, error) {
	roots := []forbiddenRoot{}
	for _, rel := range forbiddenCredentialSourceRoots {
		root := filepath.Clean(filepath.Join(home, filepath.FromSlash(rel)))
		info, err := os.Stat(root) // hardened-fs-exempt: identity only, nothing is read; following a symlinked root finds the real auth state
		if pathMissing(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("stat %s: %w", root, err)
		}
		roots = append(roots, forbiddenRoot{path: root, info: info})
	}
	return roots, nil
}

// existingPathChain stats path and each of its ancestors, nearest first. A
// path that does not exist is skipped; any other error fails closed.
func existingPathChain(path string) ([]pathIdentity, error) {
	chain := []pathIdentity{}
	for current := path; ; current = filepath.Dir(current) {
		info, err := os.Stat(current) // hardened-fs-exempt: identity only, nothing is read; following a link is how a second path to a root is found
		switch {
		case err == nil:
			chain = append(chain, pathIdentity{path: current, info: info})
		case pathMissing(err):
		default:
			return nil, fmt.Errorf("stat %s: %w", current, err)
		}
		if parent := filepath.Dir(current); parent == current {
			return chain, nil
		}
	}
}

// forbiddenCredentialSourceRootByIdentity catches a second path to a denied
// root that the path comparison misses: a hard link to a file root, a bind
// mount, or a macOS firmlink such as /System/Volumes/Data/Users/<name>. It
// compares the existing roots with source and its existing ancestors by file
// identity. With directory set, it also refuses a source that is an ancestor
// of a root, because a directory copy would carry the root along.
func forbiddenCredentialSourceRootByIdentity(source, home string, directory bool) (string, bool, error) {
	home, err := filepath.Abs(home)
	if err != nil {
		return "", false, fmt.Errorf("resolve user home: %w", err)
	}
	source, err = filepath.Abs(source)
	if err != nil {
		return "", false, fmt.Errorf("resolve source path: %w", err)
	}
	source = filepath.Clean(source)
	roots, err := existingForbiddenRoots(home)
	if err != nil || len(roots) == 0 {
		return "", false, err
	}
	sourceChain, err := existingPathChain(source)
	if err != nil {
		return "", false, err
	}
	for _, root := range roots {
		for _, ancestor := range sourceChain {
			if os.SameFile(root.info, ancestor.info) {
				return root.path, true, nil
			}
		}
	}
	if !directory || len(sourceChain) == 0 || sourceChain[0].path != source {
		return "", false, nil
	}
	for _, root := range roots {
		rootChain, err := existingPathChain(root.path)
		if err != nil {
			return "", false, err
		}
		for _, ancestor := range rootChain {
			if os.SameFile(sourceChain[0].info, ancestor.info) {
				return root.path, true, nil
			}
		}
	}
	return "", false, nil
}

// pathMissing reports a stat error that means nothing is there: the path does
// not exist, or one of its parents is not a directory.
func pathMissing(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}
