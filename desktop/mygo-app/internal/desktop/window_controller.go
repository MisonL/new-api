package desktop

import "sync"

type focusableWindow interface {
	Show()
	Focus()
	Restore()
	Close()
}

// mainWindowController owns the main window reference so both the app state
// machine and the second-instance handler can show the same window.
type mainWindowController struct {
	mu     sync.Mutex
	window focusableWindow
}

func (c *mainWindowController) Set(window focusableWindow) {
	c.mu.Lock()
	c.window = window
	c.mu.Unlock()
}

// Replace stores window and returns the previous one so callers can close it
// after its ownership has been removed.
func (c *mainWindowController) Replace(window focusableWindow) focusableWindow {
	c.mu.Lock()
	old := c.window
	c.window = window
	c.mu.Unlock()
	return old
}

func (c *mainWindowController) Owns(window focusableWindow) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.window != nil && c.window == window
}

func (c *mainWindowController) Clear(window focusableWindow) {
	c.mu.Lock()
	if c.window != nil && c.window == window {
		c.window = nil
	}
	c.mu.Unlock()
}

func (c *mainWindowController) Show() bool {
	c.mu.Lock()
	window := c.window
	c.mu.Unlock()
	if window == nil {
		return false
	}
	window.Restore()
	window.Show()
	window.Focus()
	return true
}
