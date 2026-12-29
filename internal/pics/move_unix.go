//go:build !windows

package pics

import (
	"errors"
	"syscall"
)

// isCrossDeviceErr reports whether err indicates a cross-device rename failure.
func isCrossDeviceErr(err error) bool {
	return errors.Is(err, syscall.EXDEV)
}
