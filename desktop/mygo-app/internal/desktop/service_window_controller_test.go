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

func expectVisibility(t *testing.T, ch <-chan bool, want ...bool) {
	t.Helper()
	for _, expected := range want {
		select {
		case got := <-ch:
			if got != expected {
				t.Fatalf("visibility = %v, want %v", got, expected)
			}
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for visibility %v", expected)
		}
	}
}

func TestServiceWindowControllerReusesVisibleWindow(t *testing.T) {
	window := &fakeServiceWindow{}
	controller := &serviceWindowController{factory: func(string) serviceWindowHandle {
		return window
	}}
	visible := make(chan bool, 10)
	controller.configure("Service", func(v bool) { visible <- v })

	controller.Open()
	controller.Open()

	if window.shown != 1 || window.focused != 1 {
		t.Fatalf("show=%d focus=%d, want 1 and 1", window.shown, window.focused)
	}
	expectVisibility(t, visible, true, true)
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
	visible := make(chan bool, 10)
	controller.configure("Service", func(v bool) { visible <- v })

	controller.Open()
	windows[0].onClose()
	controller.Open()

	if created.Load() != 2 {
		t.Fatalf("factory calls = %d, want 2", created.Load())
	}
	expectVisibility(t, visible, true, false, true)
}

func TestServiceWindowControllerOpenDuringCancelledCreationReopens(t *testing.T) {
	started := make(chan struct{})
	releaseFirst := make(chan struct{})
	first := &fakeServiceWindow{}
	second := &fakeServiceWindow{}
	var calls atomic.Int32
	controller := &serviceWindowController{factory: func(string) serviceWindowHandle {
		if calls.Add(1) == 1 {
			close(started)
			<-releaseFirst
			return first
		}
		return second
	}}
	visible := make(chan bool, 10)
	controller.configure("Service", func(v bool) { visible <- v })

	done := make(chan struct{})
	go func() {
		controller.Open()
		close(done)
	}()
	<-started
	controller.Close()
	controller.Open() // queued while the first creation is still in flight
	close(releaseFirst)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("first Open did not finish")
	}
	if calls.Load() != 2 {
		t.Fatalf("factory calls = %d, want 2", calls.Load())
	}
	if first.closed != 1 {
		t.Fatalf("cancelled window closed=%d, want 1", first.closed)
	}
	if second.closed != 0 {
		t.Fatalf("reopened window closed=%d, want 0", second.closed)
	}
	expectVisibility(t, visible, false, true)
}

func TestServiceWindowControllerRecoversFromFactoryPanic(t *testing.T) {
	second := &fakeServiceWindow{}
	var calls atomic.Int32
	controller := &serviceWindowController{factory: func(string) serviceWindowHandle {
		if calls.Add(1) == 1 {
			panic("window creation failed")
		}
		return second
	}}
	visible := make(chan bool, 10)
	controller.configure("Service", func(v bool) { visible <- v })

	controller.Open()
	controller.Open()

	if calls.Load() != 2 {
		t.Fatalf("factory calls = %d, want 2 after panic recovery", calls.Load())
	}
	expectVisibility(t, visible, false, true)
}

func TestServiceWindowControllerCloseClearsPendingOpen(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	window := &fakeServiceWindow{}
	var calls atomic.Int32
	controller := &serviceWindowController{factory: func(string) serviceWindowHandle {
		calls.Add(1)
		close(started)
		<-release
		return window
	}}
	visible := make(chan bool, 10)
	controller.configure("Service", func(v bool) { visible <- v })

	done := make(chan struct{})
	go func() {
		controller.Open()
		close(done)
	}()
	<-started
	controller.Open() // pending while creating
	controller.Close()
	close(release)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Open did not finish")
	}
	if calls.Load() != 1 {
		t.Fatalf("factory calls = %d, want 1 after Close cleared pending open", calls.Load())
	}
	if window.closed != 1 {
		t.Fatalf("window closed=%d, want 1", window.closed)
	}
	expectVisibility(t, visible, false)
}
