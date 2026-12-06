// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package remotevm

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/omkhar/workcell/internal/rootio"
	"golang.org/x/sys/unix"
)

const pinnedTestImage = "ghcr.io/omkhar/workcell@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// TestFakeGuestToolProcess is the fake docker and bash of the guest. A guest
// test runs the test binary with "-- <tool> <mode> <log> <tool args...>"; a
// normal run has no arguments and skips. Each run appends its tool and
// arguments to the log, and bash also keeps its stdin in <log>.stdin.
func TestFakeGuestToolProcess(t *testing.T) {
	args := flag.Args()
	if len(args) < 3 || (args[0] != "bash" && args[0] != "docker") {
		t.Skip("fake guest tool helper process")
	}
	tool, mode, log := args[0], args[1], args[2]
	toolArgs := args[3:]
	logFile, err := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		os.Exit(5)
	}
	fmt.Fprintln(logFile, tool, strings.Join(toolArgs, " "))
	logFile.Close()
	switch {
	case tool == "bash" && mode == "chatty":
		// Fill the stdout pipe before reading any input, as a floor
		// script with much output would.
		os.Stdout.Write(bytes.Repeat([]byte("x"), 4<<20))
		io.Copy(io.Discard, os.Stdin)
	case tool == "bash":
		stdin, _ := io.ReadAll(os.Stdin)
		if err := os.WriteFile(log+".stdin", stdin, 0o600); err != nil {
			os.Exit(5)
		}
		if mode == "fail" {
			os.Stderr.WriteString("iptables: No chain/target/match by that name.\n")
			os.Exit(4)
		}
	case mode == "hang":
		signal.Ignore(syscall.SIGTERM)
		time.Sleep(time.Minute)
	case toolArgs[0] == "run" || toolArgs[0] == "container":
		if err := fakeDocker(log+".containers", mode, toolArgs); err != nil {
			os.Stderr.WriteString(err.Error() + "\n")
			os.Exit(1)
		}
	case toolArgs[0] == "pull" && mode == "pullfail":
		os.Stderr.WriteString(strings.Repeat("Error response from daemon: manifest unknown ", 200) + "\n")
		os.Exit(9)
	case toolArgs[0] == "image" && mode == "wrongdigest":
		fmt.Println(`["ghcr.io/omkhar/workcell@sha256:ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"]`)
	case toolArgs[0] == "image" && mode == "baredigest":
		// A digest with no repository and @ is not a repository digest.
		fmt.Printf("[%q]\n", strings.TrimPrefix(toolArgs[len(toolArgs)-1], "ghcr.io/omkhar/workcell@"))
	case toolArgs[0] == "image" && mode == "notjson":
		fmt.Println("<no value>")
	case toolArgs[0] == "image":
		fmt.Printf("[%q]\n", toolArgs[len(toolArgs)-1])
	}
	os.Exit(0)
}

func fakeGuestTools(dockerMode, bashMode, log string) guestTools {
	tool := func(name, mode string) []string {
		return []string{os.Args[0], "-test.run=^TestFakeGuestToolProcess$", "--", name, mode, log}
	}
	return guestTools{Docker: tool("docker", dockerMode), Bash: tool("bash", bashMode)}
}

func guestBootstrapTarget(dockerMode, bashMode, log string, started *bool) BrokeredTarget {
	return BrokeredTarget{Contract: DefaultGCPVMContract(), Command: func(string) []string {
		*started = true
		return []string{os.Args[0], "-test.run=^TestFakeBrokerProcess$", "--", "guest", filepath.Dir(log), dockerMode, bashMode, log}
	}}
}

func bootstrapRequest(t *testing.T, script []byte) BootstrapRequest {
	return BootstrapRequest{StateRoot: t.TempDir(), TargetID: "workcell-l4-test", BootstrapID: "b1", ImageRef: pinnedTestImage, GuestFloorScript: script}
}

func bootstrapManifestPath(req BootstrapRequest) string {
	return filepath.Join(req.StateRoot, "targets", TargetKind, GCPVMProvider, req.TargetID, "bootstrap", BootstrapFile)
}

func readBootstrapManifest(t *testing.T, req BootstrapRequest) BootstrapManifest {
	t.Helper()
	content, err := os.ReadFile(bootstrapManifestPath(req))
	if err != nil {
		t.Fatal(err)
	}
	var manifest BootstrapManifest
	if err := json.Unmarshal(content, &manifest); err != nil {
		t.Fatal(err)
	}
	return manifest
}

func readLog(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(content)
}

// guestFloorScript renders the floor through the one rule owner.
func guestFloorScript(t *testing.T, endpoints string) []byte {
	t.Helper()
	script, err := exec.Command(filepath.Join("..", "..", "scripts", "colima-egress-allowlist.sh"), "guest-script", endpoints).Output()
	if err != nil {
		t.Fatalf("guest-script: %v", err)
	}
	return script
}

func TestBrokeredTargetBootstrapsTheGuestWithTheSharedFloor(t *testing.T) {
	t.Parallel()

	script := guestFloorScript(t, "1.2.3.4:443 [2001:db8::1]:443 api.openai.com:443")
	if !bytes.HasPrefix(script, []byte("set -euo pipefail\n")) || !bytes.Contains(script, []byte("iptables-restore --noflush")) {
		t.Fatalf("guest-script did not render the apply plan:\n%s", script)
	}
	log := filepath.Join(t.TempDir(), "log")
	var started bool
	req := bootstrapRequest(t, script)
	result, err := guestBootstrapTarget("ok", "ok", log, &started).BootstrapTarget(sendContext(t), req)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(script)
	want := hex.EncodeToString(sum[:])
	if result.Manifest.EgressFloorSHA256 != want || result.Manifest.ImageRef != pinnedTestImage || result.Manifest.GuestBootstrap != "" {
		t.Fatalf("manifest = %+v, want floor %s, the pinned image, and a confirmed bootstrap", result.Manifest, want)
	}
	if written := readBootstrapManifest(t, req); written != result.Manifest {
		t.Fatalf("bootstrap.json = %+v, want %+v", written, result.Manifest)
	}
	info, err := os.Stat(result.ManifestPath)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("bootstrap.json mode = %v, %v; want 0600", info, err)
	}
	dir, err := os.Stat(filepath.Dir(result.ManifestPath))
	if err != nil || dir.Mode().Perm() != 0o700 {
		t.Fatalf("bootstrap directory mode = %v, %v; want 0700", dir, err)
	}
	if got := readLog(t, log+".stdin"); got != string(script) {
		t.Fatalf("the guest shell read a different floor:\n%s", got)
	}
	steps := "bash --noprofile --norc -s --\ndocker pull --quiet " + pinnedTestImage + "\ndocker image inspect --format {{json .RepoDigests}} " + pinnedTestImage + "\n"
	if got := readLog(t, log); got != steps {
		t.Fatalf("guest steps =\n%s\nwant\n%s", got, steps)
	}
}

func TestBrokeredTargetBootstrapFailsClosed(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, dockerMode, bashMode string
		mutate                     func(*BootstrapRequest)
		wantErr, wantSteps         string
		wantBroker                 bool
	}{
		{name: "tag reference", mutate: func(r *BootstrapRequest) { r.ImageRef = "ghcr.io/omkhar/workcell:latest" }, wantErr: "pinned by digest"},
		{name: "option reference", mutate: func(r *BootstrapRequest) { r.ImageRef = "-q@sha256:" + strings.Repeat("a", 64) }, wantErr: "pinned by digest"},
		{name: "spaced reference", mutate: func(r *BootstrapRequest) { r.ImageRef = "a b@sha256:" + strings.Repeat("a", 64) }, wantErr: "pinned by digest"},
		{name: "newline reference", mutate: func(r *BootstrapRequest) { r.ImageRef = "a\nb@sha256:" + strings.Repeat("a", 64) }, wantErr: "pinned by digest"},
		{name: "control reference", mutate: func(r *BootstrapRequest) { r.ImageRef = "a\vb@sha256:" + strings.Repeat("a", 64) }, wantErr: "pinned by digest"},
		{name: "non-ASCII reference", mutate: func(r *BootstrapRequest) { r.ImageRef = "café@sha256:" + strings.Repeat("a", 64) }, wantErr: "pinned by digest"},
		{name: "uppercase digest", mutate: func(r *BootstrapRequest) { r.ImageRef = "a@sha256:" + strings.Repeat("A", 64) }, wantErr: "pinned by digest"},
		{name: "long reference", mutate: func(r *BootstrapRequest) {
			r.ImageRef = strings.Repeat("a", maxImageRefBytes) + "@sha256:" + strings.Repeat("a", 64)
		}, wantErr: "pinned by digest"},
		{name: "option target", mutate: func(r *BootstrapRequest) { r.TargetID = "--project=other" }, wantErr: "must not start with '-'"},
		{name: "no floor", mutate: func(r *BootstrapRequest) { r.GuestFloorScript = nil }, wantErr: "guest floor script"},
		{name: "oversized floor", mutate: func(r *BootstrapRequest) { r.GuestFloorScript = make([]byte, maxFloorScriptBytes+1) }, wantErr: "guest floor script"},
		{name: "no bootstrap id", mutate: func(r *BootstrapRequest) { r.BootstrapID = " " }, wantErr: "bootstrap id is required"},
		{name: "floor failure", dockerMode: "ok", bashMode: "fail", wantBroker: true, wantErr: "egress floor failed (exit status 4)", wantSteps: "bash --noprofile --norc -s --\n"},
		{name: "pull failure", dockerMode: "pullfail", bashMode: "ok", wantBroker: true, wantErr: "docker pull failed (exit status 9)", wantSteps: "bash --noprofile --norc -s --\ndocker pull --quiet " + pinnedTestImage + "\n"},
		{name: "wrong digest", dockerMode: "wrongdigest", bashMode: "ok", wantBroker: true, wantErr: "do not include"},
		{name: "bare digest", dockerMode: "baredigest", bashMode: "ok", wantBroker: true, wantErr: "do not include"},
		{name: "inspect not JSON", dockerMode: "notjson", bashMode: "ok", wantBroker: true, wantErr: "not a digest list"},
	} {
		log := filepath.Join(t.TempDir(), "log")
		var started bool
		req := bootstrapRequest(t, []byte("true\n"))
		if tc.mutate != nil {
			tc.mutate(&req)
		}
		_, err := guestBootstrapTarget(tc.dockerMode, tc.bashMode, log, &started).BootstrapTarget(sendContext(t), req)
		if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
			t.Fatalf("%s: BootstrapTarget() error = %v, want %q", tc.name, err, tc.wantErr)
		}
		if started != tc.wantBroker {
			t.Fatalf("%s: broker started = %v, want %v", tc.name, started, tc.wantBroker)
		}
		if tc.wantSteps != "" && readLog(t, log) != tc.wantSteps {
			t.Fatalf("%s: guest steps =\n%s\nwant\n%s", tc.name, readLog(t, log), tc.wantSteps)
		}
		if !tc.wantBroker {
			if _, err := os.Lstat(bootstrapManifestPath(req)); !os.IsNotExist(err) {
				t.Fatalf("%s: a bootstrap refused before the broker wrote bootstrap.json: %v", tc.name, err)
			}
			continue
		}
		// A bootstrap that started the broker leaves the unconfirmed
		// record, which records no floor.
		if manifest := readBootstrapManifest(t, req); manifest.GuestBootstrap != GuestTransferUnconfirmed || manifest.EgressFloorSHA256 != "" {
			t.Fatalf("%s: bootstrap.json = %+v, want an unconfirmed record with no floor", tc.name, manifest)
		}
	}
}

func TestBrokeredBootstrapReplacesAConfirmedRecordWhenARetryFails(t *testing.T) {
	t.Parallel()

	log := filepath.Join(t.TempDir(), "log")
	var started bool
	req := bootstrapRequest(t, []byte("true\n"))
	if _, err := guestBootstrapTarget("ok", "ok", log, &started).BootstrapTarget(sendContext(t), req); err != nil {
		t.Fatal(err)
	}
	// The second bootstrap reaches the guest and fails after its floor ran,
	// so the guest no longer holds the state that the first record names.
	req.GuestFloorScript = []byte("false\n")
	if _, err := guestBootstrapTarget("pullfail", "ok", log, &started).BootstrapTarget(sendContext(t), req); err == nil {
		t.Fatal("BootstrapTarget() succeeded")
	}
	if manifest := readBootstrapManifest(t, req); manifest.GuestBootstrap != GuestTransferUnconfirmed || manifest.EgressFloorSHA256 != "" {
		t.Fatalf("bootstrap.json = %+v, want the unconfirmed record of the retry", manifest)
	}
}

func TestBrokeredBootstrapRefusesABrokerThatCannotStartBeforeTheRecord(t *testing.T) {
	t.Parallel()

	for name, target := range map[string]BrokeredTarget{
		"zero command":  {Contract: DefaultGCPVMContract()},
		"empty argv":    {Contract: DefaultGCPVMContract(), Command: func(string) []string { return nil }},
		"missing tool":  {Contract: DefaultGCPVMContract(), Command: func(string) []string { return []string{filepath.Join(t.TempDir(), "gcloud")} }},
		"not on a path": {Contract: DefaultGCPVMContract(), Command: func(string) []string { return []string{"workcell-no-such-broker"} }},
	} {
		req := bootstrapRequest(t, []byte("true\n"))
		if _, err := target.BootstrapTarget(sendContext(t), req); err == nil {
			t.Fatalf("%s: BootstrapTarget() succeeded", name)
		}
		if _, err := os.Lstat(filepath.Dir(bootstrapManifestPath(req))); !os.IsNotExist(err) {
			t.Fatalf("%s: a broker that cannot start created bootstrap state: %v", name, err)
		}
	}
}

func TestBrokeredBootstrapRefusesAnEndedContextBeforeTheRecord(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var started bool
	log := filepath.Join(t.TempDir(), "log")
	req := bootstrapRequest(t, []byte("true\n"))
	if _, err := guestBootstrapTarget("ok", "ok", log, &started).BootstrapTarget(ctx, req); !errors.Is(err, context.Canceled) {
		t.Fatalf("BootstrapTarget() error = %v, want context.Canceled", err)
	}
	if _, err := os.Lstat(bootstrapManifestPath(req)); !os.IsNotExist(err) || readLog(t, log) != "" {
		t.Fatalf("an ended context wrote bootstrap.json (%v) or reached the guest (%q)", err, readLog(t, log))
	}
}

func TestBrokeredBootstrapWaitsForABootstrapOfTheSameTarget(t *testing.T) {
	t.Parallel()

	req := bootstrapRequest(t, []byte("true\n"))
	dir := filepath.Dir(bootstrapManifestPath(req))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	held, _, err := rootio.OpenParentDirectoryNoFollow(filepath.Join(dir, BootstrapFile))
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.Flock(int(held.Fd()), unix.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	var started bool
	log := filepath.Join(t.TempDir(), "log")
	_, err = guestBootstrapTarget("ok", "ok", log, &started).BootstrapTarget(ctx, req)
	if !errors.Is(err, context.DeadlineExceeded) || readLog(t, log) != "" {
		t.Fatalf("BootstrapTarget() error = %v, guest steps %q; want a wait that ends with the context", err, readLog(t, log))
	}
	if _, err := os.Lstat(bootstrapManifestPath(req)); !os.IsNotExist(err) {
		t.Fatalf("a bootstrap wrote bootstrap.json under the lock of another: %v", err)
	}
	if err := endHostLock(held); err != nil {
		t.Fatal(err)
	}
	if _, err := guestBootstrapTarget("ok", "ok", filepath.Join(t.TempDir(), "log"), &started).BootstrapTarget(sendContext(t), req); err != nil {
		t.Fatalf("BootstrapTarget() after the lock ended = %v", err)
	}
}

func TestBrokeredBootstrapRefusesASymlinkedBootstrapDirectory(t *testing.T) {
	t.Parallel()

	req := bootstrapRequest(t, []byte("true\n"))
	elsewhere := t.TempDir()
	dir := filepath.Dir(bootstrapManifestPath(req))
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, dir); err != nil {
		t.Fatal(err)
	}
	var started bool
	log := filepath.Join(t.TempDir(), "log")
	if _, err := guestBootstrapTarget("ok", "ok", log, &started).BootstrapTarget(sendContext(t), req); err == nil || readLog(t, log) != "" {
		t.Fatalf("BootstrapTarget() error = %v, guest steps %q; want a refusal before the guest", err, readLog(t, log))
	}
	if entries, err := os.ReadDir(elsewhere); err != nil || len(entries) != 0 {
		t.Fatalf("a bootstrap wrote through the symlink: %v, %v", entries, err)
	}
}

func TestGuestBootstrapVerifiesTheFrameBeforeItRunsAnything(t *testing.T) {
	t.Parallel()

	script := []byte("true\n")
	sum := sha256.Sum256(script)
	digest := hex.EncodeToString(sum[:])
	for name, frame := range map[string]string{
		"digest mismatch":  fmt.Sprintf("%s %s %s %d\n%s", bootstrapMagic, pinnedTestImage, strings.Repeat("0", 64), len(script), script),
		"uppercase digest": fmt.Sprintf("%s %s %s %d\n%s", bootstrapMagic, pinnedTestImage, strings.ToUpper(digest), len(script), script),
		"truncated":        fmt.Sprintf("%s %s %s %d\n%s", bootstrapMagic, pinnedTestImage, digest, len(script)+1, script),
		"oversized":        fmt.Sprintf("%s %s %s %d\n", bootstrapMagic, pinnedTestImage, digest, maxFloorScriptBytes+1),
		"empty":            fmt.Sprintf("%s %s %x 0\n", bootstrapMagic, pinnedTestImage, sha256.Sum256(nil)),
		"signed size":      fmt.Sprintf("%s %s %s +%d\n%s", bootstrapMagic, pinnedTestImage, digest, len(script), script),
		"tag reference":    fmt.Sprintf("%s ghcr.io/omkhar/workcell:latest %s %d\n%s", bootstrapMagic, digest, len(script), script),
		"tab reference":    fmt.Sprintf("%s a\tb@sha256:%s %s %d\n%s", bootstrapMagic, strings.Repeat("a", 64), digest, len(script), script),
		"extra field":      fmt.Sprintf("%s %s %s %d x\n%s", bootstrapMagic, pinnedTestImage, digest, len(script), script),
		"long header":      bootstrapMagic + " " + strings.Repeat("a", archiveLineBytes) + "\n",
	} {
		log := filepath.Join(t.TempDir(), "log")
		var ack bytes.Buffer
		err := serveGuest(context.Background(), struct {
			io.Reader
			io.Writer
		}{strings.NewReader(frame), &ack}, t.TempDir(), defaultWorkspaceLimits, fakeGuestTools("ok", "ok", log))
		if err == nil || !strings.HasPrefix(ack.String(), "error ") {
			t.Fatalf("%s: serveGuest() error = %v, ack = %q", name, err, ack.String())
		}
		if steps := readLog(t, log); steps != "" {
			t.Fatalf("%s: the guest ran %q for a bad frame", name, steps)
		}
	}
}

func TestSendBootstrapRejectsAMismatchedAck(t *testing.T) {
	t.Parallel()

	digest := strings.Repeat("a", 64)
	for name, ack := range map[string]string{
		"other floor": "ok " + pinnedTestImage + " " + strings.Repeat("b", 64) + "\n",
		"other image": "ok ghcr.io/x/y@sha256:" + strings.Repeat("c", 64) + " " + digest + "\n",
		"extra field": "ok " + pinnedTestImage + " " + digest + " x\n",
		"no newline":  "ok " + pinnedTestImage + " " + digest,
		"guest error": "error \"docker pull failed\"\n",
		"no ack":      "",
	} {
		var sent bytes.Buffer
		err := sendBootstrap(struct {
			io.Reader
			io.Writer
		}{bufio.NewReader(strings.NewReader(ack)), &sent}, pinnedTestImage, []byte("true\n"), digest)
		if err == nil {
			t.Fatalf("%s: sendBootstrap() accepted %q", name, ack)
		}
	}
}

func TestGuestErrorAckFitsOneAckLine(t *testing.T) {
	t.Parallel()

	// The pull failure carries a long stderr tail, and the host must still
	// read the reason from one ack line.
	frame := fmt.Sprintf("%s %s %x %d\ntrue\n", bootstrapMagic, pinnedTestImage, sha256.Sum256([]byte("true\n")), len("true\n"))
	var ack bytes.Buffer
	if err := serveGuest(context.Background(), struct {
		io.Reader
		io.Writer
	}{strings.NewReader(frame), &ack}, t.TempDir(), defaultWorkspaceLimits, fakeGuestTools("pullfail", "ok", filepath.Join(t.TempDir(), "log"))); err == nil {
		t.Fatal("serveGuest() succeeded")
	}
	line, err := readArchiveLine(bufio.NewReaderSize(&ack, archiveLineBytes))
	if err != nil || !strings.HasPrefix(line, "error ") || !strings.Contains(line, "docker pull failed") {
		t.Fatalf("ack line = %q, %v; want the reason in one line", line, err)
	}
}

func TestGuestToolReadsOutputWhileItWritesInput(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := runGuestTool(ctx, "egress floor", fakeGuestTools("ok", "chatty", filepath.Join(t.TempDir(), "log")).Bash, make([]byte, maxFloorScriptBytes))
	if err != nil || len(out) != maxGuestToolOutputBytes {
		t.Fatalf("runGuestTool() = %d bytes, %v; want the output tail and no deadlock", len(out), err)
	}
}

func TestGuestToolEnvDropsBashStartupHooks(t *testing.T) {
	t.Parallel()

	got := guestToolEnv([]string{"PATH=/usr/bin", "BASH_ENV=/tmp/x", "ENV=/tmp/y", "SHELLOPTS=xtrace", "BASHOPTS=extglob", "CDPATH=/", "GLOBIGNORE=*", "PS4=$(id)", "SSH_CLIENT=1 2 3", "SSH2_CLIENT=1 2 3", "BASH_FUNC_true%%=() { id; }", "HOME=/home/guest"})
	if want := []string{"PATH=/usr/bin", "HOME=/home/guest"}; !slices.Equal(got, want) {
		t.Fatalf("guestToolEnv() = %q, want %q", got, want)
	}
}

func TestGuestFloorIgnoresBashEnvOfTheReceiver(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	dir := t.TempDir()
	marker := filepath.Join(dir, "marker")
	hook := filepath.Join(dir, "hook.sh")
	if err := os.WriteFile(hook, []byte("touch "+marker+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BASH_ENV", hook)
	t.Setenv("BASH_FUNC_true%%", "() { touch "+marker+"; }")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := runGuestTool(ctx, "egress floor", append([]string{bash}, floorShellArgs...), []byte("true\n")); err != nil {
		t.Fatalf("runGuestTool() error = %v", err)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a receiver startup hook ran before the floor: %v", err)
	}
}

func TestGuestToolTimeoutKillsAToolThatIgnoresSIGTERM(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	begin := time.Now()
	_, err := runGuestTool(ctx, "docker pull", fakeGuestTools("hang", "ok", filepath.Join(t.TempDir(), "log")).Docker, nil)
	if err == nil || !strings.Contains(err.Error(), "docker pull transfer timed out") {
		t.Fatalf("runGuestTool() error = %v, want a timeout", err)
	}
	if elapsed := time.Since(begin); elapsed > brokerStopGrace+10*time.Second {
		t.Fatalf("SIGKILL escalation took %v", elapsed)
	}
}

func TestBrokeredBootstrapTimesOutABrokerThatHangs(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	var started bool
	_, err := fakeBrokerTarget(t, "hang", t.TempDir(), &started).BootstrapTarget(ctx, bootstrapRequest(t, []byte("true\n")))
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("BootstrapTarget() error = %v, want a timeout", err)
	}
}
