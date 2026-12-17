package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"
)

const (
	defaultRecentLimit          = 20
	defaultMaxDecompressedBytes = 256 << 20
)

// errManagerShutdown is returned when a new task is requested after Shutdown
// has started. It is not part of the API error contract; callers map it to an
// internal error.
var errManagerShutdown = errors.New("core: download manager is shutting down")

// DownloadManagerOptions configures a DownloadManager.
type DownloadManagerOptions struct {
	// Resolver resolves trusted release metadata for the requested target.
	Resolver ReleaseResolver
	// Downloader downloads and verifies release archives.
	Downloader Downloader
	// Store persists tasks/artifacts and owns staging/final archive files.
	Store CoreStore

	// MaxDecompressedBytes bounds the verified uncompressed archive stream.
	// Zero uses defaultMaxDecompressedBytes.
	MaxDecompressedBytes int64

	// RecentLimit is how many recent terminal tasks List returns. Zero uses 20.
	RecentLimit int

	// Now returns the current time; it defaults to time.Now.
	Now func() time.Time
	// NewID returns a new task identifier; it defaults to a crypto/rand ID.
	NewID func() (string, error)
}

// DownloadManager owns background core archive downloads. At most one download
// is active at a time and it is independent of the HTTP request that started
// it. Progress lives in memory; only state transitions are persisted.
type DownloadManager struct {
	resolver             ReleaseResolver
	downloader           Downloader
	store                CoreStore
	maxDecompressedBytes int64
	recentLimit          int
	now                  func() time.Time
	newID                func() (string, error)

	rootCtx    context.Context
	rootCancel context.CancelFunc

	mu       sync.Mutex
	active   *activeDownload
	shutdown bool
}

type activeDownload struct {
	task     DownloadTask
	cancel   context.CancelFunc
	done     chan struct{}
	shutdown bool
}

var _ CoreDownloads = (*DownloadManager)(nil)

// NewDownloadManager validates options, runs startup recovery and returns a
// ready manager. The context bounds startup recovery only; running tasks use
// their own lifecycle managed by Shutdown and Cancel.
func NewDownloadManager(ctx context.Context, opts DownloadManagerOptions) (*DownloadManager, error) {
	if opts.Resolver == nil {
		return nil, errors.New("core: download manager requires a resolver")
	}
	if opts.Downloader == nil {
		return nil, errors.New("core: download manager requires a downloader")
	}
	if opts.Store == nil {
		return nil, errors.New("core: download manager requires a store")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	maxDecompressed := opts.MaxDecompressedBytes
	if maxDecompressed <= 0 {
		maxDecompressed = defaultMaxDecompressedBytes
	}
	recentLimit := opts.RecentLimit
	if recentLimit <= 0 {
		recentLimit = defaultRecentLimit
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	newID := opts.NewID
	if newID == nil {
		newID = randomTaskID
	}

	m := &DownloadManager{
		resolver:             opts.Resolver,
		downloader:           opts.Downloader,
		store:                opts.Store,
		maxDecompressedBytes: maxDecompressed,
		recentLimit:          recentLimit,
		now:                  now,
		newID:                newID,
	}
	m.rootCtx, m.rootCancel = context.WithCancel(context.Background())

	// Files first (clean staging/orphans/invalid rows), then mark any task
	// that was still in progress when the previous process stopped as failed.
	if err := m.store.Recover(ctx); err != nil {
		m.rootCancel()
		return nil, fmt.Errorf("core: recover core store: %w", err)
	}
	if _, err := m.store.MarkInterruptedTasks(ctx, m.now().UTC()); err != nil {
		m.rootCancel()
		return nil, fmt.Errorf("core: mark interrupted downloads: %w", err)
	}
	return m, nil
}

func randomTaskID() (string, error) {
	var buf [12]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("core: generate task id: %w", err)
	}
	return "dl_" + hex.EncodeToString(buf[:]), nil
}

// Start creates a new download task or reuses the matching active task or
// already verified local archive.
func (m *DownloadManager) Start(ctx context.Context, req StartDownloadRequest) (DownloadTask, bool, error) {
	if err := req.Validate(); err != nil {
		return DownloadTask{}, false, err
	}
	if ctx == nil {
		ctx = context.Background()
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if m.shutdown {
		return DownloadTask{}, false, errManagerShutdown
	}
	if m.active != nil {
		if m.active.task.Version == req.Version && m.active.task.Arch == req.Arch {
			return m.active.task, false, nil
		}
		return DownloadTask{}, false, ErrDownloadBusy
	}

	// Reuse a verified local archive without downloading again.
	artifact, ok, err := m.store.GetArtifact(ctx, req.Version, req.Arch)
	if err != nil {
		return DownloadTask{}, false, fmt.Errorf("core: look up local artifact: %w", err)
	}
	if ok {
		recent, err := m.store.ListTasks(ctx, m.recentLimit+1)
		if err != nil {
			return DownloadTask{}, false, fmt.Errorf("core: list downloads: %w", err)
		}
		for _, task := range recent {
			if task.Version == req.Version && task.Arch == req.Arch && task.State == TaskSucceeded {
				return task, false, nil
			}
		}
		now := m.now().UTC()
		size := artifact.SizeBytes
		task := DownloadTask{
			ID:              "",
			Version:         req.Version,
			OS:              TargetOS,
			Arch:            req.Arch,
			AssetName:       artifact.AssetName,
			State:           TaskSucceeded,
			BytesDownloaded: artifact.SizeBytes,
			BytesTotal:      &size,
			CreatedAt:       now,
			UpdatedAt:       now,
			CompletedAt:     &now,
		}
		id, err := m.newID()
		if err != nil {
			return DownloadTask{}, false, err
		}
		task.ID = id
		if err := m.store.SaveTask(ctx, task); err != nil {
			return DownloadTask{}, false, fmt.Errorf("core: save reused download: %w", err)
		}
		return task, false, nil
	}

	id, err := m.newID()
	if err != nil {
		return DownloadTask{}, false, err
	}
	now := m.now().UTC()
	task := DownloadTask{
		ID:        id,
		Version:   req.Version,
		OS:        TargetOS,
		Arch:      req.Arch,
		State:     TaskResolving,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := m.store.SaveTask(ctx, task); err != nil {
		return DownloadTask{}, false, fmt.Errorf("core: save new download: %w", err)
	}

	taskCtx, cancel := context.WithCancel(m.rootCtx)
	a := &activeDownload{task: task, cancel: cancel, done: make(chan struct{})}
	m.active = a
	go m.run(taskCtx, a)
	return task, true, nil
}

// Get returns the live task when it is active, otherwise the stored record.
func (m *DownloadManager) Get(ctx context.Context, id string) (DownloadTask, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	m.mu.Lock()
	if m.active != nil && m.active.task.ID == id {
		task := m.active.task
		m.mu.Unlock()
		return task, true, nil
	}
	m.mu.Unlock()
	task, ok, err := m.store.GetTask(ctx, id)
	if err != nil {
		return DownloadTask{}, false, fmt.Errorf("core: get download: %w", err)
	}
	return task, ok, nil
}

// List returns the active task and a bounded list of recent terminal tasks.
func (m *DownloadManager) List(ctx context.Context) (DownloadList, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	// Hold the manager lock across the store query so the active snapshot and
	// the persisted task list cannot disagree when a task completes between
	// the two reads.
	m.mu.Lock()
	defer m.mu.Unlock()
	var active *DownloadTask
	var activeID string
	if m.active != nil {
		task := m.active.task
		active = &task
		activeID = task.ID
	}

	stored, err := m.store.ListTasks(ctx, m.recentLimit+1)
	if err != nil {
		return DownloadList{}, fmt.Errorf("core: list downloads: %w", err)
	}
	recent := make([]DownloadTask, 0, m.recentLimit)
	for _, task := range stored {
		if task.ID == activeID {
			continue
		}
		if !task.State.Terminal() {
			continue
		}
		recent = append(recent, task)
		if len(recent) == m.recentLimit {
			break
		}
	}
	return DownloadList{Active: active, Recent: recent}, nil
}

// Cancel cancels an active task and waits for it to reach a terminal state.
// Terminal tasks are returned unchanged, so repeated cancellation is safe.
func (m *DownloadManager) Cancel(ctx context.Context, id string) (DownloadTask, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	m.mu.Lock()
	var done chan struct{}
	if m.active != nil && m.active.task.ID == id {
		done = m.active.done
		m.active.cancel()
	}
	m.mu.Unlock()

	if done != nil {
		select {
		case <-done:
		case <-ctx.Done():
			return DownloadTask{}, true, ctx.Err()
		}
	}
	task, ok, err := m.store.GetTask(ctx, id)
	if err != nil {
		return DownloadTask{}, false, fmt.Errorf("core: get download: %w", err)
	}
	return task, ok, nil
}

// ListArtifacts returns verified local archives.
func (m *DownloadManager) ListArtifacts(ctx context.Context) ([]Artifact, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	artifacts, err := m.store.ListArtifacts(ctx)
	if err != nil {
		return nil, fmt.Errorf("core: list artifacts: %w", err)
	}
	return artifacts, nil
}

// Shutdown stops the active task and waits until it has persisted a terminal
// state, or until ctx expires. Tasks interrupted this way are marked failed
// with TaskErrorInterrupted so they can be retried after a restart.
func (m *DownloadManager) Shutdown(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	m.mu.Lock()
	m.shutdown = true
	var done chan struct{}
	if m.active != nil {
		m.active.shutdown = true
		done = m.active.done
		m.active.cancel()
	}
	m.mu.Unlock()
	m.rootCancel()

	if done != nil {
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// run executes one download task. It is the only goroutine that mutates the
// active task's state; API readers hold m.mu.
func (m *DownloadManager) run(ctx context.Context, a *activeDownload) {
	defer func() {
		m.clearActive(a)
		a.cancel()
		close(a.done)
	}()

	release, err := m.resolver.Resolve(ctx, ResolveRequest{Arch: a.task.Arch, Version: a.task.Version})
	if err != nil {
		m.finishFromErrorContext(ctx, a, taskErrorCodeForResolve(err))
		return
	}
	if ctx.Err() != nil {
		m.finishFromErrorContext(ctx, a, TaskErrorInterrupted)
		return
	}

	size := release.SizeBytes
	m.transition(a, TaskDownloading, func(task *DownloadTask) {
		task.AssetName = release.AssetName
		task.BytesTotal = &size
		task.BytesDownloaded = 0
	})

	stagingPath, err := m.store.PrepareStaging(ctx, release.Version, release.Arch, release.AssetName, release.SizeBytes)
	if err != nil {
		m.finishFromErrorContext(ctx, a, taskErrorCodeForStaging(err))
		return
	}

	err = m.downloader.Download(ctx, release, stagingPath, func(downloaded int64) {
		m.setProgress(a, downloaded)
	})
	if err != nil {
		_ = m.store.DiscardStaging(stagingPath)
		m.finishFromErrorContext(ctx, a, taskErrorCodeForDownload(err))
		return
	}
	if ctx.Err() != nil {
		_ = m.store.DiscardStaging(stagingPath)
		m.finishFromErrorContext(ctx, a, TaskErrorInterrupted)
		return
	}

	m.transition(a, TaskVerifying, nil)
	if err := m.downloader.VerifyGzip(ctx, stagingPath, m.maxDecompressedBytes); err != nil {
		_ = m.store.DiscardStaging(stagingPath)
		m.finishFromErrorContext(ctx, a, taskErrorCodeForDownload(err))
		return
	}
	if ctx.Err() != nil {
		_ = m.store.DiscardStaging(stagingPath)
		m.finishFromErrorContext(ctx, a, TaskErrorInterrupted)
		return
	}

	artifact := Artifact{
		Version:      release.Version,
		OS:           release.OS,
		Arch:         release.Arch,
		AssetName:    release.AssetName,
		SizeBytes:    release.SizeBytes,
		SHA256:       release.SHA256,
		DownloadedAt: m.now().UTC(),
	}
	if err := m.store.CommitArtifact(ctx, stagingPath, artifact); err != nil {
		_ = m.store.DiscardStaging(stagingPath)
		m.finishFromErrorContext(ctx, a, taskErrorCodeForCommit(err))
		return
	}
	m.finish(a, TaskSucceeded, func(task *DownloadTask) {
		task.BytesDownloaded = release.SizeBytes
		task.ErrorCode = ""
	})
}

// finishFromErrorContext chooses between cancellation/interruption (when the
// task context is done) and a real failure with the supplied stable error
// code.
func (m *DownloadManager) finishFromErrorContext(ctx context.Context, a *activeDownload, code string) {
	if ctx.Err() != nil || code == TaskErrorInterrupted {
		m.mu.Lock()
		shuttingDown := a.shutdown
		m.mu.Unlock()
		if shuttingDown {
			m.finish(a, TaskFailed, func(task *DownloadTask) {
				task.ErrorCode = TaskErrorInterrupted
			})
			return
		}
		if ctx.Err() != nil {
			m.finish(a, TaskCanceled, func(task *DownloadTask) {
				task.ErrorCode = ""
			})
			return
		}
	}
	m.finish(a, TaskFailed, func(task *DownloadTask) {
		task.ErrorCode = code
	})
}

// transition updates the active task in memory and persists the state change.
// Intermediate persistence failures are not fatal: the final transition will
// try again and report a failure if the store is still unavailable.
func (m *DownloadManager) transition(a *activeDownload, state TaskState, mutate func(*DownloadTask)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a.task.State = state
	a.task.UpdatedAt = m.now().UTC()
	if mutate != nil {
		mutate(&a.task)
	}
	_ = m.store.SaveTask(context.Background(), a.task)
}

// setProgress updates only the in-memory counter; progress is never written
// to flash on every chunk.
func (m *DownloadManager) setProgress(a *activeDownload, downloaded int64) {
	m.mu.Lock()
	if downloaded > a.task.BytesDownloaded {
		a.task.BytesDownloaded = downloaded
	}
	m.mu.Unlock()
}

// finish moves the active task into a terminal state and persists it.
func (m *DownloadManager) finish(a *activeDownload, state TaskState, mutate func(*DownloadTask)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now().UTC()
	a.task.State = state
	a.task.UpdatedAt = now
	a.task.CompletedAt = &now
	if mutate != nil {
		mutate(&a.task)
	}
	if err := m.store.SaveTask(context.Background(), a.task); err != nil && state == TaskSucceeded {
		// The artifact was committed, but the task record could not be marked
		// succeeded. Never report a success the store does not know about.
		a.task.State = TaskFailed
		a.task.ErrorCode = TaskErrorStorageError
		a.task.UpdatedAt = now
		_ = m.store.SaveTask(context.Background(), a.task)
	}
}

func (m *DownloadManager) clearActive(a *activeDownload) {
	m.mu.Lock()
	if m.active == a {
		m.active = nil
	}
	m.mu.Unlock()
}

func taskErrorCodeForResolve(err error) string {
	switch {
	case errors.Is(err, ErrReleaseNotFound):
		return TaskErrorReleaseNotFound
	case errors.Is(err, ErrAssetNotFound):
		return TaskErrorAssetNotFound
	case errors.Is(err, ErrRateLimited):
		return TaskErrorRateLimited
	case errors.Is(err, ErrUpstreamTimeout):
		return TaskErrorUpstreamTimeout
	case errors.Is(err, ErrInvalidMetadata):
		return TaskErrorInvalidMetadata
	case errors.Is(err, ErrUpstream):
		return TaskErrorUpstreamError
	default:
		return TaskErrorUpstreamError
	}
}

func taskErrorCodeForStaging(err error) string {
	if errors.Is(err, ErrDiskFull) {
		return TaskErrorDiskFull
	}
	return TaskErrorStorageError
}

func taskErrorCodeForDownload(err error) string {
	switch {
	case errors.Is(err, ErrArchiveTooLarge):
		return TaskErrorArchiveTooLarge
	case errors.Is(err, ErrDiskFull):
		return TaskErrorDiskFull
	case errors.Is(err, ErrSizeMismatch):
		return TaskErrorSizeMismatch
	case errors.Is(err, ErrChecksumMismatch):
		return TaskErrorChecksumMismatch
	case errors.Is(err, ErrDecompressedTooLarge):
		return TaskErrorDecompressedTooLarge
	case errors.Is(err, ErrInvalidGzip):
		return TaskErrorInvalidGzip
	default:
		return TaskErrorDownloadFailed
	}
}

func taskErrorCodeForCommit(err error) string {
	if errors.Is(err, ErrDiskFull) {
		return TaskErrorDiskFull
	}
	return TaskErrorStorageError
}
