package desktop

import (
	"log"
	"sync"

	"github.com/egoist/mygo"
)

type serviceWindowHandle interface {
	Show()
	Focus()
	Close()
	OnClose(func())
}

type mygoServiceWindow struct {
	window *mygo.Window
}

func (h mygoServiceWindow) Show()  { h.window.Show() }
func (h mygoServiceWindow) Focus() { h.window.Focus() }
func (h mygoServiceWindow) Close() { h.window.Close() }
func (h mygoServiceWindow) OnClose(fn func()) {
	h.window.OnClose(func(*mygo.CloseEvent) { fn() })
}

func newMyGoServiceWindow(title string) serviceWindowHandle {
	return mygoServiceWindow{window: mygo.NewWindow(mygo.WindowOptions{
		Title:           title,
		URL:             serviceScheme + "://localhost/index.html",
		Width:           980,
		Height:          760,
		MinWidth:        860,
		MinHeight:       620,
		BackgroundColor: mainWindowBackground,
		Page: mygo.PageOptions{
			Untrusted:     true,
			PreloadScript: serviceWindowPreload(title),
		},
	})}
}

type serviceWindowController struct {
	mu          sync.Mutex
	window      serviceWindowHandle
	title       string
	notifier    *visibilityNotifier
	creating    bool
	pendingOpen bool
	generation  uint64
	factory     func(title string) serviceWindowHandle
}

// visibilityNotifier delivers visibility changes off the window mutex, so a
// callback that waits for the UI thread cannot deadlock with OnClose.
type visibilityNotifier struct {
	mu      sync.Mutex
	fn      func(bool)
	queue   []bool
	started bool
	wake    chan struct{}
}

func newVisibilityNotifier() *visibilityNotifier {
	return &visibilityNotifier{wake: make(chan struct{}, 1)}
}

func (n *visibilityNotifier) set(fn func(bool)) {
	n.mu.Lock()
	n.fn = fn
	n.mu.Unlock()
}

func (n *visibilityNotifier) notify(visible bool) {
	n.mu.Lock()
	n.queue = append(n.queue, visible)
	start := !n.started
	n.started = true
	n.mu.Unlock()
	if start {
		go n.loop()
	}
	select {
	case n.wake <- struct{}{}:
	default:
	}
}

func (n *visibilityNotifier) loop() {
	for range n.wake {
		for {
			n.mu.Lock()
			if len(n.queue) == 0 {
				n.mu.Unlock()
				break
			}
			visible := n.queue[0]
			n.queue = n.queue[1:]
			fn := n.fn
			n.mu.Unlock()
			if fn != nil {
				fn(visible)
			}
		}
	}
}

func (c *serviceWindowController) configure(title string, onVisible func(bool)) {
	c.mu.Lock()
	c.title = title
	if c.notifier == nil {
		c.notifier = newVisibilityNotifier()
	}
	c.notifier.set(onVisible)
	c.mu.Unlock()
}

func (c *serviceWindowController) notifyLocked(visible bool) {
	if c.notifier != nil {
		c.notifier.notify(visible)
	}
}

func (c *serviceWindowController) Open() {
	c.mu.Lock()
	if c.window != nil {
		window := c.window
		c.mu.Unlock()
		window.Show()
		window.Focus()
		c.mu.Lock()
		if c.window == window {
			c.notifyLocked(true)
		}
		c.mu.Unlock()
		return
	}
	if c.creating {
		c.pendingOpen = true
		c.mu.Unlock()
		return
	}
	c.creating = true
	generation := c.generation
	title := c.title
	factory := c.factory
	if factory == nil {
		factory = newMyGoServiceWindow
	}
	c.mu.Unlock()

	window, ok := createServiceWindow(factory, title)
	if !ok {
		c.mu.Lock()
		c.creating = false
		c.pendingOpen = false
		c.notifyLocked(false)
		c.mu.Unlock()
		return
	}
	window.OnClose(func() {
		c.mu.Lock()
		if c.window == window {
			c.window = nil
			c.notifyLocked(false)
		}
		c.mu.Unlock()
	})

	c.mu.Lock()
	c.creating = false
	if c.generation != generation {
		pending := c.pendingOpen
		c.pendingOpen = false
		c.notifyLocked(false)
		c.mu.Unlock()
		window.Close()
		if pending {
			c.Open()
		}
		return
	}
	c.window = window
	c.pendingOpen = false
	c.notifyLocked(true)
	c.mu.Unlock()
}

func createServiceWindow(factory func(string) serviceWindowHandle, title string) (handle serviceWindowHandle, ok bool) {
	defer func() {
		if recovered := recover(); recovered != nil {
			log.Printf("failed to create service window: %v", recovered)
			handle = nil
			ok = false
		}
	}()
	return factory(title), true
}

func (c *serviceWindowController) Close() {
	c.mu.Lock()
	window := c.window
	c.window = nil
	c.pendingOpen = false
	c.generation++
	if window != nil {
		c.notifyLocked(false)
	}
	c.mu.Unlock()
	if window != nil {
		window.Close()
	}
}
