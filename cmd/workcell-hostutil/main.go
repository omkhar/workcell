// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/omkhar/workcell/internal/adapters"
	"github.com/omkhar/workcell/internal/applecontainer"
	"github.com/omkhar/workcell/internal/authpolicy"
	"github.com/omkhar/workcell/internal/authresolve"
	"github.com/omkhar/workcell/internal/cliexit"
	"github.com/omkhar/workcell/internal/credbroker"
	"github.com/omkhar/workcell/internal/dockerengine"
	"github.com/omkhar/workcell/internal/egressproxy"
	"github.com/omkhar/workcell/internal/host/hoststate"
	"github.com/omkhar/workcell/internal/host/launcher"
	"github.com/omkhar/workcell/internal/host/release"
	"github.com/omkhar/workcell/internal/host/runtimebuilder"
	"github.com/omkhar/workcell/internal/host/sessions"
	"github.com/omkhar/workcell/internal/host/stateroot"
	"github.com/omkhar/workcell/internal/host/supportmatrix"
	"github.com/omkhar/workcell/internal/injection"
	"github.com/omkhar/workcell/internal/ocsf"
	"github.com/omkhar/workcell/internal/publishpr"
	"github.com/omkhar/workcell/internal/rootio"
	"github.com/omkhar/workcell/internal/sessionctl"
	"github.com/omkhar/workcell/internal/supportbundle"
	"github.com/omkhar/workcell/internal/transcript"
)

const maxHelperStdinBytes int64 = 4 << 20

func main() {
	if err := run(os.Args[1:]); err != nil {
		// All Go CLI translations (authpolicy, publishpr, sessionctl,
		// etc.) funnel their bash exit-code contract through the
		// canonical cliexit.ExitCodeError so a single errors.As is
		// enough to recover {Code, Message}.
		var ec *cliexit.ExitCodeError
		if errors.As(err, &ec) {
			if msg := ec.Error(); msg != "" {
				fmt.Fprintln(os.Stderr, msg)
			}
			os.Exit(ec.Code)
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return usage()
	}

	switch args[0] {
	case "-h", "--help":
		fmt.Println(usageMessage())
		return nil
	case "adapters":
		return runAdapters(args[1:])
	case "path":
		return runPath(args[1:])
	case "release":
		return runRelease(args[1:])
	case "helper":
		return runHelper(args[1:])
	case "policy":
		return runHostutilPolicy(args[1:])
	case "resolve-credentials":
		return runHostutilResolveCredentials(args[1:])
	case "pty-transcript":
		return runHostutilPTYTranscript(args[1:])
	// Top-level *-cli and *-usage entry points promoted out of the
	// former `launcher` umbrella so the dispatch table only retains
	// stateless helpers.  Each case delegates to the same handler the
	// helper table used to call; no behavioural change.
	case "auth-cli":
		return cmdHelperAuthCli(args[1:])
	case "policy-cli":
		return cmdHelperPolicyCli(args[1:])
	case "publish-pr-cli":
		return cmdHelperPublishPRCli(args[1:])
	case "session-usage":
		return cmdHelperSessionUsage(args[1:])
	case "session-attach-cli":
		return cmdHelperSessionAttachCli(args[1:])
	case "session-delete-cli":
		return cmdHelperSessionDeleteCli(args[1:])
	case "session-dispatch-cli":
		return cmdHelperSessionDispatchCli(args[1:])
	case "session-logs-cli":
		return cmdHelperSessionLogsCli(args[1:])
	case "session-monitor-cli":
		return cmdHelperSessionMonitorCli(args[1:])
	case "session-send-cli":
		return cmdHelperSessionSendCli(args[1:])
	case "session-stop-cli":
		return cmdHelperSessionStopCli(args[1:])
	case "session-timeline-cli":
		return cmdHelperSessionTimelineCli(args[1:])
	case "session-verify-cli":
		return cmdHelperSessionVerifyCli(args[1:])
	case "session-snapshot-cli":
		return sessionctl.SnapshotMain(args[1:])
	case "session-snapshot-capture-cli":
		return sessionctl.SnapshotCaptureMain(args[1:])
	case "session-fork-cli":
		return sessionctl.ForkMain(args[1:])
	case "session-restore-cli":
		return sessionctl.RestoreMain(args[1:])
	case "session-restore-apply-cli":
		return sessionctl.RestoreApplyMain(args[1:])
	case "session-sign-head":
		return cmdHelperSessionSignHead(args[1:])
	case "runtime-builder-cli":
		return runtimebuilder.Main(args[1:], os.Stdout)
	case "credential-broker-cli":
		return credbroker.Main(args[1:])
	case "support-bundle-cli":
		return cmdHelperSupportBundleCli(args[1:])
	default:
		return usage()
	}
}

// runAdapters dispatches `adapters gen TARGET REPO_ROOT OUTPUT`, which renders
// one generated file from REPO_ROOT/adapters/*/adapter.toml. The
// scripts/generate-adapters-*.sh wrappers own the targets and output paths.
func runAdapters(args []string) error {
	if len(args) != 4 || args[0] != "gen" || adapters.GenTargets[args[1]] == nil {
		targets := strings.Join(slices.Sorted(maps.Keys(adapters.GenTargets)), "|")
		return &cliexit.ExitCodeError{Code: 2, Message: "usage: workcell-hostutil adapters gen <" + targets + "> REPO_ROOT OUTPUT"}
	}
	manifests, err := adapters.LoadManifests(filepath.Join(args[2], "adapters"))
	if err != nil {
		return err
	}
	content, err := adapters.GenTargets[args[1]](manifests)
	if err != nil {
		return err
	}
	parent, output, err := rootio.OpenParentDirectoryNoFollow(args[3])
	if err != nil {
		return err
	}
	defer parent.Close()
	return rootio.WriteFileAtomicAtNoFollow(parent, filepath.Base(output), content, 0o600, ".adapters-gen-")
}

func cmdHelperSupportBundleCli(args []string) error {
	return supportbundle.Run(args, os.Stdout, os.Stderr)
}

// runHostutilPolicy dispatches the absorbed workcell-manage-injection-policy
// CLI surface (scripts/lib/manage_injection_policy callers). This is the
// **manage injection-policy** path: it edits the on-disk injection-policy
// TOML files. Not to be confused with `workcell-hostutil policy-cli`
// below, which is the **`workcell policy <subcommand>`** Go translation
// of the bash policy_main user-shell command (init/show/...).
// authpolicy.Run returns a *cliexit.ExitCodeError directly, so we can
// propagate it without re-wrapping; main()'s typed handler preserves
// the stdout/stderr/exit-code contract.
func runHostutilPolicy(args []string) error {
	return authpolicy.Run("workcell-hostutil policy", args, os.Stdout, os.Stderr)
}

// runHostutilResolveCredentials dispatches the absorbed
// workcell-resolve-credential-sources CLI surface.  authresolve.Run
// writes diagnostics to stderr and returns a *cliexit.ExitCodeError
// directly, so we can propagate it untouched and let main()'s typed
// handler preserve the bash exit-code contract.
func runHostutilResolveCredentials(args []string) error {
	return authresolve.Run(args, os.Stdout, os.Stderr)
}

// runHostutilPTYTranscript dispatches the absorbed
// workcell-pty-transcript CLI surface.  transcript.Run wants the
// raw *os.File for stdin/stdout (it tees PTY output and stamps
// timestamps), so we forward os.Stdin/os.Stdout directly.  Run returns
// a *cliexit.ExitCodeError directly, so we propagate it untouched.
func runHostutilPTYTranscript(args []string) error {
	return transcript.Run("workcell-hostutil pty-transcript", os.Stdin, os.Stdout, os.Stderr, args)
}

func runPath(args []string) error {
	if len(args) == 0 {
		return pathUsage()
	}

	switch args[0] {
	case "home":
		if len(args) != 1 {
			return pathUsage()
		}
		home, err := launcher.RealHome()
		if err != nil {
			return err
		}
		fmt.Println(home)
		return nil
	case "resolve":
		base := ""
		pathArgs := args[1:]
		if len(pathArgs) == 3 && pathArgs[0] == "--base" {
			base = pathArgs[1]
			pathArgs = pathArgs[2:]
		}
		if len(pathArgs) != 1 {
			return pathUsage()
		}
		resolved, err := launcher.CanonicalizePathFrom(pathArgs[0], base)
		if err != nil {
			return err
		}
		fmt.Println(resolved)
		return nil
	default:
		return pathUsage()
	}
}

func runRelease(args []string) error {
	if len(args) == 0 {
		return releaseUsage()
	}

	switch args[0] {
	case "classify-tag":
		if len(args) != 2 {
			return releaseUsage()
		}
		policy, err := release.ClassifyTag(args[1])
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(policy)
	case "publish":
		if len(args) < 6 {
			return releaseUsage()
		}
		const preverifiedOption = "--immutable-releases-preverified-by-hosted-controls="
		if args[4] != preverifiedOption+"true" && args[4] != preverifiedOption+"false" {
			return releaseUsage()
		}
		releaseID, err := release.PublishGitHubRelease(
			context.Background(),
			os.Getenv("GITHUB_REPOSITORY"),
			os.Getenv("GITHUB_TOKEN"),
			args[1],
			release.TagExpectation{ObjectSHA: args[2], PeeledCommitSHA: args[3]},
			release.PublishOptions{ImmutableReleasesPreverifiedByHostedControls: args[4] == preverifiedOption+"true"},
			args[5:],
		)
		if err != nil {
			return err
		}
		fmt.Printf("Uploaded sealed GitHub release assets and published %s (release id %d)\n", args[1], releaseID)
		return nil
	case "bundle-manifest":
		if len(args) != 8 {
			return releaseUsage()
		}
		sourceDateEpoch, err := strconv.ParseInt(args[5], 10, 64)
		if err != nil {
			return fmt.Errorf("parse source_date_epoch: %w", err)
		}
		return release.WriteReleaseBundleManifest(args[1], args[2], args[3], args[4], sourceDateEpoch, args[6], args[7])
	default:
		return releaseUsage()
	}
}

// helperSubcommand describes one workcell-hostutil helper subcommand.
// minArgs and maxArgs count only the args that follow the subcommand
// name; a maxArgs of -1 means unbounded.
//
// PR-FIX-11 renamed this from launcherSubcommand to helperSubcommand
// after every `*-cli`/`*-usage` row was promoted to a top-level
// workcell-hostutil subcommand.  The helper table now holds only
// stateless helpers (cache keys, path math, validators, etc.).
type helperSubcommand struct {
	name    string
	minArgs int
	maxArgs int
	handler func(args []string) error
}

// helperSubcommands returns the dispatch table.  It is a function (not
// a package-level var, and not a sync.OnceValue either — the value
// initializer references helpers that, transitively, call back into
// helperUsage, which reads this table.  Go's package-init analysis
// detects that closure dependency graph and rejects a OnceValue here
// just as it would reject a bare var, so the function form remains
// load-bearing).  The per-dispatch allocation is a few dozen entries
// once per subcommand invocation; cheap enough that the simpler shape
// wins.
func helperSubcommands() []helperSubcommand {
	return []helperSubcommand{
		{"session-suffix", 0, 0, cmdHelperSessionSuffix},
		{"colima-status", 1, 1, cmdHelperColimaStatus},
		{"colima-profile-process-pids", 1, 1, cmdHelperColimaProfileProcessPIDs},
		{"reap-colima-profile-processes", 1, 1, cmdHelperReapColimaProfileProcesses},
		{"validate-colima-status", 3, 3, cmdHelperValidateColimaStatus},
		{"run-host-colima-with-timeout", 1, -1, cmdHelperRunHostColimaWithTimeout},
		{"docker-desktop-context-name", 0, 0, cmdHelperDockerDesktopContextName},
		{"route-profile-docker-command", 1, -1, cmdHelperRouteProfileDockerCommand},
		{"prepare-current-docker-client-plan", 1, -1, cmdHelperPrepareCurrentDockerClientPlan},
		{"cleanup-stale-log-pointers", 1, 1, cmdHelperCleanupStaleLogPointers},
		{"acquire-profile-lock", 2, 2, cmdHelperAcquireProfileLock},
		{"release-profile-lock", 2, 2, cmdHelperReleaseProfileLock},
		{"cleanup-stale-session-audit-dirs", 1, 1, cmdHelperCleanupStaleSessionAuditDirs},
		{"session-record-write", 2, -1, cmdHelperSessionRecordWrite},
		{"session-list", 0, -1, runHelperSessionList},
		{"session-show", 0, -1, runHelperSessionShow},
		{"session-export", 0, -1, runHelperSessionExport},
		{"session-diff-metadata", 0, -1, runHelperSessionDiffMetadata},
		{"session-runtime-metadata", 0, -1, runHelperSessionRuntimeMetadata},
		{"session-container-absent-for-delete", 1, 1, cmdHelperSessionContainerAbsentForDelete},
		{"session-timeline", 0, -1, runHelperSessionTimeline},
		{"audit-digest", 2, -1, cmdHelperAuditDigest},
		{"build-inputs-digest", 1, 1, cmdHelperBuildInputsDigest},
		{"direct-mount-cache-key", 2, 2, cmdHelperDirectMountCacheKey},
		{"publish-session-capture-file", 2, 2, cmdHelperPublishSessionCaptureFile},
		{"ensure-owner-only-directory", 1, 1, cmdHelperEnsureOwnerOnlyDirectory},
		{"clone-session-workspace", 4, 4, cmdHelperCloneSessionWorkspace},
		{"run-in-directory-fd", 1, -1, cmdHelperRunInDirectoryFD},
		{"egress-deny-audit-records", 1, 1, cmdHelperEgressDenyAuditRecords},
		{"credential-broker-audit-records", 1, 1, cmdHelperCredentialBrokerAuditRecords},
		{"credential-broker-plan", 2, 2, cmdHelperCredentialBrokerPlan},
		{"publish-egress-ca", 3, 3, cmdHelperPublishEgressCA},
		{"resolve-host-output-candidate", 1, 1, cmdHelperResolveHostOutputCandidate},
		{"resolve-host-output-directory-candidate", 1, 1, cmdHelperResolveHostOutputDirectoryCandidate},
		{"cleanup-stale-injection-bundles", 1, 1, cmdHelperCleanupStaleInjectionBundles},
		{"manifest-metadata", 1, 1, cmdHelperManifestMetadata},
		{"resolver-metadata", 1, 1, cmdHelperResolverMetadata},
		{"workspace-cache-key", 1, 1, cmdHelperWorkspaceCacheKey},
		{"extract-dockerfile-arg", 2, 2, cmdHelperExtractDockerfileArg},
		{"extract-codex-version", 1, 1, cmdHelperExtractCodexVersion},
		{"validate-security-options", 1, 1, cmdHelperValidateSecurityOptions},
		{"validate-compat-security-options", 1, 1, cmdHelperValidateCompatSecurityOptions},
		{"validate-container-security-options", 1, 1, cmdHelperValidateContainerSecurityOptions},
		{"canonicalize-tool-path", 1, 1, cmdHelperCanonicalizeToolPath},
		{"dedupe-endpoints", 1, 1, cmdHelperDedupeEndpoints},
		{"subtract-endpoints", 2, 2, cmdHelperSubtractEndpoints},
		{"resolve-endpoints", 1, 1, cmdHelperResolveEndpoints},
		{"validate-egress-proxy-allowlist", 1, 1, cmdHelperValidateEgressProxyAllowlist},
		{"support-matrix-eval", 8, 8, cmdHelperSupportMatrixEval},
		{"apple-container-host-check", 3, 3, cmdHelperAppleContainerHostCheck},
		{"docker-engine-daemon-state", 1, 1, cmdHelperDockerEngineDaemonState},
		{"profile-path", 1, -1, cmdHelperProfilePath},
		// PR 23.4 — injection bundle preparation moved into Go.
		{"injection-stage-direct-mounts", 2, 2, cmdHelperInjectionStageDirectMounts},
		{"injection-prepare-bundle", 0, -1, cmdHelperInjectionPrepareBundle},
		// lookup-state-roots takes the two state-root values as
		// positional args (in WORKCELL,COLIMA order) so the bash shim
		// does not need to leak them through env -i to the cleaned
		// host process; bash forwards `${WORKCELL_STATE_ROOT:-} ${COLIMA_STATE_ROOT:-}`
		// directly on the command line.
		{"lookup-state-roots", 2, 2, cmdHelperLookupStateRoots},
	}
}

func runHelper(args []string) error {
	if len(args) == 0 {
		return helperUsage()
	}
	rest := args[1:]
	for _, sub := range helperSubcommands() {
		if sub.name != args[0] {
			continue
		}
		if len(rest) < sub.minArgs {
			return helperUsage()
		}
		if sub.maxArgs >= 0 && len(rest) > sub.maxArgs {
			return helperUsage()
		}
		return sub.handler(rest)
	}
	return helperUsage()
}

func cmdHelperSessionUsage(_ []string) error {
	fmt.Print(sessionctl.UsageText())
	return nil
}

func cmdHelperAuthCli(args []string) error {
	return authpolicy.AuthMain(args)
}

// cmdHelperPolicyCli is the top-level `workcell-hostutil policy-cli`
// entry point for the Go translation of scripts/workcell's policy_main
// bash function — the **user-facing `workcell policy <subcommand>`**
// surface (init, show, etc.). Not to be confused with `workcell-hostutil
// policy` (above), which is the **manage-injection-policy** TOML-editing
// surface absorbed from the former workcell-manage-injection-policy
// binary.  PR-FIX-11 promoted this entry point out of the helper
// dispatch table.
// Usage errors (missing/unknown subcommand, unknown option) exit with
// code 2 to match the bash CLI surface; all other errors propagate to
// main() for the default exit-1 path.
func cmdHelperPolicyCli(args []string) error {
	err := authpolicy.PolicyMain(args)
	if authpolicy.IsPolicyMainUsageError(err) {
		return &cliexit.ExitCodeError{Code: 2}
	}
	return err
}

func cmdHelperPublishPRCli(args []string) error {
	return publishpr.PublishPRMain(args, os.Stdin, os.Stdout, os.Stderr)
}

func cmdHelperSessionTimelineCli(args []string) error {
	return sessionctl.TimelineMain(args)
}

func cmdHelperSessionLogsCli(args []string) error {
	return sessionctl.LogsMain(args)
}

func cmdHelperSessionVerifyCli(args []string) error {
	return sessionctl.VerifyMain(args)
}

func cmdHelperSessionSignHead(args []string) error {
	return sessionctl.SignHeadMain(args)
}

func cmdHelperSessionAttachCli(args []string) error {
	return sessionctl.AttachMain(args)
}

func cmdHelperSessionDeleteCli(args []string) error {
	return sessionctl.DeleteMain(args)
}

func cmdHelperSessionDispatchCli(args []string) error {
	return sessionctl.DispatchMain(args)
}

func cmdHelperSessionMonitorCli(args []string) error {
	return sessionctl.MonitorMain(args)
}

func cmdHelperSessionSendCli(args []string) error {
	return sessionctl.SendMain(args)
}

func cmdHelperSessionStopCli(args []string) error {
	return sessionctl.StopMain(args)
}

func cmdHelperSessionSuffix(_ []string) error {
	value, err := launcher.RandomHex(4)
	if err != nil {
		return err
	}
	fmt.Println(value)
	return nil
}

func cmdHelperSessionContainerAbsentForDelete(args []string) error {
	inventory, err := readHelperInput("container inventory", os.Stdin)
	if err != nil {
		return err
	}
	return sessions.ProveContainerAbsentForDelete(args[0], string(inventory))
}

func cmdHelperColimaStatus(args []string) error {
	input, err := readHelperInput("Colima profile inventory", os.Stdin)
	if err != nil {
		return err
	}
	status, statusErr := launcher.ColimaProfileStatus(input, args[0])
	if statusErr != nil {
		if launcher.IsNoMatch(statusErr) {
			return &cliexit.ExitCodeError{Code: 3, Message: statusErr.Error()}
		}
		return statusErr
	}
	fmt.Println(status)
	return nil
}

func cmdHelperReapColimaProfileProcesses(args []string) error {
	return launcher.ReapColimaProfileProcesses(context.Background(), args[0])
}

func cmdHelperColimaProfileProcessPIDs(args []string) error {
	input, err := readHelperInput("host process inventory", os.Stdin)
	if err != nil {
		return err
	}
	return writeColimaProfileProcessPIDs(os.Stdout, input, args[0])
}

func writeColimaProfileProcessPIDs(output io.Writer, input []byte, profile string) error {
	pids, err := launcher.ColimaProfileProcessPIDs(input, profile)
	if err != nil {
		return err
	}
	for _, pid := range pids {
		if _, err := fmt.Fprintln(output, pid); err != nil {
			return err
		}
	}
	return nil
}

func cmdHelperValidateColimaStatus(args []string) error {
	statusBytes, err := readHelperInput("Colima status output", os.Stdin)
	if err != nil {
		return err
	}
	return launcher.ValidateColimaStatusOutput(string(statusBytes), args[0], args[1], args[2])
}

func readHelperInput(subject string, inputReader io.Reader) ([]byte, error) {
	input, err := io.ReadAll(io.LimitReader(inputReader, maxHelperStdinBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(input)) > maxHelperStdinBytes {
		return nil, fmt.Errorf("%s exceeds %d-byte limit", subject, maxHelperStdinBytes)
	}
	return input, nil
}

func cmdHelperRunHostColimaWithTimeout(args []string) error {
	timeoutSeconds, inv, colimaArgs, err := parseColimaInvocationArgs(args)
	if err != nil {
		return err
	}
	inv.Args = colimaArgs
	code, runErr := launcher.RunHostColimaWithTimeout(timeoutSeconds, inv)
	if runErr != nil {
		return runErr
	}
	if code != 0 {
		return &cliexit.ExitCodeError{Code: code}
	}
	return nil
}

// parseColimaInvocationArgs decodes the `run-host-colima-with-timeout`
// argument vector.  The expected shape is:
//
//	<seconds> [--colima-bin=PATH] [--real-home=DIR] [--colima-home=DIR] [--cwd=DIR] -- COLIMA_ARGS...
//
// All flags are optional; values fall back to the matching environment
// variables (HOST_COLIMA_BIN, REAL_HOME, COLIMA_STATE_ROOT,
// WORKCELL_HOST_COMMAND_CWD) so callers can pick whichever style is
// most convenient.
func parseColimaInvocationArgs(args []string) (int, launcher.HostColimaInvocation, []string, error) {
	if len(args) == 0 {
		return 0, launcher.HostColimaInvocation{}, nil, helperUsage()
	}
	timeoutSeconds, err := strconv.Atoi(args[0])
	if err != nil {
		return 0, launcher.HostColimaInvocation{}, nil, fmt.Errorf("parse timeout seconds: %w", err)
	}
	rest := args[1:]
	inv := launcher.HostColimaInvocation{
		ColimaBin:  os.Getenv("HOST_COLIMA_BIN"),
		RealHome:   os.Getenv("REAL_HOME"),
		ColimaHome: os.Getenv("COLIMA_STATE_ROOT"),
		CWD:        os.Getenv("WORKCELL_HOST_COMMAND_CWD"),
	}
	for len(rest) > 0 {
		arg := rest[0]
		if arg == "--" {
			rest = rest[1:]
			break
		}
		switch {
		case strings.HasPrefix(arg, "--colima-bin="):
			inv.ColimaBin = strings.TrimPrefix(arg, "--colima-bin=")
		case strings.HasPrefix(arg, "--real-home="):
			inv.RealHome = strings.TrimPrefix(arg, "--real-home=")
		case strings.HasPrefix(arg, "--colima-home="):
			inv.ColimaHome = strings.TrimPrefix(arg, "--colima-home=")
		case strings.HasPrefix(arg, "--cwd="):
			inv.CWD = strings.TrimPrefix(arg, "--cwd=")
		default:
			return 0, launcher.HostColimaInvocation{}, nil, helperUsage()
		}
		rest = rest[1:]
	}
	return timeoutSeconds, inv, rest, nil
}

func cmdHelperDockerDesktopContextName(_ []string) error {
	fmt.Println(launcher.DockerDesktopContextName)
	return nil
}

// cmdHelperRouteProfileDockerCommand implements the
// `route-profile-docker-command` helper subcommand.  The bash caller
// passes the provider via --provider and, depending on the provider,
// either --socket-path (colima) or --context-name (docker-desktop).
// On success the env-prefix tokens are emitted to stdout one per line
// so the bash shim can capture them into an array with `mapfile`.  An
// unsupported provider exits with status 1 after printing the bash
// "Unsupported target provider for Docker command routing" diagnostic
// to stderr.
func cmdHelperRouteProfileDockerCommand(args []string) error {
	var provider, socketPath, contextName string
	for _, arg := range args {
		switch {
		case strings.HasPrefix(arg, "--provider="):
			provider = strings.TrimPrefix(arg, "--provider=")
		case strings.HasPrefix(arg, "--socket-path="):
			socketPath = strings.TrimPrefix(arg, "--socket-path=")
		case strings.HasPrefix(arg, "--context-name="):
			contextName = strings.TrimPrefix(arg, "--context-name=")
		default:
			return helperUsage()
		}
	}
	route, err := launcher.RouteProfileDockerCommand(provider, socketPath, contextName)
	if err != nil {
		// Return an ExitCodeError so main()'s single typed handler
		// emits the diagnostic and the right exit code; no direct
		// os.Exit calls outside main().
		return &cliexit.ExitCodeError{Code: 1, Message: err.Error()}
	}
	for _, token := range route.EnvPrefix {
		fmt.Println(token)
	}
	return nil
}

// cmdHelperPrepareCurrentDockerClientPlan implements the
// `prepare-current-docker-client-plan` helper subcommand.  Required
// arg: --backend=BACKEND.  Optional: --context-name=NAME,
// --context-exists=0|1, --context-healthy=0|1 (consulted only for
// docker-desktop).  On success it prints `mode=...` (and, for
// docker-desktop, `context=NAME`) on stdout.  When the docker-desktop
// context check fails the helper exits with status 2 after writing the
// two-line bash diagnostic to stderr, matching the original `exit 2`
// in scripts/workcell.
func cmdHelperPrepareCurrentDockerClientPlan(args []string) error {
	var backend, contextName string
	contextExists := false
	contextHealthy := false
	for _, arg := range args {
		switch {
		case strings.HasPrefix(arg, "--backend="):
			backend = strings.TrimPrefix(arg, "--backend=")
		case strings.HasPrefix(arg, "--context-name="):
			contextName = strings.TrimPrefix(arg, "--context-name=")
		case arg == "--context-exists=1":
			contextExists = true
		case arg == "--context-exists=0":
			contextExists = false
		case arg == "--context-healthy=1":
			contextHealthy = true
		case arg == "--context-healthy=0":
			contextHealthy = false
		default:
			return helperUsage()
		}
	}
	plan, err := launcher.PrepareCurrentDockerClientPlan(backend, contextName, contextExists, contextHealthy)
	if err != nil {
		var planErr *launcher.PrepareDockerClientPlanError
		if errors.As(err, &planErr) {
			// Bash original exits 2 on docker-desktop context
			// failures; route through ExitCodeError so main() can
			// own the exit while the rest of the helper stays in
			// Go-error idiom.
			return &cliexit.ExitCodeError{Code: 2, Message: planErr.Error()}
		}
		return err
	}
	fmt.Printf("mode=%s\n", plan.Mode)
	if plan.ContextName != "" {
		fmt.Printf("context=%s\n", plan.ContextName)
	}
	return nil
}

func cmdHelperCleanupStaleLogPointers(args []string) error {
	return hoststate.CleanupStaleLatestLogPointers(args[0])
}

func cmdHelperAcquireProfileLock(args []string) error {
	pid, err := strconv.Atoi(args[1])
	if err != nil {
		return fmt.Errorf("parse pid: %w", err)
	}
	acquired, err := launcher.AcquireProfileLock(args[0], pid)
	if err != nil {
		return err
	}
	if acquired {
		fmt.Println("1")
	} else {
		fmt.Println("0")
	}
	return nil
}

func cmdHelperReleaseProfileLock(args []string) error {
	pid, err := strconv.Atoi(args[1])
	if err != nil {
		return fmt.Errorf("parse pid: %w", err)
	}
	if err := launcher.ReleaseProfileLock(args[0], pid); err != nil {
		if errors.Is(err, launcher.ErrProfileLockTransitionBusy) {
			fmt.Println("0")
			return nil
		}
		return err
	}
	fmt.Println("1")
	return nil
}

func cmdHelperCleanupStaleSessionAuditDirs(args []string) error {
	return hoststate.CleanupStaleSessionAuditDirs(args[0])
}

func cmdHelperSessionRecordWrite(args []string) error {
	updates := map[string]string{}
	for _, pair := range args[1:] {
		key, value, ok := strings.Cut(pair, "=")
		if !ok || key == "" {
			return fmt.Errorf("invalid session record update %q", pair)
		}
		updates[key] = value
	}
	return sessions.WriteSessionRecord(args[0], updates)
}

func cmdHelperAuditDigest(args []string) error {
	fmt.Println(hoststate.AuditRecordDigest(args[0], args[1], args[2:]))
	return nil
}

func cmdHelperBuildInputsDigest(args []string) error {
	value, err := hoststate.BuildInputsDigest(args[0])
	if err != nil {
		return err
	}
	fmt.Println(value)
	return nil
}

func cmdHelperDirectMountCacheKey(args []string) error {
	fmt.Println(hoststate.DirectMountCacheKey(args[0], args[1]))
	return nil
}

func cmdHelperPublishSessionCaptureFile(args []string) error {
	return hoststate.PublishSessionCaptureFile(args[0], args[1])
}

func cmdHelperEnsureOwnerOnlyDirectory(args []string) error {
	return hoststate.EnsureOwnerOnlyDirectory(args[0])
}

func cmdHelperResolveHostOutputCandidate(args []string) error {
	value, err := hoststate.ResolveHostOutputCandidate(args[0])
	if err != nil {
		return err
	}
	fmt.Println(value)
	return nil
}

func cmdHelperResolveHostOutputDirectoryCandidate(args []string) error {
	value, err := hoststate.ResolveHostOutputDirectoryCandidate(args[0])
	if err != nil {
		return err
	}
	fmt.Println(value)
	return nil
}

func cmdHelperCleanupStaleInjectionBundles(args []string) error {
	return hoststate.CleanupStaleInjectionBundles(args[0])
}

func cmdHelperManifestMetadata(args []string) error {
	lines, err := hoststate.ManifestMetadataLines(args[0])
	if err != nil {
		return err
	}
	for _, line := range lines {
		fmt.Println(line)
	}
	return nil
}

func cmdHelperResolverMetadata(args []string) error {
	lines, err := hoststate.ResolverMetadataLines(args[0])
	if err != nil {
		return err
	}
	for _, line := range lines {
		fmt.Println(line)
	}
	return nil
}

func cmdHelperWorkspaceCacheKey(args []string) error {
	value, err := hoststate.WorkspaceCacheKey(args[0])
	if err != nil {
		return err
	}
	fmt.Println(value)
	return nil
}

func cmdHelperExtractCodexVersion(args []string) error {
	value, err := launcher.ExtractCodexVersion(args[0])
	if err != nil {
		return err
	}
	fmt.Println(value)
	return nil
}

func cmdHelperExtractDockerfileArg(args []string) error {
	value, err := launcher.ExtractDockerfileArg(args[0], args[1])
	if err != nil {
		return err
	}
	fmt.Println(value)
	return nil
}

func cmdHelperValidateSecurityOptions(args []string) error {
	return launcher.ValidateSecurityOptions(args[0])
}

func cmdHelperValidateCompatSecurityOptions(args []string) error {
	return launcher.ValidateCompatSecurityOptions(args[0])
}

func cmdHelperValidateContainerSecurityOptions(args []string) error {
	return launcher.ValidateContainerSecurityOptions(args[0])
}

func cmdHelperCanonicalizeToolPath(args []string) error {
	value, err := launcher.CanonicalizeToolPath(args[0])
	if err != nil {
		return err
	}
	fmt.Println(value)
	return nil
}

func cmdHelperDedupeEndpoints(args []string) error {
	fmt.Println(launcher.DedupeEndpointList(args[0]))
	return nil
}

func cmdHelperSubtractEndpoints(args []string) error {
	fmt.Println(launcher.SubtractEndpointList(args[0], args[1]))
	return nil
}

// cmdHelperValidateEgressProxyAllowlist applies the proxy's own allowlist
// parser, so --egress-proxy fails before launch on a set the proxy rejects.
// cmdHelperValidateEgressProxyAllowlist refuses an endpoint list the proxy
// cannot route and prints the rest as canonical host:port lines, the form the
// launcher makes the agent's host aliases from.
func cmdHelperValidateEgressProxyAllowlist(args []string) error {
	return writeEgressProxyEndpoints(os.Stdout, args[0])
}

func writeEgressProxyEndpoints(w io.Writer, list string) error {
	allowlist, err := egressproxy.ParseAllowlist(list, "--egress-proxy allowlist")
	if err != nil {
		return err
	}
	for _, endpoint := range allowlist.Endpoints() {
		if _, err := fmt.Fprintln(w, endpoint); err != nil {
			return err
		}
	}
	return nil
}

// cmdHelperEgressDenyAuditRecords prints the audit records for a saved deny
// log, one per line, after the whole log is read and checked.
func cmdHelperEgressDenyAuditRecords(args []string) error {
	return writeEgressDenyAuditRecords(os.Stdout, args[0])
}

func writeEgressDenyAuditRecords(w io.Writer, path string) error {
	log, err := rootio.ReadFileNoFollow(path, "egress deny log", egressproxy.MaxDenyLogBytes)
	if err != nil {
		return err
	}
	_, err = io.WriteString(w, strings.Join(egressproxy.DenyAuditRecords(log), "\n")+"\n")
	return err
}

// cmdHelperCredentialBrokerAuditRecords prints the audit records for a saved
// credential broker ledger, one per line, after the whole ledger is read.
func cmdHelperCredentialBrokerAuditRecords(args []string) error {
	return writeCredentialBrokerAuditRecords(os.Stdout, args[0])
}

func writeCredentialBrokerAuditRecords(w io.Writer, path string) error {
	parent, cleaned, err := rootio.OpenParentDirectoryNoFollow(path)
	if err != nil {
		return err
	}
	defer parent.Close()
	ledger, err := rootio.OpenRegularFileAtNoFollow(parent, filepath.Base(cleaned), "credential broker ledger")
	if err != nil {
		return err
	}
	defer ledger.Close()
	records, err := credbroker.LedgerAuditRecords(ledger)
	if err != nil {
		return err
	}
	_, err = io.WriteString(w, strings.Join(records, "\n")+"\n")
	return err
}

// cmdHelperCredentialBrokerPlan prints the egress proxy rules and broker
// sources for a bundle: BUNDLE_ROOT PLACEHOLDER.
func cmdHelperCredentialBrokerPlan(args []string) error {
	plan, err := injection.CredentialBrokerPlan(args[0], args[1])
	if err != nil {
		return err
	}
	_, err = io.WriteString(os.Stdout, plan)
	return err
}

// cmdHelperPublishEgressCA checks the session CA from the sidecar and
// publishes it, and the system roots with it, into the bundle: CA_FILE
// ROOTS_FILE BUNDLE_ROOT.
func cmdHelperPublishEgressCA(args []string) error {
	return injection.PublishEgressCA(args[0], args[1], args[2])
}

func cmdHelperResolveEndpoints(args []string) error {
	lines, err := launcher.ResolveEndpoints(args[0])
	if err != nil {
		return err
	}
	for _, line := range lines {
		fmt.Println(line)
	}
	return nil
}

func cmdHelperSupportMatrixEval(args []string) error {
	result, err := supportmatrix.Evaluate(args[0], supportmatrix.Query{
		HostOS:               args[1],
		HostArch:             args[2],
		HostDistro:           args[3],
		HostDistroVersion:    args[4],
		TargetKind:           args[5],
		TargetProvider:       args[6],
		TargetAssuranceClass: args[7],
	})
	if err != nil {
		return err
	}
	for _, line := range supportmatrix.MetadataLines(result) {
		fmt.Println(line)
	}
	return nil
}

// cmdHelperAppleContainerHostCheck runs the apple-container host guard on the
// launcher host facts (HOST_OS HOST_ARCH MACOS_PRODUCT_VERSION) and fails with
// the guard reason.
func cmdHelperAppleContainerHostCheck(args []string) error {
	return applecontainer.CheckHost(args[0], args[1], args[2])
}

// cmdHelperDockerEngineDaemonState prints reachable when the root-owned Docker
// Engine socket at args[0] answers the Docker ping, else unreachable.  It is
// the --doctor probe of the docker-engine preview target and launches nothing.
func cmdHelperDockerEngineDaemonState(args []string) error {
	fmt.Println(dockerengine.DaemonState(args[0], dockerengine.RootUID, dockerengine.ProbeTimeout))
	return nil
}

// cmdHelperProfilePath dispatches the profile-path umbrella
// subcommand.  Each kind exposes a thin, byte-identical replacement for
// the matching scripts/workcell profile_* helper.
//
// Usage forms:
//
//	profile-path dir          STATE_ROOT PROFILE
//	profile-path lima-dir     STATE_ROOT PROFILE
//	profile-path disk-dir     STATE_ROOT PROFILE
//	profile-path store-path   STATE_ROOT PROFILE
//	profile-path target-state-dir          TARGET_STATE_ROOT TARGET_KIND TARGET_PROVIDER PROFILE
//	profile-path audit-log                 TARGET_STATE_ROOT TARGET_KIND TARGET_PROVIDER PROFILE
//	profile-path legacy-audit-log          STATE_ROOT PROFILE
//	profile-path sessions-dir              TARGET_STATE_ROOT TARGET_KIND TARGET_PROVIDER PROFILE
//	profile-path legacy-sessions-dir       STATE_ROOT PROFILE
//	profile-path lock-dir                  WORKCELL_STATE_ROOT TARGET_KIND TARGET_PROVIDER PROFILE
//	profile-path latest-log-pointer        TARGET_STATE_ROOT TARGET_KIND TARGET_PROVIDER PROFILE KIND
//	profile-path legacy-latest-log-pointer STATE_ROOT PROFILE KIND
//	profile-path colima-config             STATE_ROOT PROFILE
func cmdHelperProfilePath(args []string) error {
	kind := args[0]
	rest := args[1:]
	value, err := dispatchProfilePath(kind, rest)
	if err != nil {
		if errors.Is(err, hoststate.ErrUnsupportedLogPointerKind) {
			return &cliexit.ExitCodeError{Code: 2, Message: err.Error()}
		}
		var keyErr *hoststate.InvalidStateKeyError
		if errors.As(err, &keyErr) {
			msg := keyErr.Error()
			if keyErr.Hint != "" {
				msg = fmt.Sprintf("%s\n%s", msg, keyErr.Hint)
			}
			return &cliexit.ExitCodeError{Code: 2, Message: msg}
		}
		return err
	}
	fmt.Println(value)
	return nil
}

func dispatchProfilePath(kind string, args []string) (string, error) {
	expect := func(n int) error {
		if len(args) != n {
			return fmt.Errorf("profile-path %s expects %d args, got %d", kind, n, len(args))
		}
		return nil
	}
	switch kind {
	case "dir":
		if err := expect(2); err != nil {
			return "", err
		}
		return hoststate.ProfileDir(args[0], args[1])
	case "lima-dir":
		if err := expect(2); err != nil {
			return "", err
		}
		return hoststate.ProfileLimaDir(args[0], args[1])
	case "disk-dir":
		if err := expect(2); err != nil {
			return "", err
		}
		return hoststate.ProfileDiskDir(args[0], args[1])
	case "store-path":
		if err := expect(2); err != nil {
			return "", err
		}
		return hoststate.ProfileStorePath(args[0], args[1])
	case "target-state-dir":
		if err := expect(4); err != nil {
			return "", err
		}
		return hoststate.ProfileTargetStateDir(args[0], args[1], args[2], args[3])
	case "audit-log":
		if err := expect(4); err != nil {
			return "", err
		}
		return hoststate.ProfileAuditLogPath(args[0], args[1], args[2], args[3])
	case "legacy-audit-log":
		if err := expect(2); err != nil {
			return "", err
		}
		return hoststate.LegacyProfileAuditLogPath(args[0], args[1])
	case "sessions-dir":
		if err := expect(4); err != nil {
			return "", err
		}
		return hoststate.ProfileSessionsDirPath(args[0], args[1], args[2], args[3])
	case "legacy-sessions-dir":
		if err := expect(2); err != nil {
			return "", err
		}
		return hoststate.LegacyProfileSessionsDirPath(args[0], args[1])
	case "lock-dir":
		if err := expect(4); err != nil {
			return "", err
		}
		return hoststate.ProfileLockDirPath(args[0], args[1], args[2], args[3])
	case "latest-log-pointer":
		if err := expect(5); err != nil {
			return "", err
		}
		return hoststate.ProfileLatestLogPointerPath(args[0], args[1], args[2], args[3], args[4])
	case "legacy-latest-log-pointer":
		if err := expect(3); err != nil {
			return "", err
		}
		return hoststate.LegacyProfileLatestLogPointerPath(args[0], args[1], args[2])
	case "colima-config":
		if err := expect(2); err != nil {
			return "", err
		}
		return hoststate.ProfileColimaConfigPath(args[0], args[1])
	default:
		return "", fmt.Errorf("unknown profile-path kind: %s", kind)
	}
}

// cmdHelperInjectionStageDirectMounts is the helper subcommand entry
// point for the PR 23.4 Go translation of prepare_injection_direct_mounts.
// It accepts BUNDLE_ROOT and MOUNT_SPEC_PATH and prints one "-v" argument
// pair per output line so bash can split it back into the DIRECT_SOURCE_MOUNTS
// array.
func cmdHelperInjectionStageDirectMounts(args []string) error {
	dockerArgs, err := injection.StageDirectMounts(args[0], args[1])
	if err != nil {
		return err
	}
	for _, arg := range dockerArgs {
		fmt.Println(arg)
	}
	return nil
}

// cmdHelperInjectionPrepareBundle is the helper subcommand entry point
// for the PR 23.4 Go translation of prepare_injection_bundle.  It reads the
// bash globals from CLI flags, executes the full pipeline in-process, and
// prints KEY=VALUE lines (one per bash global) so the shim can re-export
// them via a read loop.  FormatBundleResultForShell is fail-closed: if
// any value carries a forbidden control char we propagate the error and
// emit nothing so bash never re-imports a partial plan.
func cmdHelperInjectionPrepareBundle(args []string) error {
	opts, err := parsePrepareBundleArgs(args)
	if err != nil {
		return err
	}
	result, err := injection.PrepareBundle(*opts)
	if err != nil {
		return err
	}
	formatted, err := injection.FormatBundleResultForShell(result)
	if err != nil {
		return err
	}
	fmt.Print(formatted)
	return nil
}

// cmdHelperLookupStateRoots is the helper subcommand entry point
// that scripts/workcell::session_lookup_root_args shells out to so the
// bash↔Go state-root contract has a single Go owner.  The two roots
// arrive as positional args in (workcell, colima) order rather than as
// env vars because go_hostutil routes through run_clean_host_command,
// which strips the process env via env -i.  Each non-empty value is
// emitted on its own line as a ready-to-consume `--root=PATH` token.
func cmdHelperLookupStateRoots(args []string) error {
	lines, err := stateroot.FormatRootArgs(args[0], args[1])
	if err != nil {
		return &cliexit.ExitCodeError{Code: 2, Message: err.Error()}
	}
	for _, line := range lines {
		fmt.Println(line)
	}
	return nil
}

func parsePrepareBundleArgs(args []string) (*injection.PrepareBundleOptions, error) {
	opts := &injection.PrepareBundleOptions{ProcessPID: os.Getpid()}
	seen := map[string]bool{}
	for _, arg := range args {
		key, value, ok := strings.Cut(arg, "=")
		if !ok {
			return nil, fmt.Errorf("expected KEY=VALUE, got %q", arg)
		}
		// A repeated flag is refused, so a later value cannot undo an earlier
		// one, such as --broker-credentials=0 after --broker-credentials=1.
		if seen[key] {
			return nil, fmt.Errorf("duplicate flag: %s", key)
		}
		seen[key] = true
		switch key {
		case "--agent":
			opts.Agent = value
		case "--mode":
			opts.Mode = value
		case "--workspace":
			opts.WorkspacePath = value
		case "--policy":
			opts.PolicyPath = value
		case "--use-default-policy":
			opts.UseDefaultPolicy = value == "1" || value == "true"
		case "--auth-status":
			opts.AuthStatus = value == "1" || value == "true"
		case "--doctor":
			opts.Doctor = value == "1" || value == "true"
		case "--inspect":
			opts.Inspect = value == "1" || value == "true"
		case "--dry-run":
			opts.DryRun = value == "1" || value == "true"
		case "--prepare-only":
			opts.PrepareOnly = value == "1" || value == "true"
		case "--broker-credentials":
			opts.BrokerCredentials = value == "1" || value == "true"
		case "--synthetic-codex-auth":
			opts.SelfStagingProbeSyntheticCodexAuth = value == "1" || value == "true"
		case "--synthetic-claude-export":
			opts.SelfStagingProbeSyntheticClaudeExport = value == "1" || value == "true"
		case "--real-home":
			opts.RealHome = value
		case "--bundle-parent":
			opts.BundleParentOverride = value
		case "--pid":
			pid, err := strconv.Atoi(value)
			if err != nil {
				return nil, fmt.Errorf("invalid --pid: %v", err)
			}
			opts.ProcessPID = pid
		default:
			return nil, fmt.Errorf("unknown flag: %s", key)
		}
	}
	return opts, nil
}

// The top-level and per-group usage helpers return an ExitCodeError with
// Code 2 so usage/precondition failures exit 2 across every workcell Go CLI
// (workcell-citools, -runtimeutil, and the delegated -hostutil subcommands
// already do); previously these returned plain errors and collapsed to the
// exit-1 fallback, an intra-binary inconsistency (D8).
func usageMessage() string {
	return "usage: workcell-hostutil <adapters|path|release|helper|policy|resolve-credentials|pty-transcript|auth-cli|policy-cli|publish-pr-cli|runtime-builder-cli|session-usage|session-attach-cli|session-delete-cli|session-dispatch-cli|session-logs-cli|session-monitor-cli|session-send-cli|session-stop-cli|session-timeline-cli|session-verify-cli|session-snapshot-cli|session-snapshot-capture-cli|session-fork-cli|session-restore-cli|session-restore-apply-cli|session-sign-head|support-bundle-cli|credential-broker-cli> [args...]"
}

func usage() error {
	return &cliexit.ExitCodeError{Code: 2, Message: usageMessage()}
}

func pathUsage() error {
	return &cliexit.ExitCodeError{Code: 2, Message: "usage: workcell-hostutil path <home|resolve> [--base DIR] [PATH]"}
}

func releaseUsage() error {
	return &cliexit.ExitCodeError{Code: 2, Message: `usage: workcell-hostutil release COMMAND [args...]
commands:
  classify-tag TAG
  publish TAG TAG_OBJECT_SHA PEELED_COMMIT_SHA --immutable-releases-preverified-by-hosted-controls=true|false ASSET...
  bundle-manifest OUTPUT ARCHIVE_REF BUNDLE_NAME BUNDLE_PREFIX SOURCE_DATE_EPOCH BUNDLE_SHA256 CHECKSUMS_SHA256`}
}

func helperUsage() error {
	subs := helperSubcommands()
	names := make([]string, 0, len(subs))
	for _, sub := range subs {
		names = append(names, sub.name)
	}
	return &cliexit.ExitCodeError{Code: 2, Message: fmt.Sprintf("usage: workcell-hostutil helper <%s> [args...]", strings.Join(names, "|"))}
}

func parseSessionRoots(args []string) ([]string, []string, error) {
	if len(args) == 0 {
		return nil, nil, helperUsage()
	}

	if strings.HasPrefix(args[0], "--root=") {
		roots := make([]string, 0, len(args))
		for len(args) > 0 && strings.HasPrefix(args[0], "--root=") {
			root := strings.TrimPrefix(args[0], "--root=")
			if root == "" {
				return nil, nil, helperUsage()
			}
			roots = append(roots, root)
			args = args[1:]
		}
		if len(roots) == 0 {
			return nil, nil, helperUsage()
		}
		return roots, args, nil
	}

	return []string{args[0]}, args[1:], nil
}

// parseSessionRootsSingle parses session roots and requires exactly one
// trailing positional argument (the session id), returning helperUsage on any
// shape violation.
func parseSessionRootsSingle(args []string) ([]string, string, error) {
	roots, rest, err := parseSessionRoots(args)
	if err != nil {
		return nil, "", err
	}
	if len(rest) != 1 {
		return nil, "", helperUsage()
	}
	return roots, rest[0], nil
}

func runHelperSessionList(args []string) error {
	roots, rest, err := parseSessionRoots(args)
	if err != nil {
		return err
	}

	format := "lines"
	verbose := false
	parallel := false
	opts := sessions.SessionListOptions{}
	for _, arg := range rest {
		switch {
		case arg == "--json":
			format = "json"
		case arg == "--verbose":
			verbose = true
		case arg == "--parallel":
			parallel = true
		case strings.HasPrefix(arg, "--workspace="):
			opts.Workspace = strings.TrimPrefix(arg, "--workspace=")
		case strings.HasPrefix(arg, "--profile="):
			opts.Profile = strings.TrimPrefix(arg, "--profile=")
		default:
			return helperUsage()
		}
	}
	selected := 0
	for _, on := range []bool{format == "json", verbose, parallel} {
		if on {
			selected++
		}
	}
	if selected > 1 {
		return fmt.Errorf("session-list accepts at most one of --json, --verbose, or --parallel")
	}

	records, err := sessions.ListSessionRecordsInRoots(roots, opts)
	if err != nil {
		return err
	}
	if parallel {
		for _, line := range sessions.SessionParallelInventoryLines(sessions.GroupParallelSessions(records)) {
			fmt.Println(line)
		}
		return nil
	}
	if format == "json" {
		content, err := json.MarshalIndent(records, "", "  ")
		if err != nil {
			return err
		}
		fmt.Printf("%s\n", content)
		return nil
	}
	for _, record := range records {
		if verbose {
			fmt.Printf(
				"%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
				record.SessionID,
				record.Status,
				sessions.SessionDisplayLiveStatus(record),
				sessions.SessionControlMode(record),
				record.Agent,
				record.Mode,
				record.Profile,
				sessions.SessionTargetSummary(record),
				record.TargetAssuranceClass,
				record.WorkspaceTransport,
				sessions.SessionDisplayGitBranch(record),
				sessions.SessionDisplayWorktree(record),
				record.StartedAt,
				sessions.SessionAssuranceSummary(record),
				sessions.SessionDisplayWorkspace(record),
			)
			continue
		}
		fmt.Printf(
			"%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			record.SessionID,
			record.Status,
			sessions.SessionDisplayLiveStatus(record),
			sessions.SessionControlMode(record),
			record.Agent,
			record.Mode,
			record.Profile,
			record.StartedAt,
			sessions.SessionAssuranceSummary(record),
			sessions.SessionDisplayWorkspace(record),
		)
	}
	return nil
}

func runHelperSessionShow(args []string) error {
	roots, rest, err := parseSessionRoots(args)
	if err != nil {
		return err
	}
	if len(rest) < 1 || len(rest) > 2 {
		return helperUsage()
	}

	format := "json"
	for _, arg := range rest[1:] {
		if arg != "--text" {
			return helperUsage()
		}
		format = "text"
	}
	record, err := sessions.FindSessionRecordInRoots(roots, rest[0])
	if err != nil {
		return err
	}
	if format == "text" {
		for _, line := range sessions.SessionShowLines(record) {
			fmt.Println(line)
		}
		return nil
	}
	content, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	fmt.Printf("%s\n", content)
	return nil
}

// runHelperSessionExport renders `workcell session export`. It accepts two
// leading launcher-supplied flags before the session roots: --format=<json|ocsf>
// selects the output shape (default json, the existing SessionExport indent-JSON)
// and --real-home=<dir> supplies the operator home used as the OCSF redaction
// root. Both are stripped here so the remaining args keep the roots+id shape
// parseSessionRootsSingle expects.
func runHelperSessionExport(args []string) error {
	format := "json"
	realHome := ""
	for len(args) > 0 {
		if v, ok := strings.CutPrefix(args[0], "--format="); ok {
			format = v
		} else if v, ok := strings.CutPrefix(args[0], "--real-home="); ok {
			realHome = v
		} else {
			break
		}
		args = args[1:]
	}

	switch format {
	case "json", "ocsf":
	default:
		return &cliexit.ExitCodeError{Code: 2, Message: fmt.Sprintf("Unsupported session export format: %s", format)}
	}

	roots, id, err := parseSessionRootsSingle(args)
	if err != nil {
		return err
	}

	exported, err := sessions.ExportSessionRecordInRoots(roots, id)
	if err != nil {
		return err
	}

	if format == "ocsf" {
		events, err := ocsf.Export(exported, ocsf.Options{Home: realHome})
		if err != nil {
			return err
		}
		return ocsf.WriteJSONL(os.Stdout, events)
	}

	content, err := json.MarshalIndent(exported, "", "  ")
	if err != nil {
		return err
	}
	fmt.Printf("%s\n", content)
	return nil
}

func runHelperSessionDiffMetadata(args []string) error {
	roots, id, err := parseSessionRootsSingle(args)
	if err != nil {
		return err
	}

	record, err := sessions.FindSessionRecordInRoots(roots, id)
	if err != nil {
		return err
	}
	for _, line := range sessions.SessionDiffMetadataLines(record) {
		fmt.Println(line)
	}
	return nil
}

func runHelperSessionRuntimeMetadata(args []string) error {
	roots, id, err := parseSessionRootsSingle(args)
	if err != nil {
		return err
	}

	record, recordPath, err := sessions.FindSessionRecordWithPathInRoots(roots, id)
	if err != nil {
		return err
	}
	for _, line := range sessions.SessionRuntimeMetadataLines(record) {
		fmt.Println(line)
	}
	fmt.Printf("record_path=%s\n", recordPath)
	return nil
}

func runHelperSessionTimeline(args []string) error {
	roots, id, err := parseSessionRootsSingle(args)
	if err != nil {
		return err
	}

	lines, err := sessions.SessionTimelineRecordsInRoots(roots, id)
	if err != nil {
		return err
	}
	for _, line := range lines {
		fmt.Println(line)
	}
	return nil
}
