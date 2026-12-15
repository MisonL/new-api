package desktop

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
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
	dock := newDockVisibility(setDockVisible)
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
			dock.SetMain(true)
			window.OnClose(func(event *mygo.CloseEvent) {
				if quit == nil || quit.ShouldBlockClose() {
					event.PreventDefault()
					window.Hide()
					dock.SetMain(false)
					return
				}
				mainWindows.Clear(window)
				dock.SetMain(false)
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
	serviceWindows.configure(serviceManagementWindowTitle(language), dock.SetService)

	mygo.BindAs("Shell", NewShellService())

	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		quit.BeginQuit()
	})
	mygo.App.OnSecondInstance(func([]string, string) {
		if mainWindows.Show() {
			dock.SetMain(true)
			return
		}
		serviceWindows.Open()
	})

	mygo.App.WhenReady(func() {
		if rolledBack := mygo.Updater.RolledBack(); rolledBack != "" {
			log.Printf("update to %s was rolled back after its first start did not finish", rolledBack)
		}

		showMainWindow := func() {
			if mainWindows.Show() {
				dock.SetMain(true)
			}
		}

		tray, err := createTray(language, TrayCallbacks{
			ShowWindow:        showMainWindow,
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
