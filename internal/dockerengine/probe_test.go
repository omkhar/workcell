// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package dockerengine

import (
	"bufio"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const pingOK = "HTTP/1.1 200 OK\r\nApi-Version: 1.47\r\nContent-Length: 2\r\n\r\nOK"

// shortTempDir keeps the socket path under the 104-byte macOS sun_path limit.
// It uses /tmp, not TMPDIR: the hostile-environment lane sets a TMPDIR too
// long for any socket path under it.
func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "de")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// serve listens on a new socket and runs handle for each connection.
func serve(t *testing.T, handle func(net.Conn)) string {
	t.Helper()
	path := filepath.Join(shortTempDir(t), "d.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				handle(conn)
			}()
		}
	}()
	return path
}

// reply reads one request and writes raw back.
func reply(raw string) func(net.Conn) {
	return func(conn net.Conn) {
		request, err := http.ReadRequest(bufio.NewReader(conn))
		if err != nil || request.Method != http.MethodGet || request.URL.Path != "/_ping" {
			return
		}
		_, _ = conn.Write([]byte(raw))
	}
}

func TestDaemonStateReachableOnlyForAnOwnedSocketThatAnswersThePing(t *testing.T) {
	t.Parallel()

	path := serve(t, reply(pingOK))
	if got := DaemonState(path, os.Getuid(), time.Second); got != StateReachable {
		t.Fatalf("DaemonState() = %q, want %q", got, StateReachable)
	}
	if got := DaemonState(path, os.Getuid()+1, time.Second); got != StateUnreachable {
		t.Fatalf("DaemonState() with another owner = %q, want %q", got, StateUnreachable)
	}
}

func TestDaemonStateRefusesHostileAnswers(t *testing.T) {
	t.Parallel()

	for name, raw := range map[string]string{
		"server error":       "HTTP/1.1 500 Internal Server Error\r\nApi-Version: 1.47\r\nContent-Length: 2\r\n\r\nOK",
		"no api version":     "HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nOK",
		"other body":         "HTTP/1.1 200 OK\r\nApi-Version: 1.47\r\nContent-Length: 4\r\n\r\nOKAY",
		"empty body":         "HTTP/1.1 200 OK\r\nApi-Version: 1.47\r\nContent-Length: 0\r\n\r\n",
		"short body":         "HTTP/1.1 200 OK\r\nApi-Version: 1.47\r\nContent-Length: 2\r\n\r\nO",
		"not http":           "OK\n",
		"header flood":       "HTTP/1.1 200 OK\r\nApi-Version: 1.47\r\nX-Flood: " + strings.Repeat("a", 64<<10) + "\r\nContent-Length: 2\r\n\r\nOK",
		"closed at once":     "",
		"redirect":           "HTTP/1.1 301 Moved Permanently\r\nLocation: http://docker/_ping\r\nApi-Version: 1.47\r\nContent-Length: 2\r\n\r\nOK",
		"chunked other body": "HTTP/1.1 200 OK\r\nApi-Version: 1.47\r\nTransfer-Encoding: chunked\r\n\r\n3\r\nOKK\r\n0\r\n\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := serve(t, reply(raw))
			if got := DaemonState(path, os.Getuid(), time.Second); got != StateUnreachable {
				t.Fatalf("DaemonState() = %q, want %q", got, StateUnreachable)
			}
		})
	}
}

func TestDaemonStateStopsAtTheTimeoutWhenTheSocketNeverAnswers(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	path := serve(t, func(net.Conn) { <-release })
	start := time.Now()
	if got := DaemonState(path, os.Getuid(), 200*time.Millisecond); got != StateUnreachable {
		t.Fatalf("DaemonState() = %q, want %q", got, StateUnreachable)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("DaemonState() took %v, want about the 200ms timeout", elapsed)
	}
}

func TestDaemonStateStopsAtTheTimeoutWhenTheBodyNeverEnds(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	path := serve(t, func(conn net.Conn) {
		reply("HTTP/1.1 200 OK\r\nApi-Version: 1.47\r\nContent-Length: 2\r\n\r\nO")(conn)
		<-release
	})
	start := time.Now()
	if got := DaemonState(path, os.Getuid(), 200*time.Millisecond); got != StateUnreachable {
		t.Fatalf("DaemonState() = %q, want %q", got, StateUnreachable)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("DaemonState() took %v, want about the 200ms timeout", elapsed)
	}
}

func TestDaemonStateRefusesAPathThatIsNotTheSocketItself(t *testing.T) {
	t.Parallel()

	socket := serve(t, reply(pingOK))
	dir := shortTempDir(t)
	link := filepath.Join(dir, "l.sock")
	if err := os.Symlink(socket, link); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	regular := filepath.Join(dir, "f.sock")
	if err := os.WriteFile(regular, nil, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	for name, path := range map[string]string{
		"symlink":      link,
		"regular file": regular,
		"directory":    dir,
		"absent":       filepath.Join(dir, "absent.sock"),
		"relative":     strings.TrimPrefix(socket, "/"),
		"not clean":    filepath.Dir(socket) + "/./" + filepath.Base(socket),
		"empty":        "",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := DaemonState(path, os.Getuid(), time.Second); got != StateUnreachable {
				t.Fatalf("DaemonState(%q) = %q, want %q", path, got, StateUnreachable)
			}
		})
	}
}
