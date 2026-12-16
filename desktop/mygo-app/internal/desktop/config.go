package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	runtimeConfigVersion   = 1
	defaultLocalServerPort = uint16(3000)
	runtimeConfigFileName  = "desktop-runtime.json"
	desktopPortEnvironment = "NEW_API_DESKTOP_PORT"
	privateFileMode        = fs.FileMode(0o600)
	privateDirectoryMode   = fs.FileMode(0o700)
)

// RuntimeConfig mirrors desktop-runtime.json so existing installs keep their
// configured local port.
type RuntimeConfig struct {
	Version int    `json:"version"`
	Port    uint16 `json:"port"`
}

func loadOrCreateRuntimeConfig(path string, env func(string) string) (RuntimeConfig, error) {
	config, err := readRuntimeConfig(path, env)
	if err != nil {
		return RuntimeConfig{}, err
	}
	if _, statErr := os.Stat(path); errors.Is(statErr, fs.ErrNotExist) {
		if saveErr := saveRuntimeConfig(path, config); saveErr != nil {
			return RuntimeConfig{}, saveErr
		}
	}
	return config, nil
}

// readRuntimeConfig resolves the effective config without writing anything.
// A missing file falls back to the environment/default port so read-only
// callers such as GET /api/state cannot create state as a side effect.
func readRuntimeConfig(path string, env func(string) string) (RuntimeConfig, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		port, portErr := initialLocalServerPort(env)
		if portErr != nil {
			return RuntimeConfig{}, portErr
		}
		return RuntimeConfig{Version: runtimeConfigVersion, Port: port}, nil
	}
	if err != nil {
		return RuntimeConfig{}, fmt.Errorf("failed to read desktop runtime config: %w", err)
	}

	var config RuntimeConfig
	if unmarshalErr := json.Unmarshal(data, &config); unmarshalErr != nil {
		return RuntimeConfig{}, fmt.Errorf("failed to parse desktop runtime config: %w", unmarshalErr)
	}
	if config.Port == 0 {
		return RuntimeConfig{}, fmt.Errorf("desktop runtime config is invalid: %s", path)
	}
	return config, nil
}

func saveRuntimeConfig(path string, config RuntimeConfig) error {
	if config.Port == 0 {
		return fmt.Errorf("desktop runtime config is invalid: %s", path)
	}
	config.Version = runtimeConfigVersion
	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to serialize desktop runtime config: %w", err)
	}
	data = append(data, '\n')
	if err := writeFileAtomic(path, data, privateFileMode); err != nil {
		return fmt.Errorf("failed to write desktop runtime config: %w", err)
	}
	return nil
}

func initialLocalServerPort(env func(string) string) (uint16, error) {
	raw := strings.TrimSpace(env(desktopPortEnvironment))
	if raw == "" {
		return defaultLocalServerPort, nil
	}
	port, err := strconv.ParseUint(raw, 10, 16)
	if err != nil {
		return 0, fmt.Errorf("invalid %s: %s", desktopPortEnvironment, raw)
	}
	if port == 0 {
		return 0, fmt.Errorf("invalid %s: 0", desktopPortEnvironment)
	}
	return uint16(port), nil
}

func writeFileAtomic(path string, data []byte, mode fs.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, privateDirectoryMode); err != nil {
		return fmt.Errorf("failed to create directory %s: %w", dir, err)
	}
	tempPath := path + ".tmp"
	file, err := os.OpenFile(tempPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		_ = file.Close()
		if cleanup {
			_ = os.Remove(tempPath)
		}
	}()
	if err := file.Chmod(mode); err != nil {
		return err
	}
	if _, err := file.Write(data); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(tempPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
