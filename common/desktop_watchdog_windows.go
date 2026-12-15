//go:build windows

package common

import "golang.org/x/sys/windows"

const stillActiveExitCode = 259

// desktopParentAlive opens the parent with the least privilege that still
// lets us read its exit code. A failed open means it is gone (or never
// existed); a successful open with STILL_ACTIVE means it is running.
func desktopParentAlive(pid int) bool {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(handle)
	var code uint32
	if err := windows.GetExitCodeProcess(handle, &code); err != nil {
		return false
	}
	return code == stillActiveExitCode
}
