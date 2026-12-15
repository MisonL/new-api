//go:build windows

package desktop

import (
	"errors"
	"fmt"
	"net"
	"os"
	"testing"

	"golang.org/x/sys/windows"
)

func TestConnectionRefusedRecognizesWSAECONNREFUSED(t *testing.T) {
	err := &net.OpError{
		Op:  "dial",
		Net: "tcp",
		Err: &os.SyscallError{Syscall: "connectex", Err: windows.WSAECONNREFUSED},
	}
	if !connectionRefused(err) {
		t.Fatal("WSAECONNREFUSED must be recognized as connection refused")
	}
	if !connectionRefused(fmt.Errorf("dial: %w", err)) {
		t.Fatal("wrapped WSAECONNREFUSED must be recognized")
	}
	if connectionRefused(errors.New("other")) {
		t.Fatal("unrelated errors must not be treated as connection refused")
	}
}
