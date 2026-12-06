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
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The bootstrap wire format is one header line and the floor script, then one
// ack line:
//
//	host:  workcell-bootstrap-v1 <image-ref> <floor-sha256> <floor-size>\n<floor script>
//	guest: ok <image-ref> <floor-sha256>\n  or  error <quoted reason>\n
const bootstrapMagic = "workcell-bootstrap-v1"

const (
	// maxFloorScriptBytes bounds the floor script. The plan for a few
	// hundred endpoints is tens of KiB.
	maxFloorScriptBytes = 1 << 20
	// maxImageRefBytes bounds the image reference, so a header and an ack
	// line that carry it fit archiveLineBytes.
	maxImageRefBytes = 1024
	// maxAckReasonBytes bounds the reason in an error ack. Quoting can take
	// four bytes for a byte, so the ack line still fits archiveLineBytes.
	maxAckReasonBytes = 900
	// maxGuestToolOutputBytes bounds the stdout that a guest tool returns.
	maxGuestToolOutputBytes = 64 << 10
)

// guestImageRefPattern is a digest-pinned image reference in a closed ASCII
// set: a name that starts with a letter or digit, then @sha256: and a
// lowercase SHA-256. It has no space, control byte, or leading '-', so it is
// one header field and one argv word that no tool reads as an option.
var guestImageRefPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/:-]*@sha256:[0-9a-f]{64}$`)

// decimalPattern is a size field: decimal digits with no sign.
var decimalPattern = regexp.MustCompile(`^[0-9]{1,10}$`)

// sha256HexPattern is a lowercase hex SHA-256.
var sha256HexPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// guestTools holds the pinned argv prefix of each guest tool. The guest runs
// them without a shell; only the floor script itself is shell.
type guestTools struct {
	Docker []string
	Bash   []string
}

// checkGuestImageRef accepts only a digest-pinned reference that is one argv
// word and one header field.
func checkGuestImageRef(ref string) error {
	if len(ref) > maxImageRefBytes || !guestImageRefPattern.MatchString(ref) {
		return fmt.Errorf("image ref must be one word pinned by digest (name@sha256:<64 hex>): %q", ref)
	}
	return nil
}

// parseFrameSize parses a decimal size field of 1 to limit bytes.
func parseFrameSize(field, label string, limit int) (int, error) {
	size := 0
	if decimalPattern.MatchString(field) {
		size, _ = strconv.Atoi(field)
	}
	if size < 1 || size > limit {
		return 0, fmt.Errorf("%s must be 1 to %d bytes", label, limit)
	}
	return size, nil
}

// readFrameBody reads size bytes and checks them against the hex SHA-256 in
// want before the caller acts on a byte.
func readFrameBody(reader io.Reader, size int, want, label string) ([]byte, error) {
	if !sha256HexPattern.MatchString(want) {
		return nil, fmt.Errorf("%s digest is malformed", label)
	}
	body := make([]byte, size)
	if _, err := io.ReadFull(reader, body); err != nil {
		return nil, fmt.Errorf("%s is truncated: %w", label, err)
	}
	if sum := sha256.Sum256(body); hex.EncodeToString(sum[:]) != want {
		return nil, fmt.Errorf("%s digest mismatch", label)
	}
	return body, nil
}

// sendBootstrap sends the framed request and accepts only an ack that names
// the same image and floor digest.
func sendBootstrap(conn io.ReadWriter, ref string, script []byte, floorDigest string) error {
	if _, err := fmt.Fprintf(conn, "%s %s %s %d\n", bootstrapMagic, ref, floorDigest, len(script)); err != nil {
		return err
	}
	if _, err := conn.Write(script); err != nil {
		return err
	}
	line, err := readArchiveLine(bufio.NewReaderSize(conn, archiveLineBytes))
	if err != nil {
		return fmt.Errorf("read bootstrap ack: %w", err)
	}
	if line != "ok "+ref+" "+floorDigest {
		return fmt.Errorf("guest refused the bootstrap: %q", line)
	}
	return nil
}

// serveGuest answers one brokered request on conn: a bootstrap, a session
// start or stop, or else a workspace archive.
func serveGuest(ctx context.Context, conn io.ReadWriter, root string, limits workspaceLimits, tools guestTools) error {
	reader := bufio.NewReaderSize(conn, archiveLineBytes)
	stream := struct {
		io.Reader
		io.Writer
	}{reader, conn}
	isRequest := func(magic string) bool {
		peek, _ := reader.Peek(len(magic) + 1)
		return string(peek) == magic+" "
	}
	switch {
	case isRequest(bootstrapMagic):
		return receiveBootstrap(ctx, stream, tools)
	case isRequest(sessionStartMagic):
		return receiveSessionStart(ctx, stream, root, tools)
	case isRequest(sessionStopMagic):
		return receiveSessionStop(ctx, stream, tools)
	}
	return receiveWorkspace(stream, root, limits)
}

// receiveBootstrap runs one framed bootstrap and acks the result.
func receiveBootstrap(ctx context.Context, conn io.ReadWriter, tools guestTools) error {
	ref, floorDigest, err := bootstrapGuest(ctx, bufio.NewReaderSize(conn, archiveLineBytes), tools)
	return ackGuest(conn, err, ref+" "+floorDigest)
}

// ackGuest writes the ok ack, or the error ack with a reason short enough
// for one ack line.
func ackGuest(conn io.Writer, err error, ok string) error {
	if err != nil {
		reason := err.Error()
		if len(reason) > maxAckReasonBytes {
			reason = reason[:maxAckReasonBytes] + "..."
		}
		_, ackErr := fmt.Fprintf(conn, "error %q\n", reason)
		return errors.Join(err, ackErr)
	}
	_, err = fmt.Fprintf(conn, "ok %s\n", ok)
	return err
}

// bootstrapGuest verifies the frame before it runs anything. It applies the
// floor first, so the floor is in force before an image is pulled or started.
// Then it pulls the image by digest and checks that the local image carries
// that digest.
func bootstrapGuest(ctx context.Context, reader *bufio.Reader, tools guestTools) (string, string, error) {
	line, err := readArchiveLine(reader)
	if err != nil {
		return "", "", fmt.Errorf("read bootstrap header: %w", err)
	}
	fields := strings.Split(line, " ")
	if len(fields) != 4 || fields[0] != bootstrapMagic {
		return "", "", fmt.Errorf("bootstrap header is malformed")
	}
	ref, floorDigest := fields[1], fields[2]
	if err := checkGuestImageRef(ref); err != nil {
		return "", "", err
	}
	size, err := parseFrameSize(fields[3], "guest floor script", maxFloorScriptBytes)
	if err != nil {
		return "", "", err
	}
	script, err := readFrameBody(reader, size, floorDigest, "guest floor script")
	if err != nil {
		return "", "", err
	}
	if _, err := runGuestTool(ctx, "egress floor", slices.Concat(tools.Bash, floorShellArgs), script); err != nil {
		return "", "", err
	}
	if _, err := runGuestTool(ctx, "docker pull", slices.Concat(tools.Docker, []string{"pull", "--quiet", ref}), nil); err != nil {
		return "", "", err
	}
	out, err := runGuestTool(ctx, "docker image inspect", slices.Concat(tools.Docker, []string{"image", "inspect", "--format", "{{json .RepoDigests}}", ref}), nil)
	if err != nil {
		return "", "", err
	}
	var repoDigests []string
	if err := json.Unmarshal(bytes.TrimSpace([]byte(out)), &repoDigests); err != nil {
		return "", "", fmt.Errorf("docker image inspect output is not a digest list: %q", out)
	}
	digest := ref[strings.LastIndex(ref, "@"):]
	if !slices.ContainsFunc(repoDigests, func(repoDigest string) bool {
		at := strings.LastIndex(repoDigest, "@")
		return at > 0 && repoDigest[at:] == digest
	}) {
		return "", "", fmt.Errorf("pulled image digests %q do not include %s", repoDigests, digest)
	}
	return ref, floorDigest, nil
}

// floorShellArgs makes bash read the floor script from stdin and skip each
// startup file, also the ~/.bashrc that some builds read under SSH.
var floorShellArgs = []string{"--noprofile", "--norc", "-s", "--"}

// guestToolEnv drops the variables that make bash run code before the floor
// script (BASH_ENV, ENV, exported functions, SSH_CLIENT for a build that reads
// ~/.bashrc under SSH) or change how it parses it.
func guestToolEnv(environ []string) []string {
	env := make([]string, 0, len(environ))
	for _, entry := range environ {
		key, _, _ := strings.Cut(entry, "=")
		switch {
		case key == "BASH_ENV", key == "ENV", key == "SHELLOPTS", key == "BASHOPTS", key == "CDPATH", key == "GLOBIGNORE", key == "PS4",
			key == "SSH_CLIENT", key == "SSH2_CLIENT":
		case strings.HasPrefix(key, "BASH_FUNC_"):
		default:
			env = append(env, entry)
		}
	}
	return env
}

// runGuestTool feeds stdin to argv, waits for it to exit 0, and returns the
// tail of its stdout. It reads stdout while it writes stdin, so a tool that
// writes before it reads all its input cannot block on a full pipe.
func runGuestTool(ctx context.Context, name string, argv []string, stdin []byte) (string, error) {
	return runPinned(ctx, name, argv, guestToolEnv(os.Environ()), true, func(stdio io.ReadWriteCloser) (string, error) {
		stdout := &tailBuffer{max: maxGuestToolOutputBytes}
		read := make(chan error, 1)
		go func() {
			_, err := io.Copy(stdout, stdio)
			read <- err
		}()
		_, writeErr := stdio.Write(stdin)
		closeErr := stdio.Close()
		readErr := <-read
		if err := errors.Join(writeErr, closeErr, readErr); err != nil {
			return "", err
		}
		return string(stdout.b), nil
	})
}
