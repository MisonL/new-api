package desktop

import (
	"fmt"
	"net"
	"strings"
	"testing"
)

func TestEnsurePortAvailableRejectsListeningPort(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	_, portText, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	var port uint16
	if _, err := fmt.Sscanf(portText, "%d", &port); err != nil {
		t.Fatal(err)
	}
	err = ensurePortAvailable(port)
	if err == nil {
		t.Fatal("expected a listening port to be reported as occupied")
	}
	if !strings.Contains(err.Error(), "already in use before starting desktop sidecar") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestEnsurePortAvailableAcceptsClosedPort(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, portText, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	var port uint16
	if _, err := fmt.Sscanf(portText, "%d", &port); err != nil {
		t.Fatal(err)
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if err := ensurePortAvailable(port); err != nil {
		t.Fatalf("a closed port must be available: %v", err)
	}
}
