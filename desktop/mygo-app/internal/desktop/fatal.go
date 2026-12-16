package desktop

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

const crashLogFilePrefix = "new-api-crash-"

type fatalReporterConfig struct {
	LogDir     string
	Version    func() string
	Logs       func() []string
	RolledBack func() string
	Message    func(mygo.MessageOptions) (mygo.MessageResult, error)
	OpenFile   func(string) error
	Exit       func(int)
	Now        func() time.Time
}

type fatalReporter struct {
	cfg fatalReporterConfig

	mu       sync.Mutex
	reported bool
}

func newFatalReporter(cfg fatalReporterConfig) *fatalReporter {
	if cfg.Version == nil {
		cfg.Version = func() string { return mygo.App.Version() }
	}
	if cfg.Logs == nil {
		cfg.Logs = func() []string { return nil }
	}
	if cfg.RolledBack == nil {
		cfg.RolledBack = func() string { return "" }
	}
	if cfg.Message == nil {
		cfg.Message = func(options mygo.MessageOptions) (mygo.MessageResult, error) {
			return mygo.Dialog.Message(options)
		}
	}
	if cfg.OpenFile == nil {
		cfg.OpenFile = openPath
	}
	if cfg.Exit == nil {
		cfg.Exit = func(code int) { mygo.App.Exit(code) }
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &fatalReporter{cfg: cfg}
}

// Report shows the fatal dialog once. "View Log" writes the crash log and
// opens it; either button quits with exit code 1, matching the legacy shell.
func (r *fatalReporter) Report(diagnosis Diagnosis) {
	r.mu.Lock()
	if r.reported {
		r.mu.Unlock()
		return
	}
	r.reported = true
	r.mu.Unlock()

	message := diagnosis.Summary + "\n\n" + diagnosis.Detail
	result, err := r.cfg.Message(mygo.MessageOptions{
		Type:          mygo.MessageError,
		Title:         diagnosis.Title,
		Message:       message,
		Buttons:       []string{"View Log", "Exit"},
		DefaultButton: 0,
		CancelButton:  1,
	})
	if err != nil {
		log.Printf("failed to show fatal dialog: %v", err)
		if path, writeErr := r.persist(); writeErr != nil {
			log.Printf("failed to write crash log: %v", writeErr)
		} else {
			log.Printf("crash log written to %s", path)
		}
	} else if result.Button == 0 {
		if path, writeErr := r.persist(); writeErr != nil {
			log.Printf("failed to write crash log: %v", writeErr)
		} else if openErr := r.cfg.OpenFile(path); openErr != nil {
			log.Printf("failed to open crash log: %v", openErr)
		}
	}
	r.cfg.Exit(1)
}

func (r *fatalReporter) persist() (string, error) {
	logDir := r.cfg.LogDir
	if logDir == "" {
		return "", fmt.Errorf("log directory is not configured")
	}
	if err := os.MkdirAll(logDir, privateDirectoryMode); err != nil {
		return "", err
	}
	timestamp := r.cfg.Now().Unix()
	logPath := filepath.Join(logDir, fmt.Sprintf("%s%d.log", crashLogFilePrefix, timestamp))
	content := buildCrashLog(timestamp, runtime.GOOS, runtime.GOARCH, r.cfg.Version(), logPath, r.cfg.RolledBack(), r.cfg.Logs())
	if err := os.WriteFile(logPath, []byte(content), 0o600); err != nil {
		return "", err
	}
	return logPath, nil
}

func buildCrashLog(timestamp int64, platform, arch, version, logPath, rolledBack string, logs []string) string {
	captured := "no captured logs"
	if len(logs) > 0 {
		captured = strings.Join(logs, "\n")
	}
	rollbackLine := ""
	if rolledBack != "" {
		rollbackLine = "rolled_back_from=" + rolledBack + "\n"
	}
	return fmt.Sprintf(
		"New API crash log\ncreated_at_unix=%d\nplatform=%s\narch=%s\napp_version=%s\n%slog_path=%s\n\ncaptured_logs:\n%s\n",
		timestamp, platform, arch, version, rollbackLine, logPath, captured,
	)
}
