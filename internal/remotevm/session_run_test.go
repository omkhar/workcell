// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package remotevm

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// testRunWorkspace makes the guest workspace of materialization m1 under a
// new materializations root, and returns the root and the workspace.
func testRunWorkspace(t *testing.T) (string, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "materializations")
	workspace := filepath.Join(root, "m1", MaterializedWorktree)
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	return root, workspace
}

func TestRenderRunArgvRendersTheReadonlySessionRun(t *testing.T) {
	t.Parallel()

	root, workspace := testRunWorkspace(t)
	run := SessionRun{User: "1000:1001", Memory: "4g", CPUs: "2.5", Autonomy: "prompt", Args: []string{"--privileged", "--network=host"}}
	argv, err := renderRunArgv(testSessionID, "codex", "strict", pinnedTestImage, workspace, run)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"run", "--detach", "--interactive", "--tty",
		"--name=" + testSessionContainer,
		"--security-opt=no-new-privileges:true",
		"--cap-drop=ALL",
		"--pids-limit=1024",
		"--memory=4g",
		"--network=bridge",
		"--read-only",
		"--tmpfs=/tmp:nosuid,nodev,noexec,size=1g,mode=1777",
		"--tmpfs=/run:nosuid,nodev,size=64m,mode=755",
		"--tmpfs=/state:exec,nosuid,nodev,size=1g,mode=1777",
		"--tmpfs=/run/workcell:nosuid,nodev,size=4m,mode=755,uid=1000,gid=1001",
		"--user=1000:1001",
		"--workdir=/workspace",
		"--mount=type=bind,source=" + workspace + ",target=/workspace",
		"--cpus=2.5",
		"--env=AGENT_NAME=codex",
		"--env=CODEX_PROFILE=strict",
		"--env=WORKCELL_MODE=strict",
		"--env=WORKCELL_CONTAINER_MUTABILITY=readonly",
		"--env=WORKCELL_SESSION_ASSURANCE_INITIAL=" + SessionAssurance,
		"--env=HOME=/state/agent-home",
		"--env=CODEX_HOME=/state/agent-home/.codex",
		"--env=COPILOT_HOME=/state/agent-home/.copilot",
		"--env=COPILOT_CACHE_HOME=/state/agent-home/.cache/github-copilot",
		"--env=WORKCELL_RUNTIME=1",
		"--env=TMPDIR=/state/tmp",
		"--env=WORKSPACE=/workspace",
		"--env=USER=agent",
		"--env=LOGNAME=agent",
		"--env=WORKCELL_DETACHED_STDIN_PATH=/state/tmp/workcell/session-stdin",
		"--env=WORKCELL_AGENT_AUTONOMY=prompt",
		pinnedTestImage, "--privileged", "--network=host",
	}
	if !slices.Equal(argv, want) {
		t.Fatalf("renderRunArgv() =\n%q\nwant\n%q", argv, want)
	}
	// The guest checks accept the run, and the agent args after the image
	// stay agent args.
	if err := checkRunArgv(argv, pinnedTestImage, testSessionID, root); err != nil {
		t.Fatal(err)
	}
	if err := checkGuestBindSources(argv, root); err != nil {
		t.Fatal(err)
	}
}

func TestRenderRunArgvLeavesOutTheUnsetLimits(t *testing.T) {
	t.Parallel()

	root, workspace := testRunWorkspace(t)
	argv, err := renderRunArgv(testSessionID, "claude", "development", pinnedTestImage, workspace, SessionRun{User: "501:0", Memory: "512MiB"})
	if err != nil {
		t.Fatal(err)
	}
	if argv[len(argv)-1] != pinnedTestImage || slices.ContainsFunc(argv, func(word string) bool {
		return strings.HasPrefix(word, "--cpus=") || strings.HasPrefix(word, "--env=WORKCELL_AGENT_AUTONOMY=")
	}) {
		t.Fatalf("renderRunArgv() = %q, want no CPU limit, autonomy, or args", argv)
	}
	if err := checkRunArgv(argv, pinnedTestImage, testSessionID, root); err != nil {
		t.Fatal(err)
	}
}

func TestRenderRunArgvRefusesAValueThatCouldChangeTheRun(t *testing.T) {
	t.Parallel()

	_, workspace := testRunWorkspace(t)
	run := SessionRun{User: "1000:1000", Memory: "4g"}
	for name, tc := range map[string]struct {
		sessionID, agent, mode, image, workspace string
		edit                                     func(*SessionRun)
		want                                     string
	}{
		"session id":         {sessionID: "-s1", want: "session id"},
		"agent":              {agent: "codex --privileged", want: "provider"},
		"empty agent":        {agent: "-", want: "provider"},
		"mode":               {mode: "strict,breakglass", want: "mode"},
		"empty image":        {image: "-", want: "image ref"},
		"option image":       {image: "--privileged", want: "image ref"},
		"spaced image":       {image: pinnedTestImage + " sh", want: "image ref"},
		"relative workspace": {workspace: "materializations/m1/workspace", want: "guest workspace"},
		"unclean workspace":  {workspace: workspace + "/../../../..", want: "guest workspace"},
		"comma workspace":    {workspace: workspace + ",target=/etc,source=/", want: "guest workspace"},
		"quoted workspace":   {workspace: workspace + `"`, want: "guest workspace"},
		"newline workspace":  {workspace: workspace + "\nx", want: "guest workspace"},
		"no user":            {edit: func(r *SessionRun) { r.User = "" }, want: "session user"},
		"user name":          {edit: func(r *SessionRun) { r.User = "agent:agent" }, want: "session user"},
		"root user":          {edit: func(r *SessionRun) { r.User = "0:0" }, want: "session user"},
		"padded root user":   {edit: func(r *SessionRun) { r.User = "00:0" }, want: "session user"},
		"user option":        {edit: func(r *SessionRun) { r.User = "1000:1000,exec" }, want: "session user"},
		"no memory":          {edit: func(r *SessionRun) { r.Memory = "" }, want: "memory limit"},
		"memory option":      {edit: func(r *SessionRun) { r.Memory = "4g,size=0" }, want: "memory limit"},
		"zero memory":        {edit: func(r *SessionRun) { r.Memory = "00g" }, want: "memory limit"},
		"zero cpus":          {edit: func(r *SessionRun) { r.CPUs = "0" }, want: "CPU limit"},
		"negative cpus":      {edit: func(r *SessionRun) { r.CPUs = "-1" }, want: "CPU limit"},
		"autonomy":           {edit: func(r *SessionRun) { r.Autonomy = "yolo,prompt" }, want: "autonomy"},
		"control workspace":  {workspace: workspace + "\rx", want: "guest workspace"},
	} {
		sessionID, agent, mode, image, guestWorkspace, spec := testSessionID, "codex", "strict", pinnedTestImage, workspace, run
		if tc.sessionID != "" {
			sessionID = tc.sessionID
		}
		if tc.agent != "" {
			agent = tc.agent
		}
		if tc.mode != "" {
			mode = tc.mode
		}
		switch tc.image {
		case "":
		case "-":
			image = ""
		default:
			image = tc.image
		}
		if tc.agent == "-" {
			agent = ""
		}
		if tc.workspace != "" {
			guestWorkspace = tc.workspace
		}
		if tc.edit != nil {
			tc.edit(&spec)
		}
		if argv, err := renderRunArgv(sessionID, agent, mode, image, guestWorkspace, spec); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: renderRunArgv() = %q, %v; want an error naming %q", name, argv, err, tc.want)
		}
	}
}

// TestCheckedRunArgvChecksTheRenderedRun: a word that the renderer passes
// through but the guest would refuse stops the start on the host.
func TestCheckedRunArgvChecksTheRenderedRun(t *testing.T) {
	t.Parallel()

	root, workspace := testRunWorkspace(t)
	req := StartSessionRequest{Agent: "codex", Mode: "strict", Run: SessionRun{User: "1000:1000", Memory: "4g"}}
	req.Materialization.MaterializedWorkspace = workspace
	if _, err := checkedRunArgv(req, testSessionID, pinnedTestImage, root); err != nil {
		t.Fatal(err)
	}
	req.Run.Args = []string{"a\x00b"}
	if argv, err := checkedRunArgv(req, testSessionID, pinnedTestImage, root); err == nil || !strings.Contains(err.Error(), "NUL") {
		t.Fatalf("checkedRunArgv() = %q, %v; want the NUL refused", argv, err)
	}
	req.Run.Args = nil
	if argv, err := checkedRunArgv(req, testSessionID, pinnedTestImage, filepath.Join(root, "m2")); err == nil || !strings.Contains(err.Error(), "must bind a path under") {
		t.Fatalf("checkedRunArgv() = %q, %v; want a workspace outside the bind root refused", argv, err)
	}
}

func TestFakeTargetRefusesAnIncompleteRun(t *testing.T) {
	t.Parallel()

	c := DefaultConformanceCase(t.TempDir(), filepath.Join("testdata", "source-workspace"))
	c.Run.Memory = ""
	if _, err := RunConformance(context.Background(), FakeTarget{Contract: DefaultContract()}, DefaultContract(), c); err == nil || !strings.Contains(err.Error(), "memory limit") {
		t.Fatalf("RunConformance() error = %v, want the memory limit refused", err)
	}
}
