// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package remotevm

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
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
)

// fakeDocker keeps the guest containers as "<id> <name>" lines in state. Its
// run writes the ID to the --cidfile that the guest adds. The mode makes one
// step fail: runfail creates the container and exits nonzero, runhang creates
// it and hangs, stopfail fails docker stop, stuck keeps the container after
// rm, lsfail fails docker container ls, and rmlsfail fails it after a rm.
func fakeDocker(state, mode string, args []string) error {
	content, err := os.ReadFile(state)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	var lines []string
	for _, line := range strings.Split(string(content), "\n") {
		if line != "" {
			lines = append(lines, line)
		}
	}
	save := func() error { return os.WriteFile(state, []byte(strings.Join(lines, "\n")+"\n"), 0o600) }
	matches := func(line, ref string) bool {
		id, name, _ := strings.Cut(line, " ")
		return ref == id || ref == name
	}
	switch {
	case args[0] == "run":
		cidFile, name := "", ""
		for _, word := range args {
			if value, ok := strings.CutPrefix(word, "--cidfile="); ok && cidFile == "" {
				cidFile = value
			}
			if value, ok := strings.CutPrefix(word, "--name="); ok && name == "" {
				name = value
			}
		}
		if slices.ContainsFunc(lines, func(line string) bool { return matches(line, name) }) {
			return fmt.Errorf("docker: Error response from daemon: Conflict. The container name %q is already in use", "/"+name)
		}
		sum := sha256.Sum256([]byte(fmt.Sprint(name, len(lines), time.Now().UnixNano())))
		id := hex.EncodeToString(sum[:])
		lines = append(lines, id+" "+name)
		if err := save(); err != nil {
			return err
		}
		if err := os.WriteFile(cidFile, []byte(id), 0o600); err != nil {
			return err
		}
		switch mode {
		case "runfail":
			return errors.New("docker: Error response from daemon: failed to set up container networking")
		case "badcid":
			if err := os.WriteFile(cidFile, []byte("--all"), 0o600); err != nil {
				return err
			}
			return errors.New("docker: invalid argument")
		case "runhang":
			signal.Ignore(syscall.SIGTERM)
			time.Sleep(time.Minute)
		}
		fmt.Println(id)
	case args[1] == "ls":
		if _, err := os.Stat(state + ".removed"); mode == "lsfail" || (mode == "rmlsfail" && err == nil) {
			return errors.New("Cannot connect to the Docker daemon")
		}
		filter := args[len(args)-1]
		ref, ok := strings.CutPrefix(filter, "id=")
		if !ok {
			ref = strings.ReplaceAll(strings.TrimSuffix(strings.TrimPrefix(filter, "name=^/?"), "$"), `\.`, ".")
		}
		if slices.ContainsFunc(lines, func(line string) bool { return matches(line, ref) }) {
			fmt.Println("c0ffee")
		}
	case args[1] == "stop" && mode == "stopfail":
		return errors.New("Error response from daemon: cannot stop container")
	case args[1] == "rm" && mode != "stuck":
		ref := args[len(args)-1]
		lines = slices.DeleteFunc(lines, func(line string) bool { return matches(line, ref) })
		if err := os.WriteFile(state+".removed", nil, 0o600); err != nil {
			return err
		}
		return save()
	}
	return nil
}

const testSessionID = "s1"

var testSessionContainer = sessionContainerPrefix + testSessionID

func sessionRunArgv(extra ...string) []string {
	return slices.Concat([]string{"run", "--detach", "--interactive", "--tty", "--name=" + testSessionContainer, "--cap-drop=ALL"}, extra, []string{pinnedTestImage, "--", "codex", "--privileged"})
}

func TestCheckRunArgvAcceptsTheSessionRun(t *testing.T) {
	t.Parallel()

	root := "/guest/root/materializations"
	for _, argv := range [][]string{
		sessionRunArgv(),
		{"run", "-d", "--name=" + testSessionContainer, pinnedTestImage},
		sessionRunArgv("--mount=type=bind,source="+root+"/m1/workspace,target=/workspace", "--mount=type=tmpfs,dst=/tmp", "--mount=type=volume,src=cache,dst=/cache,volume-nocopy"),
		sessionRunArgv("--network=bridge", "--security-opt=no-new-privileges:true", "--env="+pinnedTestImage, "--tmpfs=/tmp:nosuid,nodev,noexec,size=1g", "--workdir=/workspace", "--pids-limit=1024", "--memory=4g"),
		sessionRunArgv("--net=none", "--security-opt=no-new-privileges"),
	} {
		if err := checkRunArgv(argv, pinnedTestImage, testSessionID, root); err != nil {
			t.Fatalf("checkRunArgv(%q) error = %v", argv, err)
		}
	}
}

func TestCheckRunArgvRefusesARunThatLeavesTheSessionContract(t *testing.T) {
	t.Parallel()

	root := "/guest/root/materializations"
	for name, argv := range map[string][]string{
		"empty":                  nil,
		"not run":                {"create", "--detach", "--name=" + testSessionContainer, pinnedTestImage},
		"attached":               {"run", "--name=" + testSessionContainer, pinnedTestImage},
		"detach false":           sessionRunArgv("--detach=false"),
		"detach twice":           sessionRunArgv("-d"),
		"no name":                {"run", "--detach", pinnedTestImage},
		"name later":             {"run", "--detach", pinnedTestImage, "--name=" + testSessionContainer},
		"two-word name":          {"run", "--detach", "--name", testSessionContainer, pinnedTestImage},
		"other name":             {"run", "--detach", "--name=workcell-session-s2", pinnedTestImage},
		"second name":            sessionRunArgv("--name=" + testSessionContainer),
		"image as option value":  {"run", "--detach", "--name=" + testSessionContainer, "-e", pinnedTestImage, "busybox"},
		"short option":           sessionRunArgv("-v/:/host"),
		"short option value":     sessionRunArgv("-v=/:/host"),
		"combined short options": {"run", "-dit", "--name=" + testSessionContainer, pinnedTestImage},
		"other image":            {"run", "--detach", "--name=" + testSessionContainer, "busybox"},
		"tag image":              {"run", "--detach", "--name=" + testSessionContainer, "ghcr.io/omkhar/workcell:latest"},
		"no image":               {"run", "--detach", "--name=" + testSessionContainer},
		"dash image":             {"run", "--detach", "--name=" + testSessionContainer, "-", pinnedTestImage},
		"end of options":         {"run", "--detach", "--name=" + testSessionContainer, "--", pinnedTestImage},
		"nul word":               sessionRunArgv("--env=A=\x00"),
		"host network":           sessionRunArgv("--network=host"),
		"host net alias":         sessionRunArgv("--net=host"),
		"shared network":         sessionRunArgv("--network=container:proxy"),
		"host pid":               sessionRunArgv("--pid=host"),
		"host userns":            sessionRunArgv("--userns=host"),
		"privileged":             sessionRunArgv("--privileged=true"),
		"bare privileged":        sessionRunArgv("--privileged"),
		"cap add":                sessionRunArgv("--cap-add=NET_ADMIN"),
		"device":                 sessionRunArgv("--device=/dev/kmsg"),
		"seccomp unconfined":     sessionRunArgv("--security-opt=seccomp=unconfined"),
		"apparmor unconfined":    sessionRunArgv("--security-opt=apparmor:Unconfined"),
		"new privileges":         sessionRunArgv("--security-opt=no-new-privileges=false"),
		"seccomp profile":        sessionRunArgv("--security-opt=seccomp=/tmp/allow-all.json"),
		"macvlan network":        sessionRunArgv("--network=lan"),
		"log driver":             sessionRunArgv("--log-driver=syslog"),
		"log option":             sessionRunArgv("--log-opt=syslog-address=tcp://203.0.113.1:514"),
		"pull":                   sessionRunArgv("--pull=always"),
		"volume driver":          sessionRunArgv("--volume-driver=local"),
		"runtime":                sessionRunArgv("--runtime=runc"),
		"volume":                 sessionRunArgv("--volume=/:/host"),
		"volumes from":           sessionRunArgv("--volumes-from=other"),
		"env file":               sessionRunArgv("--env-file=/etc/shadow"),
		"cidfile":                sessionRunArgv("--cidfile=/tmp/cid"),
		"bind root":              sessionRunArgv("--mount=type=bind,src=/,dst=/host"),
		"bind docker socket":     sessionRunArgv("--mount=type=bind,source=/var/run/docker.sock,target=/sock"),
		"bind beside root":       sessionRunArgv("--mount=type=bind,source=" + root + "x/m1,target=/w"),
		"bind the root itself":   sessionRunArgv("--mount=type=bind,source=" + root + ",target=/w"),
		"bind dot-dot":           sessionRunArgv("--mount=type=bind,source=" + root + "/../..,target=/w"),
		"bind relative":          sessionRunArgv("--mount=type=bind,source=m1,target=/w"),
		"bind upper type":        sessionRunArgv("--mount=TYPE=BIND,source=/,target=/w"),
		"quoted mount":           sessionRunArgv(`--mount=type=tmpfs,target="/w"`),
		"capital type key":       sessionRunArgv("--mount=Type=tmpfs,target=/w"),
		"capital type":           sessionRunArgv("--mount=type=Tmpfs,target=/w"),
		"volume driver bind":     sessionRunArgv("--mount=type=volume,dst=/w,volume-driver=local,volume-opt=type=none,volume-opt=o=bind,volume-opt=device=/"),
		"bind propagation":       sessionRunArgv("--mount=type=bind,source=" + root + "/m1,target=/w,bind-propagation=rshared"),
		"npipe mount":            sessionRunArgv("--mount=type=npipe,source=x,target=/w"),
		"volume path":            sessionRunArgv("--mount=type=volume,source=/,target=/w"),
		"default volume path":    sessionRunArgv("--mount=source=/var/run,target=/w"),
		"tmpfs source":           sessionRunArgv("--mount=type=tmpfs,source=/,target=/w"),
	} {
		if err := checkRunArgv(argv, pinnedTestImage, testSessionID, root); err == nil {
			t.Fatalf("%s: checkRunArgv(%q) accepted the argv", name, argv)
		}
	}
	for _, sessionID := range []string{"", "-s1", "a b", "a/b", "s1\n", strings.Repeat("a", 101)} {
		if err := checkRunArgv(sessionRunArgv(), pinnedTestImage, sessionID, root); err == nil {
			t.Fatalf("checkRunArgv() accepted the session id %q", sessionID)
		}
	}
}

func TestGuestSessionVerifiesTheFrameBeforeItRunsDocker(t *testing.T) {
	t.Parallel()

	words := func(argv ...string) []byte { return []byte(strings.Join(argv, "\x00") + "\x00") }
	digest := func(b []byte) string { sum := sha256.Sum256(b); return hex.EncodeToString(sum[:]) }
	header := func(session, image string, body []byte, sum string) string {
		return fmt.Sprintf("%s %s %s %s %d\n", sessionStartMagic, session, image, sum, len(body))
	}
	frame := words(sessionRunArgv()...)
	noNUL := frame[:len(frame)-1]
	other := words("run", "--detach", "--name="+testSessionContainer, "busybox")
	hostNetwork := words(sessionRunArgv("--network=host")...)
	for name, input := range map[string]string{
		"digest mismatch": header("s1", pinnedTestImage, frame, strings.Repeat("0", 64)) + string(frame),
		"upper digest":    header("s1", pinnedTestImage, frame, strings.ToUpper(digest(frame))) + string(frame),
		"truncated":       header("s1", pinnedTestImage, frame, digest(frame)) + string(frame[:10]),
		"oversized":       fmt.Sprintf("%s s1 %s %s %d\n", sessionStartMagic, pinnedTestImage, digest(frame), maxRunArgvBytes+1),
		"signed size":     fmt.Sprintf("%s s1 %s %s +%d\n", sessionStartMagic, pinnedTestImage, digest(frame), len(frame)) + string(frame),
		"no final NUL":    header("s1", pinnedTestImage, noNUL, digest(noNUL)) + string(noNUL),
		"bad session id":  header("-s1", pinnedTestImage, frame, digest(frame)) + string(frame),
		"unpinned image":  header("s1", "ghcr.io/omkhar/workcell:latest", frame, digest(frame)) + string(frame),
		"other image":     header("s1", pinnedTestImage, other, digest(other)) + string(other),
		"host network":    header("s1", pinnedTestImage, hostNetwork, digest(hostNetwork)) + string(hostNetwork),
		"other session":   header("s2", pinnedTestImage, frame, digest(frame)) + string(frame),
		"short header":    sessionStartMagic + " s1 " + pinnedTestImage + "\n",
		"long header":     strings.TrimSuffix(header("s1", pinnedTestImage, frame, digest(frame)), "\n") + " x\n" + string(frame),
		"long stop":       sessionStopMagic + " s1 x\n",
		"bad stop id":     sessionStopMagic + " -s1\n",
		"short stop":      sessionStopMagic + "\n",
	} {
		log := filepath.Join(t.TempDir(), "log")
		var out bytes.Buffer
		conn := struct {
			io.Reader
			io.Writer
		}{strings.NewReader(input), &out}
		if err := serveGuest(context.Background(), conn, t.TempDir(), defaultWorkspaceLimits, fakeGuestTools("ok", "ok", log)); err == nil {
			t.Fatalf("%s: the guest accepted the frame", name)
		}
		if !strings.HasPrefix(out.String(), "error ") || strings.Count(out.String(), "\n") != 1 {
			t.Fatalf("%s: ack = %q", name, out.String())
		}
		if got := readLog(t, log); got != "" {
			t.Fatalf("%s: the guest ran a tool: %s", name, got)
		}
	}
}

func TestSessionSendersRejectAnAckForAnotherRequest(t *testing.T) {
	t.Parallel()

	exchange := func(ack string) io.ReadWriter {
		return struct {
			io.Reader
			io.Writer
		}{strings.NewReader(ack), &bytes.Buffer{}}
	}
	for ack, refused := range map[string]bool{
		"ok s2 " + sessionContainerPrefix + "s2\n": false,
		"ok s1 workcell-session-other\n":           false,
		"ok s1 removed\n":                          false,
		"error \"no\"\n":                           true,
		"":                                         false,
	} {
		err := sendSessionStart(exchange(ack), testSessionID, pinnedTestImage, sessionRunArgv())
		if err == nil || errors.Is(err, errGuestRefusedSession) != refused {
			t.Fatalf("sendSessionStart() with ack %q = %v", ack, err)
		}
	}
	for _, ack := range []string{"ok s2 removed\n", "ok s1 running\n", "ok s1 " + testSessionContainer + "\n", "error \"no\"\n", ""} {
		if _, err := sendSessionStop(exchange(ack), testSessionID); err == nil {
			t.Fatalf("sendSessionStop() accepted %q", ack)
		}
	}
	if err := sendSessionStart(exchange("ok s1 "+testSessionContainer+"\n"), "-s1", pinnedTestImage, sessionRunArgv()); err == nil {
		t.Fatal("sendSessionStart() sent an option as the session id")
	}
}

// guestExchange sends one session request through the real sender to the
// real guest dispatch with the fake docker in mode, and returns the guest
// error and the sender error.
func guestExchange(ctx context.Context, t *testing.T, log, mode string, send func(io.ReadWriter) error) (error, error) {
	t.Helper()
	var request bytes.Buffer
	_ = send(struct {
		io.Reader
		io.Writer
	}{strings.NewReader(""), &request})
	var ack bytes.Buffer
	guestErr := serveGuest(ctx, struct {
		io.Reader
		io.Writer
	}{&request, &ack}, t.TempDir(), defaultWorkspaceLimits, fakeGuestTools(mode, "ok", log))
	return guestErr, send(struct {
		io.Reader
		io.Writer
	}{&ack, io.Discard})
}

func sessionSenders(stopState *string) (func(io.ReadWriter) error, func(io.ReadWriter) error) {
	start := func(conn io.ReadWriter) error {
		return sendSessionStart(conn, testSessionID, pinnedTestImage, sessionRunArgv())
	}
	stop := func(conn io.ReadWriter) error {
		var err error
		*stopState, err = sendSessionStop(conn, testSessionID)
		return err
	}
	return start, stop
}

// containerNames lists the names of the fake guest containers.
func containerNames(t *testing.T, log string) string {
	t.Helper()
	var names []string
	for _, line := range strings.Split(strings.TrimSpace(readLog(t, log+".containers")), "\n") {
		if _, name, ok := strings.Cut(line, " "); ok {
			names = append(names, name)
		}
	}
	return strings.Join(names, " ")
}

func TestGuestSessionStartsAndRemovesTheContainer(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	stopState := ""
	start, stop := sessionSenders(&stopState)
	log := filepath.Join(t.TempDir(), "log")
	if guestErr, err := guestExchange(ctx, t, log, "ok", start); guestErr != nil || err != nil || containerNames(t, log) != testSessionContainer {
		t.Fatalf("start = %v, %v, containers %q", guestErr, err, containerNames(t, log))
	}
	if docker := readLog(t, log); !strings.Contains(docker, "docker run --cidfile=") || !strings.Contains(docker, " --pull=never --detach ") || !strings.HasSuffix(docker, " "+strings.Join(sessionRunArgv()[1:], " ")+"\n") {
		t.Fatalf("docker log lacks the run argv:\n%s", docker)
	}
	for _, mode := range []string{"stuck", "lsfail", "rmlsfail"} {
		if guestErr, err := guestExchange(ctx, t, log, mode, stop); guestErr == nil || err == nil {
			t.Fatalf("%s: stop succeeded", mode)
		}
		if err := os.Remove(log + ".containers.removed"); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if mode == "rmlsfail" {
			// That docker removed the container before its ls failed.
			if err := os.WriteFile(log+".containers", []byte(strings.Repeat("c", 64)+" "+testSessionContainer+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if guestErr, err := guestExchange(ctx, t, log, "stopfail", stop); guestErr != nil || err != nil || stopState != "removed" || containerNames(t, log) != "" {
		t.Fatalf("stop = %v, %v, %q, containers %q", guestErr, err, stopState, containerNames(t, log))
	}
	if !strings.Contains(readLog(t, log), "docker container stop --time 10 "+testSessionContainer+"\n") {
		t.Fatalf("docker log lacks the stop:\n%s", readLog(t, log))
	}
	if guestErr, err := guestExchange(ctx, t, log, "ok", stop); guestErr != nil || err != nil || stopState != "absent" {
		t.Fatalf("repeated stop = %v, %v, %q", guestErr, err, stopState)
	}
}

func TestGuestSessionRemovesOnlyTheContainerThatAFailedRunCreated(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	start, _ := sessionSenders(new(string))
	log := filepath.Join(t.TempDir(), "log")
	guestErr, err := guestExchange(ctx, t, log, "runfail", start)
	if guestErr == nil || !errors.Is(err, errGuestRefusedSession) || !strings.Contains(err.Error(), "failed to set up container networking") || containerNames(t, log) != "" {
		t.Fatalf("failed run = %v, %v, containers %q", guestErr, err, containerNames(t, log))
	}
	// A container of the same name from an earlier start must survive a run
	// that fails on the name conflict.
	log = filepath.Join(t.TempDir(), "log")
	if _, err := guestExchange(ctx, t, log, "ok", start); err != nil {
		t.Fatal(err)
	}
	guestErr, err = guestExchange(ctx, t, log, "ok", start)
	if guestErr == nil || !errors.Is(err, errGuestRefusedSession) || containerNames(t, log) != testSessionContainer {
		t.Fatalf("conflicting run = %v, %v, containers %q", guestErr, err, containerNames(t, log))
	}
	if strings.Contains(readLog(t, log), "container rm") {
		t.Fatalf("a run that created nothing removed a container:\n%s", readLog(t, log))
	}
	// A cidfile that holds no container ID names nothing to remove.
	log = filepath.Join(t.TempDir(), "log")
	guestErr, err = guestExchange(ctx, t, log, "badcid", start)
	if guestErr == nil || err == nil || !strings.Contains(err.Error(), "malformed container ID") || strings.Contains(readLog(t, log), "container ") {
		t.Fatalf("bad cidfile = %v, %v, docker log:\n%s", guestErr, err, readLog(t, log))
	}
}

func TestGuestSessionRemovesTheContainerOfARunThatTimesOut(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	start, _ := sessionSenders(new(string))
	log := filepath.Join(t.TempDir(), "log")
	guestErr, err := guestExchange(ctx, t, log, "runhang", start)
	if guestErr == nil || !errors.Is(err, errGuestRefusedSession) || containerNames(t, log) != "" {
		t.Fatalf("hung run = %v, %v, containers %q", guestErr, err, containerNames(t, log))
	}
}

func TestGuestSessionRefusesABindSourceThatASymlinkMoves(t *testing.T) {
	t.Parallel()

	// The guest root sits behind a symlink, as /tmp does on some hosts; that
	// alone must not refuse a bind.
	realRoot := t.TempDir()
	root := filepath.Join(t.TempDir(), "root")
	if err := os.Symlink(realRoot, root); err != nil {
		t.Fatal(err)
	}
	materializations := filepath.Join(realRoot, "materializations")
	for _, dir := range []string{"m1/workspace", "m2"} {
		if err := os.MkdirAll(filepath.Join(materializations, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{"m1/workspace/up": "/", "m2/workspace": "/etc", "m3": filepath.Join(materializations, "m1")} {
		if err := os.Symlink(target, filepath.Join(materializations, link)); err != nil {
			t.Fatal(err)
		}
	}
	bindRoot := filepath.Join(root, "materializations")
	start := func(source string) func(io.ReadWriter) error {
		return func(conn io.ReadWriter) error {
			// A short flag comes first, so the check reads past it.
			argv := slices.Concat([]string{"run", "-i"}, sessionRunArgv("--mount=type=bind,source=" + source + ",target=/workspace")[1:])
			return sendSessionStart(conn, testSessionID, pinnedTestImage, argv)
		}
	}
	serve := func(log string, send func(io.ReadWriter) error) (error, error) {
		var request, ack bytes.Buffer
		_ = send(struct {
			io.Reader
			io.Writer
		}{strings.NewReader(""), &request})
		guestErr := serveGuest(context.Background(), struct {
			io.Reader
			io.Writer
		}{&request, &ack}, root, defaultWorkspaceLimits, fakeGuestTools("ok", "ok", log))
		return guestErr, send(struct {
			io.Reader
			io.Writer
		}{&ack, io.Discard})
	}
	for _, source := range []string{"m1/workspace/up", "m2/workspace", "m3/workspace", "m1/missing"} {
		log := filepath.Join(t.TempDir(), "log")
		guestErr, err := serve(log, start(filepath.Join(bindRoot, source)))
		if guestErr == nil || !errors.Is(err, errGuestRefusedSession) {
			t.Fatalf("%s: start = %v, %v", source, guestErr, err)
		}
		if got := readLog(t, log); got != "" {
			t.Fatalf("%s: the guest ran a tool: %s", source, got)
		}
	}
	log := filepath.Join(t.TempDir(), "log")
	if guestErr, err := serve(log, start(filepath.Join(bindRoot, "m1/workspace"))); guestErr != nil || err != nil || containerNames(t, log) != testSessionContainer {
		t.Fatalf("start = %v, %v, containers %q", guestErr, err, containerNames(t, log))
	}
}

func TestGuestSessionStartsOnlyWhileTheFloorIsInForce(t *testing.T) {
	t.Parallel()

	start, _ := sessionSenders(new(string))
	for bashMode, wantRun := range map[string]bool{"ok": true, "fail": false} {
		log := filepath.Join(t.TempDir(), "log")
		var request, ack bytes.Buffer
		_ = start(struct {
			io.Reader
			io.Writer
		}{strings.NewReader(""), &request})
		guestErr := serveGuest(context.Background(), struct {
			io.Reader
			io.Writer
		}{&request, &ack}, t.TempDir(), defaultWorkspaceLimits, fakeGuestTools("ok", bashMode, log))
		err := start(struct {
			io.Reader
			io.Writer
		}{&ack, io.Discard})
		if (guestErr == nil) != wantRun || (err == nil) != wantRun || strings.Contains(readLog(t, log), "docker run") != wantRun {
			t.Fatalf("%s: start = %v, %v, log:\n%s", bashMode, guestErr, err, readLog(t, log))
		}
		if !strings.HasPrefix(readLog(t, log), "bash --noprofile --norc -s --\n") || readLog(t, log+".stdin") != guestFloorProbe {
			t.Fatalf("%s: the guest did not probe the floor first:\n%s", bashMode, readLog(t, log))
		}
	}
}

func TestGuestFloorProbeAcceptsOnlyTheBootstrapFloor(t *testing.T) {
	t.Parallel()

	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	floor := map[string]string{
		"iptables.DOCKER-USER":       "-N DOCKER-USER\n-A DOCKER-USER -j WORKCELL_EGRESS\n-A DOCKER-USER -j RETURN\n",
		"iptables.WORKCELL_EGRESS":   "-N WORKCELL_EGRESS\n-A WORKCELL_EGRESS -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT\n-A WORKCELL_EGRESS -d 203.0.113.7/32 -p tcp -m tcp --dport 443 -j ACCEPT\n-A WORKCELL_EGRESS -j DROP\n",
		"ip6tables.DOCKER-USER":      "-N DOCKER-USER\n-A DOCKER-USER -j WORKCELL_EGRESS6\n",
		"ip6tables.WORKCELL_EGRESS6": "-N WORKCELL_EGRESS6\n-A WORKCELL_EGRESS6 -j DROP\n",
	}
	for name, change := range map[string]map[string]string{
		"floor":           nil,
		"rebooted":        {"iptables.DOCKER-USER": "-N DOCKER-USER\n-A DOCKER-USER -j RETURN\n"},
		"jump not first":  {"iptables.DOCKER-USER": "-N DOCKER-USER\n-A DOCKER-USER -j ACCEPT\n-A DOCKER-USER -j WORKCELL_EGRESS\n"},
		"no final drop":   {"iptables.WORKCELL_EGRESS": "-N WORKCELL_EGRESS\n-A WORKCELL_EGRESS -j DROP\n-A WORKCELL_EGRESS -j ACCEPT\n"},
		"flushed chain":   {"iptables.WORKCELL_EGRESS": "-N WORKCELL_EGRESS\n"},
		"no ipv6 floor":   {"ip6tables.DOCKER-USER": "-N DOCKER-USER\n"},
		"ipv6 open":       {"ip6tables.WORKCELL_EGRESS6": "-N WORKCELL_EGRESS6\n-A WORKCELL_EGRESS6 -j ACCEPT\n"},
		"sudo refuses":    {"iptables.WORKCELL_EGRESS": ""},
		"jump to another": {"ip6tables.DOCKER-USER": "-N DOCKER-USER\n-A DOCKER-USER -j WORKCELL_EGRESS6X\n"},
		"accept all":      {"iptables.WORKCELL_EGRESS": "-N WORKCELL_EGRESS\n-A WORKCELL_EGRESS -j ACCEPT\n-A WORKCELL_EGRESS -j DROP\n"},
		"ipv6 accept all": {"ip6tables.WORKCELL_EGRESS6": "-N WORKCELL_EGRESS6\n-A WORKCELL_EGRESS6 -j ACCEPT\n-A WORKCELL_EGRESS6 -j DROP\n"},
		"only a jump":     {"iptables.DOCKER-USER": "-A DOCKER-USER -j WORKCELL_EGRESS\n"},
	} {
		dir := t.TempDir()
		for file, rules := range floor {
			if replaced, ok := change[file]; ok {
				rules = replaced
			}
			if rules == "" {
				continue
			}
			if err := os.WriteFile(filepath.Join(dir, file), []byte(rules), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		// The fake sudo prints the saved rules of "<tool> -S <chain>", and
		// fails for a chain with no saved rules, as iptables does.
		sudo := "#!" + bash + "\n[[ $1 == -n && $3 == -S ]] || exit 2\nexec cat \"${0%/*}/$2.$4\"\n"
		if err := os.WriteFile(filepath.Join(dir, "sudo"), []byte(sudo), 0o700); err != nil {
			t.Fatal(err)
		}
		env := guestToolEnv(append(os.Environ(), "BASH_ENV=/nonexistent"))
		for i, entry := range env {
			if path, ok := strings.CutPrefix(entry, "PATH="); ok {
				env[i] = "PATH=" + dir + string(os.PathListSeparator) + path
			}
		}
		cmd := exec.Command(bash, floorShellArgs...)
		cmd.Env = env
		cmd.Stdin = strings.NewReader(guestFloorProbe)
		out, err := cmd.CombinedOutput()
		if (err == nil) != (name == "floor") {
			t.Fatalf("%s: probe = %v, output %q", name, err, out)
		}
	}
}
