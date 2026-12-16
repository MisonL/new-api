package desktop

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	desktopInstanceHeader = "X-New-Api-Desktop-Instance"
	probeBodyLimit        = 64 * 1024
	probeObservationLimit = 120
	probeRequestTimeout   = 2 * time.Second
	readyProbeAttempts    = 150
	readyProbeInterval    = 200 * time.Millisecond
	preflightDialTimeout  = 300 * time.Millisecond
)

// ProbeResult is the readiness verdict plus a credential-free observation that
// diagnostics can show when startup fails.
type ProbeResult struct {
	Ready       bool
	Observation string
}

func probeReadiness(ctx context.Context, client *http.Client, port uint16) ProbeResult {
	return probeReadinessWithToken(ctx, client, port, "")
}

func probeReadinessWithToken(ctx context.Context, client *http.Client, port uint16, instanceToken string) ProbeResult {
	if client == nil {
		client = &http.Client{Timeout: probeRequestTimeout}
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/api/status", port)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return ProbeResult{Observation: fmt.Sprintf("status=request_error; body_prefix=%s", err)}
	}
	response, err := client.Do(request)
	if err != nil {
		return ProbeResult{Observation: fmt.Sprintf("status=transport_error; body_prefix=%s", err)}
	}
	defer response.Body.Close()

	body, err := io.ReadAll(io.LimitReader(response.Body, probeBodyLimit))
	if err != nil {
		return ProbeResult{Observation: fmt.Sprintf("status=%d; body_prefix=read_error: %s", response.StatusCode, err)}
	}
	observation := summarizeProbeResponse(response.StatusCode, body)
	if response.StatusCode != http.StatusOK {
		return ProbeResult{Observation: observation}
	}
	if instanceToken != "" {
		got := response.Header.Get(desktopInstanceHeader)
		if subtle.ConstantTimeCompare([]byte(got), []byte(instanceToken)) != 1 {
			return ProbeResult{Observation: observation + "; instance=token_mismatch"}
		}
	}

	var payload struct {
		Success bool `json:"success"`
		Data    struct {
			Version string `json:"version"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return ProbeResult{Observation: observation}
	}
	if !payload.Success || strings.TrimSpace(payload.Data.Version) == "" {
		return ProbeResult{Observation: observation}
	}
	return ProbeResult{Ready: true, Observation: observation}
}

func summarizeProbeResponse(statusCode int, body []byte) string {
	normalized := strings.Join(strings.Fields(strings.ToValidUTF8(string(body), "�")), " ")
	if normalized == "" {
		return fmt.Sprintf("status=%d", statusCode)
	}
	return fmt.Sprintf("status=%d; body_prefix=%s", statusCode, truncateRunes(normalized, probeObservationLimit))
}

func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}

func waitForReady(ctx context.Context, port uint16, attempts int, interval time.Duration) error {
	return waitForReadyWithToken(ctx, port, "", attempts, interval)
}

func waitForReadyWithToken(ctx context.Context, port uint16, instanceToken string, attempts int, interval time.Duration) error {
	if attempts <= 0 {
		attempts = readyProbeAttempts
	}
	if interval <= 0 {
		interval = readyProbeInterval
	}
	client := &http.Client{Timeout: probeRequestTimeout}
	last := ProbeResult{}
	for attempt := 0; attempt < attempts; attempt++ {
		select {
		case <-ctx.Done():
			return fmt.Errorf("timed out waiting for ready local server: %w (last probe observation: %s)", ctx.Err(), last.Observation)
		default:
		}
		last = probeReadinessWithToken(ctx, client, port, instanceToken)
		if last.Ready {
			return nil
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("timed out waiting for ready local server: %w (last probe observation: %s)", ctx.Err(), last.Observation)
		case <-timer.C:
		}
	}
	return fmt.Errorf("timed out waiting for ready local server after %d attempts (last probe observation: %s)", attempts, last.Observation)
}
