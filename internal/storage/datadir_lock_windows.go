//go:build windows

package storage

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

const (
	// LockFileEx flags from winbase.h.
	lockfileFailImmediately = 0x00000001
	lockfileExclusiveLock   = 0x00000002

	// errorLockViolation is ERROR_LOCK_VIOLATION (33): the requested byte range
	// is already locked by another handle.
	errorLockViolation = syscall.Errno(33)
)

var (
	procLockFileEx   = syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx")
	procUnlockFileEx = syscall.NewLazyDLL("kernel32.dll").NewProc("UnlockFileEx")
)

// lockDataDirFile locks the first byte of the lock file without blocking.
// LockFileEx byte-range locks are associated with the file handle, so an
// independent second open in this same process conflicts just like a handle
// from another process.
func lockDataDirFile(file *os.File) error {
	var overlapped syscall.Overlapped
	r1, _, callErr := procLockFileEx.Call(
		file.Fd(),
		uintptr(lockfileFailImmediately|lockfileExclusiveLock),
		0, // reserved
		1, // lock one byte at offset 0 (low 32 bits)
		0, // high 32 bits
		uintptr(unsafe.Pointer(&overlapped)),
	)
	runtime.KeepAlive(&overlapped)
	if r1 == 0 {
		if errors.Is(callErr, errorLockViolation) {
			return ErrDataDirLocked
		}
		if callErr == nil || errors.Is(callErr, syscall.Errno(0)) {
			return errors.New("storage: LockFileEx data directory lock failed")
		}
		return fmt.Errorf("storage: LockFileEx data directory lock: %w", callErr)
	}
	return nil
}

// unlockDataDirFile releases the byte-range lock acquired by lockDataDirFile.
func unlockDataDirFile(file *os.File) error {
	var overlapped syscall.Overlapped
	r1, _, callErr := procUnlockFileEx.Call(
		file.Fd(),
		0, // reserved
		1, // unlock one byte at offset 0 (low 32 bits)
		0, // high 32 bits
		uintptr(unsafe.Pointer(&overlapped)),
	)
	runtime.KeepAlive(&overlapped)
	if r1 == 0 {
		if callErr == nil || errors.Is(callErr, syscall.Errno(0)) {
			return errors.New("storage: UnlockFileEx data directory lock failed")
		}
		return fmt.Errorf("storage: UnlockFileEx data directory lock: %w", callErr)
	}
	return nil
}
