//go:build !windows

package desktop

import (
	"errors"
	"os/exec"
	"syscall"
)

func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func attachProcessJob(int) (uintptr, error) {
	return 0, nil
}

func closeProcessJob(uintptr) {}

func terminateProcessTree(_ uintptr, pid int) {
	_ = syscall.Kill(-pid, syscall.SIGTERM)
}

func killProcessTree(_ uintptr, pid int) {
	_ = syscall.Kill(-pid, syscall.SIGKILL)
}

func exitStatus(err error) (int, string) {
	if err == nil {
		return 0, ""
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code := exitErr.ExitCode()
		if status, ok := exitErr.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return code, status.Signal().String()
		}
		return code, ""
	}
	return -1, ""
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
