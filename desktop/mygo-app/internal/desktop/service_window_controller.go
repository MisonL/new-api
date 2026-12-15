package desktop

import (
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
	mu         sync.Mutex
	window     serviceWindowHandle
	title      string
	onVisible  func(bool)
	creating   bool
	generation uint64
	factory    func(title string) serviceWindowHandle
}

func (c *serviceWindowController) configure(title string, onVisible func(bool)) {
	c.mu.Lock()
	c.title = title
	c.onVisible = onVisible
	c.mu.Unlock()
}

func (c *serviceWindowController) Open() {
	c.mu.Lock()
	if c.window != nil {
		window := c.window
		c.mu.Unlock()
		window.Show()
		window.Focus()
		c.notifyVisible(true)
		return
	}
	if c.creating {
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

	window := factory(title)
	window.OnClose(func() {
		c.mu.Lock()
		if c.window == window {
			c.window = nil
		}
		c.mu.Unlock()
		c.notifyVisible(false)
	})

	c.mu.Lock()
	c.creating = false
	if c.generation != generation {
		c.mu.Unlock()
		window.Close()
		c.notifyVisible(false)
		return
	}
	c.window = window
	c.mu.Unlock()
	c.notifyVisible(true)
}

func (c *serviceWindowController) Close() {
	c.mu.Lock()
	window := c.window
	c.window = nil
	c.generation++
	c.mu.Unlock()
	if window != nil {
		window.Close()
		c.notifyVisible(false)
	}
}

func (c *serviceWindowController) notifyVisible(visible bool) {
	c.mu.Lock()
	onVisible := c.onVisible
	c.mu.Unlock()
	if onVisible != nil {
		onVisible(visible)
	}
}
