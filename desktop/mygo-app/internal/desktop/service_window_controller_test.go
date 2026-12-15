package desktop

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeServiceWindow struct {
	mu      sync.Mutex
	shown   int
	focused int
	closed  int
	onClose func()
}

func (w *fakeServiceWindow) Show() {
	w.mu.Lock()
	w.shown++
	w.mu.Unlock()
}
func (w *fakeServiceWindow) Focus() {
	w.mu.Lock()
	w.focused++
	w.mu.Unlock()
}
func (w *fakeServiceWindow) Close() {
	w.mu.Lock()
	w.closed++
	w.mu.Unlock()
}
func (w *fakeServiceWindow) OnClose(fn func()) { w.onClose = fn }

func TestServiceWindowControllerReusesVisibleWindow(t *testing.T) {
	window := &fakeServiceWindow{}
	controller := &serviceWindowController{factory: func(string) serviceWindowHandle {
		return window
	}}
	var visible []bool
	controller.configure("Service", func(v bool) { visible = append(visible, v) })

	controller.Open()
	controller.Open()

	if window.shown != 1 || window.focused != 1 {
		t.Fatalf("show=%d focus=%d, want 1 and 1", window.shown, window.focused)
	}
	if len(visible) != 2 || !visible[0] || !visible[1] {
		t.Fatalf("visible notifications = %v, want [true true]", visible)
	}
}

func TestServiceWindowControllerCloseDuringCreationDoesNotHoldLock(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	window := &fakeServiceWindow{}
	controller := &serviceWindowController{factory: func(string) serviceWindowHandle {
		close(started)
		<-release
		return window
	}}

	done := make(chan struct{})
	go func() {
		controller.Open()
		close(done)
	}()
	<-started

	closed := make(chan struct{})
	go func() {
		controller.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("Close blocked while the service window was being created")
	}
	close(release)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Open did not finish")
	}
	if window.closed != 1 {
		t.Fatalf("closed=%d, want 1 (the window created after Close must be closed)", window.closed)
	}
}

func TestServiceWindowControllerRecreatesAfterUserClose(t *testing.T) {
	var created atomic.Int32
	windows := []*fakeServiceWindow{{}, {}}
	controller := &serviceWindowController{factory: func(string) serviceWindowHandle {
		index := int(created.Add(1)) - 1
		return windows[index]
	}}
	var visible []bool
	controller.configure("Service", func(v bool) { visible = append(visible, v) })

	controller.Open()
	windows[0].onClose()
	controller.Open()

	if created.Load() != 2 {
		t.Fatalf("factory calls = %d, want 2", created.Load())
	}
	if len(visible) != 3 || !visible[0] || visible[1] || !visible[2] {
		t.Fatalf("visible notifications = %v, want [true false true]", visible)
	}
}
