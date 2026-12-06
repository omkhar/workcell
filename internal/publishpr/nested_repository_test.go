// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package publishpr

import (
	"bytes"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/omkhar/workcell/internal/bashquote"
	"github.com/omkhar/workcell/internal/cliexit"
	"golang.org/x/sys/unix"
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
	// CI sets GIT_CONFIG_GLOBAL=/dev/null, and a test that writes the operator
	// config needs the file in HOME, where git looks without the variable.
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, ".gitconfig"))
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

// planWords splits one command line of the dry-run plan into the words that
// bash reads from it. The plan quotes each word as printf %q does, and a
// path of the test can hold spaces and other bytes that bash quotes. Only
// command lines, which start with two spaces, are read: the KEY=VALUE header
// is not quoted for bash.
func planWords(t *testing.T, line string) []string {
	t.Helper()
	if !strings.HasPrefix(line, "  ") || strings.TrimSpace(line) == "" {
		return nil
	}
	out, err := exec.Command("bash", "-c", "printf '%s\\0' "+strings.TrimSpace(line)).Output()
	if err != nil {
		t.Fatalf("bash could not read the plan line %q: %v", line, err)
	}
	return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
}

// planGitCommand returns the arguments after the subcommand of the one git
// command of the dry-run plan stdout whose subcommand is command.
func planGitCommand(t *testing.T, stdout, command string) []string {
	t.Helper()
	var found []string
	matches := 0
	for _, line := range strings.Split(stdout, "\n") {
		fields := planWords(t, line)
		// A command on the copy of the Git index starts with env.
		if len(fields) > 2 && fields[0] == "env" && strings.HasPrefix(fields[1], "GIT_INDEX_FILE=") {
			fields = fields[2:]
		}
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
	f.git(f.nested, "config", "remote.origin.uploadpack", "echo upload-pack >>"+bashquote.Quote(f.marker)+"; exit 1;")
	f.git(f.nested, "config", "remote.origin.receivepack", "echo receive-pack >>"+bashquote.Quote(f.marker)+"; exit 1;")
	f.git(f.nested, "config", "filter.nested.clean", "tee -a "+bashquote.Quote(f.marker))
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
		// The stage commands and the commit use the copy of the Git index, and
		// the commit never reports the status of the work tree.
		for _, command := range []string{"add", "update-index", "commit"} {
			line := ""
			for _, l := range strings.Split(stdout, "\n") {
				if strings.Contains(l, " "+command+" ") {
					line = l
				}
			}
			fields := planWords(t, line)
			if len(fields) < 5 || fields[0] != "env" || !strings.HasPrefix(fields[1], "GIT_INDEX_FILE=") || fields[3] != "-c" || fields[4] != "core.splitIndex=false" {
				t.Errorf("git %s of the plan does not use the copy of the Git index: %q", command, line)
			}
		}
		allowEmpty := 0
		for _, arg := range planGitCommand(t, stdout, "commit") {
			if strings.Contains(arg, "allow-empty") {
				allowEmpty++
				if arg != "--allow-empty" {
					allowEmpty = 2
				}
			}
		}
		if allowEmpty != 1 {
			t.Errorf("git commit of the plan does not hold --allow-empty once:\n%s", stdout)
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
		// A shared repository keeps its index writable by the group.
		f.git(f.workspace, "config", "core.sharedRepository", "group")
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
		if info, err := os.Stat(filepath.Join(f.workspace, ".git", "index")); err != nil || info.Mode().Perm()&0o060 != 0o060 {
			t.Fatalf("index of a shared repository after publication: %v, %v; want group read and write", info.Mode(), err)
		}
		f.requireFilterDidNotRun("the publication")
	})

	for _, where := range []string{"repository", "operator"} {
		t.Run("publication of an index that git does not write, shared in the "+where+" config", func(t *testing.T) {
			f := newNestedRepositoryFixture(t)
			f.record()
			f.git(f.workspace, "commit", "-q", "-m", "record the nested repository")
			if where == "repository" {
				f.git(f.workspace, "config", "core.sharedRepository", "group")
			} else {
				f.git(f.workspace, "config", "--global", "core.sharedRepository", "group")
			}
			f.write(filepath.Join(f.workspace, "README.md"), "changed\n")
			// Files older than the index are not racy, so git trusts their stat
			// data and has no entry to write again.
			old := time.Date(2001, time.January, 1, 0, 0, 0, 0, time.UTC)
			entries, err := os.ReadDir(f.workspace)
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range entries {
				if entry.Name() == ".git" {
					continue
				}
				if err := os.Chtimes(filepath.Join(f.workspace, entry.Name()), old, old); err != nil {
					t.Fatal(err)
				}
			}
			// The session staged the change and wrote the cache tree, so git add
			// and git commit find nothing to write in the copy.
			f.git(f.workspace, "add", "-A")
			f.git(f.workspace, "write-tree")
			f.signCommits()
			f.arm()
			_, stderr, err := f.publish(false)
			if err == nil || !strings.Contains(stderr, "refs/heads/main") {
				t.Fatalf("publication did not stop at git fetch: err = %v\nstderr: %s", err, stderr)
			}
			if committed := f.git(f.workspace, "diff", "--name-only", "HEAD~1", "HEAD"); committed != "README.md" {
				t.Fatalf("publication committed %q, want README.md\nstderr: %s", committed, stderr)
			}
			f.requireIndexMatchesHead()
			if info, err := os.Stat(filepath.Join(f.workspace, ".git", "index")); err != nil || info.Mode().Perm()&0o060 != 0o060 {
				t.Fatalf("index of a shared repository after publication: %v, %v; want group read and write", info.Mode(), err)
			}
			f.requireFilterDidNotRun("the publication")
		})
	}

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
		publicationStep = func(step string) {
			if step != "stage" {
				return
			}
			out, err := exec.Command("git", "-C", f.workspace, "update-index", "--add", "--cacheinfo", "160000,"+nestedHead+",nested").CombinedOutput()
			if err != nil {
				t.Errorf("record the nested repository: %v\n%s", err, out)
			}
		}
		t.Cleanup(func() { publicationStep = nil })
		_, stderr, err := f.publish(false)
		if err == nil || !strings.Contains(stderr, "refs/heads/main") {
			t.Fatalf("publication did not stop at git fetch: err = %v\nstderr: %s", err, stderr)
		}
		f.requireFilterDidNotRun("the publication")
	})

	t.Run("publication while the session swaps the shared index", func(t *testing.T) {
		f := newNestedRepositoryFixture(t)
		f.git(f.workspace, "add", ".gitmodules")
		f.git(f.workspace, "commit", "-q", "-m", "gitmodules")
		f.write(filepath.Join(f.workspace, "README.md"), "changed\n")
		gitDir := filepath.Join(f.workspace, ".git")
		// A split index whose shared index records the nested repository.
		f.git(f.workspace, "update-index", "--add", "--cacheinfo", "160000,"+f.git(f.nested, "rev-parse", "HEAD")+",nested")
		f.git(f.workspace, "update-index", "--split-index")
		recorded, err := os.ReadFile(filepath.Join(gitDir, "sharedindex."+sharedIndexHash(t, filepath.Join(gitDir, "index"))))
		if err != nil {
			t.Fatal(err)
		}
		// The split index that publish-pr reads does not record it.
		f.git(f.workspace, "update-index", "--force-remove", "nested")
		f.git(f.workspace, "update-index", "--no-split-index")
		f.git(f.workspace, "update-index", "--split-index")
		hash := sharedIndexHash(t, filepath.Join(gitDir, "index"))
		sum, err := hex.DecodeString(hash)
		if err != nil {
			t.Fatal(err)
		}
		// Git does not check the checksum of a shared index that it reads.
		swapped := append(append([]byte{}, recorded[:len(recorded)-len(sum)]...), sum...)
		f.signCommits()
		f.arm()
		publicationStep = func(step string) {
			if step != "stage" {
				return
			}
			shared := filepath.Join(gitDir, "sharedindex."+hash)
			if err := os.WriteFile(shared+".new", swapped, 0o644); err != nil {
				t.Error(err)
			}
			if err := os.Rename(shared+".new", shared); err != nil {
				t.Error(err)
			}
		}
		t.Cleanup(func() { publicationStep = nil })
		_, stderr, err := f.publish(false)
		if err == nil || !strings.Contains(stderr, "refs/heads/main") {
			t.Fatalf("publication did not stop at git fetch: err = %v\nstderr: %s", err, stderr)
		}
		f.requireFilterDidNotRun("the publication")
	})

	t.Run("publication while the session empties the commit", func(t *testing.T) {
		f := newNestedRepositoryFixture(t)
		f.record()
		f.git(f.workspace, "commit", "-q", "-m", "record the nested repository")
		f.write(filepath.Join(f.workspace, "README.md"), "changed\n")
		// A commit on the new branch with the tree that publication stages.
		f.git(f.workspace, "add", "README.md")
		tree := f.git(f.workspace, "write-tree")
		staged := f.git(f.workspace, "commit-tree", tree, "-p", "HEAD", "-m", "same tree")
		f.git(f.workspace, "reset", "-q", "HEAD")
		f.signCommits()
		f.arm()
		// The session moves the branch to that commit before git commit, so
		// git commit finds nothing to commit.
		publicationStep = func(step string) {
			if step != "commit" {
				return
			}
			out, err := exec.Command("git", "-C", f.workspace, "update-ref", "refs/heads/feature/publish", staged).CombinedOutput()
			if err != nil {
				t.Errorf("move the branch: %v\n%s", err, out)
			}
		}
		t.Cleanup(func() { publicationStep = nil })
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

	for _, dryRun := range []bool{true, false} {
		name := "publication"
		if dryRun {
			name = "dry run"
		}
		t.Run(name+" with an exclude that misses", func(t *testing.T) {
			f := newNestedRepositoryFixture(t)
			f.record()
			f.write(filepath.Join(f.workspace, "README.md"), "changed\n")
			f.signCommits()
			f.arm()
			// The exclude names another path, as a precomposed exclude does
			// on macOS for a decomposed path.
			stageCommandEdit = func(stage [][]string) [][]string {
				out := make([][]string, 0, len(stage))
				for _, cmd := range stage {
					cmd = slices.Clone(cmd)
					for i, arg := range cmd {
						cmd[i] = strings.ReplaceAll(arg, "literal)nested", "literal)nestee")
					}
					out = append(out, cmd)
				}
				return out
			}
			t.Cleanup(func() { stageCommandEdit = nil })
			_, stderr, err := f.publish(dryRun)
			var exitErr *cliexit.ExitCodeError
			if !errors.As(err, &exitErr) || exitErr.Code != 2 || !strings.Contains(exitErr.Message, "cannot keep git add out") {
				t.Fatalf("an exclude that misses: err = %v, want the refusal\nstderr: %s", err, stderr)
			}
			f.requireFilterDidNotRun("the " + name)
		})
	}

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

// sharedIndexHash returns the hash of the shared index that the split Git
// index index names in its link extension.
func sharedIndexHash(t *testing.T, index string) string {
	t.Helper()
	content, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	// An extension is a four-byte signature, a four-byte size and its data.
	// The data of link starts with the 20-byte hash of the shared index.
	at := bytes.Index(content, []byte("link"))
	if at < 0 || at+28 > len(content) {
		t.Fatalf("%s has no link extension", index)
	}
	return hex.EncodeToString(content[at+8 : at+28])
}

func TestCopyRegularFileNoFollow(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	src := filepath.Join(dir, "index")
	if err := os.WriteFile(src, []byte("0123456789"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Date(2001, time.January, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(src, old, old); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "copy")
	modTime, err := copyRegularFileNoFollow(src, dst, 10)
	if err != nil || !modTime.Equal(old) {
		t.Fatalf("copy of a regular file: time %v, err %v; want %v", modTime, err, old)
	}
	if got, err := os.ReadFile(dst); err != nil || string(got) != "0123456789" {
		t.Fatalf("copy holds %q, %v", got, err)
	}
	if info, err := os.Stat(dst); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("copy mode: %v, %v; want 0600", info, err)
	}
	if _, err := copyRegularFileNoFollow(src, filepath.Join(dir, "small"), 9); err == nil {
		t.Fatal("copy of a file over the limit passed")
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(src, link); err != nil {
		t.Fatal(err)
	}
	if _, err := copyRegularFileNoFollow(link, filepath.Join(dir, "from-link"), 10); err == nil {
		t.Fatal("copy through a symbolic link passed")
	}
	fifo := filepath.Join(dir, "fifo")
	if err := unix.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := copyRegularFileNoFollow(fifo, filepath.Join(dir, "from-fifo"), 10)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("copy of a FIFO passed")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("copy of a FIFO blocked")
	}
	if _, err := copyRegularFileNoFollow(filepath.Join(dir, "missing"), filepath.Join(dir, "from-missing"), 10); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("copy of a missing file: %v, want fs.ErrNotExist", err)
	}
}

func TestInstallGitIndexLeavesALockedIndex(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	copyFile := filepath.Join(dir, "copy")
	gitIndex := filepath.Join(dir, "index")
	victim := filepath.Join(dir, "victim")
	for path, content := range map[string]string{copyFile: "new", gitIndex: "old", victim: "victim"} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// A lock that the session made, as a link to another file.
	if err := os.Symlink(victim, gitIndex+".lock"); err != nil {
		t.Fatal(err)
	}
	if err := installGitIndex(copyFile, gitIndex); err == nil {
		t.Fatal("install over an existing lock passed")
	}
	for path, want := range map[string]string{gitIndex: "old", victim: "victim"} {
		if got, _ := os.ReadFile(path); string(got) != want {
			t.Fatalf("%s holds %q after the install, want %q", path, got, want)
		}
	}
	if err := os.Remove(gitIndex + ".lock"); err != nil {
		t.Fatal(err)
	}
	stamp := time.Unix(1700000000, 123456789)
	if err := os.Chtimes(copyFile, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(copyFile); err != nil || !info.ModTime().Equal(stamp) {
		t.Skip("the file system does not keep nanoseconds")
	}
	if err := installGitIndex(copyFile, gitIndex); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(gitIndex)
	if got, _ := os.ReadFile(gitIndex); err != nil || string(got) != "new" {
		t.Fatalf("installed index holds %q, want %q", got, "new")
	}
	// The index must not be newer than the copy. On Linux it keeps the
	// nanoseconds, elsewhere the microseconds.
	want := stamp
	if runtime.GOOS != "linux" {
		want = stamp.Truncate(time.Microsecond)
	}
	if !info.ModTime().Equal(want) {
		t.Fatalf("installed index time = %v, want %v", info.ModTime(), want)
	}
}

func TestInstallGitIndexTakesTheModeOfTheCopy(t *testing.T) {
	t.Parallel()
	// Git wrote the copy with the umask or core.sharedRepository. The
	// session chose the mode of the old index.
	for _, mode := range []os.FileMode{0o664, 0o600, 0o644} {
		dir := t.TempDir()
		copyFile := filepath.Join(dir, "copy")
		gitIndex := filepath.Join(dir, "index")
		if err := os.WriteFile(copyFile, []byte("new"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(copyFile, mode); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(gitIndex, []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(gitIndex, 0o200); err != nil {
			t.Fatal(err)
		}
		if err := installGitIndex(copyFile, gitIndex); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(gitIndex)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != mode {
			t.Errorf("installed index mode = %v, want %v", got, mode)
		}
	}
}

func TestInstallGitIndexSetsTheTimeOfItsOwnFile(t *testing.T) {
	// Not parallel: the test sets installStep.
	dir := t.TempDir()
	copyFile := filepath.Join(dir, "copy")
	gitIndex := filepath.Join(dir, "index")
	victim := filepath.Join(dir, "victim")
	for _, path := range []string{copyFile, gitIndex, victim} {
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stamp := time.Date(2002, time.February, 2, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(copyFile, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(victim)
	if err != nil {
		t.Fatal(err)
	}
	// The session swaps the lock for a link to another file after
	// installGitIndex opened it.
	installStep = func() {
		if err := os.Remove(gitIndex + ".lock"); err != nil {
			t.Error(err)
		}
		if err := os.Symlink(victim, gitIndex+".lock"); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() { installStep = nil })
	_ = installGitIndex(copyFile, gitIndex)
	after, err := os.Stat(victim)
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("installGitIndex set the time of %s to %v", victim, after.ModTime())
	}
}

func TestSnapshotGitIndexKeepsTheIndexTime(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	workspace := t.TempDir()
	home := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command(gitBin, append([]string{"-C", workspace}, args...)...)
		cmd.Env = append(os.Environ(), "HOME="+home, "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q")
	if err := os.WriteFile(filepath.Join(workspace, "a"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "a")
	run("update-index", "--split-index")
	// Git compares the time of each entry with the time of the index to find
	// entries that it must read again. The copy must keep that time.
	stamp := time.Date(2002, time.February, 2, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(workspace, ".git", "index"), stamp, stamp); err != nil {
		t.Fatal(err)
	}
	ctx := &BashContext{HostGitBin: gitBin, TrustedHostPath: os.Getenv("PATH"), RealHome: home}
	indexFile, _, cleanup, err := snapshotGitIndex(ctx, workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	info, err := os.Stat(indexFile)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(stamp) {
		t.Errorf("index copy time = %v, want %v", info.ModTime(), stamp)
	}
	// Git writes the copy again with the umask, so its directory keeps it
	// from other users.
	dirInfo, err := os.Stat(filepath.Dir(indexFile))
	if err != nil {
		t.Fatal(err)
	}
	if dirInfo.Mode().Perm()&0o077 != 0 {
		t.Errorf("index copy directory mode = %v, want only the operator", dirInfo.Mode().Perm())
	}
}

func TestTimevalNotAfterTruncates(t *testing.T) {
	t.Parallel()
	in := time.Unix(1700000000, 123456001)
	tv := timevalNotAfter(in)
	got := time.Unix(int64(tv.Sec), int64(tv.Usec)*1000)
	if want := time.Unix(1700000000, 123456000); !got.Equal(want) {
		t.Errorf("timevalNotAfter(%v) = %v, want %v", in, got, want)
	}
}

func TestGitIndexFilesRefuseALinkInTheirPath(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	// After git reported the Git directory, the session moved it and left a
	// link to a directory of the operator in its place.
	operator := filepath.Join(dir, "operator")
	if err := os.Mkdir(operator, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(operator, "index"), []byte("operator"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitDir := filepath.Join(dir, "workspace", ".git")
	if err := os.MkdirAll(filepath.Dir(gitDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(operator, gitDir); err != nil {
		t.Fatal(err)
	}
	copyFile := filepath.Join(dir, "copy")
	if err := os.WriteFile(copyFile, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := installGitIndex(copyFile, filepath.Join(gitDir, "index")); err == nil {
		t.Fatal("install through a linked Git directory passed")
	}
	if _, err := copyRegularFileNoFollow(filepath.Join(gitDir, "index"), filepath.Join(dir, "read"), 1<<20); err == nil {
		t.Fatal("copy through a linked Git directory passed")
	}
	if got, _ := os.ReadFile(filepath.Join(operator, "index")); string(got) != "operator" {
		t.Fatalf("operator file holds %q after the install", got)
	}
	if _, err := os.Lstat(filepath.Join(operator, "index.lock")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("install left a lock in the operator directory: %v", err)
	}
}
