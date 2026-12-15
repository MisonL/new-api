package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
)

func TestBuildCrashLogMatchesTheTauriLayout(t *testing.T) {
	content := buildCrashLog(1700000000, "darwin", "arm64", "1.2.1", "/tmp/new-api-crash-1700000000.log", "1.2.0", []string{"line one", "line two"})
	for _, want := range []string{
		"New API crash log",
		"created_at_unix=1700000000",
		"platform=darwin",
		"arch=arm64",
		"app_version=1.2.1",
		"rolled_back_from=1.2.0",
		"log_path=/tmp/new-api-crash-1700000000.log",
		"captured_logs:\nline one\nline two\n",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("crash log is missing %q:\n%s", want, content)
		}
	}

	empty := buildCrashLog(1, "linux", "amd64", "1.2.1", "/tmp/x.log", "", nil)
	if !strings.Contains(empty, "captured_logs:\nno captured logs\n") {
		t.Fatalf("empty crash log = %q", empty)
	}
}

func TestFatalReporterViewLogPersistsAndOpensOnce(t *testing.T) {
	logDir := t.TempDir()
	var opened atomic.Value
	var exitCode atomic.Int32
	var dialogs atomic.Int32
	reporter := newFatalReporter(fatalReporterConfig{
		LogDir:  logDir,
		Version: func() string { return "1.2.1" },
		Logs:    func() []string { return []string{"sidecar line"} },
		Message: func(options mygo.MessageOptions) (mygo.MessageResult, error) {
			dialogs.Add(1)
			if len(options.Buttons) != 2 || options.Buttons[0] != "View Log" || options.Buttons[1] != "Exit" {
				t.Errorf("buttons = %v", options.Buttons)
			}
			return mygo.MessageResult{Button: 0}, nil
		},
		OpenFile: func(path string) error {
			opened.Store(path)
			return nil
		},
		Exit: func(code int) { exitCode.Store(int32(code)) },
		Now:  func() time.Time { return time.Unix(1700000000, 0) },
	})

	reporter.Report(Diagnosis{Title: "Port 3000 is already in use", Summary: "summary", Detail: "detail"})
	reporter.Report(Diagnosis{Title: "second", Summary: "summary", Detail: "detail"})

	if dialogs.Load() != 1 {
		t.Fatalf("dialogs = %d, want 1", dialogs.Load())
	}
	if exitCode.Load() != 1 {
		t.Fatalf("exit code = %d, want 1", exitCode.Load())
	}
	path, _ := opened.Load().(string)
	if path != filepath.Join(logDir, "new-api-crash-1700000000.log") {
		t.Fatalf("opened path = %q", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "sidecar line") {
		t.Fatalf("crash log = %q", string(data))
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("crash log mode = %o, want 600", info.Mode().Perm())
	}
}

func TestFatalReporterExitDoesNotWriteALog(t *testing.T) {
	logDir := t.TempDir()
	var exitCode atomic.Int32
	reporter := newFatalReporter(fatalReporterConfig{
		LogDir:  logDir,
		Version: func() string { return "1.2.1" },
		Message: func(mygo.MessageOptions) (mygo.MessageResult, error) {
			return mygo.MessageResult{Button: 1}, nil
		},
		OpenFile: func(string) error {
			t.Fatal("Exit must not open a crash log")
			return nil
		},
		Exit: func(code int) { exitCode.Store(int32(code)) },
	})

	reporter.Report(Diagnosis{Title: "fatal", Summary: "summary", Detail: "detail"})
	if exitCode.Load() != 1 {
		t.Fatalf("exit code = %d, want 1", exitCode.Load())
	}
	entries, err := os.ReadDir(logDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("log dir has %d entries, want 0", len(entries))
	}
}

func TestFatalReporterDialogFailureStillWritesLog(t *testing.T) {
	logDir := t.TempDir()
	var exitCode atomic.Int32
	reporter := newFatalReporter(fatalReporterConfig{
		LogDir:  logDir,
		Version: func() string { return "1.2.1" },
		Message: func(mygo.MessageOptions) (mygo.MessageResult, error) {
			return mygo.MessageResult{}, errors.New("dialog unavailable")
		},
		OpenFile: func(string) error {
			t.Fatal("dialog failure must not try to open the crash log")
			return nil
		},
		Exit: func(code int) { exitCode.Store(int32(code)) },
		Now:  func() time.Time { return time.Unix(1700000001, 0) },
	})

	reporter.Report(Diagnosis{Title: "fatal", Summary: "summary", Detail: "detail"})
	if exitCode.Load() != 1 {
		t.Fatalf("exit code = %d, want 1", exitCode.Load())
	}
	path := filepath.Join(logDir, "new-api-crash-1700000001.log")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("crash log was not written after dialog failure: %v", err)
	}
	if !strings.Contains(string(data), "app_version=1.2.1") {
		t.Fatalf("crash log = %q", string(data))
	}
}
