package desktop

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestBuildSidecarEnvFiltersHostEnvironment(t *testing.T) {
	base := []string{
		"PATH=/usr/bin",
		"HOME=/Users/tester",
		"TZ=Asia/Shanghai",
		"SSL_CERT_FILE=/etc/certs.pem",
		"SystemRoot=C:\\Windows",
		"WINDIR=C:\\Windows",
		"USERPROFILE=C:\\Users\\tester",
		"APPDATA=C:\\Users\\tester\\AppData\\Roaming",
		"LOCALAPPDATA=C:\\Users\\tester\\AppData\\Local",
		"PROGRAMDATA=C:\\ProgramData",
		"COMSPEC=C:\\Windows\\system32\\cmd.exe",
		"PATHEXT=.COM;.EXE;.BAT",
		"NUMBER_OF_PROCESSORS=8",
		"PROCESSOR_ARCHITECTURE=AMD64",
		"OS=Windows_NT",
		"HTTP_PROXY=http://host-proxy",
		"HTTPS_PROXY=http://host-proxy",
		"NODE_TYPE=slave",
		"UNRELATED=value",
	}
	env := buildSidecarEnv(base, RuntimeConfig{Port: 4100}, Secrets{
		SessionSecret: "session-value",
		CryptoSecret:  "crypto-value",
	}, "/data/new-api.db", "instance-token")
	joined := strings.Join(env, "\n")

	for _, want := range []string{
		"PATH=/usr/bin",
		"HOME=/Users/tester",
		"TZ=Asia/Shanghai",
		"SSL_CERT_FILE=/etc/certs.pem",
		"SystemRoot=C:\\Windows",
		"WINDIR=C:\\Windows",
		"USERPROFILE=C:\\Users\\tester",
		"APPDATA=C:\\Users\\tester\\AppData\\Roaming",
		"LOCALAPPDATA=C:\\Users\\tester\\AppData\\Local",
		"PROGRAMDATA=C:\\ProgramData",
		"COMSPEC=C:\\Windows\\system32\\cmd.exe",
		"PATHEXT=.COM;.EXE;.BAT",
		"NUMBER_OF_PROCESSORS=8",
		"PROCESSOR_ARCHITECTURE=AMD64",
		"OS=Windows_NT",
		"PORT=4100",
		"HOST=127.0.0.1",
		"NEW_API_SKIP_DOTENV=true",
		"SQL_DSN=local",
		"LOG_SQL_DSN=",
		"REDIS_CONN_STRING=",
		"SESSION_SECRET=session-value",
		"CRYPTO_SECRET=crypto-value",
		"SQLITE_PATH=/data/new-api.db",
		"NEW_API_DESKTOP_PARENT_PID=" + strconv.Itoa(os.Getpid()),
		"NEW_API_DESKTOP_INSTANCE_TOKEN=instance-token",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("sidecar environment is missing %q:\n%s", want, joined)
		}
	}
	for _, unwanted := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NODE_TYPE", "UNRELATED"} {
		if strings.Contains(joined, unwanted) {
			t.Fatalf("sidecar environment must not forward %q:\n%s", unwanted, joined)
		}
	}
}

func TestSidecarPassthroughKeys(t *testing.T) {
	want := []string{
		"PATH", "HOME", "TMPDIR", "TMP", "TEMP", "TZ", "LANG", "LC_ALL", "LC_CTYPE",
		"SSL_CERT_FILE", "SSL_CERT_DIR",
		"SystemRoot", "WINDIR", "SystemDrive", "USERPROFILE", "APPDATA", "LOCALAPPDATA",
		"PROGRAMDATA", "PROGRAMFILES", "PROGRAMFILES(X86)", "COMMONPROGRAMFILES",
		"COMSPEC", "PATHEXT", "NUMBER_OF_PROCESSORS", "PROCESSOR_ARCHITECTURE",
		"PROCESSOR_IDENTIFIER", "OS",
	}
	got := sidecarPassthroughKeys()
	if len(got) != len(want) {
		t.Fatalf("passthrough keys = %v, want %v", got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("passthrough keys = %v, want %v", got, want)
		}
	}
}

func TestRingBufferKeepsLastLines(t *testing.T) {
	buffer := newRingBuffer(3)
	for _, line := range []string{"one", "two", "three", "four"} {
		buffer.add(line)
	}
	got := buffer.snapshot()
	want := []string{"two", "three", "four"}
	if len(got) != len(want) {
		t.Fatalf("snapshot = %v, want %v", got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("snapshot = %v, want %v", got, want)
		}
	}
}

func TestRingBufferTruncatesLongLines(t *testing.T) {
	buffer := newRingBuffer(1)
	buffer.add(strings.Repeat("x", sidecarLogLineLimit+100))
	got := buffer.snapshot()
	if len(got) != 1 {
		t.Fatalf("snapshot length = %d, want 1", len(got))
	}
	if len(got[0]) > sidecarLogLineLimit {
		t.Fatalf("line length = %d, want at most %d bytes", len(got[0]), sidecarLogLineLimit)
	}
}

func TestManagerStartsAndStopsSidecar(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test sidecar is a POSIX shell script")
	}
	script := filepath.Join(t.TempDir(), "sidecar.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho 'sidecar ready' >&2\nsleep 30\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	manager := NewManager()
	manager.sidecarPath = script
	manager.baseEnv = func() []string {
		return []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")}
	}
	appDataDir := t.TempDir()

	if err := manager.Start(RuntimeConfig{Port: 3999}, Secrets{
		SessionSecret: "session",
		CryptoSecret:  "crypto",
	}, appDataDir); err != nil {
		t.Fatalf("Start returned error: %v", err)
	}
	if !manager.Running() {
		t.Fatal("manager must report the sidecar as running")
	}
	pid := manager.PID()
	if pid <= 0 {
		t.Fatal("manager did not record the sidecar pid")
	}
	if _, err := os.Stat(filepath.Join(appDataDir, "data")); err != nil {
		t.Fatalf("data directory was not created: %v", err)
	}
	if err := manager.Start(RuntimeConfig{Port: 3998}, Secrets{}, appDataDir); err == nil {
		t.Fatal("a second Start while running must fail")
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(strings.Join(manager.SnapshotLogs(), "\n"), "sidecar ready") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(strings.Join(manager.SnapshotLogs(), "\n"), "sidecar ready") {
		t.Fatalf("sidecar stderr was not captured: %v", manager.SnapshotLogs())
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	manager.Stop(ctx)
	if manager.Running() {
		t.Fatal("manager still reports the sidecar as running after Stop")
	}
	if processAlive(pid) {
		t.Fatalf("sidecar process %d is still alive after Stop", pid)
	}
}

func TestManagerReportsMissingSidecar(t *testing.T) {
	manager := NewManager()
	manager.sidecarPath = filepath.Join(t.TempDir(), "missing")
	err := manager.Start(RuntimeConfig{Port: 3999}, Secrets{}, t.TempDir())
	if err == nil {
		t.Fatal("Start must fail when the sidecar binary is missing")
	}
	if !strings.Contains(err.Error(), "failed to locate desktop sidecar") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestManagerCapturesFinalStderrLineBeforeExit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test sidecar is a POSIX shell script")
	}
	for attempt := 0; attempt < 5; attempt++ {
		script := filepath.Join(t.TempDir(), "last-line.sh")
		if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf 'final fatal line' >&2\nexit 1\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		manager := NewManager()
		manager.sidecarPath = script
		manager.baseEnv = func() []string {
			return []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")}
		}
		exited := make(chan struct{}, 1)
		manager.SetExitHandler(func(int, int, string) { exited <- struct{}{} })
		if err := manager.Start(RuntimeConfig{Port: 3999}, Secrets{SessionSecret: "s", CryptoSecret: "c"}, t.TempDir()); err != nil {
			t.Fatalf("Start returned error: %v", err)
		}
		select {
		case <-exited:
		case <-time.After(3 * time.Second):
			t.Fatal("sidecar exit was not reported")
		}
		logs := strings.Join(manager.SnapshotLogs(), "\n")
		if !strings.Contains(logs, "final fatal line") {
			t.Fatalf("attempt %d lost final stderr line: %v", attempt, manager.SnapshotLogs())
		}
	}
}

func TestManagerWaitIsBoundedWhenDescendantHoldsStderr(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test sidecar is a POSIX shell script")
	}
	script := filepath.Join(t.TempDir(), "child-holds-pipe.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n(sleep 5)&\nprintf 'bye' >&2\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	manager := NewManager()
	manager.sidecarPath = script
	manager.baseEnv = func() []string {
		return []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")}
	}
	exited := make(chan struct{}, 1)
	manager.SetExitHandler(func(int, int, string) { exited <- struct{}{} })
	if err := manager.Start(RuntimeConfig{Port: 3999}, Secrets{SessionSecret: "s", CryptoSecret: "c"}, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-exited:
	case <-time.After(3 * time.Second):
		t.Fatal("Wait blocked on a descendant holding the stderr pipe")
	}
	if !strings.Contains(strings.Join(manager.SnapshotLogs(), "\n"), "bye") {
		t.Fatalf("final stderr was not captured: %v", manager.SnapshotLogs())
	}
}
