package desktop

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCreateRuntimeConfigWithDefaultPort(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, runtimeConfigFileName)

	config, err := loadOrCreateRuntimeConfig(path, envFrom(nil))
	if err != nil {
		t.Fatalf("loadOrCreateRuntimeConfig returned error: %v", err)
	}
	if config.Port != defaultLocalServerPort {
		t.Fatalf("port = %d, want %d", config.Port, defaultLocalServerPort)
	}
	if config.Version != runtimeConfigVersion {
		t.Fatalf("version = %d, want %d", config.Version, runtimeConfigVersion)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("config file was not created: %v", err)
	}
	if runtime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm != privateFileMode {
			t.Fatalf("config file permissions = %o, want %o", perm, privateFileMode)
		}
	}
}

func TestCreateRuntimeConfigFromEnvironment(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, runtimeConfigFileName)

	config, err := loadOrCreateRuntimeConfig(path, envFrom(map[string]string{
		desktopPortEnvironment: "4100",
	}))
	if err != nil {
		t.Fatalf("loadOrCreateRuntimeConfig returned error: %v", err)
	}
	if config.Port != 4100 {
		t.Fatalf("port = %d, want 4100", config.Port)
	}
}

func TestRuntimeConfigRejectsInvalidEnvironmentPort(t *testing.T) {
	for _, value := range []string{"0", "abc", "-1", "70000"} {
		t.Run(value, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), runtimeConfigFileName)
			if _, err := loadOrCreateRuntimeConfig(path, envFrom(map[string]string{
				desktopPortEnvironment: value,
			})); err == nil {
				t.Fatalf("expected an error for %s=%q", desktopPortEnvironment, value)
			}
			if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
				t.Fatal("invalid environment port must not create a config file")
			}
		})
	}
}

func TestLoadExistingRuntimeConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), runtimeConfigFileName)
	if err := os.WriteFile(path, []byte(`{"version":1,"port":4321}`), 0o600); err != nil {
		t.Fatal(err)
	}
	config, err := loadOrCreateRuntimeConfig(path, envFrom(map[string]string{
		desktopPortEnvironment: "4100",
	}))
	if err != nil {
		t.Fatalf("loadOrCreateRuntimeConfig returned error: %v", err)
	}
	if config.Port != 4321 {
		t.Fatalf("port = %d, want the stored 4321", config.Port)
	}
}

func TestRuntimeConfigRejectsCorruptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), runtimeConfigFileName)
	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadOrCreateRuntimeConfig(path, envFrom(nil)); err == nil {
		t.Fatal("expected an error for a corrupt config file")
	}
}

func TestRuntimeConfigRejectsZeroPort(t *testing.T) {
	path := filepath.Join(t.TempDir(), runtimeConfigFileName)
	if err := os.WriteFile(path, []byte(`{"version":1,"port":0}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadOrCreateRuntimeConfig(path, envFrom(nil)); err == nil {
		t.Fatal("expected an error for port 0")
	}
	if err := saveRuntimeConfig(path, RuntimeConfig{Port: 0}); err == nil {
		t.Fatal("expected saveRuntimeConfig to reject port 0")
	}
}

func TestRuntimeConfigRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), runtimeConfigFileName)
	if err := saveRuntimeConfig(path, RuntimeConfig{Port: 3999}); err != nil {
		t.Fatalf("saveRuntimeConfig returned error: %v", err)
	}
	config, err := loadOrCreateRuntimeConfig(path, envFrom(nil))
	if err != nil {
		t.Fatalf("loadOrCreateRuntimeConfig returned error: %v", err)
	}
	if config.Port != 3999 {
		t.Fatalf("port = %d, want 3999", config.Port)
	}
}
