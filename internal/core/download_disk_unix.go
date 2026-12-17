//go:build unix

package core

import (
	"errors"
	"syscall"
)

// isDiskFullError reports whether err (possibly wrapped) is a filesystem
// out-of-space or quota error.
func isDiskFullError(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT)
}
