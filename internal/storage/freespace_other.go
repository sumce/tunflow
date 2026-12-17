//go:build !linux && !windows

package storage

// platformFreeSpace is not implemented on this platform. PrepareStaging skips
// the free-space check when the probe reports errFreeSpaceUnsupported.
func platformFreeSpace(string) (uint64, error) {
	return 0, errFreeSpaceUnsupported
}
