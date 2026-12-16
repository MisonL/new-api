//go:build windows

package common

import (
	"errors"

	"golang.org/x/sys/windows"
)

const stillActiveExitCode = 259

// desktopParentAlive opens the parent with the least privilege that still
// lets us read its exit code. Only ERROR_INVALID_PARAMETER means the process
// does not exist; transient or permission errors keep treating it as alive so
// a watchdog never stops a healthy sidecar because one probe failed.
func desktopParentAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return windowsProcessProbeError(err)
	}
	defer windows.CloseHandle(handle)
	var code uint32
	if err := windows.GetExitCodeProcess(handle, &code); err != nil {
		return true
	}
	return code == stillActiveExitCode
}

func windowsProcessProbeError(err error) bool {
	return !errors.Is(err, windows.ERROR_INVALID_PARAMETER)
}
