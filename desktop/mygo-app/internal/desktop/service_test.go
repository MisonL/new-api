package desktop

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func newServiceTestHandler(t *testing.T, cfg serviceHandlerConfig) (*serviceHandler, string) {
	t.Helper()
	configPath := filepath.Join(t.TempDir(), runtimeConfigFileName)
	if err := saveRuntimeConfig(configPath, RuntimeConfig{Port: 3999}); err != nil {
		t.Fatal(err)
	}
	if cfg.App == nil {
		cfg.App = NewApp(configPath, filepath.Join(t.TempDir(), secretsFileName), t.TempDir(), NewManager(), BootstrapHooks{})
	}
	if cfg.ConfigPath == "" {
		cfg.ConfigPath = configPath
	}
	if cfg.AppDataDir == "" {
		cfg.AppDataDir = t.TempDir()
	}
	if cfg.LogDir == "" {
		cfg.LogDir = t.TempDir()
	}
	return newServiceHandler(cfg).(*serviceHandler), configPath
}

func TestServiceStateReportsConfigError(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), runtimeConfigFileName)
	if err := os.WriteFile(configPath, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	app := NewApp(configPath, filepath.Join(t.TempDir(), secretsFileName), t.TempDir(), NewManager(), BootstrapHooks{})
	handler := newServiceHandler(serviceHandlerConfig{
		App:        app,
		AppDataDir: "/tmp/app-data",
		ConfigPath: configPath,
		LogDir:     "/tmp/app-logs",
		ListProcesses: func(uint16) []PortProcessInfo {
			t.Fatal("processes must not be listed without a valid port")
			return nil
		},
	})

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
	var payload map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["startupStatus"] != "error" {
		t.Fatalf("startupStatus = %v, want error", payload["startupStatus"])
	}
	if payload["port"] != nil {
		t.Fatalf("port = %v, want null", payload["port"])
	}
	configError, _ := payload["configError"].(string)
	if !strings.Contains(configError, "failed to parse desktop runtime config") {
		t.Fatalf("configError = %q", configError)
	}
	if processes, ok := payload["portProcesses"].([]any); !ok || len(processes) != 0 {
		t.Fatalf("portProcesses = %v, want an empty array", payload["portProcesses"])
	}
}

func TestServiceStateDoesNotCreateConfig(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), runtimeConfigFileName)
	app := NewApp(configPath, filepath.Join(t.TempDir(), secretsFileName), t.TempDir(), NewManager(), BootstrapHooks{})
	handler := newServiceHandler(serviceHandlerConfig{
		App:        app,
		AppDataDir: t.TempDir(),
		ConfigPath: configPath,
		LogDir:     t.TempDir(),
		Env: func(key string) string {
			if key == desktopPortEnvironment {
				return "4100"
			}
			return ""
		},
		ListProcesses: func(port uint16) []PortProcessInfo {
			if port != 4100 {
				t.Errorf("port = %d, want the environment default 4100", port)
			}
			return []PortProcessInfo{}
		},
	})

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
	var payload map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["startupStatus"] != "stopped" {
		t.Fatalf("startupStatus = %v, want stopped", payload["startupStatus"])
	}
	if payload["port"] != float64(4100) {
		t.Fatalf("port = %v, want 4100", payload["port"])
	}
	if payload["configError"] != nil {
		t.Fatalf("configError = %v, want null", payload["configError"])
	}
	if _, err := os.Stat(configPath); !os.IsNotExist(err) {
		t.Fatalf("GET /api/state must not create %s: %v", configPath, err)
	}
}

func TestServiceStateListsAndCachesProcesses(t *testing.T) {
	var calls atomic.Int32
	now := time.Unix(1000, 0)
	handler, _ := newServiceTestHandler(t, serviceHandlerConfig{
		ListProcesses: func(port uint16) []PortProcessInfo {
			calls.Add(1)
			if port != 3999 {
				t.Errorf("port = %d, want 3999", port)
			}
			return []PortProcessInfo{{PID: 42, Name: "new-api", Endpoint: "127.0.0.1:3999", Command: "/opt/new-api"}}
		},
		Now:             func() time.Time { return now },
		ProcessCacheTTL: 2 * time.Second,
	})

	for i := 0; i < 2; i++ {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/state", nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", recorder.Code)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("process listings = %d, want 1 within the cache TTL", calls.Load())
	}

	now = now.Add(3 * time.Second)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	if calls.Load() != 2 {
		t.Fatalf("process listings = %d, want 2 after the cache expired", calls.Load())
	}
}

func TestServiceStateClosesTheWindowWhenRunning(t *testing.T) {
	closed := make(chan struct{}, 1)
	manager := NewManager()
	manager.running = true
	configPath := filepath.Join(t.TempDir(), runtimeConfigFileName)
	if err := saveRuntimeConfig(configPath, RuntimeConfig{Port: 3999}); err != nil {
		t.Fatal(err)
	}
	app := NewApp(configPath, filepath.Join(t.TempDir(), secretsFileName), t.TempDir(), manager, BootstrapHooks{})
	handler := newServiceHandler(serviceHandlerConfig{
		App:           app,
		AppDataDir:    t.TempDir(),
		ConfigPath:    configPath,
		LogDir:        t.TempDir(),
		ListProcesses: func(uint16) []PortProcessInfo { return []PortProcessInfo{} },
		CloseWindow:   func() { closed <- struct{}{} },
	})

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("a running sidecar must close the service window")
	}
}

func TestServiceStateChangingRequestsRequireTheMarkerHeader(t *testing.T) {
	var opened atomic.Int32
	handler, configPath := newServiceTestHandler(t, serviceHandlerConfig{
		OpenPath: func(string) error {
			opened.Add(1)
			return nil
		},
	})

	for _, path := range []string{"/api/config", "/api/retry", "/api/open-data-dir", "/api/open-log-dir"} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"port":4000}`)))
		if recorder.Code != http.StatusForbidden {
			t.Fatalf("%s without marker status = %d, want 403", path, recorder.Code)
		}
	}

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/config", strings.NewReader(`{"port":4123}`))
	request.Header.Set(serviceRequestHeader, "1")
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("config status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	config, err := loadOrCreateRuntimeConfig(configPath, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if config.Port != 4123 {
		t.Fatalf("saved port = %d, want 4123", config.Port)
	}

	recorder = httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodPost, "/api/open-data-dir", strings.NewReader("{}"))
	request.Header.Set(serviceRequestHeader, "1")
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || opened.Load() != 1 {
		t.Fatalf("open data dir status = %d, opened = %d", recorder.Code, opened.Load())
	}
}

func TestServiceConfigRejectsPortZero(t *testing.T) {
	handler, _ := newServiceTestHandler(t, serviceHandlerConfig{})
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/config", strings.NewReader(`{"port":0}`))
	request.Header.Set(serviceRequestHeader, "1")
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", recorder.Code)
	}
	if !strings.Contains(recorder.Body.String(), "invalid desktop port: 0") {
		t.Fatalf("body = %q", recorder.Body.String())
	}
}

func TestServiceRetryStartsTheSidecar(t *testing.T) {
	hooks := baseBootstrapHooks()
	var retried atomic.Int32
	hooks.WaitReady = func(context.Context, uint16, int, time.Duration) error {
		retried.Add(1)
		return nil
	}
	app := newTestApp(t, hooks, writeSleepingSidecar(t))
	configPath := filepath.Join(t.TempDir(), runtimeConfigFileName)
	if err := saveRuntimeConfig(configPath, RuntimeConfig{Port: 3999}); err != nil {
		t.Fatal(err)
	}
	handler := newServiceHandler(serviceHandlerConfig{
		App:           app,
		AppDataDir:    t.TempDir(),
		ConfigPath:    configPath,
		LogDir:        t.TempDir(),
		ListProcesses: func(uint16) []PortProcessInfo { return []PortProcessInfo{} },
	})

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/retry", strings.NewReader(`{}`))
	request.Header.Set(serviceRequestHeader, "1")
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("retry status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if retried.Load() != 1 || !app.manager.Running() {
		t.Fatalf("readiness attempts = %d, running = %v", retried.Load(), app.manager.Running())
	}
}

func TestServicePageServesTheEmbeddedHTMLWithCSP(t *testing.T) {
	handler, _ := newServiceTestHandler(t, serviceHandlerConfig{})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
	if recorder.Header().Get("Content-Security-Policy") != serviceManagementCSP {
		t.Fatalf("CSP = %q", recorder.Header().Get("Content-Security-Policy"))
	}
	if recorder.Header().Get("Cache-Control") != "no-store" || recorder.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("security headers = %v", recorder.Header())
	}
	body := recorder.Body.String()
	for _, want := range []string{"startupStatus", "portProcesses", "X-NewAPI-Service-Request"} {
		if !strings.Contains(body, want) {
			t.Fatalf("service page is missing %q", want)
		}
	}

	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodHead, "/index.html", nil))
	if recorder.Code != http.StatusOK || recorder.Body.Len() != 0 {
		t.Fatalf("HEAD status = %d, body length = %d", recorder.Code, recorder.Body.Len())
	}
}

func TestServiceWindowPreloadSetsTheLocalizedTitle(t *testing.T) {
	script := serviceWindowPreload("New API 服务管理")
	if !strings.Contains(script, `document.title="New API 服务管理"`) {
		t.Fatalf("preload script = %q", script)
	}
	quoted := serviceWindowPreload(`a "quoted" title`)
	if !strings.Contains(quoted, `document.title="a \"quoted\" title"`) {
		t.Fatalf("quoted preload script = %q", quoted)
	}
}

func TestServiceStateClearsConfigErrorAfterValidSave(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), runtimeConfigFileName)
	if err := os.WriteFile(configPath, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	app := NewApp(configPath, filepath.Join(t.TempDir(), secretsFileName), t.TempDir(), NewManager(), BootstrapHooks{})
	app.configError = "failed to parse desktop runtime config"
	handler := newServiceHandler(serviceHandlerConfig{
		App:           app,
		AppDataDir:    t.TempDir(),
		ConfigPath:    configPath,
		LogDir:        t.TempDir(),
		ListProcesses: func(uint16) []PortProcessInfo { return []PortProcessInfo{} },
	})

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	var before map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &before); err != nil {
		t.Fatal(err)
	}
	if before["configError"] == nil {
		t.Fatal("invalid config must report configError before saving")
	}

	recorder = httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/config", strings.NewReader(`{"port":4000}`))
	request.Header.Set(serviceRequestHeader, "1")
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("save status = %d, body = %s", recorder.Code, recorder.Body.String())
	}

	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	var after map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &after); err != nil {
		t.Fatal(err)
	}
	if after["configError"] != nil {
		t.Fatalf("configError after valid save = %v, want null", after["configError"])
	}
	if after["port"] != float64(4000) {
		t.Fatalf("port after valid save = %v, want 4000", after["port"])
	}
}

func TestServiceStateCachedEmptyProcessListStaysAnArray(t *testing.T) {
	handler, _ := newServiceTestHandler(t, serviceHandlerConfig{
		ListProcesses: func(uint16) []PortProcessInfo { return []PortProcessInfo{} },
	})
	for i := 0; i < 2; i++ {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/state", nil))
		var payload map[string]any
		if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		if processes, ok := payload["portProcesses"].([]any); !ok || len(processes) != 0 {
			t.Fatalf("request %d portProcesses = %v, want an empty array", i+1, payload["portProcesses"])
		}
	}
}
