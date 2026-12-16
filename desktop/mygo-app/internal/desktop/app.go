package desktop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"
)

// BootstrapHooks are the side effects the state machine needs. main wires the
// real windows; tests inject fakes.
type BootstrapHooks struct {
	OpenServiceWindow func()
	Fatal             func(Diagnosis)
	CreateMainWindow  func(url string)

	LoadConfig    func(path string, env func(string) string) (RuntimeConfig, error)
	LoadSecrets   func(path string) (Secrets, error)
	PortAvailable func(port uint16) error
	WaitReady     func(ctx context.Context, port uint16, attempts int, interval time.Duration) error
}

// App is the desktop startup state machine: config -> secrets -> preflight ->
// sidecar -> readiness -> main window.
type App struct {
	configPath  string
	secretsPath string
	appDataDir  string
	manager     *Manager
	hooks       BootstrapHooks
	env         func(string) string

	mu          sync.Mutex
	starting    bool
	ready       bool
	quitting    bool
	config      RuntimeConfig
	configError string
	diagnosis   *Diagnosis
	lastError   string
	pendingExit *sidecarExit
}

type sidecarExit struct {
	pid    int
	code   int
	signal string
}

func NewApp(configPath, secretsPath, appDataDir string, manager *Manager, hooks BootstrapHooks) *App {
	app := &App{
		configPath:  configPath,
		secretsPath: secretsPath,
		appDataDir:  appDataDir,
		manager:     manager,
		hooks:       hooks,
		env:         nil,
	}
	if app.hooks.LoadConfig == nil {
		app.hooks.LoadConfig = loadOrCreateRuntimeConfig
	}
	if app.hooks.LoadSecrets == nil {
		app.hooks.LoadSecrets = loadOrCreateSecrets
	}
	if app.hooks.PortAvailable == nil {
		app.hooks.PortAvailable = ensurePortAvailable
	}
	if app.hooks.WaitReady == nil {
		app.hooks.WaitReady = func(ctx context.Context, port uint16, attempts int, interval time.Duration) error {
			token := ""
			if app.manager != nil {
				token = app.manager.InstanceToken()
			}
			return waitForReadyWithToken(ctx, port, token, attempts, interval)
		}
	}
	if app.hooks.OpenServiceWindow == nil {
		app.hooks.OpenServiceWindow = func() {}
	}
	if app.hooks.Fatal == nil {
		app.hooks.Fatal = func(Diagnosis) {}
	}
	if app.hooks.CreateMainWindow == nil {
		app.hooks.CreateMainWindow = func(string) {}
	}
	return app
}

func (a *App) SetEnvironment(env func(string) string) {
	a.env = env
}

func (a *App) SetQuitting(quitting bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.quitting = quitting
}

func (a *App) Quitting() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.quitting
}

func (a *App) Bootstrap() error {
	a.mu.Lock()
	if a.starting {
		a.mu.Unlock()
		return errors.New("desktop sidecar startup is already in progress")
	}
	if a.manager != nil && a.manager.Running() {
		a.mu.Unlock()
		return errors.New("desktop sidecar is already running")
	}
	if a.manager == nil {
		a.mu.Unlock()
		return errors.New("desktop sidecar manager is not configured")
	}
	a.starting = true
	a.ready = false
	a.diagnosis = nil
	a.lastError = ""
	a.configError = ""
	a.pendingExit = nil
	a.mu.Unlock()

	err := a.bootstrap()
	a.mu.Lock()
	a.starting = false
	pendingExit := a.pendingExit
	a.pendingExit = nil
	if err != nil {
		a.lastError = err.Error()
	} else {
		a.ready = true
	}
	a.mu.Unlock()
	if err == nil && pendingExit != nil {
		a.HandleSidecarExit(pendingExit.pid, pendingExit.code, pendingExit.signal)
	}
	return err
}

func (a *App) bootstrap() error {
	if a.Quitting() {
		return errors.New("desktop startup cancelled during quit")
	}
	env := a.env
	if env == nil {
		env = os.Getenv
	}
	config, err := a.hooks.LoadConfig(a.configPath, env)
	if err != nil {
		a.mu.Lock()
		a.configError = err.Error()
		a.mu.Unlock()
		return a.fail(err)
	}
	secrets, err := a.hooks.LoadSecrets(a.secretsPath)
	if err != nil {
		return a.fail(err)
	}
	a.mu.Lock()
	a.config = config
	a.mu.Unlock()

	if err := a.hooks.PortAvailable(config.Port); err != nil {
		return a.fail(err)
	}
	if a.Quitting() {
		return errors.New("desktop startup cancelled during quit")
	}
	if err := a.manager.Start(config, secrets, a.appDataDir); err != nil {
		return a.fail(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := a.hooks.WaitReady(ctx, config.Port, readyProbeAttempts, readyProbeInterval); err != nil {
		return a.fail(err)
	}
	if a.Quitting() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), sidecarStopTimeout+sidecarKillTimeout+time.Second)
		a.manager.Stop(stopCtx)
		stopCancel()
		return errors.New("desktop startup cancelled during quit")
	}
	a.hooks.CreateMainWindow(fmt.Sprintf("http://127.0.0.1:%d/", config.Port))
	return nil
}

func (a *App) fail(err error) error {
	if a.manager != nil {
		ctx, cancel := context.WithTimeout(context.Background(), sidecarStopTimeout+sidecarKillTimeout+time.Second)
		a.manager.Stop(ctx)
		cancel()
	}
	if a.Quitting() {
		return err
	}
	var logs []string
	if a.manager != nil {
		logs = a.manager.SnapshotLogs()
	}
	diagnosis := diagnose(err.Error(), logs)
	a.mu.Lock()
	a.diagnosis = &diagnosis
	a.mu.Unlock()
	if isServiceRecoverable(diagnosis) {
		a.hooks.OpenServiceWindow()
	} else {
		a.hooks.Fatal(diagnosis)
	}
	return err
}

// RetryStartup is only available when no sidecar is running.
func (a *App) RetryStartup() error {
	if a.manager != nil && a.manager.Running() {
		return errors.New("desktop sidecar is already running")
	}
	return a.Bootstrap()
}

// HandleSidecarExit reacts to an unexpected exit after startup. Events for an
// older process (for example one replaced by a retry) are ignored.
func (a *App) HandleSidecarExit(pid int, code int, signal string) {
	a.mu.Lock()
	if a.quitting {
		a.mu.Unlock()
		return
	}
	if a.starting {
		a.pendingExit = &sidecarExit{pid: pid, code: code, signal: signal}
		a.mu.Unlock()
		return
	}
	a.mu.Unlock()
	if a.manager != nil && pid > 0 && pid != a.manager.LastPID() {
		return
	}
	detail := fmt.Sprintf("desktop sidecar exited unexpectedly (code=%d, signal=%s)", code, signal)
	var logs []string
	if a.manager != nil {
		logs = a.manager.SnapshotLogs()
	}
	diagnosis := diagnose(detail, logs)
	a.mu.Lock()
	a.diagnosis = &diagnosis
	a.ready = false
	a.lastError = detail
	a.mu.Unlock()
	if isServiceRecoverable(diagnosis) {
		a.hooks.OpenServiceWindow()
	} else {
		a.hooks.Fatal(diagnosis)
	}
}

func (a *App) Ready() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.ready
}

func (a *App) Starting() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.starting
}

// AppSnapshot is the read-only state the service management page renders.
type AppSnapshot struct {
	Starting    bool
	Ready       bool
	Running     bool
	Port        uint16
	ConfigError string
	Diagnosis   *Diagnosis
}

func (a *App) Snapshot() AppSnapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	snapshot := AppSnapshot{
		Starting:    a.starting,
		Ready:       a.ready,
		Port:        a.config.Port,
		ConfigError: a.configError,
	}
	if a.manager != nil {
		snapshot.Running = a.manager.Running()
	}
	if a.diagnosis != nil {
		diagnosis := *a.diagnosis
		snapshot.Diagnosis = &diagnosis
	}
	return snapshot
}

func (a *App) LastError() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.lastError
}

func (a *App) Diagnosis() (Diagnosis, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.diagnosis == nil {
		return Diagnosis{}, false
	}
	return *a.diagnosis, true
}
