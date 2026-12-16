package desktop

import (
	"strings"
	"testing"
)

func TestDiagnoseCategories(t *testing.T) {
	tests := []struct {
		name        string
		detail      string
		logs        []string
		wantTitle   string
		recoverable bool
	}{
		{
			name:        "port in use",
			detail:      "bind: address already in use",
			wantTitle:   "Port 3000 is already in use",
			recoverable: true,
		},
		{
			name:        "port in use at 127.0.0.1:4100",
			detail:      "port 127.0.0.1:4100 is already in use before starting desktop sidecar",
			wantTitle:   "Port 4100 is already in use",
			recoverable: true,
		},
		{
			name:        "config invalid",
			detail:      "failed to parse desktop runtime config: unexpected end of JSON input",
			wantTitle:   "Desktop runtime config is invalid",
			recoverable: true,
		},
		{
			name:        "invalid environment port",
			detail:      "invalid NEW_API_DESKTOP_PORT: abc",
			wantTitle:   "Desktop runtime config is invalid",
			recoverable: true,
		},
		{
			name:      "secret invalid",
			detail:    "desktop secret file is invalid: /data/desktop-secrets.json",
			wantTitle: "Desktop secret file is invalid",
		},
		{
			name:      "database locked",
			detail:    "unable to open database file: database is locked",
			wantTitle: "Database file is locked",
		},
		{
			name:      "permission denied",
			detail:    "open /data/new-api.db: permission denied",
			wantTitle: "Permission denied",
		},
		{
			name:        "unexpected service",
			detail:      "timed out waiting for ready local server after 150 attempts",
			logs:        []string{"last probe observation: status=200; body_prefix=<!doctype html>"},
			wantTitle:   "Unexpected service responded on port 3000",
			recoverable: true,
		},
		{
			name:      "local server not ready",
			detail:    "timed out waiting for ready local server after 150 attempts",
			logs:      []string{"last probe observation: transport_error"},
			wantTitle: "Local server did not become ready",
		},
		{
			name:      "file missing",
			detail:    "spawn sidecar: no such file or directory",
			wantTitle: "Required file is missing",
		},
		{
			name:      "fallback",
			detail:    "something unexpected happened",
			wantTitle: "New API startup error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			diagnosis := diagnose(tt.detail, tt.logs)
			if diagnosis.Title != tt.wantTitle {
				t.Fatalf("title = %q, want %q", diagnosis.Title, tt.wantTitle)
			}
			if diagnosis.Summary == "" || diagnosis.Detail == "" {
				t.Fatal("diagnosis must include a summary and detail")
			}
			if got := isServiceRecoverable(diagnosis); got != tt.recoverable {
				t.Fatalf("isServiceRecoverable = %v, want %v", got, tt.recoverable)
			}
		})
	}
}

func TestDiagnoseUsesDetailWhenLogsAreEmpty(t *testing.T) {
	diagnosis := diagnose("bind: address already in use", nil)
	if !strings.Contains(diagnosis.Detail, "3000") {
		t.Fatalf("detail %q should mention the default port", diagnosis.Detail)
	}
}

func TestExtractPortFallsBackToDefault(t *testing.T) {
	if got := extractPort("no address here"); got != defaultLocalServerPort {
		t.Fatalf("extractPort = %d, want %d", got, defaultLocalServerPort)
	}
	if got := extractPort("127.0.0.1:"); got != defaultLocalServerPort {
		t.Fatalf("extractPort = %d, want %d", got, defaultLocalServerPort)
	}
}

func TestExtractLastProbeObservationTakesLastLine(t *testing.T) {
	text := "last probe observation: first\nsome noise\nlast probe observation: second"
	if got := extractLastProbeObservation(text); got != "second" {
		t.Fatalf("observation = %q, want second", got)
	}
}

func TestObserveReadErrorIsNotAnUnexpectedService(t *testing.T) {
	diagnosis := diagnose(
		"timed out waiting for ready local server after 150 attempts",
		[]string{"last probe observation: status=200; body_prefix=read_error: unexpected EOF"},
	)
	if diagnosis.Title != "Local server did not become ready" {
		t.Fatalf("title = %q, want Local server did not become ready", diagnosis.Title)
	}
}
