// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package remotevm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"

	"github.com/omkhar/workcell/internal/host/hoststate"
	"github.com/omkhar/workcell/internal/host/sessions"
	"github.com/omkhar/workcell/internal/rootio"
)

// sessionCleanupTimeout bounds the stop that removes the container of a
// failed start, which runs also after the context of the start has ended.
const sessionCleanupTimeout = 2 * time.Minute

var errRunArgvPending = errors.New("remote_vm session start needs the docker run argv that the launcher renders; the launcher renderer is pending (roadmap L4-3)")

// StartSession runs the launcher-rendered detached docker run argv on the
// guest through the broker. The host checks the request, the confirmed
// bootstrap and workspace records on disk, and every audit record before the
// broker starts. Only after the guest acks the container does the host write
// the running session record and the chained start audit records. If a write
// fails, or the ack is lost, the target removes the container again and then
// the record. An error ack means the guest removed what the failed run
// created. Starts and finishes of one target on this host run one
// at a time.
func (b BrokeredTarget) StartSession(ctx context.Context, req StartSessionRequest) (_ SessionResult, err error) {
	if len(req.RunArgv) == 0 {
		return SessionResult{}, errRunArgvPending
	}
	sessionID, err := checkStartSession(req)
	if err != nil {
		return SessionResult{}, err
	}
	containerName, err := sessionContainerName(sessionID)
	if err != nil {
		return SessionResult{}, err
	}
	imageRef, err := b.confirmedBootstrap(req.Bootstrap)
	if err != nil {
		return SessionResult{}, err
	}
	bindRoot, err := confirmedGuestBindRoot(req.Materialization)
	if err != nil {
		return SessionResult{}, err
	}
	if err := checkRunArgv(req.RunArgv, imageRef, sessionID, bindRoot); err != nil {
		return SessionResult{}, err
	}
	fields, audit := startedSession(b.Contract, req, sessionID, containerName)
	content, err := sessions.EncodeSessionRecordFrom(nil, fields)
	if err != nil {
		return SessionResult{}, err
	}
	for _, args := range audit {
		if err := hoststate.CheckAuditRecord(req.StartedAt, args); err != nil {
			return SessionResult{}, err
		}
	}
	recordPath := sessionRecordPath(req.Bootstrap, sessionID)
	if err := mkdirAllSynced(filepath.Dir(recordPath)); err != nil {
		return SessionResult{}, err
	}
	dir, err := lockSessionsDirectory(ctx, recordPath)
	if err != nil {
		return SessionResult{}, err
	}
	defer func() { err = errors.Join(err, endHostLock(dir)) }()
	name := sessionRecordName(sessionID)
	if _, err := rootio.LstatAtNoFollow(dir, name); !errors.Is(err, unix.ENOENT) {
		return SessionResult{}, errors.Join(fmt.Errorf("session %s already has a record", sessionID), err)
	}
	argv, err := b.brokerArgv(req.Bootstrap.Manifest.TargetID)
	if err != nil {
		return SessionResult{}, err
	}
	if _, err := runPinned(ctx, "broker", argv, nil, false, func(conn io.ReadWriteCloser) (string, error) {
		return "", sendSessionStart(conn, sessionID, imageRef, req.RunArgv)
	}); err != nil {
		if errors.Is(err, errGuestRefusedSession) {
			return SessionResult{}, err
		}
		// A lost ack can hide a container that the guest started.
		return SessionResult{}, errors.Join(err, b.removeSession(ctx, req.Bootstrap.Manifest.TargetID, sessionID))
	}
	err = writeManifestAt(dir, name, content, 0o600, ".session-")
	for i := 0; err == nil && i < len(audit); i++ {
		_, err = hoststate.AppendAuditRecord(ctx, req.Bootstrap.AuditLogPath, req.StartedAt, audit[i])
	}
	if err != nil {
		// No container may run without its record and audit. After the guest
		// removes the container, the record goes too; a record whose
		// container may still run stays, so FinishSession can remove it.
		if stopErr := b.removeSession(ctx, req.Bootstrap.Manifest.TargetID, sessionID); stopErr != nil {
			return SessionResult{}, errors.Join(err, stopErr)
		}
		if unlinkErr := unix.Unlinkat(int(dir.Fd()), name, 0); !errors.Is(unlinkErr, unix.ENOENT) {
			return SessionResult{}, errors.Join(err, unlinkErr)
		}
		return SessionResult{}, err
	}
	record, err := sessions.DecodeSessionRecord(content, recordPath)
	if err != nil {
		return SessionResult{}, err
	}
	return SessionResult{Record: record, RecordPath: recordPath, AuditLogPath: req.Bootstrap.AuditLogPath}, nil
}

// FinishSession removes the session container on the guest through the
// broker. Only after the guest acks that docker no longer lists it does the
// host append the chained session_finished record and then write the final
// session record. A session whose record is already final returns that record
// and calls no broker, and a container that an earlier attempt removed acks as
// absent, so a teardown that failed can run again.
func (b BrokeredTarget) FinishSession(ctx context.Context, req FinishSessionRequest) (_ SessionResult, err error) {
	if err := checkFinishSession(req); err != nil {
		return SessionResult{}, err
	}
	dir, err := lockSessionsDirectory(ctx, req.Started.RecordPath)
	if err != nil {
		return SessionResult{}, err
	}
	defer func() { err = errors.Join(err, endHostLock(dir)) }()
	name := filepath.Base(req.Started.RecordPath)
	existing, err := rootio.ReadFileAtNoFollow(dir, name, "session record", sessions.MaxSessionRecordBytes)
	if err != nil {
		return SessionResult{}, err
	}
	record, err := sessions.DecodeSessionRecord(existing, req.Started.RecordPath)
	if err != nil {
		return SessionResult{}, err
	}
	result := SessionResult{Record: record, RecordPath: req.Started.RecordPath, AuditLogPath: req.Started.AuditLogPath}
	if sessions.IsTerminalSessionStatus(record.Status) {
		return result, nil
	}
	// The record names the session, its target and its audit log. Each must
	// be the one that this request and the start wrote.
	containerName, err := sessionContainerName(record.SessionID)
	switch {
	case err != nil:
		return SessionResult{}, err
	case name != sessionRecordName(record.SessionID) || record.ContainerName != containerName:
		return SessionResult{}, fmt.Errorf("session record %s does not name session %s and its container", req.Started.RecordPath, record.SessionID)
	case record.TargetKind != b.Contract.TargetKind || record.TargetProvider != b.Contract.TargetProvider:
		return SessionResult{}, fmt.Errorf("session record %s is for target %s/%s", req.Started.RecordPath, record.TargetKind, record.TargetProvider)
	case filepath.Base(filepath.Dir(filepath.Dir(req.Started.RecordPath))) != record.TargetID:
		return SessionResult{}, fmt.Errorf("session record %s is not in the sessions directory of target %s", req.Started.RecordPath, record.TargetID)
	case record.AuditLogPath != req.Started.AuditLogPath:
		return SessionResult{}, fmt.Errorf("session record %s names the audit log %s, not %s", req.Started.RecordPath, record.AuditLogPath, req.Started.AuditLogPath)
	}
	fields, audit := finishedSession(b.Contract, req, record.SessionID, record.TargetID)
	if err := hoststate.CheckAuditRecord(req.FinishedAt, audit); err != nil {
		return SessionResult{}, err
	}
	content, err := sessions.EncodeSessionRecordFrom(existing, fields)
	if err != nil {
		return SessionResult{}, err
	}
	argv, err := b.brokerArgv(record.TargetID)
	if err != nil {
		return SessionResult{}, err
	}
	if _, err := runPinned(ctx, "broker", argv, nil, false, func(conn io.ReadWriteCloser) (string, error) {
		return sendSessionStop(conn, record.SessionID)
	}); err != nil {
		return SessionResult{}, err
	}
	// The audit record goes first: a retry after a failed record write
	// repeats it, and the audit log never lacks it.
	if _, err := hoststate.AppendAuditRecord(ctx, req.Started.AuditLogPath, req.FinishedAt, audit); err != nil {
		return SessionResult{}, err
	}
	if err := writeManifestAt(dir, name, content, 0o600, ".session-"); err != nil {
		return SessionResult{}, err
	}
	if result.Record, err = sessions.DecodeSessionRecord(content, req.Started.RecordPath); err != nil {
		return SessionResult{}, err
	}
	return result, nil
}

// removeSession asks the guest to remove the session container. It runs also
// after the context of the caller has ended, within sessionCleanupTimeout.
func (b BrokeredTarget) removeSession(ctx context.Context, targetID, sessionID string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sessionCleanupTimeout)
	defer cancel()
	argv, err := b.brokerArgv(targetID)
	if err != nil {
		return err
	}
	_, err = runPinned(ctx, "broker", argv, nil, false, func(conn io.ReadWriteCloser) (string, error) {
		return sendSessionStop(conn, sessionID)
	})
	return err
}

// lockSessionsDirectory opens the sessions directory that holds recordPath
// without a follow, and takes its lock.
func lockSessionsDirectory(ctx context.Context, recordPath string) (*os.File, error) {
	dir, _, err := rootio.OpenParentDirectoryNoFollow(recordPath)
	if err != nil {
		return nil, err
	}
	if err := lockHostDirectory(ctx, dir); err != nil {
		return nil, errors.Join(err, endHostLock(dir))
	}
	return dir, nil
}

// confirmedBootstrap reads bootstrap.json again without a follow and returns
// its image ref. The paths of the request must be the paths of its target
// root, the guest must have acked the bootstrap with its egress floor, and
// the record on disk must be the record of the request.
func (b BrokeredTarget) confirmedBootstrap(bootstrap BootstrapResult) (string, error) {
	want := bootstrap.Manifest
	stateRoot := filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(bootstrap.TargetRoot))))
	if bootstrap.TargetRoot != targetRoot(stateRoot, b.Contract.TargetProvider, want.TargetID) ||
		bootstrap.ManifestPath != filepath.Join(bootstrap.TargetRoot, "bootstrap", b.Contract.Bootstrap.ManifestName) ||
		bootstrap.AuditLogPath != filepath.Join(bootstrap.TargetRoot, "workcell.audit.log") {
		return "", fmt.Errorf("bootstrap paths of target %s are not the paths of its target root", want.TargetID)
	}
	var got BootstrapManifest
	if err := readManifestNoFollow(bootstrap.ManifestPath, "bootstrap manifest", &got); err != nil {
		return "", err
	}
	switch {
	case got.GuestBootstrap != "" || !sha256HexPattern.MatchString(got.EgressFloorSHA256):
		return "", fmt.Errorf("bootstrap.json of target %s records no confirmed guest egress floor; bootstrap the target through the broker first", want.TargetID)
	case got != want || got.TargetProvider != b.Contract.TargetProvider:
		return "", fmt.Errorf("bootstrap.json of target %s is not the bootstrap of the request", want.TargetID)
	}
	return got.ImageRef, nil
}

// confirmedGuestBindRoot reads the workspace manifest again without a follow,
// and returns the directory of all materializations on the guest, under which
// a run may bind. The guest must have acked the workspace of the request, at
// an absolute path of the form <root>/materializations/<id>/workspace.
func confirmedGuestBindRoot(materialization MaterializeResult) (string, error) {
	var got WorkspaceManifest
	if err := readManifestNoFollow(materialization.ManifestPath, "workspace manifest", &got); err != nil {
		return "", err
	}
	workspace := materialization.MaterializedWorkspace
	bindRoot := filepath.Dir(filepath.Dir(workspace))
	switch {
	case got.GuestTransfer != "" || got.MaterializedWorkspace != workspace:
		return "", fmt.Errorf("the guest has not confirmed workspace %s", materialization.Manifest.MaterializationID)
	case !filepath.IsAbs(workspace) || workspace != filepath.Join(bindRoot, got.MaterializationID, MaterializedWorktree):
		return "", fmt.Errorf("guest workspace %s is not the workspace of a materialization", workspace)
	}
	return bindRoot, nil
}

// readManifestNoFollow decodes the JSON manifest at path into value, and
// refuses an unknown field.
func readManifestNoFollow(path, label string, value any) error {
	raw, err := rootio.ReadFileNoFollow(path, label, maxManifestBytes)
	if err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return fmt.Errorf("decode %s %s: %w", label, path, err)
	}
	return nil
}
