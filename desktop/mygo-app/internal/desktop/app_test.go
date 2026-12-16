package desktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func writeSleepingSidecar(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the test sidecar is a POSIX shell script")
	}
	path := filepath.Join(t.TempDir(), "sidecar.sh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nsleep 30\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func baseBootstrapHooks() BootstrapHooks {
	return BootstrapHooks{
		LoadConfig: func(string, func(string) string) (RuntimeConfig, error) {
			return RuntimeConfig{Version: runtimeConfigVersion, Port: 3999}, nil
		},
		LoadSecrets: func(string) (Secrets, error) {
			return Secrets{SessionSecret: "session", CryptoSecret: "crypto"}, nil
		},
		PortAvailable: func(uint16) error { return nil },
		WaitReady: func(context.Context, uint16, int, time.Duration) error {
			return nil
		},
	}
}

func newTestApp(t *testing.T, hooks BootstrapHooks, sidecarPath string) *App {
	t.Helper()
	manager := NewManager()
	manager.sidecarPath = sidecarPath
	manager.baseEnv = func() []string {
		return []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")}
	}
	app := NewApp(
		filepath.Join(t.TempDir(), runtimeConfigFileName),
		filepath.Join(t.TempDir(), secretsFileName),
		t.TempDir(),
		manager,
		hooks,
	)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		manager.Stop(ctx)
	})
	return app
}

func TestBootstrapSuccessCreatesMainWindow(t *testing.T) {
	hooks := baseBootstrapHooks()
	var windowURL string
	hooks.CreateMainWindow = func(url string) { windowURL = url }
	app := newTestApp(t, hooks, writeSleepingSidecar(t))

	if err := app.Bootstrap(); err != nil {
		t.Fatalf("Bootstrap returned error: %v", err)
	}
	if !app.Ready() {
		t.Fatal("app must be ready after a successful bootstrap")
	}
	if windowURL != "http://127.0.0.1:3999/" {
		t.Fatalf("main window URL = %q, want http://127.0.0.1:3999/", windowURL)
	}
	if !app.manager.Running() {
		t.Fatal("sidecar must still be running after a successful bootstrap")
	}
}

func TestBootstrapRecoverableFailureOpensServiceWindow(t *testing.T) {
	hooks := baseBootstrapHooks()
	hooks.WaitReady = func(context.Context, uint16, int, time.Duration) error {
		return errors.New("bind: address already in use")
	}
	var serviceCalls, fatalCalls int
	hooks.OpenServiceWindow = func() { serviceCalls++ }
	hooks.Fatal = func(Diagnosis) { fatalCalls++ }
	app := newTestApp(t, hooks, writeSleepingSidecar(t))

	err := app.Bootstrap()
	if err == nil {
		t.Fatal("Bootstrap must fail when readiness fails")
	}
	if serviceCalls != 1 || fatalCalls != 0 {
		t.Fatalf("service window calls = %d, fatal calls = %d, want 1 and 0", serviceCalls, fatalCalls)
	}
	if app.manager.Running() {
		t.Fatal("a failed bootstrap must stop the sidecar")
	}
	diagnosis, ok := app.Diagnosis()
	if !ok || !strings.HasPrefix(diagnosis.Title, "Port ") {
		t.Fatalf("diagnosis = %+v, want a port-in-use diagnosis", diagnosis)
	}
}

func TestBootstrapFatalFailureShowsDialog(t *testing.T) {
	hooks := baseBootstrapHooks()
	hooks.WaitReady = func(context.Context, uint16, int, time.Duration) error {
		return errors.New("spawn sidecar: no such file or directory")
	}
	var serviceCalls, fatalCalls int
	hooks.OpenServiceWindow = func() { serviceCalls++ }
	hooks.Fatal = func(Diagnosis) { fatalCalls++ }
	app := newTestApp(t, hooks, writeSleepingSidecar(t))

	if err := app.Bootstrap(); err == nil {
		t.Fatal("Bootstrap must fail when readiness fails")
	}
	if fatalCalls != 1 || serviceCalls != 0 {
		t.Fatalf("service window calls = %d, fatal calls = %d, want 0 and 1", serviceCalls, fatalCalls)
	}
}

func TestBootstrapRejectsConcurrentStart(t *testing.T) {
	hooks := baseBootstrapHooks()
	entered := make(chan struct{})
	release := make(chan struct{})
	hooks.WaitReady = func(context.Context, uint16, int, time.Duration) error {
		close(entered)
		<-release
		return nil
	}
	app := newTestApp(t, hooks, writeSleepingSidecar(t))

	done := make(chan error, 1)
	go func() { done <- app.Bootstrap() }()
	<-entered
	if err := app.Bootstrap(); err == nil || !strings.Contains(err.Error(), "already in progress") {
		t.Fatalf("second Bootstrap error = %v, want an in-progress error", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("first Bootstrap returned error: %v", err)
	}
}

func TestRetryRejectedWhileSidecarRuns(t *testing.T) {
	app := newTestApp(t, baseBootstrapHooks(), writeSleepingSidecar(t))
	if err := app.Bootstrap(); err != nil {
		t.Fatalf("Bootstrap returned error: %v", err)
	}
	if err := app.RetryStartup(); err == nil || !strings.Contains(err.Error(), "already running") {
		t.Fatalf("RetryStartup error = %v, want an already-running error", err)
	}
}

func TestUnexpectedExitInvokesFatalUnlessQuitting(t *testing.T) {
	var fatalCalls int
	hooks := baseBootstrapHooks()
	hooks.Fatal = func(Diagnosis) { fatalCalls++ }
	app := newTestApp(t, hooks, writeSleepingSidecar(t))
	if err := app.Bootstrap(); err != nil {
		t.Fatalf("Bootstrap returned error: %v", err)
	}
	pid := app.manager.PID()

	app.SetQuitting(true)
	app.HandleSidecarExit(pid, 1, "")
	if fatalCalls != 0 {
		t.Fatal("an exit during quit must not show the fatal dialog")
	}
	app.SetQuitting(false)
	app.HandleSidecarExit(pid, 1, "")
	if fatalCalls != 1 {
		t.Fatalf("fatal calls = %d, want 1", fatalCalls)
	}
}

func TestUnexpectedSidecarExitThroughManagerReportsDiagnosis(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test sidecar is a POSIX shell script")
	}
	hooks := baseBootstrapHooks()
	fatal := make(chan Diagnosis, 1)
	hooks.Fatal = func(d Diagnosis) { fatal <- d }
	script := filepath.Join(t.TempDir(), "exiting-sidecar.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nsleep 0.2\nexit 7\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	app := newTestApp(t, hooks, script)
	app.manager.SetExitHandler(app.HandleSidecarExit)

	if err := app.Bootstrap(); err != nil {
		t.Fatalf("Bootstrap returned error: %v", err)
	}
	pid := app.manager.LastPID()
	if pid <= 0 {
		t.Fatal("manager did not record the sidecar pid")
	}
	select {
	case diagnosis := <-fatal:
		if diagnosis.Title == "" {
			t.Fatal("fatal diagnosis has an empty title")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("unexpected sidecar exit did not reach the fatal handler")
	}
}

func TestBootstrapCancelledWhenQuittingDuringReadiness(t *testing.T) {
	hooks := baseBootstrapHooks()
	entered := make(chan struct{})
	release := make(chan struct{})
	hooks.WaitReady = func(context.Context, uint16, int, time.Duration) error {
		close(entered)
		<-release
		return nil
	}
	windowCreated := make(chan struct{}, 1)
	hooks.CreateMainWindow = func(string) { windowCreated <- struct{}{} }
	app := newTestApp(t, hooks, writeSleepingSidecar(t))

	done := make(chan error, 1)
	go func() { done <- app.Bootstrap() }()
	<-entered
	app.SetQuitting(true)
	close(release)
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Bootstrap must be cancelled while quitting")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Bootstrap did not return after quit")
	}
	if len(windowCreated) != 0 {
		t.Fatal("a quitting app must not create the main window")
	}
	if app.manager.Running() {
		t.Fatal("the sidecar must be stopped when startup is cancelled")
	}
}

func TestHandleSidecarExitIgnoredWhileStarting(t *testing.T) {
	hooks := baseBootstrapHooks()
	fatalCalls := 0
	hooks.Fatal = func(Diagnosis) { fatalCalls++ }
	app := newTestApp(t, hooks, writeSleepingSidecar(t))
	app.starting = true
	app.HandleSidecarExit(123, 1, "")
	if fatalCalls != 0 {
		t.Fatalf("fatal calls = %d, want 0 while starting", fatalCalls)
	}
}

func TestSidecarExitDuringStartupIsReplayedAfterBootstrap(t *testing.T) {
	hooks := baseBootstrapHooks()
	entered := make(chan struct{})
	release := make(chan struct{})
	var app *App
	hooks.WaitReady = func(context.Context, uint16, int, time.Duration) error {
		close(entered)
		<-release
		return nil
	}
	fatal := make(chan Diagnosis, 1)
	hooks.Fatal = func(d Diagnosis) { fatal <- d }
	app = newTestApp(t, hooks, writeSleepingSidecar(t))

	done := make(chan error, 1)
	go func() { done <- app.Bootstrap() }()
	<-entered
	pid := app.manager.LastPID()
	app.HandleSidecarExit(pid, 9, "")
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Bootstrap returned error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Bootstrap did not finish")
	}
	select {
	case <-fatal:
	case <-time.After(time.Second):
		t.Fatal("sidecar exit during startup was dropped instead of replayed")
	}
}
