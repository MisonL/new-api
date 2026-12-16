//go:build windows

package common

import (
	"errors"
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsProcessProbeErrorClassification(t *testing.T) {
	if windowsProcessProbeError(windows.ERROR_INVALID_PARAMETER) {
		t.Fatal("ERROR_INVALID_PARAMETER must mean the process is gone")
	}
	if !windowsProcessProbeError(windows.ERROR_ACCESS_DENIED) {
		t.Fatal("ERROR_ACCESS_DENIED must not be treated as a dead parent")
	}
	if !windowsProcessProbeError(errors.New("other")) {
		t.Fatal("unknown probe errors must default to alive")
	}
}
