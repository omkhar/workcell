// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package hoststate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/omkhar/workcell/internal/bashquote"
	"github.com/omkhar/workcell/internal/host/auditlog"
	"github.com/omkhar/workcell/internal/host/launcher"
)

// auditLockAttempts and auditLockBackoff give the bounded wait for the
// audit-log lock of acquire_audit_log_lock in scripts/workcell (about 30 s).
const (
	auditLockAttempts = 1500
	auditLockBackoff  = 20 * time.Millisecond
)

var (
	// auditRecordKeyPattern is a lowercase field name, as the writers emit.
	auditRecordKeyPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	// auditTimestampPattern is the UTC form of `date -u '+%Y-%m-%dT%H:%M:%SZ'`.
	auditTimestampPattern = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$`)
	// auditDigestPattern is a record_digest value: a lowercase hex SHA-256.
	auditDigestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// AppendAuditRecord appends one record to the chained audit log at path and
// returns its record_digest. The line has the format of
// append_audit_record_to_path in scripts/workcell, and the writer takes the
// same <path>.lock, so Go and bash records form one chain. Each token is
// quoted with bashquote.Quote, which the ocsf decoder reads back unchanged.
//
// The writer fails closed before the lock on a record that the chain verifier
// cannot give back unchanged: a timestamp in another form, no args, an arg
// that is not key=value with a lowercase key, a reserved or repeated key, or a
// value with a NUL byte or invalid UTF-8. It reads the previous record_digest
// and appends through one descriptor that auditlog.OpenAppend checked. It
// refuses a log whose last line has no newline or a malformed record_digest,
// and a record that would pass a read limit of the audit log.
func AppendAuditRecord(ctx context.Context, path, timestamp string, args []string) (string, error) {
	if err := CheckAuditRecord(timestamp, args); err != nil {
		return "", err
	}
	lockDir := path + ".lock"
	pid := os.Getpid()
	for attempt := 1; ; attempt++ {
		acquired, err := launcher.AcquireProfileLock(lockDir, pid)
		if err != nil {
			return "", err
		}
		if acquired {
			break
		}
		if attempt >= auditLockAttempts {
			return "", fmt.Errorf("could not acquire the audit-log lock for %s", path)
		}
		if err := sleepContext(ctx, auditLockBackoff); err != nil {
			return "", err
		}
	}
	digest, appendErr := appendChainedAuditRecord(ctx, path, timestamp, args)
	for attempt := 1; ; attempt++ {
		err := launcher.ReleaseProfileLock(lockDir, pid)
		if !errors.Is(err, launcher.ErrProfileLockTransitionBusy) || attempt >= auditLockAttempts {
			if err = errors.Join(appendErr, err); err != nil {
				return "", err
			}
			return digest, nil
		}
		time.Sleep(auditLockBackoff)
	}
}

// CheckAuditRecord accepts only a record that the decoder returns unchanged
// and that keeps the NUL-joined digest input unambiguous. AppendAuditRecord
// runs it first; a caller runs it before a step that it cannot undo, so a
// record that would fail does not leave that step unaudited.
func CheckAuditRecord(timestamp string, args []string) error {
	if !auditTimestampPattern.MatchString(timestamp) {
		return fmt.Errorf("audit timestamp %q must be UTC in the form 2006-01-02T15:04:05Z", timestamp)
	}
	if _, err := time.Parse("2006-01-02T15:04:05Z", timestamp); err != nil {
		return fmt.Errorf("audit timestamp %q is not a valid time: %w", timestamp, err)
	}
	if len(args) == 0 {
		return errors.New("audit record needs at least one key=value arg")
	}
	seen := make(map[string]struct{}, len(args))
	for _, arg := range args {
		key, value, ok := strings.Cut(arg, "=")
		if !ok || !auditRecordKeyPattern.MatchString(key) {
			return fmt.Errorf("audit record arg %q must be key=value with a lowercase key", arg)
		}
		switch key {
		case "timestamp", "prev_digest", "record_digest":
			return fmt.Errorf("audit record arg %q uses a key that the writer owns", arg)
		}
		if _, dup := seen[key]; dup {
			return fmt.Errorf("audit record repeats the key %q", key)
		}
		seen[key] = struct{}{}
		if strings.IndexByte(value, 0) >= 0 || !utf8.ValidString(value) {
			return fmt.Errorf("audit record value of %q must be valid UTF-8 and free of NUL", key)
		}
	}
	return nil
}

// appendChainedAuditRecord runs under the audit-log lock.
func appendChainedAuditRecord(ctx context.Context, path, timestamp string, args []string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	file, err := auditlog.OpenAppend(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	// The previous digest is the last record_digest value in the log, as the
	// sed in append_audit_record_to_path reads it.
	prevDigest := ""
	chained := false
	size := 0
	lastByte := byte('\n')
	if err := auditlog.ForEachLineOf(file, func(line string, _ int) error {
		size += len(line)
		lastByte = line[len(line)-1]
		if index := strings.LastIndex(line, "record_digest="); index >= 0 {
			chained = true
			prevDigest, _, _ = strings.Cut(strings.TrimSuffix(line[index+len("record_digest="):], "\n"), " ")
		}
		return nil
	}); err != nil {
		return "", err
	}
	if lastByte != '\n' {
		return "", fmt.Errorf("audit log %s ends in a partial line; a record would join it", path)
	}
	if chained && !auditDigestPattern.MatchString(prevDigest) {
		return "", fmt.Errorf("audit log %s ends its chain with a malformed record_digest %q", path, prevDigest)
	}
	digest := AuditRecordDigest(prevDigest, timestamp, args)
	var line strings.Builder
	line.WriteString("timestamp=" + bashquote.Quote(timestamp) + " ")
	for _, arg := range args {
		line.WriteString(bashquote.Quote(arg) + " ")
	}
	if prevDigest != "" {
		line.WriteString("prev_digest=" + prevDigest + " ")
	}
	line.WriteString("record_digest=" + digest + " \n")
	if line.Len() > auditlog.MaxLineBytes || size+line.Len() > auditlog.MaxLogBytes {
		return "", fmt.Errorf("audit record of %d bytes would pass a read limit of %s", line.Len(), path)
	}
	// One write of the whole line, with O_APPEND, so a reader sees no part of
	// another writer between its bytes.
	if _, err := file.WriteString(line.String()); err != nil {
		return "", err
	}
	if err := file.Sync(); err != nil {
		return "", err
	}
	return digest, nil
}

// sleepContext waits for d or until ctx ends.
func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
