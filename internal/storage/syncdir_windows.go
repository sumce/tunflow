//go:build windows

package storage

// syncDir is a no-op on Windows, where the standard library has no way to
// fsync a directory. The rename itself is atomic; directory durability is
// handled by the filesystem.
func syncDir(string) error {
	return nil
}
