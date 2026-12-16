package common

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestDesktopParentPID(t *testing.T) {
	env := func(value string) func(string) string {
		return func(key string) string {
			if key == DesktopParentPIDEnv {
				return value
			}
			return ""
		}
	}

	pid, configured, err := desktopParentPID(env(""))
	if err != nil || configured || pid != 0 {
		t.Fatalf("unset = (%d, %v, %v), want (0, false, nil)", pid, configured, err)
	}

	pid, configured, err = desktopParentPID(env(" 4242 "))
	if err != nil || !configured || pid != 4242 {
		t.Fatalf("valid = (%d, %v, %v), want (4242, true, nil)", pid, configured, err)
	}

	for _, invalid := range []string{"abc", "0", "1", "-5"} {
		if _, _, err := desktopParentPID(env(invalid)); err == nil {
			t.Fatalf("%q must be rejected", invalid)
		}
	}
}

func TestDesktopParentWatchdogClosesWhenTheParentDies(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	calls := 0
	gone := startDesktopParentWatchdog(ctx, 42, 5*time.Millisecond, func(pid int) bool {
		calls++
		if pid != 42 {
			t.Errorf("pid = %d, want 42", pid)
		}
		return calls < 2
	})
	select {
	case <-gone:
	case <-time.After(2 * time.Second):
		t.Fatal("watchdog did not notice the dead parent")
	}
}

func TestDesktopParentWatchdogStopsWithTheContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	gone := startDesktopParentWatchdog(ctx, 42, 5*time.Millisecond, func(int) bool { return true })
	cancel()
	select {
	case <-gone:
		t.Fatal("watchdog must not report a dead parent when it was cancelled")
	case <-time.After(50 * time.Millisecond):
	}
}

func TestDesktopParentAlive(t *testing.T) {
	if !desktopParentAlive(os.Getppid()) {
		t.Fatal("the current process's parent must be reported as alive")
	}
	if desktopParentAlive(os.Getpid()) {
		t.Fatal("a process that is not our parent must be reported as dead")
	}
	if desktopParentAlive(1 << 30) {
		t.Fatal("an unused process id must be reported as dead")
	}
}
