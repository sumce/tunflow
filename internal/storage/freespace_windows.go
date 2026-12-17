//go:build windows

package storage

import (
	"errors"
	"syscall"
	"unsafe"
)

// procGetDiskFreeSpaceExW is resolved lazily from kernel32.dll. The standard
// library has no wrapper for it, so we call the Win32 function directly; no
// third-party module is needed.
var procGetDiskFreeSpaceExW = syscall.NewLazyDLL("kernel32.dll").NewProc("GetDiskFreeSpaceExW")

// platformFreeSpace reports the bytes available to the calling user on the
// volume that contains dir.
func platformFreeSpace(dir string) (uint64, error) {
	path, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		return 0, err
	}
	var (
		freeToCaller uint64
		totalBytes   uint64
		totalFree    uint64
	)
	r1, _, callErr := procGetDiskFreeSpaceExW.Call(
		uintptr(unsafe.Pointer(path)),
		uintptr(unsafe.Pointer(&freeToCaller)),
		uintptr(unsafe.Pointer(&totalBytes)),
		uintptr(unsafe.Pointer(&totalFree)),
	)
	if r1 == 0 {
		if callErr != nil && callErr != syscall.Errno(0) {
			return 0, callErr
		}
		return 0, errors.New("storage: GetDiskFreeSpaceExW failed")
	}
	return freeToCaller, nil
}
