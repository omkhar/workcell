// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package publishpr

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/omkhar/workcell/internal/cliexit"
	"github.com/omkhar/workcell/internal/rootio"
	"golang.org/x/sys/unix"
)

// BashContext carries the scripts/workcell publish_pr_main globals
// (ROOT_DIR, WORKSPACE, REAL_HOME, TRUSTED_HOST_PATH, HOST_GIT_BIN,
// HOST_GH_BIN). The bash shim that replaces publish_pr_main forwards
// these as --bash-* flags because `go_hostutil` runs the Go binary
// under `env -i` and would otherwise lose them.
type BashContext struct {
	// RootDir is the workcell repo root (ROOT_DIR in bash); used to
	// exclude in-repo paths from the trusted-host-tool allowlist.
	RootDir string
	// WorkspaceRoot is the user-supplied --workspace (WORKSPACE in
	// bash); used as the base for relative paths and excluded from
	// the trusted-host-tool allowlist.
	WorkspaceRoot string
	// RealHome is the real (non-sandbox) host HOME (REAL_HOME in bash);
	// re-exported to child processes that need access to the user's
	// gh/ssh config.
	RealHome string
	// TrustedHostPath is the allow-listed PATH used for binary lookups
	// (TRUSTED_HOST_PATH in bash); re-applied inside every env -i
	// child invocation.
	TrustedHostPath string
	// HostGitBin is the resolved trusted path to `git`
	// (HOST_GIT_BIN in bash); used for every git invocation.
	HostGitBin string
	// HostGhBin is the resolved trusted path to `gh`
	// (HOST_GH_BIN in bash); used for the final PR-create step.
	HostGhBin string
}

// trustedHostToolPrefixes mirrors the allowlist embedded in
// scripts/workcell is_trusted_host_tool_path(). Any change here must
// stay in lockstep with that bash table.
var trustedHostToolPrefixes = []string{
	"/usr/bin",
	"/bin",
	"/usr/sbin",
	"/sbin",
	"/usr/local/bin",
	"/usr/local/Cellar",
	"/usr/local/aws-cli",
	"/usr/local/Caskroom/google-cloud-sdk",
	"/usr/local/google-cloud-sdk",
	"/usr/local/share/google-cloud-sdk",
	"/usr/local/sessionmanagerplugin/bin",
	"/opt/homebrew/bin",
	"/opt/homebrew/Cellar",
	"/opt/homebrew/Caskroom/google-cloud-sdk",
	"/opt/homebrew/share/google-cloud-sdk",
	"/Applications/Docker.app/Contents/Resources/bin",
	"/home/linuxbrew/.linuxbrew/bin",
	"/home/linuxbrew/.linuxbrew/Cellar",
}

// IsTrustedHostToolPath mirrors scripts/workcell is_trusted_host_tool_path:
// the candidate must be absolute, must not live under RootDir or
// WorkspaceRoot, and must sit under one of the trusted prefixes.
func IsTrustedHostToolPath(candidate string, ctx *BashContext) bool {
	if candidate == "" || !strings.HasPrefix(candidate, "/") {
		return false
	}
	if ctx != nil {
		if ctx.RootDir != "" && hasDirPrefix(candidate, ctx.RootDir) {
			return false
		}
		if ctx.WorkspaceRoot != "" && hasDirPrefix(candidate, ctx.WorkspaceRoot) {
			return false
		}
	}
	for _, prefix := range trustedHostToolPrefixes {
		if hasDirPrefix(candidate, prefix) {
			return true
		}
	}
	return false
}

func hasDirPrefix(candidate, prefix string) bool {
	return candidate == prefix || strings.HasPrefix(candidate, prefix+"/")
}

// CanonicalizeHostToolPath resolves symlinks the way scripts/workcell
// canonicalize_host_tool_path did (via `realpath`).  Returns "" on any
// EvalSymlinks error so the trust-prefix check downstream fails closed
// — bash `realpath` fails closed too, and a fall-back to `filepath.Clean`
// would let a planted symlink whose EvalSymlinks fails (broken target,
// ELOOP, mid-walk EACCES) bypass the canonical-form trust check while
// the raw-form check still passes against the symlink's containing
// directory.  Callers (acceptCandidate, ResolveExistingExecutableOrDie)
// must treat the empty return as "not trusted".
func CanonicalizeHostToolPath(candidate string) string {
	if candidate == "" {
		return ""
	}
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return ""
	}
	return resolved
}

// ResolveHostTool mirrors scripts/workcell resolve_host_tool: walk the
// explicit candidate list, fall back to a PATH lookup, and only accept
// a tool whose raw and canonical forms both pass IsTrustedHostToolPath.
// required=false matches resolve_host_tool_optional (returns "" without
// erroring when nothing is acceptable).
func ResolveHostTool(ctx *BashContext, name string, required bool, candidates []string) (string, error) {
	for _, candidate := range candidates {
		if resolved := acceptCandidate(ctx, candidate); resolved != "" {
			return resolved, nil
		}
	}
	if pathHit := lookPathIn(ctx.TrustedHostPath, name); pathHit != "" {
		if resolved := acceptCandidate(ctx, pathHit); resolved != "" {
			return resolved, nil
		}
	}
	if required {
		return "", &cliexit.ExitCodeError{Code: 1, Message: fmt.Sprintf("Missing trusted host tool: %s", name)}
	}
	return "", nil
}

func acceptCandidate(ctx *BashContext, candidate string) string {
	if candidate == "" || !isExecutable(candidate) {
		return ""
	}
	canonical := CanonicalizeHostToolPath(candidate)
	if !IsTrustedHostToolPath(candidate, ctx) || !IsTrustedHostToolPath(canonical, ctx) {
		return ""
	}
	return canonical
}

func isExecutable(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	return info.Mode().Perm()&0o111 != 0
}

// lookPathIn replicates `type -P name` evaluated under the trusted
// PATH only (scripts/workcell exports PATH=TRUSTED_HOST_PATH at script
// entry, then re-applies it inside env -i for every child command).
func lookPathIn(trustedPath, name string) string {
	if name == "" {
		return ""
	}
	for _, dir := range filepath.SplitList(trustedPath) {
		if dir == "" {
			continue
		}
		candidate := filepath.Join(dir, name)
		if isExecutable(candidate) {
			return candidate
		}
	}
	return ""
}

// ResolveExistingExecutableOrDie mirrors resolve_existing_executable_or_die:
// the path must exist, be a regular executable file, and both raw and
// canonical forms must pass IsTrustedHostToolPath. label appears in the
// stderr message so HOST_GIT_BIN / HOST_GH_BIN / gh-bin failures stay
// byte-identical to the legacy bash.
func ResolveExistingExecutableOrDie(ctx *BashContext, rawPath, label string) (string, error) {
	info, err := os.Stat(rawPath)
	if err != nil || info.IsDir() {
		return "", &cliexit.ExitCodeError{Code: 2, Message: fmt.Sprintf("%s file does not exist: %s", label, rawPath)}
	}
	if info.Mode().Perm()&0o111 == 0 {
		return "", &cliexit.ExitCodeError{Code: 2, Message: fmt.Sprintf("%s file is not executable: %s", label, rawPath)}
	}
	canonical := CanonicalizeHostToolPath(rawPath)
	if canonical == "" || !IsTrustedHostToolPath(rawPath, ctx) || !IsTrustedHostToolPath(canonical, ctx) {
		return "", &cliexit.ExitCodeError{Code: 2, Message: fmt.Sprintf("%s must point to a trusted host executable path: %s", label, rawPath)}
	}
	return canonical, nil
}

// EmitCommand mirrors scripts/workcell emit_command: two-space indent,
// `printf %q` per token, trailing space + newline.
func EmitCommand(w io.Writer, args []string) {
	fmt.Fprint(w, "  ")
	for _, arg := range args {
		fmt.Fprint(w, bashQuote(arg))
		fmt.Fprint(w, " ")
	}
	fmt.Fprint(w, "\n")
}

// bashQuote replicates `printf %q` as bash 3.2 (the macOS system bash
// scripts/workcell runs under) emits it: always backslash-escape unsafe
// characters; never wrap the whole token in single quotes when only
// printable characters are present; use ANSI-C `$'...'` only for non-
// printable bytes. The empty string becomes a pair of bare ASCII
// single-quote characters (returned by the `if s == ""` branch
// below). The dry-run scenario in
// tests/scenarios/shared/test-publish-pr-dry-run.sh greps for the
// exact backslash form, so any divergence surfaces there.
func bashQuote(s string) string {
	if s == "" {
		return "''"
	}
	if hasUnprintable(s) {
		var b strings.Builder
		b.WriteString("$'")
		for i := 0; i < len(s); {
			r, size := utf8.DecodeRuneInString(s[i:])
			if (r == utf8.RuneError && size == 1) || isTerminalControl(r) {
				// A byte that is not UTF-8 keeps its value, as in printf %q.
				// A control or format character is written as octal bytes,
				// so that the terminal shows the plan as the operator reads
				// it.
				for _, c := range []byte(s[i : i+size]) {
					fmt.Fprintf(&b, `\%03o`, c)
				}
				i += size
				continue
			}
			i += size
			switch r {
			case '\n':
				b.WriteString(`\n`)
			case '\t':
				b.WriteString(`\t`)
			case '\r':
				b.WriteString(`\r`)
			case '\\':
				b.WriteString(`\\`)
			case '\'':
				b.WriteString(`\'`)
			default:
				if r < 0x20 || r == 0x7f {
					fmt.Fprintf(&b, `\%03o`, r)
				} else {
					b.WriteRune(r)
				}
			}
		}
		b.WriteString("'")
		return b.String()
	}
	if isShellSafe(s) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if isShellSafeRune(r) {
			b.WriteRune(r)
		} else {
			b.WriteByte('\\')
			b.WriteRune(r)
		}
	}
	return b.String()
}

func isShellSafe(s string) bool {
	for _, r := range s {
		if !isShellSafeRune(r) {
			return false
		}
	}
	return true
}

func isShellSafeRune(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		return true
	}
	switch r {
	case '%', '+', ',', '-', '.', '/', ':', '=', '@', '_':
		return true
	}
	return false
}

func hasUnprintable(s string) bool {
	if !utf8.ValidString(s) {
		return true
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f || isTerminalControl(r) {
			return true
		}
	}
	return false
}

// isTerminalControl reports a C1 control, a line or paragraph separator, or
// a Unicode format character such as a bidirectional override. A path in
// the workspace can hold one, and a terminal can act on it or show the text
// around it in another order.
func isTerminalControl(r rune) bool {
	return (r >= 0x80 && r <= 0x9f) || r == 0x2028 || r == 0x2029 || unicode.Is(unicode.Cf, r)
}

// PublishEnv captures the env -i sandbox baseline (PATH/HOME) that the
// bash run_publish_host_command_in_dir sets up before exec.
type PublishEnv struct {
	Path string
	Home string
}

// RunPublishHostCommandInDir mirrors run_publish_host_command_in_dir:
// the child runs under env -i with PATH/HOME/LC_ALL/LANG plus the
// well-known optional passthroughs (TERM, GPG_TTY, GNUPGHOME, SSH_*,
// GIT_ASKPASS, XDG_*, GH_*) when the parent process has them set.
func RunPublishHostCommandInDir(dir string, env *PublishEnv, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return nil
	}
	if env == nil {
		env = &PublishEnv{}
	}
	if env.Home == "" || !isDir(env.Home) {
		env.Home = "/"
	}
	if !isDir(dir) {
		return &cliexit.ExitCodeError{Code: 2, Message: fmt.Sprintf("Missing host working directory: %s", dir)}
	}
	envv := []string{
		"PATH=" + env.Path,
		"HOME=" + env.Home,
		"LC_ALL=C",
		"LANG=C",
	}
	for _, key := range publishPassThroughEnvKeys {
		if value, ok := os.LookupEnv(key); ok && value != "" {
			envv = append(envv, key+"="+value)
		}
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Env = envv
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return &cliexit.ExitCodeError{Code: exitErr.ExitCode()}
		}
		return err
	}
	return nil
}

// publishPassThroughEnvKeys mirrors the conditional `env_args+=...`
// entries in run_publish_host_command_in_dir. Order matches the bash so
// reviewers can diff the two sides without re-sorting.
var publishPassThroughEnvKeys = []string{
	"TERM",
	"GPG_TTY",
	"GNUPGHOME",
	"SSH_AUTH_SOCK",
	"SSH_AGENT_PID",
	"SSH_ASKPASS",
	"GIT_ASKPASS",
	"XDG_CONFIG_HOME",
	"XDG_STATE_HOME",
	"XDG_CACHE_HOME",
	"XDG_DATA_HOME",
	"XDG_RUNTIME_DIR",
	"GH_TOKEN",
	"GITHUB_TOKEN",
	"GH_HOST",
	"GH_CONFIG_DIR",
}

func isDir(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// resolveAgainstWorkspace canonicalizes rawPath against the BashContext
// WorkspaceRoot (when relative), cleans it, resolves symlinks best-effort, and
// stats it. Callers apply their own existence/type policy on the returned
// (path, info, statErr) so the byte-sensitive diagnostics stay caller-side.
func resolveAgainstWorkspace(ctx *BashContext, rawPath string) (string, os.FileInfo, error) {
	resolved := rawPath
	if !filepath.IsAbs(resolved) && ctx != nil && ctx.WorkspaceRoot != "" {
		resolved = filepath.Join(ctx.WorkspaceRoot, resolved)
	}
	resolved = filepath.Clean(resolved)
	if eval, err := filepath.EvalSymlinks(resolved); err == nil {
		resolved = eval
	}
	info, err := os.Stat(resolved)
	return resolved, info, err
}

// resolveExistingDirectoryOrDie mirrors resolve_existing_directory_or_die:
// canonicalize against WorkspaceRoot, require an existing directory.
func resolveExistingDirectoryOrDie(ctx *BashContext, rawPath string) (string, error) {
	resolved, info, err := resolveAgainstWorkspace(ctx, rawPath)
	if err != nil {
		return "", &cliexit.ExitCodeError{Code: 2, Message: fmt.Sprintf("Workspace path does not exist: %s\nResolve it to an existing directory, then rerun with --workspace %s", rawPath, resolved)}
	}
	if !info.IsDir() {
		return "", &cliexit.ExitCodeError{Code: 2, Message: fmt.Sprintf("Workspace path is not a directory: %s", resolved)}
	}
	return resolved, nil
}

// resolveExistingFileOrDie mirrors resolve_existing_file_or_die.
func resolveExistingFileOrDie(ctx *BashContext, rawPath, label string) (string, error) {
	resolved, info, err := resolveAgainstWorkspace(ctx, rawPath)
	if err != nil || info.IsDir() {
		return "", &cliexit.ExitCodeError{Code: 2, Message: fmt.Sprintf("%s file does not exist: %s", label, rawPath)}
	}
	return resolved, nil
}

// runCleanGit invokes the workspace-safe git form
// (run_workspace_safe_git_command_in_dir) and returns the captured
// stdout with trailing newlines trimmed the way `$(...)` does in bash.
//
// Hooks-disable contract: every host-side git command run from this
// helper passes `-c core.hooksPath=/dev/null` (and host-side
// commit/push pass `--no-verify`).  The matching bash side is the
// "Host-hooks-disable contract" block in scripts/workcell::publish_pr_main;
// scripts/verify-invariants.sh enforces both sides via a static scan,
// so any change here MUST mirror the bash block to keep the invariant
// scan green.
func runCleanGit(ctx *BashContext, dir string, args []string) (string, error) {
	return runCleanGitWithIndex(ctx, dir, "", args)
}

// runCleanGitWithIndex is runCleanGit on the Git index indexFile. An empty
// indexFile is the index of the workspace.
func runCleanGitWithIndex(ctx *BashContext, dir, indexFile string, args []string) (string, error) {
	env := []string{"env"}
	if indexFile != "" {
		env = append(env, "GIT_INDEX_FILE="+indexFile)
	}
	full := append(append(env,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_CONFIG_GLOBAL=/dev/null",
		ctx.HostGitBin,
		"-c", "core.hooksPath=/dev/null",
		"-c", "core.fsmonitor=false",
		"-c", "diff.external=",
		"-c", "color.ui=false",
	), args...)
	var stdout, stderr bytes.Buffer
	err := RunPublishHostCommandInDir(dir, &PublishEnv{Path: ctx.TrustedHostPath, Home: ctx.RealHome}, full, nil, &stdout, &stderr)
	return strings.TrimRight(stdout.String(), "\n"), err
}

func branchExists(ctx *BashContext, workspace, branch string) bool {
	_, err := runCleanGit(ctx, workspace, []string{"show-ref", "--verify", "--quiet", "refs/heads/" + branch})
	return err == nil
}

func currentBranch(ctx *BashContext, workspace string) string {
	out, _ := runCleanGit(ctx, workspace, []string{"branch", "--show-current"})
	return out
}

// publicationGitConfig turns off the Git features that read files the
// session chooses from outside the checks of requireOwnGitDirectory:
// core.fsmonitor runs a program, a multi-pack-index can name packs outside
// the Git directory, a replace ref swaps one object for another, and a
// commit-graph gives git parents that the commits do not have.
var publicationGitConfig = []string{"-c", "core.fsmonitor=false", "-c", "core.multiPackIndex=false", "-c", "core.useReplaceRefs=false", "-c", "core.commitGraph=false"}

// runHostGit runs git in workspace with the operator's full Git configuration,
// as publication does, unlike runCleanGit.
func runHostGit(ctx *BashContext, workspace string, args ...string) (string, error) {
	var stdout bytes.Buffer
	full := append(append(append([]string{ctx.HostGitBin}, publicationGitConfig...), "-c", "core.hooksPath=/dev/null", "-C", workspace), args...)
	err := RunPublishHostCommandInDir(workspace, &PublishEnv{Path: ctx.TrustedHostPath, Home: ctx.RealHome}, full, nil, &stdout, io.Discard)
	return strings.TrimRight(stdout.String(), "\n"), err
}

func remoteOriginPushURL(ctx *BashContext, workspace string) (string, error) {
	out, err := runHostGit(ctx, workspace, "remote", "get-url", "--push", "--all", "origin")
	if err != nil {
		return "", err
	}
	var pushURLs []string
	for _, line := range strings.Split(out, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			pushURLs = append(pushURLs, trimmed)
		}
	}
	if len(pushURLs) != 1 {
		return "", fmt.Errorf("origin has %d push URLs", len(pushURLs))
	}
	return pushURLs[0], nil
}

func hasOnBranchGitIncludes(ctx *BashContext, workspace string) (bool, error) {
	var stdout bytes.Buffer
	err := RunPublishHostCommandInDir(
		workspace,
		&PublishEnv{Path: ctx.TrustedHostPath, Home: ctx.RealHome},
		[]string{
			ctx.HostGitBin,
			"-c", "core.hooksPath=/dev/null",
			"-C", workspace,
			"config", "--get-regexp", `^includeIf\.onbranch:.*\.path$`,
		},
		nil,
		&stdout,
		io.Discard,
	)
	if err == nil {
		return strings.TrimSpace(stdout.String()) != "", nil
	}
	if ec, ok := cliexit.IsExitCodeError(err); ok && ec.Code == 1 {
		return false, nil
	}
	return false, err
}

// hasWorktreeChanges reports whether git status finds a change in workspace.
// --ignore-submodules=dirty keeps git status out of a nested repository; see
// recordedNestedRepositories.
func hasWorktreeChanges(ctx *BashContext, workspace string) bool {
	out, _ := runCleanGit(ctx, workspace, []string{"status", "--short", "--untracked-files=all", "--ignore-submodules=dirty"})
	return strings.TrimSpace(out) != ""
}

// recordedNestedRepositories returns the paths that the Git index of workspace
// records as a nested repository (mode 160000), relative to workspace.
//
// Host git can start a second git in a nested repository. That git reads the
// Git config of the nested repository, which is workspace content: a clean
// filter, an upload-pack or a receive-pack there is a command line that runs on
// the host. No -c option of this helper turns such a program off, so no host
// git command of publish-pr may enter a nested repository:
//
//   - hasWorktreeChanges passes --ignore-submodules=dirty. Git status then
//     still reports a nested repository that is new or whose commit changed,
//     which the value all hides. A .gitmodules file overrides -c
//     diff.ignoreSubmodules, so the option must be on the command line.
//   - stageWorktreeCommands keeps the recorded paths out of git add and
//     stages them with git update-index, which reads the commit of a nested
//     repository in its own process. These commands use a copy of the Git
//     index that the session cannot write (snapshotGitIndex), so a nested
//     repository that the session records after the list is not in the copy.
//     requireNestedRepositoriesExcluded then asks git add's own pathspec
//     parsing whether the copy still holds a nested repository: on macOS git
//     can change the bytes of a path argument, and then an exclude does not
//     match.
//   - git switch passes --quiet. Without it git switch reports the local
//     changes, and for that report it enters a nested repository.
//   - git switch, git fetch and git push turn off submodule recursion. A
//     .gitmodules file can ask git fetch to recurse, and the Git config can
//     ask all three.
func recordedNestedRepositories(ctx *BashContext, workspace, indexFile string) ([]string, error) {
	out, err := runCleanGitWithIndex(ctx, workspace, indexFile, []string{"ls-files", "--stage", "-z", "--", ":(top)"})
	if err != nil {
		return nil, err
	}
	return nestedRepositoryPaths(out), nil
}

// nestedRepositoryPaths returns the paths of mode 160000 in the output of git
// ls-files --stage -z.
func nestedRepositoryPaths(out string) []string {
	var paths []string
	for _, entry := range strings.Split(out, "\x00") {
		// An entry is "<mode> <object> <stage>\t<path>".
		meta, path, found := strings.Cut(entry, "\t")
		if !found || !strings.HasPrefix(meta, "160000 ") {
			continue
		}
		// An unmerged path has one entry for each stage, one after the other.
		if len(paths) == 0 || paths[len(paths)-1] != path {
			paths = append(paths, path)
		}
	}
	return paths
}

// stageWorktreeCommands returns the publication commands that stage the work
// tree, from publishGitCmd and the paths that recordedNestedRepositories
// returned. Without such a path the one command is git add -A. With one, git
// add -A leaves the paths out and git update-index stages them. Like git add
// -A, it records the commit of a nested repository, a path that is gone, or a
// file that took its place.
func stageWorktreeCommands(publishGitCmd, nested []string) [][]string {
	if len(nested) == 0 {
		return [][]string{slices.Concat(publishGitCmd, []string{"add", "-A"})}
	}
	addCmd := slices.Concat(publishGitCmd, []string{"add", "-A", "--", ":(top)"})
	updateCmd := slices.Concat(publishGitCmd, []string{"update-index", "--add", "--remove", "--"})
	for _, path := range nested {
		addCmd = append(addCmd, ":(exclude,literal)"+path)
		updateCmd = append(updateCmd, path)
	}
	return [][]string{addCmd, updateCmd}
}

// requireNestedRepositoriesExcluded fails unless git add, with the Git config
// and the path arguments that stageCommands gives it, would leave every nested
// repository out. It runs git ls-files with the same pathspec as the git add of
// stageCommands, so git parses each exclude as git add does.
func requireNestedRepositoriesExcluded(dir string, env *PublishEnv, stageCommands [][]string) error {
	if len(stageCommands) == 0 {
		return nil
	}
	addCmd := stageCommands[0]
	verb := slices.Index(addCmd, "add")
	if verb < 0 || verb+1 >= len(addCmd) || addCmd[verb+1] != "-A" {
		return fmt.Errorf("publish-pr: unexpected stage command %q", addCmd)
	}
	listCmd := slices.Concat(addCmd[:verb], []string{"ls-files", "--stage", "-z"}, addCmd[verb+2:])
	if !slices.Contains(listCmd, "--") {
		listCmd = append(listCmd, "--", ":(top)")
	}
	var stdout, stderr bytes.Buffer
	if err := RunPublishHostCommandInDir(dir, env, listCmd, nil, &stdout, &stderr); err != nil {
		return &cliexit.ExitCodeError{Code: 1, Message: fmt.Sprintf("publish-pr could not check the nested repositories in the Git index of %s.", dir)}
	}
	if left := nestedRepositoryPaths(stdout.String()); len(left) > 0 {
		return &cliexit.ExitCodeError{Code: 2, Message: fmt.Sprintf("publish-pr cannot keep git add out of the nested repository %s in %s. Rename it to a plain ASCII path and retry.", bashQuote(left[0]), dir)}
	}
	return nil
}

func hasStagedChanges(ctx *BashContext, workspace, indexFile string) bool {
	_, err := runCleanGitWithIndex(ctx, workspace, indexFile, []string{"diff", "--cached", "--quiet", "--exit-code"})
	return err != nil
}

// publicationStep, when a test sets it, runs at two steps of publication:
// "stage", between the list of nested repositories and git add, and "commit",
// before git commit. A test uses it to change the Git directory of the
// workspace there, as a session can.
var publicationStep func(step string)

// stageCommandEdit, when a test sets it, changes the stage commands before
// publish-pr checks them. A test uses it to make an exclude miss, as git can
// on macOS.
var stageCommandEdit func(stage [][]string) [][]string

// timevalNotAfter returns the latest microsecond time that is not after t.
// unix.NsecToTimeval rounds up, and an index newer than its copy makes git
// trust the stat data of files that it must read again.
func timevalNotAfter(t time.Time) unix.Timeval {
	return unix.NsecToTimeval(t.Truncate(time.Microsecond).UnixNano())
}

// installStep, when a test sets it, runs in installGitIndex after it opens
// the lock. A test uses it to replace the lock, as a session can.
var installStep func()

// maxGitIndexBytes bounds the copy of snapshotGitIndex. The session can make
// the Git index of the workspace as large as the disk holds.
const maxGitIndexBytes = 1 << 30

// snapshotGitIndex reads the Git index of workspace once and writes it to a
// new file in a directory that only the operator can read. The session can
// write the Git index while publish-pr runs, so publication stages and commits
// on the copy;
// see recordedNestedRepositories. A split index keeps its entries in a shared
// index file in the Git directory, which the session can also write, so
// snapshotGitIndex makes the copy hold its own entries. The copy keeps the
// time of the Git index, because git trusts the stat data of a file only when
// the file is older than the index. With no Git index there is no copy, and
// git starts from an empty index, as it does in the workspace. cleanup removes
// the copy. gitIndex is the Git index of the workspace, for installGitIndex.
func snapshotGitIndex(ctx *BashContext, workspace string) (indexFile, gitIndex string, cleanup func(), err error) {
	gitDir, err := runCleanGit(ctx, workspace, []string{"rev-parse", "--absolute-git-dir"})
	if err != nil || !filepath.IsAbs(gitDir) {
		return "", "", nil, &cliexit.ExitCodeError{Code: 1, Message: fmt.Sprintf("publish-pr could not find the Git directory of %s.", workspace)}
	}
	gitIndex = filepath.Join(gitDir, "index")
	dir, err := os.MkdirTemp("", "workcell-publish-index.") // hardened-fs-exempt: a new directory of the operator in the temporary directory, not in the workspace
	if err != nil {
		return "", "", nil, err
	}
	// The temporary directory of the operator can be under a link, such as
	// TMPDIR on macOS. The no-follow helpers below need the real path.
	if real, evalErr := filepath.EvalSymlinks(dir); evalErr == nil {
		dir = real
	}
	cleanup = func() {
		if parent, cleaned, openErr := rootio.OpenParentDirectoryNoFollow(dir); openErr == nil {
			_ = rootio.RemoveAllAtNoFollow(parent, filepath.Base(cleaned))
			parent.Close()
		}
	}
	indexFile = filepath.Join(dir, "index")
	modTime, err := copyRegularFileNoFollow(gitIndex, indexFile, maxGitIndexBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return indexFile, gitIndex, cleanup, nil
	}
	if err == nil {
		// --force-write-index: git writes the copy also when it holds no
		// split index, and so gives it the mode of a Git index of the
		// workspace. installGitIndex takes that mode.
		_, err = runCleanGitWithIndex(ctx, workspace, indexFile, []string{"-c", "core.splitIndex=false", "update-index", "--no-split-index", "--force-write-index"})
	}
	if err == nil {
		err = os.Chtimes(indexFile, modTime, modTime) // hardened-fs-exempt: the copy in the directory that MkdirTemp made for the operator
	}
	if err != nil {
		cleanup()
		return "", "", nil, &cliexit.ExitCodeError{Code: 1, Message: fmt.Sprintf("publish-pr could not copy the Git index of %s: %v", workspace, err)}
	}
	return indexFile, gitIndex, cleanup, nil
}

// copyRegularFileNoFollow copies src to a new file dst that only the operator
// can read, and returns the time of src. src must be a regular file of at most
// limit bytes, and no component of its path may be a symbolic link: the
// session can replace a directory with a link after git reports the path. The
// check does not find a .git file or link that sends git to another Git
// directory before git reports the path. O_NONBLOCK
// keeps a FIFO in its place from blocking the open.
func copyRegularFileNoFollow(src, dst string, limit int64) (time.Time, error) {
	parent, cleaned, err := rootio.OpenParentDirectoryNoFollow(src)
	if err != nil {
		return time.Time{}, &fs.PathError{Op: "open", Path: src, Err: err}
	}
	defer parent.Close()
	in, err := rootio.OpenRegularFileAtNoFollow(parent, filepath.Base(cleaned), "Git index")
	if err != nil {
		return time.Time{}, &fs.PathError{Op: "open", Path: src, Err: err}
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return time.Time{}, err
	}
	if info.Size() > limit {
		return time.Time{}, fmt.Errorf("%s is larger than %d bytes", src, limit)
	}
	dstParent, dstCleaned, err := rootio.OpenParentDirectoryNoFollow(dst)
	if err != nil {
		return time.Time{}, err
	}
	defer dstParent.Close()
	// The file can grow after the size check.
	counted := &countingReader{r: io.LimitReader(in, limit+1)}
	err = rootio.StageAndCreateReaderAt(dstParent, filepath.Base(dstCleaned), counted, 0o600, ".index-copy-")
	if err == nil && counted.n > limit {
		err = fmt.Errorf("%s is larger than %d bytes", src, limit)
	}
	return info.ModTime(), err
}

// countingReader counts the bytes that it reads.
type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// installGitIndex makes the copy indexFile the Git index gitIndex of the
// workspace, as git does: it writes the lock file next to it and renames the
// lock file over it. The index keeps the time that git gave the copy. A lock
// file that exists means that a git in the workspace is busy, so
// installGitIndex leaves the index as it is.
func installGitIndex(indexFile, gitIndex string) error {
	copyParent, copyCleaned, err := rootio.OpenParentDirectoryNoFollow(indexFile)
	if err != nil {
		return err
	}
	defer copyParent.Close()
	in, err := rootio.OpenRegularFileAtNoFollow(copyParent, filepath.Base(copyCleaned), "index copy")
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	// The session can replace a directory on the path of the Git directory
	// with a symbolic link after git reports the path. Each step below is
	// relative to the Git directory that this descriptor holds, so it stays in
	// that directory.
	parent, cleaned, err := rootio.OpenParentDirectoryNoFollow(gitIndex)
	if err != nil {
		return &fs.PathError{Op: "open", Path: filepath.Dir(gitIndex), Err: err}
	}
	defer parent.Close()
	dirFD := int(parent.Fd())
	name := filepath.Base(cleaned)
	lockName := name + ".lock"
	lock := filepath.Join(filepath.Dir(cleaned), lockName)
	fd, err := unix.Openat(dirFD, lockName, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return &fs.PathError{Op: "create", Path: lock, Err: err}
	}
	out := os.NewFile(uintptr(fd), lock)
	if installStep != nil {
		installStep()
	}
	// Git wrote the copy, so the copy has the mode that git gives an index:
	// the umask, or core.sharedRepository.
	err = out.Chmod(info.Mode().Perm())
	if err == nil {
		_, err = io.Copy(out, in)
	}
	if err == nil {
		// Set the time through the descriptor. The session can replace the
		// lock path with a symbolic link to another file.
		err = setFileTime(fd, info.ModTime())
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = unix.Renameat(dirFD, lockName, dirFD, name)
		if err != nil {
			err = &fs.PathError{Op: "rename", Path: lock, Err: err}
		}
	}
	if err != nil {
		_ = unix.Unlinkat(dirFD, lockName, 0)
	}
	return err
}

func workspaceIsGitWorkTree(ctx *BashContext, workspace string) bool {
	_, err := runCleanGit(ctx, workspace, []string{"rev-parse", "--is-inside-work-tree"})
	return err == nil
}

// findGitDirectoryLink returns the path of the first symbolic link below dir,
// relative to the Git directory, or "" when there is none. It reads each
// directory through a descriptor and opens no link. An entry that is not a
// regular file, a directory, or a link, such as a FIFO, is an error, because
// git can block on it. It skips the hooks of each Git directory, because publication runs
// git with no hooks, and the isolated clones of
// workcell-sessions, which the launcher masks and which hold Git directories
// of their own.
func findGitDirectoryLink(dir *os.File, prefix string) (string, error) {
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		rel := path.Join(prefix, entry.Name())
		if entry.Name() == "hooks" && isGitDirectoryHooks(prefix) {
			continue
		}
		if prefix == "" && entry.Name() == "workcell-sessions" {
			continue
		}
		switch {
		case entry.Type()&fs.ModeSymlink != 0:
			return rel, nil
		case entry.Type()&fs.ModeType&^fs.ModeDir != 0:
			return "", fmt.Errorf("%q is not a regular file or a directory, and git can block on it", rel)
		case entry.IsDir():
			child, err := rootio.OpenDirAtNoFollow(dir, entry.Name())
			if err != nil {
				return "", err
			}
			link, err := findGitDirectoryLink(child, rel)
			child.Close()
			if err != nil || link != "" {
				return link, err
			}
		}
	}
	return "", nil
}

// isGitDirectoryHooks reports whether a hooks entry in the directory prefix is
// the hooks of a Git directory: the top level, or a submodule Git directory
// under modules, whose name can hold slashes and whose Git directory can have
// modules of its own. A hooks entry under refs, objects, logs, or info, such as
// refs/modules/x/hooks, is not, because git reads it as a ref or an object.
func isGitDirectoryHooks(prefix string) bool {
	if prefix == "" {
		return true
	}
	parts := strings.Split(prefix, "/")
	if parts[0] != "modules" || len(parts) < 2 {
		return false
	}
	for _, part := range parts[1:] {
		switch part {
		case "refs", "objects", "logs", "info", "worktrees":
			return false
		}
	}
	return true
}

// findForeignWorktreeCommondir returns the first worktrees/<name>/commondir
// that does not name this Git directory, or "" when there is none. Git writes
// "../.." there for a linked worktree of this repository, and reads the refs
// of the directory that the file names, for example in git worktree list.
func findForeignWorktreeCommondir(gitDir *os.File) (string, error) {
	worktrees, err := rootio.OpenDirAtNoFollow(gitDir, "worktrees")
	if errors.Is(err, unix.ENOENT) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer worktrees.Close()
	entries, err := worktrees.ReadDir(-1)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		rel := path.Join("worktrees", entry.Name(), "commondir")
		worktree, err := rootio.OpenDirAtNoFollow(worktrees, entry.Name())
		if err != nil {
			return "", err
		}
		data, err := rootio.ReadFileAtNoFollow(worktree, "commondir", "worktree commondir", 4096)
		worktree.Close()
		if errors.Is(err, unix.ENOENT) {
			continue
		}
		if err != nil || strings.TrimRight(string(data), "\n") != "../.." {
			return rel, nil
		}
	}
	return "", nil
}

// requireOwnGitDirectory refuses a workspace whose Git directory is not the
// .git directory at its root. The session can write the workspace and the Git
// directory, and git follows each redirect below to any repository of the
// host. Publication would then commit, write the index, and push there, and
// the configuration of that repository, which the session can write, would
// run programs on the host. The launcher refuses such a workspace on its safe
// path, but the session can make the redirect after the launch.
//   - A .git file or a .git link, as in a linked worktree, moves the Git
//     directory.
//   - A commondir file moves the refs, the objects, and the configuration.
//   - An alternates file adds the objects of another repository, so a commit
//     can push the history of that repository.
//   - A grafts file changes the parents of commits, so the checks read
//     another history than the one that publication pushes.
//   - A symbolic link in the Git directory, such as objects/pack, refs, or
//     packed-refs, does the same with the files of another repository. Git
//     follows these links, and the session can make a link to a host path
//     that it cannot see.
//   - With extensions.worktreeConfig, git reads config.worktree. The launcher
//     masks it only when it is present at launch, so the session can write
//     configuration that runs a program on the host, such as core.sshCommand.
//
// workspace is a resolved path with no link in it. The check compares
// directories by device and inode, because git can print the path in another
// letter case on a volume that ignores case.
func requireOwnGitDirectory(ctx *BashContext, workspace string) error {
	own := filepath.Join(workspace, ".git")
	refuse := func(reason string) error {
		return &cliexit.ExitCodeError{Code: 2, Message: fmt.Sprintf("publish-pr requires the Git directory of the workspace to be its own .git directory: %s\n%s", own, reason)}
	}
	const moved = "A .git file or a .git link, as in a linked worktree, sends git to a Git directory outside the workspace."
	parent, cleaned, err := rootio.OpenParentDirectoryNoFollow(own)
	if err != nil {
		return refuse(moved)
	}
	defer parent.Close()
	gitDirFile, err := rootio.OpenDirAtNoFollow(parent, filepath.Base(cleaned))
	if errors.Is(err, unix.ENOENT) {
		return refuse("The workspace has no .git entry. Pass the root of the repository as the workspace.")
	}
	if err != nil {
		return refuse(moved)
	}
	defer gitDirFile.Close()
	if link, err := findGitDirectoryLink(gitDirFile, ""); err != nil || link != "" {
		if err != nil {
			return refuse(fmt.Sprintf("publish-pr could not check the Git directory: %v", err))
		}
		return refuse(fmt.Sprintf("Remove the symbolic link %q from the Git directory: git follows it to the files of another repository.", link))
	}
	for _, redirect := range []string{"commondir", "objects/info/alternates", "objects/info/http-alternates"} {
		if _, err := rootio.LstatAtNoFollow(gitDirFile, redirect); !errors.Is(err, unix.ENOENT) {
			return refuse(fmt.Sprintf("Remove %s from the Git directory: it sends git to the files of another repository.", redirect))
		}
	}
	// A grafts file gives commits other parents, so the shape and signature
	// checks would read another history than the one that publication pushes.
	if _, err := rootio.LstatAtNoFollow(gitDirFile, "info/grafts"); !errors.Is(err, unix.ENOENT) {
		return refuse("Remove info/grafts from the Git directory: it changes the parents that git reads.")
	}
	if bad, err := findForeignWorktreeCommondir(gitDirFile); err != nil || bad != "" {
		if err != nil {
			return refuse(fmt.Sprintf("publish-pr could not check the worktrees of the Git directory: %v", err))
		}
		return refuse(fmt.Sprintf("Remove %q from the Git directory: it sends git to the refs of another repository.", bad))
	}
	if _, err := rootio.LstatAtNoFollow(gitDirFile, "config.worktree"); !errors.Is(err, unix.ENOENT) {
		if on, _ := runCleanGit(ctx, workspace, []string{"config", "--type=bool", "--get", "extensions.worktreeConfig"}); on != "false" && on != "" {
			return refuse("Remove config.worktree from the Git directory, or turn off extensions.worktreeConfig: the session can write config.worktree.")
		}
	}
	var ownInfo unix.Stat_t
	if err := unix.Fstat(int(gitDirFile.Fd()), &ownInfo); err != nil {
		return refuse(moved)
	}
	for _, query := range []string{"--absolute-git-dir", "--git-common-dir"} {
		reported, err := runCleanGit(ctx, workspace, []string{"rev-parse", "--path-format=absolute", query})
		if err != nil || !filepath.IsAbs(reported) {
			return refuse(moved)
		}
		var info unix.Stat_t
		if err := unix.Stat(reported, &info); err != nil || info.Dev != ownInfo.Dev || info.Ino != ownInfo.Ino {
			return refuse(fmt.Sprintf("git uses another Git directory: %q", reported))
		}
	}
	return nil
}

// checkRefFormatHook returns a CheckRefFormatFunc backed by the trusted
// HOST_GIT_BIN, matching the bash validators that shelled out to
// `${HOST_GIT_BIN} check-ref-format --branch`.
func checkRefFormatHook(ctx *BashContext) CheckRefFormatFunc {
	return func(branch string) bool {
		_, err := runCleanGit(ctx, ctx.WorkspaceRoot, []string{"check-ref-format", "--branch", branch})
		return err == nil
	}
}
