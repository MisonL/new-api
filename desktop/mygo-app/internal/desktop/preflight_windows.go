//go:build windows

package desktop

import (
	"errors"

	"golang.org/x/sys/windows"
)

// connectionRefused recognizes the platform's connection-refused error. On
// Windows net returns WSAECONNREFUSED (10061); syscall.ECONNREFUSED there is a
// legacy application error that never equals the socket errno.
func connectionRefused(err error) bool {
	return errors.Is(err, windows.WSAECONNREFUSED)
}
