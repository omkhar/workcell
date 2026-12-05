// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package publishpr

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/omkhar/workcell/internal/cliexit"
)

// nestedRepositoryFixture is a workspace with a nested repository. arm makes
// the Git config of the nested repository name three programs that append to
// marker: a clean filter for the one file that it tracks, an upload-pack and a
// receive-pack. arm gives that file a time that is not the recorded one, so a
// git that enters the nested repository runs the filter. A git fetch or git
// push that recurses into the nested repository runs the other two. The
// .gitmodules file tells git to look into the nested repository and to fetch
// it, and a default from -c diff.ignoreSubmodules yields to it. The Git config
// of the workspace asks for recursion too.
type nestedRepositoryFixture struct {
	t         *testing.T
	workspace string
	nested    string
	marker    string
	args      []string
}

func newNestedRepositoryFixture(t *testing.T) *nestedRepositoryFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	// An empty HOME keeps the operator's Git config out of the fixture and of
	// the publication commands.
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	f := &nestedRepositoryFixture{
		t:         t,
		workspace: filepath.Join(root, "workspace"),
		marker:    filepath.Join(root, "nested-filter.marker"),
	}
	f.nested = filepath.Join(f.workspace, "nested")
	origin := filepath.Join(root, "origin.git")
	f.git(root, "init", "-q", "--bare", origin)
	f.git(root, "init", "-q", "-b", "main", f.workspace)
	f.write(filepath.Join(f.workspace, "README.md"), "base\n")
	f.git(f.workspace, "add", "README.md")
	f.git(f.workspace, "commit", "-q", "-m", "base")
	// A local origin keeps publication offline. It has no branch, so a
	// publication that gets as far as git fetch stops there.
	f.git(f.workspace, "remote", "add", "origin", origin)
	// Publication signs its commit. It must stop there, and without gpg.
	f.git(f.workspace, "config", "gpg.program", "false")
	f.git(f.workspace, "config", "user.name", "workcell-test")
	f.git(f.workspace, "config", "user.email", "workcell-test@example.com")
	f.git(root, "init", "-q", "-b", "main", f.nested)
	f.write(filepath.Join(f.nested, "tracked.txt"), "tracked\n")
	f.write(filepath.Join(f.nested, ".gitattributes"), "tracked.txt filter=nested\n")
	f.git(f.nested, "add", "tracked.txt", ".gitattributes")
	f.git(f.nested, "commit", "-q", "-m", "nested")
	f.write(filepath.Join(f.workspace, ".gitmodules"), "[submodule \"nested\"]\n\tpath = nested\n\turl = ./nested\n\tignore = none\n\tfetchRecurseSubmodules = true\n")
	f.args = []string{
		"--bash-root-dir=" + repoRoot,
		"--bash-workspace-root=" + f.workspace,
		"--bash-real-home=" + home,
		"--bash-trusted-host-path=/usr/bin:/bin:/opt/homebrew/bin:/usr/local/bin",
		"--workspace", f.workspace,
		"--branch", "feature/publish",
		"--title", "A title",
		"--commit-message", "A message",
	}
	return f
}

func (f *nestedRepositoryFixture) git(dir string, args ...string) string {
	f.t.Helper()
	full := append([]string{"-C", dir, "-c", "user.name=workcell-test", "-c", "user.email=workcell-test@example.com", "-c", "commit.gpgsign=false"}, args...)
	out, err := exec.Command("git", full...).CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// requirePlanGuards fails unless each publication git command of the dry-run
// plan stdout holds its guard as one argument, once, with no other spelling of
// the same option.
func requirePlanGuards(t *testing.T, stdout string) {
	t.Helper()
	for _, want := range []struct {
		command string
		guards  []string
	}{
		{"switch", []string{"--quiet", "--no-recurse-submodules"}},
		{"fetch", []string{"--no-recurse-submodules"}},
		{"push", []string{"--recurse-submodules=no"}},
	} {
		args := planGitCommand(t, stdout, want.command)
		for _, guard := range want.guards {
			count := 0
			for _, arg := range args {
				if arg == guard {
					count++
				}
			}
			if count != 1 {
				t.Errorf("git %s holds %q %d times, want 1: %q", want.command, guard, count, args)
			}
		}
		for _, arg := range args {
			if strings.HasPrefix(arg, "--recurse-submodules") && arg != "--recurse-submodules=no" ||
				strings.HasPrefix(arg, "--no-recurse-submodules") && arg != "--no-recurse-submodules" ||
				arg == "-q" || arg == "--no-quiet" || arg == "--progress" {
				t.Errorf("git %s holds %q, which can undo a guard: %q", want.command, arg, args)
			}
		}
	}
}

// gitMayFail runs git like git, and ignores its exit status.
func (f *nestedRepositoryFixture) gitMayFail(dir string, args ...string) {
	f.t.Helper()
	full := append([]string{"-C", dir}, args...)
	_ = exec.Command("git", full...).Run()
}

// planGitCommand returns the arguments after the subcommand of the one git
// command of the dry-run plan stdout whose subcommand is command. The fixture
// paths hold no character that the plan quotes.
func planGitCommand(t *testing.T, stdout, command string) []string {
	t.Helper()
	var found []string
	matches := 0
	for _, line := range strings.Split(stdout, "\n") {
		fields := strings.Fields(line)
		for i := 0; i+1 < len(fields); i++ {
			if fields[i] == "-C" && i+2 < len(fields) && fields[i+2] == command && filepath.Base(fields[0]) == "git" {
				found = fields[i+3:]
				matches++
				break
			}
		}
	}
	if matches != 1 {
		t.Fatalf("dry run plan holds %d git %s commands, want 1:\n%s", matches, command, stdout)
	}
	return found
}

func (f *nestedRepositoryFixture) write(path, content string) {
	f.t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// record puts the nested repository and the .gitmodules file into the Git
// index of the workspace. It uses update-index because git add prints a
// warning about an embedded repository.
func (f *nestedRepositoryFixture) record() {
	f.t.Helper()
	f.git(f.workspace, "add", ".gitmodules")
	f.git(f.workspace, "update-index", "--add", "--cacheinfo", "160000,"+f.git(f.nested, "rev-parse", "HEAD")+",nested")
}

// signCommits makes the commit of publication pass: a stand-in for gpg signs
// it. Publication then stops at git fetch, because origin has no base branch.
func (f *nestedRepositoryFixture) signCommits() {
	f.t.Helper()
	signer := filepath.Join(filepath.Dir(f.workspace), "signer")
	f.write(signer, "#!/bin/sh\ncat >/dev/null\nprintf '\\n[GNUPG:] SIG_CREATED D 1 8 00 1 X\\n' >&2\nprintf -- '-----BEGIN PGP SIGNATURE-----\\n\\nstand-in\\n-----END PGP SIGNATURE-----\\n'\n")
	if err := os.Chmod(signer, 0o755); err != nil {
		f.t.Fatal(err)
	}
	f.git(f.workspace, "config", "gpg.program", signer)
}

// requireIndexMatchesHead fails unless the Git index of the workspace holds
// the tree of HEAD: publication installs the index that it committed.
func (f *nestedRepositoryFixture) requireIndexMatchesHead() {
	f.t.Helper()
	if tree, head := f.git(f.workspace, "write-tree"), f.git(f.workspace, "rev-parse", "HEAD^{tree}"); tree != head {
		f.t.Fatalf("the Git index of the workspace holds tree %s, want the tree %s of HEAD", tree, head)
	}
}

// arm is the last step of a fixture: no fixture command may read the nested
// work tree after it, because that git would run the filter.
func (f *nestedRepositoryFixture) arm() {
	f.t.Helper()
	f.git(f.workspace, "config", "submodule.recurse", "true")
	f.git(f.workspace, "config", "push.recurseSubmodules", "on-demand")
	nowhere := filepath.Join(filepath.Dir(f.workspace), "nowhere.git")
	f.git(f.nested, "config", "remote.origin.url", nowhere)
	f.git(f.nested, "config", "remote.origin.uploadpack", "echo upload-pack >>"+bashQuote(f.marker)+"; exit 1;")
	f.git(f.nested, "config", "remote.origin.receivepack", "echo receive-pack >>"+bashQuote(f.marker)+"; exit 1;")
	f.git(f.nested, "config", "filter.nested.clean", "tee -a "+bashQuote(f.marker))
	// Git reads a tracked file again when its time is not the recorded one.
	stale := time.Date(2001, time.January, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(f.nested, "tracked.txt"), stale, stale); err != nil {
		f.t.Fatal(err)
	}
	if f.filterRan() {
		f.t.Fatal("fixture: the clean filter of the nested repository ran before publish-pr did")
	}
}

func (f *nestedRepositoryFixture) filterRan() bool {
	f.t.Helper()
	_, err := os.Stat(f.marker)
	if err != nil && !os.IsNotExist(err) {
		f.t.Fatal(err)
	}
	return err == nil
}

// publish runs publish-pr on the workspace, as a dry run or as a publication.
// A publication needs a trusted gh. No case gets as far as its first gh
// command, so true stands in for gh.
func (f *nestedRepositoryFixture) publish(dryRun bool) (stdout, stderr string, err error) {
	f.t.Helper()
	args := append([]string{}, f.args...)
	if dryRun {
		args = append(args, "--dry-run")
	} else {
		stub := ""
		for _, candidate := range []string{"/usr/bin/true", "/bin/true"} {
			if isExecutable(candidate) {
				stub = candidate
				break
			}
		}
		if stub == "" {
			f.t.Fatal("fixture: found no true in /usr/bin or /bin to stand in for gh")
		}
		args = append(args, "--gh-bin", stub)
	}
	var out, errOut bytes.Buffer
	err = PublishPRMain(args, nil, &out, &errOut)
	return out.String(), errOut.String(), err
}

// requireFilterDidNotRun fails when publish-pr let git run the clean filter of
// the nested repository. Then it runs the control: a plain git status must run
// that filter, or the fixture proves nothing.
func (f *nestedRepositoryFixture) requireFilterDidNotRun(what string) {
	f.t.Helper()
	if f.filterRan() {
		f.t.Fatalf("%s ran the clean filter of the nested repository", what)
	}
	f.git(f.workspace, "status", "--short")
	if !f.filterRan() {
		f.t.Fatal("control: a plain git status did not run the clean filter of the nested repository")
	}
}

// TestPublishPRDoesNotRunNestedRepositoryFilter runs publish-pr on a workspace
// whose Git index records a nested repository. For such an entry, git status,
// git add and git switch start a second git in the nested repository, and that
// git runs the clean filter that the config of the nested repository names.
// publish-pr turns off no program of that config, so these three commands must
// stay out of the nested repository: the status of a dry run, and the add and
// the switch of a publication.
func TestPublishPRDoesNotRunNestedRepositoryFilter(t *testing.T) {
	for _, existing := range []bool{false, true} {
		name := "dry run plan for a new branch"
		if existing {
			name = "dry run plan for a branch that exists"
		}
		t.Run(name, func(t *testing.T) {
			f := newNestedRepositoryFixture(t)
			if existing {
				f.git(f.workspace, "switch", "-q", "-c", "feature/publish")
			}
			f.record()
			if existing {
				f.git(f.workspace, "commit", "-q", "-m", "record the nested repository")
			}
			stdout, stderr, err := f.publish(true)
			if err != nil {
				t.Fatalf("dry run: err = %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
			}
			if switchArgs := planGitCommand(t, stdout, "switch"); slices.Contains(switchArgs, "-c") == existing {
				t.Fatalf("git switch of the plan: %q, want -c only for a new branch", switchArgs)
			}
			requirePlanGuards(t, stdout)
		})
	}
	t.Run("dry run", func(t *testing.T) {
		f := newNestedRepositoryFixture(t)
		// Without a recorded nested repository the plan stages with git add -A
		// and nothing more.
		stdout, stderr, err := f.publish(true)
		if err != nil || !strings.Contains(stdout, " add -A \n") || strings.Contains(stdout, "update-index") {
			t.Fatalf("dry run without a recorded nested repository: err = %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
		}
		f.record()
		f.arm()
		stdout, stderr, err = f.publish(true)
		if err != nil {
			t.Fatalf("dry run: err = %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
		}
		for _, want := range []string{
			` add -A -- :\(top\) :\(exclude,literal\)nested ` + "\n",
			" update-index --add --remove -- nested \n",
		} {
			if !strings.Contains(stdout, want) {
				t.Errorf("dry run plan does not hold %q:\n%s", want, stdout)
			}
		}
		f.requireFilterDidNotRun("the dry run")
	})

	t.Run("publication to a new branch", func(t *testing.T) {
		f := newNestedRepositoryFixture(t)
		f.record()
		f.git(f.workspace, "commit", "-q", "-m", "record the nested repository")
		f.write(filepath.Join(f.workspace, "README.md"), "changed\n")
		f.signCommits()
		f.arm()
		// The commit of the nested repository is the recorded one, so git add
		// -A would look into the nested repository.
		_, stderr, err := f.publish(false)
		if err == nil || !strings.Contains(stderr, "refs/heads/main") {
			t.Fatalf("publication did not stop at git fetch: err = %v\nstderr: %s", err, stderr)
		}
		if committed := f.git(f.workspace, "diff", "--name-only", "HEAD~1", "HEAD"); committed != "README.md" {
			t.Fatalf("publication committed %q, want README.md\nstderr: %s", committed, stderr)
		}
		f.requireIndexMatchesHead()
		f.requireFilterDidNotRun("the publication")
	})

	t.Run("publication of a new commit of the nested repository", func(t *testing.T) {
		f := newNestedRepositoryFixture(t)
		f.record()
		f.git(f.workspace, "commit", "-q", "-m", "record the nested repository")
		f.git(f.nested, "commit", "-q", "--allow-empty", "-m", "a new commit")
		want := f.git(f.nested, "rev-parse", "HEAD")
		f.signCommits()
		f.arm()
		// Nothing else changed: publish-pr must see the new commit as a change
		// and must commit it.
		_, stderr, err := f.publish(false)
		if err == nil || !strings.Contains(stderr, "refs/heads/main") {
			t.Fatalf("publication did not stop at git fetch: err = %v\nstderr: %s", err, stderr)
		}
		if entry := f.git(f.workspace, "ls-tree", "HEAD", "nested"); entry != "160000 commit "+want+"\tnested" {
			t.Fatalf("publication committed %q for the nested repository, want commit %s\nstderr: %s", entry, want, stderr)
		}
		f.requireIndexMatchesHead()
		f.requireFilterDidNotRun("the publication")
	})

	t.Run("publication that fetches the base branch", func(t *testing.T) {
		f := newNestedRepositoryFixture(t)
		f.git(f.workspace, "push", "-q", "origin", "main")
		f.git(f.workspace, "switch", "-q", "-c", "feature/publish")
		f.record()
		f.git(f.workspace, "commit", "-q", "-m", "record the nested repository")
		f.arm()
		// The work tree is clean, so publish-pr publishes the commits of the
		// branch. Its git fetch finds the base branch, and the check of the
		// commit signatures stops it.
		_, stderr, err := f.publish(false)
		if err == nil {
			t.Fatal("publication passed the check of the commit signatures, which the fixture makes fail")
		}
		if f.git(f.workspace, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/main") == "" {
			t.Fatalf("publication did not fetch the base branch: err = %v\nstderr: %s", err, stderr)
		}
		if f.filterRan() {
			t.Fatal("the publication ran a program of the Git config of the nested repository")
		}
		// Control: a git fetch that recurses runs the upload-pack of the nested
		// repository.
		f.gitMayFail(f.workspace, "fetch", "--no-tags", "origin", "+refs/heads/main:refs/remotes/origin/main")
		if !f.filterRan() {
			t.Fatal("control: a plain git fetch did not run the upload-pack of the nested repository")
		}
	})

	t.Run("publication while the session records a nested repository", func(t *testing.T) {
		f := newNestedRepositoryFixture(t)
		f.git(f.workspace, "add", ".gitmodules")
		f.git(f.workspace, "commit", "-q", "-m", "gitmodules")
		f.write(filepath.Join(f.workspace, "README.md"), "changed\n")
		f.signCommits()
		f.arm()
		// The session writes the Git index of the workspace after publish-pr
		// listed its nested repositories. A git add that reads that index
		// enters the nested repository.
		nestedHead := f.git(f.nested, "rev-parse", "HEAD")
		beforeStaging = func() {
			out, err := exec.Command("git", "-C", f.workspace, "update-index", "--add", "--cacheinfo", "160000,"+nestedHead+",nested").CombinedOutput()
			if err != nil {
				t.Errorf("record the nested repository: %v\n%s", err, out)
			}
		}
		t.Cleanup(func() { beforeStaging = nil })
		_, stderr, err := f.publish(false)
		if err == nil || !strings.Contains(stderr, "refs/heads/main") {
			t.Fatalf("publication did not stop at git fetch: err = %v\nstderr: %s", err, stderr)
		}
		f.requireFilterDidNotRun("the publication")
	})

	t.Run("a nested repository that the excludes miss", func(t *testing.T) {
		f := newNestedRepositoryFixture(t)
		f.record()
		f.arm()
		// On macOS git can change the bytes of an exclude, and then it misses
		// the path. A stage command with no exclude misses it the same way.
		env := &PublishEnv{Path: "/usr/bin:/bin:/usr/local/bin:/opt/homebrew/bin", Home: os.Getenv("HOME")}
		gitBin, err := exec.LookPath("git")
		if err != nil {
			t.Fatal(err)
		}
		publishGitCmd := []string{gitBin, "-c", "core.hooksPath=/dev/null", "-C", f.workspace}
		missed := [][]string{slices.Concat(publishGitCmd, []string{"add", "-A"})}
		var exitErr *cliexit.ExitCodeError
		if err := requireNestedRepositoriesExcluded(f.workspace, env, missed); !errors.As(err, &exitErr) || exitErr.Code != 2 || !strings.Contains(exitErr.Message, "nested") {
			t.Fatalf("stage commands that miss the nested repository: err = %v, want the refusal", err)
		}
		if err := requireNestedRepositoriesExcluded(f.workspace, env, stageWorktreeCommands(publishGitCmd, []string{"nested"})); err != nil {
			t.Fatalf("stage commands that exclude the nested repository: %v", err)
		}
		f.requireFilterDidNotRun("the check of the excludes")
	})

	t.Run("publication of a branch that exists", func(t *testing.T) {
		f := newNestedRepositoryFixture(t)
		f.git(f.workspace, "switch", "-q", "-c", "feature/publish")
		f.record()
		f.git(f.workspace, "commit", "-q", "-m", "record the nested repository")
		f.arm()
		// The work tree is clean, so publish-pr publishes the commits of the
		// branch. It gets as far as git fetch, which finds no base branch.
		_, stderr, err := f.publish(false)
		if err == nil || !strings.Contains(stderr, "refs/heads/main") {
			t.Fatalf("publication did not stop at git fetch: err = %v\nstderr: %s", err, stderr)
		}
		f.requireFilterDidNotRun("the publication")
	})
}
