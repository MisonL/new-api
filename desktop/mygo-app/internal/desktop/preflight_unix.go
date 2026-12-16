//go:build !windows

package desktop

import (
	"errors"
	"syscall"
)

// connectionRefused recognizes the platform's connection-refused error. On
// Unix syscall.ECONNREFUSED is the errno net returns.
func connectionRefused(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED)
}
