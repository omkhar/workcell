// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package remotevm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/omkhar/workcell/internal/rootio"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	// ponytail: one fixed bound for a 2 GiB workspace over a slow tunnel; make
	// it a target field when an operator needs a different one.
	brokerTransferTimeout = 30 * time.Minute
	// brokerStopGrace is how long a broker may take to exit on its own, and
	// then how long it may take after SIGTERM before SIGKILL.
	brokerStopGrace = 5 * time.Second
)

var errSessionNotImplemented = errors.New("remote_vm session control over the broker is not implemented yet (roadmap L4-3)")

// BrokeredTarget materializes the workspace on a live guest and prepares the
// guest through the same broker (see BootstrapTarget). It copies the
// workspace into the host state root as FakeTarget does, then streams a
// deterministic tar of that reviewed copy through the provider broker to the
// guest receiver port. The broker CLI connects its stdin and stdout to that
// port, so no local listener and no inbound public SSH are needed.
type BrokeredTarget struct {
	Contract Contract
	// Command returns the pinned broker argv for targetID. It runs without a
	// shell.
	Command func(targetID string) []string
}

// NewGCPVMBrokeredTarget streams through an IAP TCP tunnel that
// `gcloud compute start-iap-tunnel --listen-on-stdin` opens.
func NewGCPVMBrokeredTarget(gcloudPath, project, zone string, receiverPort int) (BrokeredTarget, error) {
	if err := validateBrokerArgs(gcloudPath, receiverPort, project, zone); err != nil {
		return BrokeredTarget{}, err
	}
	return BrokeredTarget{Contract: DefaultGCPVMContract(), Command: func(targetID string) []string {
		return []string{gcloudPath, "compute", "start-iap-tunnel", targetID, strconv.Itoa(receiverPort), "--listen-on-stdin", "--zone=" + zone, "--project=" + project, "--quiet"}
	}}, nil
}

// NewAWSEC2SSMBrokeredTarget streams through an SSM session that the
// AWS-StartSSHSession document connects to the receiver port on stdio.
func NewAWSEC2SSMBrokeredTarget(awsPath, region string, receiverPort int) (BrokeredTarget, error) {
	if err := validateBrokerArgs(awsPath, receiverPort, region); err != nil {
		return BrokeredTarget{}, err
	}
	return BrokeredTarget{Contract: DefaultAWSEC2SSMContract(), Command: func(targetID string) []string {
		return []string{awsPath, "ssm", "start-session", "--target", targetID, "--document-name", "AWS-StartSSHSession", "--parameters", "portNumber=" + strconv.Itoa(receiverPort), "--region", region}
	}}, nil
}

func validateBrokerArgs(cliPath string, receiverPort int, values ...string) error {
	if !filepath.IsAbs(cliPath) {
		return fmt.Errorf("broker CLI path must be absolute: %q", cliPath)
	}
	if receiverPort < 1 || receiverPort > 65535 {
		return fmt.Errorf("receiver port must be 1 to 65535, got %d", receiverPort)
	}
	for _, value := range values {
		if strings.TrimSpace(value) == "" || strings.HasPrefix(value, "-") {
			return fmt.Errorf("broker argument must be non-empty and must not start with '-': %q", value)
		}
	}
	return nil
}

// createArchiveFile, swapStep and writeManifestAt are replaced only by tests
// that inject a failure or a kill.
var (
	createArchiveFile = os.CreateTemp
	swapStep          = func(string, *os.File) error { return nil }
	writeManifestAt   = rootio.WriteFileAtomicAtNoFollow
)

func (b BrokeredTarget) MaterializeWorkspace(ctx context.Context, req MaterializeRequest) (_ MaterializeResult, err error) {
	// The target id becomes a positional broker argument.
	if strings.HasPrefix(req.TargetID, "-") {
		return MaterializeResult{}, fmt.Errorf("target id must not start with '-': %q", req.TargetID)
	}
	result, staged, err := stageInStateRoot(ctx, b.Contract, req)
	if err != nil {
		return MaterializeResult{}, err
	}
	// Closing ends the lock, also after a panic in the send, so that a later
	// send of this ID in the same process does not wait for it.
	defer func() { err = errors.Join(err, staged.close()) }()
	// No error path removes the host manifest. Before the host copy is put
	// in place, the manifest of an earlier run with this ID still describes
	// the host copy in place. After that, the unconfirmed manifest is the
	// record that the guest can hold a workspace: a lost acknowledgment, a
	// refusal that kept an earlier guest copy, and a host crash all leave it
	// for an operator to reconcile.
	// The confirmed manifest is written before close ends the lock.
	guestWorkspace, err := b.sendStagedWorkspace(ctx, req.TargetID, &result, staged)
	if err != nil {
		return MaterializeResult{}, err
	}
	result.MaterializedWorkspace = guestWorkspace
	result.Manifest.MaterializedWorkspace = guestWorkspace
	result.Manifest.GuestTransfer = ""
	if err := writeJSON(result.ManifestPath, result.Manifest); err != nil {
		return MaterializeResult{}, err
	}
	return result, nil
}

// sendStagedWorkspace archives the staged host copy, puts it in place
// together with the manifest that records the archive digest and the
// unconfirmed state, and then sends the archive through the broker.
func (b BrokeredTarget) sendStagedWorkspace(ctx context.Context, targetID string, result *MaterializeResult, staged *stagedHostCopy) (string, error) {
	archive, err := createArchiveFile(result.MaterializationRoot, archivePrefix)
	if err != nil {
		return "", err
	}
	defer os.Remove(archive.Name())
	defer archive.Close()
	hash := sha256.New()
	if err := writeWorkspaceArchive(io.MultiWriter(archive, hash), staged.path, result.Manifest.Entries); err != nil {
		return "", err
	}
	size, err := archive.Seek(0, io.SeekCurrent)
	if err != nil {
		return "", err
	}
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	result.Manifest.ArchiveSHA256 = digest
	// The confirmed manifest records the path that the guest acks, which one
	// ack line bounds. It must fit the limit with the longest such path, which
	// JSON escapes to six bytes a byte, or a guest copy could never be
	// confirmed.
	confirmed := result.Manifest
	confirmed.MaterializedWorkspace = strings.Repeat("\x00", archiveLineBytes)
	if _, err := manifestContent(confirmed); err != nil {
		return "", err
	}
	// A broker command that cannot run sends nothing, so it must fail before
	// the manifest records a send.
	argv, err := b.brokerArgv(targetID)
	if err != nil {
		return "", err
	}
	result.Manifest.GuestTransfer = GuestTransferUnconfirmed
	// A send whose context has ended must not replace the host copy.
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := staged.commit(result.ManifestPath, result.Manifest); err != nil {
		return "", err
	}
	return runPinned(ctx, "broker", argv, nil, false, func(conn io.ReadWriteCloser) (string, error) {
		return sendWorkspaceArchive(conn, result.Manifest.MaterializationID, archive, size, digest)
	})
}

// brokerArgv returns the broker argv for targetID with its program resolved
// to the file that runPinned starts, and an error for a zero Command, an
// empty argv, or a program that is missing or not executable.
func (b BrokeredTarget) brokerArgv(targetID string) ([]string, error) {
	var argv []string
	if b.Command != nil {
		argv = b.Command(targetID)
	}
	if len(argv) == 0 {
		return nil, errors.New("broker command is empty")
	}
	program, err := exec.LookPath(argv[0])
	if err != nil {
		return nil, fmt.Errorf("broker command cannot run: %w", err)
	}
	return append([]string{program}, argv[1:]...), nil
}

// runPinned runs argv without a shell and gives its stdio to transfer. Close
// on that stdio closes the child's stdin. A child that fails reports its exit
// status and the stderr tail under name. A timeout sends SIGTERM, and SIGKILL
// follows after brokerStopGrace. After a good transfer, a broker (untilExit
// false) is stopped, because its tunnel has no further use; a guest tool
// (untilExit true) must exit 0 on its own. A nil env keeps the environment of
// this process.
func runPinned(ctx context.Context, name string, argv, env []string, untilExit bool, transfer func(io.ReadWriteCloser) (string, error)) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, brokerTransferTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = env
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = brokerStopGrace
	// gcloud exits 0 after a failed IAP connection, so its stderr tail is the
	// only cause an operator gets.
	stderr := &tailBuffer{max: 1024}
	cmd.Stderr = stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return "", err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("start %s: %w", name, err)
	}
	// A child that keeps the pipes open must not hold a blocked read past the
	// deadline.
	defer context.AfterFunc(ctx, func() { stdin.Close(); stdout.Close() })()
	result, transferErr := transfer(struct {
		io.Reader
		io.WriteCloser
	}{stdout, stdin})
	stdin.Close()
	switch {
	case transferErr != nil:
		// Give a failed child a moment to exit with its own status.
		time.AfterFunc(brokerStopGrace, cancel)
	case !untilExit:
		// The guest acked; the tunnel has no further use.
		cancel()
	}
	waitErr := cmd.Wait()
	switch {
	case transferErr == nil && (!untilExit || waitErr == nil):
		return result, nil
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return "", fmt.Errorf("%s transfer timed out: %w", name, errors.Join(transferErr, waitErr))
	case transferErr == nil:
		return "", fmt.Errorf("%s failed (%w); %s stderr: %q", name, waitErr, name, stderr.b)
	case waitErr != nil:
		return "", fmt.Errorf("%s transfer failed (%w): %w; %s stderr: %q", name, waitErr, transferErr, name, stderr.b)
	default:
		return "", fmt.Errorf("%s transfer failed: %w; %s stderr: %q", name, transferErr, name, stderr.b)
	}
}

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	b   []byte
	max int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > t.max {
		t.b = t.b[len(t.b)-t.max:]
	}
	return len(p), nil
}

// BootstrapTarget prepares the guest through the broker. The guest receiver
// applies GuestFloorScript (the DOCKER-USER floor), pulls ImageRef by digest,
// and checks that the pulled image carries that digest. Before the broker
// starts, the host writes bootstrap.json with guest_bootstrap "unconfirmed"
// and no egress_floor_sha256. Only a matching ack replaces it with the
// confirmed record. No error path removes it, so a session cannot start on a
// guest whose bootstrap is unconfirmed. Two bootstraps of one target on this
// host run one at a time.
func (b BrokeredTarget) BootstrapTarget(ctx context.Context, req BootstrapRequest) (_ BootstrapResult, err error) {
	if strings.HasPrefix(req.TargetID, "-") {
		return BootstrapResult{}, fmt.Errorf("target id must not start with '-': %q", req.TargetID)
	}
	if err := checkGuestImageRef(req.ImageRef); err != nil {
		return BootstrapResult{}, err
	}
	if len(req.GuestFloorScript) == 0 || len(req.GuestFloorScript) > maxFloorScriptBytes {
		return BootstrapResult{}, fmt.Errorf("guest floor script must be 1 to %d bytes", maxFloorScriptBytes)
	}
	result, err := bootstrapResult(b.Contract, req)
	if err != nil {
		return BootstrapResult{}, err
	}
	// A broker command that cannot run sends nothing, so it must fail before
	// the record changes.
	argv, err := b.brokerArgv(req.TargetID)
	if err != nil {
		return BootstrapResult{}, err
	}
	bootstrapRoot := filepath.Dir(result.ManifestPath)
	if err := mkdirAllSynced(bootstrapRoot); err != nil {
		return BootstrapResult{}, err
	}
	// The parent of a name in bootstrapRoot is that root, opened without a
	// follow. Each write below goes through this descriptor, which holds the
	// lock, so a swapped path cannot redirect a write after the lock.
	dir, _, err := rootio.OpenParentDirectoryNoFollow(result.ManifestPath)
	if err != nil {
		return BootstrapResult{}, err
	}
	defer func() { err = errors.Join(err, endHostLock(dir)) }()
	if err := lockHostDirectory(ctx, dir); err != nil {
		return BootstrapResult{}, err
	}
	manifestName := filepath.Base(result.ManifestPath)
	sum := sha256.Sum256(req.GuestFloorScript)
	floorDigest := hex.EncodeToString(sum[:])
	result.Manifest.GuestBootstrap = GuestTransferUnconfirmed
	if err := writeManifestIn(dir, manifestName, result.Manifest); err != nil {
		return BootstrapResult{}, err
	}
	if _, err := runPinned(ctx, "broker", argv, nil, false, func(conn io.ReadWriteCloser) (string, error) {
		return "", sendBootstrap(conn, req.ImageRef, req.GuestFloorScript, floorDigest)
	}); err != nil {
		return BootstrapResult{}, err
	}
	result.Manifest.GuestBootstrap = ""
	result.Manifest.EgressFloorSHA256 = floorDigest
	if err := writeManifestIn(dir, manifestName, result.Manifest); err != nil {
		return BootstrapResult{}, err
	}
	return result, nil
}

// writeManifestIn writes value as the manifest name in dir through the
// descriptor, staged, synced, and renamed into place with mode 0600.
func writeManifestIn(dir *os.File, name string, value any) error {
	content, err := manifestContent(value)
	if err != nil {
		return err
	}
	return writeManifestAt(dir, name, content, 0o600, ".manifest-")
}

func (b BrokeredTarget) StartSession(context.Context, StartSessionRequest) (SessionResult, error) {
	return SessionResult{}, errSessionNotImplemented
}

func (b BrokeredTarget) FinishSession(context.Context, FinishSessionRequest) (SessionResult, error) {
	return SessionResult{}, errSessionNotImplemented
}
