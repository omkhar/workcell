// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package hoststate_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/omkhar/workcell/internal/host/auditlog"
	"github.com/omkhar/workcell/internal/host/auditseal"
	"github.com/omkhar/workcell/internal/host/hoststate"
	"github.com/omkhar/workcell/internal/host/launcher"
	"github.com/omkhar/workcell/internal/ocsf"
)

const auditTestProvider = "gcp-vm"

func appendRecord(t *testing.T, path, timestamp string, args ...string) string {
	t.Helper()
	digest, err := hoststate.AppendAuditRecord(context.Background(), path, timestamp, args)
	if err != nil {
		t.Fatalf("AppendAuditRecord(%q) error = %v", args, err)
	}
	return digest
}

func readLines(t *testing.T, path string) []string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(content), "\n"), "\n")
}

// decodeRecord reads a line back with the decoder of the chain verifier.
func decodeRecord(t *testing.T, line string) (string, []string, string, string) {
	t.Helper()
	fields, err := ocsf.DecodeAuditLineStrict(strings.TrimSpace(line), auditTestProvider)
	if err != nil {
		t.Fatalf("DecodeAuditLineStrict(%q) error = %v", line, err)
	}
	var timestamp, prev, digest string
	var args []string
	for _, field := range fields {
		switch field.Key {
		case "timestamp":
			timestamp = field.Value
		case "prev_digest":
			prev = field.Value
		case "record_digest":
			digest = field.Value
		default:
			args = append(args, field.Key+"="+field.Value)
		}
	}
	return timestamp, args, prev, digest
}

func sealSession(t *testing.T, path, sessionID string) (string, auditseal.Seal) {
	t.Helper()
	signing := filepath.Join(t.TempDir(), "signing")
	seal, err := auditseal.SignSessionHead(signing, path, auditTestProvider, sessionID, "2026-04-21T00:16:00Z")
	if err != nil {
		t.Fatalf("SignSessionHead(%s) error = %v", sessionID, err)
	}
	return signing, seal
}

func TestAppendAuditRecordWritesAChainThatAuditsealVerifies(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "workcell.audit.log")
	// A legacy unchained prefix stays outside the chain, as in a bash log.
	if err := os.WriteFile(path, []byte("ts=2026-01-01T00:00:00Z legacy=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	records := [][]string{
		{"session_id=s1", "event=session_started", "workspace=/guest/m1/workspace"},
		{"session_id=other", "event=session_started"},
		{"session_id=s1", "event=session_finished", "exit_status=0"},
	}
	var digests []string
	for _, record := range records {
		digests = append(digests, appendRecord(t, path, "2026-04-21T00:00:00Z", record...))
	}
	lines := readLines(t, path)
	if len(lines) != 4 {
		t.Fatalf("log has %d lines, want 4:\n%s", len(lines), strings.Join(lines, "\n"))
	}
	if want := "timestamp=2026-04-21T00:00:00Z session_id=s1 event=session_started workspace=/guest/m1/workspace record_digest=" + digests[0] + " "; lines[1] != want {
		t.Fatalf("first record = %q, want %q", lines[1], want)
	}
	for i, record := range records {
		timestamp, args, prev, digest := decodeRecord(t, lines[i+1])
		wantPrev := ""
		if i > 0 {
			wantPrev = digests[i-1]
		}
		if timestamp != "2026-04-21T00:00:00Z" || !slices.Equal(args, record) || prev != wantPrev || digest != digests[i] ||
			digest != hoststate.AuditRecordDigest(prev, timestamp, args) {
			t.Fatalf("record %d decodes as %q %q %q %q", i, timestamp, args, prev, digest)
		}
	}
	if _, err := os.Stat(path + ".lock"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the audit-log lock was not released: %v", err)
	}
	signing, seal := sealSession(t, path, "s1")
	if _, err := auditseal.VerifySessionSeal(signing, path, auditTestProvider, "s1", seal); err != nil {
		t.Fatalf("VerifySessionSeal() error = %v", err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	tampered := strings.Replace(string(content), "exit_status=0", "exit_status=1", 1)
	if err := os.WriteFile(path, []byte(tampered), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := auditseal.VerifySessionSeal(signing, path, auditTestProvider, "s1", seal); err == nil {
		t.Fatal("VerifySessionSeal() accepted a tampered record")
	}
}

func TestAppendAuditRecordCreatesAnOwnerOnlyLog(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "workcell.audit.log")
	appendRecord(t, path, "2026-04-21T00:00:00Z", "event=x")
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode() != 0o600 {
		t.Fatalf("log mode = %v, want 0600", info.Mode())
	}
}

// TestAppendAuditRecordMatchesBashPrintfQ renders the same record with the
// printf calls of append_audit_record_to_path, so a Go record and a bash
// record of one log have one format.
func TestAppendAuditRecordMatchesBashPrintfQ(t *testing.T) {
	t.Parallel()

	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	path := filepath.Join(t.TempDir(), "workcell.audit.log")
	records := [][]string{
		{"session_id=s1", "event=session_started", "workspace_origin=/tmp/a b/$HOME/`id`/it's/x\\y/!{}"},
		{"session_id=s1", "event=note", "reason=", "note=a=b c"},
	}
	prev := ""
	for i, record := range records {
		digest := appendRecord(t, path, "2026-04-21T00:00:00Z", record...)
		script := `printf 'timestamp=%q ' "$1"; prev="$2"; digest="$3"; shift 3; printf '%q ' "$@"; [[ -n "${prev}" ]] && printf 'prev_digest=%q ' "${prev}"; printf 'record_digest=%q ' "${digest}"`
		cmd := exec.Command(bash, append([]string{"-c", script, "bash", "2026-04-21T00:00:00Z", prev, digest}, record...)...)
		cmd.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin"}
		want, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		if got := readLines(t, path)[i]; got != string(want) {
			t.Fatalf("record %d =\n%q\nbash printf %%q =\n%q", i, got, want)
		}
		prev = digest
	}
}

func TestAppendAuditRecordQuotesAHostileValueThatAuditsealVerifies(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "workcell.audit.log")
	hostile := "/tmp/a b/$HOME/`id`/it's/x\\y/caf\u00e9/,~#!{}\n\tforged=1 session_id=s2 record_digest=" + strings.Repeat("a", 64) + " \u202e\u0085\x7f\r$'"
	appendRecord(t, path, "2026-04-21T00:00:00Z", "session_id=s1", "event=session_started", "workspace_origin="+hostile)
	appendRecord(t, path, "2026-04-21T00:00:01Z", "session_id=s1", "event=session_finished")
	signing, seal := sealSession(t, path, "s1")
	if _, err := auditseal.VerifySessionSeal(signing, path, auditTestProvider, "s1", seal); err != nil {
		t.Fatalf("VerifySessionSeal() error = %v", err)
	}
	records, err := auditseal.SealedSessionRecords(signing, path, auditTestProvider, "s1", seal)
	if err != nil || len(records) != 2 {
		t.Fatalf("SealedSessionRecords() = %v, %v", records, err)
	}
	found := false
	for _, field := range records[0] {
		if field.Key == "workspace_origin" {
			found = field.Value == hostile
		}
	}
	if !found {
		t.Fatalf("workspace_origin did not decode as %q: %v", hostile, records[0])
	}
	if len(readLines(t, path)) != 2 {
		t.Fatal("a hostile value split its record over two lines")
	}
	if _, err := auditseal.SignSessionHead(signing, path, auditTestProvider, "s2", ""); err == nil {
		t.Fatal("a quoted value forged a record of another session")
	}
}

// FuzzAppendAuditRecordRoundTrip checks that the chain verifier decodes each
// record that the writer accepts to the exact args that it hashed.
func FuzzAppendAuditRecordRoundTrip(f *testing.F) {
	for _, seed := range []string{"", " ", "a b", "$'x'", "\\", "'", "\"", "\n", "\t", "\r\n", "\x01\x1b[2J", "\u202e", "\u2028", "\u0085", "\ufeff", "caf\u00e9", "e\u0301", "x=y z=w", "''", "$'\\101'", "\\ ", "\xff", "a\x00b", strings.Repeat("\x1b", 300)} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, value string) {
		path := filepath.Join(t.TempDir(), "workcell.audit.log")
		args := []string{"session_id=s1", "event=fuzz", "note=" + value}
		digest, err := hoststate.AppendAuditRecord(context.Background(), path, "2026-04-21T00:00:00Z", args)
		if err != nil {
			if _, statErr := os.Stat(path); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("a refused record created the log: %v", statErr)
			}
			return
		}
		lines := readLines(t, path)
		if len(lines) != 1 {
			t.Fatalf("value %q wrote %d lines", value, len(lines))
		}
		timestamp, got, prev, gotDigest := decodeRecord(t, lines[0])
		if timestamp != "2026-04-21T00:00:00Z" || !slices.Equal(got, args) || prev != "" || gotDigest != digest {
			t.Fatalf("value %q decodes as %q %q %q %q", value, timestamp, got, prev, gotDigest)
		}
	})
}

func TestAppendAuditRecordRefusesARecordThatTheVerifierCannotReturn(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "workcell.audit.log")
	for _, tc := range []struct {
		timestamp string
		args      []string
	}{
		{"2026-04-21T00:00:00Z", nil},
		{"2026-04-21T00:00:00Z", []string{"bare"}},
		{"2026-04-21T00:00:00Z", []string{""}},
		{"2026-04-21T00:00:00Z", []string{"=value"}},
		{"2026-04-21T00:00:00Z", []string{"Event=x"}},
		{"2026-04-21T00:00:00Z", []string{"event x=y"}},
		{"2026-04-21T00:00:00Z", []string{"event\n=y"}},
		{"2026-04-21T00:00:00Z", []string{"_event=y"}},
		{"2026-04-21T00:00:00Z", []string{"event=x", "timestamp=2026-01-01T00:00:00Z"}},
		{"2026-04-21T00:00:00Z", []string{"event=x", "prev_digest=" + strings.Repeat("a", 64)}},
		{"2026-04-21T00:00:00Z", []string{"event=x", "record_digest=" + strings.Repeat("a", 64)}},
		{"2026-04-21T00:00:00Z", []string{"session_id=s1", "session_id=s2"}},
		{"2026-04-21T00:00:00Z", []string{"workspace=/a\x00b"}},
		{"2026-04-21T00:00:00Z", []string{"workspace=/a\xffb"}},
		{"2026-04-21 00:00:00", []string{"event=x"}},
		{"2026-04-21T00:00:00Z\n", []string{"event=x"}},
		{"2026-04-21T00:00:00+00:00", []string{"event=x"}},
		{"2026-13-41T25:61:61Z", []string{"event=x"}},
		{"2026-04-21T00:00:00.5Z", []string{"event=x"}},
		{"", []string{"event=x"}},
	} {
		if _, err := hoststate.AppendAuditRecord(context.Background(), path, tc.timestamp, tc.args); err == nil {
			t.Fatalf("AppendAuditRecord(%q, %q) succeeded", tc.timestamp, tc.args)
		}
	}
	for _, leftover := range []string{path, path + ".lock"} {
		if _, err := os.Lstat(leftover); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("a refused record left %s: %v", leftover, err)
		}
	}
}

func TestAppendAuditRecordRefusesAnUnsafeLog(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	target := filepath.Join(dir, "elsewhere")
	if err := os.WriteFile(target, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	symlink := filepath.Join(dir, "symlink.log")
	if err := os.Symlink(target, symlink); err != nil {
		t.Fatal(err)
	}
	dangling := filepath.Join(dir, "dangling.log")
	if err := os.Symlink(filepath.Join(dir, "missing"), dangling); err != nil {
		t.Fatal(err)
	}
	shared := filepath.Join(dir, "shared.log")
	if err := os.WriteFile(shared, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(shared, 0o644); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(dir, "linked.log")
	if err := os.WriteFile(linked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(linked, filepath.Join(dir, "second-name")); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(dir, "fifo.log")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(dir, "directory.log")
	if err := os.Mkdir(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	openDir := filepath.Join(dir, "open")
	if err := os.Mkdir(openDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(openDir, 0o777); err != nil {
		t.Fatal(err)
	}
	linkedDir := filepath.Join(dir, "linked-dir")
	if err := os.Symlink(dir, linkedDir); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{symlink, dangling, shared, linked, fifo, directory, filepath.Join(openDir, "workcell.audit.log"), filepath.Join(linkedDir, "new.log")} {
		if _, err := hoststate.AppendAuditRecord(context.Background(), path, "2026-04-21T00:00:00Z", []string{"event=x"}); err == nil {
			t.Fatalf("AppendAuditRecord(%s) succeeded", path)
		}
	}
	for _, path := range []string{target, shared, linked} {
		if content, err := os.ReadFile(path); err != nil || len(content) != 0 {
			t.Fatalf("%s = %q, %v; want it unchanged", path, content, err)
		}
	}
	for _, path := range []string{filepath.Join(dir, "missing"), filepath.Join(dir, "new.log")} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("an unsafe path created %s: %v", path, err)
		}
	}
}

func TestAppendAuditRecordRefusesAPartialOrMalformedTail(t *testing.T) {
	t.Parallel()

	digest := strings.Repeat("a", 64)
	for name, content := range map[string]string{
		"partial line":       "timestamp=2026-04-21T00:00:00Z event=x record_digest=" + digest,
		"partial legacy":     "ts=2026-01-01T00:00:00Z legacy=1",
		"short digest":       "timestamp=2026-04-21T00:00:00Z event=x record_digest=abc \n",
		"uppercase digest":   "timestamp=2026-04-21T00:00:00Z event=x record_digest=" + strings.ToUpper(digest) + " \n",
		"quoted digest":      "timestamp=2026-04-21T00:00:00Z event=x record_digest=" + digest + "\\ x \n",
		"empty digest field": "timestamp=2026-04-21T00:00:00Z event=x record_digest= \n",
	} {
		path := filepath.Join(t.TempDir(), "workcell.audit.log")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := hoststate.AppendAuditRecord(context.Background(), path, "2026-04-21T00:00:00Z", []string{"event=y"}); err == nil {
			t.Fatalf("%s: AppendAuditRecord() succeeded", name)
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != content {
			t.Fatalf("%s: log = %q, %v; want it unchanged", name, got, err)
		}
	}
}

func TestAppendAuditRecordRefusesARecordPastTheLineLimit(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "workcell.audit.log")
	appendRecord(t, path, "2026-04-21T00:00:00Z", "event=x")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// Each control byte quotes to four bytes, so this value is under the
	// limit and its line is over it.
	value := strings.Repeat("\x1b", auditlog.MaxLineBytes/4+1)
	if _, err := hoststate.AppendAuditRecord(context.Background(), path, "2026-04-21T00:00:00Z", []string{"note=" + value}); err == nil {
		t.Fatal("AppendAuditRecord() wrote a line that the reader refuses")
	}
	if after, err := os.ReadFile(path); err != nil || string(after) != string(before) {
		t.Fatalf("log changed after a refused record: %v", err)
	}
	// The largest record that fits still verifies.
	appendRecord(t, path, "2026-04-21T00:00:01Z", "note="+strings.Repeat("a", auditlog.MaxLineBytes-200))
	if err := auditlog.ForEachLine(path, func(string, int) error { return nil }); err != nil {
		t.Fatalf("ForEachLine() error = %v", err)
	}
}

func TestAppendAuditRecordKeepsOneChainUnderConcurrentWriters(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "workcell.audit.log")
	const writers = 8
	const perWriter = 5
	var wg sync.WaitGroup
	errs := make(chan error, writers*perWriter)
	for w := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range perWriter {
				if _, err := hoststate.AppendAuditRecord(context.Background(), path, "2026-04-21T00:00:00Z", []string{"session_id=s1", fmt.Sprintf("event=w%d_%d", w, i)}); err != nil {
					errs <- err
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	lines := readLines(t, path)
	if len(lines) != writers*perWriter {
		t.Fatalf("log has %d records, want %d", len(lines), writers*perWriter)
	}
	prev := ""
	for i, line := range lines {
		timestamp, args, gotPrev, digest := decodeRecord(t, line)
		if gotPrev != prev || digest != hoststate.AuditRecordDigest(prev, timestamp, args) {
			t.Fatalf("record %d does not link to the record before it", i)
		}
		prev = digest
	}
	signing, seal := sealSession(t, path, "s1")
	if _, err := auditseal.VerifySessionSeal(signing, path, auditTestProvider, "s1", seal); err != nil {
		t.Fatalf("VerifySessionSeal() error = %v", err)
	}
}

func TestAppendAuditRecordWaitsForTheLockOfAnotherWriter(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "workcell.audit.log")
	lockDir := path + ".lock"
	if acquired, err := launcher.AcquireProfileLock(lockDir, os.Getpid()); err != nil || !acquired {
		t.Fatalf("AcquireProfileLock() = %v, %v", acquired, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := hoststate.AppendAuditRecord(ctx, path, "2026-04-21T00:00:00Z", []string{"event=x"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("AppendAuditRecord() error = %v, want the deadline while another writer holds the lock", err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a writer without the lock touched the log: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := hoststate.AppendAuditRecord(context.Background(), path, "2026-04-21T00:00:00Z", []string{"event=x"})
		done <- err
	}()
	time.Sleep(100 * time.Millisecond)
	// The waiting writer takes the transition guard on each try, as a
	// release does, so a release can find it busy.
	err := launcher.ReleaseProfileLock(lockDir, os.Getpid())
	for errors.Is(err, launcher.ErrProfileLockTransitionBusy) {
		time.Sleep(time.Millisecond)
		err = launcher.ReleaseProfileLock(lockDir, os.Getpid())
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("AppendAuditRecord() after the release error = %v", err)
	}
}
