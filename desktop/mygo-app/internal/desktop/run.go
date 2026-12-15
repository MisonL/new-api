package desktop

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

// Run wires the desktop shell: legacy paths, service protocol, sidecar state
// machine, tray, main window and quit handling.
func Run() error {
	if err := applyLegacyPaths(); err != nil {
		return err
	}
	dataDir, logDir, err := legacyPaths(runtime.GOOS, os.Getenv)
	if err != nil {
		return err
	}
	configPath := filepath.Join(dataDir, runtimeConfigFileName)
	secretsPath := filepath.Join(dataDir, secretsFileName)

	if !mygo.App.RequestSingleInstanceLock() {
		return nil
	}

	manager := NewManager()
	serviceWindows := &serviceWindowController{}
	mainWindows := &mainWindowController{}
	language := resolveLanguage(os.Getenv)
	fatal := newFatalReporter(fatalReporterConfig{
		LogDir:     logDir,
		Logs:       manager.SnapshotLogs,
		RolledBack: mygo.Updater.RolledBack,
	})
	updates := newUpdateController(updateControllerConfig{Language: language})

	var (
		app  *App
		quit *QuitState
	)

	app = NewApp(configPath, secretsPath, dataDir, manager, BootstrapHooks{
		OpenServiceWindow: serviceWindows.Open,
		Fatal: func(diagnosis Diagnosis) {
			if quit != nil {
				quit.BeginQuit()
			}
			fatal.Report(diagnosis)
		},
		CreateMainWindow: func(url string) {
			window := createMainWindowForURL(url, dataDir)
			mainWindows.Set(window)
			window.OnClose(func(event *mygo.CloseEvent) {
				if quit == nil || quit.ShouldBlockClose() {
					event.PreventDefault()
					window.Hide()
					return
				}
				mainWindows.Clear(window)
			})
		},
	})
	app.SetEnvironment(os.Getenv)
	manager.SetExitHandler(app.HandleSidecarExit)

	quit = NewQuitState(
		func(ctx context.Context) {
			app.SetQuitting(true)
			manager.Stop(ctx)
		},
		func() { mygo.App.Quit() },
	)

	handler := newServiceHandler(serviceHandlerConfig{
		App:         app,
		AppDataDir:  dataDir,
		ConfigPath:  configPath,
		LogDir:      logDir,
		Env:         os.Getenv,
		CloseWindow: serviceWindows.Close,
	})
	if err := mygo.Protocol.HandleFunc(serviceScheme, handler.ServeHTTP); err != nil {
		return fmt.Errorf("failed to register %s protocol: %w", serviceScheme, err)
	}
	serviceWindows.configure(serviceManagementWindowTitle(language))

	mygo.BindAs("Shell", NewShellService())

	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		quit.BeginQuit()
	})
	mygo.App.OnSecondInstance(func([]string, string) {
		mainWindows.Show()
	})

	mygo.App.WhenReady(func() {
		if rolledBack := mygo.Updater.RolledBack(); rolledBack != "" {
			log.Printf("update to %s was rolled back after its first start did not finish", rolledBack)
		}

		tray, err := createTray(language, TrayCallbacks{
			ShowWindow:        mainWindows.Show,
			ServiceManagement: serviceWindows.Open,
			OpenDataDir:       func() { openDirectory(filepath.Join(dataDir, "data")) },
			OpenLogDir:        func() { openDirectory(logDir) },
			CheckUpdates:      func() { go updates.Check(true) },
			Quit:              quit.RequestQuit,
		})
		if err != nil {
			log.Printf("failed to create tray: %v", err)
			quit.RequestQuit()
			return
		}
		_ = tray

		go func() {
			if err := app.Bootstrap(); err != nil {
				log.Printf("desktop startup failed: %v", err)
				return
			}
			mygo.Updater.ConfirmStart()
			time.Sleep(20 * time.Second)
			updates.Check(false)
		}()
	})

	return mygo.App.Run()
}

func openDirectory(target string) {
	if err := os.MkdirAll(target, privateDirectoryMode); err != nil {
		log.Printf("failed to create directory %s: %v", target, err)
	}
	if err := openPath(target); err != nil {
		log.Printf("failed to open directory %s: %v", target, err)
	}
}

type serviceWindowController struct {
	mu     sync.Mutex
	window *mygo.Window
	title  string
}

func (c *serviceWindowController) configure(title string) {
	c.mu.Lock()
	c.title = title
	c.mu.Unlock()
}

func (c *serviceWindowController) Open() {
	c.mu.Lock()
	if c.window != nil {
		window := c.window
		c.mu.Unlock()
		window.Show()
		window.Focus()
		return
	}
	window := mygo.NewWindow(mygo.WindowOptions{
		Title:           c.title,
		URL:             serviceScheme + "://localhost/index.html",
		Width:           980,
		Height:          760,
		MinWidth:        860,
		MinHeight:       620,
		BackgroundColor: mainWindowBackground,
		Page: mygo.PageOptions{
			Untrusted:     true,
			PreloadScript: serviceWindowPreload(c.title),
		},
	})
	window.OnClose(func(*mygo.CloseEvent) {
		c.mu.Lock()
		if c.window == window {
			c.window = nil
		}
		c.mu.Unlock()
	})
	c.window = window
	c.mu.Unlock()
}

func (c *serviceWindowController) Close() {
	c.mu.Lock()
	window := c.window
	c.window = nil
	c.mu.Unlock()
	if window != nil {
		window.Close()
	}
}
