package common

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// DesktopParentPIDEnv names the desktop shell process that owns this sidecar.
// When it exits, the sidecar shuts down through the normal signal path instead
// of staying behind and holding the SQLite file and the local port.
const DesktopParentPIDEnv = "NEW_API_DESKTOP_PARENT_PID"

// DesktopInstanceTokenEnv carries a per-launch random token that the desktop
// shell expects the gateway to echo on /api/status. It lets readiness probing
// distinguish our sidecar from another local process that grabbed the port.
const DesktopInstanceTokenEnv = "NEW_API_DESKTOP_INSTANCE_TOKEN"

const desktopParentWatchdogInterval = time.Second

// StartDesktopParentWatchdog returns a channel that closes once the parent
// process named in NEW_API_DESKTOP_PARENT_PID is gone. It returns nil when the
// variable is unset, so a gateway started by Docker or systemd never arms it.
func StartDesktopParentWatchdog(ctx context.Context) <-chan struct{} {
	pid, configured, err := desktopParentPID(os.Getenv)
	if err != nil {
		SysError("ignoring " + DesktopParentPIDEnv + ": " + err.Error())
		return nil
	}
	if !configured {
		return nil
	}
	SysLog(fmt.Sprintf("desktop parent watchdog enabled: parent pid=%d", pid))
	return startDesktopParentWatchdog(ctx, pid, desktopParentWatchdogInterval, desktopParentAlive)
}

func desktopParentPID(env func(string) string) (int, bool, error) {
	raw := strings.TrimSpace(env(DesktopParentPIDEnv))
	if raw == "" {
		return 0, false, nil
	}
	pid, err := strconv.Atoi(raw)
	if err != nil {
		return 0, false, err
	}
	if pid <= 1 {
		return 0, false, fmt.Errorf("must be a process id greater than 1, got %q", raw)
	}
	return pid, true, nil
}

func startDesktopParentWatchdog(ctx context.Context, pid int, interval time.Duration, alive func(int) bool) <-chan struct{} {
	gone := make(chan struct{})
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !alive(pid) {
					close(gone)
					return
				}
			}
		}
	}()
	return gone
}
