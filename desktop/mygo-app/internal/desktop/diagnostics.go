package desktop

import (
	"fmt"
	"strconv"
	"strings"
)

// Diagnosis is the user-facing classification of a startup failure. Titles and
// summaries are kept byte-for-byte identical to the Tauri build so both shells
// explain the same failure the same way.
type Diagnosis struct {
	Title   string `json:"title"`
	Summary string `json:"summary"`
	Detail  string `json:"detail"`
}

const lastProbeObservationMarker = "last probe observation: "

func diagnose(detail string, logLines []string) Diagnosis {
	joined := detail
	if len(logLines) > 0 {
		joined = detail + "\n" + strings.Join(logLines, "\n")
	}
	lower := strings.ToLower(joined)
	port := extractPort(joined)

	if strings.Contains(joined, "bind: address already in use") ||
		strings.Contains(joined, "failed to start HTTP server") ||
		strings.Contains(joined, "is already in use before starting desktop sidecar") {
		return Diagnosis{
			Title:   fmt.Sprintf("Port %d is already in use", port),
			Summary: fmt.Sprintf("New API could not start because port %d is already occupied.", port),
			Detail:  fmt.Sprintf("Close the conflicting process, stop the other New API instance, or change the desktop local port from %d.", port),
		}
	}

	if strings.Contains(joined, "failed to parse desktop runtime config") ||
		strings.Contains(joined, "desktop runtime config is invalid") ||
		strings.Contains(joined, "invalid NEW_API_DESKTOP_PORT") {
		return Diagnosis{
			Title:   "Desktop runtime config is invalid",
			Summary: "The desktop local runtime configuration could not be loaded.",
			Detail:  "Open Service Management, choose a valid local port, save the configuration and retry startup.",
		}
	}

	if strings.Contains(joined, "failed to parse desktop secret file") ||
		strings.Contains(joined, "desktop secret file is invalid") ||
		strings.Contains(joined, "failed to read desktop secret file") {
		return Diagnosis{
			Title:   "Desktop secret file is invalid",
			Summary: "The desktop secret file (desktop-secrets.json) could not be read or parsed.",
			Detail:  "Restore desktop-secrets.json from a backup, or delete it to let the app generate new secrets. Deleting it changes SESSION_SECRET (all local sessions are signed out) and CRYPTO_SECRET (channel credentials encrypted with the old value can no longer be decrypted).",
		}
	}

	if strings.Contains(lower, "database is locked") ||
		strings.Contains(lower, "unable to open database") {
		return Diagnosis{
			Title:   "Database file is locked",
			Summary: "The local SQLite data file is being used by another process.",
			Detail:  "Ensure only one desktop instance is using the data directory, then retry.",
		}
	}

	if strings.Contains(lower, "permission denied") ||
		strings.Contains(lower, "access denied") {
		return Diagnosis{
			Title:   "Permission denied",
			Summary: "New API does not have permission to access a required file or directory.",
			Detail:  "Check file permissions for the application bundle, data directory and log directory.",
		}
	}

	if strings.Contains(joined, "timed out waiting for ready local server") {
		if observation := extractLastProbeObservation(joined); observation != "" {
			if observationHasHTTPStatus(observation) {
				return Diagnosis{
					Title:   fmt.Sprintf("Unexpected service responded on port %d", port),
					Summary: fmt.Sprintf("Port %d answered the readiness probe, but the response did not look like New API.", port),
					Detail:  fmt.Sprintf("Another local service may already be listening on port %d. Last probe observation: %s", port, observation),
				}
			}
		}
		return Diagnosis{
			Title:   "Local server did not become ready",
			Summary: fmt.Sprintf("New API opened port %d but did not pass the readiness check in time.", port),
			Detail:  fmt.Sprintf("Check the sidecar logs for startup failures, database migration problems or another process responding on port %d.", port),
		}
	}

	if strings.Contains(joined, "no such file or directory") {
		return Diagnosis{
			Title:   "Required file is missing",
			Summary: "A required runtime file could not be found.",
			Detail:  "Rebuild the desktop bundle and verify the sidecar binary is packaged correctly.",
		}
	}

	return Diagnosis{
		Title:   "New API startup error",
		Summary: "The desktop runtime failed before the local service became stable.",
		Detail:  "Use \"View Log\" to inspect the captured sidecar output and startup trace.",
	}
}

func isServiceRecoverable(diagnosis Diagnosis) bool {
	return strings.HasPrefix(diagnosis.Title, "Port ") ||
		strings.HasPrefix(diagnosis.Title, "Unexpected service") ||
		diagnosis.Title == "Desktop runtime config is invalid"
}

func extractPort(text string) uint16 {
	const marker = "127.0.0.1:"
	index := strings.Index(text, marker)
	if index < 0 {
		return defaultLocalServerPort
	}
	digits := 0
	for digits < len(text)-index-len(marker) {
		ch := text[index+len(marker)+digits]
		if ch < '0' || ch > '9' {
			break
		}
		digits++
	}
	if digits == 0 {
		return defaultLocalServerPort
	}
	var port uint16
	if _, err := fmt.Sscanf(text[index+len(marker):index+len(marker)+digits], "%d", &port); err != nil || port == 0 {
		return defaultLocalServerPort
	}
	return port
}

func observationHasHTTPStatus(observation string) bool {
	if strings.HasPrefix(observation, "HTTP/1.1") || strings.HasPrefix(observation, "HTTP/1.0") {
		return true
	}
	if strings.Contains(observation, "read_error:") {
		return false
	}
	first, _, _ := strings.Cut(observation, ";")
	value, ok := strings.CutPrefix(strings.TrimSpace(first), "status=")
	if !ok {
		return false
	}
	_, err := strconv.Atoi(value)
	return err == nil
}

func extractLastProbeObservation(text string) string {
	lines := strings.Split(text, "\n")
	for index := len(lines) - 1; index >= 0; index-- {
		line := strings.TrimSpace(lines[index])
		position := strings.Index(line, lastProbeObservationMarker)
		if position < 0 {
			continue
		}
		return strings.TrimSpace(line[position+len(lastProbeObservationMarker):])
	}
	return ""
}
