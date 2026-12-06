// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

// Package dockerengine holds the --doctor probe of the preview-only
// docker-engine target: rootful Docker Engine on the Linux host kernel.
//
// The probe talks to the daemon socket directly. It runs no docker CLI, so no
// CLI plugin, config file, context, or DOCKER_* variable takes part. It reports
// only one of two fixed words, so nothing the socket returns reaches the
// doctor output.
package dockerengine

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const (
	// StateReachable means a root-owned socket answered the Docker ping.
	StateReachable = "reachable"
	// StateUnreachable covers every other result.
	StateUnreachable = "unreachable"

	// ProbeTimeout bounds the whole probe: connect, request, and response.
	ProbeTimeout = 3 * time.Second

	// RootUID is the owner a rootful Docker Engine socket must have.
	RootUID = 0

	// maxResponseBytes bounds what the probe reads from the socket.
	maxResponseBytes = 16 << 10
)

// DaemonState reports StateReachable only when socketPath is an absolute,
// clean path to a Unix socket that is not a symlink, wantUID owns it, and it
// answers GET /_ping with status 200, an Api-Version header, and the body OK
// within timeout. Any other result, error, or late answer is StateUnreachable.
func DaemonState(socketPath string, wantUID int, timeout time.Duration) string {
	if !socketOwnedBy(socketPath, wantUID) {
		return StateUnreachable
	}
	if !answersPing(socketPath, timeout) {
		return StateUnreachable
	}
	return StateReachable
}

// socketOwnedBy checks the socket itself with Lstat, so a symlink at the
// socket path fails. The parent directories of the reviewed path belong to
// root, so only root can replace the socket between this check and the dial.
func socketOwnedBy(socketPath string, wantUID int) bool {
	if !filepath.IsAbs(socketPath) || filepath.Clean(socketPath) != socketPath {
		return false
	}
	info, err := os.Lstat(socketPath)
	if err != nil || info.Mode().Type() != os.ModeSocket {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int64(stat.Uid) == int64(wantUID)
}

func answersPing(socketPath string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	dialer := net.Dialer{Deadline: deadline}
	conn, err := dialer.Dial("unix", socketPath)
	if err != nil {
		return false
	}
	defer conn.Close()
	if err := conn.SetDeadline(deadline); err != nil {
		return false
	}
	request, err := http.NewRequest(http.MethodGet, "http://docker/_ping", nil)
	if err != nil {
		return false
	}
	request.Close = true
	if err := request.Write(conn); err != nil {
		return false
	}
	response, err := http.ReadResponse(bufio.NewReader(io.LimitReader(conn, maxResponseBytes)), request)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || response.Header.Get("Api-Version") == "" {
		return false
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 3))
	return err == nil && string(body) == "OK"
}
