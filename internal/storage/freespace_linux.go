//go:build linux

package storage

import (
	"fmt"
	"syscall"
)

// platformFreeSpace reports the bytes available to the current user on the
// filesystem that contains dir, using statfs(2). Only the standard library is
// used so the Linux target needs no extra dependency.
func platformFreeSpace(dir string) (uint64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(dir, &stat); err != nil {
		return 0, err
	}
	if stat.Bsize <= 0 {
		return 0, fmt.Errorf("storage: statfs returned invalid block size %d", stat.Bsize)
	}
	return uint64(stat.Bavail) * uint64(stat.Bsize), nil
}
