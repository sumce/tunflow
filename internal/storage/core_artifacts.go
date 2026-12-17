package storage

import (
	"compress/gzip"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"

	"github.com/sumce/tunflow/internal/core"
)

// maxArtifactCount is the number of verified compressed archives retained in
// the artifact cache. Each successful commit removes older rows and their files
// beyond this limit, keeping the download cache and its disk usage bounded.
const maxArtifactCount = 16

// stagingFileNamePattern matches exactly the names produced by os.CreateTemp
// in PrepareStaging: <stagingFilePrefix><decimal uint32><stagingFileSuffix>.
// Anything else inside the staging directory, including names that merely start
// with "core-" or end with ".tmp", is not owned by this module.
var stagingFileNamePattern = regexp.MustCompile(
	`^` + regexp.QuoteMeta(stagingFilePrefix) + `(0|[1-9][0-9]{0,9})` + regexp.QuoteMeta(stagingFileSuffix) + `$`,
)

// isOwnedStagingFileName reports whether name is a staging file name this
// module can have created. It is intentionally strict: an arbitrary file in
// the staging directory (for example "core-notes.tmp" or "notes.txt") must
// never be classified as a leftover download.
func isOwnedStagingFileName(name string) bool {
	match := stagingFileNamePattern.FindStringSubmatch(name)
	if len(match) != 2 {
		return false
	}
	_, err := strconv.ParseUint(match[1], 10, 32)
	return err == nil
}

// isOwnedArtifactName reports whether a file called name directly inside
// <artifactsDir>/<version>/linux/<arch> is an archive this module could have
// produced. Ownership requires both the Resolver-supported exact asset name for
// that version and architecture and a plain file name. Generic asset-like names
// (notes.txt, hashes.json, unrelated.zip, assets for another version or
// architecture) are not owned.
func isOwnedArtifactName(version, arch, name string) bool {
	if validateVersion(version) != nil || validateArch(arch) != nil {
		return false
	}
	if validateAssetName(name) != nil {
		return false
	}
	return core.IsSupportedAssetName(arch, version, name)
}

// isCompleteGzipFile reports whether path is a readable, complete gzip stream
// (all members valid). It bounds decompression so a crafted file cannot make
// startup cleanup unbounded. Unreadable, truncated, corrupt or non-gzip files
// return false and are therefore treated as not owned rather than removed.
func isCompleteGzipFile(path string) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()

	reader, err := gzip.NewReader(file)
	if err != nil {
		return false
	}
	defer reader.Close()

	limit := core.DefaultMaxDecompressedBytes
	copied, err := io.Copy(io.Discard, io.LimitReader(reader, limit+1))
	if err != nil {
		return false
	}
	return copied <= limit
}

const selectArtifactSQL = `SELECT version, os, arch, asset_name, size_bytes, sha256, downloaded_at
	FROM core_artifacts`

const upsertArtifactSQL = `INSERT INTO core_artifacts (
		version, os, arch, asset_name, size_bytes, sha256, downloaded_at
	) VALUES (?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(version, os, arch) DO UPDATE SET
		asset_name = excluded.asset_name,
		size_bytes = excluded.size_bytes,
		sha256 = excluded.sha256,
		downloaded_at = excluded.downloaded_at`

func scanArtifact(row rowScanner) (core.Artifact, error) {
	var (
		artifact     core.Artifact
		downloadedAt string
	)
	if err := row.Scan(
		&artifact.Version, &artifact.OS, &artifact.Arch, &artifact.AssetName,
		&artifact.SizeBytes, &artifact.SHA256, &downloadedAt,
	); err != nil {
		return core.Artifact{}, err
	}
	parsed, err := parseTimestamp(downloadedAt)
	if err != nil {
		return core.Artifact{}, err
	}
	artifact.DownloadedAt = parsed
	return artifact, nil
}

// verifyArtifactFileLocked checks the file backing record. It returns true only
// when the file exists as a regular file below the artifact root (with no
// symlinked parent directory), has the recorded size, and its streamed SHA-256
// matches the recorded digest. When cleanup is true, a corrupt regular file or
// a symlink at the final path is removed; nothing is ever removed through a
// symlinked parent directory.
func (s *CoreStore) verifyArtifactFileLocked(record core.Artifact, cleanup bool) (bool, error) {
	if err := validateArtifact(record); err != nil {
		return false, nil
	}
	path, err := s.artifactFilePath(record)
	if err != nil {
		return false, nil
	}

	ok, err := s.parentChainIsRealDir(path)
	if err != nil {
		return false, err
	}
	if !ok {
		return false, nil
	}

	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("storage: inspect artifact file: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		// A symlink where the archive should be is never trusted. Removing the
		// link itself (not its target) is safe because the parent is a real
		// directory inside the artifact root.
		if cleanup {
			_ = os.Remove(path)
		}
		return false, nil
	}
	if !info.Mode().IsRegular() {
		return false, nil
	}
	if info.Size() != record.SizeBytes {
		if cleanup {
			_ = os.Remove(path)
		}
		return false, nil
	}

	sum, err := hashFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("storage: hash artifact file: %w", err)
	}
	if sum != record.SHA256 {
		if cleanup {
			_ = os.Remove(path)
		}
		return false, nil
	}
	return true, nil
}

// removeArtifactFileLocked deletes one artifact file when it is safe to do so:
// the parent chain must be real directories below the artifact root and the
// final entry must not be a directory. Errors are ignored because Recover
// removes leftovers.
func (s *CoreStore) removeArtifactFileLocked(path string) {
	ok, err := s.parentChainIsRealDir(path)
	if err != nil || !ok {
		return
	}
	info, err := os.Lstat(path)
	if err != nil || info.IsDir() {
		return
	}
	_ = os.Remove(path)
}

func (s *CoreStore) queryArtifacts(ctx context.Context, query string) ([]core.Artifact, error) {
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("storage: list artifact records: %w", err)
	}
	defer rows.Close()

	artifacts := make([]core.Artifact, 0)
	for rows.Next() {
		artifact, err := scanArtifact(rows)
		if err != nil {
			return nil, fmt.Errorf("storage: decode artifact record: %w", err)
		}
		artifacts = append(artifacts, artifact)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: list artifact records: %w", err)
	}
	return artifacts, nil
}

func (s *CoreStore) getArtifactRow(ctx context.Context, version, osName, arch string) (core.Artifact, bool, error) {
	row := s.db.QueryRowContext(ctx,
		selectArtifactSQL+` WHERE version = ? AND os = ? AND arch = ?`,
		version, osName, arch)
	artifact, err := scanArtifact(row)
	if errors.Is(err, sql.ErrNoRows) {
		return core.Artifact{}, false, nil
	}
	if err != nil {
		return core.Artifact{}, false, fmt.Errorf("storage: get artifact record: %w", err)
	}
	return artifact, true, nil
}

func (s *CoreStore) deleteArtifactRowLocked(ctx context.Context, record core.Artifact) error {
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM core_artifacts WHERE version = ? AND os = ? AND arch = ?`,
		record.Version, record.OS, record.Arch,
	); err != nil {
		return fmt.Errorf("storage: delete artifact record %s/%s/%s: %w",
			record.Version, record.OS, record.Arch, err)
	}
	return nil
}

// GetArtifact returns the stored artifact for version and arch only when its
// file still exists as a regular file, has the recorded size and its streamed
// SHA-256 still matches. Missing, corrupt or mismatching files are never
// reported as valid; their DB row is removed and the corrupt file is cleaned
// up. Only the requested (version, os, arch) is touched.
func (s *CoreStore) GetArtifact(ctx context.Context, version, arch string) (core.Artifact, bool, error) {
	if err := validateVersion(version); err != nil {
		return core.Artifact{}, false, err
	}
	if err := validateArch(arch); err != nil {
		return core.Artifact{}, false, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	record, found, err := s.getArtifactRow(ctx, version, core.TargetOS, arch)
	if err != nil || !found {
		return core.Artifact{}, false, err
	}
	valid, err := s.verifyArtifactFileLocked(record, true)
	if err != nil {
		return core.Artifact{}, false, fmt.Errorf("storage: verify artifact %s/%s: %w", version, arch, err)
	}
	if !valid {
		if err := s.deleteArtifactRowLocked(ctx, record); err != nil {
			return core.Artifact{}, false, err
		}
		return core.Artifact{}, false, nil
	}
	return record, true, nil
}

// VerifiedArtifactPath verifies the recorded size and SHA-256 of the archive
// for version/arch and returns its private path plus metadata. The path is only
// for internal runtime preparation and is never returned by the public API.
func (s *CoreStore) VerifiedArtifactPath(ctx context.Context, version, arch string) (string, core.Artifact, error) {
	if err := validateVersion(version); err != nil {
		return "", core.Artifact{}, err
	}
	if err := validateArch(arch); err != nil {
		return "", core.Artifact{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	record, found, err := s.getArtifactRow(ctx, version, core.TargetOS, arch)
	if err != nil {
		return "", core.Artifact{}, err
	}
	if !found {
		return "", core.Artifact{}, fmt.Errorf("storage: verified artifact %s/%s is not available", version, arch)
	}
	valid, err := s.verifyArtifactFileLocked(record, true)
	if err != nil {
		return "", core.Artifact{}, fmt.Errorf("storage: verify artifact %s/%s: %w", version, arch, err)
	}
	if !valid {
		if err := s.deleteArtifactRowLocked(ctx, record); err != nil {
			return "", core.Artifact{}, err
		}
		return "", core.Artifact{}, fmt.Errorf("storage: verified artifact %s/%s is not valid", version, arch)
	}
	path, err := s.artifactFilePath(record)
	if err != nil {
		return "", core.Artifact{}, fmt.Errorf("storage: artifact path: %w", err)
	}
	return path, record, nil
}

// ListArtifacts returns only artifacts whose files are still valid, newest
// downloaded first. Invalid records are removed while listing.
func (s *CoreStore) ListArtifacts(ctx context.Context) ([]core.Artifact, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	records, err := s.queryArtifacts(ctx,
		selectArtifactSQL+` ORDER BY downloaded_at DESC, version DESC, os DESC, arch DESC`)
	if err != nil {
		return nil, err
	}

	artifacts := make([]core.Artifact, 0, len(records))
	for _, record := range records {
		valid, err := s.verifyArtifactFileLocked(record, true)
		if err != nil {
			return nil, fmt.Errorf("storage: verify artifact %s/%s/%s: %w",
				record.Version, record.OS, record.Arch, err)
		}
		if !valid {
			if err := s.deleteArtifactRowLocked(ctx, record); err != nil {
				return nil, err
			}
			continue
		}
		artifacts = append(artifacts, record)
	}
	return artifacts, nil
}

// PrepareStaging validates the target, checks free space and creates a unique
// empty staging file on the staging filesystem. The file is created with
// O_EXCL and mode 0600 inside <data-dir>/cores/.staging (mode 0700). The
// staging directory is a sibling of the artifact directory, so CommitArtifact
// can move the file into place with an atomic rename on the same filesystem.
//
// Free space is checked as expectedBytes + max(4 MiB, ceil(expectedBytes*5%)),
// see requiredFreeBytes; an insufficient amount returns an error wrapping
// core.ErrDiskFull.
func (s *CoreStore) PrepareStaging(ctx context.Context, version, arch, assetName string, expectedBytes int64) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := validateVersion(version); err != nil {
		return "", err
	}
	if err := validateArch(arch); err != nil {
		return "", err
	}
	if err := validateAssetName(assetName); err != nil {
		return "", fmt.Errorf("storage: staging asset: %w", err)
	}
	if expectedBytes <= 0 {
		return "", fmt.Errorf("storage: expected size %d must be positive", expectedBytes)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if err := ensurePrivateDir(s.coresDir); err != nil {
		return "", err
	}
	if err := ensurePrivateDir(s.stagingDir); err != nil {
		return "", err
	}
	if err := s.checkFreeSpaceLocked(expectedBytes); err != nil {
		return "", err
	}

	file, err := os.CreateTemp(s.stagingDir, stagingFilePrefix+"*"+stagingFileSuffix)
	if err != nil {
		return "", fmt.Errorf("storage: create staging file: %w", err)
	}
	path := file.Name()
	if err := file.Close(); err != nil {
		_ = os.Remove(path)
		return "", fmt.Errorf("storage: close staging file: %w", err)
	}
	if err := os.Chmod(path, privateFileMode); err != nil {
		_ = os.Remove(path)
		return "", fmt.Errorf("storage: set staging file permissions: %w", err)
	}
	return path, nil
}

// CommitArtifact atomically moves a verified staging file to its final path
// and records it in the database.
//
// The staging path must be a direct child of this module's staging directory
// and a regular file (symlinks are rejected). The target is
// <data-dir>/cores/artifacts/<version>/<os>/<arch>/<assetName>. An artifact
// that is already recorded and valid for the same (version, os, arch) is never
// overwritten: the commit fails and both the old file and record are kept.
// Damaged or unregistered files at the target path are replaced safely.
//
// The file is renamed before the DB row is written; if the DB transaction
// fails, the newly moved file is removed and the error is returned so old
// versions are unaffected. After a successful commit the oldest artifacts
// beyond maxArtifactCount are dropped. Pruning shares the record transaction;
// their files are removed afterwards, best effort (Recover removes leftovers).
func (s *CoreStore) CommitArtifact(ctx context.Context, stagingPath string, artifact core.Artifact) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validateArtifact(artifact); err != nil {
		return err
	}
	stagingAbs, err := s.resolveStagingPath(stagingPath)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if err := ensurePrivateDir(s.coresDir); err != nil {
		return fmt.Errorf("storage: cores directory: %w", err)
	}
	stagingExists, err := checkRealDir(s.stagingDir)
	if err != nil {
		return fmt.Errorf("storage: staging directory: %w", err)
	}
	if !stagingExists {
		return fmt.Errorf("storage: staging directory %q does not exist", s.stagingDir)
	}

	stagingInfo, err := os.Lstat(stagingAbs)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("storage: staging file %q does not exist", stagingAbs)
	}
	if err != nil {
		return fmt.Errorf("storage: inspect staging file: %w", err)
	}
	if stagingInfo.Mode()&os.ModeSymlink != 0 || !stagingInfo.Mode().IsRegular() {
		return fmt.Errorf("storage: staging path %q is not a regular file", stagingAbs)
	}
	if stagingInfo.Size() != artifact.SizeBytes {
		return fmt.Errorf("storage: staging file is %d bytes, artifact expects %d",
			stagingInfo.Size(), artifact.SizeBytes)
	}

	target, err := s.artifactPath(artifact.Version, artifact.OS, artifact.Arch, artifact.AssetName)
	if err != nil {
		return err
	}

	existing, found, err := s.getArtifactRow(ctx, artifact.Version, artifact.OS, artifact.Arch)
	if err != nil {
		return err
	}
	var oldPath string
	if found {
		valid, err := s.verifyArtifactFileLocked(existing, false)
		if err != nil {
			return fmt.Errorf("storage: verify existing artifact: %w", err)
		}
		if valid {
			return fmt.Errorf("storage: artifact for version %s architecture %s already exists and is valid",
				artifact.Version, artifact.Arch)
		}
		if path, err := s.artifactFilePath(existing); err == nil {
			oldPath = path
		}
	}

	if _, err := s.ensureArtifactDirLocked(artifact.Version, artifact.OS, artifact.Arch); err != nil {
		return err
	}

	targetInfo, err := os.Lstat(target)
	switch {
	case err == nil:
		if !targetInfo.Mode().IsRegular() {
			return fmt.Errorf("storage: artifact path %q is not a regular file", target)
		}
		// The file at target is either the file of an invalid record or an
		// unregistered orphan from an interrupted commit; both can be replaced.
		if err := os.Remove(target); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("storage: remove stale artifact file: %w", err)
		}
	case errors.Is(err, fs.ErrNotExist):
	default:
		return fmt.Errorf("storage: inspect artifact path: %w", err)
	}

	if err := os.Rename(stagingAbs, target); err != nil {
		return fmt.Errorf("storage: move artifact into place: %w", err)
	}
	// Keep the final archive private even if the staging file's mode was
	// widened by something else before the commit.
	if err := os.Chmod(target, privateFileMode); err != nil {
		_ = os.Remove(target)
		return fmt.Errorf("storage: set artifact file permissions: %w", err)
	}
	// Make the rename durable where the platform supports it. This is best
	// effort: the rename is already atomic and Windows has no directory fsync.
	_ = syncDir(filepath.Dir(target))

	prunePaths, err := s.persistArtifactAndPrune(ctx, artifact)
	if err != nil {
		// The file was moved but the record was not committed. Remove the new
		// file so the failure does not leave an untracked install; the old
		// record (if any) is unchanged because the transaction rolled back.
		_ = os.Remove(target)
		return err
	}
	if oldPath != "" && oldPath != target {
		s.removeArtifactFileLocked(oldPath)
	}
	for _, path := range prunePaths {
		s.removeArtifactFileLocked(path)
	}
	return nil
}

// ensureArtifactDirLocked makes sure the version/os/arch directory exists as
// real private directories below the artifact root.
func (s *CoreStore) ensureArtifactDirLocked(version, osName, arch string) (string, error) {
	if err := ensurePrivateDir(s.coresDir); err != nil {
		return "", err
	}
	if err := ensurePrivateDir(s.artifactsDir); err != nil {
		return "", err
	}
	current := s.artifactsDir
	for _, component := range []string{version, osName, arch} {
		current = filepath.Join(current, component)
		if err := ensurePrivateDir(current); err != nil {
			return "", err
		}
	}
	return current, nil
}

type retentionRow struct {
	version   string
	osName    string
	arch      string
	assetName string
}

// persistArtifactAndPrune upserts the artifact record and enforces the
// retention limit inside a single transaction. It returns the paths of files
// whose rows were removed; the caller deletes them after the transaction
// commits. Any error rolls the transaction back, leaving old rows untouched.
func (s *CoreStore) persistArtifactAndPrune(ctx context.Context, artifact core.Artifact) ([]string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("storage: begin artifact transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback() // No-op after a successful Commit.
	}()

	if _, err := tx.ExecContext(ctx, upsertArtifactSQL,
		artifact.Version, artifact.OS, artifact.Arch, artifact.AssetName,
		artifact.SizeBytes, artifact.SHA256, formatTimestamp(artifact.DownloadedAt),
	); err != nil {
		return nil, fmt.Errorf("storage: save artifact record: %w", err)
	}

	rows, err := tx.QueryContext(ctx, `SELECT version, os, arch, asset_name FROM core_artifacts
		ORDER BY downloaded_at DESC, version DESC, os DESC, arch DESC`)
	if err != nil {
		return nil, fmt.Errorf("storage: list artifacts for retention: %w", err)
	}
	existing := make([]retentionRow, 0, maxArtifactCount+1)
	for rows.Next() {
		var row retentionRow
		if err := rows.Scan(&row.version, &row.osName, &row.arch, &row.assetName); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("storage: scan artifact for retention: %w", err)
		}
		existing = append(existing, row)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, fmt.Errorf("storage: list artifacts for retention: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("storage: close artifact list: %w", err)
	}

	// The artifact that was just committed is always kept, even if the caller
	// supplied an old DownloadedAt timestamp. At most maxArtifactCount-1 of the
	// other (newest) records are kept, so the total never exceeds
	// maxArtifactCount. The rows are already ordered newest first.
	prunePaths := make([]string, 0)
	keptOthers := 0
	for _, row := range existing {
		isCommitted := row.version == artifact.Version && row.osName == artifact.OS && row.arch == artifact.Arch
		if isCommitted {
			continue
		}
		if keptOthers < maxArtifactCount-1 {
			keptOthers++
			continue
		}
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM core_artifacts WHERE version = ? AND os = ? AND arch = ?`,
			row.version, row.osName, row.arch,
		); err != nil {
			return nil, fmt.Errorf("storage: prune artifact record %s/%s/%s: %w",
				row.version, row.osName, row.arch, err)
		}
		if path, err := s.artifactPath(row.version, row.osName, row.arch, row.assetName); err == nil {
			prunePaths = append(prunePaths, path)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("storage: commit artifact transaction: %w", err)
	}
	return prunePaths, nil
}

// DiscardStaging removes a staging file owned by this module. The path must be
// a direct child of the staging directory with a name in the exact format
// PrepareStaging generates (core-<decimal digits>.tmp); any other path or name
// is rejected before the filesystem is inspected, so this method can never
// delete files outside the staging directory or user files kept inside it. A
// missing file is treated as success, and the staging directory itself is never
// removed.
func (s *CoreStore) DiscardStaging(stagingPath string) error {
	abs, err := s.resolveStagingPath(stagingPath)
	if err != nil {
		return err
	}
	if !isOwnedStagingFileName(filepath.Base(abs)) {
		return fmt.Errorf("storage: %q is not a staging file created by this module", abs)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	coresExists, err := checkRealDir(s.coresDir)
	if err != nil {
		return fmt.Errorf("storage: cores directory: %w", err)
	}
	if !coresExists {
		return nil
	}
	exists, err := checkRealDir(s.stagingDir)
	if err != nil {
		return fmt.Errorf("storage: staging directory: %w", err)
	}
	if !exists {
		return nil
	}

	info, err := os.Lstat(abs)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("storage: inspect staging file: %w", err)
	}
	if info.IsDir() {
		return fmt.Errorf("storage: staging path %q is a directory", abs)
	}
	if err := os.Remove(abs); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("storage: remove staging file: %w", err)
	}
	return nil
}

// artifactKey identifies one (version, os, arch) artifact record.
func artifactKey(version, osName, arch string) string {
	return version + "\x00" + osName + "\x00" + arch
}

func artifactRecordKey(record core.Artifact) (string, bool) {
	if validateVersion(record.Version) != nil || validateOS(record.OS) != nil || validateArch(record.Arch) != nil {
		return "", false
	}
	return artifactKey(record.Version, record.OS, record.Arch), true
}

// cleanStagingLocked removes leftover staging files directly inside the
// staging directory. Only regular files whose name exactly matches the format
// produced by PrepareStaging are removed; symlinks, directories, special files
// and any other name are kept because their ownership cannot be confirmed.
// The staging directory itself is never removed.
func (s *CoreStore) cleanStagingLocked() error {
	coresExists, err := checkRealDir(s.coresDir)
	if err != nil {
		return fmt.Errorf("storage: cores directory: %w", err)
	}
	if !coresExists {
		return nil
	}
	exists, err := checkRealDir(s.stagingDir)
	if err != nil {
		return fmt.Errorf("storage: staging directory: %w", err)
	}
	if !exists {
		return nil
	}
	entries, err := os.ReadDir(s.stagingDir)
	if err != nil {
		return fmt.Errorf("storage: read staging directory: %w", err)
	}
	var errs []error
	for _, entry := range entries {
		name := entry.Name()
		if !isOwnedStagingFileName(name) {
			continue
		}
		path := filepath.Join(s.stagingDir, name)
		info, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("storage: inspect stale staging file: %w", err))
			continue
		}
		// Never follow or remove a symlink; only a plain regular file with an
		// owned name is a leftover download.
		if !info.Mode().IsRegular() {
			continue
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, fmt.Errorf("storage: remove stale staging file: %w", err))
		}
	}
	return errors.Join(errs...)
}

func isRealDirEntry(entry fs.DirEntry) bool {
	return entry.IsDir() && entry.Type()&os.ModeSymlink == 0
}

// cleanOrphanArtifactsLocked removes files below managed artifact
// version/os/arch directories that have no matching DB record and whose
// ownership can be proven by the strict naming rule: the layout must be
// <artifactsDir>/<valid version>/linux/<amd64|arm64> and the name must be the
// exact Resolver-supported asset name for that version and architecture, and
// the content must be a complete gzip stream (an interrupted commit residue).
// Still-valid registered assets are protected even when their recorded name is
// not a Resolver-supported name. Symlinked directories, unknown directories,
// directories and symlinks at the file position, special files, non-gzip
// content and all files with other names or in other layouts are left alone.
func (s *CoreStore) cleanOrphanArtifactsLocked(registered map[string]string) error {
	coresExists, err := checkRealDir(s.coresDir)
	if err != nil {
		return fmt.Errorf("storage: cores directory: %w", err)
	}
	if !coresExists {
		return nil
	}
	exists, err := checkRealDir(s.artifactsDir)
	if err != nil {
		return fmt.Errorf("storage: artifact directory: %w", err)
	}
	if !exists {
		return nil
	}

	versionEntries, err := os.ReadDir(s.artifactsDir)
	if err != nil {
		return fmt.Errorf("storage: read artifact directory: %w", err)
	}

	var errs []error
	for _, versionEntry := range versionEntries {
		if !isRealDirEntry(versionEntry) {
			continue
		}
		version := versionEntry.Name()
		if validateVersion(version) != nil {
			continue
		}
		versionDir := filepath.Join(s.artifactsDir, version)

		osEntries, err := os.ReadDir(versionDir)
		if err != nil {
			errs = append(errs, fmt.Errorf("storage: read artifact version directory: %w", err))
			continue
		}
		for _, osEntry := range osEntries {
			if !isRealDirEntry(osEntry) || osEntry.Name() != core.TargetOS {
				continue
			}
			osDir := filepath.Join(versionDir, core.TargetOS)

			archEntries, err := os.ReadDir(osDir)
			if err != nil {
				errs = append(errs, fmt.Errorf("storage: read artifact os directory: %w", err))
				continue
			}
			for _, archEntry := range archEntries {
				if !isRealDirEntry(archEntry) || !core.IsSupportedArch(archEntry.Name()) {
					continue
				}
				arch := archEntry.Name()
				archDir := filepath.Join(osDir, arch)

				fileEntries, err := os.ReadDir(archDir)
				if err != nil {
					errs = append(errs, fmt.Errorf("storage: read artifact architecture directory: %w", err))
					continue
				}
				expected, hasRegistered := registered[artifactKey(version, core.TargetOS, arch)]
				for _, fileEntry := range fileEntries {
					name := fileEntry.Name()
					if hasRegistered && name == expected {
						continue
					}
					if !isOwnedArtifactName(version, arch, name) {
						continue
					}
					path := filepath.Join(archDir, name)
					info, err := os.Lstat(path)
					if errors.Is(err, fs.ErrNotExist) {
						continue
					}
					if err != nil {
						errs = append(errs, fmt.Errorf("storage: inspect orphan artifact file: %w", err))
						continue
					}
					if !info.Mode().IsRegular() {
						continue
					}
					// Re-check that the parent chain is still real directories
					// below the artifact root before removing anything.
					ok, err := s.parentChainIsRealDir(path)
					if err != nil {
						errs = append(errs, fmt.Errorf("storage: inspect orphan artifact directory: %w", err))
						continue
					}
					if !ok {
						continue
					}
					if !isCompleteGzipFile(path) {
						continue
					}
					if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
						errs = append(errs, fmt.Errorf("storage: remove orphan artifact file: %w", err))
					}
				}
			}
		}
	}
	return errors.Join(errs...)
}

// Recover is called once at startup, before tasks resume. It is idempotent and
// safe to call repeatedly:
//
//   - leftover staging files in the exact format written by PrepareStaging are
//     removed; any other entry in the staging directory is kept;
//   - every stored artifact record is checked against its file (existence,
//     size and streamed SHA-256); records whose file is missing or invalid are
//     deleted, and corrupt files are removed;
//   - unregistered files in the strict managed layout whose name is the exact
//     Resolver-supported asset name for that version and architecture and
//     whose content is a complete gzip stream are removed (e.g. a crash between
//     rename and DB commit); every other file is kept.
//
// Valid artifacts and all other tables are never modified.
func (s *CoreStore) Recover(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	var errs []error
	if err := s.cleanStagingLocked(); err != nil {
		errs = append(errs, err)
	}

	records, err := s.queryArtifacts(ctx, selectArtifactSQL)
	if err != nil {
		errs = append(errs, err)
		return errors.Join(errs...)
	}

	registered := make(map[string]string, len(records))
	for _, record := range records {
		valid, err := s.verifyArtifactFileLocked(record, true)
		if err != nil {
			errs = append(errs, fmt.Errorf("storage: verify artifact %s/%s/%s: %w",
				record.Version, record.OS, record.Arch, err))
			// Keep the file protected from orphan cleanup when its validity
			// could not be determined.
			if key, ok := artifactRecordKey(record); ok {
				registered[key] = record.AssetName
			}
			continue
		}
		if !valid {
			if err := s.deleteArtifactRowLocked(ctx, record); err != nil {
				errs = append(errs, err)
			}
			continue
		}
		if key, ok := artifactRecordKey(record); ok {
			registered[key] = record.AssetName
		}
	}

	if err := s.cleanOrphanArtifactsLocked(registered); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}
