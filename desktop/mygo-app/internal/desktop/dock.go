package desktop

import "sync"

// dockVisibility mirrors the Tauri shell: the Dock icon stays while any
// window of the app is visible and becomes an accessory when all are hidden.
// Notifications run on a worker goroutine so macOS policy calls never block
// the window mutex.
type dockVisibility struct {
	mu             sync.Mutex
	mainVisible    bool
	serviceVisible bool
	last           bool
	notifier       *visibilityNotifier
}

func newDockVisibility(set func(bool)) *dockVisibility {
	notifier := newVisibilityNotifier()
	notifier.set(set)
	return &dockVisibility{notifier: notifier}
}

func (d *dockVisibility) SetMain(visible bool) {
	d.mu.Lock()
	d.mainVisible = visible
	d.refreshLocked()
	d.mu.Unlock()
}

func (d *dockVisibility) SetService(visible bool) {
	d.mu.Lock()
	d.serviceVisible = visible
	d.refreshLocked()
	d.mu.Unlock()
}

func (d *dockVisibility) refreshLocked() {
	want := d.mainVisible || d.serviceVisible
	if want == d.last {
		return
	}
	d.last = want
	if d.notifier != nil {
		d.notifier.notify(want)
	}
}
