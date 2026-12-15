//go:build !windows

package common

import (
	"errors"
	"syscall"
)

// desktopParentAlive reports whether pid exists and can be signalled. EPERM
// still means the process is there, just owned by someone else.
func desktopParentAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
