package desktop

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
)

type TrayCallbacks struct {
	ShowWindow        func()
	ServiceManagement func()
	OpenDataDir       func()
	OpenLogDir        func()
	CheckUpdates      func()
	Quit              func()
}

func loadTrayIcon() ([]byte, error) {
	resources, err := mygo.App.Path(mygo.PathResources)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve resources directory: %w", err)
	}
	icon, err := os.ReadFile(filepath.Join(resources, "tray.png"))
	if err != nil {
		return nil, fmt.Errorf("failed to read tray icon: %w", err)
	}
	return icon, nil
}

func trayMenuItems(labels trayLabels, callbacks TrayCallbacks) []*mygo.MenuItem {
	invoke := func(fn func()) {
		if fn != nil {
			fn()
		}
	}
	return []*mygo.MenuItem{
		{Label: labels.ShowWindow, Click: func(*mygo.MenuItem, *mygo.Window) { invoke(callbacks.ShowWindow) }},
		{Label: labels.ServiceManagement, Click: func(*mygo.MenuItem, *mygo.Window) { invoke(callbacks.ServiceManagement) }},
		mygo.Separator(),
		{Label: labels.OpenDataDir, Click: func(*mygo.MenuItem, *mygo.Window) { invoke(callbacks.OpenDataDir) }},
		{Label: labels.OpenLogDir, Click: func(*mygo.MenuItem, *mygo.Window) { invoke(callbacks.OpenLogDir) }},
		mygo.Separator(),
		{Label: labels.CheckUpdates, Click: func(*mygo.MenuItem, *mygo.Window) { invoke(callbacks.CheckUpdates) }},
		mygo.Separator(),
		{Label: labels.Quit, Click: func(*mygo.MenuItem, *mygo.Window) { invoke(callbacks.Quit) }},
	}
}

func createTray(language string, callbacks TrayCallbacks) (*mygo.Tray, error) {
	icon, err := loadTrayIcon()
	if err != nil {
		return nil, err
	}
	return mygo.NewTray(mygo.TrayOptions{
		ID:             "main-tray",
		Icon:           icon,
		IconIsTemplate: true,
		ToolTip:        "New API",
		Menu:           mygo.NewMenu(trayMenuItems(labelsForLanguage(language), callbacks)),
	})
}

func setDockVisible(visible bool) {
	if visible {
		mygo.App.SetActivationPolicy(mygo.ActivationPolicyRegular)
		return
	}
	mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
}
