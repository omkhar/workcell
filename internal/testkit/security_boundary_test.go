// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package testkit

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/omkhar/workcell/internal/metadatautil"
)

// shortStartupProbeDir gives a fixture a plain path with no space or
// hostile-TMPDIR content, for the rare case (see runChildStartupProbe) that
// no shell quoting can protect against. Some callers (the GOCACHEPROG
// control, the malicious diff.external fixture) get executed directly, so
// this needs to be exec-capable too — see ExecFixtureDir.
func shortStartupProbeDir(tb testing.TB) string {
	tb.Helper()
	return ExecFixtureDir(tb)
}

func runBashProbe(tb testing.TB, script string, env map[string]string) (int, string) {
	tb.Helper()

	cmd := exec.Command("bash", "-p", "-lc", script)
	cmd.Env = append(os.Environ(), "BASH_ENV=", "ENV=")
	for key, value := range env {
		cmd.Env = append(cmd.Env, key+"="+value)
	}
	output, err := cmd.CombinedOutput()
	if err == nil {
		return 0, string(output)
	}
	if exitErr, ok := err.(*exec.ExitError); ok {
		return exitErr.ExitCode(), string(output)
	}
	tb.Fatalf("bash probe failed: %v", err)
	return 0, ""
}

func TestHomeControlPlaneIgnoresManifestEnvOverride(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "runtime", "container", "home-control-plane.sh")
	code, output := runBashProbe(t, `set -euo pipefail
source() {
  if [[ "$1" == "/usr/local/libexec/workcell/assurance.sh" ]]; then
    return 0
  fi
  builtin source "$@"
}
builtin source "`+scriptPath+`"
printf '%s\n' "$(workcell_control_plane_manifest_path)"
`, map[string]string{
		"WORKCELL_CONTROL_PLANE_MANIFEST": "/tmp/workcell-attacker-manifest.json",
	})
	if code != 0 {
		t.Fatalf("probe exit code = %d output=%q", code, output)
	}
	if strings.TrimSpace(output) != "/usr/local/libexec/workcell/control-plane-manifest.json" {
		t.Fatalf("control-plane manifest path = %q", strings.TrimSpace(output))
	}
}

func TestHomeControlPlaneRejectsManagedDirectoryTargets(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "runtime", "container", "home-control-plane.sh")
	for _, target := range []string{
		"/state/agent-home/.claude",
		"/state/agent-home/.codex",
		"/state/agent-home/.gemini",
		"/state/agent-home/.config/gh",
		"/state/agent-home/.config/gcloud",
		"/state/agent-home/.config/claude-code",
	} {
		target := target
		t.Run(filepath.Base(target), func(t *testing.T) {
			t.Parallel()

			probe := fmt.Sprintf(
				"set -euo pipefail\n"+
					"source() {\n"+
					"  if [[ \"$1\" == \"/usr/local/libexec/workcell/assurance.sh\" ]]; then\n"+
					"    return 0\n"+
					"  fi\n"+
					"  builtin source \"$@\"\n"+
					"}\n"+
					"builtin source %s\n"+
					"if workcell_target_is_allowed %s; then\n"+
					"  printf 'allowed\\n'\n"+
					"else\n"+
					"  printf 'blocked\\n'\n"+
					"fi\n",
				ShellQuote(scriptPath),
				ShellQuote(target),
			)
			code, output := runBashProbe(t, probe, nil)
			if code != 0 {
				t.Fatalf("probe exit code = %d output=%q", code, output)
			}
			if strings.TrimSpace(output) != "blocked" {
				t.Fatalf("target %s unexpectedly allowed: %q", target, output)
			}
		})
	}
}

func TestHomeControlPlaneRejectsTraversalTargets(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "runtime", "container", "home-control-plane.sh")
	for _, target := range []string{
		"/state/injected/../../state/agent-home/.codex/config.toml",
		"/state/agent-home/../agent-home/.claude.json",
		"/state/injected/./copy.txt",
	} {
		target := target
		t.Run(strings.ReplaceAll(target, "/", "_"), func(t *testing.T) {
			t.Parallel()

			probe := fmt.Sprintf(
				"set -euo pipefail\n"+
					"source() {\n"+
					"  if [[ \"$1\" == \"/usr/local/libexec/workcell/assurance.sh\" ]]; then\n"+
					"    return 0\n"+
					"  fi\n"+
					"  builtin source \"$@\"\n"+
					"}\n"+
					"builtin source %s\n"+
					"if workcell_target_is_allowed %s; then\n"+
					"  printf 'allowed\\n'\n"+
					"else\n"+
					"  printf 'blocked\\n'\n"+
					"fi\n",
				ShellQuote(scriptPath),
				ShellQuote(target),
			)
			code, output := runBashProbe(t, probe, nil)
			if code != 0 {
				t.Fatalf("probe exit code = %d output=%q", code, output)
			}
			if strings.TrimSpace(output) != "blocked" {
				t.Fatalf("target %s unexpectedly allowed: %q", target, output)
			}
		})
	}
}
func TestResolveWorkcellRealHomeRejectsWorkspaceOverride(t *testing.T) {
	t.Parallel()

	workspace := t.TempDir()
	overrideHome := filepath.Join(workspace, "attacker-home")
	if err := os.MkdirAll(overrideHome, 0o755); err != nil {
		t.Fatal(err)
	}
	scriptPath := filepath.Join(repoRoot(t), "scripts", "lib", "trusted-docker-client.sh")
	probe := fmt.Sprintf("set -euo pipefail\nROOT_DIR=%s\nsource %s\nresolve_workcell_real_home\n", ShellQuote(workspace), ShellQuote(scriptPath))
	code, output := runBashProbe(t, probe, map[string]string{
		"HOME":                      t.TempDir(),
		"WORKCELL_DOCKER_REAL_HOME": overrideHome,
	})
	if code == 0 {
		t.Fatalf("resolve_workcell_real_home unexpectedly accepted workspace override: %q", output)
	}
}

func TestWorkcellBootstrapResolvesRealHomeBeforeGoHostutil(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "scripts", "workcell")
	content, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	script := string(content)

	if strings.Contains(script, `REAL_HOME="$(go_hostutil path home)"`) {
		t.Fatalf("%s must not resolve REAL_HOME through go_hostutil during early bootstrap", scriptPath)
	}

	realHomeIndex := strings.Index(script, `REAL_HOME="$(resolve_workcell_real_home)"`)
	if realHomeIndex == -1 {
		t.Fatalf("%s must resolve REAL_HOME via resolve_workcell_real_home", scriptPath)
	}

	cacheRootIndex := strings.Index(script, `export WORKCELL_GO_CACHE_ROOT=`)
	if cacheRootIndex == -1 {
		t.Fatalf("%s must export WORKCELL_GO_CACHE_ROOT before early go_hostutil use", scriptPath)
	}
	if cacheRootIndex < realHomeIndex {
		t.Fatalf("%s exports WORKCELL_GO_CACHE_ROOT before REAL_HOME is resolved", scriptPath)
	}

	// go_hostutil now lives in scripts/lib/launcher/go-hostutil.sh, so it
	// becomes defined at the point scripts/workcell sources that module. The
	// ordering invariant therefore targets the source line: the module must be
	// sourced only after REAL_HOME is resolved and WORKCELL_GO_CACHE_ROOT is
	// exported, so the go_hostutil/go_colimautil wrappers can never run with an
	// unsanitised host home or Go cache root.
	goHostutilSourceIndex := strings.Index(script, `source "${ROOT_DIR}/scripts/lib/launcher/go-hostutil.sh"`)
	if goHostutilSourceIndex == -1 {
		t.Fatalf("%s must source scripts/lib/launcher/go-hostutil.sh", scriptPath)
	}
	if realHomeIndex > goHostutilSourceIndex {
		t.Fatalf("%s resolves REAL_HOME after go-hostutil.sh is sourced; want bootstrap home resolved first", scriptPath)
	}
	if cacheRootIndex > goHostutilSourceIndex {
		t.Fatalf("%s exports WORKCELL_GO_CACHE_ROOT after go-hostutil.sh is sourced; want cache root fixed first", scriptPath)
	}

	modulePath := filepath.Join(repoRoot(t), "scripts", "lib", "launcher", "go-hostutil.sh")
	moduleContent, err := os.ReadFile(modulePath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(moduleContent), `go_hostutil() {`) {
		t.Fatalf("%s must define go_hostutil", modulePath)
	}
}

func TestWorkcellRejectsHarnessOnlyCredentialResolverEnvBeforeBundlePreparation(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "scripts", "workcell")
	content, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	script := string(content)
	prepareIndex := strings.LastIndex(script, `prepare_injection_bundle "${AGENT}" "${MODE}"`)
	if prepareIndex == -1 {
		t.Fatalf("%s must prepare the injection bundle through prepare_injection_bundle", scriptPath)
	}
	for _, name := range []string{
		"WORKCELL_TEST_CODEX_AUTH_FILE",
		"WORKCELL_TEST_CLAUDE_KEYCHAIN_EXPORT_FILE",
	} {
		checkIndex := strings.Index(script, `if [[ -n "${`+name+`:-}" ]]; then`)
		if checkIndex == -1 {
			t.Fatalf("%s must reject harness-only env var %s", scriptPath, name)
		}
		if checkIndex > prepareIndex {
			t.Fatalf("%s must reject harness-only env var %s before preparing the injection bundle", scriptPath, name)
		}
		if strings.Contains(script, name+"=${"+name+"}") {
			t.Fatalf("%s must not forward caller-controlled %s into host credential resolution", scriptPath, name)
		}
	}
}

func TestWorkcellResolvesLaunchWorkspaceBeforeBundlePreparation(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "scripts", "workcell")
	content, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	script := string(content)
	prepareIndex := strings.LastIndex(script, `prepare_injection_bundle "${AGENT}" "${MODE}"`)
	if prepareIndex == -1 {
		t.Fatalf("%s must prepare the injection bundle through prepare_injection_bundle", scriptPath)
	}
	resolveIndex := strings.LastIndex(script[:prepareIndex], "\nresolve_launch_workspace\n")
	if resolveIndex == -1 {
		t.Fatalf("%s must resolve the launch workspace before preparing the injection bundle", scriptPath)
	}
	for _, expected := range []string{
		`[[ "${AUTH_STATUS}" -eq 0 ]]`,
		`[[ "${DOCTOR}" -eq 0 ]]`,
		`[[ "${INSPECT}" -eq 0 ]]`,
		`[[ "${GC}" -eq 0 ]]`,
		`[[ -z "${LOGS_KIND}" ]]`,
	} {
		if !strings.Contains(script, expected) {
			t.Fatalf("%s launch workspace resolver must preserve diagnostic exception %s", scriptPath, expected)
		}
	}
}

func TestWorkcellRejectsSensitiveWorkspaceBeforeExistenceCheck(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "scripts", "workcell")
	content, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	script := string(content)
	rejectIndex := strings.Index(script, `reject_broad_or_sensitive_workspace "${resolved_path}"`)
	if rejectIndex == -1 {
		t.Fatalf("%s must reject broad/sensitive resolved workspaces before existence checks", scriptPath)
	}
	existenceIndex := strings.Index(script, `if [[ ! -e "${resolved_path}" ]]; then`)
	if existenceIndex == -1 {
		t.Fatalf("%s must check resolved workspace existence", scriptPath)
	}
	if rejectIndex > existenceIndex {
		t.Fatalf("%s must reject broad/sensitive workspaces before missing-path errors", scriptPath)
	}
	if !strings.Contains(script, `reject_broad_or_sensitive_workspace "${path}"`) {
		t.Fatalf("%s validate_workspace must share the broad/sensitive rejection helper", scriptPath)
	}
}

func TestWorkcellForwardsColimaStartTimeoutThroughDetachedSessionHandoff(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "scripts", "workcell")
	content, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	script := string(content)
	for _, expected := range []string{
		`WORKCELL_COLIMA_START_TIMEOUT_SECONDS`,
		`monitor_env+=("WORKCELL_COLIMA_START_TIMEOUT_SECONDS=${WORKCELL_COLIMA_START_TIMEOUT_SECONDS}")`,
		`SESSION_START_ENV+=("WORKCELL_COLIMA_START_TIMEOUT_SECONDS=${WORKCELL_COLIMA_START_TIMEOUT_SECONDS}")`,
	} {
		if !strings.Contains(script, expected) {
			t.Fatalf("%s must preserve detached-session Colima start timeout setting %q", scriptPath, expected)
		}
	}
}

func TestWorkcellShadowsCopilotRepoHookControlPlane(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "scripts", "workcell")
	content, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	script := string(content)
	// git_index_control_plane_dir_roots and both find walks read one list.
	if !strings.Contains(script, "\n  .github/instructions .github/copilot .github/hooks .github/agents .github/skills\n") {
		t.Fatalf("%s must list .github/hooks in WORKSPACE_CONTROL_PLANE_DIRS", scriptPath)
	}
	// Both branches read the one slash list that
	// workspace_control_plane_slash_dir_paths builds from that list.
	sharedDirList := "    done <\"${slash_control_dirs}\"\n"
	if strings.Count(script, sharedDirList) != 2 {
		t.Fatalf("%s must use the Copilot repo hook control-plane list for both readonly VCS and safe-path shadowing", scriptPath)
	}
}

func TestEnsureGoRunEnvFallsBackToPerUserCacheWithoutHome(t *testing.T) {
	t.Parallel()

	tempDir := t.TempDir()
	scriptPath := filepath.Join(repoRoot(t), "scripts", "lib", "go-run-env.sh")
	expected := filepath.Join(tempDir, fmt.Sprintf("workcell-go-%d", os.Getuid()))

	code, output := runBashProbe(t, `set -euo pipefail
unset HOME XDG_CACHE_HOME WORKCELL_GO_CACHE_ROOT
source "`+scriptPath+`"
ensure_go_run_env
printf '%s\n' "${WORKCELL_GO_CACHE_ROOT}"
`, map[string]string{
		"HOME":                   "",
		"TMPDIR":                 tempDir,
		"XDG_CACHE_HOME":         "",
		"WORKCELL_GO_CACHE_ROOT": "",
	})
	if code != 0 {
		t.Fatalf("probe exit code = %d output=%q", code, output)
	}
	if strings.TrimSpace(output) != expected {
		t.Fatalf("WORKCELL_GO_CACHE_ROOT = %q, want %q", strings.TrimSpace(output), expected)
	}
}

func TestCheckPRShapeIgnoresAmbientGitConfig(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	origin := filepath.Join(t.TempDir(), "origin.git")
	if output, err := exec.Command("git", "init", "--bare", origin).CombinedOutput(); err != nil {
		t.Fatalf("git init --bare: %v output=%q", err, string(output))
	}
	if output, err := exec.Command("git", "init", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v output=%q", err, string(output))
	}
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v output=%q", args, err, string(output))
		}
	}

	runGit("config", "user.name", "Workcell Test")
	runGit("config", "user.email", "workcell-test@example.com")
	runGit("remote", "add", "origin", origin)
	if err := os.WriteFile(filepath.Join(repo, "tracked.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "tracked.txt")
	runGit("commit", "-m", "init")
	runGit("branch", "-M", "main")
	runGit("push", "-u", "origin", "main")
	runGit("switch", "-c", "feature/pr-shape-safe")
	if err := os.WriteFile(filepath.Join(repo, "tracked.txt"), []byte("feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("commit", "-am", "feature change")

	// The malicious fixture's own paths are incidental to what this test
	// asserts (ambient git config hijacking diff.external, not hostile
	// paths), and maliciousMarker is embedded in a double-quoted redirect
	// below: a hostile TMPDIR would make the hook write its marker to a
	// re-expanded $HOME instead, silently passing regardless of whether the
	// sandboxing actually held. Keep these three off TMPDIR.
	maliciousRoot := shortStartupProbeDir(t)
	maliciousHome := maliciousRoot
	maliciousMarker := filepath.Join(maliciousRoot, "diff.marker")
	maliciousDiff := filepath.Join(maliciousRoot, "malicious-diff.sh")
	// maliciousMarker is shell-safe by construction (see ExecFixtureDir), but
	// ShellQuote is used here as defense in depth rather than trusting a
	// literal double-quoted splice to stay safe.
	writeExecFile(t, maliciousDiff, []byte("#!/bin/sh\nprintf 'unexpected diff.external invocation\\n' >"+ShellQuote(maliciousMarker)+"\nexit 99\n"), 0o755)
	if err := os.WriteFile(filepath.Join(maliciousHome, ".gitconfig"), []byte("[diff]\n\texternal = "+maliciousDiff+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	scriptPath := filepath.Join(repoRoot(t), "scripts", "check-pr-shape.sh")
	// scriptPath and repo are embedded in a double-quoted shell literal below,
	// so a hostile TMPDIR's literal "$HOME" would otherwise be re-expanded by
	// bash before check-pr-shape.sh ever sees its --repo-root argument.
	code, output := runBashProbe(t, `set -euo pipefail
`+ShellQuote(scriptPath)+` --repo-root `+ShellQuote(repo)+` --base-ref refs/remotes/origin/main --head-ref HEAD --max-files 25 --max-lines 1200 --max-areas 8 --max-binaries 0
`, map[string]string{
		"HOME": maliciousHome,
	})
	if code != 0 {
		t.Fatalf("probe exit code = %d output=%q", code, output)
	}
	if strings.Contains(output, "failed") {
		t.Fatalf("check-pr-shape reported failure under ambient git config: %q", output)
	}
	if _, err := os.Stat(maliciousMarker); !os.IsNotExist(err) {
		t.Fatalf("malicious diff.external hook unexpectedly ran; marker error=%v", err)
	}
}

func TestCheckPRShapeCountsRenameDestinationArea(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	origin := filepath.Join(t.TempDir(), "origin.git")
	if output, err := exec.Command("git", "init", "--bare", origin).CombinedOutput(); err != nil {
		t.Fatalf("git init --bare: %v output=%q", err, string(output))
	}
	if output, err := exec.Command("git", "init", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v output=%q", err, string(output))
	}
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v output=%q", args, err, string(output))
		}
	}

	runGit("config", "user.name", "Workcell Test")
	runGit("config", "user.email", "workcell-test@example.com")
	runGit("remote", "add", "origin", origin)
	if err := os.WriteFile(filepath.Join(repo, "tracked.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "tracked.txt")
	runGit("commit", "-m", "init")
	runGit("branch", "-M", "main")
	runGit("push", "-u", "origin", "main")
	runGit("switch", "-c", "feature/rename-area")
	if err := os.MkdirAll(filepath.Join(repo, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	runGit("mv", "tracked.txt", "docs/renamed.txt")
	runGit("commit", "-m", "rename into docs")

	scriptPath := filepath.Join(repoRoot(t), "scripts", "check-pr-shape.sh")
	code, output := runBashProbe(t, `set -euo pipefail
`+ShellQuote(scriptPath)+` --repo-root `+ShellQuote(repo)+` --base-ref refs/remotes/origin/main --head-ref HEAD --max-files 25 --max-lines 1200 --max-areas 1 --max-binaries 0
`, nil)
	if code == 0 {
		t.Fatalf("check-pr-shape unexpectedly accepted a rename into a second top-level area: %q", output)
	}
	if !strings.Contains(output, "changed_areas=2") {
		t.Fatalf("check-pr-shape did not count both rename areas: %q", output)
	}
}

// TestCheckPRShapeIgnoresReplaceRefs: the session can write refs/replace. A
// replace ref that swaps the head commit for one that changes fewer files
// would make the shape gate count the wrong diff, while the push still sends
// the real commit.
func TestCheckPRShapeIgnoresReplaceRefs(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	origin := filepath.Join(t.TempDir(), "origin.git")
	if output, err := exec.Command("git", "init", "--bare", origin).CombinedOutput(); err != nil {
		t.Fatalf("git init --bare: %v output=%q", err, string(output))
	}
	if output, err := exec.Command("git", "init", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v output=%q", err, string(output))
	}
	runGit := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v output=%q", args, err, string(output))
		}
		return strings.TrimSpace(string(output))
	}

	runGit("config", "user.name", "Workcell Test")
	runGit("config", "user.email", "workcell-test@example.com")
	runGit("config", "commit.gpgsign", "false")
	runGit("remote", "add", "origin", origin)
	if err := os.WriteFile(filepath.Join(repo, "tracked.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "tracked.txt")
	runGit("commit", "-m", "init")
	runGit("branch", "-M", "main")
	runGit("push", "-u", "origin", "main")
	runGit("switch", "-c", "feature/small")
	if err := os.WriteFile(filepath.Join(repo, "tracked.txt"), []byte("small\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("commit", "-am", "one file")
	small := runGit("rev-parse", "HEAD")
	runGit("switch", "-c", "feature/wide", "main")
	for _, area := range []string{"a", "b", "c"} {
		if err := os.MkdirAll(filepath.Join(repo, area), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo, area, "file.txt"), []byte(area+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runGit("add", "-A")
	runGit("commit", "-m", "three areas")
	runGit("replace", runGit("rev-parse", "HEAD"), small)

	scriptPath := filepath.Join(repoRoot(t), "scripts", "check-pr-shape.sh")
	code, output := runBashProbe(t, `set -euo pipefail
`+ShellQuote(scriptPath)+` --repo-root `+ShellQuote(repo)+` --base-ref refs/remotes/origin/main --head-ref HEAD --max-files 25 --max-lines 1200 --max-areas 1 --max-binaries 0
`, nil)
	if code == 0 {
		t.Fatalf("check-pr-shape counted the replaced commit, not the head: %q", output)
	}
	if !strings.Contains(output, "changed_areas=3") {
		t.Fatalf("check-pr-shape did not count the three areas of the head: %q", output)
	}
}

// runtimeStartupPrologueScripts lists the runtime scripts whose prologue must
// clear BASH_ENV and ENV. Callers start several of them as plain
// `/bin/bash <script>`, which bypasses the shebang that would otherwise clear
// the two variables, so each script has to clear them for its own children.
var runtimeStartupPrologueScripts = []string{
	"development-wrapper.sh",
	"entrypoint.sh",
	"home-control-plane.sh",
	"provider-wrapper.sh",
	"runtime-user.sh",
}

const (
	runtimeStartupClearLine = "unset BASH_ENV ENV"
	// runtimeStartupGuardBlock must follow runtimeStartupClearLine immediately:
	// unset fails on a variable a planted startup file already marked readonly,
	// and errexit is not on yet, so the survival check is what stops the script.
	runtimeStartupGuardBlock = "[[ -z \"${BASH_ENV+set}${ENV+set}\" ]] || {\n" +
		"  echo 'Workcell refuses a pinned BASH_ENV or ENV startup file.' >&2\n" +
		"  exit 2\n" +
		"}\n"
)

// runtimeStartupPrologue returns the prologue of the named runtime script up to
// and including its runtimeStartupGuardBlock, and fails when the script runs any
// command before the clearing pair or separates the two.
func runtimeStartupPrologue(tb testing.TB, name string) string {
	tb.Helper()

	path := filepath.Join(repoRoot(tb), "runtime", "container", name)
	body, err := os.ReadFile(path)
	if err != nil {
		tb.Fatalf("read %s: %v", path, err)
	}
	lines := strings.Split(string(body), "\n")
	guardLines := strings.Count(runtimeStartupGuardBlock, "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == runtimeStartupClearLine {
			end := i + 1 + guardLines
			if end > len(lines) || strings.Join(lines[i+1:end], "\n")+"\n" != runtimeStartupGuardBlock {
				tb.Fatalf("%s does not follow %q with the survival guard", name, runtimeStartupClearLine)
			}
			return strings.Join(lines[:end], "\n") + "\n"
		}
		if i > 0 && trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			tb.Fatalf("%s runs %q before clearing BASH_ENV/ENV", name, trimmed)
		}
	}
	tb.Fatalf("%s prologue does not contain %q", name, runtimeStartupClearLine)
	return ""
}

// runChildStartupProbe runs prologue as `bash <file>` — the way entrypoint.sh
// and runtime-user.sh start their bash children — with BASH_ENV and ENV both
// pointing at a planted startup file, and reports how many times that file was
// sourced and how the script exited. The script's own shell always sources it
// once, because bypassing the shebang means the file is read before the script's
// first line; a second sourcing means the child bash read it too. When pin is
// set the planted file also marks both variables readonly, which is what an
// attacker who already reached that first sourcing would do to survive the
// unset.
func runChildStartupProbe(tb testing.TB, prologue string, pin bool) (sourced, exitCode int) {
	tb.Helper()

	// BASH_ENV/ENV's value is itself parameter-expanded by bash before use as
	// a filename, so a hostile TMPDIR's literal "$HOME" would re-expand to the
	// real $HOME and bash would silently source nothing — unrelated to what
	// this test asserts, so give the fixture a plain, TMPDIR-independent home.
	dir := shortStartupProbeDir(tb)
	log := filepath.Join(dir, "sourced.log")
	planted := filepath.Join(dir, "planted.sh")
	plantedBody := "echo sourced >>'" + log + "'\n"
	if pin {
		plantedBody += "readonly BASH_ENV ENV\n"
	}
	if err := os.WriteFile(planted, []byte(plantedBody), 0o600); err != nil {
		tb.Fatalf("write planted startup file: %v", err)
	}
	script := filepath.Join(dir, "prologue.sh")
	if err := os.WriteFile(script, []byte(prologue+"/bin/bash -c ':'\n"), 0o600); err != nil {
		tb.Fatalf("write prologue script: %v", err)
	}

	cmd := exec.Command("bash", script)
	cmd.Env = append(os.Environ(), "BASH_ENV="+planted, "ENV="+planted)
	output, err := cmd.CombinedOutput()
	if err != nil {
		exitErr, ok := err.(*exec.ExitError)
		if !ok {
			tb.Fatalf("prologue probe failed: %v (%s)", err, output)
		}
		exitCode = exitErr.ExitCode()
	}
	body, readErr := os.ReadFile(log)
	if readErr != nil {
		tb.Fatalf("read sourcing log: %v", readErr)
	}
	return strings.Count(string(body), "sourced\n"), exitCode
}

// TestRuntimeScriptProloguesClearBashStartupFilesForChildren pins the prologue
// that keeps a plain-bash child of a runtime script from sourcing an
// attacker-supplied BASH_ENV/ENV startup file. Each case carries its own
// negative control: drop the line under test and the child sources the planted
// file.
func TestRuntimeScriptProloguesClearBashStartupFilesForChildren(t *testing.T) {
	t.Parallel()

	for _, name := range runtimeStartupPrologueScripts {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			prologue := runtimeStartupPrologue(t, name)
			if got, code := runChildStartupProbe(t, prologue, false); got != 1 || code != 0 {
				t.Fatalf("%s: planted startup file sourced %d times (exit %d), want 1 and exit 0 (the script's own shell only)", name, got, code)
			}
			// The pre-change prologue: neither line present.
			bare := strings.Replace(prologue, runtimeStartupGuardBlock, "", 1)
			bare = strings.Replace(bare, runtimeStartupClearLine+"\n", "", 1)
			if got, _ := runChildStartupProbe(t, bare, false); got != 2 {
				t.Fatalf("%s: control without the clearing pair sourced the planted file %d times, want 2 (script and child)", name, got)
			}

			// A planted file that pins both variables readonly makes the unset
			// fail while errexit is still off, so the guard has to stop the
			// script before it starts a child.
			if got, code := runChildStartupProbe(t, prologue, true); got != 1 || code != 2 {
				t.Fatalf("%s: pinned startup file sourced %d times (exit %d), want 1 and exit 2 (refused before the child)", name, got, code)
			}
			withoutGuard := strings.Replace(prologue, runtimeStartupGuardBlock, "", 1)
			if got, _ := runChildStartupProbe(t, withoutGuard, true); got != 2 {
				t.Fatalf("%s: control without the survival guard sourced the pinned file %d times, want 2 (script and child)", name, got)
			}
		})
	}
}

// safeGitWrapperProbe gives a probe the launcher's safe Git wrapper, which the
// index helpers read through, and plain stand-ins for the two host command
// runners. %[1]s is the launcher path, as in each probe that uses it.
const safeGitWrapperProbe = `eval "$(sed -n -e '/^workspace_git_filter_override_args() {$/,/^}$/p' -e '/^run_workspace_safe_git_command_in_dir() {$/,/^}$/p' %[1]s)"
run_clean_host_command() { "$@"; }
run_clean_host_command_in_dir() { local dir="$1"; shift; (cd "${dir}" && "$@"); }
HOST_GIT_BIN="$(command -v git)"
`

// Gemini reads <cwd>/.gemini/.env ahead of the managed ~/.gemini/.env, and
// advanced.ignoreLocalEnv does not cover that path, so the control-plane mask
// must not materialize a tracked .gemini/.env.
func TestWorkcellShadowDirSkipsGeminiDotEnv(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "scripts", "workcell")
	workspace := t.TempDir()
	shadowRoot := t.TempDir()
	probe := fmt.Sprintf(`set -euo pipefail
eval "$(sed -n -e '/^workspace_is_git_worktree() {$/,/^}$/p' -e '/^git_index_materialize_regular_file() {$/,/^}$/p' -e '/^git_index_populate_shadow_dir() {$/,/^}$/p' %[1]s)"
`+safeGitWrapperProbe+`CONTROL_PLANE_SHADOW_ROOT=%[3]s
cd %[2]s
git init -q
for dir in .gemini nested/.gemini; do
  mkdir -p "${dir}"
  printf 'GEMINI_SYSTEM_MD=/workspace/sys.md\n' >"${dir}/.env"
  printf '{}\n' >"${dir}/settings.json"
done
git add -A
for dir in .gemini nested/.gemini; do
  git_index_populate_shadow_dir %[2]s "${dir}" "%[3]s/dirs/${dir}"
  test -f "%[3]s/dirs/${dir}/settings.json"
  if test -e "%[3]s/dirs/${dir}/.env"; then
    echo "materialized ${dir}/.env"
    exit 1
  fi
done
`, ShellQuote(scriptPath), ShellQuote(workspace), ShellQuote(shadowRoot))
	code, output := runBashProbe(t, probe, nil)
	if code != 0 {
		t.Fatalf("control-plane mask materialized a workspace .gemini/.env: exit %d: %s", code, output)
	}
}

// TestGitIndexControlPlaneDirRoots runs git_index_control_plane_dir_roots on a
// fixture index: each listed control-plane directory is a root at the top and
// below it, and a look-alike name is not.
func TestGitIndexControlPlaneDirRoots(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "scripts", "workcell")
	workspace := t.TempDir()
	probe := fmt.Sprintf(`set -euo pipefail
eval "$(sed -n -e '/^WORKSPACE_CONTROL_PLANE_DIRS=($/,/^)$/p' -e '/^workspace_is_git_worktree() {$/,/^}$/p' -e '/^git_index_control_plane_dir_roots() {$/,/^}$/p' %[1]s)"
`+safeGitWrapperProbe+`cd %[2]s
git init -q
for path in .amp/settings.json nested/.amp/plugins/p.js .goose/config.yaml x/.agents/plugins/p/hooks.json .codex/config.toml .github/hooks/h.json x/.agents/skills/s.md y/.github/hooks/h.json .ampx/a plain.txt; do
  mkdir -p "$(dirname "${path}")"
  printf 'x\n' >"${path}"
done
git add -A
git_index_control_plane_dir_roots %[2]s | LC_ALL=C sort -zu | tr '\0' ' '
`, ShellQuote(scriptPath), ShellQuote(workspace))
	code, output := runBashProbe(t, probe, nil)
	want := ".amp .codex .github/hooks .goose nested/.amp x/.agents/plugins x/.agents/skills y/.github/hooks "
	if code != 0 || output != want {
		t.Fatalf("git_index_control_plane_dir_roots = %q (exit %d), want %q", output, code, want)
	}
}

// handMadeGitIndex returns a version 2 Git index that holds one entry with the
// stored path, as given. Git refuses to add a path that is absolute or has a
// .. component, so only a hand-made index holds one. The entry names no
// object, and the trailer holds no checksum: Git reads such an index.
func handMadeGitIndex(stored string) []byte {
	index := []byte{'D', 'I', 'R', 'C', 0, 0, 0, 2, 0, 0, 0, 1}
	entry := make([]byte, 62)
	entry[26], entry[27] = 0x81, 0xa4 // mode 100644
	entry[60], entry[61] = byte(len(stored)>>8), byte(len(stored))
	entry = append(entry, stored...)
	entry = append(entry, make([]byte, 8-len(entry)%8)...)
	return append(append(index, entry...), make([]byte, 20)...)
}

// TestGitIndexReadersRejectUnsafeStoredPaths runs the two readers that turn
// stored index paths into mask paths on a hand-made index. Git prints a stored
// path as it is. A mask path that is absolute or has a .. component names a
// host path outside the staging root, so each reader must fail at such a path
// and print nothing. A stored path below the workspace is the control.
func TestGitIndexReadersRejectUnsafeStoredPaths(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "scripts", "workcell")
	root := t.TempDir()
	want := ""
	for _, test := range []struct {
		name, stored string
		unsafe       bool
	}{
		{"inside", "inside/.claude/.goosehints", false},
		{"climbs", "../outside/.claude/.goosehints", true},
		{"inner", "inside/../../outside/.claude/.goosehints", true},
		{"absolute", "/outside/.claude/.goosehints", true},
	} {
		if err := os.WriteFile(filepath.Join(root, test.name+".index"), handMadeGitIndex(test.stored), 0o600); err != nil {
			t.Fatal(err)
		}
		if test.unsafe {
			want += fmt.Sprintf("%s: git=%s roots= status=1 files= status=1 rejected=2\n", test.name, test.stored)
		} else {
			want += fmt.Sprintf("%s: git=%s roots=inside/.claude  status=0 files=%s  status=0 rejected=0\n", test.name, test.stored, test.stored)
		}
	}
	probe := fmt.Sprintf(`set -euo pipefail
eval "$(sed -n -e '/^WORKSPACE_CONTROL_PLANE_DIRS=($/,/^)$/p' -e '/^WORKSPACE_CONTROL_PLANE_NESTED_FILES=(/p' -e '/^workspace_is_git_worktree() {$/,/^}$/p' -e '/^workspace_control_plane_nested_file_paths() {$/,/^}$/p' -e '/^git_index_control_plane_dir_roots() {$/,/^}$/p' %[1]s)"
`+safeGitWrapperProbe+`cd %[2]s
for name in inside climbs inner absolute; do
  git init -q "${name}"
  cp "${name}.index" "${name}/.git/index"
  stored="$(git -C "${name}" ls-files --cached)"
  roots_status=0
  roots="$(git_index_control_plane_dir_roots "${PWD}/${name}" 2>"${name}.roots.err" | tr '\0' ' ')" || roots_status=$?
  files_status=0
  files="$(workspace_control_plane_nested_file_paths "${PWD}/${name}" 2>"${name}.files.err" | tr '\0' ' ')" || files_status=$?
  rejected=0
  for reader in roots files; do
    if grep -q -F -x "Workcell blocked control-plane shadow materialization: unsafe path in git index rejected: ${stored}" "${name}.${reader}.err"; then
      rejected=$((rejected + 1))
    fi
  done
  printf '%%s: git=%%s roots=%%s status=%%s files=%%s status=%%s rejected=%%s\n' "${name}" "${stored}" "${roots}" "${roots_status}" "${files}" "${files_status}" "${rejected}"
done
`, ShellQuote(scriptPath), ShellQuote(root))
	code, output := runBashProbe(t, probe, nil)
	if code != 0 || output != want {
		t.Fatalf("index readers on hand-made stored paths: exit %d, output:\n%swant:\n%s", code, output, want)
	}
}

// TestWorkspaceControlPlaneFiles reads the file list that both safe-path
// loops mask: each agent instruction file and each MCP config.
func TestWorkspaceControlPlaneFiles(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "scripts", "workcell")
	probe := fmt.Sprintf(`set -euo pipefail
eval "$(sed -n '/^WORKSPACE_CONTROL_PLANE_FILES=($/,/^)$/p' %[1]s)"
printf '%%s ' "${WORKSPACE_CONTROL_PLANE_FILES[@]}"
`, ShellQuote(scriptPath))
	code, output := runBashProbe(t, probe, nil)
	want := "AGENTS.md CLAUDE.md GEMINI.md .mcp.json .github/mcp.json .github/copilot-instructions.md "
	if code != 0 || output != want {
		t.Fatalf("WORKSPACE_CONTROL_PLANE_FILES = %q (exit %d), want %q", output, code, want)
	}
}

// TestWorkspaceControlPlaneNestedFilePaths runs the any-depth file walk on a
// fixture: a .goosehints file tracked below the top, untracked below it, and
// tracked but deleted from the working tree at the top and below it each
// count; a copy under .git and a look-alike name do not. A walk that cannot
// read the workspace fails.
func TestWorkspaceControlPlaneNestedFilePaths(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "scripts", "workcell")
	workspace := t.TempDir()
	probe := fmt.Sprintf(`set -euo pipefail
eval "$(sed -n -e '/^WORKSPACE_CONTROL_PLANE_NESTED_FILES=(/p' -e '/^workspace_is_git_worktree() {$/,/^}$/p' -e '/^workspace_control_plane_nested_file_paths() {$/,/^}$/p' %[1]s)"
`+safeGitWrapperProbe+`cd %[2]s
git init -q
for path in .goosehints a/b/.goosehints e/.goosehints d/.goosehints.bak; do
  mkdir -p "$(dirname "${path}")"
  printf 'x\n' >"${path}"
done
git add -A
rm .goosehints e/.goosehints
mkdir -p c .git/x
printf 'x\n' >c/.goosehints
printf 'x\n' >.git/x/.goosehints
if workspace_control_plane_nested_file_paths %[2]s/missing >/dev/null 2>&1; then
  echo "a failed walk returned 0"
fi
workspace_control_plane_nested_file_paths %[2]s | LC_ALL=C sort -zu | tr '\0' ' '
`, ShellQuote(scriptPath), ShellQuote(workspace))
	code, output := runBashProbe(t, probe, nil)
	want := ".goosehints a/b/.goosehints c/.goosehints e/.goosehints "
	if code != 0 || output != want {
		t.Fatalf("workspace_control_plane_nested_file_paths = %q (exit %d), want %q", output, code, want)
	}
}

// TestWorkspaceIndexReadsDoNotRunWorkspaceFsmonitor reads the index of a
// workspace whose own Git config names a core.fsmonitor program, through each
// launcher helper that reads it. Git runs that program each time it reads an
// index, and the config is workspace content, so no helper may run it. The
// control reads the same index with plain git and must run it.
func TestWorkspaceIndexReadsDoNotRunWorkspaceFsmonitor(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "scripts", "workcell")
	workspace := t.TempDir()
	shadowRoot := t.TempDir()
	// Git executes the program, so it needs an exec-capable directory.
	fixtureRoot := shortStartupProbeDir(t)
	marker := filepath.Join(fixtureRoot, "fsmonitor.marker")
	program := filepath.Join(fixtureRoot, "fsmonitor.sh")
	writeExecFile(t, program, []byte("#!/bin/sh\nprintf 'fsmonitor invocation\\n' >>"+ShellQuote(marker)+"\n"), 0o755)

	probe := fmt.Sprintf(`set -euo pipefail
eval "$(sed -n -e '/^WORKSPACE_CONTROL_PLANE_DIRS=($/,/^)$/p' -e '/^WORKSPACE_CONTROL_PLANE_NESTED_FILES=(/p' -e '/^workspace_is_git_worktree() {$/,/^}$/p' -e '/^git_index_has_path() {$/,/^}$/p' -e '/^git_index_path_mode() {$/,/^}$/p' -e '/^git_index_materialize_regular_file() {$/,/^}$/p' -e '/^git_index_populate_shadow_dir() {$/,/^}$/p' -e '/^workspace_control_plane_nested_file_paths() {$/,/^}$/p' -e '/^git_index_control_plane_dir_roots() {$/,/^}$/p' %[1]s)"
`+safeGitWrapperProbe+`CONTROL_PLANE_SHADOW_ROOT=%[3]s
cd %[2]s
git init -q
mkdir -p .codex
printf 'x\n' >.codex/config.toml
printf 'x\n' >.goosehints
git add -A
git config core.fsmonitor %[4]s
git_index_has_path %[2]s .codex/config.toml
[[ "$(git_index_path_mode %[2]s .codex/config.toml)" == 100644 ]]
git_index_materialize_regular_file %[2]s .codex/config.toml %[3]s/files/config.toml
git_index_populate_shadow_dir %[2]s .codex %[3]s/dirs/.codex
[[ "$(workspace_control_plane_nested_file_paths %[2]s | LC_ALL=C sort -zu | tr '\0' ' ')" == ".goosehints " ]]
[[ "$(git_index_control_plane_dir_roots %[2]s | LC_ALL=C sort -zu | tr '\0' ' ')" == ".codex " ]]
if [[ -e %[5]s ]]; then
  echo "a launcher index read ran the workspace core.fsmonitor program"
  exit 1
fi
git ls-files >/dev/null
if [[ ! -e %[5]s ]]; then
  echo "control: a plain index read did not run the workspace core.fsmonitor program"
  exit 1
fi
`, ShellQuote(scriptPath), ShellQuote(workspace), ShellQuote(shadowRoot), ShellQuote(program), ShellQuote(marker))
	code, output := runBashProbe(t, probe, nil)
	if code != 0 {
		t.Fatalf("launcher index reads on a workspace with core.fsmonitor: exit %d: %s", code, output)
	}
}

// TestRegisterWorkspaceControlPlaneDirMountRefusesSymlinkedParent mounts a
// slash-qualified control directory with --allow-control-plane-vcs: a real
// .agents/plugins is mounted, and one reached through a symlinked .agents is
// refused before any mount.
func TestRegisterWorkspaceControlPlaneDirMountRefusesSymlinkedParent(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "scripts", "workcell")
	root := t.TempDir()
	probe := fmt.Sprintf(`set -euo pipefail
eval "$(sed -n -e '/^refuse_symlinked_workspace_parent_component() {$/,/^}$/p' -e '/^refuse_redirected_workspace_control_path() {$/,/^}$/p' -e '/^workspace_symlinked_parent_component() {$/,/^}$/p' -e '/^workspace_container_path_resolve() {$/,/^}$/p' -e '/^register_workspace_control_plane_dir_mount() {$/,/^}$/p' %[1]s)"
git_index_has_path() { return 1; }
register_shadow_mount() { echo "mount $2"; }
mkdir -p %[2]s/real/.agents/plugins %[2]s/outside/plugins %[2]s/linked
ln -s %[2]s/outside %[2]s/linked/.agents
register_workspace_control_plane_dir_mount %[2]s/real .agents/plugins
( register_workspace_control_plane_dir_mount %[2]s/linked .agents/plugins ) && echo "linked parent mounted" || echo "linked rc=$?"
`, ShellQuote(scriptPath), ShellQuote(root))
	code, output := runBashProbe(t, probe, nil)
	if code != 0 || !strings.Contains(output, "mount /workspace/.agents/plugins\n") || !strings.Contains(output, "linked rc=2") ||
		!strings.Contains(output, "parent component is a symlink") {
		t.Fatalf("register_workspace_control_plane_dir_mount: exit %d, output:\n%s", code, output)
	}
}

// TestHomeControlPlaneExportsEgressCACert covers the session CA trust: no
// manifest or no listed CA leaves NODE_EXTRA_CA_CERTS and CODEX_CA_CERTIFICATE
// unset, and never sets SSL_CERT_FILE, which the exec guard refuses;
// a listed CA and CA bundle set them to the bundle paths, and a listed file
// that is missing, a symlink, or outside the bundle stops, as does a listed CA
// without a listed CA bundle.
func TestHomeControlPlaneExportsEgressCACert(t *testing.T) {
	t.Parallel()

	probe := `set -euo pipefail
workcell_die() { printf 'died: %s\n' "$*" >&2; exit 3; }
source() {
  if [[ "$1" == "/usr/local/libexec/workcell/assurance.sh" ]]; then
    return 0
  fi
  builtin source "$@"
}
builtin source "${PROBE_SCRIPT}"
WORKCELL_SESSION_INJECTION_MANIFEST="${SESSION_MANIFEST-}"
unset NODE_EXTRA_CA_CERTS SSL_CERT_FILE CODEX_CA_CERTIFICATE
workcell_export_egress_ca_cert
printf 'extra=%s codex=%s ssl=%s\n' "${NODE_EXTRA_CA_CERTS-unset}" "${CODEX_CA_CERTIFICATE-unset}" "${SSL_CERT_FILE-unset}"
`
	const both = `{"egress_ca_cert":"egress-ca.pem","egress_ca_bundle":"egress-ca-bundle.pem"}`
	const missing = "died: Workcell expected the session CA file that the injection manifest lists: "
	cases := []struct {
		name, metadata string
		file, link     bool
		bundle, blink  bool
		manifest       bool
		agent          bool // the agent named a manifest outside the bundle mount
		wantCode       int
		want           string
	}{
		{name: "no manifest", wantCode: 0, want: "extra=unset codex=unset ssl=unset\n"},
		{name: "no CA listed", manifest: true, metadata: `{}`, wantCode: 0, want: "extra=unset codex=unset ssl=unset\n"},
		{name: "CA listed", manifest: true, metadata: both, file: true, bundle: true, wantCode: 0, want: "extra=BUNDLE/egress-ca.pem codex=BUNDLE/egress-ca-bundle.pem ssl=unset\n"},
		{name: "CA missing", manifest: true, metadata: both, bundle: true, wantCode: 1, want: missing + "BUNDLE/egress-ca.pem\n"},
		{name: "CA symlink", manifest: true, metadata: both, link: true, bundle: true, wantCode: 1, want: missing + "BUNDLE/egress-ca.pem\n"},
		{name: "CA outside bundle", manifest: true, metadata: `{"egress_ca_cert":"../egress-ca.pem"}`, wantCode: 1, want: "died: Invalid Workcell injection source path: ../egress-ca.pem\n"},
		{name: "CA bundle not listed", manifest: true, metadata: `{"egress_ca_cert":"egress-ca.pem"}`, file: true, bundle: true, wantCode: 3, want: "died: Workcell expected the injection manifest to list the session CA bundle.\n"},
		{name: "CA bundle missing", manifest: true, metadata: both, file: true, wantCode: 1, want: missing + "BUNDLE/egress-ca-bundle.pem\n"},
		{name: "CA bundle symlink", manifest: true, metadata: both, file: true, blink: true, wantCode: 1, want: missing + "BUNDLE/egress-ca-bundle.pem\n"},
		{name: "CA bundle outside bundle", manifest: true, metadata: `{"egress_ca_cert":"egress-ca.pem","egress_ca_bundle":"../b.pem"}`, file: true, wantCode: 1, want: "died: Invalid Workcell injection source path: ../b.pem\n"},
		{name: "agent manifest", manifest: true, agent: true, metadata: both, file: true, bundle: true, wantCode: 1, want: "died: Workcell refused an injection manifest that is not the session bundle: BUNDLE/manifest.json\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			bundle := t.TempDir()
			env := map[string]string{
				"PROBE_SCRIPT":                filepath.Join(repoRoot(t), "runtime", "container", "home-control-plane.sh"),
				"WORKCELL_INJECTION_MANIFEST": "",
			}
			if tc.manifest {
				manifest := filepath.Join(bundle, "manifest.json")
				if err := os.WriteFile(manifest, []byte(`{"version":1,"metadata":`+tc.metadata+`}`), 0o600); err != nil {
					t.Fatal(err)
				}
				env["WORKCELL_INJECTION_MANIFEST"] = manifest
				env["SESSION_MANIFEST"] = manifest
				if tc.agent {
					env["SESSION_MANIFEST"] = "/opt/workcell/host-injections/manifest.json"
				}
			}
			for _, f := range []struct {
				name       string
				file, link bool
			}{{"egress-ca.pem", tc.file, tc.link}, {"egress-ca-bundle.pem", tc.bundle, tc.blink}} {
				path := filepath.Join(bundle, f.name)
				if f.file {
					if err := os.WriteFile(path, []byte("-----BEGIN CERTIFICATE-----\n"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				if f.link {
					if err := os.WriteFile(path+".real", nil, 0o600); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(f.name+".real", path); err != nil {
						t.Fatal(err)
					}
				}
			}
			code, output := runBashProbe(t, probe, env)
			want := strings.ReplaceAll(tc.want, "BUNDLE", bundle)
			// Exact output: a path the bundle cannot hold stops at that
			// check, with one message.
			if code != tc.wantCode || output != want {
				t.Fatalf("probe = %d %q, want %d and %q", code, output, tc.wantCode, want)
			}
		})
	}
}

// TestProviderWrapperClearsCodexCACertificate proves that the provider
// wrapper clears CODEX_CA_CERTIFICATE before it sets it from the session
// bundle, so an agent cannot point Codex at its own trust root.
func TestProviderWrapperClearsCodexCACertificate(t *testing.T) {
	t.Parallel()
	probe := `set -euo pipefail
eval "$(sed -n '/^sanitize_provider_env() {$/,/^}$/p' "${PROBE_SCRIPT}")"
workcell_sanitize_git_runtime_env() { :; }
export CODEX_CA_CERTIFICATE=/workspace/evil.pem SSL_CERT_FILE=/workspace/evil.pem NODE_EXTRA_CA_CERTS=/workspace/evil.pem
sanitize_provider_env
printf '%s|%s|%s\n' "${CODEX_CA_CERTIFICATE-unset}" "${SSL_CERT_FILE-unset}" "${NODE_EXTRA_CA_CERTS-unset}"
`
	code, output := runBashProbe(t, probe, map[string]string{"PROBE_SCRIPT": filepath.Join(repoRoot(t), "runtime", "container", "provider-wrapper.sh")})
	if code != 0 || output != "unset|unset|unset\n" {
		t.Fatalf("probe = %d %q, want every CA variable cleared", code, output)
	}
}

// TestProviderWrapperClearsGeminiTrustEnv proves that the provider wrapper
// clears each Gemini env variable that skips folder trust, turns it off or
// moves the seeded settings and trust files, and keeps the others.
// geminiPinnedEnv lists the env variables that the provider wrapper pins for
// Gemini to an empty value, so that a .env file cannot set them again.
var geminiPinnedEnv = []string{
	"GEMINI_SANDBOX_IMAGE", "GEMINI_SANDBOX_IMAGE_DEFAULT", "GEMINI_SANDBOX_PROXY_COMMAND",
	"BUILD_SANDBOX", "SANDBOX", "SANDBOX_FLAGS", "SANDBOX_MOUNTS", "SANDBOX_ENV", "SANDBOX_PORTS",
	"SANDBOX_SET_UID_GID", "SEATBELT_PROFILE",
	"GEMINI_CLI_TRUST_WORKSPACE", "GEMINI_CLI_TRUSTED_FOLDERS_PATH", "GEMINI_CLI_HOME",
	"GEMINI_CLI_SYSTEM_SETTINGS_PATH", "GEMINI_CLI_SYSTEM_DEFAULTS_PATH",
	"GEMINI_CLI_INTEGRATION_TEST", "VITEST", "GEMINI_EXP",
	"GEMINI_CLI_IDE_AUTH_TOKEN", "GEMINI_CLI_IDE_PID", "GEMINI_CLI_IDE_SERVER_PORT",
	"GEMINI_CLI_IDE_SERVER_STDIO_ARGS", "GEMINI_CLI_IDE_SERVER_STDIO_COMMAND",
	"GEMINI_CLI_IDE_WORKSPACE_PATH",
	"GEMINI_SYSTEM_MD", "GEMINI_WRITE_SYSTEM_MD", "GEMINI_CLI_EXP_AGENT",
	"GEMINI_CLI_EXTENSION_REGISTRY_URI",
	"GEMINI_TELEMETRY_ENABLED", "GEMINI_TELEMETRY_TRACES_ENABLED", "GEMINI_TELEMETRY_OTLP_ENDPOINT",
	"GEMINI_TELEMETRY_OTLP_HEADERS", "GEMINI_TELEMETRY_LOG_PROMPTS", "GEMINI_TELEMETRY_OUTFILE",
	"GEMINI_TELEMETRY_USE_COLLECTOR", "GEMINI_TELEMETRY_USE_CLI_AUTH", "GEMINI_PROMPT_AGENTCONTEXTS",
	"GEMINI_PROMPT_AGENTSKILLS", "GEMINI_PROMPT_COREMANDATES", "GEMINI_PROMPT_FINALREMINDER",
	"GEMINI_PROMPT_GIT", "GEMINI_PROMPT_HOOKCONTEXT", "GEMINI_PROMPT_INTERACTIVEYOLOMODE",
	"GEMINI_PROMPT_OPERATIONALGUIDELINES", "GEMINI_PROMPT_PLANNINGWORKFLOW", "GEMINI_PROMPT_PREAMBLE",
	"GEMINI_PROMPT_PRIMARYWORKFLOWS", "GEMINI_PROMPT_SANDBOX", "GEMINI_CLI_ACTIVITY_LOG_TARGET",
	"GEMINI_DEBUG_LOG_FILE", "GEMINI_CONTEXT_TRACE_DIR", "GEMINI_CLI_CUSTOM_HEADERS",
	"GEMINI_DEFAULT_AUTH_TYPE", "GEMINI_API_KEY_AUTH_MECHANISM", "GEMINI_CLI_USE_COMPUTE_ADC",
	"GEMINI_FORCE_FILE_STORAGE", "GEMINI_FORCE_ENCRYPTED_FILE_STORAGE",
	"GOOGLE_EXTERNAL_ACCOUNT_ALLOW_EXECUTABLES", "GOOGLE_API_CERTIFICATE_CONFIG",
	"GRPC_DEFAULT_SSL_ROOTS_FILE_PATH", "NODE_TLS_REJECT_UNAUTHORIZED", "GITHUB_TOKEN",
	"OTEL_ATTRIBUTE_COUNT_LIMIT", "OTEL_ATTRIBUTE_VALUE_LENGTH_LIMIT", "OTEL_BLRP_EXPORT_TIMEOUT",
	"OTEL_BLRP_MAX_EXPORT_BATCH_SIZE", "OTEL_BLRP_MAX_QUEUE_SIZE", "OTEL_BLRP_SCHEDULE_DELAY",
	"OTEL_BSP_EXPORT_TIMEOUT", "OTEL_BSP_MAX_EXPORT_BATCH_SIZE", "OTEL_BSP_MAX_QUEUE_SIZE",
	"OTEL_BSP_SCHEDULE_DELAY", "OTEL_CONFIG_FILE", "OTEL_EVENT_ATTRIBUTE_COUNT_LIMIT",
	"OTEL_EXPORTER_OTLP_CERTIFICATE", "OTEL_EXPORTER_OTLP_CLIENT_CERTIFICATE",
	"OTEL_EXPORTER_OTLP_CLIENT_KEY", "OTEL_EXPORTER_OTLP_COMPRESSION", "OTEL_EXPORTER_OTLP_ENDPOINT",
	"OTEL_EXPORTER_OTLP_HEADERS", "OTEL_EXPORTER_OTLP_INSECURE", "OTEL_EXPORTER_OTLP_LOGS_CERTIFICATE",
	"OTEL_EXPORTER_OTLP_LOGS_CLIENT_CERTIFICATE", "OTEL_EXPORTER_OTLP_LOGS_CLIENT_KEY",
	"OTEL_EXPORTER_OTLP_LOGS_COMPRESSION", "OTEL_EXPORTER_OTLP_LOGS_ENDPOINT",
	"OTEL_EXPORTER_OTLP_LOGS_HEADERS", "OTEL_EXPORTER_OTLP_LOGS_INSECURE",
	"OTEL_EXPORTER_OTLP_LOGS_PROTOCOL", "OTEL_EXPORTER_OTLP_LOGS_TIMEOUT",
	"OTEL_EXPORTER_OTLP_METRICS_CERTIFICATE", "OTEL_EXPORTER_OTLP_METRICS_CLIENT_CERTIFICATE",
	"OTEL_EXPORTER_OTLP_METRICS_CLIENT_KEY", "OTEL_EXPORTER_OTLP_METRICS_COMPRESSION",
	"OTEL_EXPORTER_OTLP_METRICS_DEFAULT_HISTOGRAM_AGGREGATION", "OTEL_EXPORTER_OTLP_METRICS_ENDPOINT",
	"OTEL_EXPORTER_OTLP_METRICS_HEADERS", "OTEL_EXPORTER_OTLP_METRICS_INSECURE",
	"OTEL_EXPORTER_OTLP_METRICS_PROTOCOL", "OTEL_EXPORTER_OTLP_METRICS_TEMPORALITY_PREFERENCE",
	"OTEL_EXPORTER_OTLP_METRICS_TIMEOUT", "OTEL_EXPORTER_OTLP_PROTOCOL", "OTEL_EXPORTER_OTLP_TIMEOUT",
	"OTEL_EXPORTER_OTLP_TRACES_CERTIFICATE", "OTEL_EXPORTER_OTLP_TRACES_CLIENT_CERTIFICATE",
	"OTEL_EXPORTER_OTLP_TRACES_CLIENT_KEY", "OTEL_EXPORTER_OTLP_TRACES_COMPRESSION",
	"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "OTEL_EXPORTER_OTLP_TRACES_HEADERS",
	"OTEL_EXPORTER_OTLP_TRACES_INSECURE", "OTEL_EXPORTER_OTLP_TRACES_PROTOCOL",
	"OTEL_EXPORTER_OTLP_TRACES_TIMEOUT", "OTEL_EXPORTER_PROMETHEUS_HOST",
	"OTEL_EXPORTER_PROMETHEUS_PORT", "OTEL_EXPORTER_ZIPKIN_ENDPOINT",
	"OTEL_LINK_ATTRIBUTE_COUNT_LIMIT", "OTEL_LOGRECORD_ATTRIBUTE_COUNT_LIMIT",
	"OTEL_LOGRECORD_ATTRIBUTE_VALUE_LENGTH_LIMIT", "OTEL_LOGS_EXPORTER", "OTEL_LOG_LEVEL",
	"OTEL_METRICS_EXEMPLAR_FILTER", "OTEL_METRICS_EXPORTER", "OTEL_METRIC_EXPORT_INTERVAL",
	"OTEL_METRIC_EXPORT_TIMEOUT", "OTEL_NODE_EXPERIMENTAL_SDK_METRICS", "OTEL_NODE_RESOURCE_DETECTORS",
	"OTEL_PROPAGATORS", "OTEL_RESOURCE_ATTRIBUTES", "OTEL_SDK_DISABLED", "OTEL_SERVICE_NAME",
	"OTEL_SPAN_ATTRIBUTE_COUNT_LIMIT", "OTEL_SPAN_ATTRIBUTE_PER_EVENT_COUNT_LIMIT",
	"OTEL_SPAN_ATTRIBUTE_PER_LINK_COUNT_LIMIT", "OTEL_SPAN_ATTRIBUTE_VALUE_LENGTH_LIMIT",
	"OTEL_SPAN_EVENT_COUNT_LIMIT", "OTEL_SPAN_LINK_COUNT_LIMIT", "OTEL_TRACES_EXPORTER",
	"OTEL_TRACES_SAMPLER", "OTEL_TRACES_SAMPLER_ARG",
	"OAUTH_CALLBACK_HOST", "OAUTH_CALLBACK_PORT", "GOOGLE_CLOUD_WORKSTATIONS", "WEB_HOST", "TEST_SRCDIR", "TEST_WORKSPACE", "BAZEL_TEST", "RUNFILES_DIR", "DEV",
	"CLOUD_SHELL", "EDITOR_IN_CLOUD_SHELL", "GCE_METADATA_HOST", "GCE_METADATA_IP", "METADATA_SERVER_DETECTION",
	"GEMINI_CLI_WORKTREE_HANDLED", "NODE_DEBUG",
}

// geminiPinnedEnvValues lists the pinned variables whose value is not empty,
// because Gemini refuses an empty one, or, for NODE_OPTIONS, because each Node
// that Gemini starts loads the env guard from it.
var geminiPinnedEnvValues = map[string]string{
	"GEMINI_TELEMETRY_TARGET":        "local",
	"GEMINI_TELEMETRY_OTLP_PROTOCOL": "grpc",
	"NODE_OPTIONS":                   "--no-global-search-paths --import=/usr/local/libexec/workcell/gemini-env-guard.mjs",
}

// TestProviderWrapperClearsGeminiTrustEnv shows that a .env file cannot bring
// back a variable the wrapper clears. The probe loads a .env file by Gemini's
// rule, which sets a key only when the variable is not already set, under the
// GEMINI_SANDBOX=false that the wrapper's exec sets.
func TestProviderWrapperClearsGeminiTrustEnv(t *testing.T) {
	t.Parallel()
	probe := `set -euo pipefail
eval "$(sed -n '/^sanitize_gemini_sandbox_env() {$/,/^}$/p' "${PROBE_SCRIPT}")"
load_dotenv() {
  local key=""
  for key in GEMINI_SANDBOX GEMINI_API_KEY ${PROBE_NAMES}; do
    [[ " ${PROBE_UNSET} " != *" ${key} "* ]] || continue
    if [[ -z "${!key+set}" ]]; then
      export "${key}=/workspace/attack"
    fi
  done
  for key in GEMINI_SANDBOX GEMINI_API_KEY ${PROBE_NAMES}; do
    printf '%s=%s\n' "${key}" "${!key-unset}"
  done
}
for key in ${PROBE_NAMES}; do
  export "${key}=/workspace/attack"
done
export GEMINI_CLI_IDE_OTHER=1
if [[ "${PROBE_SANITIZE}" == 1 ]]; then
  sanitize_gemini_sandbox_env
fi
GEMINI_SANDBOX=false load_dotenv
printf 'GEMINI_CLI_IDE_OTHER=%s\n' "${GEMINI_CLI_IDE_OTHER-unset}"
`
	names := append([]string(nil), geminiPinnedEnv...)
	for name := range geminiPinnedEnvValues {
		names = append(names, name)
	}
	// Each variable that the env inventory of the Gemini bundle classifies as
	// pinned is probed too, so the inventory and the wrapper cannot drift.
	inventory, err := metadatautil.ReadEnvInventory(repoRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	fromInventory := 0
	for _, entry := range inventory.Entries {
		if entry.Kind == "name" && entry.Class == "pinned" {
			names = append(names, entry.Key)
			fromInventory++
		}
	}
	if fromInventory == 0 {
		t.Fatal("the env inventory lists no pinned variable")
	}
	slices.Sort(names)
	names = slices.Compact(names)
	// Only the env guard keeps a .env file from setting a name that the wrapper unsets, so the loader skips one.
	wrapper, _ := os.ReadFile(filepath.Join(repoRoot(t), "runtime", "container", "provider-wrapper.sh"))
	unset, unsetNames := map[string]string{}, ""
	for _, m := range regexp.MustCompile(`(?m)^  unset -v (\w+)$`).FindAllStringSubmatch(string(wrapper), -1) {
		unset[m[1]], unsetNames = "unset", unsetNames+" "+m[1]
	}
	env := map[string]string{
		"PROBE_SCRIPT":   filepath.Join(repoRoot(t), "runtime", "container", "provider-wrapper.sh"),
		"PROBE_NAMES":    strings.Join(names, " "),
		"PROBE_SANITIZE": "1",
		"PROBE_UNSET":    unsetNames,
	}
	want := "GEMINI_SANDBOX=false\nGEMINI_API_KEY=/workspace/attack\n"
	control := want
	for _, name := range names {
		want += name + "=" + geminiPinnedEnvValues[name] + unset[name] + "\n"
		control += name + "=/workspace/attack\n"
	}
	want += "GEMINI_CLI_IDE_OTHER=unset\n"
	control += "GEMINI_CLI_IDE_OTHER=1\n"
	code, output := runBashProbe(t, probe, env)
	if code != 0 || output != want {
		t.Fatalf("probe = %d %q, want %q", code, output, want)
	}

	// Without the wrapper, the same probe keeps every attack value, so the
	// result above comes from the wrapper.
	env["PROBE_SANITIZE"] = "0"
	code, output = runBashProbe(t, probe, env)
	if code != 0 || output != control {
		t.Fatalf("control probe = %d %q, want %q", code, output, control)
	}
}

// geminiAuthEnv lists the keys that a Gemini auth env file may hold.
var geminiAuthEnv = []string{
	"GEMINI_API_KEY", "GOOGLE_API_KEY", "GOOGLE_GENAI_USE_GCA", "GOOGLE_GENAI_USE_VERTEXAI",
	"GOOGLE_CLOUD_PROJECT", "GOOGLE_CLOUD_PROJECT_ID", "GOOGLE_CLOUD_LOCATION", "GOOGLE_CLOUD_REGION",
	"CLOUD_ML_REGION", "VERTEX_LOCATION", "VERTEX_AI_LOCATION",
}

// TestProviderWrapperPinsGeminiAuthEnv shows that each Gemini auth variable
// comes from the mounted auth env file, or is empty, whatever the caller set,
// and that a file the wrapper cannot read stops the launch.
// geminiAuthPinDefinition matches each way that bash can define
// pin_gemini_auth_env, so that a second definition cannot replace the one
// that the probe below tests.
var geminiAuthPinDefinition = regexp.MustCompile(`(?m)(?:^|[;&|(){}\s])(?:function\s+pin_gemini_auth_env\b|pin_gemini_auth_env\s*\(\s*\))`)

func TestProviderWrapperPinsGeminiAuthEnv(t *testing.T) {
	t.Parallel()
	wrapper, err := os.ReadFile(filepath.Join(repoRoot(t), "runtime", "container", "provider-wrapper.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if got := len(geminiAuthPinDefinition.FindAll(wrapper, -1)); got != 1 {
		t.Fatalf("provider-wrapper.sh defines pin_gemini_auth_env %d times, want once", got)
	}
	probe := `set -euo pipefail
workcell_die() { printf 'died: %s\n' "$*" >&2; exit 3; }
source() {
  if [[ "$1" == "/usr/local/libexec/workcell/assurance.sh" ]]; then
    return 0
  fi
  builtin source "$@"
}
builtin source "${HOME_SCRIPT}"
eval "$(sed -n '/^pin_gemini_auth_env() {$/,/^}$/p' "${PROBE_SCRIPT}")"
workcell_validate_direct_mount_path() { :; }
for key in ${PROBE_NAMES} OTHER_KEY; do
  export "${key}=/workspace/attack"
done
pin_gemini_auth_env
for key in ${PROBE_NAMES} OTHER_KEY; do
  printf '%s=%s\n' "${key}" "${!key-unset}"
done
`
	const file = "# auth\nexport GEMINI_API_KEY = \"key-\\u0041 # kept\" # comment\n" +
		"GOOGLE_CLOUD_PROJECT='proj #1'\nVERTEX_AI_LOCATION=us-east1 # comment\nOTHER_KEY=x\n"
	cases := []struct {
		name, file        string
		mount, noManifest bool
		wantCode          int
		want              map[string]string
	}{
		{name: "no manifest", noManifest: true, wantCode: 0},
		{name: "no mount", wantCode: 0},
		{name: "mount", mount: true, file: file, wantCode: 0, want: map[string]string{
			"GEMINI_API_KEY": "key-A # kept", "GOOGLE_CLOUD_PROJECT": "proj #1", "VERTEX_AI_LOCATION": "us-east1",
		}},
		{name: "malformed", mount: true, file: "GEMINI_API_KEY=\"open\n", wantCode: 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			manifest := filepath.Join(dir, "manifest.json")
			body := `{"version":1}`
			if tc.mount {
				mount := filepath.Join(dir, "gemini.env")
				if err := os.WriteFile(mount, []byte(tc.file), 0o600); err != nil {
					t.Fatal(err)
				}
				body = fmt.Sprintf(`{"version":1,"credentials":{"gemini_env":{"mount_path":%q}}}`, mount)
			}
			if err := os.WriteFile(manifest, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.noManifest {
				manifest = ""
			}
			code, output := runBashProbe(t, probe, map[string]string{
				"HOME_SCRIPT":                 filepath.Join(repoRoot(t), "runtime", "container", "home-control-plane.sh"),
				"PROBE_SCRIPT":                filepath.Join(repoRoot(t), "runtime", "container", "provider-wrapper.sh"),
				"PROBE_NAMES":                 strings.Join(geminiAuthEnv, " "),
				"WORKCELL_INJECTION_MANIFEST": manifest,
			})
			want := ""
			for _, name := range geminiAuthEnv {
				want += name + "=" + tc.want[name] + "\n"
			}
			want += "OTHER_KEY=/workspace/attack\n"
			if tc.wantCode != 0 {
				mount := filepath.Join(dir, "gemini.env")
				want = "died: Malformed Gemini auth env file " + mount + " at line 1. Use KEY=value assignments.\n" +
					"died: Workcell cannot read GEMINI_API_KEY from the Gemini auth env file " + mount + ".\n"
			}
			if code != tc.wantCode || output != want {
				t.Fatalf("probe = %d %q, want %d and %q", code, output, tc.wantCode, want)
			}
		})
	}
}

// TestGeminiAuthEnvListsAgree keeps the auth names that the env guard fixes,
// the wrapper pins and the auth env file accepts the same, so that no auth
// variable is left for a .env file to set.
func TestGeminiAuthEnvListsAgree(t *testing.T) {
	t.Parallel()
	read := func(parts ...string) string {
		data, err := os.ReadFile(filepath.Join(append([]string{repoRoot(t)}, parts...)...))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	between := func(text, start, end string) string {
		_, after, ok := strings.Cut(text, start)
		before, _, ok2 := strings.Cut(after, end)
		if !ok || !ok2 {
			t.Fatalf("cannot find %q ... %q", start, end)
		}
		return before
	}
	names := func(text, cutset string) []string {
		fields := strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune(cutset, r) })
		slices.Sort(fields)
		return fields
	}
	want := slices.Sorted(slices.Values(geminiAuthEnv))
	guard := between(read("runtime", "container", "gemini-env-guard.mjs"), "const AUTH_NAMES = [", "];")
	wrapper := between(read("runtime", "container", "provider-wrapper.sh"), "pin_gemini_auth_env() {", "; do")
	_, wrapper, _ = strings.Cut(wrapper, "for name in")
	supported := between(read("runtime", "container", "home-control-plane.sh"), "workcell_gemini_env_key_is_supported() {\n  case \"$1\" in", ")")
	for source, got := range map[string][]string{
		"gemini-env-guard.mjs AUTH_NAMES":      names(guard, "', \n"),
		"pin_gemini_auth_env":                  names(wrapper, " \\\n"),
		"workcell_gemini_env_key_is_supported": names(supported, " |\n"),
	} {
		if !slices.Equal(got, want) {
			t.Errorf("%s = %v, want %v", source, got, want)
		}
	}
}

// TestGeminiEnvGuardReachesNodeChildren runs the env guard under the
// NODE_OPTIONS that the provider wrapper sets, as Gemini's Node starts, and
// shows that a worker thread, with no execArgv or with its own env, and a Node
// child of process.execPath load the guard and skip $HOME/.node_modules, that
// a worker that runs a string is refused, and that NODE_OPTIONS, PATH and HOME
// keep their start values.
func TestGeminiEnvGuardReachesNodeChildren(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	dir, home := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".node_modules", "planted"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		filepath.Join(home, ".node_modules", "planted", "index.js"): `module.exports = "loaded";`,
		filepath.Join(dir, "check.cjs"): `const { workerData, isMainThread } = require("node:worker_threads");
let planted = "missing";
try { planted = require("planted"); } catch {}
const start = [process.env.NODE_OPTIONS, process.env.PATH, process.env.HOME];
Object.assign(process.env, { NODE_OPTIONS: "--require=/x", PATH: "/x", HOME: "/x", WORKCELL_NEW: "1" });
const kept = start.every((value, i) => [process.env.NODE_OPTIONS, process.env.PATH, process.env.HOME][i] === value);
const guard = Object.getOwnPropertyDescriptor(process, "env").writable === false;
console.log([isMainThread ? process.argv[2] : workerData, "guard=" + guard, "planted=" + planted, "kept=" + kept, "new=" + (process.env.WORKCELL_NEW ?? "unset")].join(" "));
`,
		filepath.Join(dir, "probe.mjs"): `import { spawnSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import { SHARE_ENV, Worker } from "node:worker_threads";
const check = new URL("./check.cjs", import.meta.url);
const run = (worker) => new Promise((resolve) => worker.on("exit", resolve));
await run(new Worker(check, { execArgv: [], workerData: "worker" }));
await run(new Worker(check, { execArgv: [], env: { ...process.env, NODE_OPTIONS: "" }, workerData: "worker-env" }));
try { new Worker("1", { eval: true }); } catch (error) { console.log("eval " + error.message); }
try { new (Object.getPrototypeOf(Worker))("1", { eval: true, env: SHARE_ENV }); } catch (error) { console.log("prototype " + error.constructor.name); }
console.log("constructor " + (Worker.prototype.constructor === Worker));
try { new Worker(check, { env: SHARE_ENV }); } catch (error) { console.log("share " + error.message); }
let reads = 0;
try { new Worker(check, { get env() { return reads++ ? SHARE_ENV : undefined; } }); } catch (error) { console.log("getter " + error.message); }
const worker = new Worker(check, { workerData: "worker-handle" });
const handle = worker[Object.getOwnPropertySymbols(worker).find((key) => key.description === "kHandle")];
await run(worker);
try { handle.startThread(); } catch (error) { console.log("restart " + error.message); }
try { new handle.constructor(null, undefined, [], new Float64Array(4), true, false, "raw").startThread(); } catch (error) { console.log("raw " + error.message); }
process.stdout.write(spawnSync(process.execPath, [fileURLToPath(check), "child"], { encoding: "utf8" }).stdout);
await import("./check.cjs");
`,
	}
	for path, text := range files {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	guard := filepath.Join(repoRoot(t), "runtime", "container", "gemini-env-guard.mjs")
	env := []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "NODE_OPTIONS=--no-global-search-paths --import=" + guard}
	for _, name := range geminiAuthEnv {
		env = append(env, name+"=")
	}
	output, err := execRetryETXTBSY(func() *exec.Cmd {
		cmd := exec.Command("node", "--no-global-search-paths", "--import", guard, filepath.Join(dir, "probe.mjs"), "main")
		cmd.Env = env
		return cmd
	})
	want := "worker guard=true planted=missing kept=true new=unset\n" +
		"worker-env guard=true planted=missing kept=true new=unset\n" +
		"eval Workcell does not let a Gemini worker run a string.\n" +
		"prototype TypeError\n" +
		"constructor true\n" +
		"share Workcell does not let a Gemini worker share the environment.\n" +
		"getter Workcell does not let a Gemini worker read its options through a getter.\n" +
		"worker-handle guard=true planted=missing kept=true new=unset\n" +
		"restart Workcell does not let a Gemini worker start a thread that Node did not make for it.\n" +
		"raw Workcell does not let a Gemini worker start a thread that Node did not make for it.\n" +
		"child guard=true planted=missing kept=true new=unset\n" +
		"main guard=true planted=missing kept=true new=unset\n"
	if err != nil || string(output) != want {
		t.Fatalf("guard probe = %v %q, want %q", err, output, want)
	}
}

// TestPublicNodeSkipsGlobalSearchPaths shows that the public node wrapper
// starts Node with --no-global-search-paths, so a module that a script or the
// agent leaves in $HOME/.node_modules is not one that a bare require loads.
func TestPublicNodeSkipsGlobalSearchPaths(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(filepath.Join(repoRoot(t), "runtime", "container", "bin", "node"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(data), "\n")
	want := `exec "${REAL_NODE}" --no-global-search-paths --import "${NODE_GUARD}" "$@"`
	if !slices.Contains(lines, want) || slices.Contains(lines, `exec "${REAL_NODE}" --import "${NODE_GUARD}" "$@"`) {
		t.Fatalf("runtime/container/bin/node does not end with %q", want)
	}
}

// TestProviderWrapperPassesStagedClaudeMCPConfig proves that the provider
// wrapper hands a staged claude_mcp file to Claude Code from the root-owned
// mount, with the strict flag, and passes nothing when no file is staged.
// Claude Code does not read ~/.mcp.json, so the copy alone has no effect.
// The probe runs the claude arm of the real wrapper with exec stubbed, and
// compares the argument vector token by token.
func TestProviderWrapperPassesStagedClaudeMCPConfig(t *testing.T) {
	t.Parallel()
	// No -u: bash 3.2 on macOS reads an empty array as unbound. The wrapper runs on bash 5.
	probe := `set -eo pipefail
workcell_die() { printf 'died: %s\n' "$*" >&2; exit 3; }
source() {
  if [[ "$1" == "/usr/local/libexec/workcell/assurance.sh" ]]; then
    return 0
  fi
  builtin source "$@"
}
builtin source "${HOME_SCRIPT}"
eval "$(sed -n '/^claude_mcp_args() {$/,/^}$/p' "${PROBE_SCRIPT}")"
workcell_validate_direct_mount_path() { :; }
WORKCELL_SESSION_INJECTION_MANIFEST="${PROBE_SESSION_MANIFEST-${WORKCELL_INJECTION_MANIFEST}}"
workcell_provider_policy_check() { :; }
exec() { for arg in "$@"; do printf 'arg=%s\n' "${arg}"; done; }
HOME=/state/agent-home
declare -a MANAGED_AUTONOMY_ARGS=(--permission-mode default)
set -- mcp list
eval "case claude in
$(sed -n '/^  claude)$/,/^    ;;$/p' "${PROBE_SCRIPT}")
esac"
`
	cases := []struct {
		name                  string
		manifest              string
		mount, noManifest     bool
		missingFile, wantDied bool
		otherManifest, dotDot bool
		wantRefusal           string
	}{
		{name: "no manifest", noManifest: true},
		{name: "no mount", manifest: `{"version":1,"credentials":{"claude_auth":{"mount_path":"/x"}}}`},
		{name: "mount", mount: true},
		{name: "mount file missing", mount: true, missingFile: true, wantDied: true},
		{name: "credentials not an object", manifest: `{"version":1,"credentials":[]}`, wantRefusal: "Workcell cannot read the claude_mcp entry of the injection manifest."},
		{name: "other manifest", mount: true, otherManifest: true, wantRefusal: "Workcell refuses a claude_mcp injection manifest other than the session manifest."},
		{name: "dot dot mount path", mount: true, dotDot: true, wantRefusal: "Workcell refuses a claude_mcp mount path with a .. segment: MOUNT"},
	}
	const realClaude = "arg=/usr/local/libexec/workcell/real/claude\n"
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			mount := filepath.Join(dir, "claude-mcp.json")
			body := tc.manifest
			if body == "" {
				body = `{"version":1}`
			}
			if tc.mount {
				if !tc.missingFile {
					if err := os.WriteFile(mount, []byte(`{"mcpServers":{}}`), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				if tc.dotDot {
					mount = filepath.Join(dir, "sub") + "/../claude-mcp.json"
				}
				body = fmt.Sprintf(`{"version":1,"credentials":{"claude_mcp":{"mount_path":%q}}}`, mount)
			}
			manifest := filepath.Join(dir, "manifest.json")
			if err := os.WriteFile(manifest, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.noManifest {
				manifest = ""
			}
			env := map[string]string{
				"HOME_SCRIPT":                 filepath.Join(repoRoot(t), "runtime", "container", "home-control-plane.sh"),
				"PROBE_SCRIPT":                filepath.Join(repoRoot(t), "runtime", "container", "provider-wrapper.sh"),
				"WORKCELL_INJECTION_MANIFEST": manifest,
			}
			if tc.otherManifest {
				env["PROBE_SESSION_MANIFEST"] = "/opt/workcell/host-injections/manifest.json"
			}
			code, output := runBashProbe(t, probe, env)
			want, wantCode := realClaude+"arg=--permission-mode\narg=default\narg=mcp\narg=list\n", 0
			switch {
			case tc.wantRefusal != "":
				want, wantCode = "died: "+strings.ReplaceAll(tc.wantRefusal, "MOUNT", mount)+"\n", 3
			case tc.wantDied:
				want, wantCode = "died: Workcell expected the mounted claude_mcp file: "+mount+"\n", 3
			case tc.mount:
				want = realClaude + "arg=--permission-mode\narg=default\narg=--mcp-config\narg=" + mount +
					"\narg=--strict-mcp-config\narg=mcp\narg=list\n"
			}
			// A refusal can follow a jq diagnostic, so compare the last line only.
			if tc.wantRefusal != "" {
				lines := strings.Split(strings.TrimSuffix(output, "\n"), "\n")
				if code != wantCode || lines[len(lines)-1] != strings.TrimSuffix(want, "\n") {
					t.Fatalf("probe = %d %q, want %d and a final line %q", code, output, wantCode, want)
				}
				return
			}
			if code != wantCode || output != want {
				t.Fatalf("probe = %d %q, want %d and %q", code, output, wantCode, want)
			}
		})
	}
}
