// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package testkit

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestReleaseAssetACLValidationFindsRunnerToolcacheGo(t *testing.T) {
	t.Parallel()

	arch := map[string]string{"amd64": "x64", "arm64": "arm64"}[runtime.GOARCH]
	if arch == "" {
		t.Skipf("runner toolcache architecture is not covered: %s", runtime.GOARCH)
	}
	goMod, err := os.ReadFile(filepath.Join(repoRoot(t), "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	expectedToolchain := ""
	for _, line := range strings.Split(string(goMod), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "toolchain" {
			expectedToolchain = fields[1]
			break
		}
	}
	if expectedToolchain == "" {
		t.Fatal("go.mod has no toolchain directive")
	}

	tempDir := t.TempDir()
	toolBin := filepath.Join(tempDir, "toolcache", "go", strings.TrimPrefix(expectedToolchain, "go"), arch, "bin")
	if err := os.MkdirAll(toolBin, 0o700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(tempDir, "go-test-ran")
	fakeGo := filepath.Join(toolBin, "go")
	fakeGoScript := `#!/bin/sh
case "$*" in
  "env GOVERSION") printf '%s\n' "${WORKCELL_TEST_EXPECTED_GO}" ;;
  "env GOOS") printf '%s\n' darwin ;;
  "test ./internal/host/release -run ^TestReleaseAssetACLDarwin$")
    : >"${WORKCELL_TEST_GO_MARKER}"
    ;;
  *) exit 64 ;;
esac
`
	writeExecFile(t, fakeGo, []byte(fakeGoScript), 0o700)

	pathDir := filepath.Join(tempDir, "path")
	if err := os.Mkdir(pathDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"awk", "dirname", "uname"} {
		path, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, filepath.Join(pathDir, name)); err != nil {
			t.Fatal(err)
		}
	}
	staleGo := filepath.Join(pathDir, "go")
	staleGoScript := `#!/bin/sh
if [ "$*" = "env GOVERSION" ]; then
  printf '%s\n' go0.0.0
  exit 0
fi
exit 64
`
	writeExecFile(t, staleGo, []byte(staleGoScript), 0o700)

	script := filepath.Join(repoRoot(t), "scripts", "ci", "job-release-asset-acl.sh")
	cmd := exec.Command("/bin/bash", script)
	cmd.Env = canonicalBuildEnv(map[string]string{
		"AGENT_TOOLSDIRECTORY":      "",
		"PATH":                      pathDir,
		"RUNNER_TOOL_CACHE":         filepath.Join(tempDir, "toolcache"),
		"WORKCELL_TEST_EXPECTED_GO": expectedToolchain,
		"WORKCELL_TEST_GO_MARKER":   marker,
	})
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("release ACL validation: %v: %s", err, output)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("runner toolcache Go did not run the Darwin ACL test: %v", err)
	}
}

func TestReleaseAssetACLValidationUsesDynamicToolchainFallback(t *testing.T) {
	t.Parallel()

	marker, toolchainLog, expectedToolchain, output, err := runReleaseAssetACLDynamicFixture(t, "")
	if err != nil {
		t.Fatalf("release ACL validation: %v: %s", err, output)
	}
	content, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(content)); got != expectedToolchain {
		t.Fatalf("dynamic toolchain = %q, want %q", got, expectedToolchain)
	}
	logContent, err := os.ReadFile(toolchainLog)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(logContent), "local\n"+expectedToolchain+"\n"+expectedToolchain+"\n"; got != want {
		t.Fatalf("GOTOOLCHAIN probe order = %q, want %q", got, want)
	}
}

func TestReleaseAssetACLValidationRejectsDynamicToolchainMismatch(t *testing.T) {
	t.Parallel()

	marker, _, expectedToolchain, output, err := runReleaseAssetACLDynamicFixture(t, "go0.0.0")
	if err == nil {
		t.Fatalf("release ACL validation unexpectedly succeeded: %s", output)
	}
	if !strings.Contains(string(output), "does not match "+expectedToolchain) {
		t.Fatalf("mismatch output = %q", output)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("Darwin ACL test ran after toolchain mismatch: %v", err)
	}
}

type releaseAssetACLToolcacheCandidate struct {
	version string
	mode    string
	probe   string
}

type releaseAssetACLToolcacheFixture struct {
	ambient        bool
	ambientMode    string
	exactCacheMode string
	candidates     []releaseAssetACLToolcacheCandidate
	opposite       bool
}

func TestReleaseAssetACLValidationToolcacheSelectionCases(t *testing.T) {
	newestFirstCandidates := make([]releaseAssetACLToolcacheCandidate, 0, 9)
	capCandidates := make([]releaseAssetACLToolcacheCandidate, 0, 9)
	newestFirstLog := make([]string, 0, 2)
	capLog := make([]string, 0, 8)
	for i := 2; i <= 10; i++ {
		version := "1.0." + strconv.Itoa(i)
		newestMode := "mismatch"
		if i == 10 {
			newestMode = "success"
		}
		newestFirstCandidates = append(newestFirstCandidates, releaseAssetACLToolcacheCandidate{version: version, mode: newestMode})
	}
	for i := 1; i <= 9; i++ {
		version := "1.0." + strconv.Itoa(i)
		capMode := "mismatch"
		if i == 1 {
			capMode = "success"
		}
		capCandidates = append(capCandidates, releaseAssetACLToolcacheCandidate{version: version, mode: capMode})
	}
	newestFirstLog = []string{"candidate:1.0.10:$EXPECTED", "candidate:1.0.10:$EXPECTED"}
	for i := 9; i >= 2; i-- {
		capLog = append(capLog, "candidate:1.0."+strconv.Itoa(i)+":$EXPECTED")
	}

	cases := []struct {
		name        string
		fixture     releaseAssetACLToolcacheFixture
		wantLog     []string
		wantMarker  string
		wantSuccess bool
	}{
		{
			name: "ambient bootstrap wins over stale candidates",
			fixture: releaseAssetACLToolcacheFixture{
				ambient: true,
				candidates: []releaseAssetACLToolcacheCandidate{
					{version: "1.0.9", mode: "nonzero"},
				},
			},
			wantLog:     []string{"ambient:local", "ambient:$EXPECTED", "ambient:$EXPECTED"},
			wantMarker:  "ambient",
			wantSuccess: true,
		},
		{
			name: "ambient nonzero expected output falls through to stale cache",
			fixture: releaseAssetACLToolcacheFixture{
				ambient:     true,
				ambientMode: "expected_nonzero",
				candidates: []releaseAssetACLToolcacheCandidate{
					{version: "1.0.1", mode: "success"},
				},
			},
			wantLog:     []string{"ambient:local", "ambient:$EXPECTED", "candidate:1.0.1:$EXPECTED", "candidate:1.0.1:$EXPECTED"},
			wantMarker:  "candidate:1.0.1",
			wantSuccess: true,
		},
		{
			name: "stale ambient exact probe falls through to stale cache",
			fixture: releaseAssetACLToolcacheFixture{
				ambient:     true,
				ambientMode: "stale_exact_fail",
				candidates: []releaseAssetACLToolcacheCandidate{
					{version: "1.0.1", mode: "success"},
				},
			},
			wantLog:     []string{"ambient:local", "ambient:$EXPECTED", "candidate:1.0.1:$EXPECTED", "candidate:1.0.1:$EXPECTED"},
			wantMarker:  "candidate:1.0.1",
			wantSuccess: true,
		},
		{
			name: "exact cache nonzero expected output falls through to stale cache",
			fixture: releaseAssetACLToolcacheFixture{
				exactCacheMode: "nonzero_expected",
				candidates: []releaseAssetACLToolcacheCandidate{
					{version: "1.0.1", mode: "success"},
				},
			},
			wantLog:     []string{"candidate:$VERSION:local", "candidate:1.0.1:$EXPECTED", "candidate:1.0.1:$EXPECTED"},
			wantMarker:  "candidate:1.0.1",
			wantSuccess: true,
		},
		{
			name: "nonzero expected output continues to second candidate",
			fixture: releaseAssetACLToolcacheFixture{
				candidates: []releaseAssetACLToolcacheCandidate{
					{version: "1.0.2", mode: "nonzero_expected"},
					{version: "1.0.1", mode: "success"},
				},
			},
			wantLog:     []string{"candidate:1.0.2:$EXPECTED", "candidate:1.0.1:$EXPECTED", "candidate:1.0.1:$EXPECTED"},
			wantMarker:  "candidate:1.0.1",
			wantSuccess: true,
		},
		{
			name: "newest candidate is tried first",
			fixture: releaseAssetACLToolcacheFixture{
				candidates: newestFirstCandidates,
			},
			wantLog:     newestFirstLog,
			wantMarker:  "candidate:1.0.10",
			wantSuccess: true,
		},
		{
			name: "eight failures do not reach ninth candidate",
			fixture: releaseAssetACLToolcacheFixture{
				candidates: capCandidates,
			},
			wantLog:     capLog,
			wantSuccess: false,
		},
		{
			name:        "empty toolcache fails closed",
			fixture:     releaseAssetACLToolcacheFixture{},
			wantSuccess: false,
		},
		{
			name: "invalid candidate version fails closed",
			fixture: releaseAssetACLToolcacheFixture{
				candidates: []releaseAssetACLToolcacheCandidate{
					{version: "not-a-version", mode: "success"},
				},
			},
			wantSuccess: false,
		},
		{
			name: "opposite architecture is not executed",
			fixture: releaseAssetACLToolcacheFixture{
				opposite: true,
			},
			wantSuccess: false,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			marker, toolchainLog, oppositeMarker, expectedToolchain, output, err := runReleaseAssetACLToolcacheFixture(t, tc.fixture)
			if tc.wantSuccess {
				if err != nil {
					t.Fatalf("release ACL validation: %v: %s", err, output)
				}
			} else {
				if err == nil {
					t.Fatalf("release ACL validation unexpectedly succeeded: %s", output)
				}
				if !strings.Contains(string(output), "Go toolchain "+expectedToolchain+" is unavailable") {
					t.Fatalf("unavailable output = %q", output)
				}
			}

			logContent, err := os.ReadFile(toolchainLog)
			if err != nil {
				t.Fatal(err)
			}
			wantLog := strings.Join(tc.wantLog, "\n")
			wantLog = strings.ReplaceAll(wantLog, "$EXPECTED", expectedToolchain)
			wantLog = strings.ReplaceAll(wantLog, "$VERSION", strings.TrimPrefix(expectedToolchain, "go"))
			if len(tc.wantLog) > 0 {
				wantLog += "\n"
			}
			if got := string(logContent); got != wantLog {
				t.Fatalf("toolchain probe log = %q, want %q", got, wantLog)
			}

			if tc.wantMarker != "" {
				content, err := os.ReadFile(marker)
				if err != nil {
					t.Fatal(err)
				}
				if got := strings.TrimSpace(string(content)); got != tc.wantMarker {
					t.Fatalf("test marker = %q, want %q", got, tc.wantMarker)
				}
			} else if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("Darwin ACL test ran unexpectedly: %v", err)
			}
			if _, err := os.Stat(oppositeMarker); !os.IsNotExist(err) {
				t.Fatalf("opposite-architecture candidate ran: %v", err)
			}
		})
	}
}

func runReleaseAssetACLToolcacheFixture(t *testing.T, fixture releaseAssetACLToolcacheFixture) (string, string, string, string, []byte, error) {
	t.Helper()

	arch := map[string]string{"amd64": "x64", "arm64": "arm64"}[runtime.GOARCH]
	if arch == "" {
		t.Skipf("runner toolcache architecture is not covered: %s", runtime.GOARCH)
	}
	goMod, err := os.ReadFile(filepath.Join(repoRoot(t), "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	expectedToolchain := ""
	for _, line := range strings.Split(string(goMod), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "toolchain" {
			expectedToolchain = fields[1]
			break
		}
	}
	if expectedToolchain == "" {
		t.Fatal("go.mod has no toolchain directive")
	}

	tempDir := t.TempDir()
	toolcacheRoot := filepath.Join(tempDir, "toolcache")
	marker := filepath.Join(tempDir, "go-test-ran")
	toolchainLog := filepath.Join(tempDir, "go-toolchain-log")
	oppositeMarker := filepath.Join(tempDir, "opposite-architecture-ran")
	if err := os.MkdirAll(toolcacheRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(toolchainLog, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	writeToolcacheGo := func(path string, script string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		writeExecFile(t, path, []byte(script), 0o700)
	}
	writeCandidate := func(candidate releaseAssetACLToolcacheCandidate) {
		t.Helper()
		candidateProbeToolchain := expectedToolchain
		if candidate.probe != "" {
			candidateProbeToolchain = candidate.probe
		}
		candidateScript := `#!/bin/sh
candidate_version="` + candidate.version + `"
candidate_mode="` + candidate.mode + `"
candidate_probe_toolchain="` + candidateProbeToolchain + `"
if [ "${GOENV:-}" != off ] || [ -n "${GOFLAGS:-}" ] || [ "${GOWORK:-}" != off ]; then
  exit 66
fi
case "$*" in
  "env GOVERSION")
    printf 'candidate:%s:%s\n' "${candidate_version}" "${GOTOOLCHAIN:-}" >>"${WORKCELL_TEST_GO_TOOLCHAIN_LOG}"
    [ "${GOTOOLCHAIN:-}" = "${candidate_probe_toolchain}" ] || exit 67
    case "${candidate_mode}" in
      success) printf '%s\n' "${WORKCELL_TEST_EXPECTED_TOOLCHAIN}" ;;
      nonzero_expected) printf '%s\n' "${WORKCELL_TEST_EXPECTED_TOOLCHAIN}"; exit 17 ;;
      nonzero) exit 17 ;;
      mismatch) printf '%s\n' go999.0.0 ;;
      *) exit 18 ;;
    esac
    ;;
  "env GOOS") printf '%s\n' darwin ;;
  "test ./internal/host/release -run ^TestReleaseAssetACLDarwin$")
    [ "${GOTOOLCHAIN:-}" = "${candidate_probe_toolchain}" ] || exit 65
    printf 'candidate:%s\n' "${candidate_version}" >"${WORKCELL_TEST_GO_MARKER}"
    ;;
  *) exit 64 ;;
esac
`
		writeToolcacheGo(filepath.Join(toolcacheRoot, "go", candidate.version, arch, "bin", "go"), candidateScript)
	}
	for _, candidate := range fixture.candidates {
		writeCandidate(candidate)
	}
	if fixture.exactCacheMode != "" {
		writeCandidate(releaseAssetACLToolcacheCandidate{
			version: strings.TrimPrefix(expectedToolchain, "go"),
			mode:    fixture.exactCacheMode,
			probe:   "local",
		})
	}
	if fixture.opposite {
		oppositeArch := "arm64"
		if arch == "arm64" {
			oppositeArch = "x64"
		}
		oppositeScript := `#!/bin/sh
: >"${WORKCELL_TEST_OPPOSITE_MARKER}"
exit 19
`
		writeToolcacheGo(filepath.Join(toolcacheRoot, "go", "9.9.9", oppositeArch, "bin", "go"), oppositeScript)
	}

	pathDir := filepath.Join(tempDir, "path")
	if err := os.Mkdir(pathDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"awk", "dirname", "uname"} {
		path, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, filepath.Join(pathDir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if fixture.ambient {
		ambientMode := fixture.ambientMode
		if ambientMode == "" {
			ambientMode = "stale_local"
		}
		ambientScript := `#!/bin/sh
if [ "${GOENV:-}" != off ] || [ -n "${GOFLAGS:-}" ] || [ "${GOWORK:-}" != off ]; then
  exit 66
fi
case "$*" in
  "env GOVERSION")
    printf 'ambient:%s\n' "${GOTOOLCHAIN:-}" >>"${WORKCELL_TEST_GO_TOOLCHAIN_LOG}"
    if [ "${GOTOOLCHAIN:-}" = local ]; then
      if [ "` + ambientMode + `" = expected_nonzero ]; then
        printf '%s\n' "` + expectedToolchain + `"
        exit 17
      fi
      printf '%s\n' go0.0.0
    elif [ "${GOTOOLCHAIN:-}" = "` + expectedToolchain + `" ]; then
      if [ "` + ambientMode + `" = stale_exact_fail ]; then
        printf '%s\n' go0.0.0
      elif [ "` + ambientMode + `" = expected_nonzero ]; then
        printf '%s\n' go0.0.0
      else
        printf '%s\n' "` + expectedToolchain + `"
      fi
    else
      exit 67
    fi
    ;;
  "env GOOS") printf '%s\n' darwin ;;
  "test ./internal/host/release -run ^TestReleaseAssetACLDarwin$")
    [ "${GOTOOLCHAIN:-}" = "` + expectedToolchain + `" ] || exit 65
    printf '%s\n' ambient >"${WORKCELL_TEST_GO_MARKER}"
    ;;
  *) exit 64 ;;
esac
`
		writeExecFile(t, filepath.Join(pathDir, "go"), []byte(ambientScript), 0o700)
	}

	script := filepath.Join(repoRoot(t), "scripts", "ci", "job-release-asset-acl.sh")
	cmd := exec.Command("/bin/bash", script)
	cmd.Env = canonicalBuildEnv(map[string]string{
		"AGENT_TOOLSDIRECTORY":             "",
		"GOENV":                            "/tmp/workcell-hostile-goenv",
		"GOFLAGS":                          "-overlay=/tmp/workcell-hostile-overlay.json",
		"GOWORK":                           "/tmp/workcell-hostile.work",
		"PATH":                             pathDir,
		"RUNNER_TOOL_CACHE":                toolcacheRoot,
		"WORKCELL_TEST_EXPECTED_TOOLCHAIN": expectedToolchain,
		"WORKCELL_TEST_GO_MARKER":          marker,
		"WORKCELL_TEST_GO_TOOLCHAIN_LOG":   toolchainLog,
		"WORKCELL_TEST_OPPOSITE_MARKER":    oppositeMarker,
	})
	output, err := cmd.CombinedOutput()
	return marker, toolchainLog, oppositeMarker, expectedToolchain, output, err
}

func runReleaseAssetACLDynamicFixture(t *testing.T, reportedToolchain string) (string, string, string, []byte, error) {
	t.Helper()

	goMod, err := os.ReadFile(filepath.Join(repoRoot(t), "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	expectedToolchain := ""
	for _, line := range strings.Split(string(goMod), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "toolchain" {
			expectedToolchain = fields[1]
			break
		}
	}
	if expectedToolchain == "" {
		t.Fatal("go.mod has no toolchain directive")
	}

	tempDir := t.TempDir()
	marker := filepath.Join(tempDir, "go-test-ran")
	toolchainLog := filepath.Join(tempDir, "go-toolchain-log")
	dynamicProbeMarker := filepath.Join(tempDir, "go-dynamic-probe")
	pathDir := filepath.Join(tempDir, "path")
	if err := os.Mkdir(pathDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"awk", "dirname", "uname"} {
		path, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, filepath.Join(pathDir, name)); err != nil {
			t.Fatal(err)
		}
	}
	fakeGo := filepath.Join(pathDir, "go")
	fakeGoScript := `#!/bin/sh
if [ "${GOENV:-}" != off ] || [ -n "${GOFLAGS:-}" ] || [ "${GOWORK:-}" != off ]; then
  exit 66
fi
case "$*" in
  "env GOVERSION")
    printf '%s\n' "${GOTOOLCHAIN:-}" >>"${WORKCELL_TEST_GO_TOOLCHAIN_LOG}"
	if [ "${GOTOOLCHAIN:-}" = local ]; then
      printf '%s\n' go0.0.0
    elif [ "${GOTOOLCHAIN:-}" = "${WORKCELL_TEST_EXPECTED_TOOLCHAIN}" ]; then
      if [ -e "${WORKCELL_TEST_GO_DYNAMIC_PROBE_MARKER}" ]; then
        printf '%s\n' "${WORKCELL_TEST_GO_VERSION}"
      else
        printf '%s\n' "${WORKCELL_TEST_EXPECTED_TOOLCHAIN}"
        : >"${WORKCELL_TEST_GO_DYNAMIC_PROBE_MARKER}"
      fi
    else
      exit 67
    fi
    ;;
  "env GOOS") printf '%s\n' darwin ;;
  "test ./internal/host/release -run ^TestReleaseAssetACLDarwin$")
    [ "${GOTOOLCHAIN:-}" = "${WORKCELL_TEST_EXPECTED_TOOLCHAIN}" ] || exit 65
    printf '%s\n' "${GOTOOLCHAIN}" >"${WORKCELL_TEST_GO_MARKER}"
    ;;
  *) exit 64 ;;
esac
`
	writeExecFile(t, fakeGo, []byte(fakeGoScript), 0o700)
	toolchainVersion := reportedToolchain
	if toolchainVersion == "" {
		toolchainVersion = expectedToolchain
	}

	script := filepath.Join(repoRoot(t), "scripts", "ci", "job-release-asset-acl.sh")
	cmd := exec.Command("/bin/bash", script)
	cmd.Env = canonicalBuildEnv(map[string]string{
		"AGENT_TOOLSDIRECTORY":                  "",
		"GOENV":                                 "/tmp/workcell-hostile-goenv",
		"GOFLAGS":                               "-overlay=/tmp/workcell-hostile-overlay.json",
		"GOWORK":                                "/tmp/workcell-hostile.work",
		"PATH":                                  pathDir,
		"RUNNER_TOOL_CACHE":                     "",
		"WORKCELL_TEST_EXPECTED_TOOLCHAIN":      expectedToolchain,
		"WORKCELL_TEST_GO_MARKER":               marker,
		"WORKCELL_TEST_GO_DYNAMIC_PROBE_MARKER": dynamicProbeMarker,
		"WORKCELL_TEST_GO_TOOLCHAIN_LOG":        toolchainLog,
		"WORKCELL_TEST_GO_VERSION":              toolchainVersion,
	})
	output, err := cmd.CombinedOutput()
	return marker, toolchainLog, expectedToolchain, output, err
}

func TestC3CertificationEntrypointSanitizesBuildControl(t *testing.T) {
	t.Parallel()

	script := filepath.Join(repoRoot(t), "scripts", "certify-c3-parallel-sessions.sh")
	bashEnvMarker := filepath.Join(t.TempDir(), "bash-env-ran")
	functionMarker := filepath.Join(t.TempDir(), "function-ran")
	bashEnv := filepath.Join(t.TempDir(), "bash-env")
	if err := os.WriteFile(bashEnv, []byte(`printf injected >"`+bashEnvMarker+`"
`), 0o600); err != nil {
		t.Fatal(err)
	}
	injectedFunction := `() { printf injected >"` + functionMarker + `"; }`
	cmd := exec.Command(script, "--self-entrypoint-probe")
	cmd.Env = canonicalBuildEnv(map[string]string{
		"BASH_ENV":                         bashEnv,
		"BASH_FUNC_exec%%":                 injectedFunction,
		"BASH_FUNC_source%%":               injectedFunction,
		"GOENV":                            filepath.Join(t.TempDir(), "go-env"),
		"GOFLAGS":                          "-overlay=/tmp/workcell-hostile-overlay.json",
		"GOTOOLCHAIN":                      "auto",
		"GOWORK":                           filepath.Join(t.TempDir(), "go.work"),
		"WORKCELL_C3_SANITIZED_ENTRYPOINT": "1",
		"WORKCELL_GO_BIN":                  "/definitely-not-go",
	})
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("entrypoint probe: %v: %s", err, output)
	}
	// Go reports an empty GOENV path when GOENV=off, then the other exact
	// process-level controls.
	if string(output) != "\noff\n-mod=readonly\nlocal\n" {
		t.Fatalf("Go build control = %q", output)
	}
	for _, marker := range []string{bashEnvMarker, functionMarker} {
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("hostile shell control executed: %s: %v", marker, err)
		}
	}

	const usage = "Usage: certify-c3-parallel-sessions.sh --workspace PATH [--precommit-control-tree SHA]\n"
	cmd = exec.Command(script, "--help")
	cmd.Env = canonicalBuildEnv(nil)
	output, err = cmd.CombinedOutput()
	if err != nil || string(output) != usage {
		t.Fatalf("wrapper help = %q, %v", output, err)
	}
	cmd = exec.Command(script)
	cmd.Env = canonicalBuildEnv(nil)
	output, err = cmd.CombinedOutput()
	exitErr, ok := err.(*exec.ExitError)
	if !ok || exitErr.ExitCode() != 2 || string(output) != usage {
		t.Fatalf("wrapper usage failure = %q, %v", output, err)
	}

	cmd = exec.Command(script,
		"--workspace", "/definitely-not-a-workcell-workspace",
		"--root", "/definitely-not-workcell")
	cmd.Env = canonicalBuildEnv(nil)
	output, err = cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(output), "/definitely-not-a-workcell-workspace") ||
		strings.Contains(string(output), "resolve control-plane root") {
		t.Fatalf("wrapper-owned root was not pinned: %v: %s", err, output)
	}
}

func TestVerifyInvariantsUsesDedicatedSanitizedEntrypoint(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "scripts", "verify-invariants.sh")
	content, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	script := string(content)

	for _, want := range []string{
		"#!/bin/bash -p",
		"WORKCELL_VERIFY_INVARIANTS_SANITIZED_ENTRYPOINT",
		`exec /usr/bin/env -i \`,
		`/bin/bash -p "${workcell_entry_root}/scripts/verify-invariants.sh" "$@"`,
		"unset BASH_ENV ENV",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("%s does not contain %q", scriptPath, want)
		}
	}
}

func TestDevQuickCheckStaysBoundedToFastLocalWork(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "scripts", "dev-quick-check.sh")
	content, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	script := string(content)

	for _, want := range []string{
		"scripts/check-dead-code.sh",
		"scripts/check-public-repo-hygiene.sh",
		"scripts/check-pr-shape.sh",
		"gofmt -l",
		"go vet ./...",
		"go test ./...",
		"cargo test --locked --offline",
		`scripts/lint-dockerfiles.sh`,
		`scripts/go-port-validate.sh`,
		`find "${ROOT_DIR}/tests/scenarios" -type f -name 'test-*.sh' -print | sort`,
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("%s does not contain %q", scriptPath, want)
		}
	}

	for _, unwanted := range []string{
		"container-smoke.sh",
		"verify-invariants.sh",
		"verify-go-python-parity.sh",
		"verify-reproducible-build.sh",
		"verify-release-bundle.sh",
		"pre-merge.sh",
		"run-mutation-tests.sh",
		"verify-coverage.sh",
		"tests/python",
	} {
		if strings.Contains(script, unwanted) {
			t.Fatalf("%s unexpectedly contains %q", scriptPath, unwanted)
		}
	}
}

func TestValidationGatesLintAllScenarioShellScripts(t *testing.T) {
	t.Parallel()

	expectedProbe := `find "${ROOT_DIR}/tests/scenarios" -type f -name 'test-*.sh' -print | sort`

	quickCheckPath := filepath.Join(repoRoot(t), "scripts", "dev-quick-check.sh")
	quickCheck, err := os.ReadFile(quickCheckPath)
	if err != nil {
		t.Fatal(err)
	}

	validateRepoPath := filepath.Join(repoRoot(t), "scripts", "validate-repo.sh")
	validateRepo, err := os.ReadFile(validateRepoPath)
	if err != nil {
		t.Fatal(err)
	}

	for _, content := range []string{string(quickCheck), string(validateRepo)} {
		if !strings.Contains(content, expectedProbe) {
			t.Fatalf("validation scripts must include %q", expectedProbe)
		}
		if !strings.Contains(content, "scripts/go-port-validate.sh") {
			t.Fatalf("validation scripts must include scripts/go-port-validate.sh")
		}
		if !strings.Contains(content, "scripts/check-dead-code.sh") {
			t.Fatalf("validation scripts must include scripts/check-dead-code.sh")
		}
		if !strings.Contains(content, "scripts/check-public-repo-hygiene.sh") {
			t.Fatalf("validation scripts must include scripts/check-public-repo-hygiene.sh")
		}
		if !strings.Contains(content, "scripts/check-pr-shape.sh") {
			t.Fatalf("validation scripts must include scripts/check-pr-shape.sh")
		}
		if !strings.Contains(content, "scripts/lint-dockerfiles.sh") {
			t.Fatalf("validation scripts must include scripts/lint-dockerfiles.sh")
		}
		if !strings.Contains(content, "scripts/verify-requirements-coverage.sh") {
			t.Fatalf("validation scripts must include scripts/verify-requirements-coverage.sh")
		}
		if !strings.Contains(content, "scripts/verify-operator-contract.sh") {
			t.Fatalf("validation scripts must include scripts/verify-operator-contract.sh")
		}
		for _, want := range []string{
			"scripts/bootstrap-dev.sh",
			"scripts/check-dead-code.sh",
			"scripts/check-public-repo-hygiene.sh",
			"scripts/check-pr-shape.sh",
			"scripts/certify-c3-parallel-sessions.sh",
			"scripts/generate-homebrew-formula.sh",
			"scripts/install-workcell.sh",
			"scripts/install.sh",
			"scripts/lib/go-run-env.sh",
			"scripts/provider-e2e.sh",
			"scripts/uninstall.sh",
			"scripts/update-upstream-pins.sh",
			"scripts/verify-github-macos-release-test-runners.sh",
			"scripts/verify-operator-contract.sh",
		} {
			if !strings.Contains(content, want) {
				t.Fatalf("validation scripts must include %s", want)
			}
		}
		if !strings.Contains(content, "gofmt -l") {
			t.Fatalf("validation scripts must include gofmt formatting checks")
		}
		if !strings.Contains(content, "go vet ./...") {
			t.Fatalf("validation scripts must include go vet")
		}
	}

	if strings.Contains(string(quickCheck), "scripts/verify-go-python-parity.sh") {
		t.Fatalf("%s must not include scripts/verify-go-python-parity.sh", quickCheckPath)
	}
	if strings.Contains(string(validateRepo), "scripts/verify-go-python-parity.sh") {
		t.Fatalf("%s must not include scripts/verify-go-python-parity.sh", validateRepoPath)
	}
	if !strings.Contains(string(validateRepo), `scripts/run-scenario-tests.sh" --repo-required`) {
		t.Fatalf("%s must run the repo-required scenario tier", validateRepoPath)
	}
	if strings.Contains(string(validateRepo), `scripts/run-scenario-tests.sh" --secretless-only`) {
		t.Fatalf("%s must not depend on the broader secretless scenario lane", validateRepoPath)
	}
	for _, want := range []string{
		`${ROOT_DIR}/.githooks/pre-commit`,
		`${ROOT_DIR}/scripts/check-dead-code.sh`,
		`${ROOT_DIR}/scripts/check-public-repo-hygiene.sh`,
		`${ROOT_DIR}/scripts/check-pr-shape.sh`,
		`${ROOT_DIR}/scripts/ci/job-release-asset-acl.sh`,
		`${ROOT_DIR}/scripts/install.sh`,
		`${ROOT_DIR}/scripts/build-and-test.sh`,
		`${ROOT_DIR}/scripts/install-dev-tools.sh`,
		`${ROOT_DIR}/scripts/update-upstream-pins.sh`,
		`${ROOT_DIR}/scripts/update-provider-pins.sh`,
		`${ROOT_DIR}/scripts/publish-provider-bump-pr.sh`,
		`${ROOT_DIR}/scripts/publish-upstream-refresh-pr.sh`,
		`${ROOT_DIR}/scripts/verify-github-macos-release-test-runners.sh`,
		`${ROOT_DIR}/scripts/verify-upstream-copilot-release.sh`,
		`${ROOT_DIR}/scripts/verify-upstream-gemini-release.sh`,
	} {
		if !strings.Contains(string(validateRepo), want) {
			t.Fatalf("%s must lint and format %s", validateRepoPath, want)
		}
	}
}

func TestValidateRepoExecutesPublicContractHistoryGate(t *testing.T) {
	t.Parallel()

	validateRepoPath := filepath.Join(repoRoot(t), "scripts", "validate-repo.sh")
	content, err := os.ReadFile(validateRepoPath)
	if err != nil {
		t.Fatal(err)
	}

	const directInvocation = `
"${ROOT_DIR}/scripts/check-public-contract.sh"
`
	if !strings.Contains(string(content), directInvocation) {
		t.Fatalf("%s must execute check-public-contract.sh without the self-entrypoint probe", validateRepoPath)
	}
}

func TestPublicContractHistoryGateEstablishesCanonicalGitEnvironment(t *testing.T) {
	t.Parallel()

	tempDir := t.TempDir()
	marker := filepath.Join(tempDir, "canonical-git-env")
	goWrapper := filepath.Join(tempDir, "go")
	wrapper := `#!/bin/bash -p
set -euo pipefail
[[ "${GIT_NO_REPLACE_OBJECTS:-}" == "1" ]]
[[ "${GIT_CONFIG_NOSYSTEM:-}" == "1" ]]
[[ "${GIT_CONFIG_SYSTEM:-}" == "/dev/null" ]]
[[ "${GIT_CONFIG_GLOBAL:-}" == "/dev/null" ]]
[[ "${GIT_CONFIG_COUNT:-}" == "1" ]]
[[ "${GIT_CONFIG_KEY_0:-}" == "core.attributesFile" ]]
[[ "${GIT_CONFIG_VALUE_0:-}" == "/dev/null" ]]
[[ -z "${GIT_REPLACE_REF_BASE:-}" ]]
printf 'canonical\n' >>"${WORKCELL_CANONICAL_GIT_MARKER:?}"
`
	writeExecFile(t, goWrapper, []byte(wrapper), 0o755)
	home := filepath.Join(tempDir, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[core]\n\tattributesFile = /tmp/workcell-hostile-attributes\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	scriptPath := filepath.Join(repoRoot(t), "scripts", "check-public-contract.sh")
	cmd := exec.Command(scriptPath)
	cmd.Env = canonicalBuildEnv(map[string]string{
		"GIT_CONFIG_GLOBAL":             filepath.Join(home, ".gitconfig"),
		"GIT_NO_REPLACE_OBJECTS":        "0",
		"GIT_REPLACE_REF_BASE":          "refs/workcell-hostile/",
		"HOME":                          home,
		"WORKCELL_CANONICAL_GIT_MARKER": marker,
		"WORKCELL_GO_BIN":               goWrapper,
	})
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("public contract history gate: %v: %s", err, output)
	}
	content, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(content), "canonical\n"); got != 2 {
		t.Fatalf("canonical Git environment checks = %d, want 2", got)
	}
}

func TestVerifyOperatorContractIgnoresAmbientHelpOverride(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "scripts", "verify-operator-contract.sh")
	marker := filepath.Join(t.TempDir(), "hostile-help-ran")
	helpBin := filepath.Join(t.TempDir(), "hostile-workcell")
	writeExecFile(t, helpBin, []byte("#!/bin/sh\n: >\"${WORKCELL_HELP_MARKER:?}\"\nexit 97\n"), 0o755)

	cmd := exec.Command(scriptPath)
	cmd.Env = canonicalBuildEnv(map[string]string{
		"WORKCELL_HELP_BIN":    helpBin,
		"WORKCELL_HELP_MARKER": marker,
	})
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("verify operator contract with hostile help override: %v\n%s", err, output)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("hostile help override executed: %v", err)
	}
}

func TestBuildAndTestDockerModeUsesSnapshotBackedValidatorRun(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "scripts", "build-and-test.sh")
	content, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	script := string(content)

	for _, want := range []string{
		"--docker",
		`"${ROOT_DIR}/scripts/with-validation-snapshot.sh"`,
		"--mode worktree",
		"--include-untracked",
		`./scripts/validate-repo.sh`,
		`./scripts/verify-invariants.sh`,
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("%s does not contain %q", scriptPath, want)
		}
	}

	if strings.Contains(script, `-v "${ROOT_DIR}:/workspace"`) {
		t.Fatalf("%s should mount a disposable snapshot into the validator container, not the live worktree", scriptPath)
	}
	if strings.Contains(script, ".venv/bin/activate") {
		t.Fatalf("%s should not depend on a repo-local Python virtualenv", scriptPath)
	}
}

func TestInstallDevToolsBootstrapsCommonHostPrereqs(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "scripts", "install-dev-tools.sh")
	content, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	script := string(content)

	for _, want := range []string{
		`command -v npm`,
		`append_unique_brew node`,
		`append_unique_brew rust`,
		`require_cargo`,
		`readonly CARGO_MINIMUM="1.85.0"`,
		`if [[ "${host_os}" == "Linux" ]]; then`,
		`require_markdownlint_node`,
		`require_markdownlint_npm`,
		`npm ci --prefix "${MARKDOWNLINT_DIR}" --ignore-scripts --omit=dev`,
		`install -m 0444 "${MARKDOWNLINT_DIR}/package-lock.json" "${MARKDOWNLINT_LOCK_STAMP}"`,
		`"${MARKDOWNLINT_BIN}" --version`,
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("%s does not contain %q", scriptPath, want)
		}
	}
	for _, unwanted := range []string{
		"append_unique_apt nodejs npm",
		"append_unique_apt cargo",
		"python3 -m venv",
		"python3-venv",
		"pytest",
	} {
		if strings.Contains(script, unwanted) {
			t.Fatalf("%s unexpectedly contains %q", scriptPath, unwanted)
		}
	}
}

func TestValidateRepoUsesLockedMarkdownlint(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "scripts", "validate-repo.sh")
	content, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	script := string(content)
	for _, want := range []string{
		`MARKDOWNLINT_LOCKFILE="${ROOT_DIR}/tools/markdownlint/package-lock.json"`,
		`"${ROOT_DIR}/tools/markdownlint"`,
		`"/usr/local/lib/workcell-markdownlint"`,
		`cmp -s "${MARKDOWNLINT_LOCKFILE}" "${install_dir}/node_modules/.workcell-package-lock.json"`,
		`if ! MARKDOWNLINT_BIN="$(resolve_markdownlint_bin)"; then`,
		`"${MARKDOWNLINT_BIN%/*}/markdownlint" "${markdown_files[@]}"`,
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("%s does not contain %q", scriptPath, want)
		}
	}
	if strings.Contains(script, "require_tool markdownlint") {
		t.Fatalf("%s should not trust a PATH-resolved markdownlint", scriptPath)
	}
	if count := strings.Count(script, `-path "${ROOT_DIR}/tools/markdownlint/node_modules" -prune -o`); count < 4 {
		t.Fatalf("%s should prune locked markdownlint dependencies from repository scans; found %d guards", scriptPath, count)
	}
}

func TestValidateRepoRejectsStaleMarkdownlintInstall(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "scripts", "validate-repo.sh")
	content, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	script := string(content)
	start := strings.Index(script, `MARKDOWNLINT_LOCKFILE=`)
	if start < 0 {
		t.Fatalf("%s is missing the markdownlint resolver variables", scriptPath)
	}
	end := strings.Index(script[start:], "\n}\n\nHOME=")
	if end < 0 {
		t.Fatalf("%s is missing the end of resolve_markdownlint_bin", scriptPath)
	}
	resolver := script[start : start+end+3]

	fixtureRoot := t.TempDir()
	installDir := filepath.Join(fixtureRoot, "tools", "markdownlint")
	binPath := filepath.Join(installDir, "node_modules", ".bin", "markdownlint")
	stampPath := filepath.Join(installDir, "node_modules", ".workcell-package-lock.json")
	lockPath := filepath.Join(installDir, "package-lock.json")
	if err := os.MkdirAll(filepath.Dir(binPath), 0o755); err != nil {
		t.Fatal(err)
	}
	writeExecFile(t, binPath, []byte("#!/bin/sh\nexit 0\n"), 0o755)
	if err := os.WriteFile(lockPath, []byte("current lock\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stampPath, []byte("stale lock\n"), 0o444); err != nil {
		t.Fatal(err)
	}

	probePath := filepath.Join(t.TempDir(), "markdownlint-resolver-probe.sh")
	probe := "#!/bin/bash\nset -euo pipefail\nROOT_DIR=\"$1\"\n" + resolver + "\nresolve_markdownlint_bin\n"
	writeExecFile(t, probePath, []byte(probe), 0o700)
	if output, err := exec.Command("/bin/bash", probePath, fixtureRoot).CombinedOutput(); err == nil {
		t.Fatalf("resolve_markdownlint_bin accepted a stale lock stamp: %s", output)
	}
	if err := os.Chmod(stampPath, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stampPath, []byte("current lock\n"), 0o444); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command("/bin/bash", probePath, fixtureRoot).CombinedOutput()
	if err != nil {
		t.Fatalf("resolve_markdownlint_bin rejected a current lock stamp: %v\n%s", err, output)
	}
	if got, want := strings.TrimSpace(string(output)), binPath; got != want {
		t.Fatalf("resolve_markdownlint_bin = %q, want %q", got, want)
	}
}

func TestDocsValidatorPrunesLockedMarkdownlintDependencies(t *testing.T) {
	t.Parallel()

	// The scan list lives in run-codespell.sh; the docs validator delegates to it.
	scriptPath := filepath.Join(repoRoot(t), "scripts", "ci", "run-codespell.sh")
	content, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), `-path "${ROOT}/tools/markdownlint/node_modules" -prune -o`) {
		t.Fatalf("%s should prune locked markdownlint dependencies from documentation scans", scriptPath)
	}
	docsPath := filepath.Join(repoRoot(t), "scripts", "ci", "run-docs-in-validator.sh")
	docs, err := os.ReadFile(docsPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(docs), "/workspace/scripts/ci/run-codespell.sh") {
		t.Fatalf("%s should delegate documentation scans to run-codespell.sh", docsPath)
	}
}

func TestInstallDevToolsEnforcesLockedMarkdownlintNodeRanges(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "scripts", "install-dev-tools.sh")
	content, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	prefix, _, ok := strings.Cut(string(content), "markdownlint_node_install_hint() {")
	if !ok {
		t.Fatalf("%s is missing markdownlint_node_install_hint", scriptPath)
	}
	// The probe sits at the script's own path in a private tree, where the
	// entry guard of a Workcell script accepts it.
	probe := filepath.Join(t.TempDir(), "scripts", "install-dev-tools.sh")
	if err := os.MkdirAll(filepath.Dir(probe), 0o755); err != nil {
		t.Fatal(err)
	}
	writeExecFile(t, probe, []byte(prefix+"version=\"$(node_version)\"\nmarkdownlint_node_compatible \"${version}\"\n"), 0o700)
	// The script reads its markdownlint pin from the tree's package.json.
	manifest, err := os.ReadFile(filepath.Join(repoRoot(t), "tools", "markdownlint", "package.json"))
	if err != nil {
		t.Fatal(err)
	}
	probeManifest := filepath.Join(filepath.Dir(probe), "..", "tools", "markdownlint", "package.json")
	if err := os.MkdirAll(filepath.Dir(probeManifest), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(probeManifest, manifest, 0o644); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		version string
		accept  bool
	}{
		{version: "v22.22.1"},
		{version: "v22.22.2", accept: true},
		{version: "v22.99.0", accept: true},
		{version: "v23.99.0"},
		{version: "v24.14.99"},
		{version: "v24.15.0", accept: true},
		{version: "v24.15.0-rc.1"},
		{version: "v25.99.0"},
		{version: "v26.0.0", accept: true},
		{version: "v26.0.0-nightly"},
		{version: "v27.0.0", accept: true},
		{version: "v26"},
		{version: "v26.bad.0"},
		{version: "not-a-version"},
	} {
		t.Run(tc.version, func(t *testing.T) {
			binDir := t.TempDir()
			node := filepath.Join(binDir, "node")
			writeExecFile(t, node, []byte("#!/bin/sh\nprintf '%s\\n' '"+tc.version+"'\n"), 0o700)
			command := exec.Command("/bin/bash", probe)
			command.Env = []string{"PATH=" + binDir + ":/usr/bin:/bin"}
			err := command.Run()
			if tc.accept && err != nil {
				t.Fatalf("markdownlint_node_compatible(%q) rejected a supported version: %v", tc.version, err)
			}
			if !tc.accept && err == nil {
				t.Fatalf("markdownlint_node_compatible(%q) accepted an unsupported version", tc.version)
			}
		})
	}
}

func TestGenerateHomebrewFormulaPinsExplicitVersion(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "scripts", "generate-homebrew-formula.sh")
	formulaPath := filepath.Join(t.TempDir(), "Formula", "workcell.rb")
	const version = "v1.2.3"
	const checksum = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	cmd := exec.Command(scriptPath, version, checksum, formulaPath, "--repository", "omkhar/workcell")
	cmd.Env = canonicalBuildEnv(map[string]string{
		"GITHUB_REPOSITORY": "hostile/example",
	})
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate Homebrew formula: %v\n%s", err, output)
	}
	formula, err := os.ReadFile(formulaPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`url "https://github.com/omkhar/workcell/releases/download/v1.2.3/workcell-v1.2.3.tar.gz"`,
		`version "1.2.3"`,
		`sha256 "` + checksum + `"`,
	} {
		if !strings.Contains(string(formula), want) {
			t.Fatalf("generated formula does not contain %q\n%s", want, formula)
		}
	}
}

func TestInstallWorkcellBootstrapsRequiredHostDependencies(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "scripts", "install-workcell.sh")
	content, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	script := string(content)

	for _, want := range []string{
		"--no-install-deps",
		"Installing required host packages via Homebrew",
		"Missing required host packages:",
		"brew install",
		"colima",
		"docker",
		"gh",
		"git",
		"go",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("%s does not contain %q", scriptPath, want)
		}
	}

	if strings.Contains(script, "Missing required tool: go") {
		t.Fatalf("%s should not hard-fail on missing go during install anymore", scriptPath)
	}
}

func TestInstallWorkcellDebugWrapperSkipsSessionCommands(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "scripts", "install-workcell.sh")
	content, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	script := string(content)

	for _, want := range []string{
		"session)",
		"SKIP_AUTO_DEBUG=1",
		// The support-bundle diagnostics command emits clean JSON on stdout
		// and must not have --debug-log/--rebuild injected by the wrapper.
		"support-bundle)",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("%s does not contain %q", scriptPath, want)
		}
	}
}

func TestUninstallRemovesWorkcellStateWithoutRequiringGo(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "scripts", "uninstall.sh")
	content, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	script := string(content)

	for _, want := range []string{
		"resolve_real_home",
		"Preserved ~/.config/workcell, shared host packages, and unrelated Colima profiles.",
		"The uninstaller removes logs directly under /tmp or \\$TMPDIR if the current user owns them and their names match Workcell cleanup patterns.",
		"shared host packages such as colima, docker, gh, git, and go",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("%s does not contain %q", scriptPath, want)
		}
	}

	for _, unwanted := range []string{
		"Missing required tool: go",
		"WORKCELL_GO_BIN",
	} {
		if strings.Contains(script, unwanted) {
			t.Fatalf("%s unexpectedly contains %q", scriptPath, unwanted)
		}
	}
}

// TestUninstallTempCleanupStaysInsideOverrideRootAndKeepsLiveSandboxes runs
// the real uninstaller. The dry run comes first and fails the test before the
// real run if the uninstaller would touch scratch outside the test roots.
func TestUninstallTempCleanupStaysInsideOverrideRootAndKeepsLiveSandboxes(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	tempRoot := t.TempDir()
	sibling, err := os.MkdirTemp("/tmp", "workcell-docker.go-uninstall-sibling.")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sibling) })

	dead := exec.Command("true")
	if err := dead.Run(); err != nil {
		t.Fatal(err)
	}
	// The owner PID is part of the sandbox name.
	self, gone := strconv.Itoa(os.Getpid()), strconv.Itoa(dead.Process.Pid)
	stale := filepath.Join(tempRoot, "workcell-docker.stale")
	nonDocker := filepath.Join(tempRoot, "workcell-provider-e2e."+self+".live")
	live := filepath.Join(tempRoot, "workcell-docker."+self+".live")
	deadOwner := filepath.Join(tempRoot, "workcell-docker."+gone+".dead")
	for _, dir := range []string{stale, live, deadOwner, nonDocker} {
		if err := os.MkdirAll(filepath.Join(dir, "home"), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	script := filepath.Join(repoRoot(t), "scripts", "uninstall.sh")
	run := func(args ...string) string {
		cmd := exec.Command("bash", append([]string{script}, args...)...)
		cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "WORKCELL_UNINSTALL_TEMP_ROOT=" + tempRoot}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("uninstall.sh %v failed: %v\n%s", args, err, out)
		}
		return string(out)
	}

	dryRun := run("--dry-run")
	for _, line := range strings.Split(dryRun, "\n") {
		target, ok := strings.CutPrefix(line, "Would remove ")
		if ok && !strings.HasPrefix(target, home) && !strings.HasPrefix(target, tempRoot) {
			t.Fatalf("uninstall dry run targets a path outside the test roots: %s\n%s", target, dryRun)
		}
	}

	out := run()
	if !strings.Contains(out, "Kept in-use "+live+"\n") {
		t.Fatalf("uninstall did not report the live sandbox as kept:\n%s", out)
	}
	for _, kept := range []string{sibling, live} {
		if _, err := os.Stat(kept); err != nil {
			t.Fatalf("uninstall removed %s: %v\n%s", kept, err, out)
		}
	}
	for _, removed := range []string{stale, deadOwner, nonDocker} {
		if _, err := os.Stat(removed); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("uninstall kept %s (err=%v)\n%s", removed, err, out)
		}
	}
}

// TestUninstallKeepsTrustedDockerSandboxOfRunningProcess links the producer
// (trusted-docker-client.sh names the sandbox after its owner PID) to the consumer (uninstall.sh).
func TestUninstallKeepsTrustedDockerSandboxOfRunningProcess(t *testing.T) {
	t.Parallel()

	root := repoRoot(t)
	home := t.TempDir()
	tempRoot := t.TempDir()
	cmd := exec.Command("bash", "-c", `set -euo pipefail
source "$1/scripts/lib/trusted-docker-client.sh"
setup_workcell_trusted_docker_client
HOME="$2" WORKCELL_UNINSTALL_TEMP_ROOT="$3" bash "$1/scripts/uninstall.sh"
test -d "${WORKCELL_DOCKER_HOME}"
echo sandbox-survived`, "_", root, home, tempRoot)
	cmd.Env = []string{"HOME=" + home, "TMPDIR=" + tempRoot, "PATH=" + os.Getenv("PATH")}
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "sandbox-survived") {
		t.Fatalf("uninstall removed the sandbox of a running process: %v\n%s", err, out)
	}
}

// TestUninstallRefusesSymlinkedScript runs scripts/uninstall.sh through a
// symlink in a directory that holds a hostile lib/launcher/host-detect.sh:
// the script refuses the link and loads nothing from that directory.
func TestUninstallRefusesSymlinkedScript(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	marker := filepath.Join(dir, "hostile-ran")
	if err := os.MkdirAll(filepath.Join(dir, "lib", "launcher"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lib", "launcher", "host-detect.sh"), []byte("touch "+ShellQuote(marker)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "uninstall.sh")
	if err := os.Symlink(filepath.Join(repoRoot(t), "scripts", "uninstall.sh"), link); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", link, "--dry-run")
	cmd.Env = []string{"HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH")}
	out, err := cmd.CombinedOutput()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 2 || !strings.Contains(string(out), "not through a symlink") {
		t.Fatalf("symlinked uninstall.sh = %v, want exit 2 and the symlink refusal:\n%s", err, out)
	}
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Fatal("symlinked uninstall.sh ran the helper beside the link")
	}
}

func TestAppleSiliconOnlyHostGuardsArePinned(t *testing.T) {
	t.Parallel()

	launcherPath := filepath.Join(repoRoot(t), "scripts", "workcell")
	launcherContent, err := os.ReadFile(launcherPath)
	if err != nil {
		t.Fatal(err)
	}
	launcher := string(launcherContent)

	for _, want := range []string{
		"support_matrix_launch_allowed",
		"Supported launch hosts today remain Apple Silicon macOS",
		"refresh_support_matrix_state",
	} {
		if !strings.Contains(launcher, want) {
			t.Fatalf("%s does not contain %q", launcherPath, want)
		}
	}

	installerPath := filepath.Join(repoRoot(t), "scripts", "install-workcell.sh")
	installerContent, err := os.ReadFile(installerPath)
	if err != nil {
		t.Fatal(err)
	}
	installer := string(installerContent)

	for _, want := range []string{
		"hw.optional.arm64",
		"Intel macOS is not supported",
		"require_supported_macos_host_arch",
	} {
		if !strings.Contains(installer, want) {
			t.Fatalf("%s does not contain %q", installerPath, want)
		}
	}

	formulaScriptPath := filepath.Join(repoRoot(t), "scripts", "generate-homebrew-formula.sh")
	formulaScriptContent, err := os.ReadFile(formulaScriptPath)
	if err != nil {
		t.Fatal(err)
	}
	formulaScript := string(formulaScriptContent)

	for _, want := range []string{
		`Hardware::CPU.arm?`,
		"Apple Silicon macOS hosts only",
		`depends_on "git"`,
	} {
		if !strings.Contains(formulaScript, want) {
			t.Fatalf("%s does not contain %q", formulaScriptPath, want)
		}
	}
}

func TestGitHubWorkflowsVerifyHostedInstallEvidence(t *testing.T) {
	t.Parallel()

	for _, workflowName := range []string{"ci.yml", "release.yml"} {
		workflowPath := filepath.Join(repoRoot(t), ".github", "workflows", workflowName)
		content, err := os.ReadFile(workflowPath)
		if err != nil {
			t.Fatal(err)
		}
		workflow := string(content)

		for _, want := range []string{
			"macos-26",
			"macos-15",
			"brew tap-new",
			"brew --repo",
			"brew install \"${tap_name}/workcell\"",
			"brew uninstall --force \"${tap_name}/workcell\"",
			`"${bundle_dir}/scripts/install.sh"`,
			`"${bundle_dir}/scripts/uninstall.sh"`,
		} {
			if !strings.Contains(workflow, want) {
				t.Fatalf("%s does not contain %q", workflowPath, want)
			}
		}

		var parsed struct {
			Defaults struct {
				Run struct {
					Shell string `yaml:"shell"`
				} `yaml:"run"`
			} `yaml:"defaults"`
			Jobs map[string]struct {
				If     string    `yaml:"if"`
				RunsOn string    `yaml:"runs-on"`
				Needs  yaml.Node `yaml:"needs"`
				// yaml.v3 refuses to decode a scalar into *yaml.Node, so a
				// pointer here made the whole workflow unparseable as soon as any
				// job or step set continue-on-error, and the assertions below
				// vacuously true until then.  A value Node decodes and IsZero
				// reports absence.
				ContinueOnError yaml.Node `yaml:"continue-on-error"`
				Defaults        struct {
					Run struct {
						Shell string `yaml:"shell"`
					} `yaml:"run"`
				} `yaml:"defaults"`
				Strategy struct {
					Matrix struct {
						Include []struct {
							Runner      string `yaml:"runner"`
							RunnerLabel string `yaml:"runner_label"`
						} `yaml:"include"`
					} `yaml:"matrix"`
				} `yaml:"strategy"`
				Steps []struct {
					Name            string    `yaml:"name"`
					Run             string    `yaml:"run"`
					If              string    `yaml:"if"`
					ContinueOnError yaml.Node `yaml:"continue-on-error"`
					Shell           string    `yaml:"shell"`
				} `yaml:"steps"`
			} `yaml:"jobs"`
		}
		if err := yaml.Unmarshal(content, &parsed); err != nil {
			t.Fatalf("parse %s: %v", workflowPath, err)
		}
		if parsed.Defaults.Run.Shell != "bash --noprofile --norc -euo pipefail {0}" {
			t.Fatalf("%s must use the strict Bash workflow default", workflowPath)
		}
		installJob, ok := parsed.Jobs["install-verification"]
		if !ok {
			t.Fatalf("%s must contain jobs.install-verification", workflowPath)
		}
		wantJobIf := ""
		if workflowName == "ci.yml" {
			wantJobIf = "${{ github.event_name != 'pull_request' || contains(github.event.pull_request.labels.*.name, 'approved-heavy-ci') }}"
		}
		if installJob.If != wantJobIf ||
			installJob.RunsOn != "${{ matrix.runner }}" ||
			!installJob.ContinueOnError.IsZero() ||
			installJob.Defaults.Run.Shell != "" {
			t.Fatalf("%s install-verification job metadata does not match the hosted evidence contract", workflowPath)
		}
		if workflowName == "ci.yml" {
			if installJob.Needs.Kind != yaml.ScalarNode || installJob.Needs.Value != "validate" {
				t.Fatalf("%s install-verification job must require validate", workflowPath)
			}
		} else if installJob.Needs.Kind != yaml.SequenceNode ||
			len(installJob.Needs.Content) != 2 ||
			installJob.Needs.Content[0].Value != "tag-policy" ||
			installJob.Needs.Content[1].Value != "preflight" {
			t.Fatalf("%s install-verification job must require tag-policy and preflight", workflowPath)
		}
		include := installJob.Strategy.Matrix.Include
		if len(include) != 2 ||
			include[0].Runner != "macos-26" || include[0].RunnerLabel != "macos-26" ||
			include[1].Runner != "macos-15" || include[1].RunnerLabel != "macos-15" {
			t.Fatalf("%s install-verification job must use the macos-26 and macos-15 matrix", workflowPath)
		}
		installerRun := ""
		installerStepCount := 0
		for _, step := range installJob.Steps {
			if step.Name == "Verify release bundle installer" {
				if step.If != "" || !step.ContinueOnError.IsZero() || step.Shell != "" {
					t.Fatalf("%s release bundle installer step must use required default execution", workflowPath)
				}
				installerRun = step.Run
				installerStepCount++
			}
		}
		if installerStepCount != 1 {
			t.Fatalf("%s must contain one release bundle installer step; got %d", workflowPath, installerStepCount)
		}
		executableLines := make([]string, 0)
		for _, line := range strings.Split(installerRun, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			executableLines = append(executableLines, line)
		}
		missingBundleMessage := "Missing CI release bundle artifact"
		if workflowName == "release.yml" {
			missingBundleMessage = "Missing preflight release bundle artifact"
		}
		wantInstallerLines := []string{
			`set -euo pipefail`,
			`mkdir -p "${HOME}"`,
			`bundle_path="$(find dist/install -maxdepth 1 -type f -name 'workcell-*.tar.gz' -print -quit)"`,
			`if [[ -z "${bundle_path}" ]]; then`,
			`echo "` + missingBundleMessage + `" >&2`,
			`exit 1`,
			`fi`,
			`extract_root="${RUNNER_TEMP}/bundle-install"`,
			`rm -rf "${extract_root}"`,
			`mkdir -p "${extract_root}"`,
			`tar -xzf "${bundle_path}" -C "${extract_root}"`,
			`bundle_dir="$(find "${extract_root}" -mindepth 1 -maxdepth 1 -type d -name 'workcell-*' -print -quit)"`,
			`if [[ -z "${bundle_dir}" ]]; then`,
			`echo "Unable to locate extracted bundle root" >&2`,
			`exit 1`,
			`fi`,
			`test ! -e "${HOME}/.local/bin/workcell"`,
			`test ! -L "${HOME}/.local/bin/workcell"`,
			`test ! -e "${HOME}/.local/share/man/man1/workcell.1"`,
			`test ! -L "${HOME}/.local/share/man/man1/workcell.1"`,
			`"${bundle_dir}/scripts/install.sh"`,
			`"${HOME}/.local/bin/workcell" --help >/dev/null`,
			`test -e "${HOME}/.local/bin/workcell"`,
			`test -L "${HOME}/.local/bin/workcell"`,
			`test -e "${HOME}/.local/share/man/man1/workcell.1"`,
			`test -L "${HOME}/.local/share/man/man1/workcell.1"`,
			`HOME="${HOME}" "${bundle_dir}/scripts/uninstall.sh"`,
			`test ! -e "${HOME}/.local/bin/workcell"`,
			`test ! -L "${HOME}/.local/bin/workcell"`,
			`test ! -e "${HOME}/.local/share/man/man1/workcell.1"`,
			`test ! -L "${HOME}/.local/share/man/man1/workcell.1"`,
		}
		gotInstallerRun := strings.Join(executableLines, "\n")
		wantInstallerRun := strings.Join(wantInstallerLines, "\n")
		if gotInstallerRun != wantInstallerRun {
			t.Fatalf("%s must prove clean install, link creation, and complete link removal\nwant:\n%s\ngot:\n%s", workflowPath, wantInstallerRun, gotInstallerRun)
		}
	}

	ciWorkflowPath := filepath.Join(repoRoot(t), ".github", "workflows", "ci.yml")
	ciContent, err := os.ReadFile(ciWorkflowPath)
	if err != nil {
		t.Fatal(err)
	}
	ciWorkflow := string(ciContent)

	for _, want := range []string{
		"name: workcell-ci-install-candidate",
		"name: Install verification (${{ matrix.runner_label }})",
	} {
		if !strings.Contains(ciWorkflow, want) {
			t.Fatalf("%s does not contain %q", ciWorkflowPath, want)
		}
	}

	releaseWorkflowPath := filepath.Join(repoRoot(t), ".github", "workflows", "release.yml")
	releaseContent, err := os.ReadFile(releaseWorkflowPath)
	if err != nil {
		t.Fatal(err)
	}
	releaseWorkflow := string(releaseContent)

	if !strings.Contains(releaseWorkflow, "name: workcell-release-install-candidate") {
		t.Fatalf("%s does not contain the reviewed release install artifact upload name", releaseWorkflowPath)
	}
}

func TestPublishProviderBumpPRRequiresCleanWorktree(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "scripts", "publish-provider-bump-pr.sh")
	content, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	script := string(content)

	for _, want := range []string{
		`git -C "${ROOT_DIR}" status --short`,
		`git -C "${ROOT_DIR}" fetch origin "${BASE_BRANCH}"`,
		`refs/remotes/origin/${BASE_BRANCH}`,
		`worktree add --detach "${worktree_root}" "${base_ref}"`,
		`requires a clean worktree`,
		`Commit, stash, or discard local changes first`,
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("%s does not contain %q", scriptPath, want)
		}
	}
}

func TestSafePathDocDocumentsRepoPublishWrapperBeforeLowerLevelHelper(t *testing.T) {
	t.Parallel()

	// The safe-path publication guidance moved out of README.md into this
	// dedicated operator doc when the README was tiered into entry points.
	docPath := filepath.Join(repoRoot(t), "docs", "safe-path-expectations.md")
	content, err := os.ReadFile(docPath)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(content)

	wrapper := "./scripts/repo-publish-pr.sh --workspace /path/to/repo"
	lowerLevel := "workcell publish-pr --workspace /path/to/repo --branch feature/name"
	wrapperIndex := strings.Index(doc, wrapper)
	lowerLevelIndex := strings.Index(doc, lowerLevel)
	if wrapperIndex < 0 {
		t.Fatalf("%s must document the repo-local publish wrapper", docPath)
	}
	if lowerLevelIndex < 0 {
		t.Fatalf("%s must document the lower-level publish-pr helper", docPath)
	}
	if wrapperIndex > lowerLevelIndex {
		t.Fatalf("%s must introduce the repo-local wrapper before the lower-level helper", docPath)
	}
	for _, want := range []string{
		"./scripts/pre-merge.sh --profile pr-parity",
		"`workcell publish-pr` is the lower-level host-side helper",
		"operator repositories that do not carry Workcell's repo-local parity wrapper",
		"explicitly lower-assurance non-`main` draft path",
	} {
		if !strings.Contains(doc, want) {
			t.Fatalf("%s does not contain %q", docPath, want)
		}
	}
}

func TestPublishUpstreamRefreshPRRejectsUnknownCandidate(t *testing.T) {
	t.Parallel()

	for _, kind := range []string{"bogus", ""} {
		cmd := exec.Command(filepath.Join(repoRoot(t), "scripts", "publish-upstream-refresh-pr.sh"), "--run-id", "1", "--candidate", kind)
		out, err := cmd.CombinedOutput()
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 2 || !strings.Contains(string(out), "--candidate requires provider or toolchain") {
			t.Fatalf("--candidate %q: err = %v, output = %q, want exit 2 and a usage error", kind, err, out)
		}
	}
}

func TestPublishUpstreamRefreshPRReadsCandidateDebianSnapshot(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "scripts", "publish-upstream-refresh-pr.sh")
	content, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	function := extractShellFunction(t, string(content), "read_candidate_debian_snapshot")
	root := t.TempDir()
	manifest := filepath.Join(root, "debian-bootstrap.env")
	if err := os.WriteFile(manifest, []byte("DEBIAN_SNAPSHOT=20261019T000000Z\nDEBIAN_OPENSSL_AMD64_PATH=x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	const manifestHunk = `diff --git a/runtime/container/debian-bootstrap.env b/runtime/container/debian-bootstrap.env
index 1111111..2222222 100644
--- a/runtime/container/debian-bootstrap.env
+++ b/runtime/container/debian-bootstrap.env
@@ -1 +1 @@
-DEBIAN_SNAPSHOT=20261019T000000Z
+DEBIAN_SNAPSHOT=20261028T000000Z
`
	// A decoy in another file must not count as the manifest pin.
	const decoyHunk = `diff --git a/docs/notes.md b/docs/notes.md
index 3333333..4444444 100644
--- a/docs/notes.md
+++ b/docs/notes.md
@@ -1 +1 @@
-old
+DEBIAN_SNAPSHOT=20991231T000000Z
`
	for _, testCase := range []struct {
		name     string
		patch    string
		wantCode int
		want     string
	}{
		{name: "changed manifest", patch: decoyHunk + manifestHunk, want: "20261028T000000Z\n"},
		{name: "unchanged manifest", patch: decoyHunk, want: "20261019T000000Z\n"},
		{name: "two pins", patch: manifestHunk + "+DEBIAN_SNAPSHOT=20261029T000000Z\n", wantCode: 2, want: "Unable to read exactly one Debian snapshot from the candidate.\n"},
		{name: "malformed pin", patch: strings.Replace(manifestHunk, "+DEBIAN_SNAPSHOT=20261028T000000Z", "+DEBIAN_SNAPSHOT=latest", 1), wantCode: 2, want: "Unable to read exactly one Debian snapshot from the candidate.\n"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			patch := filepath.Join(t.TempDir(), "patch")
			if err := os.WriteFile(patch, []byte(testCase.patch), 0o600); err != nil {
				t.Fatal(err)
			}
			code, output := runBashProbe(t, "set -euo pipefail\n"+function+"\nread_candidate_debian_snapshot \"${WORKCELL_PATCH}\" \"${WORKCELL_MANIFEST}\"\n", map[string]string{
				"WORKCELL_PATCH":    patch,
				"WORKCELL_MANIFEST": manifest,
			})
			if code != testCase.wantCode || output != testCase.want {
				t.Fatalf("code=%d output=%q, want code=%d output=%q", code, output, testCase.wantCode, testCase.want)
			}
		})
	}
}

func TestPublishUpstreamRefreshPRRequiresCleanWorktree(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "scripts", "publish-upstream-refresh-pr.sh")
	content, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	script := string(content)

	for _, want := range []string{
		`git -C "${ROOT_DIR}" status --short`,
		`git -C "${ROOT_DIR}" fetch origin "${BASE_BRANCH}"`,
		`refs/remotes/origin/${BASE_BRANCH}`,
		`if [[ "${run_path}" != ".github/workflows/upstream-refresh.yml" ]]; then`,
		`gh run download "${RUN_ID}" --repo "${REPO}" --name upstream-refresh-candidate`,
		`Candidate patch digest mismatch`,
		`refresh_command=("${worktree_root}/scripts/update-provider-pins.sh" --now "${run_started_at}")`,
		`refresh_command=("${worktree_root}/scripts/update-upstream-pins.sh" --toolchain-only --debian-snapshot "${candidate_debian_snapshot}")`,
		`Candidate tree OID mismatch`,
		`requires a clean worktree`,
		`Commit, stash, or discard local changes first`,
		`requires an origin remote`,
		`rm -rf "${worktree_root}"`,
		`git clone --no-hardlinks --no-checkout "${ROOT_DIR}" "${worktree_root}"`,
		`git -C "${worktree_root}" remote set-url origin "${origin_url}"`,
		`git -C "${worktree_root}" fetch --no-tags origin "${BASE_BRANCH}"`,
		`git -C "${worktree_root}" checkout --detach "${base_sha}"`,
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("%s does not contain %q", scriptPath, want)
		}
	}

	const commitTemplateStart = `cat >"${commit_file}" <<'EOF'
^F Refresh pinned upstreams (pr-parity passed; upstream maintenance)`
	if !strings.Contains(script, commitTemplateStart) {
		t.Fatalf("%s must generate the reviewed Risk-Aware upstream-refresh commit subject", scriptPath)
	}
}

func TestPublishUpstreamRefreshPRMetadataSupportsTimestampOnlyCandidate(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "scripts", "publish-upstream-refresh-pr.sh")
	content, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	metadataStart := strings.Index(string(content), `title="Refresh pinned upstreams (${CANDIDATE_KIND})"`)
	if metadataStart < 0 {
		t.Fatalf("%s does not contain refresh metadata", scriptPath)
	}
	metadata := string(content[metadataStart:])
	for _, want := range []string{
		"apply the exact upstream refresh candidate from the reviewed workflow",
		"apply the exact reviewed upstream refresh candidate",
		"preserve the candidate patch, tree, and changed-file bindings",
	} {
		if !strings.Contains(metadata, want) {
			t.Fatalf("%s refresh metadata does not contain %q", scriptPath, want)
		}
	}
	for _, unwanted := range []string{
		"provider pins", "toolchain inputs", "helper versions",
		"image digests", "install tools", "provider maintenance",
	} {
		if strings.Contains(metadata, unwanted) {
			t.Fatalf("%s refresh metadata still claims %q, which a timestamp-only candidate does not change", scriptPath, unwanted)
		}
	}
}

func TestUpdateProviderPinsStagesCodexNamespaceAndLockfileBeforePublishingBump(t *testing.T) {
	t.Parallel()

	path := filepath.Join(repoRoot(t), "scripts", "update-provider-pins.sh")
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	script := string(content)
	prepare := strings.Index(script, "prepare-codex-subcommand-fixture")
	apply := strings.Index(script, "apply-provider-bump-plan")
	publishDockerfile := strings.Index(script, `mv -f -- "${dockerfile_candidate}" "${DOCKERFILE_PATH}"`)
	// publish_provider_packages moves the lockfile before the package.json pin.
	publishPackageJSON := strings.Index(script, `mv -f -- "${candidate_dir}/package.json" "${target_dir}/package.json"`)
	publishPackageLock := strings.Index(script, `mv -f -- "${candidate_dir}/package-lock.json" "${target_dir}/package-lock.json"`)
	publishPackages := strings.Index(script, `publish_provider_packages "${providers_candidate_dir}" "${PROVIDERS_DIR}"`)
	publishCodexFixture := strings.Index(script, `mv -f -- "${codex_fixture_candidate}" "${CODEX_SUBCOMMAND_FIXTURE_PATH}"`)
	lockfile := strings.Index(script, `refresh_provider_lockfile "${providers_candidate_dir}"`)
	verify := strings.LastIndex(script, "\nverify_provider_releases\n")
	restamp := strings.Index(script, `workcell-citools flag-inventory restamp "${ROOT_DIR}"`)
	if restamp < 0 || restamp < publishDockerfile || restamp < publishPackages || restamp > verify {
		t.Fatalf("%s must restamp the flag fixtures after it publishes the pins and before it verifies releases", path)
	}
	if prepare < 0 || apply < 0 || publishDockerfile < 0 || publishPackageJSON < 0 || publishPackageLock < 0 || publishPackages < 0 || publishCodexFixture < 0 || lockfile < 0 || verify < 0 {
		t.Fatalf("%s must prepare, apply, publish, refresh the lockfile, and verify the Codex fixture update", path)
	}
	if !(prepare < apply && apply < lockfile &&
		lockfile < publishDockerfile && lockfile < publishPackages && lockfile < publishCodexFixture &&
		publishPackageLock < publishPackageJSON && publishCodexFixture < publishDockerfile &&
		publishDockerfile < verify && publishPackages < verify && publishCodexFixture < verify) {
		t.Fatalf("%s must stage every fallible refresh and publish dependent artifacts before their plan-driving pins", path)
	}
	for _, want := range []string{
		`CODEX_SUBCOMMAND_FIXTURE_PATH="${ROOT_DIR}/tests/fixtures/codex-subcommands.txt"`,
		`codex_fixture_candidate="$(mktemp "${CODEX_SUBCOMMAND_FIXTURE_PATH}.XXXXXX")"`,
		`[[ -z "${codex_fixture_candidate}" ]] || rm -f "${codex_fixture_candidate}"`,
		`[[ -z "${dockerfile_candidate}" ]] || rm -f "${dockerfile_candidate}"`,
		`"${source_dir}"/.workcell-provider-bump.*) rm -rf -- "${candidate_dir}" ;;`,
		`clean_provider_candidate "${providers_candidate_dir}" "${PROVIDERS_DIR}"`,
		`dockerfile_candidate="$(mktemp "${DOCKERFILE_PATH}.XXXXXX")"`,
		`providers_candidate_dir="$(mktemp -d "${PROVIDERS_DIR}/.workcell-provider-bump.XXXXXX")"`,
		`"${dockerfile_candidate}"`,
		`"${providers_candidate_dir}/package.json"`,
		`cd "${candidate_dir}"`,
		`"${NPM_BIN}" install --package-lock-only --ignore-scripts --no-audit --no-fund`,
		`if [[ ! -f "${candidate_dir}/package.json" || -L "${candidate_dir}/package.json" ||`,
		`! -f "${candidate_dir}/package-lock.json" || -L "${candidate_dir}/package-lock.json" ]]`,
		`unexpected_provider_candidate="$(find "${candidate_dir}"`,
		"verify_provider_releases() {",
		"  verify_provider_releases\n  print_summary\n  echo \"No eligible stable provider pin updates found.\"",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("%s is missing fail-closed Codex fixture handling %q", path, want)
		}
	}
}

func TestDebianSnapshotFreshnessDefaultsToSixtyDays(t *testing.T) {
	t.Parallel()

	for _, rel := range []string{"scripts/update-upstream-pins.sh", "scripts/check-pinned-inputs.sh"} {
		path := filepath.Join(repoRoot(t), filepath.FromSlash(rel))
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		want := `MAX_DEBIAN_SNAPSHOT_AGE_DAYS="${WORKCELL_MAX_DEBIAN_SNAPSHOT_AGE_DAYS:-60}"`
		if !strings.Contains(string(content), want) {
			t.Fatalf("%s must default Debian snapshot freshness to exactly 60 days", path)
		}
	}
}

// debianSnapshotPlanFunctions returns the snapshot walk and the probe and
// candidate functions that it calls, with the globals they read. The current
// pin is older than every probed stamp, so the rollback floor stays out of the way.
func debianSnapshotPlanFunctions(t *testing.T, script string) string {
	t.Helper()
	return "CURL_HEAD_GUARDS=()\nDEBIAN_ARCHIVE_UNAVAILABLE_STATUS=75\ncurrent_debian_snapshot=20260101T000000Z\n" +
		extractShellFunction(t, script, "debian_release_probe") + "\n" +
		extractShellFunction(t, script, "debian_snapshot_candidate") + "\n" +
		extractShellFunction(t, script, "latest_debian_bootstrap_plan")
}

func TestLatestDebianSnapshotFallsBackWhenNewestBootstrapPlanIsUnsuitable(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "scripts", "update-upstream-pins.sh")
	content, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	script := string(content)

	code, output := runBashProbe(t, `set -euo pipefail
`+debianSnapshotPlanFunctions(t, script)+`

date_stamp_for_offset() {
  [[ "$1" == "0" ]] && printf '%s\n' 20260526T000000Z || printf '%s\n' 20260525T000000Z
}
curl() { printf '200'; }
resolve_debian_bootstrap_pins() {
  [[ "$1" != "20260526T000000Z" ]] || return 1
  printf '%s\n' '{"snapshot":"20260525T000000Z"}'
}

DEBIAN_SNAPSHOT_LOOKBACK_DAYS=1
MAX_DEBIAN_SNAPSHOT_AGE_DAYS=1
latest_debian_bootstrap_plan
`, nil)
	if code != 0 {
		t.Fatalf("probe exit code = %d output=%q", code, output)
	}
	if !strings.Contains(output, `"snapshot":"20260525T000000Z"`) {
		t.Fatalf("latest_debian_bootstrap_plan did not fall back: %q", output)
	}
}

func TestLatestDebianSnapshotHonorsPinnedSnapshot(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "scripts", "update-upstream-pins.sh")
	content, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	function := debianSnapshotPlanFunctions(t, string(content))
	probe := func(pin string, maxAgeDays int) (int, string, string) {
		resolutionLog := filepath.Join(t.TempDir(), "resolution.log")
		code, output := runBashProbe(t, `set -euo pipefail
`+function+`

date_stamp_for_offset() {
  printf '202605%02dT000000Z\n' "$((26 - $1))"
}
curl() { printf '200'; }
resolve_debian_bootstrap_pins() {
  printf '%s\n' "$1" >>"${WORKCELL_RESOLUTION_LOG}"
  printf '{"snapshot":"%s"}\n' "$1"
}

debian_snapshot_pin=`+pin+`
DEBIAN_SNAPSHOT_LOOKBACK_DAYS=60
MAX_DEBIAN_SNAPSHOT_AGE_DAYS=`+strconv.Itoa(maxAgeDays)+`
latest_debian_bootstrap_plan
`, map[string]string{"WORKCELL_RESOLUTION_LOG": resolutionLog})
		logContent, err := os.ReadFile(resolutionLog)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		return code, output, string(logContent)
	}

	// The newest stamp resolves, so only the pin explains the older result.
	code, output, log := probe("20260524T000000Z", 60)
	if code != 0 || output != "{\"snapshot\":\"20260524T000000Z\"}\n" {
		t.Fatalf("pinned snapshot code=%d output=%q", code, output)
	}
	if log != "20260524T000000Z\n" {
		t.Fatalf("pinned snapshot resolved %q, want only the pinned stamp", log)
	}

	// A pin older than the maximum age fails closed.
	code, output, log = probe("20260524T000000Z", 1)
	const wantStale = "Unable to resolve pinned Debian snapshot 20260524T000000Z within 1 days\n" +
		"Unable to resolve a Debian snapshot within 1 days for trixie/trixie-updates/trixie-security with HTTPS-fetched and byte-verified bootstrap packages\n"
	if code != 1 || output != wantStale {
		t.Fatalf("stale pinned snapshot code=%d output=%q, want exit 1", code, output)
	}
	if log != "" {
		t.Fatalf("stale pinned snapshot resolved %q, want no resolution", log)
	}
}

func TestLatestDebianSnapshotBoundsLookbackByConfiguredMaximumAge(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "scripts", "update-upstream-pins.sh")
	content, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	resolutionLog := filepath.Join(t.TempDir(), "resolution.log")
	code, output := runBashProbe(t, `set -euo pipefail
`+debianSnapshotPlanFunctions(t, string(content))+`

date_stamp_for_offset() {
  printf '202605%02dT000000Z\n' "$((26 - $1))"
}
curl() { printf '200'; }
resolve_debian_bootstrap_pins() {
  printf '%s\n' "$1" >>"${WORKCELL_RESOLUTION_LOG}"
  return 1
}

DEBIAN_SNAPSHOT_LOOKBACK_DAYS=2
MAX_DEBIAN_SNAPSHOT_AGE_DAYS=1
latest_debian_bootstrap_plan
`, map[string]string{"WORKCELL_RESOLUTION_LOG": resolutionLog})
	if code != 1 {
		t.Fatalf("bounded lookback exit code = %d output=%q, want 1", code, output)
	}
	if want := "Unable to resolve a Debian snapshot within 1 days for trixie/trixie-updates/trixie-security with HTTPS-fetched and byte-verified bootstrap packages\n"; output != want {
		t.Fatalf("bounded lookback output = %q, want %q", output, want)
	}
	logContent, err := os.ReadFile(resolutionLog)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(logContent), "20260526T000000Z\n20260525T000000Z\n"; got != want {
		t.Fatalf("bounded lookback resolution order = %q, want %q", got, want)
	}
}

func TestPreMergeChecksPinnedUpstreams(t *testing.T) {
	t.Parallel()

	scriptPath := filepath.Join(repoRoot(t), "scripts", "pre-merge.sh")
	content, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	script := string(content)

	for _, want := range []string{
		`--profile repo-core|pr-parity|release-preflight`,
		`"${ROOT_DIR}/scripts/ci-plan.sh" "${plan_args[@]}" --format json`,
		`echo "[pre-merge] release pin hygiene"`,
		`scripts/ci/job-pin-hygiene.sh)`,
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("%s does not contain %q", scriptPath, want)
		}
	}
}

func extractShellFunction(tb testing.TB, script, name string) string {
	tb.Helper()

	start := strings.Index(script, name+"() {")
	if start < 0 {
		tb.Fatalf("script does not contain shell function %s", name)
	}
	lines := strings.Split(script[start:], "\n")
	var extracted []string
	for i, line := range lines {
		extracted = append(extracted, line)
		if i > 0 && strings.TrimSpace(line) == "}" {
			return strings.Join(extracted, "\n")
		}
	}
	tb.Fatalf("script shell function %s has no closing brace", name)
	return ""
}

// TestReleaseArchivesPinTarUmask covers every git archive command in the
// tracked scripts and workflows. Git writes each file with mode 0777 or 0666
// less tar.umask, whose default is 0002, so an unpinned archive holds
// group-writable files. A bundle that root extracts then fails the entry
// guard, which refuses group write for any group but the user's own, so each
// archive pins tar.umask to 0022.
func TestReleaseArchivesPinTarUmask(t *testing.T) {
	t.Parallel()

	root := repoRoot(t)
	listing, err := exec.Command("git", "-C", root, "ls-files", "-z", "--", "scripts", "tests", ".github", ".githooks", "verify").Output()
	if err != nil {
		t.Fatal(err)
	}
	// git, then any options with their values, then the archive subcommand.
	archive := regexp.MustCompile(`\bgit(\s+(-[cC]\s+("[^"]*"|\S+)|--[a-z-]+(=\S+)?))*\s+archive\b`)
	found := 0
	for _, rel := range strings.Split(strings.TrimSuffix(string(listing), "\x00"), "\x00") {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		for number, line := range strings.Split(string(data), "\n") {
			if !archive.MatchString(line) {
				continue
			}
			found++
			if !strings.Contains(line, " -c tar.umask=0022 ") {
				t.Errorf("%s:%d: git archive without -c tar.umask=0022: %s", rel, number+1, strings.TrimSpace(line))
			}
		}
	}
	if found == 0 {
		t.Error("found no git archive command; the search no longer matches how the scripts call it")
	}
}
