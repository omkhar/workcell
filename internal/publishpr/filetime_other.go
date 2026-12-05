//go:build !linux

package publishpr

import (
	"time"

	"golang.org/x/sys/unix"
)

// setFileTime sets the access and modification time of the open file fd to
// t, in microseconds.
func setFileTime(fd int, t time.Time) error {
	tv := timevalNotAfter(t)
	return unix.Futimes(fd, []unix.Timeval{tv, tv})
}
