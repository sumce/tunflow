//go:build !linux

package core

import "os"

// openDownloadDestination opens path for writing. On systems without
// O_NOFOLLOW support here, the staging directory remains private and the
// caller-provided path is trusted; the file is restricted to mode 0600 after
// it is opened.
func openDownloadDestination(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
}
