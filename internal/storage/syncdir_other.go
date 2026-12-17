//go:build !windows

package storage

import "os"

// syncDir flushes the directory entry after a rename when the platform
// supports fsync on a directory. Callers treat errors as best effort.
func syncDir(dir string) error {
	file, err := os.Open(dir)
	if err != nil {
		return err
	}
	syncErr := file.Sync()
	closeErr := file.Close()
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}
