package desktop

import "testing"

type testWindow struct {
	shown   int
	focus   int
	restore int
	closed  int
}

func (w *testWindow) Show()    { w.shown++ }
func (w *testWindow) Focus()   { w.focus++ }
func (w *testWindow) Restore() { w.restore++ }
func (w *testWindow) Close()   { w.closed++ }

func TestMainWindowControllerFocusesExistingWindow(t *testing.T) {
	controller := &mainWindowController{}
	window := &testWindow{}
	controller.Set(window)

	controller.Show()
	controller.Show()

	if window.shown != 2 || window.focus != 2 || window.restore != 2 {
		t.Fatalf("show=%d focus=%d restore=%d, want 2 each", window.shown, window.focus, window.restore)
	}
	if window.closed != 0 {
		t.Fatalf("close=%d, want 0", window.closed)
	}
}

func TestMainWindowControllerIgnoresNilWindow(t *testing.T) {
	controller := &mainWindowController{}
	controller.Show()
	controller.Clear(nil)
}

func TestMainWindowControllerClearOnlyRemovesTheMatchingWindow(t *testing.T) {
	controller := &mainWindowController{}
	current := &testWindow{}
	stale := &testWindow{}
	controller.Set(current)

	controller.Clear(stale)
	controller.Show()
	if current.shown != 1 {
		t.Fatalf("current window show=%d after clearing a stale window, want 1", current.shown)
	}

	controller.Clear(current)
	controller.Show()
	if current.shown != 1 {
		t.Fatalf("current window show=%d after clearing itself, want 1", current.shown)
	}
}
