//go:build windows

package desktop

import (
	"testing"

	"golang.org/x/sys/windows"
)

func TestCloseProcessJobClosesHandle(t *testing.T) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatalf("CreateJobObject: %v", err)
	}
	closeProcessJob(uintptr(job))
	if err := windows.TerminateJobObject(job, 0); err == nil {
		t.Fatal("job handle must be closed after closeProcessJob")
	}
}

func TestCloseProcessJobIgnoresZero(t *testing.T) {
	closeProcessJob(0)
}
