// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package remotevm

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/omkhar/workcell/internal/providerid"
)

// SessionRun holds the launcher values of a remote_vm session run. The
// renderer owns every other flag of the run.
type SessionRun struct {
	// User is the numeric uid:gid that the session runs as on the guest. It
	// must own the materialized workspace there, and it is not root.
	User string
	// Memory is the container memory limit, in the form of the launcher
	// --container-memory option, for example 4g.
	Memory string
	// CPUs is the container CPU limit. Empty leaves it unmanaged.
	CPUs string
	// Autonomy is yolo or prompt. Empty keeps the default of the image.
	Autonomy string
	// Args are the words after the image. The image entrypoint passes them to
	// the agent; empty starts the agent with no arguments.
	Args []string
}

// sessionModes are the launcher modes, as validate_mode_name in
// scripts/workcell accepts them.
var sessionModes = []string{"strict", "development", "build", "breakglass"}

var (
	// numericUserPattern keeps the user one numeric uid:gid with a uid that is
	// not 0, so it cannot add an option to the /run/workcell tmpfs that names
	// it, and a readonly run does not run as root.
	numericUserPattern = regexp.MustCompile(`^[1-9][0-9]{0,9}:[0-9]{1,10}$`)
	// memoryLimitPattern is validate_container_memory_value in scripts/workcell
	// with a limit that is not 0, which docker reads as no limit.
	memoryLimitPattern = regexp.MustCompile(`^0*[1-9][0-9]*([kKmMgGtTpP][iI]?[bB]?)?$`)
	// cpuLimitPattern is validate_positive_decimal in scripts/workcell.
	cpuLimitPattern = regexp.MustCompile(`^[0-9]+([.][0-9]+)?$`)
)

// checkedRunArgv renders the run argv of req and checks it with the rules of
// the guest, for a guest workspace under bindRoot. The guest applies the same
// check, so a renderer that drifts from it fails here, before a broker starts.
func checkedRunArgv(req StartSessionRequest, sessionID, imageRef, bindRoot string) ([]string, error) {
	argv, err := renderRunArgv(sessionID, req.Agent, req.Mode, imageRef, req.Materialization.MaterializedWorkspace, req.Run)
	if err != nil {
		return nil, err
	}
	if err := checkRunArgv(argv, imageRef, sessionID, bindRoot); err != nil {
		return nil, err
	}
	return argv, nil
}

// renderRunArgv returns the detached docker run argv of a session, after the
// docker binary, in the form that checkRunArgv accepts: each option is one
// --flag=value word, the workspace is a --mount bind, and no egress proxy
// sidecar runs, because the guest floor is the egress control. The flags
// follow the readonly run of scripts/workcell: a mutable run needs
// --cap-add, which the guest refuses. The run binds only workspace, the
// guest path of the materialized workspace.
func renderRunArgv(sessionID, agent, mode, imageRef, workspace string, run SessionRun) ([]string, error) {
	name, err := sessionContainerName(sessionID)
	if err != nil {
		return nil, err
	}
	switch {
	case !providerid.IsValid(agent):
		return nil, fmt.Errorf("agent %q is not a Workcell provider", agent)
	case !slices.Contains(sessionModes, mode):
		return nil, fmt.Errorf("mode %q must be one of %s", mode, strings.Join(sessionModes, " "))
	case imageRef == "" || strings.HasPrefix(imageRef, "-") || strings.ContainsAny(imageRef, " \t\n\x00"):
		return nil, fmt.Errorf("image ref %q must be one word that does not start with -", imageRef)
	case !filepath.IsAbs(workspace) || filepath.Clean(workspace) != workspace || strings.ContainsAny(workspace, ",\"'") || strings.ContainsFunc(workspace, unicode.IsControl):
		// A comma, a quote, or a line break would end the source field of the
		// --mount value, which docker reads as CSV.
		return nil, fmt.Errorf("guest workspace %q must be a clean absolute path with no comma, quote, or control character", workspace)
	case !numericUserPattern.MatchString(run.User):
		return nil, fmt.Errorf("session user %q must be a numeric uid:gid with a uid that is not 0", run.User)
	case !memoryLimitPattern.MatchString(run.Memory):
		return nil, fmt.Errorf("session memory limit %q is not a positive container memory value", run.Memory)
	case run.CPUs != "" && (!cpuLimitPattern.MatchString(run.CPUs) || strings.Trim(run.CPUs, "0.") == ""):
		return nil, fmt.Errorf("session CPU limit %q must be a positive decimal", run.CPUs)
	case run.Autonomy != "" && run.Autonomy != "yolo" && run.Autonomy != "prompt":
		return nil, fmt.Errorf("session autonomy %q must be yolo or prompt", run.Autonomy)
	}
	uid, gid, _ := strings.Cut(run.User, ":")
	// A detached run has no --init: the detached stdin wrapper of the image
	// supervises the agent as PID 1, as in a detached local session.
	argv := []string{
		"run", "--detach", "--interactive", "--tty",
		"--name=" + name,
		"--security-opt=no-new-privileges:true",
		"--cap-drop=ALL",
		"--pids-limit=1024",
		"--memory=" + run.Memory,
		"--network=bridge",
		"--read-only",
		"--tmpfs=/tmp:nosuid,nodev,noexec,size=1g,mode=1777",
		"--tmpfs=/run:nosuid,nodev,size=64m,mode=755",
		"--tmpfs=/state:exec,nosuid,nodev,size=1g,mode=1777",
		"--tmpfs=/run/workcell:nosuid,nodev,size=4m,mode=755,uid=" + uid + ",gid=" + gid,
		"--user=" + run.User,
		"--workdir=/workspace",
		"--mount=type=bind,source=" + workspace + ",target=/workspace",
	}
	if run.CPUs != "" {
		argv = append(argv, "--cpus="+run.CPUs)
	}
	env := []string{
		"AGENT_NAME=" + agent,
		"CODEX_PROFILE=" + mode,
		"WORKCELL_MODE=" + mode,
		"WORKCELL_CONTAINER_MUTABILITY=readonly",
		"WORKCELL_SESSION_ASSURANCE_INITIAL=" + SessionAssurance,
		"HOME=/state/agent-home",
		"CODEX_HOME=/state/agent-home/.codex",
		"COPILOT_HOME=/state/agent-home/.copilot",
		"COPILOT_CACHE_HOME=/state/agent-home/.cache/github-copilot",
		"WORKCELL_RUNTIME=1",
		"TMPDIR=/state/tmp",
		"WORKSPACE=/workspace",
		"USER=agent",
		"LOGNAME=agent",
		"WORKCELL_DETACHED_STDIN_PATH=/state/tmp/workcell/session-stdin",
	}
	if run.Autonomy != "" {
		env = append(env, "WORKCELL_AGENT_AUTONOMY="+run.Autonomy)
	}
	for _, value := range env {
		argv = append(argv, "--env="+value)
	}
	return slices.Concat(argv, []string{imageRef}, run.Args), nil
}
