package desktop

import "testing"

func TestDockVisibilityFollowsAnyVisibleWindow(t *testing.T) {
	var calls []bool
	dock := newDockVisibility(func(visible bool) { calls = append(calls, visible) })

	dock.SetMain(true)
	dock.SetService(true)
	dock.SetMain(false)
	dock.SetService(false)

	want := []bool{true, false}
	if len(calls) != len(want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
	for i := range want {
		if calls[i] != want[i] {
			t.Fatalf("calls = %v, want %v", calls, want)
		}
	}
}

func TestDockVisibilityIgnoresNoChange(t *testing.T) {
	var calls []bool
	dock := newDockVisibility(func(visible bool) { calls = append(calls, visible) })

	dock.SetMain(true)
	dock.SetMain(true)
	dock.SetService(false)

	if len(calls) != 1 || calls[0] != true {
		t.Fatalf("calls = %v, want one true", calls)
	}
}
