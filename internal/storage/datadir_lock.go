package storage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const (
	// dataDirLockFileName is the file inside the data directory whose OS-level
	// lock coordinates exclusive ownership between TunFlow instances.
	dataDirLockFileName = "tunflow.lock"

	// The data directory and its lock file use the same private permissions as
	// the other files this package manages.
	dataDirLockDirMode  = 0o700
	dataDirLockFileMode = 0o600
)

// ErrDataDirLocked reports that the data directory is already owned by another
// process or by another open DataDirLock in this process.
var ErrDataDirLocked = errors.New("storage: data directory is already in use")

// DataDirLock is an exclusive cross-process lock on a TunFlow data directory.
//
// The lock is an OS file lock on <dataDir>/tunflow.lock. The lock file is
// deliberately never removed: unlinking it would let a second process create
// and lock a new file while the first still holds the old inode. Only the OS
// lock decides ownership; the existence or contents of the file never do. The
// OS releases the lock automatically when the owning process exits, including
// after a crash or a forced kill, so a stale lock file cannot permanently block
// startup.
//
// A DataDirLock must be released by calling Release. Release is idempotent and
// safe to call on a nil *DataDirLock.
type DataDirLock struct {
	path string
	file *os.File

	mu       sync.Mutex
	released bool
}

// AcquireDataDirLock takes the exclusive cross-process lock for dataDir,
// creating dataDir with mode 0700 when it does not exist yet. On success the
// caller owns the returned lock and must call Release; the lock must stay held
// until database access and background work have fully stopped.
//
// An error wrapping ErrDataDirLocked is returned when another process, or
// another open DataDirLock in this process, already holds the lock.
func AcquireDataDirLock(dataDir string) (*DataDirLock, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, errors.New("storage: data directory must not be empty")
	}
	if strings.ContainsRune(dataDir, '\x00') {
		return nil, fmt.Errorf("storage: data directory %q contains a NUL byte", dataDir)
	}

	absDataDir, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, fmt.Errorf("storage: resolve data directory %q: %w", dataDir, err)
	}
	absDataDir = filepath.Clean(absDataDir)

	if err := os.MkdirAll(absDataDir, dataDirLockDirMode); err != nil {
		return nil, fmt.Errorf("storage: create data directory %q: %w", absDataDir, err)
	}
	info, err := os.Stat(absDataDir)
	if err != nil {
		return nil, fmt.Errorf("storage: inspect data directory %q: %w", absDataDir, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("storage: data directory %q is not a directory", absDataDir)
	}

	lockPath := filepath.Join(absDataDir, dataDirLockFileName)
	file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, dataDirLockFileMode)
	if err != nil {
		return nil, fmt.Errorf("storage: open data directory lock %q: %w", lockPath, err)
	}
	if err := file.Chmod(dataDirLockFileMode); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("storage: set permissions on data directory lock %q: %w", lockPath, err)
	}
	if err := lockDataDirFile(file); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("storage: lock data directory %q: %w", absDataDir, err)
	}

	return &DataDirLock{path: lockPath, file: file}, nil
}

// Release unlocks the data directory and closes the lock file handle. It is
// idempotent: repeated calls, including on a nil receiver, are safe and return
// nil once the lock has been released. An error is reported when the OS unlock
// or the file close fails.
func (l *DataDirLock) Release() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.released {
		return nil
	}
	l.released = true
	if l.file == nil {
		return nil
	}

	var errs []error
	if err := unlockDataDirFile(l.file); err != nil {
		errs = append(errs, err)
	}
	if err := l.file.Close(); err != nil {
		errs = append(errs, fmt.Errorf("storage: close data directory lock %q: %w", l.path, err))
	}
	l.file = nil
	return errors.Join(errs...)
}
