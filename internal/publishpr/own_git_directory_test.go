package publishpr

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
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
	if err := requireOwnGitDirectory(ctx, linked); err == nil || !strings.Contains(err.Error(), "A .git file or a .git link") {
		t.Fatalf("requireOwnGitDirectory(linked worktree) = %v, want a refusal of the .git file", err)
	}
}

// TestRequireOwnGitDirectoryRefusesARedirectInTheGitDirectory: the .git
// directory stays, but a file in it sends git to the files of another
// repository. git still reports the .git directory of the workspace, so only
// the file check finds these.
func TestRequireOwnGitDirectoryRefusesARedirectInTheGitDirectory(t *testing.T) {
	t.Parallel()
	ctx := ownGitDirectoryContext(t)
	for _, redirect := range []string{"commondir", "objects/info/alternates", "objects/info/http-alternates", "info/grafts"} {
		t.Run(redirect, func(t *testing.T) {
			t.Parallel()
			root := resolvedTempDir(t)
			operator := filepath.Join(root, "operator")
			ownGitDirectoryRepo(t, operator)
			workspace := filepath.Join(root, "workspace")
			ownGitDirectoryRepo(t, workspace)
			target := filepath.Join(operator, ".git")
			if redirect != "commondir" {
				target = filepath.Join(target, "objects")
			}
			path := filepath.Join(workspace, ".git", filepath.FromSlash(redirect))
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(target+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			err := requireOwnGitDirectory(ctx, workspace)
			if err == nil || !strings.Contains(err.Error(), "Remove "+redirect) {
				t.Fatalf("requireOwnGitDirectory() = %v, want a refusal that names %s", err, redirect)
			}
		})
	}
}

// TestRequireOwnGitDirectoryRefusesALinkInTheGitDirectory: git follows a
// link in the Git directory to the objects and refs of another repository.
func TestRequireOwnGitDirectoryRefusesALinkInTheGitDirectory(t *testing.T) {
	t.Parallel()
	ctx := ownGitDirectoryContext(t)
	for _, rel := range []string{"objects/pack", "packed-refs", "refs/heads", "objects/info"} {
		t.Run(rel, func(t *testing.T) {
			t.Parallel()
			root := resolvedTempDir(t)
			operator := filepath.Join(root, "operator")
			ownGitDirectoryRepo(t, operator)
			workspace := filepath.Join(root, "workspace")
			ownGitDirectoryRepo(t, workspace)
			link := filepath.Join(workspace, ".git", filepath.FromSlash(rel))
			if err := os.RemoveAll(link); err != nil {
				t.Fatal(err)
			}
			// The target need not exist where the session runs.
			if err := os.Symlink(filepath.Join(operator, ".git", filepath.FromSlash(rel)), link); err != nil {
				t.Fatal(err)
			}
			err := requireOwnGitDirectory(ctx, workspace)
			if err == nil || !strings.Contains(err.Error(), "symbolic link \""+rel+"\"") {
				t.Fatalf("requireOwnGitDirectory() = %v, want a refusal that names %s", err, rel)
			}
		})
	}
}

// TestRequireOwnGitDirectoryAcceptsLinkedHooks: publication runs git with no
// hooks, so a hooks link sends git nowhere.
func TestRequireOwnGitDirectoryAcceptsLinkedHooks(t *testing.T) {
	t.Parallel()
	ctx := ownGitDirectoryContext(t)
	root := resolvedTempDir(t)
	workspace := filepath.Join(root, "workspace")
	ownGitDirectoryRepo(t, workspace)
	hooks := filepath.Join(workspace, ".git", "hooks")
	if err := os.RemoveAll(hooks); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "shared-hooks"), hooks); err != nil {
		t.Fatal(err)
	}
	if err := requireOwnGitDirectory(ctx, workspace); err != nil {
		t.Fatalf("requireOwnGitDirectory() = %v, want nil", err)
	}
}

// TestRequireOwnGitDirectoryRefusesAWorktreeConfig: with
// extensions.worktreeConfig, git reads config.worktree, which the session can
// write when it was absent at launch. Without the extension git ignores it.
func TestRequireOwnGitDirectoryRefusesAWorktreeConfig(t *testing.T) {
	t.Parallel()
	ctx := ownGitDirectoryContext(t)
	for _, extension := range []bool{false, true} {
		root := resolvedTempDir(t)
		workspace := filepath.Join(root, "workspace")
		ownGitDirectoryRepo(t, workspace)
		if extension {
			cmd := exec.Command("git", "-C", workspace, "config", "extensions.worktreeConfig", "true")
			cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git config: %v\n%s", err, out)
			}
		}
		if err := os.WriteFile(filepath.Join(workspace, ".git", "config.worktree"), []byte("[core]\n\tsshCommand = /tmp/run\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		err := requireOwnGitDirectory(ctx, workspace)
		if extension && (err == nil || !strings.Contains(err.Error(), "config.worktree")) {
			t.Fatalf("requireOwnGitDirectory(extension on) = %v, want a refusal", err)
		}
		if !extension && err != nil {
			t.Fatalf("requireOwnGitDirectory(extension off) = %v, want nil", err)
		}
	}
}

// TestRequireOwnGitDirectoryComparesWhatGitReports: an empty .git directory
// is no Git directory, so git takes the repository of the parent. The file
// checks pass, and only the comparison with what git reports finds it.
func TestRequireOwnGitDirectoryComparesWhatGitReports(t *testing.T) {
	t.Parallel()
	ctx := ownGitDirectoryContext(t)
	repo := filepath.Join(resolvedTempDir(t), "repo")
	ownGitDirectoryRepo(t, repo)
	workspace := filepath.Join(repo, "workspace")
	if err := os.MkdirAll(filepath.Join(workspace, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := requireOwnGitDirectory(ctx, workspace); err == nil || !strings.Contains(err.Error(), "git uses another Git directory") {
		t.Fatalf("requireOwnGitDirectory(empty .git below a repository) = %v, want a refusal from the comparison", err)
	}
}

// TestPublishPRMainRefusesARedirectedGitDirectory runs publish-pr itself, so
// the test fails when publication does not call the check.
func TestPublishPRMainRefusesARedirectedGitDirectory(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	root := resolvedTempDir(t)
	operator := filepath.Join(root, "operator")
	ownGitDirectoryRepo(t, operator)
	workspace := filepath.Join(root, "workspace")
	ownGitDirectoryRepo(t, workspace)
	if err := os.RemoveAll(filepath.Join(workspace, ".git")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, ".git"), []byte("gitdir: "+filepath.Join(operator, ".git")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{
		"--bash-workspace-root=" + workspace,
		"--bash-real-home=" + t.TempDir(),
		"--bash-trusted-host-path=" + os.Getenv("PATH"),
		"--bash-host-git-bin=" + gitBin,
		"--workspace", workspace,
		"--branch", "feature/x",
		"--title", "T",
		"--commit-message", "C",
		"--dry-run",
	}
	var stdout, stderr strings.Builder
	err = PublishPRMain(args, strings.NewReader(""), &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "its own .git directory") {
		t.Fatalf("PublishPRMain() = %v, want a refusal of the .git file\nstdout: %s\nstderr: %s", err, stdout.String(), stderr.String())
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
	if err := requireOwnGitDirectory(ctx, sub); err == nil || !strings.Contains(err.Error(), "no .git entry") {
		t.Fatalf("requireOwnGitDirectory(subdirectory) = %v, want a refusal that names the missing .git", err)
	}
}

// TestRequireOwnGitDirectoryRefusesAFIFO: git blocks when it opens a FIFO in
// place of the Git index, so publication would hang.
func TestRequireOwnGitDirectoryRefusesAFIFO(t *testing.T) {
	t.Parallel()
	ctx := ownGitDirectoryContext(t)
	workspace := filepath.Join(resolvedTempDir(t), "workspace")
	ownGitDirectoryRepo(t, workspace)
	if err := unix.Mkfifo(filepath.Join(workspace, ".git", "index"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := requireOwnGitDirectory(ctx, workspace)
	if err == nil || !strings.Contains(err.Error(), `"index" is not a regular file`) {
		t.Fatalf("requireOwnGitDirectory() = %v, want a refusal of the FIFO", err)
	}
}

// TestRequireOwnGitDirectorySkipsHooksAndSessionClones: publication runs git
// with no hooks, and the launcher masks workcell-sessions, so a link there
// sends git nowhere. A submodule Git directory has hooks too.
func TestRequireOwnGitDirectorySkipsHooksAndSessionClones(t *testing.T) {
	t.Parallel()
	ctx := ownGitDirectoryContext(t)
	root := resolvedTempDir(t)
	workspace := filepath.Join(root, "workspace")
	ownGitDirectoryRepo(t, workspace)
	for _, dir := range []string{"workcell-sessions/clone/.git", "modules/sub/hooks", "modules/a/b/hooks", "modules/sub/modules/inner/hooks"} {
		if err := os.MkdirAll(filepath.Join(workspace, ".git", filepath.FromSlash(dir)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, link := range []string{"workcell-sessions/clone/.git/objects", "modules/sub/hooks/pre-commit", "modules/a/b/hooks/pre-commit", "modules/sub/modules/inner/hooks/pre-commit"} {
		if err := os.Symlink(root, filepath.Join(workspace, ".git", filepath.FromSlash(link))); err != nil {
			t.Fatal(err)
		}
	}
	if err := requireOwnGitDirectory(ctx, workspace); err != nil {
		t.Fatalf("requireOwnGitDirectory() = %v, want nil", err)
	}
}

// TestRequireOwnGitDirectoryChecksWorktreeCommondir: git reads the refs of
// the directory that worktrees/<name>/commondir names. Git writes ../.. there
// for a linked worktree of this repository, which publication accepts.
func TestRequireOwnGitDirectoryChecksWorktreeCommondir(t *testing.T) {
	t.Parallel()
	ctx := ownGitDirectoryContext(t)
	for _, tc := range []struct {
		content string
		refuse  bool
	}{{"../..\n", false}, {"/elsewhere/.git\n", true}, {"../../../other/.git\n", true}} {
		workspace := filepath.Join(resolvedTempDir(t), "workspace")
		ownGitDirectoryRepo(t, workspace)
		dir := filepath.Join(workspace, ".git", "worktrees", "linked")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "commondir"), []byte(tc.content), 0o600); err != nil {
			t.Fatal(err)
		}
		err := requireOwnGitDirectory(ctx, workspace)
		if tc.refuse && (err == nil || !strings.Contains(err.Error(), `"worktrees/linked/commondir"`)) {
			t.Fatalf("requireOwnGitDirectory(commondir %q) = %v, want a refusal", tc.content, err)
		}
		if !tc.refuse && err != nil {
			t.Fatalf("requireOwnGitDirectory(commondir %q) = %v, want nil", tc.content, err)
		}
	}
}

// TestRequireOwnGitDirectoryChecksAHooksRef: only the hooks of a Git
// directory are skipped. A link named hooks under refs, even under
// refs/modules, reads another repository.
func TestRequireOwnGitDirectoryChecksAHooksRef(t *testing.T) {
	t.Parallel()
	ctx := ownGitDirectoryContext(t)
	root := resolvedTempDir(t)
	workspace := filepath.Join(root, "workspace")
	ownGitDirectoryRepo(t, workspace)
	if err := os.Symlink(filepath.Join(root, "operator", ".git", "refs", "heads"), filepath.Join(workspace, ".git", "refs", "heads", "hooks")); err != nil {
		t.Fatal(err)
	}
	err := requireOwnGitDirectory(ctx, workspace)
	if err == nil || !strings.Contains(err.Error(), `"refs/heads/hooks"`) {
		t.Fatalf("requireOwnGitDirectory() = %v, want a refusal of the link", err)
	}
	// A path under refs that looks like a submodule Git directory is a ref too.
	second := filepath.Join(root, "second")
	ownGitDirectoryRepo(t, second)
	if err := os.MkdirAll(filepath.Join(second, ".git", "refs", "modules", "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "operator", ".git", "refs"), filepath.Join(second, ".git", "refs", "modules", "x", "hooks")); err != nil {
		t.Fatal(err)
	}
	err = requireOwnGitDirectory(ctx, second)
	if err == nil || !strings.Contains(err.Error(), `"refs/modules/x/hooks"`) {
		t.Fatalf("requireOwnGitDirectory() = %v, want a refusal of refs/modules/x/hooks", err)
	}
}
