package desktop

import (
	"context"
	"testing"
)

func TestQuitStateStopsSidecarOnce(t *testing.T) {
	stops := 0
	quits := 0
	state := NewQuitState(
		func(context.Context) { stops++ },
		func() { quits++ },
	)
	if !state.ShouldBlockClose() {
		t.Fatal("a window close must be blocked before quitting starts")
	}
	state.BeginQuit()
	state.BeginQuit()
	if state.StopCount() != 1 || stops != 1 {
		t.Fatalf("stop count = %d, stops = %d, want 1", state.StopCount(), stops)
	}
	if !state.Quitting() {
		t.Fatal("state must report quitting")
	}
	if state.ShouldBlockClose() {
		t.Fatal("window close must be allowed while quitting")
	}
	if quits != 0 {
		t.Fatal("BeginQuit must not request the application quit")
	}
	state.RequestQuit()
	if quits != 1 {
		t.Fatalf("quit calls = %d, want 1", quits)
	}
}

func TestQuitStateCancelAllowsANewQuit(t *testing.T) {
	stops := 0
	state := NewQuitState(func(context.Context) { stops++ }, func() {})
	state.BeginQuit()
	state.Cancel()
	if state.Quitting() {
		t.Fatal("a canceled quit must clear the quitting flag")
	}
	if !state.ShouldBlockClose() {
		t.Fatal("a canceled quit must restore close blocking")
	}
	state.BeginQuit()
	if stops != 2 {
		t.Fatalf("stops = %d, want 2", stops)
	}
}
