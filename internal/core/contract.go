package core

import (
	"context"
	"errors"
	"time"
)

// TaskState is the lifecycle state of a core archive download task.
type TaskState string

const (
	TaskResolving   TaskState = "resolving"
	TaskDownloading TaskState = "downloading"
	TaskVerifying   TaskState = "verifying"
	TaskSucceeded   TaskState = "succeeded"
	TaskFailed      TaskState = "failed"
	TaskCanceled    TaskState = "canceled"
)

// Active reports whether the task is still being worked on.
func (s TaskState) Active() bool {
	return s == TaskResolving || s == TaskDownloading || s == TaskVerifying
}

// Terminal reports whether the task has reached a final state.
func (s TaskState) Terminal() bool {
	return s == TaskSucceeded || s == TaskFailed || s == TaskCanceled
}

// Stable task error codes. A failed task always exposes one of these codes in
// DownloadTask.ErrorCode; a succeeded or canceled task has no error code.
const (
	TaskErrorInterrupted          = "interrupted"
	TaskErrorInternal             = "internal_error"
	TaskErrorReleaseNotFound      = "release_not_found"
	TaskErrorAssetNotFound        = "asset_not_found"
	TaskErrorRateLimited          = "rate_limited"
	TaskErrorUpstreamTimeout      = "upstream_timeout"
	TaskErrorUpstreamError        = "upstream_error"
	TaskErrorInvalidMetadata      = "invalid_metadata"
	TaskErrorArchiveTooLarge      = "archive_too_large"
	TaskErrorDownloadFailed       = "download_failed"
	TaskErrorSizeMismatch         = "size_mismatch"
	TaskErrorChecksumMismatch     = "checksum_mismatch"
	TaskErrorInvalidGzip          = "invalid_gzip"
	TaskErrorDecompressedTooLarge = "decompressed_too_large"
	TaskErrorDiskFull             = "disk_full"
	TaskErrorStorageError         = "storage_error"
)

// DownloadTask is the observable state of one core archive download. Progress
// counters are held in memory by the manager; only state changes are persisted.
type DownloadTask struct {
	ID              string
	Version         string
	OS              string
	Arch            string
	AssetName       string
	State           TaskState
	BytesDownloaded int64
	BytesTotal      *int64
	ErrorCode       string
	CreatedAt       time.Time
	UpdatedAt       time.Time
	CompletedAt     *time.Time
}

// Artifact describes one verified, locally stored compressed release archive.
// File paths are internal to the storage implementation and are never exposed.
type Artifact struct {
	Version      string
	OS           string
	Arch         string
	AssetName    string
	SizeBytes    int64
	SHA256       string
	DownloadedAt time.Time
}

// StartDownloadRequest asks the manager to ensure the given stable release
// asset is downloaded and verified locally.
type StartDownloadRequest struct {
	Arch    string
	Version string
}

// Validate reports whether the request is well formed.
func (r StartDownloadRequest) Validate() error {
	if !IsSupportedArch(r.Arch) {
		return ErrInvalidRequest
	}
	if !IsValidVersion(r.Version) {
		return ErrInvalidRequest
	}
	return nil
}

// DownloadList is the state needed to restore the core download UI after a
// page refresh: at most one active task and a bounded list of recent tasks.
type DownloadList struct {
	Active *DownloadTask
	Recent []DownloadTask
}

// CoreDownloads is the API-facing download service. *DownloadManager
// implements it; tests may substitute a fake.
type CoreDownloads interface {
	// Start creates a new task, or reuses the matching active task or an
	// already verified local archive. created is true only when a new task
	// was created.
	Start(ctx context.Context, req StartDownloadRequest) (task DownloadTask, created bool, err error)
	// Get returns a task by ID; ok is false when it does not exist.
	Get(ctx context.Context, id string) (task DownloadTask, ok bool, err error)
	// List returns the active task (if any) and recent tasks.
	List(ctx context.Context) (DownloadList, error)
	// Cancel cancels an active task and waits until it reaches a terminal
	// state. Terminal tasks are returned unchanged, which makes cancellation
	// idempotent. ok is false when the task does not exist.
	Cancel(ctx context.Context, id string) (task DownloadTask, ok bool, err error)
	// ListArtifacts returns verified local archives, newest first.
	ListArtifacts(ctx context.Context) ([]Artifact, error)
}

// Downloader downloads one release archive to destPath and verifies it.
//
// Download enforces the release size and SHA-256 and calls onProgress with the
// number of archive bytes written so far. VerifyGzip streams the archive to
// validate gzip integrity (CRC and length) without retaining decompressed data
// and rejects data larger than maxDecompressedBytes.
type Downloader interface {
	Download(ctx context.Context, release Release, destPath string, onProgress func(downloaded int64)) error
	VerifyGzip(ctx context.Context, path string, maxDecompressedBytes int64) error
}

// CoreStore is the persistence and file storage port used by the download
// manager. The SQLite-backed implementation lives in internal/storage.
type CoreStore interface {
	// Tasks
	SaveTask(ctx context.Context, task DownloadTask) error
	GetTask(ctx context.Context, id string) (DownloadTask, bool, error)
	// ListTasks returns tasks ordered from newest to oldest, at most limit.
	ListTasks(ctx context.Context, limit int) ([]DownloadTask, error)
	// MarkInterruptedTasks marks every non-terminal stored task as failed with
	// TaskErrorInterrupted and returns how many rows changed.
	MarkInterruptedTasks(ctx context.Context, now time.Time) (int, error)

	// Artifacts
	GetArtifact(ctx context.Context, version, arch string) (Artifact, bool, error)
	ListArtifacts(ctx context.Context) ([]Artifact, error)
	// PrepareStaging creates a private staging file on the same filesystem as
	// the final artifact directory, checks that expectedBytes plus a safety
	// margin fits, and returns the staging path. It returns ErrDiskFull when
	// space is insufficient.
	PrepareStaging(ctx context.Context, version, arch, assetName string, expectedBytes int64) (string, error)
	// CommitArtifact atomically moves the verified staging file into its final
	// location and persists the artifact metadata.
	CommitArtifact(ctx context.Context, stagingPath string, artifact Artifact) error
	// DiscardStaging removes a staging file owned by this module; it is safe to
	// call for an already removed path.
	DiscardStaging(stagingPath string) error
	// Recover cleans stale staging files, removes final files that are not
	// registered, and drops artifact rows whose file is missing or invalid. It
	// runs once at startup before tasks resume.
	Recover(ctx context.Context) error
}

// Errors returned by the manager, storage and downloader. Callers match them
// with errors.Is.
var (
	// ErrDownloadBusy reports that a different target already has an active
	// download.
	ErrDownloadBusy = errors.New("core: another core download is active")
	// ErrDownloadNotFound reports that the requested task ID does not exist.
	ErrDownloadNotFound = errors.New("core: download task not found")
	// ErrTaskStateUnconfirmed reports that a terminal task state could not be
	// persisted/confirmed. Callers must not substitute an older active record
	// for a successful terminal result.
	ErrTaskStateUnconfirmed = errors.New("core: download task state could not be confirmed")

	// ErrDownloadFailed reports a failed upstream download (network error,
	// unexpected URL or HTTP status, redirect rejection, ...).
	ErrDownloadFailed = errors.New("core: download failed")
	// ErrSizeMismatch reports that the received archive size differs from the
	// trusted release metadata.
	ErrSizeMismatch = errors.New("core: download size mismatch")
	// ErrChecksumMismatch reports that the downloaded bytes do not match the
	// trusted SHA-256.
	ErrChecksumMismatch = errors.New("core: download checksum mismatch")
	// ErrArchiveTooLarge reports that the archive exceeds the configured
	// compressed-size limit.
	ErrArchiveTooLarge = errors.New("core: archive exceeds size limit")
	// ErrInvalidGzip reports that the archive is not a valid complete gzip
	// stream (bad header, CRC, length or trailing garbage).
	ErrInvalidGzip = errors.New("core: invalid gzip archive")
	// ErrDecompressedTooLarge reports that the decompressed stream exceeds the
	// configured limit.
	ErrDecompressedTooLarge = errors.New("core: decompressed archive exceeds limit")
	// ErrDiskFull reports insufficient space for the download.
	ErrDiskFull = errors.New("core: insufficient disk space")
)
