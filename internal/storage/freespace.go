package storage

import (
	"errors"
	"fmt"

	"github.com/sumce/tunflow/internal/core"
)

// errFreeSpaceUnsupported is returned by platformFreeSpace on platforms where
// no free-space probe is implemented. PrepareStaging treats it as unknown and
// skips the check instead of refusing every download.
var errFreeSpaceUnsupported = errors.New("storage: free space probe is unsupported on this platform")

// freeSpaceFunc reports the number of bytes available to the writing process
// on the filesystem that contains dir. CoreStore stores the platform default in
// its freeSpace field; tests may replace that field after construction.
type freeSpaceFunc func(dir string) (uint64, error)

// requiredFreeBytes returns the free space needed before a download of
// expectedBytes may start:
//
//	expectedBytes + max(4 MiB, ceil(expectedBytes * 5 / 100))
//
// The percentage margin is rounded up to a whole byte, so a download never
// needs less headroom than the rule promises. expectedBytes is an int64, so the
// sum is at most about 1.06 * MaxInt64 and cannot overflow uint64.
func requiredFreeBytes(expectedBytes int64) (uint64, error) {
	if expectedBytes <= 0 {
		return 0, fmt.Errorf("storage: expected size %d must be positive", expectedBytes)
	}
	expected := uint64(expectedBytes)
	percentMargin := expected / stagingMarginDivisor
	if expected%stagingMarginDivisor != 0 {
		percentMargin++
	}
	margin := uint64(stagingMarginMinBytes)
	if percentMargin > margin {
		margin = percentMargin
	}
	return expected + margin, nil
}

// checkFreeSpaceLocked verifies that expectedBytes plus the safety margin fits
// in the staging filesystem. Callers hold s.mu.
func (s *CoreStore) checkFreeSpaceLocked(expectedBytes int64) error {
	required, err := requiredFreeBytes(expectedBytes)
	if err != nil {
		return err
	}
	free, err := s.freeSpace(s.stagingDir)
	switch {
	case errors.Is(err, errFreeSpaceUnsupported):
		// No probe on this platform: proceed rather than block every download.
		return nil
	case err != nil:
		return fmt.Errorf("storage: check free space for %q: %w", s.stagingDir, err)
	case free < required:
		return fmt.Errorf("%w: need %d bytes including safety margin, have %d", core.ErrDiskFull, required, free)
	default:
		return nil
	}
}
