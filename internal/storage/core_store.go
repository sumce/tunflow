package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/sumce/tunflow/internal/core"
)

const (
	// coresDirName is the directory below the Controller data directory that
	// holds every file owned by this module.
	coresDirName = "cores"
	// artifactsDirName holds verified compressed release archives.
	artifactsDirName = "artifacts"
	// stagingDirName holds partially downloaded archives. It is a sibling of
	// the artifact directory below <data-dir>/cores so that CommitArtifact can
	// rename a staging file into place with an atomic same-filesystem rename.
	stagingDirName = ".staging"

	// Staging files are created as <data-dir>/cores/.staging/core-<random>.tmp.
	stagingFilePrefix = "core-"
	stagingFileSuffix = ".tmp"

	// privateDirMode and privateFileMode are the permissions of directories and
	// files owned by this module.
	privateDirMode  = 0o700
	privateFileMode = 0o600

	// stagingMarginMinBytes is the minimum free-space headroom required in
	// addition to the expected archive size.
	stagingMarginMinBytes = 4 << 20 // 4 MiB
	// stagingMarginDivisor makes the percentage margin 5%: the margin is
	// ceil(expectedBytes / stagingMarginDivisor), rounded up to a whole byte.
	stagingMarginDivisor = 20
)

// CoreStore implements core.CoreStore on top of the shared SQLite database.
//
// Files live below the Controller data directory:
//
//	<data-dir>/cores/.staging/core-<random>.tmp                   staging files
//	<data-dir>/cores/artifacts/<version>/<os>/<arch>/<assetName>  verified archives
//
// Directories are created with mode 0700 and files with mode 0600. The exact
// artifact path is an implementation detail and is not exposed to API clients.
type CoreStore struct {
	db *sql.DB

	dataDir      string
	coresDir     string
	stagingDir   string
	artifactsDir string

	// mu serialises every operation that creates, moves or deletes files, as
	// well as the artifact DB sequences that depend on those files. Task
	// methods rely on SQLite transactions and do not take mu.
	mu sync.Mutex

	// freeSpace probes free bytes on the filesystem of a directory. It is a
	// field so tests can replace it after construction.
	freeSpace freeSpaceFunc
}

var _ core.CoreStore = (*CoreStore)(nil)

// NewCoreStore creates the core file layout below dataDir and returns a store
// that persists core download tasks and artifacts in store's SQLite database.
// Pending schema migrations are applied before the first use.
//
// dataDir is the Controller's -data-dir argument; all files created by this
// module live below <dataDir>/cores. Callers that use a dataDir containing
// relative segments are still safe because the path is made absolute here; the
// version, architecture and asset name components are validated separately on
// every file operation.
func NewCoreStore(store *Store, dataDir string) (*CoreStore, error) {
	if store == nil || store.db == nil {
		return nil, errors.New("storage: core store requires an open store")
	}
	if strings.TrimSpace(dataDir) == "" {
		return nil, errors.New("storage: data directory must not be empty")
	}
	if err := store.Migrate(context.Background()); err != nil {
		return nil, err
	}

	absDataDir, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, fmt.Errorf("storage: resolve data directory: %w", err)
	}
	absDataDir = filepath.Clean(absDataDir)

	coresDir := filepath.Join(absDataDir, coresDirName)
	artifactsDir := filepath.Join(coresDir, artifactsDirName)
	stagingDir := filepath.Join(coresDir, stagingDirName)

	for _, dir := range []string{coresDir, artifactsDir, stagingDir} {
		if err := ensurePrivateDir(dir); err != nil {
			return nil, err
		}
	}

	return &CoreStore{
		db:           store.db,
		dataDir:      absDataDir,
		coresDir:     coresDir,
		stagingDir:   stagingDir,
		artifactsDir: artifactsDir,
		freeSpace:    platformFreeSpace,
	}, nil
}

// ensurePrivateDir creates path when needed and makes sure it is a real
// directory (not a symbolic link) with private permissions.
func ensurePrivateDir(path string) error {
	if err := os.MkdirAll(path, privateDirMode); err != nil {
		return fmt.Errorf("storage: create directory %q: %w", path, err)
	}
	exists, err := checkRealDir(path)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("storage: directory %q was not created", path)
	}
	if err := os.Chmod(path, privateDirMode); err != nil {
		return fmt.Errorf("storage: set permissions on directory %q: %w", path, err)
	}
	return nil
}

// checkRealDir reports whether path exists and, when it does, whether it is a
// real directory (never a symbolic link).
func checkRealDir(path string) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("storage: inspect %q: %w", path, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return false, fmt.Errorf("storage: %q is a symbolic link", path)
	}
	if !info.IsDir() {
		return false, fmt.Errorf("storage: %q is not a directory", path)
	}
	return true, nil
}

var (
	sha256HexPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
	// assetNamePattern allows the characters used by official release asset
	// names (letters, digits, '.', '_', '-' and '+'). Path separators, volume
	// names, whitespace and control characters are never accepted.
	assetNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)
)

func validateVersion(version string) error {
	if !core.IsValidVersion(version) {
		return fmt.Errorf("storage: version %q is not a stable vMAJOR.MINOR.PATCH version", version)
	}
	return nil
}

func validateArch(arch string) error {
	if !core.IsSupportedArch(arch) {
		return fmt.Errorf("storage: unsupported architecture %q", arch)
	}
	return nil
}

func validateOS(osName string) error {
	if osName != core.TargetOS {
		return fmt.Errorf("storage: unsupported operating system %q", osName)
	}
	return nil
}

// validateAssetName rejects empty names, traversal sequences, separators and
// anything that is not a plain file name.
func validateAssetName(name string) error {
	if name == "" {
		return errors.New("asset name must not be empty")
	}
	if len(name) > 255 {
		return errors.New("asset name is too long")
	}
	if strings.Contains(name, "..") {
		return fmt.Errorf("asset name %q must not contain \"..\"", name)
	}
	if strings.HasSuffix(name, ".") {
		return fmt.Errorf("asset name %q must not end with a dot", name)
	}
	if !assetNamePattern.MatchString(name) {
		return fmt.Errorf("asset name %q contains unsupported characters", name)
	}
	return nil
}

// validateArtifact checks every field that is used to derive a path or a DB
// row. The file contents are verified separately.
func validateArtifact(artifact core.Artifact) error {
	if err := validateVersion(artifact.Version); err != nil {
		return err
	}
	if err := validateOS(artifact.OS); err != nil {
		return err
	}
	if err := validateArch(artifact.Arch); err != nil {
		return err
	}
	if err := validateAssetName(artifact.AssetName); err != nil {
		return fmt.Errorf("storage: artifact asset: %w", err)
	}
	if artifact.SizeBytes <= 0 {
		return fmt.Errorf("storage: artifact size %d must be positive", artifact.SizeBytes)
	}
	if !sha256HexPattern.MatchString(artifact.SHA256) {
		return errors.New("storage: artifact sha256 must be 64 lowercase hex characters")
	}
	if artifact.DownloadedAt.IsZero() {
		return errors.New("storage: artifact downloaded_at must not be zero")
	}
	return nil
}

// joinWithin joins validated components below root and verifies that the
// result stays inside root. Components are expected to have been validated
// already; the checks here are a second line of defence.
func joinWithin(root string, components ...string) (string, error) {
	parts := make([]string, 0, len(components)+1)
	parts = append(parts, root)
	for _, component := range components {
		if component == "" || component == "." || component == ".." ||
			strings.ContainsAny(component, `/\`) ||
			filepath.IsAbs(component) || filepath.VolumeName(component) != "" {
			return "", fmt.Errorf("storage: unsafe path component %q", component)
		}
		parts = append(parts, component)
	}
	joined := filepath.Join(parts...)
	rel, err := filepath.Rel(root, joined)
	if err != nil || rel == "." || rel == ".." ||
		strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("storage: path %q escapes managed directory %q", joined, root)
	}
	return joined, nil
}

// artifactPath derives the final file path for an artifact. All path
// components are validated so a malformed version, OS, architecture or asset
// name can never escape the artifact directory.
func (s *CoreStore) artifactPath(version, osName, arch, assetName string) (string, error) {
	if err := validateVersion(version); err != nil {
		return "", err
	}
	if err := validateOS(osName); err != nil {
		return "", err
	}
	if err := validateArch(arch); err != nil {
		return "", err
	}
	if err := validateAssetName(assetName); err != nil {
		return "", fmt.Errorf("storage: artifact asset: %w", err)
	}
	return joinWithin(s.artifactsDir, version, osName, arch, assetName)
}

func (s *CoreStore) artifactFilePath(artifact core.Artifact) (string, error) {
	return s.artifactPath(artifact.Version, artifact.OS, artifact.Arch, artifact.AssetName)
}

// resolveStagingPath validates that path is a direct child of the staging
// directory. It is purely lexical (filepath.Clean / filepath.Abs); callers
// additionally check that the staging directory is not a symbolic link before
// touching the filesystem.
func (s *CoreStore) resolveStagingPath(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("storage: staging path must not be empty")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("storage: resolve staging path: %w", err)
	}
	abs = filepath.Clean(abs)
	rel, err := filepath.Rel(s.stagingDir, abs)
	if err != nil {
		return "", fmt.Errorf("storage: invalid staging path: %w", err)
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", errors.New("storage: staging path is outside the core staging directory")
	}
	if strings.ContainsRune(rel, filepath.Separator) {
		return "", errors.New("storage: staging path must be a direct child of the core staging directory")
	}
	return abs, nil
}

// parentChainIsRealDir verifies that the artifact root and every existing
// directory between the root and path's parent are real directories, never
// symbolic links. It does not follow symlinks.
func (s *CoreStore) parentChainIsRealDir(path string) (bool, error) {
	rel, err := filepath.Rel(s.artifactsDir, path)
	if err != nil || rel == "." || rel == ".." ||
		strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false, nil
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) == 0 {
		return false, nil
	}

	// The cores directory is an ancestor of both the staging directory and the
	// artifact root. Refuse to trust it if it was replaced by a symbolic link.
	coresExists, err := checkRealDir(s.coresDir)
	if err != nil {
		return false, err
	}
	if !coresExists {
		return false, nil
	}
	rootExists, err := checkRealDir(s.artifactsDir)
	if err != nil {
		return false, err
	}
	if !rootExists {
		return false, nil
	}
	current := s.artifactsDir
	for _, part := range parts[:len(parts)-1] {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("storage: inspect %q: %w", current, err)
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return false, nil
		}
	}
	return true, nil
}

// hashFile computes the lowercase SHA-256 of path with a small fixed buffer;
// the archive is never loaded into memory as a whole.
func hashFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("storage: %q is not a regular file", path)
	}

	digest := sha256.New()
	buffer := make([]byte, 32*1024)
	if _, err := io.CopyBuffer(digest, file, buffer); err != nil {
		return "", err
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

func formatTimestamp(t time.Time) string {
	return t.UTC().Format(timestampLayout)
}

func parseTimestamp(raw string) (time.Time, error) {
	parsed, err := time.Parse(timestampLayout, raw)
	if err != nil {
		return time.Time{}, fmt.Errorf("storage: parse timestamp %q: %w", raw, err)
	}
	return parsed.UTC(), nil
}
