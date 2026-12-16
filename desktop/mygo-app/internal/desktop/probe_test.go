package desktop

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func serverPort(t *testing.T, server *httptest.Server) uint16 {
	t.Helper()
	_, portText, err := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	var port uint16
	if _, err := fmt.Sscanf(portText, "%d", &port); err != nil {
		t.Fatal(err)
	}
	return port
}

func TestProbeReadiness(t *testing.T) {
	tests := []struct {
		name      string
		handler   http.HandlerFunc
		wantReady bool
	}{
		{
			name: "success",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"success":true,"data":{"version":"v1.2.1"}}`)
			},
			wantReady: true,
		},
		{
			name: "chunked success",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				if flusher, ok := w.(http.Flusher); ok {
					flusher.Flush()
				}
				fmt.Fprint(w, `{"success":true,"data":{"version":"v1.2.1"}}`)
			},
			wantReady: true,
		},
		{
			name: "success false",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprint(w, `{"success":false,"data":{"version":"v1.2.1"}}`)
			},
		},
		{
			name: "missing version",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprint(w, `{"success":true,"data":{}}`)
			},
		},
		{
			name: "http 500",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, "boom", http.StatusInternalServerError)
			},
		},
		{
			name: "html 200",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprint(w, "<!doctype html><title>not new api</title>")
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(tt.handler)
			defer server.Close()
			result := probeReadiness(context.Background(), server.Client(), serverPort(t, server))
			if result.Ready != tt.wantReady {
				t.Fatalf("Ready = %v, want %v (observation %q)", result.Ready, tt.wantReady, result.Observation)
			}
			if !strings.Contains(result.Observation, "status=") {
				t.Fatalf("observation %q must start with the status line", result.Observation)
			}
		})
	}
}

func TestProbeObservationIsTruncated(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, strings.Repeat("x", probeBodyLimit+512))
	}))
	defer server.Close()
	result := probeReadiness(context.Background(), server.Client(), serverPort(t, server))
	if result.Ready {
		t.Fatal("an oversized non-JSON body must not be ready")
	}
	if len([]rune(result.Observation)) > len("status=200; body_prefix=")+probeObservationLimit {
		t.Fatalf("observation was not truncated: %d runes", len([]rune(result.Observation)))
	}
}

func TestProbeReportsTransportErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	port := serverPort(t, server)
	server.Close()
	result := probeReadiness(context.Background(), &http.Client{Timeout: 500 * time.Millisecond}, port)
	if result.Ready {
		t.Fatal("a closed port must not be ready")
	}
	if !strings.Contains(result.Observation, "transport_error") {
		t.Fatalf("observation %q does not report the transport error", result.Observation)
	}
}

func TestWaitForReadyRetriesUntilSuccess(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		if calls < 3 {
			http.Error(w, "not yet", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, `{"success":true,"data":{"version":"v1.2.1"}}`)
	}))
	defer server.Close()
	if err := waitForReady(context.Background(), serverPort(t, server), 10, time.Millisecond); err != nil {
		t.Fatalf("waitForReady returned error: %v", err)
	}
	if calls < 3 {
		t.Fatalf("expected retries, got %d calls", calls)
	}
}

func TestWaitForReadyReportsLastObservation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "still starting", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	err := waitForReady(context.Background(), serverPort(t, server), 2, time.Millisecond)
	if err == nil {
		t.Fatal("expected a timeout error")
	}
	if !strings.Contains(err.Error(), "last probe observation:") {
		t.Fatalf("error %q does not carry the last observation", err)
	}
}

func TestProbeReadinessRequiresTheInstanceToken(t *testing.T) {
	const token = "desktop-instance-token"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set(desktopInstanceHeader, token)
		fmt.Fprint(w, `{"success":true,"data":{"version":"v1.2.1"}}`)
	}))
	defer server.Close()

	port := serverPort(t, server)
	if result := probeReadinessWithToken(context.Background(), server.Client(), port, token); !result.Ready {
		t.Fatalf("matching token must be ready: %q", result.Observation)
	}
	result := probeReadinessWithToken(context.Background(), server.Client(), port, "another-token")
	if result.Ready {
		t.Fatal("a different instance must not be ready")
	}
	if !strings.Contains(result.Observation, "instance=token_mismatch") {
		t.Fatalf("observation %q does not report the token mismatch", result.Observation)
	}
}
