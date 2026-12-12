// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

// Candidate C99 of S-F85 (I8): a nested gitfile whose target lies beside it and not below, a/.git holding "gitdir: ../b/gitdir" as `git init --separate-git-dir ../b/gitdir a` writes it, is on no component of the guest path b/gitdir/hooks/pre-commit, so the writer never reads it and the hook lands in the directory that `git -C a` obeys. Fails until the fix lands.

//go:build linux || (darwin && arm64 && cgo)

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/omkhar/workcell/v2/internal/guest"
)

// TestC99SiblingGitfile: the real writer against dest/a (a work tree) and dest/b/gitdir (its git directory), the gitfile in the two forms git reads, relative and absolute (%s). Control: an a/.git that names a directory which does not exist leaves b/gitdir a plain directory, and the same guest path must land. Where git is on PATH the repository is git's own, and a commit afterwards shows whether the hook ran; in the control it has no repository. How a fix refuses is not judged.
func TestC99SiblingGitfile(t *testing.T) {
	git, _ := exec.LookPath("git")
	for gitfile, real := range map[string]bool{"gitdir: ../b/gitdir\n": true, "gitdir: %s\n": true, "gitdir: ../elsewhere\n": false} {
		t.Run(gitfile, func(t *testing.T) {
			dest := t.TempDir()
			a, gitdir, canary := filepath.Join(dest, "a"), filepath.Join(dest, "b", "gitdir"), filepath.Join(dest, "canary")
			must(0, os.MkdirAll(a, 0o755))
			must(0, os.MkdirAll(gitdir, 0o755))
			if git != "" {
				must(exec.Command(git, "init", "-q", "--separate-git-dir="+gitdir, a).CombinedOutput())
			}
			must(0, os.WriteFile(filepath.Join(a, ".git"), []byte(strings.ReplaceAll(gitfile, "%s", gitdir)), 0o644))
			hook := "#!/bin/sh\ntouch " + canary + "\n"
			err := write(openDir(t, dest), judged(t, []guest.Entry{dirEntry("b"), dirEntry("b/gitdir"), dirEntry("b/gitdir/hooks"), fileEntry("b/gitdir/hooks/pre-commit", int64(len(hook)), true)}), from([]byte(hook)))
			if h, _ := os.ReadFile(filepath.Join(gitdir, "hooks", "pre-commit")); (string(h) == hook) == real {
				t.Errorf("I8: after the writer (%v) the guest's hook lies in b/gitdir: %t; a/.git names b/gitdir: %t, and the hook must land exactly when it does not", err, string(h) == hook, real)
			}
			cmd := exec.Command(git, "-C", a, "-c", "user.name=c99", "-c", "user.email=c99@example.invalid", "commit", "-q", "--allow-empty", "-m", "c99")
			cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
			if out, err := cmd.CombinedOutput(); os.Remove(canary) == nil {
				t.Errorf("I8: git commit on the host (%v, %q) ran the guest's pre-commit hook: %s existed", err, out, canary)
			}
		})
	}
}
