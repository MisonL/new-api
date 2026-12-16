package desktop

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCreateSecrets(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, secretsFileName)

	secrets, err := loadOrCreateSecrets(path)
	if err != nil {
		t.Fatalf("loadOrCreateSecrets returned error: %v", err)
	}
	for name, value := range map[string]string{
		"session": secrets.SessionSecret,
		"crypto":  secrets.CryptoSecret,
	} {
		raw, decodeErr := hex.DecodeString(value)
		if decodeErr != nil || len(raw) != secretBytes {
			t.Fatalf("%s secret = %q is not %d random bytes in hex", name, value, secretBytes)
		}
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("secret file was not created: %v", err)
	}
	if runtime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm != privateFileMode {
			t.Fatalf("secret file permissions = %o, want %o", perm, privateFileMode)
		}
		dirInfo, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if perm := dirInfo.Mode().Perm(); perm != privateDirectoryMode {
			t.Fatalf("data directory permissions = %o, want %o", perm, privateDirectoryMode)
		}
	}
}

func TestLoadExistingSecrets(t *testing.T) {
	path := filepath.Join(t.TempDir(), secretsFileName)
	payload := Secrets{
		Version:       secretsFileVersion,
		SessionSecret: "1111111111111111111111111111111111111111111111111111111111111111",
		CryptoSecret:  "2222222222222222222222222222222222222222222222222222222222222222",
	}
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	secrets, err := loadOrCreateSecrets(path)
	if err != nil {
		t.Fatalf("loadOrCreateSecrets returned error: %v", err)
	}
	if secrets.SessionSecret != payload.SessionSecret || secrets.CryptoSecret != payload.CryptoSecret {
		t.Fatal("existing secrets were not preserved")
	}
}

func TestSecretsRejectInvalidValues(t *testing.T) {
	tests := []struct {
		name    string
		session string
		crypto  string
	}{
		{name: "empty session", session: "", crypto: "abc"},
		{name: "empty crypto", session: "abc", crypto: ""},
		{name: "placeholder session", session: secretPlaceholder, crypto: "abc"},
		{name: "placeholder crypto", session: "abc", crypto: secretPlaceholder},
		{name: "whitespace only", session: "   ", crypto: "abc"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), secretsFileName)
			payload := Secrets{Version: secretsFileVersion, SessionSecret: tt.session, CryptoSecret: tt.crypto}
			data, err := json.Marshal(payload)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := loadOrCreateSecrets(path); err == nil {
				t.Fatal("expected an invalid secret file to fail explicitly")
			}
		})
	}
}

func TestSecretsRejectCorruptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), secretsFileName)
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadOrCreateSecrets(path); err == nil {
		t.Fatal("expected a corrupt secret file to fail explicitly")
	}
}

func TestGeneratedSecretsDiffer(t *testing.T) {
	first, err := generateSecret()
	if err != nil {
		t.Fatal(err)
	}
	second, err := generateSecret()
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("two generated secrets must not be equal")
	}
}
