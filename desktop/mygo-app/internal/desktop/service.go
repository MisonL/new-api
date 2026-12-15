package desktop

import (
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
	"time"
)

const (
	serviceScheme                = "newapi-service"
	serviceRequestHeader         = "x-newapi-service-request"
	serviceRequestBodyLimit      = 4 * 1024
	serviceProcessCacheTTL       = 10 * time.Second
	serviceProcessCommandTimeout = 3 * time.Second
)

// The page has inline styles and inline scripts only and fetches same-origin
// /api/* paths, so everything else stays denied.
const serviceManagementCSP = "default-src 'none'; script-src 'unsafe-inline'; " +
	"style-src 'unsafe-inline'; connect-src 'self'; img-src 'self' data:; " +
	"base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

//go:embed assets/service_management.html
var serviceAssets embed.FS

// PortProcessInfo describes a process listening on the configured port.
type PortProcessInfo struct {
	PID      uint32 `json:"pid"`
	Name     string `json:"name"`
	Endpoint string `json:"endpoint"`
	Command  string `json:"command"`
}

// ServiceManagementState is the payload of GET /api/state. Field names match
// the Tauri payload because the page is shared between both shells.
type ServiceManagementState struct {
	StartupStatus    string            `json:"startupStatus"`
	AppDataDir       string            `json:"appDataDir"`
	ConfigPath       string            `json:"configPath"`
	Port             *uint16           `json:"port"`
	ConfigError      *string           `json:"configError"`
	StartupDiagnosis *Diagnosis        `json:"startupDiagnosis"`
	PortProcesses    []PortProcessInfo `json:"portProcesses"`
}

type serviceUpdatePortRequest struct {
	Port uint16 `json:"port"`
}

type serviceActionResponse struct {
	Message string `json:"message"`
}

type serviceHandlerConfig struct {
	App             *App
	AppDataDir      string
	ConfigPath      string
	LogDir          string
	Env             func(string) string
	OpenPath        func(string) error
	ListProcesses   func(uint16) []PortProcessInfo
	CloseWindow     func()
	ProcessCacheTTL time.Duration
	Now             func() time.Time
}

type serviceHandler struct {
	cfg serviceHandlerConfig

	mu        sync.Mutex
	cachePort uint16
	cacheAt   time.Time
	cache     []PortProcessInfo
}

func newServiceHandler(cfg serviceHandlerConfig) http.Handler {
	if cfg.Env == nil {
		cfg.Env = os.Getenv
	}
	if cfg.OpenPath == nil {
		cfg.OpenPath = openPath
	}
	if cfg.ListProcesses == nil {
		cfg.ListProcesses = listListeningProcessesOnPort
	}
	if cfg.CloseWindow == nil {
		cfg.CloseWindow = func() {}
	}
	if cfg.ProcessCacheTTL == 0 {
		cfg.ProcessCacheTTL = serviceProcessCacheTTL
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &serviceHandler{cfg: cfg}
}

func (h *serviceHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !serviceRequestAuthorized(r.Method, r.Header) {
		serviceText(w, http.StatusForbidden, "missing service management request header")
		return
	}

	switch {
	case (r.Method == http.MethodGet || r.Method == http.MethodHead) &&
		(r.URL.Path == "/" || r.URL.Path == "/index.html"):
		h.servePage(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/api/state":
		state := h.state()
		serviceJSON(w, state)
		if state.StartupStatus == "running" {
			// The page also polls and closes itself; closing from here keeps
			// the parity with the Tauri build even when window.close is
			// ignored by the webview.
			time.AfterFunc(100*time.Millisecond, h.cfg.CloseWindow)
		}
	case r.Method == http.MethodPost && r.URL.Path == "/api/config":
		h.updateConfig(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/api/retry":
		if err := h.cfg.App.RetryStartup(); err != nil {
			serviceText(w, http.StatusBadRequest, err.Error())
			return
		}
		serviceJSON(w, serviceActionResponse{Message: "startup retry requested"})
	case r.Method == http.MethodPost && r.URL.Path == "/api/open-data-dir":
		h.openDirectory(w, h.cfg.AppDataDir, "opened app data directory")
	case r.Method == http.MethodPost && r.URL.Path == "/api/open-log-dir":
		h.openDirectory(w, h.cfg.LogDir, "opened log directory")
	default:
		serviceText(w, http.StatusNotFound, "not found")
	}
}

func (h *serviceHandler) servePage(w http.ResponseWriter, r *http.Request) {
	body, err := serviceAssets.ReadFile("assets/service_management.html")
	if err != nil {
		serviceText(w, http.StatusInternalServerError, "service management page is unavailable")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", serviceManagementCSP)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(body)
}

func (h *serviceHandler) state() ServiceManagementState {
	state := ServiceManagementState{
		AppDataDir:    h.cfg.AppDataDir,
		ConfigPath:    h.cfg.ConfigPath,
		PortProcesses: []PortProcessInfo{},
	}

	config, err := loadOrCreateRuntimeConfig(h.cfg.ConfigPath, h.cfg.Env)
	if err != nil {
		message := err.Error()
		state.ConfigError = &message
	} else {
		port := config.Port
		state.Port = &port
		state.PortProcesses = h.processes(port)
	}

	snapshot := h.cfg.App.Snapshot()
	if snapshot.Diagnosis != nil {
		state.StartupDiagnosis = snapshot.Diagnosis
	}

	switch {
	case snapshot.Running:
		state.StartupStatus = "running"
	case snapshot.Starting:
		state.StartupStatus = "starting"
	case state.ConfigError != nil || snapshot.ConfigError != "" || snapshot.Diagnosis != nil:
		state.StartupStatus = "error"
	default:
		state.StartupStatus = "stopped"
	}
	return state
}

func (h *serviceHandler) processes(port uint16) []PortProcessInfo {
	h.mu.Lock()
	if h.cachePort == port && !h.cacheAt.IsZero() && h.cfg.Now().Sub(h.cacheAt) < h.cfg.ProcessCacheTTL {
		cached := make([]PortProcessInfo, len(h.cache))
		copy(cached, h.cache)
		h.mu.Unlock()
		return cached
	}
	h.mu.Unlock()

	processes := h.cfg.ListProcesses(port)
	if processes == nil {
		processes = []PortProcessInfo{}
	}

	h.mu.Lock()
	h.cachePort = port
	h.cacheAt = h.cfg.Now()
	h.cache = make([]PortProcessInfo, len(processes))
	copy(h.cache, processes)
	h.mu.Unlock()
	return processes
}

func (h *serviceHandler) updateConfig(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, serviceRequestBodyLimit))
	if err != nil {
		serviceText(w, http.StatusBadRequest, "failed to read config request body")
		return
	}
	var payload serviceUpdatePortRequest
	if err := json.Unmarshal(body, &payload); err != nil {
		serviceText(w, http.StatusBadRequest, fmt.Sprintf("invalid config request body: %v", err))
		return
	}
	if payload.Port == 0 {
		serviceText(w, http.StatusBadRequest, "invalid desktop port: 0")
		return
	}
	if err := saveRuntimeConfig(h.cfg.ConfigPath, RuntimeConfig{Port: payload.Port}); err != nil {
		serviceText(w, http.StatusBadRequest, err.Error())
		return
	}
	serviceJSON(w, serviceActionResponse{Message: fmt.Sprintf("desktop local port updated to %d", payload.Port)})
}

func (h *serviceHandler) openDirectory(w http.ResponseWriter, target, message string) {
	if target == "" {
		serviceText(w, http.StatusInternalServerError, "directory path is empty")
		return
	}
	if err := os.MkdirAll(target, privateDirectoryMode); err != nil {
		// Match the Tauri shell: log the failure but still try to open the
		// directory, so the user sees the file manager's error too.
		fmt.Fprintf(os.Stderr, "failed to create directory %s: %v\n", target, err)
	}
	if err := h.cfg.OpenPath(target); err != nil {
		serviceText(w, http.StatusInternalServerError, err.Error())
		return
	}
	serviceJSON(w, serviceActionResponse{Message: message})
}

// The protocol is reachable from any script in the service window, so state
// changes require the marker header. A plain form or navigation cannot set it.
func serviceRequestAuthorized(method string, header http.Header) bool {
	if method == http.MethodGet || method == http.MethodHead {
		return true
	}
	return header.Get(serviceRequestHeader) != ""
}

func serviceJSON(w http.ResponseWriter, payload any) {
	body, err := json.Marshal(payload)
	if err != nil {
		serviceText(w, http.StatusInternalServerError, fmt.Sprintf("failed to serialize json payload: %v", err))
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func serviceText(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

// serviceWindowPreload replaces the page's English <title> with the localized
// one after the document is ready. Untrusted pages cannot call Go, so this is
// the only script injected into the service window.
func serviceWindowPreload(title string) string {
	encoded, err := json.Marshal(title)
	if err != nil {
		encoded = []byte(`"New API Service Management"`)
	}
	return "document.addEventListener('DOMContentLoaded',function(){document.title=" + string(encoded) + ";});"
}
