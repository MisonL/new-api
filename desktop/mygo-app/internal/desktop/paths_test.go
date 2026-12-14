package desktop

import "testing"

func envFrom(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func TestLegacyPathsPerPlatform(t *testing.T) {
	tests := []struct {
		name    string
		goos    string
		env     map[string]string
		wantDir string
		wantLog string
	}{
		{
			name: "darwin",
			goos: "darwin",
			env: map[string]string{
				"HOME": "/Users/tester",
			},
			wantDir: "/Users/tester/Library/Application Support/io.github.misonl.newapi.desktop",
			wantLog: "/Users/tester/Library/Logs/io.github.misonl.newapi.desktop",
		},
		{
			name: "windows",
			goos: "windows",
			env: map[string]string{
				"APPDATA":      `C:\Users\tester\AppData\Roaming`,
				"LOCALAPPDATA": `C:\Users\tester\AppData\Local`,
			},
			wantDir: `C:\Users\tester\AppData\Roaming\io.github.misonl.newapi.desktop`,
			wantLog: `C:\Users\tester\AppData\Local\io.github.misonl.newapi.desktop\logs`,
		},
		{
			name: "linux with XDG_DATA_HOME",
			goos: "linux",
			env: map[string]string{
				"XDG_DATA_HOME": "/home/tester/.local/share",
			},
			wantDir: "/home/tester/.local/share/io.github.misonl.newapi.desktop",
			wantLog: "/home/tester/.local/share/io.github.misonl.newapi.desktop/logs",
		},
		{
			name: "linux without XDG_DATA_HOME",
			goos: "linux",
			env: map[string]string{
				"HOME": "/home/tester",
			},
			wantDir: "/home/tester/.local/share/io.github.misonl.newapi.desktop",
			wantLog: "/home/tester/.local/share/io.github.misonl.newapi.desktop/logs",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dataDir, logDir, err := legacyPaths(tt.goos, envFrom(tt.env))
			if err != nil {
				t.Fatalf("legacyPaths returned error: %v", err)
			}
			if dataDir != tt.wantDir {
				t.Errorf("data dir = %q, want %q", dataDir, tt.wantDir)
			}
			if logDir != tt.wantLog {
				t.Errorf("log dir = %q, want %q", logDir, tt.wantLog)
			}
		})
	}
}

func TestLegacyPathsRejectMissingEnvironment(t *testing.T) {
	tests := []struct {
		name string
		goos string
		env  map[string]string
	}{
		{name: "darwin without HOME", goos: "darwin", env: map[string]string{}},
		{name: "windows without APPDATA", goos: "windows", env: map[string]string{"LOCALAPPDATA": `C:\Local`}},
		{name: "windows without LOCALAPPDATA", goos: "windows", env: map[string]string{"APPDATA": `C:\Roaming`}},
		{name: "linux without HOME and XDG_DATA_HOME", goos: "linux", env: map[string]string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, _, err := legacyPaths(tt.goos, envFrom(tt.env)); err == nil {
				t.Fatal("expected an error for a missing environment variable")
			}
		})
	}
}

func TestLegacyPathsRejectUnsupportedPlatform(t *testing.T) {
	if _, _, err := legacyPaths("plan9", envFrom(map[string]string{"HOME": "/home/tester"})); err == nil {
		t.Fatal("expected an error for an unsupported GOOS")
	}
}
