// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

//go:build linux

package firecracker

import (
	"archive/tar"
	"bufio"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/omkhar/workcell/v2/internal/vmm"
)

// Firecracker as the U-101 spike (spikes/fcch) pinned it; the kernel is B of ADR-005, which has FUSE_FS for mount mode, the same bytes escape/sandbox boots.
const (
	fcURL     = "https://github.com/firecracker-microvm/firecracker/releases/download/v1.17.0/firecracker-v1.17.0-x86_64.tgz"
	fcSHA256  = "06094a1108ae9e82aa4c23a775aa92758f53f1175d422270d9d6162cb9ade558"
	fcMember  = "release-v1.17.0-x86_64/firecracker-v1.17.0-x86_64"
	kernelURL = "https://github.com/cloud-hypervisor/linux/releases/download/ch-release-v7.2.8-20261009/vmlinux-x86_64"
	kernelSHA = "d18d6c3ba91d24e9d7776d2d69afc475674b3a2149bd610304acf9cd2ad4b315"

	port      = 5000 // testdata/guest dials this
	helperEnv = "FIRECRACKER_TEST_HELPER"
	bootLimit = 10 * time.Second
)

func TestConfig(t *testing.T) {
	base := vmm.Config{Binary: "/b/fc", Kernel: "/k", CPUs: 2, MemoryMiB: 512, CID: 3, Dir: "/d"}
	initrd := base
	initrd.Initrd = "/i"
	disks := base
	disks.Image, disks.Workspace, disks.Cmdline = "/root.img", "/work.img", "init=/sbin/init"
	disks.Layers = []vmm.Layer{{Name: "claude", Image: "/l/claude.ext4"}, {Name: "codex", Image: "/l/codex.ext4"}}
	disks.Caches = []vmm.Cache{{Name: "go", Image: "/c/go.ext4"}, {Name: "npm", Image: "/c/npm.ext4", Writable: true}}
	tests := []struct {
		name string
		cfg  vmm.Config
		want string
	}{
		{"initrd only", initrd, `{"boot-source":{"kernel_image_path":"/k","initrd_path":"/i",` + `"boot_args":"console=ttyS0 reboot=k panic=-1 pci=off quiet"},"drives":[],` + `"machine-config":{"vcpu_count":2,"mem_size_mib":512},"vsock":{"guest_cid":3,"uds_path":"/d/vsock"}}`},
		{"disks and cmdline", disks, `{"boot-source":{"kernel_image_path":"/k",` + `"boot_args":"console=ttyS0 reboot=k panic=-1 pci=off quiet init=/sbin/init"},"drives":[` + `{"drive_id":"root","path_on_host":"/root.img","is_root_device":true,"is_read_only":true},` +
			`{"drive_id":"workspace","path_on_host":"/work.img","is_root_device":false,"is_read_only":false},` + `{"drive_id":"claude","path_on_host":"/l/claude.ext4","is_root_device":false,"is_read_only":true},` + `{"drive_id":"codex","path_on_host":"/l/codex.ext4","is_root_device":false,"is_read_only":true},` +
			`{"drive_id":"cache-go","path_on_host":"/c/go.ext4","is_root_device":false,"is_read_only":true},` +
			`{"drive_id":"cache-npm","path_on_host":"/c/npm.ext4","is_root_device":false,"is_read_only":false}],` +
			`"machine-config":{"vcpu_count":2,"mem_size_mib":512},"vsock":{"guest_cid":3,"uds_path":"/d/vsock"}}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := encode(tc.cfg); string(got) != tc.want {
				t.Errorf("encode:\n got %s\nwant %s", got, tc.want)
			}
		})
	}
}

// TestPin is the regression test of C6 (S-1003, I10): the mask Firecracker is forked under holds --cpus of the CPUs the supervisor may run on, and no other.
func TestPin(t *testing.T) {
	all, odd := unix.CPUSet{}, unix.CPUSet{0xaaaa} // every CPU; CPUs 1, 3, ... 15
	all.Fill()
	tests := []struct {
		name string
		cur  unix.CPUSet
		n    int
		want uint64 // bit c is CPU c
	}{
		{"the first two", all, 2, 0b11}, {"only CPUs it may run on", odd, 3, 0b101010},
		{"all it has when asked for more", odd, 9, 0xaaaa}, {"none", all, 0, 0},
	}
	for _, tc := range tests {
		if pin(&tc.cur, tc.n); uint64(tc.cur[0]) != tc.want {
			t.Errorf("%s: pin(%d) = %b, want %b", tc.name, tc.n, tc.cur[0], tc.want)
		}
	}
}

// inputs are the pinned binary and kernel, the initramfs built from testdata/guest or from the init, and, for a guest with a root image, the image and the
// init's command line. cpus and memoryMiB size the guest; zero means 2 and 512.
type inputs struct {
	binary, kernel, initrd, image, cmdline string
	cpus, memoryMiB                        int
}

// needKVM skips a test that boots a guest where it cannot.
func needKVM(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("the pinned Firecracker and kernel are linux/amd64 builds")
	}
	if f, err := os.OpenFile("/dev/kvm", os.O_RDWR, 0); err != nil {
		t.Skipf("no usable /dev/kvm: %v", err)
	} else {
		_ = f.Close()
	}
}

func TestFirecracker(t *testing.T) {
	needKVM(t)
	in := fetch(t)
	ctx := context.Background()

	t.Run("check", func(t *testing.T) {
		if err := New(vmm.Config{Binary: in.binary}).Check(ctx); err != nil {
			t.Fatalf("Check on this host: %v", err)
		}
		missing := filepath.Join(t.TempDir(), "missing")
		if err := New(vmm.Config{Binary: missing}).Check(ctx); err == nil {
			t.Fatal("Check passed with a missing binary")
		} else {
			t.Logf("vmm check missing_binary=%q", err)
		}
	})

	t.Run("boot-and-stop", func(t *testing.T) {
		m, conn, _, bootMS := boot(t, in)
		short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		if err := m.Wait(short); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Wait with an ended context: %v", err)
		}
		if gone(m.cmd.Process.Pid) {
			t.Fatal("Wait with an ended context killed the guest")
		}
		t0 := time.Now()
		_ = conn.Close() // the guest reboots on EOF
		wait, cancel := context.WithTimeout(ctx, bootLimit)
		defer cancel()
		if err := m.Wait(wait); err != nil {
			t.Fatalf("Wait after the guest's shutdown: %v", err)
		}
		t.Logf("vmm boot_ms=%d teardown_ms=%d", bootMS, time.Since(t0).Milliseconds())
		if err := m.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})

	t.Run("force-kill", func(t *testing.T) {
		m, conn, dir, _ := boot(t, in)
		defer conn.Close()
		if err := os.WriteFile(filepath.Join(dir, "keep"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Listen(port + 1); err == nil {
			t.Fatal("Listen after Start was accepted")
		}
		if err := m.Start(ctx); err == nil {
			t.Fatal("a second Start was accepted")
		}
		pid := m.cmd.Process.Pid
		t0 := time.Now()
		if err := m.Kill(); err != nil {
			t.Fatalf("Kill: %v", err)
		}
		wait, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		err := m.Wait(wait)
		if err == nil || !strings.Contains(err.Error(), "killed") {
			t.Fatalf("Wait after Kill = %v, want an error that says killed", err)
		}
		t.Logf("vmm kill_ms=%d wait=%q", time.Since(t0).Milliseconds(), err)
		if !gone(pid) {
			t.Fatalf("firecracker pid %d is still there after Kill and Wait", pid)
		}
		if err := m.Kill(); err != nil {
			t.Fatalf("second Kill: %v", err)
		}
		if err := m.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if left := list(t, dir); !slices.Equal(left, []string{"keep"}) {
			t.Fatalf("after Close, Dir holds %q, want only the file the test put there", left)
		}
	})

	t.Run("supervisor-killed", func(t *testing.T) {
		dir := shortDir(t)
		helper := exec.Command(os.Args[0], "-test.run=^TestHelper$")
		helper.Env = append(os.Environ(), helperEnv+"="+strings.Join([]string{dir, in.binary, in.kernel, in.initrd}, "\n"))
		var stderr bytes.Buffer
		helper.Stderr = &stderr
		out := must(helper.StdoutPipe())
		if err := helper.Start(); err != nil {
			t.Fatal(err)
		}
		stop := time.AfterFunc(30*time.Second, func() { _ = helper.Process.Kill() })
		line, err := bufio.NewReader(out).ReadString('\n')
		stop.Stop()
		pid, convErr := strconv.Atoi(strings.TrimSpace(line))
		if err != nil || convErr != nil {
			_ = helper.Process.Kill()
			_ = helper.Wait()
			t.Fatalf("helper printed %q (%v); stderr:\n%s", line, err, stderr.String())
		}
		t0 := time.Now()
		if err := helper.Process.Kill(); err != nil { // SIGKILL on the supervisor
			t.Fatal(err)
		}
		_ = helper.Wait()
		var orphans []string
		for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			orphans = scanProc(dir)
			if gone(pid) && len(orphans) == 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("after SIGKILL of the supervisor: firecracker pid %d gone=%t, processes naming %s: %v", pid, gone(pid), dir, orphans)
			}
		}
		t.Logf("vmm supervisor_killed vmm_gone_ms=%d orphans=0", time.Since(t0).Milliseconds())
	})
}

// TestHelper is the supervisor that supervisor-killed SIGKILLs: it boots a guest in the directory its parent chose, prints the VMM's pid once the guest said
// hello, and then waits to be killed. It skips unless the parent set helperEnv.
func TestHelper(t *testing.T) {
	v := os.Getenv(helperEnv)
	if v == "" {
		t.Skip("the helper of TestFirecracker/supervisor-killed")
	}
	f := strings.Split(v, "\n")
	if len(f) != 4 {
		t.Fatalf("%s holds %d fields, want 4", helperEnv, len(f))
	}
	in := inputs{binary: f[1], kernel: f[2], initrd: f[3]}
	m := in.machine(t, f[0], nil)
	ln := must(m.Listen(port))
	if err := m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	c := must(ln.Accept())
	if _, err := bufio.NewReader(c).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	fmt.Println(m.cmd.Process.Pid)
	time.Sleep(time.Minute)
}

// machine is a Machine over the inputs in dir, closed when the test ends.
func (in inputs) machine(t *testing.T, dir string, console io.Writer) *Machine {
	t.Helper()
	m := New(vmm.Config{Binary: in.binary, Kernel: in.kernel, Initrd: in.initrd, Image: in.image, Cmdline: in.cmdline,
		CPUs: cmp.Or(in.cpus, 2), MemoryMiB: cmp.Or(in.memoryMiB, 512), CID: 3, Console: console, Dir: dir})
	t.Cleanup(func() { _ = m.Close() })
	return m
}

// boot is launch, then the guest's hello.
func boot(t *testing.T, in inputs) (m *Machine, conn net.Conn, dir string, bootMS int64) {
	t.Helper()
	m, conn, dir, bootMS = launch(t, in)
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil || line != "hello\n" {
		t.Fatalf("guest said %q (%v), want hello", line, err)
	}
	return m, conn, dir, bootMS
}

// consoleFile is a file for the guest's console, logged if the test fails.
func consoleFile(t *testing.T) *os.File {
	t.Helper()
	console := must(os.Create(filepath.Join(t.TempDir(), "console.txt")))
	t.Cleanup(func() {
		_ = console.Close()
		if b, _ := os.ReadFile(console.Name()); t.Failed() {
			t.Logf("console:\n%s", b)
		}
	})
	return console
}

// launch starts a guest in a fresh short Dir and returns it with the guest's connection, once the guest dialled.
func launch(t *testing.T, in inputs) (m *Machine, conn net.Conn, dir string, bootMS int64) {
	t.Helper()
	dir = shortDir(t)
	m = in.machine(t, dir, consoleFile(t))
	ln := must(m.Listen(port))
	t0 := time.Now()
	if err := m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := ln.(interface{ SetDeadline(time.Time) error }).SetDeadline(time.Now().Add(bootLimit)); err != nil {
		t.Fatal(err)
	}
	var err error
	if conn, err = ln.Accept(); err != nil {
		t.Fatalf("no vsock connection from the guest within %v: %v", bootLimit, err)
	}
	return m, conn, dir, time.Since(t0).Milliseconds()
}

// shortDir is a fresh directory whose vsock socket paths fit sun_path.
func shortDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if len(dir) > 80 {
		var err error
		if dir, err = os.MkdirTemp("", "wc"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
	}
	return dir
}

func list(t *testing.T, dir string) (names []string) {
	t.Helper()
	ents := must(os.ReadDir(dir))
	for _, e := range ents {
		names = append(names, e.Name())
	}
	return names
}

// gone reports whether pid is no process, or a zombie waiting for its reaper.
func gone(pid int) bool {
	if err := syscall.Kill(pid, 0); err != nil {
		return true
	}
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	_, state, _ := strings.Cut(string(b), ") ")
	return err != nil || strings.HasPrefix(state, "Z")
}

// scanProc returns the pids whose command line names dir.
func scanProc(dir string) (pids []string) {
	ents, _ := os.ReadDir("/proc")
	for _, e := range ents {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		if b, err := os.ReadFile("/proc/" + e.Name() + "/cmdline"); err == nil && bytes.Contains(b, []byte(dir+"/")) {
			pids = append(pids, e.Name())
		}
	}
	return pids
}

// fetch is the pinned inputs with testdata/guest as /init.
func fetch(t *testing.T) inputs {
	t.Helper()
	binary, kernel := pinned(t)
	dir := t.TempDir()
	return inputs{binary: binary, kernel: kernel, initrd: initramfs(t, dir, file{"init", build(t, dir, "./testdata/guest")})}
}

// pins holds the pinned binary and kernel, downloaded once per test binary into a directory that TestMain removes.
var pins struct {
	sync.Once
	dir, binary, kernel string
	err                 error
}

func TestMain(m *testing.M) {
	code := m.Run()
	if pins.dir != "" {
		_ = os.RemoveAll(pins.dir)
	}
	os.Exit(code)
}

// pinned downloads the pinned inputs and checks their digests before anything is used.
func pinned(t *testing.T) (binary, kernel string) {
	t.Helper()
	pins.Do(func() {
		dl, err := os.MkdirTemp("", "wcpin")
		if err != nil {
			pins.err = err
			return
		}
		pins.dir = dl
		var tgz string
		var errs [2]error
		var wg sync.WaitGroup
		wg.Go(func() { tgz, errs[0] = download(dl, fcURL, "firecracker.tgz", fcSHA256) })
		wg.Go(func() { pins.kernel, errs[1] = download(dl, kernelURL, "vmlinux", kernelSHA) })
		wg.Wait()
		if pins.err = errors.Join(errs[:]...); pins.err != nil {
			return
		}
		pins.binary = filepath.Join(dl, "firecracker")
		pins.err = untar(tgz, fcMember, pins.binary)
	})
	if pins.err != nil {
		t.Fatal(pins.err)
	}
	return pins.binary, pins.kernel
}

// build compiles pkg for the guest and returns the binary.
func build(t *testing.T, dir, pkg string) []byte {
	t.Helper()
	out := filepath.Join(dir, filepath.Base(pkg))
	cmd := exec.Command("go", "build", "-trimpath", "-o", out, pkg)
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH=amd64")
	if o, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build %s: %v\n%s", pkg, err, o)
	}
	b := must(os.ReadFile(out))
	return b
}

// download fetches url into dir/name and compares its SHA-256 with want.
func download(dir, url, name, want string) (string, error) {
	path := filepath.Join(dir, name)
	c := http.Client{Timeout: 3 * time.Minute}
	resp, err := c.Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), resp.Body)
	if err = errors.Join(err, f.Close()); err != nil {
		return "", err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return "", fmt.Errorf("%s: sha256 %s, pinned %s", name, got, want)
	}
	return path, nil
}

// untar writes the one regular member of a gzipped tar to out, executable.
func untar(archive, member, out string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if err != nil {
			return fmt.Errorf("%s in %s: %w", member, archive, err)
		}
		if h.Name != member || h.Typeflag != tar.TypeReg {
			continue
		}
		w, err := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
		if err != nil {
			return err
		}
		_, err = io.Copy(w, tr)
		return errors.Join(err, w.Close())
	}
}

// newc returns one entry of a "newc" cpio archive: the 110-byte header, the name and its NUL padded to 4, then the data padded to 4.
func newc(name string, mode uint32, data []byte) []byte {
	var b bytes.Buffer
	fields := []uint32{1, mode, 0, 0, 1, 0, uint32(len(data)), 0, 0, 0, 0, uint32(len(name) + 1), 0}
	b.WriteString("070701")
	for _, f := range fields { // ino mode uid gid nlink mtime filesize devmajor devminor rdevmajor rdevminor namesize check
		fmt.Fprintf(&b, "%08X", f)
	}
	b.WriteString(name)
	b.WriteByte(0)
	b.Write(make([]byte, -b.Len()&3))
	b.Write(data)
	b.Write(make([]byte, -b.Len()&3))
	return b.Bytes()
}

// file is one executable of an initramfs, by its name at the root.
type file struct {
	name string
	data []byte
}

// initramfs writes an uncompressed cpio of the files into dir and returns its path.
func initramfs(t *testing.T, dir string, files ...file) string {
	t.Helper()
	var b []byte
	for _, f := range files {
		b = append(b, newc(f.name, 0o100755, f.data)...)
	}
	path := filepath.Join(dir, "initramfs.cpio")
	if err := os.WriteFile(path, append(b, newc("TRAILER!!!", 0, nil)...), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// must is the value of a setup step that cannot fail in a working test; a failure panics.
func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
