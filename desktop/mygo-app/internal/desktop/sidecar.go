package desktop

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

const (
	sidecarLogLineLimit = 8 * 1024
	sidecarLogRingSize  = 200
	sidecarStopTimeout  = 10 * time.Second
	sidecarKillTimeout  = 2 * time.Second
)

var sidecarPassthroughEnvKeys = []string{
	"PATH", "HOME", "TMPDIR", "TMP", "TEMP", "TZ", "LANG", "LC_ALL", "LC_CTYPE",
	"SSL_CERT_FILE", "SSL_CERT_DIR",
}

type ringBuffer struct {
	mu    sync.Mutex
	lines []string
	limit int
}

func newRingBuffer(limit int) *ringBuffer {
	return &ringBuffer{limit: limit}
}

func (r *ringBuffer) add(line string) {
	if r.limit <= 0 {
		return
	}
	line = truncateBytes(line, sidecarLogLineLimit)
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.lines) == r.limit {
		copy(r.lines, r.lines[1:])
		r.lines[len(r.lines)-1] = line
		return
	}
	r.lines = append(r.lines, line)
}

func truncateBytes(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return strings.ToValidUTF8(value[:limit], "�")
}

func (r *ringBuffer) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, len(r.lines))
	copy(out, r.lines)
	return out
}

// Manager owns the gateway sidecar process and the bounded log ring.
type Manager struct {
	mu       sync.Mutex
	cmd      *exec.Cmd
	pid      int
	job      uintptr
	exitCh   chan struct{}
	running  bool
	starting bool
	logs     *ringBuffer
	onExit   func(pid int, code int, signal string)

	sidecarPath string
	baseEnv     func() []string
}

func NewManager() *Manager {
	return &Manager{logs: newRingBuffer(sidecarLogRingSize)}
}

func sidecarPassthroughKeys() []string {
	return append([]string(nil), sidecarPassthroughEnvKeys...)
}

func buildSidecarEnv(base []string, cfg RuntimeConfig, secrets Secrets, sqlitePath string) []string {
	allowed := make(map[string]struct{}, len(sidecarPassthroughEnvKeys))
	for _, key := range sidecarPassthroughEnvKeys {
		allowed[key] = struct{}{}
	}
	env := make([]string, 0, len(sidecarPassthroughEnvKeys)+10)
	for _, entry := range base {
		key, _, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		if _, keep := allowed[key]; keep {
			env = append(env, entry)
		}
	}
	env = append(env,
		"PORT="+strconv.Itoa(int(cfg.Port)),
		"HOST=127.0.0.1",
		"NEW_API_SKIP_DOTENV=true",
		"SQL_DSN=local",
		"LOG_SQL_DSN=",
		"REDIS_CONN_STRING=",
		"SESSION_SECRET="+secrets.SessionSecret,
		"CRYPTO_SECRET="+secrets.CryptoSecret,
		"SQLITE_PATH="+sqlitePath,
		"NEW_API_DESKTOP_PARENT_PID="+strconv.Itoa(os.Getpid()),
	)
	return env
}

func defaultSidecarPath() (string, error) {
	resources, err := mygo.App.Path(mygo.PathResources)
	if err != nil {
		return "", fmt.Errorf("failed to resolve resources directory: %w", err)
	}
	return sidecarPathInResources(resources), nil
}

// MyGo flattens resources/<os>-<arch>/ into the bundle's resource directory,
// so the packaged sidecar sits directly under resources.
func sidecarPathInResources(resources string) string {
	name := "new-api"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(resources, name)
}

func (m *Manager) SetExitHandler(handler func(pid int, code int, signal string)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onExit = handler
}

func (m *Manager) Start(cfg RuntimeConfig, secrets Secrets, appDataDir string) error {
	m.mu.Lock()
	if m.running || m.starting {
		m.mu.Unlock()
		return errors.New("desktop sidecar startup is already in progress")
	}
	m.starting = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.starting = false
		m.mu.Unlock()
	}()

	sidecarPath := m.sidecarPath
	if sidecarPath == "" {
		resolved, err := defaultSidecarPath()
		if err != nil {
			return err
		}
		sidecarPath = resolved
	}
	if _, err := os.Stat(sidecarPath); err != nil {
		return fmt.Errorf("failed to locate desktop sidecar: %w", err)
	}

	dataDir := filepath.Join(appDataDir, "data")
	if err := os.MkdirAll(dataDir, privateDirectoryMode); err != nil {
		return fmt.Errorf("failed to create desktop data directory: %w", err)
	}
	sqlitePath := filepath.Join(dataDir, "new-api.db")

	baseEnv := os.Environ
	if m.baseEnv != nil {
		baseEnv = m.baseEnv
	}
	cmd := exec.Command(sidecarPath)
	cmd.Dir = appDataDir
	cmd.Env = buildSidecarEnv(baseEnv(), cfg, secrets, sqlitePath)
	setProcessGroup(cmd)

	stderr, err := cmd.StderrPipe()
	if err != nil {
		return fmt.Errorf("failed to capture sidecar stderr: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("failed to start desktop sidecar: %w", err)
	}
	pid := cmd.Process.Pid
	job, err := attachProcessJob(pid)
	if err != nil {
		terminateProcessTree(0, pid)
		_ = cmd.Wait()
		return fmt.Errorf("failed to attach sidecar job object: %w", err)
	}

	exitCh := make(chan struct{})
	m.mu.Lock()
	m.cmd = cmd
	m.pid = pid
	m.job = job
	m.exitCh = exitCh
	m.running = true
	m.mu.Unlock()

	go m.readLogs(stderr)
	go m.wait(cmd, pid, exitCh)
	return nil
}

func (m *Manager) readLogs(reader io.Reader) {
	buffered := bufio.NewReaderSize(reader, 64*1024)
	for {
		line, err := buffered.ReadString('\n')
		if trimmed := strings.TrimRight(line, "\r\n"); trimmed != "" {
			m.logs.add(trimmed)
		}
		if err != nil {
			return
		}
	}
}

func (m *Manager) wait(cmd *exec.Cmd, pid int, exitCh chan struct{}) {
	err := cmd.Wait()
	code, signal := exitStatus(err)
	m.mu.Lock()
	var handler func(int, int, string)
	if m.pid == pid {
		m.cmd = nil
		m.pid = 0
		m.job = 0
		m.exitCh = nil
		m.running = false
		handler = m.onExit
	}
	m.mu.Unlock()
	// Signal completion only after the running state is updated, so code that
	// returns from Stop sees Running() == false immediately.
	close(exitCh)
	if handler != nil {
		handler(pid, code, signal)
	}
}

// Stop terminates the sidecar process group and waits for it to exit. It is
// idempotent and safe to call from quit handlers more than once.
func (m *Manager) Stop(ctx context.Context) {
	m.mu.Lock()
	cmd, pid, job, exitCh := m.cmd, m.pid, m.job, m.exitCh
	m.mu.Unlock()
	if cmd == nil || pid <= 0 || exitCh == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}

	terminateProcessTree(job, pid)
	grace := time.NewTimer(sidecarStopTimeout)
	defer grace.Stop()
	select {
	case <-exitCh:
		return
	case <-ctx.Done():
	case <-grace.C:
	}

	killProcessTree(job, pid)
	hard := time.NewTimer(sidecarKillTimeout)
	defer hard.Stop()
	select {
	case <-exitCh:
	case <-hard.C:
	}
}

func (m *Manager) Running() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.running
}

func (m *Manager) PID() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pid
}

func (m *Manager) SnapshotLogs() []string {
	return m.logs.snapshot()
}
