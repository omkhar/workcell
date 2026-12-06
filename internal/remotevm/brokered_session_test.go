// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package remotevm

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/omkhar/workcell/internal/host/sessions"

	"github.com/omkhar/workcell/internal/host/auditseal"
)

// sessionTestTarget is a brokered target whose broker serves the fake guest
// at the directory of log. Each broker start takes the next of modes, and the
// last mode repeats: a docker mode of the fake guest, or "noack" for a guest
// whose ack never reaches the host. calls counts the broker starts.
func sessionTestTarget(log string, calls *atomic.Int32, modes ...string) BrokeredTarget {
	return BrokeredTarget{Contract: DefaultGCPVMContract(), Command: func(string) []string {
		mode := modes[min(int(calls.Add(1))-1, len(modes)-1)]
		broker := "guest"
		if mode == "noack" {
			broker, mode = "guestnoack", "ok"
		}
		return []string{os.Args[0], "-test.run=^TestFakeBrokerProcess$", "--", broker, filepath.Dir(log), mode, "ok", log}
	}}
}

func sessionConformanceCase(t *testing.T, log string) ConformanceCase {
	c := DefaultConformanceCase(t.TempDir(), filepath.Join("testdata", "source-workspace"))
	c.ImageRef = pinnedTestImage
	c.GuestFloorScript = []byte("true\n")
	c.Run = SessionRun{User: "1000:1000", Memory: "4g", CPUs: "2", Autonomy: "prompt", Args: []string{"--model", "gpt-5"}}
	return c
}

// sessionRunArgvOf returns the argv that StartSession renders for c on the fake
// guest at the directory of log.
func sessionRunArgvOf(t *testing.T, c ConformanceCase, log string) []string {
	t.Helper()
	workspace := filepath.Join(filepath.Dir(log), "materializations", c.MaterializationID, MaterializedWorktree)
	argv, err := renderRunArgv(c.SessionID, c.Agent, c.Mode, c.ImageRef, workspace, c.Run)
	if err != nil {
		t.Fatal(err)
	}
	return argv
}

// prepareSession materializes and bootstraps the target of c, and returns the
// start request of its session.
func prepareSession(t *testing.T, target BrokeredTarget, c ConformanceCase) StartSessionRequest {
	t.Helper()
	ctx := sendContext(t)
	materialization, err := target.MaterializeWorkspace(ctx, MaterializeRequest{StateRoot: c.StateRoot, TargetID: c.TargetID, MaterializationID: c.MaterializationID, SourceWorkspace: c.SourceWorkspace})
	if err != nil {
		t.Fatal(err)
	}
	bootstrap, err := target.BootstrapTarget(ctx, BootstrapRequest{StateRoot: c.StateRoot, TargetID: c.TargetID, BootstrapID: c.BootstrapID, ImageRef: c.ImageRef, GuestFloorScript: c.GuestFloorScript})
	if err != nil {
		t.Fatal(err)
	}
	return StartSessionRequest{SessionID: c.SessionID, Agent: c.Agent, Mode: c.Mode, StartedAt: c.StartedAt, Materialization: materialization, Bootstrap: bootstrap, Run: c.Run}
}

func finishRequest(c ConformanceCase, started SessionResult) FinishSessionRequest {
	return FinishSessionRequest{Started: started, FinishedAt: c.FinishedAt, ExitStatus: c.ExitStatus}
}

func auditEvents(t *testing.T, path string) []string {
	t.Helper()
	var events []string
	for _, line := range strings.Split(strings.TrimSpace(readLog(t, path)), "\n") {
		if _, rest, ok := strings.Cut(line, " event="); ok {
			event, _, _ := strings.Cut(rest, " ")
			events = append(events, event)
		}
	}
	return events
}

func TestRunConformanceWithBrokeredTargetRunsTheSession(t *testing.T) {
	t.Parallel()

	log := filepath.Join(t.TempDir(), "log")
	c := sessionConformanceCase(t, log)
	var calls atomic.Int32
	result, err := RunConformance(sendContext(t), sessionTestTarget(log, &calls, "ok"), DefaultGCPVMContract(), c)
	if err != nil {
		t.Fatalf("RunConformance() error = %v\n%s", err, readLog(t, log))
	}
	if calls.Load() != 4 || containerNames(t, log) != "" || result.Started.Record.ContainerName != sessionContainerPrefix+c.SessionID {
		t.Fatalf("calls = %d, containers %q, record %+v", calls.Load(), containerNames(t, log), result.Started.Record)
	}
	docker := readLog(t, log)
	if !strings.Contains(docker, " --pull=never "+strings.Join(sessionRunArgvOf(t, c, log)[1:], " ")+"\n") || !strings.Contains(docker, "container stop --time 10 "+sessionContainerPrefix+c.SessionID) {
		t.Fatalf("docker log lacks the run or the stop:\n%s", docker)
	}
	// The four records continue one chain that auditseal signs and verifies.
	signing := filepath.Join(t.TempDir(), "signing")
	seal, err := auditseal.SignSessionHead(signing, result.Started.AuditLogPath, GCPVMProvider, c.SessionID, "2026-04-21T00:16:00Z")
	if err != nil {
		t.Fatal(err)
	}
	records, err := auditseal.SealedSessionRecords(signing, result.Started.AuditLogPath, GCPVMProvider, c.SessionID, seal)
	if err != nil || len(records) != 4 {
		t.Fatalf("SealedSessionRecords() = %d records, %v", len(records), err)
	}
	if got := auditEvents(t, result.Started.AuditLogPath); !slices.Equal(got, DefaultGCPVMContract().RequiredAuditEvents) {
		t.Fatalf("audit events = %q", got)
	}
	// A finished session is returned again without a broker.
	again, err := sessionTestTarget(log, &calls, "ok").FinishSession(sendContext(t), finishRequest(c, result.Started))
	if err != nil || calls.Load() != 4 || again.Record.Status != DefaultGCPVMContract().Session.FinalStatus {
		t.Fatalf("FinishSession() again = %+v, %v, calls %d", again.Record, err, calls.Load())
	}
}

// editManifest decodes the JSON manifest at path, edits it, and writes it.
func editManifest(t *testing.T, path string, edit func(map[string]any)) {
	t.Helper()
	var manifest map[string]any
	if err := readManifestNoFollow(path, "manifest", &manifest); err != nil {
		t.Fatal(err)
	}
	edit(manifest)
	if err := writeJSON(path, manifest); err != nil {
		t.Fatal(err)
	}
}

func TestBrokeredStartSessionRefusesBeforeTheBrokerStarts(t *testing.T) {
	t.Parallel()

	log := filepath.Join(t.TempDir(), "log")
	c := sessionConformanceCase(t, log)
	var calls atomic.Int32
	target := sessionTestTarget(log, &calls, "ok")
	base := prepareSession(t, target, c)
	set := func(key string, value any) func(map[string]any) {
		return func(m map[string]any) {
			if value == nil {
				delete(m, key)
			} else {
				m[key] = value
			}
		}
	}
	otherWorkspace := "/guest/materializations/other/" + MaterializedWorktree
	for name, tc := range map[string]struct {
		edit      func(*StartSessionRequest)
		bootstrap func(map[string]any)
		workspace func(map[string]any)
		want      string
	}{
		"no run":              {edit: func(r *StartSessionRequest) { r.Run = SessionRun{} }, want: "session user"},
		"root name user":      {edit: func(r *StartSessionRequest) { r.Run.User = "root" }, want: "session user"},
		"tmpfs option user":   {edit: func(r *StartSessionRequest) { r.Run.User = "1000:1000,exec" }, want: "session user"},
		"memory option":       {edit: func(r *StartSessionRequest) { r.Run.Memory = "4g --privileged" }, want: "memory limit"},
		"zero cpus":           {edit: func(r *StartSessionRequest) { r.Run.CPUs = "0.0" }, want: "CPU limit"},
		"autonomy":            {edit: func(r *StartSessionRequest) { r.Run.Autonomy = "full" }, want: "autonomy"},
		"nul arg":             {edit: func(r *StartSessionRequest) { r.Run.Args = []string{"a\x00b"} }, want: "NUL"},
		"unknown agent":       {edit: func(r *StartSessionRequest) { r.Agent = "--privileged" }, want: "not a Workcell provider"},
		"unknown mode":        {edit: func(r *StartSessionRequest) { r.Mode = "strict --network=host" }, want: "mode"},
		"session id grammar":  {edit: func(r *StartSessionRequest) { r.SessionID = "a+b" }},
		"bash timestamp":      {edit: func(r *StartSessionRequest) { r.StartedAt = "2026-04-21 00:00:00" }},
		"bad utf-8 workspace": {edit: func(r *StartSessionRequest) { r.Materialization.Manifest.SourceWorkspace = "/w\xff" }},
		"option target id":    {edit: func(r *StartSessionRequest) { r.Bootstrap.Manifest.TargetID = "-x" }},
		"other image ref": {edit: func(r *StartSessionRequest) {
			r.Bootstrap.Manifest.ImageRef = strings.Replace(pinnedTestImage, "0123", "4567", 1)
		}},
		"other bootstrap id": {edit: func(r *StartSessionRequest) { r.Bootstrap.Manifest.BootstrapID = "other" }, want: "not the bootstrap of the request"},
		"other audit log":    {edit: func(r *StartSessionRequest) { r.Bootstrap.AuditLogPath = filepath.Join(t.TempDir(), "audit.log") }},
		"bootstrap elsewhere": {edit: func(r *StartSessionRequest) {
			copied := filepath.Join(t.TempDir(), BootstrapFile)
			raw, err := os.ReadFile(r.Bootstrap.ManifestPath)
			if err != nil || os.WriteFile(copied, raw, 0o600) != nil {
				t.Fatal(err)
			}
			r.Bootstrap.ManifestPath = copied
		}, want: "not the paths of its target root"},
		"other provider root": {edit: func(r *StartSessionRequest) {
			r.Bootstrap.TargetRoot = filepath.Join(filepath.Dir(filepath.Dir(r.Bootstrap.TargetRoot)), AWSEC2SSMProvider, r.Bootstrap.Manifest.TargetID)
			r.Bootstrap.ManifestPath = filepath.Join(r.Bootstrap.TargetRoot, "bootstrap", BootstrapFile)
			r.Bootstrap.AuditLogPath = filepath.Join(r.Bootstrap.TargetRoot, "workcell.audit.log")
		}, want: "not the paths of its target root"},
		"other provider record": {
			edit:      func(r *StartSessionRequest) { r.Bootstrap.Manifest.TargetProvider = AWSEC2SSMProvider },
			bootstrap: set("target_provider", AWSEC2SSMProvider),
			want:      "not the bootstrap of the request",
		},
		"unknown field":         {bootstrap: set("extra", 1), want: "unknown field"},
		"unconfirmed bootstrap": {bootstrap: set("guest_bootstrap", GuestTransferUnconfirmed), want: "no confirmed guest egress floor"},
		"no floor":              {bootstrap: set("egress_floor_sha256", nil), want: "no confirmed guest egress floor"},
		"unconfirmed workspace": {workspace: set("guest_transfer", GuestTransferUnconfirmed), want: "has not confirmed"},
		"other guest workspace": {edit: func(r *StartSessionRequest) { r.Materialization.MaterializedWorkspace = otherWorkspace }, want: "has not confirmed"},
		"workspace of another id": {
			edit:      func(r *StartSessionRequest) { r.Materialization.MaterializedWorkspace = otherWorkspace },
			workspace: set("materialized_workspace", otherWorkspace),
			want:      "not the workspace of a materialization",
		},
		"relative workspace": {
			edit: func(r *StartSessionRequest) {
				r.Materialization.MaterializedWorkspace = "guest/materializations/" + c.MaterializationID + "/" + MaterializedWorktree
			},
			workspace: set("materialized_workspace", "guest/materializations/"+c.MaterializationID+"/"+MaterializedWorktree),
			want:      "not the workspace of a materialization",
		},
	} {
		t.Run(name, func(t *testing.T) {
			// Each case gets its own copy of the prepared request and state.
			req := base
			req.Run.Args = slices.Clone(base.Run.Args)
			for path, edit := range map[string]func(map[string]any){base.Bootstrap.ManifestPath: tc.bootstrap, base.Materialization.ManifestPath: tc.workspace} {
				if edit == nil {
					continue
				}
				saved, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.WriteFile(path, saved, 0o600) })
				editManifest(t, path, edit)
			}
			if tc.edit != nil {
				tc.edit(&req)
			}
			before := calls.Load()
			_, err := target.StartSession(sendContext(t), req)
			if err == nil || !strings.Contains(err.Error(), tc.want) || calls.Load() != before {
				t.Fatalf("StartSession() error = %v, want %q, broker calls %d", err, tc.want, calls.Load()-before)
			}
		})
	}
	t.Run("existing record", func(t *testing.T) {
		if err := os.MkdirAll(filepath.Join(base.Bootstrap.TargetRoot, "sessions"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("/dev/null", sessionRecordPath(base.Bootstrap, c.SessionID)); err != nil {
			t.Fatal(err)
		}
		defer os.Remove(sessionRecordPath(base.Bootstrap, c.SessionID))
		before := calls.Load()
		if _, err := target.StartSession(sendContext(t), base); err == nil || !strings.Contains(err.Error(), "already has a record") || calls.Load() != before {
			t.Fatalf("StartSession() error = %v, broker calls %d", err, calls.Load()-before)
		}
	})
	if containerNames(t, log) != "" {
		t.Fatalf("a refused start left containers %q", containerNames(t, log))
	}
	if _, err := os.Lstat(base.Bootstrap.AuditLogPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused start wrote the audit log: %v", err)
	}
	// The image ref is a header field, so a sender refuses one that could
	// end the header.
	var sent strings.Builder
	if err := sendSessionStart(struct {
		io.Reader
		io.Writer
	}{strings.NewReader(""), &sent}, c.SessionID, pinnedTestImage+"\n"+sessionStopMagic, sessionRunArgvOf(t, c, log)); err == nil || sent.Len() != 0 {
		t.Fatalf("sendSessionStart() error = %v, sent %q", err, sent.String())
	}
}

func TestBrokeredStartSessionRemovesTheContainerOfAFailedStart(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		mode, stopMode string
		unsafeAudit    bool
		refused        bool
		recordKept     bool
	}{
		// The guest removed what the failed run created; the host sends no stop.
		"run fails": {mode: "runfail", refused: true},
		// The guest started the container, but the host never saw the ack.
		"lost ack": {mode: "noack", stopMode: "ok"},
		// The container runs, but the audit log refuses the start records.
		"audit refused": {mode: "ok", stopMode: "ok", unsafeAudit: true},
		// The record stays for FinishSession while its container may run;
		// the guest refuses the stop.
		"audit refused, stop fails": {mode: "ok", stopMode: "stuck", unsafeAudit: true, refused: true, recordKept: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			log := filepath.Join(t.TempDir(), "log")
			c := sessionConformanceCase(t, log)
			var calls atomic.Int32
			modes := []string{"ok", "ok", tc.mode}
			if tc.stopMode != "" {
				modes = append(modes, tc.stopMode)
			}
			target := sessionTestTarget(log, &calls, modes...)
			req := prepareSession(t, target, c)
			if tc.unsafeAudit {
				if err := os.WriteFile(req.Bootstrap.AuditLogPath, nil, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			_, err := target.StartSession(sendContext(t), req)
			if err == nil || errors.Is(err, errGuestRefusedSession) != tc.refused {
				t.Fatalf("StartSession() error = %v", err)
			}
			hostStop := strings.Contains(readLog(t, log), "--filter name=")
			if hostStop != (tc.stopMode != "") || (tc.stopMode == "stuck") != (containerNames(t, log) != "") {
				t.Fatalf("host stop = %t, containers %q:\n%s", hostStop, containerNames(t, log), readLog(t, log))
			}
			if _, statErr := os.Lstat(sessionRecordPath(req.Bootstrap, c.SessionID)); (statErr == nil) != tc.recordKept {
				t.Fatalf("session record: %v", statErr)
			}
			if tc.unsafeAudit && readLog(t, req.Bootstrap.AuditLogPath) != "" {
				t.Fatalf("audit log = %q", readLog(t, req.Bootstrap.AuditLogPath))
			}
			if !tc.recordKept {
				return
			}
			// The kept record lets a later teardown remove the container.
			if err := os.Chmod(req.Bootstrap.AuditLogPath, 0o600); err != nil {
				t.Fatal(err)
			}
			finished, err := sessionTestTarget(log, new(atomic.Int32), "ok").FinishSession(sendContext(t), finishRequest(c, SessionResult{RecordPath: sessionRecordPath(req.Bootstrap, c.SessionID), AuditLogPath: req.Bootstrap.AuditLogPath}))
			if err != nil || containerNames(t, log) != "" || finished.Record.Status != DefaultGCPVMContract().Session.FinalStatus {
				t.Fatalf("FinishSession() = %+v, %v, containers %q", finished.Record, err, containerNames(t, log))
			}
		})
	}
}

// Not parallel: it replaces writeManifestAt.
func TestBrokeredStartSessionRemovesTheContainerWhenTheRecordWriteFails(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	c := sessionConformanceCase(t, log)
	var calls atomic.Int32
	target := sessionTestTarget(log, &calls, "ok")
	req := prepareSession(t, target, c)
	write := writeManifestAt
	t.Cleanup(func() { writeManifestAt = write })
	writeManifestAt = func(dir *os.File, name string, data []byte, mode os.FileMode, prefix string) error {
		if prefix == ".session-" {
			return errors.New("disk full")
		}
		return write(dir, name, data, mode, prefix)
	}
	if _, err := target.StartSession(sendContext(t), req); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("StartSession() error = %v", err)
	}
	if containerNames(t, log) != "" || calls.Load() != 4 {
		t.Fatalf("containers %q, broker calls %d", containerNames(t, log), calls.Load())
	}
	if _, err := os.Lstat(sessionRecordPath(req.Bootstrap, c.SessionID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("session record: %v", err)
	}
	if _, err := os.Lstat(req.Bootstrap.AuditLogPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("audit log: %v", err)
	}
}

func TestBrokeredFinishSessionKeepsTheRecordRunningUntilTheGuestRemovesTheContainer(t *testing.T) {
	t.Parallel()

	log := filepath.Join(t.TempDir(), "log")
	c := sessionConformanceCase(t, log)
	var calls atomic.Int32
	target := sessionTestTarget(log, &calls, "ok", "ok", "ok", "stuck", "lsfail", "noack", "ok")
	started, err := target.StartSession(sendContext(t), prepareSession(t, target, c))
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"stuck", "lsfail", "noack"} {
		if _, err := target.FinishSession(sendContext(t), finishRequest(c, started)); err == nil {
			t.Fatalf("%s: FinishSession() succeeded", mode)
		}
		record, err := sessions.ReadSessionRecord(started.RecordPath)
		if err != nil || record.Status != DefaultGCPVMContract().Session.StartStatus {
			t.Fatalf("%s: record = %+v, %v", mode, record, err)
		}
		if got := auditEvents(t, started.AuditLogPath); len(got) != 3 {
			t.Fatalf("%s: audit events = %q", mode, got)
		}
	}
	// The lost ack removed the container, so the retry acks it as absent.
	finished, err := target.FinishSession(sendContext(t), finishRequest(c, started))
	if err != nil || finished.Record.Status != DefaultGCPVMContract().Session.FinalStatus || containerNames(t, log) != "" {
		t.Fatalf("FinishSession() = %+v, %v, containers %q", finished.Record, err, containerNames(t, log))
	}
	if got := auditEvents(t, started.AuditLogPath); !slices.Equal(got, DefaultGCPVMContract().RequiredAuditEvents) {
		t.Fatalf("audit events = %q", got)
	}
}

func TestBrokeredFinishSessionRefusesARecordThatTheStartDidNotWrite(t *testing.T) {
	t.Parallel()

	log := filepath.Join(t.TempDir(), "log")
	c := sessionConformanceCase(t, log)
	var calls atomic.Int32
	target := sessionTestTarget(log, &calls, "ok")
	started, err := target.StartSession(sendContext(t), prepareSession(t, target, c))
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(started.RecordPath)
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		field, value string
		edit         func(*FinishSessionRequest)
	}{
		"other container": {field: "container_name", value: "workcell-other"},
		"no container":    {field: "container_name", value: ""},
		"other session":   {field: "session_id", value: "other"},
		"renamed session": {edit: func(r *FinishSessionRequest) {
			editManifest(t, r.Started.RecordPath, func(m map[string]any) {
				m["session_id"] = "other"
				m["container_name"] = sessionContainerPrefix + "other"
			})
		}},
		"other target": {field: "target_id", value: "other-target"},
		"option target dir": {edit: func(r *FinishSessionRequest) {
			// A record in the sessions directory of a target named -x.
			dir := filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(r.Started.RecordPath))), "-x", "sessions")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(r.Started.RecordPath)
			if err != nil || os.WriteFile(filepath.Join(dir, filepath.Base(r.Started.RecordPath)), raw, 0o600) != nil {
				t.Fatal(err)
			}
			r.Started.RecordPath = filepath.Join(dir, filepath.Base(r.Started.RecordPath))
			editManifest(t, r.Started.RecordPath, func(m map[string]any) { m["target_id"] = "-x" })
		}},
		"other provider":  {field: "target_provider", value: AWSEC2SSMProvider},
		"other audit log": {field: "audit_log_path", value: "/tmp/elsewhere.log"},
		"option target":   {field: "target_id", value: "-x"},
		"bash timestamp":  {edit: func(r *FinishSessionRequest) { r.FinishedAt = "2026-04-21 00:15:00" }},
		"no record":       {edit: func(r *FinishSessionRequest) { r.Started.RecordPath += ".missing" }},
		"no directory": {edit: func(r *FinishSessionRequest) {
			r.Started.RecordPath = filepath.Join(t.TempDir(), "x", "sessions", "s.json")
		}},
		"record symlink": {edit: func(r *FinishSessionRequest) {
			link := r.Started.RecordPath + ".link"
			_ = os.Symlink(filepath.Base(r.Started.RecordPath), link)
			r.Started.RecordPath = link
		}},
	} {
		req := finishRequest(c, started)
		if tc.edit != nil {
			tc.edit(&req)
		}
		if tc.field != "" {
			var record map[string]any
			if err := readManifestNoFollow(started.RecordPath, "record", &record); err != nil {
				t.Fatal(err)
			}
			if tc.value == "" {
				delete(record, tc.field)
			} else {
				record[tc.field] = tc.value
			}
			if err := writeJSON(started.RecordPath, record); err != nil {
				t.Fatal(err)
			}
		}
		before := calls.Load()
		_, err := target.FinishSession(sendContext(t), req)
		if err := os.WriteFile(started.RecordPath, original, 0o600); err != nil {
			t.Fatal(err)
		}
		if err == nil || calls.Load() != before || containerNames(t, log) == "" {
			t.Fatalf("%s: FinishSession() error = %v, broker calls %d", name, err, calls.Load()-before)
		}
		if _, statErr := os.Lstat(filepath.Dir(filepath.Dir(req.Started.RecordPath))); name == "no directory" && !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("a refused finish created a directory: %v", statErr)
		}
	}
	if got := auditEvents(t, started.AuditLogPath); len(got) != 3 {
		t.Fatalf("a refused finish wrote audit events %q", got)
	}
}

// Not parallel: it replaces writeManifestAt.
func TestBrokeredFinishSessionAuditsBeforeTheFinalRecord(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	c := sessionConformanceCase(t, log)
	target := sessionTestTarget(log, new(atomic.Int32), "ok")
	started, err := target.StartSession(sendContext(t), prepareSession(t, target, c))
	if err != nil {
		t.Fatal(err)
	}
	write := writeManifestAt
	t.Cleanup(func() { writeManifestAt = write })
	writeManifestAt = func(*os.File, string, []byte, os.FileMode, string) error { return errors.New("disk full") }
	if _, err := target.FinishSession(sendContext(t), finishRequest(c, started)); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("FinishSession() error = %v", err)
	}
	// The container is gone and the audit log says so, but the record is
	// still running, so the finish runs again and repeats the audit record.
	if record, err := sessions.ReadSessionRecord(started.RecordPath); err != nil || record.Status != DefaultGCPVMContract().Session.StartStatus || containerNames(t, log) != "" {
		t.Fatalf("record = %+v, %v, containers %q", record, err, containerNames(t, log))
	}
	if got := auditEvents(t, started.AuditLogPath); len(got) != 4 || got[3] != "session_finished" {
		t.Fatalf("audit events = %q", got)
	}
	writeManifestAt = write
	if finished, err := target.FinishSession(sendContext(t), finishRequest(c, started)); err != nil || finished.Record.Status != DefaultGCPVMContract().Session.FinalStatus {
		t.Fatalf("FinishSession() again = %+v, %v", finished.Record, err)
	}
	if got := auditEvents(t, started.AuditLogPath); len(got) != 5 || got[4] != "session_finished" {
		t.Fatalf("audit events = %q", got)
	}
}
