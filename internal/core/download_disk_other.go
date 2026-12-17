//go:build !unix && !windows

package core

// isDiskFullError reports whether err (possibly wrapped) is a filesystem
// out-of-space or quota error. This fallback has no errno inspection.
func isDiskFullError(err error) bool {
	return false
}
