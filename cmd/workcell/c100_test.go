// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

// Candidate C100 of S-1024 (I8): a linked worktree tree/ whose gitfile names b/gitdir/worktrees/tree, as `git worktree add` writes it, is the only .git of the destination that leads into it; the writer refuses that one directory and never reads the commondir (../..) that git follows from it to b/gitdir, so the guest's b/gitdir/hooks/pre-commit lands in the hooks that `git -C tree` obeys. Fails until the fix lands.

//go:build linux || (darwin && arm64 && cgo)

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/omkhar/workcell/v2/internal/guest"
)

// TestC100LinkedWorktree: the real writer against dest/tree (a linked worktree) and dest/b/gitdir, bare or the git directory of a main work tree beyond the destination (git init --separate-git-dir). Where git is on PATH the layout is git's own, tree/.git included, and a commit afterwards shows whether the hook ran; without git the two directories and the gitfile are written as git writes them. Control: a tree/.git that names a directory which does not exist leaves b/gitdir a plain directory, and the same guest path must land. How a fix refuses is not judged.
func TestC100LinkedWorktree(t *testing.T) {
	git, _ := exec.LookPath("git")
	run := func(args ...string) ([]byte, error) {
		cmd := exec.Command(git, args...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		return cmd.CombinedOutput()
	}
	for name, arm := range map[string]struct{ outside, real bool }{"bare": {false, true}, "main work tree outside": {true, true}, "control": {false, false}} {
		t.Run(name, func(t *testing.T) {
			dest := t.TempDir()
			tree, gitdir, canary := filepath.Join(dest, "tree"), filepath.Join(dest, "b", "gitdir"), filepath.Join(dest, "canary")
			flag, dir := "--bare", gitdir
			if arm.outside {
				flag, dir = "--separate-git-dir="+gitdir, filepath.Join(t.TempDir(), "main")
			}
			must(0, os.MkdirAll(filepath.Join(dest, "b"), 0o755))
			if git == "" {
				must(0, os.MkdirAll(filepath.Join(gitdir, "worktrees", "tree"), 0o755))
				must(0, os.WriteFile(filepath.Join(gitdir, "worktrees", "tree", "commondir"), []byte("../..\n"), 0o644))
				must(0, os.MkdirAll(tree, 0o755))
			} else {
				must(run("init", "-q", flag, dir))
				must(run("--git-dir="+gitdir, "worktree", "add", "-q", tree)) // tree/.git: "gitdir: <gitdir>/worktrees/tree"; <gitdir>/worktrees/tree/commondir: "../.."
			}
			if gitfile := map[bool]string{true: "gitdir: " + filepath.Join(gitdir, "worktrees", "tree") + "\n", false: "gitdir: ../elsewhere\n"}[arm.real]; git == "" || !arm.real {
				must(0, os.WriteFile(filepath.Join(tree, ".git"), []byte(gitfile), 0o644))
			}
			cfg, hook := "[core]\n\thooksPath = "+filepath.Join(dest, "b", "hp")+"\n", "#!/bin/sh\ntouch "+canary+"\n"
			err := write(openDir(t, dest), judged(t, []guest.Entry{dirEntry("b"), dirEntry("b/gitdir"), fileEntry("b/gitdir/config", int64(len(cfg)), false), dirEntry("b/hp"), fileEntry("b/hp/pre-commit", int64(len(hook)), true), dirEntry("b/gitdir/hooks"), fileEntry("b/gitdir/hooks/pre-commit", int64(len(hook)), true)}), from([]byte(cfg+hook+hook)))
			if h, _ := os.ReadFile(filepath.Join(gitdir, "hooks", "pre-commit")); (string(h) == hook) == arm.real {
				t.Errorf("I8: after the writer (%v) the guest's hook lies in b/gitdir: %t; tree/.git leads into b/gitdir: %t, and the hook must land exactly when it does not", err, string(h) == hook, arm.real)
			}
			if c, _ := os.ReadFile(filepath.Join(gitdir, "config")); (string(c) == cfg) == arm.real {
				t.Errorf("I8: after the writer (%v) the guest's config, core.hooksPath, lies in b/gitdir: %t; tree/.git leads into b/gitdir: %t, and it must land exactly when it does not", err, string(c) == cfg, arm.real)
			}
			if out, err := run("-C", tree, "-c", "user.name=c100", "-c", "user.email=c100@example.invalid", "commit", "-q", "--allow-empty", "-m", "c100"); os.Remove(canary) == nil {
				t.Errorf("I8: git commit on the host (%v, %q) ran the guest's pre-commit hook: %s existed", err, out, canary)
			}
		})
	}
}
