package publishpr

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// ownGitDirectoryContext returns a context that runs the git of PATH with no
// Git configuration of the operator.
func ownGitDirectoryContext(t *testing.T) *BashContext {
	t.Helper()
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	return &BashContext{HostGitBin: gitBin, TrustedHostPath: os.Getenv("PATH"), RealHome: t.TempDir()}
}

func ownGitDirectoryRepo(t *testing.T, dir string) {
	t.Helper()
	cmd := exec.Command("git", "init", "-q", dir)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init %s: %v\n%s", dir, err, out)
	}
}

func resolvedTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestRequireOwnGitDirectoryAcceptsAGitDirectory(t *testing.T) {
	t.Parallel()
	ctx := ownGitDirectoryContext(t)
	workspace := filepath.Join(resolvedTempDir(t), "workspace")
	ownGitDirectoryRepo(t, workspace)
	if err := requireOwnGitDirectory(ctx, workspace); err != nil {
		t.Fatalf("requireOwnGitDirectory() = %v, want nil", err)
	}
}

// TestRequireOwnGitDirectoryRefusesARedirect: the session replaces .git with
// a .git file or a link to another repository of the operator. git follows
// both, so publication would write that repository.
func TestRequireOwnGitDirectoryRefusesARedirect(t *testing.T) {
	t.Parallel()
	ctx := ownGitDirectoryContext(t)
	for _, tc := range []struct {
		name  string
		plant func(t *testing.T, gitPath, operatorGitDir string)
	}{
		{"a .git file", func(t *testing.T, gitPath, operatorGitDir string) {
			if err := os.WriteFile(gitPath, []byte("gitdir: "+operatorGitDir+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"a .git link", func(t *testing.T, gitPath, operatorGitDir string) {
			if err := os.Symlink(operatorGitDir, gitPath); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := resolvedTempDir(t)
			operator := filepath.Join(root, "operator")
			ownGitDirectoryRepo(t, operator)
			workspace := filepath.Join(root, "workspace")
			ownGitDirectoryRepo(t, workspace)
			gitPath := filepath.Join(workspace, ".git")
			if err := os.RemoveAll(gitPath); err != nil {
				t.Fatal(err)
			}
			tc.plant(t, gitPath, filepath.Join(operator, ".git"))
			// git itself takes the redirect, so the check must not ask git
			// alone.
			out, err := exec.Command("git", "-C", workspace, "rev-parse", "--absolute-git-dir").Output()
			if err != nil || strings.TrimSpace(string(out)) != filepath.Join(operator, ".git") {
				t.Fatalf("git did not follow the redirect: %q %v", out, err)
			}
			err = requireOwnGitDirectory(ctx, workspace)
			if err == nil || !strings.Contains(err.Error(), "its own .git directory") {
				t.Fatalf("requireOwnGitDirectory() = %v, want a refusal", err)
			}
		})
	}
}

func TestRequireOwnGitDirectoryRefusesALinkedWorktree(t *testing.T) {
	t.Parallel()
	ctx := ownGitDirectoryContext(t)
	root := resolvedTempDir(t)
	main := filepath.Join(root, "main")
	ownGitDirectoryRepo(t, main)
	env := append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid")
	linked := filepath.Join(root, "linked")
	for _, args := range [][]string{
		{"-C", main, "commit", "-q", "--allow-empty", "--no-gpg-sign", "-m", "base"},
		{"-C", main, "worktree", "add", "-q", "-b", "linked", linked},
	} {
		cmd := exec.Command("git", args...)
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := requireOwnGitDirectory(ctx, linked); err == nil {
		t.Fatal("requireOwnGitDirectory(linked worktree) = nil, want a refusal")
	}
}

// TestRequireOwnGitDirectoryRefusesASubdirectory: a directory below the root
// of a repository has no .git directory of its own.
func TestRequireOwnGitDirectoryRefusesASubdirectory(t *testing.T) {
	t.Parallel()
	ctx := ownGitDirectoryContext(t)
	repo := filepath.Join(resolvedTempDir(t), "repo")
	ownGitDirectoryRepo(t, repo)
	sub := filepath.Join(repo, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := requireOwnGitDirectory(ctx, sub); err == nil {
		t.Fatal("requireOwnGitDirectory(subdirectory) = nil, want a refusal")
	}
}
