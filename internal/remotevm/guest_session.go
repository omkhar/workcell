// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package remotevm

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/omkhar/workcell/internal/rootio"
)

// The session wire format is one header line, then one ack line:
//
//	host:  workcell-session-start-v1 <session-id> <image-ref> <argv-sha256> <argv-size>\n<argv words, each NUL-terminated>
//	guest: ok <session-id> <container-name>\n  or  error <quoted reason>\n
//	host:  workcell-session-stop-v1 <session-id>\n
//	guest: ok <session-id> removed|absent\n  or  error <quoted reason>\n
const (
	sessionStartMagic = "workcell-session-start-v1"
	sessionStopMagic  = "workcell-session-stop-v1"
	// maxRunArgvBytes bounds the framed run argv.
	maxRunArgvBytes = 1 << 20
	// containerStopSeconds is the docker stop grace before docker sends SIGKILL.
	containerStopSeconds = "10"
	// sessionContainerPrefix starts the name of each session container, so a
	// stop request can name no other guest container.
	sessionContainerPrefix = "workcell-session-"
	// maxContainerIDBytes bounds the cidfile read; docker writes a 64-hex ID.
	maxContainerIDBytes = 64
)

var (
	// sessionIDPattern keeps a session id one header field and one argv word,
	// and its container name inside the Docker name rule and 128 bytes.
	sessionIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$`)
	// containerIDPattern is the full ID that docker run writes to a cidfile.
	containerIDPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
	// volumeNamePattern is the Docker volume name rule.
	volumeNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
	// errGuestRefusedSession marks an error ack. The guest answered, so it
	// removed what a failed start created, and the host must not remove a
	// container by name for that start.
	errGuestRefusedSession = errors.New("guest refused the session request")
)

// guestFloorProbe exits 0 only while the bootstrap floor of
// scripts/colima-egress-allowlist.sh is the first rule of DOCKER-USER, ends in
// DROP, and accepts no packet without a match, for IPv4 and IPv6. A guest
// reboot or an iptables flush drops the floor, so the guest checks it before
// each session start. The probe cannot tell which endpoints the floor allows.
const guestFloorProbe = `set -euo pipefail
check_floor() {
  local docker_user="" rules=""
  docker_user="$(sudo -n "$1" -S DOCKER-USER)"
  rules="$(sudo -n "$1" -S "$2")"
  [[ "${docker_user}"$'\n' == "-N DOCKER-USER"$'\n'"-A DOCKER-USER -j $2"$'\n'* &&
    "${rules##*$'\n'}" == "-A $2 -j DROP" &&
    $'\n'"${rules}"$'\n' != *$'\n'"-A $2 -j ACCEPT"$'\n'* ]] || {
    echo "the $1 egress floor is not in force; bootstrap the guest again" >&2
    exit 1
  }
}
check_floor iptables WORKCELL_EGRESS
check_floor ip6tables WORKCELL_EGRESS6
`

// runBareFlags are the docker run flags that the argv may give with no value.
// Each other option must be one --flag=value word, so the first word that is
// not an option is the image, as docker reads it.
var runBareFlags = []string{"-d", "--detach", "-i", "--interactive", "-t", "--tty", "--rm", "--init", "--read-only", "--no-healthcheck"}

// sessionContainerName returns the container name of a session.
func sessionContainerName(sessionID string) (string, error) {
	if !sessionIDPattern.MatchString(sessionID) {
		return "", fmt.Errorf("session id must match %s: %q", sessionIDPattern, sessionID)
	}
	return sessionContainerPrefix + sessionID, nil
}

// checkRunArgv accepts only a detached docker run argv that names the session
// container and runs imageRef, with options from a closed set. The launcher
// owns the hardened run flags; this check is the guest floor under them. The
// guest adds --cidfile and --pull=never itself, so a run starts only the
// image that the bootstrap pulled and checked.
func checkRunArgv(argv []string, imageRef, sessionID, bindRoot string) error {
	name, err := sessionContainerName(sessionID)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(argv, func(word string) bool { return strings.IndexByte(word, 0) >= 0 }) {
		return errors.New("run argv must not contain a NUL byte")
	}
	if len(argv) == 0 || argv[0] != "run" {
		return errors.New("run argv must start with run")
	}
	detached, named, image := false, false, -1
	for i := 1; i < len(argv) && image < 0; i++ {
		word := argv[i]
		switch {
		case !strings.HasPrefix(word, "-"):
			image = i
		case word == "-d" || word == "--detach":
			if detached {
				return errors.New("run argv repeats --detach")
			}
			detached = true
		case slices.Contains(runBareFlags, word):
		default:
			flagName, value, ok := strings.Cut(strings.TrimPrefix(word, "--"), "=")
			if !strings.HasPrefix(word, "--") || !ok {
				return fmt.Errorf("run option %q must be --flag=value or one of %s", word, strings.Join(runBareFlags, " "))
			}
			if err := checkRunOption(flagName, value, name, bindRoot); err != nil {
				return err
			}
			if flagName == "name" {
				if named {
					return errors.New("run argv repeats --name")
				}
				named = true
			}
		}
	}
	switch {
	case image < 0 || argv[image] != imageRef:
		return fmt.Errorf("run argv must run the bootstrapped image %s", imageRef)
	case !detached:
		return errors.New("run argv must have --detach")
	case !named:
		return fmt.Errorf("run argv must have --name=%s", name)
	}
	return nil
}

// runValueFlags are the --flag=value options that the argv may give, beside
// --name, --network, --security-opt, and --mount, which have their own rules.
// Each other option fails closed: a host namespace, a privilege, a device, a
// log driver that the daemon sends from the guest network, a pull, or a
// volume from outside the workspace could pass around the guest egress floor
// or reach the guest host.
var runValueFlags = []string{"env", "label", "tmpfs", "workdir", "user", "entrypoint", "hostname", "add-host", "dns", "cap-drop", "pids-limit", "memory", "memory-swap", "cpus", "shm-size", "ulimit", "stop-timeout"}

// checkRunOption checks one --flag=value word before the image.
func checkRunOption(flagName, value, name, bindRoot string) error {
	switch {
	case flagName == "name":
		if value != name {
			return fmt.Errorf("run argv must name the container %s, not %q", name, value)
		}
	case flagName == "network" || flagName == "net":
		// The floor filters the default bridge. The host network, a macvlan
		// network, or the network of another container can pass around it.
		if value != "bridge" && value != "none" {
			return fmt.Errorf("run option --%s=%s must be bridge or none", flagName, value)
		}
	case flagName == "security-opt":
		if !slices.Contains([]string{"no-new-privileges", "no-new-privileges:true", "no-new-privileges=true"}, value) {
			return fmt.Errorf("run option --security-opt=%s is not accepted; only no-new-privileges is", value)
		}
	case flagName == "mount":
		return checkRunMount(value, bindRoot)
	case !slices.Contains(runValueFlags, flagName):
		return fmt.Errorf("run option --%s is not accepted", flagName)
	}
	return nil
}

// checkRunMount accepts a tmpfs, a named volume, or a bind mount from inside
// bindRoot, an absolute path, with no volume driver options that could bind
// another path. Docker reads the keys and the type in any case; this check
// accepts only lowercase.
func checkRunMount(value, bindRoot string) error {
	mountType, source, err := parseRunMount(value)
	if err != nil {
		return err
	}
	switch mountType {
	case "tmpfs":
		if source != "" {
			return fmt.Errorf("run option --mount=%s must not give a tmpfs a source", value)
		}
		return nil
	case "volume":
		// A named or anonymous volume; never a path.
		if source != "" && !volumeNamePattern.MatchString(source) {
			return fmt.Errorf("run option --mount=%s must name a volume, not a path", value)
		}
		return nil
	case "bind":
		if filepath.Clean(source) != source || !strings.HasPrefix(source, bindRoot+string(filepath.Separator)) {
			return fmt.Errorf("run option --mount=%s must bind a path under %s", value, bindRoot)
		}
		return nil
	default:
		return fmt.Errorf("run option --mount=%s has a type that is not accepted", value)
	}
}

// parseRunMount returns the type and source of a --mount value, and refuses
// a field outside the accepted set.
func parseRunMount(value string) (string, string, error) {
	if strings.ContainsAny(value, `"'`) {
		return "", "", fmt.Errorf("run option --mount=%s must not quote a field", value)
	}
	mountType, source := "volume", ""
	for _, field := range strings.Split(value, ",") {
		key, fieldValue, _ := strings.Cut(field, "=")
		switch key {
		case "type":
			mountType = fieldValue
		case "source", "src":
			source = fieldValue
		case "target", "destination", "dst", "readonly", "ro", "tmpfs-size", "tmpfs-mode", "volume-nocopy", "consistency":
		default:
			return "", "", fmt.Errorf("run option --mount=%s has a field that is not accepted: %q", value, key)
		}
	}
	return mountType, source, nil
}

// checkGuestBindSources refuses a bind source that a symlink on the guest
// moves. Docker resolves the source on the guest, so a link inside a
// materialized workspace could otherwise bind a guest path outside bindRoot.
// checkRunArgv has already accepted argv.
func checkGuestBindSources(argv []string, bindRoot string) error {
	realRoot := ""
	for _, word := range argv[1:] {
		if !strings.HasPrefix(word, "-") {
			return nil
		}
		value, ok := strings.CutPrefix(word, "--mount=")
		if !ok {
			continue
		}
		mountType, source, err := parseRunMount(value)
		if err != nil {
			return err
		}
		if mountType != "bind" {
			continue
		}
		if realRoot == "" {
			if realRoot, err = filepath.EvalSymlinks(bindRoot); err != nil {
				return fmt.Errorf("resolve the materialization root: %w", err)
			}
		}
		resolved, err := filepath.EvalSymlinks(source)
		if err != nil {
			return fmt.Errorf("resolve the bind source %s: %w", source, err)
		}
		if resolved != realRoot+strings.TrimPrefix(source, bindRoot) {
			return fmt.Errorf("bind source %s resolves to %s, through a symlink", source, resolved)
		}
	}
	return nil
}

// sendSessionStart sends the framed run argv and accepts only an ack that
// names the session and its container.
func sendSessionStart(conn io.ReadWriter, sessionID, imageRef string, argv []string) error {
	name, err := sessionContainerName(sessionID)
	if err != nil {
		return err
	}
	// The image ref is a header field.
	if err := checkGuestImageRef(imageRef); err != nil {
		return err
	}
	var frame bytes.Buffer
	for _, word := range argv {
		frame.WriteString(word)
		frame.WriteByte(0)
	}
	sum := sha256.Sum256(frame.Bytes())
	if _, err := fmt.Fprintf(conn, "%s %s %s %s %d\n", sessionStartMagic, sessionID, imageRef, hex.EncodeToString(sum[:]), frame.Len()); err != nil {
		return err
	}
	if _, err := conn.Write(frame.Bytes()); err != nil {
		return err
	}
	_, err = readSessionAck(conn, "start", "ok "+sessionID+" "+name)
	return err
}

// sendSessionStop asks the guest to remove the session container. It returns
// "removed", or "absent" when no container has the session name.
func sendSessionStop(conn io.ReadWriter, sessionID string) (string, error) {
	if _, err := sessionContainerName(sessionID); err != nil {
		return "", err
	}
	if _, err := fmt.Fprintf(conn, "%s %s\n", sessionStopMagic, sessionID); err != nil {
		return "", err
	}
	return readSessionAck(conn, "stop", "ok "+sessionID+" removed", "ok "+sessionID+" absent")
}

// readSessionAck returns the last word of an ack in want. An error ack wraps
// errGuestRefusedSession; any other line is an unknown result.
func readSessionAck(conn io.Reader, request string, want ...string) (string, error) {
	line, err := readArchiveLine(bufio.NewReaderSize(conn, archiveLineBytes))
	if err != nil {
		return "", fmt.Errorf("read session %s ack: %w", request, err)
	}
	if slices.Contains(want, line) {
		return line[strings.LastIndexByte(line, ' ')+1:], nil
	}
	if strings.HasPrefix(line, "error ") {
		return "", fmt.Errorf("%w: session %s: %s", errGuestRefusedSession, request, line)
	}
	return "", fmt.Errorf("guest sent an unknown session %s ack: %q", request, line)
}

// receiveSessionStart verifies the frame before it runs docker, and acks.
func receiveSessionStart(ctx context.Context, conn io.ReadWriter, root string, tools guestTools) error {
	sessionID, name, err := startGuestSession(ctx, bufio.NewReaderSize(conn, archiveLineBytes), root, tools)
	return ackGuest(conn, err, sessionID+" "+name)
}

// receiveSessionStop removes the session container, and acks.
func receiveSessionStop(ctx context.Context, conn io.ReadWriter, tools guestTools) error {
	sessionID, state, err := stopGuestSession(ctx, bufio.NewReaderSize(conn, archiveLineBytes), tools)
	return ackGuest(conn, err, sessionID+" "+state)
}

func startGuestSession(ctx context.Context, reader *bufio.Reader, root string, tools guestTools) (string, string, error) {
	line, err := readArchiveLine(reader)
	if err != nil {
		return "", "", fmt.Errorf("read session header: %w", err)
	}
	fields := strings.Split(line, " ")
	if len(fields) != 5 || fields[0] != sessionStartMagic {
		return "", "", errors.New("session start header is malformed")
	}
	sessionID, imageRef := fields[1], fields[2]
	name, err := sessionContainerName(sessionID)
	if err != nil {
		return "", "", err
	}
	if err := checkGuestImageRef(imageRef); err != nil {
		return "", "", err
	}
	size, err := parseFrameSize(fields[4], "run argv", maxRunArgvBytes)
	if err != nil {
		return "", "", err
	}
	frame, err := readFrameBody(reader, size, fields[3], "run argv")
	if err != nil {
		return "", "", err
	}
	if frame[len(frame)-1] != 0 {
		return "", "", errors.New("run argv must end with a NUL byte")
	}
	argv := strings.Split(string(frame[:len(frame)-1]), "\x00")
	root, err = filepath.Abs(root)
	if err != nil {
		return "", "", err
	}
	bindRoot := filepath.Join(root, "materializations")
	if err := checkRunArgv(argv, imageRef, sessionID, bindRoot); err != nil {
		return "", "", err
	}
	if err := checkGuestBindSources(argv, bindRoot); err != nil {
		return "", "", err
	}
	if _, err := runGuestTool(ctx, "egress floor probe", slices.Concat(tools.Bash, floorShellArgs), []byte(guestFloorProbe)); err != nil {
		return "", "", err
	}
	// docker run writes the ID of the container that it creates here, so a
	// failed run removes that container and no other one with the name.
	cidDir, err := os.MkdirTemp("", "workcell-session-")
	if err != nil {
		return "", "", err
	}
	tempParent, cidDirName, err := rootio.OpenParentDirectoryNoFollow(cidDir)
	if err != nil {
		return "", "", err
	}
	defer func() {
		_ = rootio.RemoveAllAtNoFollow(tempParent, filepath.Base(cidDirName))
		_ = tempParent.Close()
	}()
	cidFile := filepath.Join(cidDir, "cid")
	runArgv := slices.Concat(tools.Docker, []string{"run", "--cidfile=" + cidFile, "--pull=never"}, argv[1:])
	if _, err := runGuestTool(ctx, "docker run", runArgv, nil); err != nil {
		// The cleanup runs also after the deadline of the run.
		return "", "", errors.Join(err, removeCreatedContainer(context.WithoutCancel(ctx), tools, cidFile))
	}
	return sessionID, name, nil
}

// removeCreatedContainer removes the container whose ID a failed docker run
// wrote to cidFile. With no cidFile, the run created no container.
func removeCreatedContainer(ctx context.Context, tools guestTools, cidFile string) error {
	content, err := rootio.ReadFileNoFollow(cidFile, "container ID file", maxContainerIDBytes)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	id := string(content)
	if !containerIDPattern.MatchString(id) {
		return fmt.Errorf("docker run wrote a malformed container ID %q", id)
	}
	_, err = removeGuestContainer(ctx, tools, "id="+id, id)
	return err
}

func stopGuestSession(ctx context.Context, reader *bufio.Reader, tools guestTools) (string, string, error) {
	line, err := readArchiveLine(reader)
	if err != nil {
		return "", "", fmt.Errorf("read session header: %w", err)
	}
	fields := strings.Split(line, " ")
	if len(fields) != 2 || fields[0] != sessionStopMagic {
		return "", "", errors.New("session stop header is malformed")
	}
	name, err := sessionContainerName(fields[1])
	if err != nil {
		return "", "", err
	}
	state, err := removeGuestContainer(ctx, tools, "name=^/?"+regexp.QuoteMeta(name)+"$", name)
	return fields[1], state, err
}

// removeGuestContainer stops and removes the container that ref names and
// filter lists. It succeeds only when docker no longer lists the container.
// A container that is already gone is "absent", so a repeated stop succeeds.
func removeGuestContainer(ctx context.Context, tools guestTools, filter, ref string) (string, error) {
	listed, err := listGuestContainer(ctx, tools, filter)
	if err != nil {
		return "", err
	}
	if !listed {
		return "absent", nil
	}
	_, stopErr := runGuestTool(ctx, "docker stop", slices.Concat(tools.Docker, []string{"container", "stop", "--time", containerStopSeconds, ref}), nil)
	_, removeErr := runGuestTool(ctx, "docker rm", slices.Concat(tools.Docker, []string{"container", "rm", "--force", ref}), nil)
	listed, err = listGuestContainer(ctx, tools, filter)
	if err != nil {
		return "", errors.Join(stopErr, removeErr, err)
	}
	if listed {
		return "", errors.Join(fmt.Errorf("container %s is still present after its removal", ref), stopErr, removeErr)
	}
	return "removed", nil
}

// listGuestContainer reports whether docker lists a container for filter.
func listGuestContainer(ctx context.Context, tools guestTools, filter string) (bool, error) {
	out, err := runGuestTool(ctx, "docker container ls", slices.Concat(tools.Docker, []string{"container", "ls", "--all", "--quiet", "--filter", filter}), nil)
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) != "", nil
}
