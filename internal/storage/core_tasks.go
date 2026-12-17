package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/sumce/tunflow/internal/core"
)

const (
	// taskHistoryLimit is the number of terminal download tasks retained.
	// Terminal states are "succeeded", "failed" and "canceled". Active tasks
	// are never pruned.
	taskHistoryLimit = 50
	// defaultTaskListLimit is used when ListTasks is called with limit <= 0.
	defaultTaskListLimit = 50
	// maxTaskListLimit caps the number of rows a single ListTasks call returns,
	// even when the caller asks for more.
	maxTaskListLimit = 100
)

// validTaskErrorCodes is the closed set of stable failure codes defined by the
// core contract.
var validTaskErrorCodes = map[string]struct{}{
	core.TaskErrorInterrupted:          {},
	core.TaskErrorInternal:             {},
	core.TaskErrorReleaseNotFound:      {},
	core.TaskErrorAssetNotFound:        {},
	core.TaskErrorRateLimited:          {},
	core.TaskErrorUpstreamTimeout:      {},
	core.TaskErrorUpstreamError:        {},
	core.TaskErrorInvalidMetadata:      {},
	core.TaskErrorArchiveTooLarge:      {},
	core.TaskErrorDownloadFailed:       {},
	core.TaskErrorSizeMismatch:         {},
	core.TaskErrorChecksumMismatch:     {},
	core.TaskErrorInvalidGzip:          {},
	core.TaskErrorDecompressedTooLarge: {},
	core.TaskErrorDiskFull:             {},
	core.TaskErrorStorageError:         {},
}

func validateTaskID(id string) error {
	if id == "" {
		return errors.New("storage: task id must not be empty")
	}
	if len(id) > 128 {
		return errors.New("storage: task id is too long")
	}
	for i := 0; i < len(id); i++ {
		if id[i] < 0x20 || id[i] == 0x7f {
			return errors.New("storage: task id contains control characters")
		}
	}
	return nil
}

// validateTask checks the fields of a DownloadTask before it is persisted.
// Progress counters are written with whatever update frequency the caller
// chooses; this function only rejects obviously malformed records.
func validateTask(task core.DownloadTask) error {
	if err := validateTaskID(task.ID); err != nil {
		return err
	}
	if err := validateVersion(task.Version); err != nil {
		return err
	}
	if err := validateOS(task.OS); err != nil {
		return err
	}
	if err := validateArch(task.Arch); err != nil {
		return err
	}
	// The asset name is empty while release metadata is still being resolved.
	if task.AssetName != "" {
		if err := validateAssetName(task.AssetName); err != nil {
			return fmt.Errorf("storage: task asset: %w", err)
		}
	}
	if !task.State.Active() && !task.State.Terminal() {
		return fmt.Errorf("storage: task state %q is not valid", task.State)
	}
	if task.BytesDownloaded < 0 {
		return fmt.Errorf("storage: task bytes downloaded %d must not be negative", task.BytesDownloaded)
	}
	if task.BytesTotal != nil && *task.BytesTotal <= 0 {
		return fmt.Errorf("storage: task bytes total %d must be positive", *task.BytesTotal)
	}
	if task.ErrorCode != "" {
		if _, ok := validTaskErrorCodes[task.ErrorCode]; !ok {
			return fmt.Errorf("storage: task error code %q is not valid", task.ErrorCode)
		}
	}
	switch task.State {
	case core.TaskFailed:
		if task.ErrorCode == "" {
			return errors.New("storage: failed task must carry an error code")
		}
	case core.TaskSucceeded, core.TaskCanceled:
		if task.ErrorCode != "" {
			return fmt.Errorf("storage: %s task must not carry an error code", task.State)
		}
	}
	if task.CreatedAt.IsZero() {
		return errors.New("storage: task created_at must not be zero")
	}
	if task.UpdatedAt.IsZero() {
		return errors.New("storage: task updated_at must not be zero")
	}
	return nil
}

const selectTaskSQL = `SELECT id, version, os, arch, asset_name, state,
	bytes_downloaded, bytes_total, error_code, created_at, updated_at, completed_at
	FROM core_downloads`

const upsertTaskSQL = `INSERT INTO core_downloads (
		id, version, os, arch, asset_name, state, bytes_downloaded, bytes_total,
		error_code, created_at, updated_at, completed_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(id) DO UPDATE SET
		version = excluded.version,
		os = excluded.os,
		arch = excluded.arch,
		asset_name = excluded.asset_name,
		state = excluded.state,
		bytes_downloaded = excluded.bytes_downloaded,
		bytes_total = excluded.bytes_total,
		error_code = excluded.error_code,
		created_at = excluded.created_at,
		updated_at = excluded.updated_at,
		completed_at = excluded.completed_at`

// pruneTasksSQL deletes terminal tasks outside the newest taskHistoryLimit.
// The state literals are supplied as parameters from core.TaskState constants.
const pruneTasksSQL = `DELETE FROM core_downloads
	WHERE state IN (?, ?, ?)
	  AND id NOT IN (
		SELECT id FROM core_downloads
		WHERE state IN (?, ?, ?)
		ORDER BY created_at DESC, id DESC
		LIMIT ?
	  )`

// rowScanner is implemented by *sql.Row and *sql.Rows.
type rowScanner interface {
	Scan(dest ...any) error
}

func scanTask(row rowScanner) (core.DownloadTask, error) {
	var (
		task        core.DownloadTask
		state       string
		bytesTotal  sql.NullInt64
		errorCode   string
		createdAt   string
		updatedAt   string
		completedAt sql.NullString
	)
	if err := row.Scan(
		&task.ID, &task.Version, &task.OS, &task.Arch, &task.AssetName, &state,
		&task.BytesDownloaded, &bytesTotal, &errorCode,
		&createdAt, &updatedAt, &completedAt,
	); err != nil {
		return core.DownloadTask{}, err
	}
	task.State = core.TaskState(state)
	task.ErrorCode = errorCode
	if bytesTotal.Valid {
		total := bytesTotal.Int64
		task.BytesTotal = &total
	}
	parsed, err := parseTimestamp(createdAt)
	if err != nil {
		return core.DownloadTask{}, err
	}
	task.CreatedAt = parsed
	parsed, err = parseTimestamp(updatedAt)
	if err != nil {
		return core.DownloadTask{}, err
	}
	task.UpdatedAt = parsed
	if completedAt.Valid {
		parsed, err := parseTimestamp(completedAt.String)
		if err != nil {
			return core.DownloadTask{}, err
		}
		task.CompletedAt = &parsed
	}
	return task, nil
}

// SaveTask inserts a task or updates the existing row with the same ID. The
// write and the bounded-history pruning share one transaction: if pruning
// fails, the state change is rolled back too and the error is returned, so the
// database never keeps more than taskHistoryLimit terminal tasks after a
// successful SaveTask.
//
// SaveTask writes whatever progress counters the caller supplies; the manager
// decides how often to persist them.
func (s *CoreStore) SaveTask(ctx context.Context, task core.DownloadTask) error {
	if err := validateTask(task); err != nil {
		return err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("storage: begin download task transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback() // No-op after a successful Commit.
	}()

	var bytesTotal any
	if task.BytesTotal != nil {
		bytesTotal = *task.BytesTotal
	}
	var completedAt any
	if task.CompletedAt != nil {
		completedAt = formatTimestamp(*task.CompletedAt)
	}

	if _, err := tx.ExecContext(ctx, upsertTaskSQL,
		task.ID, task.Version, task.OS, task.Arch, task.AssetName, string(task.State),
		task.BytesDownloaded, bytesTotal, task.ErrorCode,
		formatTimestamp(task.CreatedAt), formatTimestamp(task.UpdatedAt), completedAt,
	); err != nil {
		return fmt.Errorf("storage: save download task %q: %w", task.ID, err)
	}

	if _, err := tx.ExecContext(ctx, pruneTasksSQL,
		string(core.TaskSucceeded), string(core.TaskFailed), string(core.TaskCanceled),
		string(core.TaskSucceeded), string(core.TaskFailed), string(core.TaskCanceled),
		taskHistoryLimit,
	); err != nil {
		return fmt.Errorf("storage: prune download task history: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("storage: commit download task %q: %w", task.ID, err)
	}
	return nil
}

// GetTask returns the stored task with the given ID.
func (s *CoreStore) GetTask(ctx context.Context, id string) (core.DownloadTask, bool, error) {
	if err := validateTaskID(id); err != nil {
		return core.DownloadTask{}, false, err
	}
	row := s.db.QueryRowContext(ctx, selectTaskSQL+` WHERE id = ?`, id)
	task, err := scanTask(row)
	if errors.Is(err, sql.ErrNoRows) {
		return core.DownloadTask{}, false, nil
	}
	if err != nil {
		return core.DownloadTask{}, false, fmt.Errorf("storage: get download task %q: %w", id, err)
	}
	return task, true, nil
}

// ListTasks returns tasks ordered from newest to oldest. Tasks created in the
// same second are ordered by descending ID so the result is deterministic.
// A limit <= 0 uses defaultTaskListLimit; larger values are capped at
// maxTaskListLimit.
func (s *CoreStore) ListTasks(ctx context.Context, limit int) ([]core.DownloadTask, error) {
	if limit <= 0 {
		limit = defaultTaskListLimit
	}
	if limit > maxTaskListLimit {
		limit = maxTaskListLimit
	}

	rows, err := s.db.QueryContext(ctx,
		selectTaskSQL+` ORDER BY created_at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("storage: list download tasks: %w", err)
	}
	defer rows.Close()

	tasks := make([]core.DownloadTask, 0, limit)
	for rows.Next() {
		task, err := scanTask(rows)
		if err != nil {
			return nil, fmt.Errorf("storage: decode download task: %w", err)
		}
		tasks = append(tasks, task)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: list download tasks: %w", err)
	}
	return tasks, nil
}

// MarkInterruptedTasks turns every active (resolving, downloading, verifying)
// task into a failed task with TaskErrorInterrupted. Terminal tasks are left
// untouched. It returns the number of rows that were changed. History pruning
// is not performed here; it happens on the next SaveTask.
func (s *CoreStore) MarkInterruptedTasks(ctx context.Context, now time.Time) (int, error) {
	if now.IsZero() {
		return 0, errors.New("storage: interruption time must not be zero")
	}
	timestamp := formatTimestamp(now)

	result, err := s.db.ExecContext(ctx,
		`UPDATE core_downloads
		 SET state = ?, error_code = ?, updated_at = ?, completed_at = ?
		 WHERE state IN (?, ?, ?)`,
		string(core.TaskFailed), core.TaskErrorInterrupted, timestamp, timestamp,
		string(core.TaskResolving), string(core.TaskDownloading), string(core.TaskVerifying),
	)
	if err != nil {
		return 0, fmt.Errorf("storage: mark interrupted download tasks: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("storage: count interrupted download tasks: %w", err)
	}
	return int(affected), nil
}
