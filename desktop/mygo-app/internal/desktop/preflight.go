package desktop

import (
	"errors"
	"fmt"
	"net"
	"syscall"
)

// ensurePortAvailable reports whether the local port can be bound. A refused
// connection means nothing is listening, so the port is free.
func ensurePortAvailable(port uint16) error {
	address := fmt.Sprintf("127.0.0.1:%d", port)
	conn, err := net.DialTimeout("tcp", address, preflightDialTimeout)
	if err == nil {
		_ = conn.Close()
		return fmt.Errorf("port %d is already in use before starting desktop sidecar", port)
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return nil
	}
	return fmt.Errorf("cannot confirm whether port %d is available: %w", port, err)
}
