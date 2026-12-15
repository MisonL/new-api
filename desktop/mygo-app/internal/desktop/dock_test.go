package desktop

import (
	"testing"
	"time"
)

func waitDockCall(t *testing.T, calls <-chan bool, want bool) {
	t.Helper()
	select {
	case got := <-calls:
		if got != want {
			t.Fatalf("dock visibility = %v, want %v", got, want)
		}
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for dock visibility %v", want)
	}
}

func TestDockVisibilityFollowsAnyVisibleWindow(t *testing.T) {
	calls := make(chan bool, 10)
	dock := newDockVisibility(func(visible bool) { calls <- visible })

	dock.SetMain(true)
	dock.SetService(true)
	dock.SetMain(false)
	dock.SetService(false)

	waitDockCall(t, calls, true)
	waitDockCall(t, calls, false)
}

func TestDockVisibilityIgnoresNoChange(t *testing.T) {
	calls := make(chan bool, 10)
	dock := newDockVisibility(func(visible bool) { calls <- visible })

	dock.SetMain(true)
	dock.SetMain(true)
	dock.SetService(false)

	waitDockCall(t, calls, true)
	select {
	case extra := <-calls:
		t.Fatalf("unexpected extra dock call %v", extra)
	case <-time.After(50 * time.Millisecond):
	}
}
