package desktop

import "sync"

// dockVisibility mirrors the Tauri shell: the Dock icon stays while any
// window of the app is visible and becomes an accessory when all are hidden.
type dockVisibility struct {
	mu             sync.Mutex
	mainVisible    bool
	serviceVisible bool
	last           bool
	set            func(bool)
}

func newDockVisibility(set func(bool)) *dockVisibility {
	return &dockVisibility{set: set}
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
	if d.set != nil {
		d.set(want)
	}
}
