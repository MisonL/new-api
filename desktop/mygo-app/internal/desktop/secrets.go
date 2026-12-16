package desktop

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	secretsFileVersion = 1
	secretBytes        = 32
	secretPlaceholder  = "random_string"
	secretsFileName    = "desktop-secrets.json"
)

// Secrets mirrors desktop-secrets.json. CryptoSecret encrypts saved channel
// credentials, so it must never be regenerated silently.
type Secrets struct {
	Version       int    `json:"version"`
	SessionSecret string `json:"session_secret"`
	CryptoSecret  string `json:"crypto_secret"`
}

func loadOrCreateSecrets(path string) (Secrets, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		sessionSecret, genErr := generateSecret()
		if genErr != nil {
			return Secrets{}, genErr
		}
		cryptoSecret, genErr := generateSecret()
		if genErr != nil {
			return Secrets{}, genErr
		}
		secrets := Secrets{
			Version:       secretsFileVersion,
			SessionSecret: sessionSecret,
			CryptoSecret:  cryptoSecret,
		}
		if saveErr := saveSecrets(path, secrets); saveErr != nil {
			return Secrets{}, saveErr
		}
		return secrets, nil
	}
	if err != nil {
		return Secrets{}, fmt.Errorf("failed to read desktop secret file: %w", err)
	}

	var secrets Secrets
	if unmarshalErr := json.Unmarshal(data, &secrets); unmarshalErr != nil {
		return Secrets{}, fmt.Errorf("failed to parse desktop secret file: %w", unmarshalErr)
	}
	sessionSecret, ok := normalizeSecretValue(secrets.SessionSecret)
	if !ok {
		return Secrets{}, fmt.Errorf("desktop secret file is invalid: %s", path)
	}
	cryptoSecret, ok := normalizeSecretValue(secrets.CryptoSecret)
	if !ok {
		return Secrets{}, fmt.Errorf("desktop secret file is invalid: %s", path)
	}
	secrets.SessionSecret = sessionSecret
	secrets.CryptoSecret = cryptoSecret
	return secrets, nil
}

func saveSecrets(path string, secrets Secrets) error {
	secrets.Version = secretsFileVersion
	data, err := json.MarshalIndent(secrets, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to serialize desktop secrets: %w", err)
	}
	data = append(data, '\n')
	if err := ensurePrivateDirectory(filepath.Dir(path)); err != nil {
		return err
	}
	if err := writeFileAtomic(path, data, privateFileMode); err != nil {
		return fmt.Errorf("failed to write desktop secret file: %w", err)
	}
	return nil
}

func generateSecret() (string, error) {
	raw := make([]byte, secretBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("failed to generate desktop secret: %w", err)
	}
	return hex.EncodeToString(raw), nil
}

func normalizeSecretValue(value string) (string, bool) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" || trimmed == secretPlaceholder {
		return "", false
	}
	return trimmed, true
}

func ensurePrivateDirectory(dir string) error {
	if err := os.MkdirAll(dir, privateDirectoryMode); err != nil {
		return fmt.Errorf("failed to create directory %s: %w", dir, err)
	}
	// MkdirAll leaves an existing directory's mode unchanged.
	if err := os.Chmod(dir, privateDirectoryMode); err != nil {
		return fmt.Errorf("failed to restrict directory permissions %s: %w", dir, err)
	}
	return nil
}
