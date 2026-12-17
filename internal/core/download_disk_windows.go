//go:build windows

package core

import (
	"errors"
	"syscall"
)

// Windows reports a full volume as ERROR_DISK_FULL (112) or
// ERROR_HANDLE_DISK_FULL (39); Go's syscall package does not export those
// names. The invented ENOSPC/EDQUOT values are also recognized so an injected
// write error behaves the same way on every platform.
const (
	windowsErrorHandleDiskFull syscall.Errno = 39
	windowsErrorDiskFull       syscall.Errno = 112
)

// isDiskFullError reports whether err (possibly wrapped) is a filesystem
// out-of-space or quota error.
func isDiskFullError(err error) bool {
	if errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) {
		return true
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno == windowsErrorHandleDiskFull || errno == windowsErrorDiskFull
	}
	return false
}
