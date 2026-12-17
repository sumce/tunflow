//go:build linux

package core

import (
	"errors"
	"os"
	"syscall"
)

// openDownloadDestination opens path for writing without following a symbolic
// link in its final component. O_NOFOLLOW protects the staging path even
// though the staging directory is private and created by the store.
func openDownloadDestination(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return nil, errors.New("destination must not be a symbolic link")
		}
		return nil, err
	}
	return file, nil
}
