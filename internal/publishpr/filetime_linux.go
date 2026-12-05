//go:build linux

package publishpr

import (
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// setFileTime sets the access and modification time of the open file fd to
// t. It calls utimensat with no path, as futimens does, so it needs no /proc.
func setFileTime(fd int, t time.Time) error {
	ts := unix.NsecToTimespec(t.UnixNano())
	times := [2]unix.Timespec{ts, ts}
	_, _, errno := unix.Syscall6(unix.SYS_UTIMENSAT, uintptr(fd), 0, uintptr(unsafe.Pointer(&times[0])), 0, 0, 0)
	if errno != 0 {
		return errno
	}
	return nil
}
