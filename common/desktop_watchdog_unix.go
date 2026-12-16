//go:build !windows

package common

import (
	"errors"
	"syscall"
)

// desktopParentAlive reports whether pid is still this process's parent and
// can be signalled. The parent check closes the PID-reuse window: once the
// parent dies we are reparented, so a recycled PID is no longer accepted as
// alive. EPERM still means the process is there, just owned by someone else.
func desktopParentAlive(pid int) bool {
	if syscall.Getppid() != pid {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
