package desktop

import "testing"

func TestTrayMenuItemsTolerateMissingCallbacks(t *testing.T) {
	items := trayMenuItems(labelsForLanguage("en"), TrayCallbacks{})
	for _, item := range items {
		if item.Click != nil {
			item.Click(nil, nil)
		}
	}
}
