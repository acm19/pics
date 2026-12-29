//go:build windows

package pics

import (
	"errors"
	"syscall"
)

// errWinNotSameDevice is Win32 ERROR_NOT_SAME_DEVICE (0x11), returned by os.Rename
// across different drive letters or volumes on Windows.
const errWinNotSameDevice = syscall.Errno(17)

// isCrossDeviceErr reports whether err indicates a cross-device rename failure.
func isCrossDeviceErr(err error) bool {
	return errors.Is(err, syscall.EXDEV) || errors.Is(err, errWinNotSameDevice)
}
