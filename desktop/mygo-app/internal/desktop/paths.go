package desktop

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/egoist/mygo"
)

const appIdentifier = "io.github.misonl.newapi.desktop"

// joinForOS builds a path for the target platform. filepath.Join would use the
// host separator, so Windows assertions would be host-dependent in tests.
func joinForOS(goos string, parts ...string) string {
	joined := strings.Join(parts, "/")
	if goos == "windows" {
		joined = strings.ReplaceAll(joined, "/", `\`)
	}
	return joined
}

func legacyAppDataDir(goos string, env func(string) string) (string, error) {
	switch goos {
	case "darwin":
		home := env("HOME")
		if home == "" {
			return "", errors.New("HOME is not set")
		}
		return joinForOS(goos, home, "Library", "Application Support", appIdentifier), nil
	case "windows":
		appData := env("APPDATA")
		if appData == "" {
			return "", errors.New("APPDATA is not set")
		}
		return joinForOS(goos, appData, appIdentifier), nil
	case "linux":
		base := env("XDG_DATA_HOME")
		if base == "" {
			home := env("HOME")
			if home == "" {
				return "", errors.New("HOME and XDG_DATA_HOME are not set")
			}
			base = joinForOS(goos, home, ".local", "share")
		}
		return joinForOS(goos, base, appIdentifier), nil
	default:
		return "", fmt.Errorf("unsupported GOOS: %s", goos)
	}
}

func legacyLogDir(goos string, env func(string) string) (string, error) {
	switch goos {
	case "darwin":
		home := env("HOME")
		if home == "" {
			return "", errors.New("HOME is not set")
		}
		return joinForOS(goos, home, "Library", "Logs", appIdentifier), nil
	case "windows":
		localAppData := env("LOCALAPPDATA")
		if localAppData == "" {
			return "", errors.New("LOCALAPPDATA is not set")
		}
		return joinForOS(goos, localAppData, appIdentifier, "logs"), nil
	case "linux":
		dataDir, err := legacyAppDataDir(goos, env)
		if err != nil {
			return "", err
		}
		return joinForOS(goos, dataDir, "logs"), nil
	default:
		return "", fmt.Errorf("unsupported GOOS: %s", goos)
	}
}

func legacyPaths(goos string, env func(string) string) (string, string, error) {
	dataDir, err := legacyAppDataDir(goos, env)
	if err != nil {
		return "", "", err
	}
	logDir, err := legacyLogDir(goos, env)
	if err != nil {
		return "", "", err
	}
	return dataDir, logDir, nil
}

// applyLegacyPaths points MyGo at the directories the legacy desktop build
// used, so an existing install keeps its SQLite database, secrets and logs in
// place.
func applyLegacyPaths() error {
	dataDir, logDir, err := legacyPaths(runtime.GOOS, os.Getenv)
	if err != nil {
		return err
	}
	mygo.App.SetPath(mygo.PathUserData, dataDir)
	mygo.App.SetPath(mygo.PathLogs, logDir)
	return nil
}
