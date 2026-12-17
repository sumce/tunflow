//go:build unix

package storage

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// lockDataDirFile takes a non-blocking exclusive advisory lock on the whole
// open file. flock locks belong to the open file description, so a second
// independent open in the same process conflicts too.
func lockDataDirFile(file *os.File) error {
	for {
		err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		switch {
		case err == nil:
			return nil
		case errors.Is(err, syscall.EINTR):
			continue
		case errors.Is(err, syscall.EWOULDBLOCK), errors.Is(err, syscall.EAGAIN):
			return ErrDataDirLocked
		default:
			return fmt.Errorf("storage: flock data directory lock: %w", err)
		}
	}
}

// unlockDataDirFile releases the flock acquired by lockDataDirFile.
func unlockDataDirFile(file *os.File) error {
	for {
		err := syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
		switch {
		case err == nil:
			return nil
		case errors.Is(err, syscall.EINTR):
			continue
		default:
			return fmt.Errorf("storage: unlock data directory lock: %w", err)
		}
	}
}
