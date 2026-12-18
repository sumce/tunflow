package quality

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	iface "github.com/sumce/tunflow/internal/interface"
	"github.com/sumce/tunflow/internal/subscription"
)

type taskRecord struct {
	task   Task
	cancel context.CancelFunc
	done   chan struct{}
}

// Service owns the bounded task history and the single background worker.
// Its mutex protects tasks, history, queue and lifecycle flags. Probe work is
// always performed with the mutex released.
type Service struct {
	catalog  Catalog
	speed    SpeedTester
	settings Settings
	now      func() time.Time

	mu           sync.Mutex
	tasks        map[string]*taskRecord
	history      []Task
	queue        []string
	shuttingDown bool
	closed       bool

	baseCtx    context.Context
	baseCancel context.CancelFunc
	wake       chan struct{}
	stopCh     chan struct{}
	wg         sync.WaitGroup
}

// New loads persisted tasks, marks any task that was queued or running when
// the controller stopped as failed/interrupted, normalizes bounded history and
// starts the single worker goroutine. ctx bounds only startup recovery.
func New(ctx context.Context, opts Options) (*Service, error) {
	if opts.Catalog == nil || opts.Speed == nil || opts.Settings == nil {
		return nil, errors.New("quality: catalog, speed tester and settings are required")
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	baseCtx, baseCancel := context.WithCancel(context.Background())
	service := &Service{
		catalog:    opts.Catalog,
		speed:      opts.Speed,
		settings:   opts.Settings,
		now:        now,
		tasks:      make(map[string]*taskRecord),
		baseCtx:    baseCtx,
		baseCancel: baseCancel,
		wake:       make(chan struct{}, 1),
		stopCh:     make(chan struct{}),
	}

	raw, exists, err := opts.Settings.GetSetting(ctx, HistoryKey)
	if err != nil {
		baseCancel()
		return nil, fmt.Errorf("quality: load task history: %w", err)
	}
	if exists && strings.TrimSpace(raw) != "" {
		var document persistedTasks
		if err := json.Unmarshal([]byte(raw), &document); err != nil {
			baseCancel()
			return nil, fmt.Errorf("quality: decode task history: %w", err)
		}
		if document.Version != 0 && document.Version != 1 {
			baseCancel()
			return nil, fmt.Errorf("quality: unsupported task history version %d", document.Version)
		}
		recoveredAt := now().UTC()
		changed := document.Version != 1
		seen := make(map[string]bool)
		for _, persisted := range document.Tasks {
			if persisted.ID == "" || !persisted.Kind.Valid() {
				changed = true
				continue
			}
			if seen[persisted.ID] {
				changed = true
				continue
			}
			seen[persisted.ID] = true
			task := copyTask(persisted)
			if task.State == StateQueued || task.State == StateRunning {
				task.State = StateFailed
				task.ErrorCode = ErrorInterrupted
				task.FinishedAt = &recoveredAt
				task.UpdatedAt = recoveredAt
				changed = true
			}
			// A persisted active task is the only way a task can survive a
			// restart; after recovery every accepted record is terminal.
			if !task.State.Terminal() {
				task.State = StateFailed
				task.ErrorCode = ErrorInterrupted
				task.FinishedAt = &recoveredAt
				task.UpdatedAt = recoveredAt
				changed = true
			}
			record := &taskRecord{task: task, done: make(chan struct{})}
			close(record.done)
			service.tasks[task.ID] = record
			service.history = append(service.history, copyTask(task))
		}
		sortHistory(service.history)
		if len(service.history) > MaxHistory {
			changed = true
			dropped := service.history[MaxHistory:]
			service.history = service.history[:MaxHistory]
			for _, task := range dropped {
				delete(service.tasks, task.ID)
			}
		}
		if changed {
			service.mu.Lock()
			err = service.persistLocked()
			service.mu.Unlock()
			if err != nil {
				baseCancel()
				return nil, err
			}
		}
	}

	service.wg.Add(1)
	go service.worker()
	return service, nil
}

type persistedTasks struct {
	Version int    `json:"version"`
	Tasks   []Task `json:"tasks"`
}

// Start queues one node/kind measurement. When a queued or running task with
// the same node and kind already exists, Start returns that task and
// created=false without adding another queue entry. Task contexts do not
// inherit ctx or the HTTP request lifecycle.
func (s *Service) Start(ctx context.Context, nodeID string, kind Kind) (Task, bool, error) {
	if !kind.Valid() {
		return Task{}, false, ErrInvalidKind
	}
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		return Task{}, false, ErrNodeNotFound
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return Task{}, false, ErrServiceClosed
	}
	if existing := s.activeTaskLocked(nodeID, kind); existing != nil {
		task := copyTask(existing.task)
		s.mu.Unlock()
		return task, false, nil
	}
	s.mu.Unlock()

	// Validate the node outside the service lock. A fake or real catalog may
	// read SQLite, and we must not block task snapshots while doing so.
	if _, ok, err := s.catalog.GetNode(ctx, nodeID); err != nil {
		return Task{}, false, fmt.Errorf("quality: lookup node: %w", err)
	} else if !ok {
		return Task{}, false, ErrNodeNotFound
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Task{}, false, ErrServiceClosed
	}
	// Two concurrent Start calls may both pass the first check. Re-check under
	// the lock so only one queued task exists for the same node and kind.
	if existing := s.activeTaskLocked(nodeID, kind); existing != nil {
		return copyTask(existing.task), false, nil
	}
	id, err := newTaskID()
	if err != nil {
		return Task{}, false, fmt.Errorf("quality: create task id: %w", err)
	}
	now := s.now().UTC()
	record := &taskRecord{
		task: Task{
			ID:        id,
			NodeID:    nodeID,
			Kind:      kind,
			State:     StateQueued,
			CreatedAt: now,
			UpdatedAt: now,
		},
		done: make(chan struct{}),
	}
	s.tasks[id] = record
	s.queue = append(s.queue, id)
	if err := s.persistLocked(); err != nil {
		delete(s.tasks, id)
		s.removeQueuedLocked(id)
		return Task{}, false, err
	}
	s.signal()
	return copyTask(record.task), true, nil
}

// Get returns one known task, including terminal history.
func (s *Service) Get(id string) (Task, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if record := s.tasks[id]; record != nil {
		return copyTask(record.task), true
	}
	return s.historyTaskLocked(id)
}

// Cancel requests cancellation through the task context and waits until the
// task is terminal or ctx ends. Queued tasks become canceled immediately. A
// terminal task is returned unchanged, making repeated Cancel calls idempotent.
func (s *Service) Cancel(ctx context.Context, id string) (Task, error) {
	if id == "" {
		return Task{}, ErrTaskNotFound
	}
	s.mu.Lock()
	record := s.tasks[id]
	if record == nil {
		task, ok := s.historyTaskLocked(id)
		s.mu.Unlock()
		if !ok {
			return Task{}, ErrTaskNotFound
		}
		return task, nil
	}
	if record.task.State.Terminal() {
		task := copyTask(record.task)
		s.mu.Unlock()
		return task, nil
	}
	if record.task.State == StateQueued {
		now := s.now().UTC()
		s.terminalizeLocked(record, StateCanceled, ErrorCanceled, now)
		s.removeQueuedLocked(id)
		_ = s.persistLocked()
		task := copyTask(record.task)
		s.mu.Unlock()
		return task, nil
	}
	cancel := record.cancel
	done := record.done
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	select {
	case <-done:
		task, _ := s.Get(id)
		return task, nil
	case <-ctx.Done():
		task, _ := s.Get(id)
		return task, ctx.Err()
	}
}

// History lists completed tasks newest first. limit <= 0 returns all retained
// entries (never more than MaxHistory).
func (s *Service) History(limit int) []Task {
	s.mu.Lock()
	defer s.mu.Unlock()
	count := len(s.history)
	if limit > 0 && limit < count {
		count = limit
	}
	result := make([]Task, 0, count)
	for i := 0; i < count; i++ {
		result = append(result, copyTask(s.history[i]))
	}
	return result
}

// Latest returns the newest terminal result for one node and kind.
func (s *Service) Latest(nodeID string, kind Kind) (Task, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, task := range s.history {
		if task.NodeID == nodeID && task.Kind == kind {
			return copyTask(task), true
		}
	}
	return Task{}, false
}

// LatestResults returns at most one newest terminal task for every node/kind
// pair present in history, ordered newest first.
func (s *Service) LatestResults() []Task {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := make(map[string]bool)
	result := make([]Task, 0)
	for _, task := range s.history {
		key := task.NodeID + "\x00" + string(task.Kind)
		if seen[key] {
			continue
		}
		seen[key] = true
		result = append(result, copyTask(task))
	}
	return result
}

// Active returns all queued and running tasks, running first and then oldest
// first. It is intended for an API list view; completed tasks are in History.
func (s *Service) Active() []Task {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := make([]Task, 0)
	for _, record := range s.tasks {
		if record.task.State.Active() {
			result = append(result, copyTask(record.task))
		}
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].State != result[j].State {
			return result[i].State == StateRunning
		}
		if !result[i].CreatedAt.Equal(result[j].CreatedAt) {
			return result[i].CreatedAt.Before(result[j].CreatedAt)
		}
		return result[i].ID < result[j].ID
	})
	return result
}

// Shutdown stops accepting starts, cancels running probes and marks queued or
// running tasks as failed/interrupted before waiting for the worker. The wait
// is bounded by ctx; a task already terminal is left untouched.
func (s *Service) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		s.shuttingDown = true
		close(s.stopCh)
		var queued []*taskRecord
		for _, record := range s.tasks {
			switch record.task.State {
			case StateQueued:
				queued = append(queued, record)
			}
		}
		now := s.now().UTC()
		for _, record := range queued {
			s.terminalizeLocked(record, StateFailed, ErrorInterrupted, now)
		}
		s.queue = nil
		// Persist the current state now (running tasks are canceled below).
		// The worker persists each final interrupted/canceled transition.
		_ = s.persistLocked()
		s.mu.Unlock()
		// All running task contexts derive from baseCtx, so one cancellation
		// waits for the worker to record them as failed/interrupted.
		s.baseCancel()
	} else {
		s.mu.Unlock()
	}
	return s.wait(ctx)
}

func (s *Service) wait(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) activeTaskLocked(nodeID string, kind Kind) *taskRecord {
	for _, record := range s.tasks {
		if record.task.NodeID == nodeID && record.task.Kind == kind && record.task.State.Active() {
			return record
		}
	}
	return nil
}

func (s *Service) historyTaskLocked(id string) (Task, bool) {
	for _, task := range s.history {
		if task.ID == id {
			return copyTask(task), true
		}
	}
	return Task{}, false
}

func (s *Service) removeQueuedLocked(id string) {
	for i, candidate := range s.queue {
		if candidate == id {
			s.queue = append(s.queue[:i], s.queue[i+1:]...)
			return
		}
	}
}

func (s *Service) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Service) worker() {
	defer s.wg.Done()
	for {
		id, ctx, ok := s.dequeue()
		if ok {
			s.execute(id, ctx)
			continue
		}
		select {
		case <-s.wake:
		case <-s.stopCh:
			return
		}
	}
}

func (s *Service) dequeue() (string, context.Context, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.shuttingDown {
		return "", nil, false
	}
	for len(s.queue) > 0 {
		id := s.queue[0]
		s.queue = s.queue[1:]
		record := s.tasks[id]
		if record == nil || record.task.State != StateQueued {
			continue
		}
		now := s.now().UTC()
		record.task.State = StateRunning
		record.task.StartedAt = &now
		record.task.UpdatedAt = now
		ctx, cancel := context.WithCancel(s.baseCtx)
		record.cancel = cancel
		// State transitions are persisted; progress is memory-only.
		_ = s.persistLocked()
		return id, ctx, true
	}
	return "", nil, false
}

func (s *Service) execute(id string, ctx context.Context) {
	s.mu.Lock()
	record := s.tasks[id]
	if record == nil || record.task.State != StateRunning {
		s.mu.Unlock()
		return
	}
	nodeID := record.task.NodeID
	kind := record.task.Kind
	s.mu.Unlock()

	var (
		state       State
		code        string
		latency     int
		speedResult iface.SpeedTestResult
	)
	switch kind {
	case KindDelay:
		result, err := s.catalog.TestNodeDelay(ctx, nodeID)
		if err == nil {
			latency = result.DelayMs
		}
		state, code = s.outcome(ctx, kind, err)
	case KindSpeed:
		node, ok, err := s.catalog.GetNode(ctx, nodeID)
		if err == nil && !ok {
			err = subscription.ErrNodeNotFound
		}
		if err == nil {
			speedResult, err = s.speed.TestNodeSpeed(ctx, node, iface.SpeedTestOptions{
				OnProgress: func(bytes int64) {
					s.setProgress(id, bytes)
				},
			})
		}
		state, code = s.outcome(ctx, kind, err)
	default:
		state, code = StateFailed, ErrorTimeout
	}
	s.finishTask(id, state, code, latency, speedResult)
}

func (s *Service) setProgress(id string, bytes int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record := s.tasks[id]
	if record == nil || record.task.State != StateRunning || bytes <= record.task.ProgressBytes {
		return
	}
	record.task.ProgressBytes = bytes
}

func (s *Service) outcome(ctx context.Context, kind Kind, err error) (State, string) {
	s.mu.Lock()
	shuttingDown := s.shuttingDown
	s.mu.Unlock()
	if ctx.Err() != nil || shuttingDown {
		if shuttingDown {
			return StateFailed, ErrorInterrupted
		}
		return StateCanceled, ErrorCanceled
	}
	if err == nil {
		return StateSucceeded, ""
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, iface.ErrSpeedCanceled) {
		return StateCanceled, ErrorCanceled
	}
	switch kind {
	case KindDelay:
		switch {
		case errors.Is(err, subscription.ErrNodeNotFound):
			return StateFailed, ErrorNodeNotFound
		case errors.Is(err, subscription.ErrCoreNotPrepared):
			return StateFailed, ErrorCoreNotPrepared
		case errors.Is(err, subscription.ErrDelayTimeout):
			return StateFailed, ErrorDelayTimeout
		case errors.Is(err, subscription.ErrDelayUnavailable):
			return StateFailed, ErrorDelayUnavailable
		case errors.Is(err, context.DeadlineExceeded):
			return StateFailed, ErrorTimeout
		default:
			return StateFailed, ErrorDelayFailed
		}
	case KindSpeed:
		switch {
		case errors.Is(err, iface.ErrSpeedTimeout):
			return StateFailed, ErrorSpeedTimeout
		case errors.Is(err, iface.ErrSpeedUnavailable):
			return StateFailed, ErrorSpeedUnavailable
		case errors.Is(err, subscription.ErrCoreNotPrepared), errors.Is(err, iface.ErrCoreNotReady):
			return StateFailed, ErrorCoreNotPrepared
		case errors.Is(err, subscription.ErrNodeNotFound):
			return StateFailed, ErrorNodeNotFound
		case errors.Is(err, context.DeadlineExceeded):
			return StateFailed, ErrorTimeout
		default:
			return StateFailed, ErrorSpeedFailed
		}
	default:
		return StateFailed, ErrorSpeedFailed
	}
}

func (s *Service) finishTask(id string, state State, code string, latency int, speedResult iface.SpeedTestResult) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record := s.tasks[id]
	if record == nil || record.task.State.Terminal() {
		return
	}
	now := s.now().UTC()
	switch record.task.Kind {
	case KindDelay:
		if state == StateSucceeded {
			record.task.LatencyMs = latency
		}
		if record.task.StartedAt != nil {
			elapsed := now.Sub(*record.task.StartedAt).Milliseconds()
			if elapsed > 0 {
				record.task.ElapsedMs = elapsed
			}
		}
	case KindSpeed:
		if speedResult.Bytes > record.task.ProgressBytes {
			record.task.ProgressBytes = speedResult.Bytes
		}
		if state == StateSucceeded {
			record.task.TTFBMs = speedResult.TTFBMs
			record.task.ElapsedMs = speedResult.ElapsedMs
			record.task.DownloadBytesPerSecond = speedResult.BytesPerSecond
		}
	}
	record.task.State = state
	record.task.ErrorCode = code
	record.task.FinishedAt = &now
	record.task.UpdatedAt = now
	record.cancel = nil
	close(record.done)
	s.appendHistoryLocked(copyTask(record.task))
	_ = s.persistLocked()
}

func (s *Service) terminalizeLocked(record *taskRecord, state State, code string, now time.Time) {
	if record.task.State.Terminal() {
		return
	}
	record.task.State = state
	record.task.ErrorCode = code
	record.task.FinishedAt = &now
	record.task.UpdatedAt = now
	record.cancel = nil
	close(record.done)
	s.appendHistoryLocked(copyTask(record.task))
}

func (s *Service) appendHistoryLocked(task Task) {
	s.history = append([]Task{task}, s.history...)
	if len(s.history) <= MaxHistory {
		return
	}
	dropped := s.history[MaxHistory:]
	s.history = s.history[:MaxHistory]
	for _, old := range dropped {
		if record := s.tasks[old.ID]; record != nil && record.task.State.Terminal() {
			delete(s.tasks, old.ID)
		}
	}
}

func (s *Service) persistLocked() error {
	active := make([]Task, 0)
	for _, record := range s.tasks {
		if record.task.State == StateQueued || record.task.State == StateRunning {
			active = append(active, copyTask(record.task))
		}
	}
	sort.Slice(active, func(i, j int) bool {
		if active[i].State != active[j].State {
			return active[i].State == StateRunning
		}
		if !active[i].CreatedAt.Equal(active[j].CreatedAt) {
			return active[i].CreatedAt.Before(active[j].CreatedAt)
		}
		return active[i].ID < active[j].ID
	})
	if len(active) > MaxHistory {
		active = active[:MaxHistory]
	}
	tasks := make([]Task, 0, MaxHistory)
	tasks = append(tasks, active...)
	for i := 0; i < len(s.history) && len(tasks) < MaxHistory; i++ {
		tasks = append(tasks, copyTask(s.history[i]))
	}
	document := persistedTasks{Version: 1, Tasks: tasks}
	encoded, err := json.Marshal(document)
	if err != nil {
		return fmt.Errorf("quality: encode task history: %w", err)
	}
	saveCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.settings.SetSetting(saveCtx, HistoryKey, string(encoded)); err != nil {
		return fmt.Errorf("quality: save task history: %w", err)
	}
	return nil
}

func newTaskID() (string, error) {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return "qt_" + hex.EncodeToString(raw[:]), nil
}

func sortHistory(history []Task) {
	sort.SliceStable(history, func(i, j int) bool {
		left, right := taskCompletionTime(history[i]), taskCompletionTime(history[j])
		if !left.Equal(right) {
			return left.After(right)
		}
		if !history[i].CreatedAt.Equal(history[j].CreatedAt) {
			return history[i].CreatedAt.After(history[j].CreatedAt)
		}
		return history[i].ID > history[j].ID
	})
}

func taskCompletionTime(task Task) time.Time {
	if task.FinishedAt != nil {
		return *task.FinishedAt
	}
	return task.UpdatedAt
}
