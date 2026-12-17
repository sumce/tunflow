package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

const (
	defaultRecentLimit          = 20
	defaultMaxDecompressedBytes = 256 << 20

	// defaultPersistAttemptTimeout bounds one task-state persistence attempt so
	// a locked SQLite database cannot hold the manager lock or an HTTP request
	// for the full busy timeout.
	defaultPersistAttemptTimeout = 500 * time.Millisecond
	// defaultTerminalPersistAttempts is the number of quick attempts made while
	// finalizing a task before its terminal state is kept pending.
	defaultTerminalPersistAttempts = 2
	defaultPersistRetryDelay       = 100 * time.Millisecond
	// Pending terminal tasks are retried in the background with a capped
	// backoff until they are persisted or the manager shuts down; each attempt
	// and each synchronous caller wait is bounded separately.
	defaultPendingRetryBaseDelay = 250 * time.Millisecond
	defaultPendingRetryMaxDelay  = 4 * time.Second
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

	// PersistAttemptTimeout bounds one SaveTask attempt during task state
	// transitions and finalization. Zero uses defaultPersistAttemptTimeout.
	PersistAttemptTimeout time.Duration
	// TerminalPersistAttempts is how many attempts finalization makes before a
	// terminal state is kept pending for retry. Zero uses 2.
	TerminalPersistAttempts int
	// PersistRetryDelay is the delay between finalization attempts. Zero uses
	// 100ms.
	PersistRetryDelay time.Duration
	// PendingRetryBaseDelay and PendingRetryMaxDelay control the exponential
	// backoff of background retries of pending terminal states (default 250ms
	// and 4s). Retries continue at the capped interval until the task is
	// persisted or the manager shuts down.
	PendingRetryBaseDelay time.Duration
	PendingRetryMaxDelay  time.Duration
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

	persistAttemptTimeout   time.Duration
	terminalPersistAttempts int
	persistRetryDelay       time.Duration
	pendingRetryBaseDelay   time.Duration
	pendingRetryMaxDelay    time.Duration

	rootCtx    context.Context
	rootCancel context.CancelFunc

	mu       sync.Mutex
	active   *activeDownload
	pending  map[string]DownloadTask
	shutdown bool
	runWG    sync.WaitGroup
	retryWG  sync.WaitGroup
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
	persistAttemptTimeout := opts.PersistAttemptTimeout
	if persistAttemptTimeout <= 0 {
		persistAttemptTimeout = defaultPersistAttemptTimeout
	}
	terminalPersistAttempts := opts.TerminalPersistAttempts
	if terminalPersistAttempts <= 0 {
		terminalPersistAttempts = defaultTerminalPersistAttempts
	}
	persistRetryDelay := opts.PersistRetryDelay
	if persistRetryDelay <= 0 {
		persistRetryDelay = defaultPersistRetryDelay
	}
	pendingRetryBaseDelay := opts.PendingRetryBaseDelay
	if pendingRetryBaseDelay <= 0 {
		pendingRetryBaseDelay = defaultPendingRetryBaseDelay
	}
	pendingRetryMaxDelay := opts.PendingRetryMaxDelay
	if pendingRetryMaxDelay <= 0 {
		pendingRetryMaxDelay = defaultPendingRetryMaxDelay
	}
	if pendingRetryMaxDelay < pendingRetryBaseDelay {
		pendingRetryMaxDelay = pendingRetryBaseDelay
	}

	m := &DownloadManager{
		resolver:                opts.Resolver,
		downloader:              opts.Downloader,
		store:                   opts.Store,
		maxDecompressedBytes:    maxDecompressed,
		recentLimit:             recentLimit,
		now:                     now,
		newID:                   newID,
		persistAttemptTimeout:   persistAttemptTimeout,
		terminalPersistAttempts: terminalPersistAttempts,
		persistRetryDelay:       persistRetryDelay,
		pendingRetryBaseDelay:   pendingRetryBaseDelay,
		pendingRetryMaxDelay:    pendingRetryMaxDelay,
		pending:                 make(map[string]DownloadTask),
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
		for _, task := range m.pending {
			if task.Version == req.Version && task.Arch == req.Arch && task.State == TaskSucceeded {
				return task, false, nil
			}
		}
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
		if err := m.saveTaskBounded(ctx, task); err != nil {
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
	if err := m.saveTaskBounded(ctx, task); err != nil {
		return DownloadTask{}, false, fmt.Errorf("core: save new download: %w", err)
	}

	taskCtx, cancel := context.WithCancel(m.rootCtx)
	a := &activeDownload{task: task, cancel: cancel, done: make(chan struct{})}
	m.active = a
	m.runWG.Add(1)
	go m.run(taskCtx, a)
	return task, true, nil
}

// saveTaskBounded bounds one Start-path SaveTask so a locked database cannot
// hold the manager lock for the driver's full busy timeout.
func (m *DownloadManager) saveTaskBounded(ctx context.Context, task DownloadTask) error {
	attemptCtx, cancel := context.WithTimeout(ctx, m.persistAttemptTimeout)
	defer cancel()
	return m.store.SaveTask(attemptCtx, task)
}

// taskReadContext bounds a store read performed while the manager lock is
// held, so a stuck database cannot block every manager request or shutdown
// forever.
func (m *DownloadManager) taskReadContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, m.persistAttemptTimeout)
}

// Get returns the live task when it is active, otherwise the stored record.
func (m *DownloadManager) Get(ctx context.Context, id string) (DownloadTask, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active != nil && m.active.task.ID == id {
		return m.active.task, true, nil
	}
	if task, ok := m.pending[id]; ok {
		return task, true, nil
	}
	readCtx, cancel := m.taskReadContext(ctx)
	task, ok, err := m.store.GetTask(readCtx, id)
	cancel()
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
	pending := make([]DownloadTask, 0, len(m.pending))
	pendingIDs := make(map[string]struct{}, len(m.pending))
	for id, task := range m.pending {
		pending = append(pending, task)
		pendingIDs[id] = struct{}{}
	}

	limit := m.recentLimit + len(pending) + 1
	if limit > 100 {
		limit = 100
	}
	readCtx, cancel := m.taskReadContext(ctx)
	stored, err := m.store.ListTasks(readCtx, limit)
	cancel()
	if err != nil {
		return DownloadList{}, fmt.Errorf("core: list downloads: %w", err)
	}
	recent := make([]DownloadTask, 0, m.recentLimit)
	for _, task := range stored {
		if task.ID == activeID {
			continue
		}
		if _, isPending := pendingIDs[task.ID]; isPending {
			continue
		}
		if !task.State.Terminal() {
			continue
		}
		recent = append(recent, task)
	}
	recent = append(recent, pending...)
	sort.SliceStable(recent, func(i, j int) bool {
		if !recent[i].CreatedAt.Equal(recent[j].CreatedAt) {
			return recent[i].CreatedAt.After(recent[j].CreatedAt)
		}
		return recent[i].ID > recent[j].ID
	})
	if len(recent) > m.recentLimit {
		recent = recent[:m.recentLimit]
	}
	return DownloadList{Active: active, Recent: recent}, nil
}

// Cancel cancels an active task and waits for it to reach a terminal state.
// Terminal tasks are returned unchanged, so repeated cancellation is safe.
// A successful response is only returned after the terminal state has been
// confirmed in the store (or persisted by this call); if that cannot be
// confirmed, an explicit error is returned instead of an older active record.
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

	m.mu.Lock()
	task, ok := m.pending[id]
	if !ok {
		if m.active != nil && m.active.task.ID == id {
			task = m.active.task
			ok = true
		} else {
			var err error
			readCtx, cancel := m.taskReadContext(ctx)
			task, ok, err = m.store.GetTask(readCtx, id)
			cancel()
			if err != nil {
				m.mu.Unlock()
				return DownloadTask{}, false, fmt.Errorf("core: get download: %w", err)
			}
		}
	}
	_, wasPending := m.pending[id]
	m.mu.Unlock()

	if !ok {
		return DownloadTask{}, false, nil
	}
	if !task.State.Terminal() {
		return DownloadTask{}, true, ErrTaskStateUnconfirmed
	}
	if wasPending {
		persisted, ok, err := m.persistPendingTask(ctx, id)
		if err != nil {
			return DownloadTask{}, true, fmt.Errorf("%w: %w", ErrTaskStateUnconfirmed, err)
		}
		if ok {
			return persisted, true, nil
		}
		// Another retry persisted and removed the pending entry meanwhile.
		m.mu.Lock()
		readCtx, cancel := m.taskReadContext(ctx)
		task, ok, err = m.store.GetTask(readCtx, id)
		cancel()
		m.mu.Unlock()
		if err != nil {
			return DownloadTask{}, true, fmt.Errorf("%w: get download: %w", ErrTaskStateUnconfirmed, err)
		}
		if !ok || !task.State.Terminal() {
			return DownloadTask{}, true, ErrTaskStateUnconfirmed
		}
	}
	return task, true, nil
}

// persistPendingTask makes one bounded attempt to persist a pending terminal
// task and remove it from the pending set on success. It reports ok=false when
// the pending entry disappeared because another retry already persisted it.
func (m *DownloadManager) persistPendingTask(ctx context.Context, id string) (DownloadTask, bool, error) {
	m.mu.Lock()
	task, ok := m.pending[id]
	m.mu.Unlock()
	if !ok {
		return DownloadTask{}, false, nil
	}
	attemptCtx, cancel := context.WithTimeout(ctx, m.persistAttemptTimeout)
	defer cancel()
	if err := m.store.SaveTask(attemptCtx, task); err != nil {
		return DownloadTask{}, true, err
	}
	m.mu.Lock()
	delete(m.pending, id)
	m.mu.Unlock()
	return task, true, nil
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

// Shutdown stops the active task, waits until every run goroutine has exited,
// makes a bounded best-effort attempt to persist pending terminal tasks, and
// waits for background retry goroutines, or until ctx expires. Tasks
// interrupted this way are marked failed with TaskErrorInterrupted so they can
// be retried after a restart. A pending terminal task that still cannot be
// persisted during shutdown is reported as an error rather than silently
// dropped.
func (m *DownloadManager) Shutdown(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	m.mu.Lock()
	m.shutdown = true
	if m.active != nil {
		m.active.shutdown = true
		m.active.cancel()
	}
	m.mu.Unlock()
	m.rootCancel()

	runDone := make(chan struct{})
	go func() {
		m.runWG.Wait()
		close(runDone)
	}()
	select {
	case <-runDone:
	case <-ctx.Done():
		return ctx.Err()
	}

	flushErr := m.flushPending(ctx)

	retryDone := make(chan struct{})
	go func() {
		m.retryWG.Wait()
		close(retryDone)
	}()
	select {
	case <-retryDone:
		return flushErr
	case <-ctx.Done():
		return errors.Join(flushErr, ctx.Err())
	}
}

// flushPending makes one bounded best-effort SaveTask attempt for every
// terminal task that is still only in memory. It is called on shutdown so a
// temporarily unavailable database gets one last chance to receive the real
// terminal state before the process exits.
func (m *DownloadManager) flushPending(ctx context.Context) error {
	m.mu.Lock()
	pending := make([]DownloadTask, 0, len(m.pending))
	for _, task := range m.pending {
		pending = append(pending, task)
	}
	m.mu.Unlock()
	if len(pending) == 0 {
		return nil
	}

	flushCtx, cancel := context.WithTimeout(ctx, 2*m.persistAttemptTimeout)
	defer cancel()
	var errs []error
	for _, task := range pending {
		attemptCtx, attemptCancel := context.WithTimeout(flushCtx, m.persistAttemptTimeout)
		err := m.store.SaveTask(attemptCtx, task)
		attemptCancel()
		if err != nil {
			errs = append(errs, fmt.Errorf("core: persist pending terminal task %s: %w", task.ID, err))
			continue
		}
		m.mu.Lock()
		delete(m.pending, task.ID)
		m.mu.Unlock()
	}
	return errors.Join(errs...)
}

// run executes one download task. It is the only goroutine that mutates the
// active task's state; API readers hold m.mu.
func (m *DownloadManager) run(ctx context.Context, a *activeDownload) {
	defer m.runWG.Done()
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
	m.finalize(a, TaskSucceeded, func(task *DownloadTask) {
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
			m.finalize(a, TaskFailed, func(task *DownloadTask) {
				task.ErrorCode = TaskErrorInterrupted
			})
			return
		}
		if ctx.Err() != nil {
			m.finalize(a, TaskCanceled, func(task *DownloadTask) {
				task.ErrorCode = ""
			})
			return
		}
	}
	m.finalize(a, TaskFailed, func(task *DownloadTask) {
		task.ErrorCode = code
	})
}

// transition updates the active task in memory and persists the state change
// without holding the manager lock during the store call. Intermediate
// persistence failures are not fatal: the final transition persists the full
// terminal task and retries if needed.
func (m *DownloadManager) transition(a *activeDownload, state TaskState, mutate func(*DownloadTask)) {
	m.mu.Lock()
	a.task.State = state
	a.task.UpdatedAt = m.now().UTC()
	if mutate != nil {
		mutate(&a.task)
	}
	snapshot := a.task
	m.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), m.persistAttemptTimeout)
	defer cancel()
	_ = m.store.SaveTask(ctx, snapshot)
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

// finalize moves the active task into a terminal state and persists it without
// holding the manager lock during store calls. A terminal state that cannot be
// persisted is kept in the in-memory pending set (retried in the background and
// by later Cancel calls) so the API never substitutes an older active record.
func (m *DownloadManager) finalize(a *activeDownload, state TaskState, mutate func(*DownloadTask)) {
	m.mu.Lock()
	now := m.now().UTC()
	terminal := a.task
	terminal.State = state
	terminal.UpdatedAt = now
	terminal.CompletedAt = &now
	if mutate != nil {
		mutate(&terminal)
	}
	m.mu.Unlock()

	if m.persistTerminal(terminal) == nil {
		m.mu.Lock()
		if m.active == a {
			a.task = terminal
			m.active = nil
		}
		delete(m.pending, terminal.ID)
		m.mu.Unlock()
		return
	}

	m.mu.Lock()
	if m.active == a {
		m.active = nil
	}
	m.pending[terminal.ID] = terminal
	m.mu.Unlock()
	m.schedulePendingRetry(terminal.ID)
}

// persistTerminal makes a bounded number of attempts to persist a terminal
// task. Each attempt has its own timeout so a locked database cannot block the
// manager lock or shutdown for the full driver busy timeout.
func (m *DownloadManager) persistTerminal(task DownloadTask) error {
	var lastErr error
	for attempt := 0; attempt < m.terminalPersistAttempts; attempt++ {
		if attempt > 0 {
			time.Sleep(m.persistRetryDelay)
		}
		ctx, cancel := context.WithTimeout(context.Background(), m.persistAttemptTimeout)
		err := m.store.SaveTask(ctx, task)
		cancel()
		if err == nil {
			return nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("core: terminal task persistence failed")
	}
	return lastErr
}

// schedulePendingRetry starts one background retry loop for a pending terminal
// task. Each attempt and each backoff wait is bounded; the loop stops on
// success, when the task is no longer pending, or when the manager shuts down.
func (m *DownloadManager) schedulePendingRetry(id string) {
	m.retryWG.Add(1)
	go func() {
		defer m.retryWG.Done()
		delay := m.pendingRetryBaseDelay
		for {
			timer := time.NewTimer(delay)
			select {
			case <-timer.C:
			case <-m.rootCtx.Done():
				timer.Stop()
				return
			}
			m.mu.Lock()
			task, ok := m.pending[id]
			m.mu.Unlock()
			if !ok {
				return
			}
			ctx, cancel := context.WithTimeout(m.rootCtx, m.persistAttemptTimeout)
			err := m.store.SaveTask(ctx, task)
			cancel()
			if err == nil {
				m.mu.Lock()
				delete(m.pending, id)
				m.mu.Unlock()
				return
			}
			if m.rootCtx.Err() != nil {
				return
			}
			delay *= 2
			if delay > m.pendingRetryMaxDelay {
				delay = m.pendingRetryMaxDelay
			}
		}
	}()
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
