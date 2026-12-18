package quality

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	iface "github.com/sumce/tunflow/internal/interface"
	"github.com/sumce/tunflow/internal/subscription"
)

type fakeSettings struct {
	mu     sync.Mutex
	values map[string]string
	getErr error
	setErr error
	sets   int
}

func newFakeSettings() *fakeSettings {
	return &fakeSettings{values: make(map[string]string)}
}

func (f *fakeSettings) GetSetting(_ context.Context, key string) (string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getErr != nil {
		return "", false, f.getErr
	}
	value, ok := f.values[key]
	return value, ok, nil
}

func (f *fakeSettings) SetSetting(_ context.Context, key, value string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.setErr != nil {
		return f.setErr
	}
	f.values[key] = value
	f.sets++
	return nil
}

func (f *fakeSettings) raw(key string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	value, ok := f.values[key]
	return value, ok
}

type fakeCatalog struct {
	mu       sync.Mutex
	nodes    map[string]subscription.Node
	delayFn  func(context.Context, string) (subscription.DelayResult, error)
	gets     int
	delayRun int
}

func (f *fakeCatalog) GetNode(_ context.Context, id string) (subscription.Node, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gets++
	node, ok := f.nodes[id]
	return node, ok, nil
}

func (f *fakeCatalog) TestNodeDelay(ctx context.Context, id string) (subscription.DelayResult, error) {
	f.mu.Lock()
	f.delayRun++
	delayFn := f.delayFn
	f.mu.Unlock()
	if delayFn != nil {
		return delayFn(ctx, id)
	}
	return subscription.DelayResult{NodeID: id, DelayMs: 42, TestedAt: time.Now()}, nil
}

func newFakeCatalog(ids ...string) *fakeCatalog {
	catalog := &fakeCatalog{nodes: make(map[string]subscription.Node)}
	for _, id := range ids {
		catalog.nodes[id] = subscription.Node{
			ID: id, Name: "Node " + id, Type: "trojan", Server: "203.0.113.10", Port: 443,
			Config: map[string]any{"type": "trojan"},
		}
	}
	return catalog
}

type fakeSpeed struct {
	mu    sync.Mutex
	fn    func(context.Context, subscription.Node, iface.SpeedTestOptions) (iface.SpeedTestResult, error)
	calls int
}

func (f *fakeSpeed) TestNodeSpeed(ctx context.Context, node subscription.Node, opts iface.SpeedTestOptions) (iface.SpeedTestResult, error) {
	f.mu.Lock()
	f.calls++
	fn := f.fn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, node, opts)
	}
	if opts.OnProgress != nil {
		opts.OnProgress(2048)
	}
	return iface.SpeedTestResult{Bytes: 2048, ElapsedMs: 200, TTFBMs: 30, BytesPerSecond: 10240}, nil
}

func (f *fakeSpeed) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func newTestService(t *testing.T, settings Settings, catalog Catalog, speed SpeedTester) *Service {
	t.Helper()
	service, err := New(context.Background(), Options{Catalog: catalog, Speed: speed, Settings: settings})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = service.Shutdown(ctx)
	})
	return service
}

func waitTerminal(t *testing.T, service *Service, id string) Task {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		task, ok := service.Get(id)
		if ok && task.State.Terminal() {
			return task
		}
		time.Sleep(time.Millisecond)
	}
	task, _ := service.Get(id)
	t.Fatalf("task %s did not finish: %+v", id, task)
	return Task{}
}

func TestStartDelaySuccessAndLatest(t *testing.T) {
	settings := newFakeSettings()
	catalog := newFakeCatalog("n1")
	service := newTestService(t, settings, catalog, &fakeSpeed{})

	started, created, err := service.Start(context.Background(), "n1", KindDelay)
	if err != nil || !created || started.Kind != KindDelay || started.NodeID != "n1" {
		t.Fatalf("Start = %+v, created=%v, err=%v", started, created, err)
	}
	finished := waitTerminal(t, service, started.ID)
	if finished.State != StateSucceeded || finished.ErrorCode != "" || finished.LatencyMs != 42 {
		t.Fatalf("finished = %+v", finished)
	}
	if finished.StartedAt == nil || finished.FinishedAt == nil || finished.FinishedAt.Before(*finished.StartedAt) {
		t.Fatalf("timestamps = started %v finished %v", finished.StartedAt, finished.FinishedAt)
	}
	latest, ok := service.Latest("n1", KindDelay)
	if !ok || latest.ID != started.ID || latest.LatencyMs != 42 {
		t.Fatalf("Latest = %+v, ok=%v", latest, ok)
	}
	if _, ok := service.Latest("n1", KindSpeed); ok {
		t.Fatal("delay result reported as speed result")
	}
	if results := service.LatestResults(); len(results) != 1 || results[0].Kind != KindDelay {
		t.Fatalf("LatestResults = %+v", results)
	}
	history := service.History(0)
	if len(history) != 1 || history[0].ID != started.ID {
		t.Fatalf("History = %+v", history)
	}
}

func TestSpeedTaskSuccessAndProgress(t *testing.T) {
	settings := newFakeSettings()
	catalog := newFakeCatalog("n1")
	var progress []int64
	speed := &fakeSpeed{fn: func(_ context.Context, _ subscription.Node, opts iface.SpeedTestOptions) (iface.SpeedTestResult, error) {
		opts.OnProgress(512)
		progress = append(progress, 512)
		opts.OnProgress(2048)
		progress = append(progress, 2048)
		return iface.SpeedTestResult{Bytes: 2048, ElapsedMs: 250, TTFBMs: 40, BytesPerSecond: 8192}, nil
	}}
	service := newTestService(t, settings, catalog, speed)
	started, created, err := service.Start(context.Background(), "n1", KindSpeed)
	if err != nil || !created || started.Kind != KindSpeed {
		t.Fatalf("Start = %+v, created=%v, err=%v", started, created, err)
	}
	finished := waitTerminal(t, service, started.ID)
	if finished.State != StateSucceeded || finished.ErrorCode != "" {
		t.Fatalf("finished = %+v", finished)
	}
	if finished.ProgressBytes != 2048 || finished.DownloadBytesPerSecond != 8192 ||
		finished.TTFBMs != 40 || finished.ElapsedMs != 250 || finished.LatencyMs != 0 {
		t.Fatalf("speed result fields = %+v", finished)
	}
	if len(progress) != 2 || progress[0] != 512 || progress[1] != 2048 {
		t.Fatalf("progress callbacks = %v", progress)
	}
	if len(service.History(0)) != 1 {
		t.Fatalf("History = %+v", service.History(0))
	}
	raw, ok := settings.raw(HistoryKey)
	if !ok {
		t.Fatal("history was not persisted")
	}
	var document persistedTasks
	if err := json.Unmarshal([]byte(raw), &document); err != nil {
		t.Fatalf("decode persisted history: %v", err)
	}
	if len(document.Tasks) != 1 || document.Tasks[0].ProgressBytes != 2048 || document.Tasks[0].DownloadBytesPerSecond != 8192 {
		t.Fatalf("persisted task = %+v", document.Tasks)
	}
}

func TestFailureErrorCodes(t *testing.T) {
	tests := []struct {
		name string
		kind Kind
		err  error
		want string
	}{
		{name: "delay timeout", kind: KindDelay, err: fmt.Errorf("wrapped: %w", subscription.ErrDelayTimeout), want: ErrorDelayTimeout},
		{name: "delay unavailable", kind: KindDelay, err: subscription.ErrDelayUnavailable, want: ErrorDelayUnavailable},
		{name: "delay failed", kind: KindDelay, err: subscription.ErrDelayFailed, want: ErrorDelayFailed},
		{name: "delay core missing", kind: KindDelay, err: subscription.ErrCoreNotPrepared, want: ErrorCoreNotPrepared},
		{name: "delay node deleted", kind: KindDelay, err: subscription.ErrNodeNotFound, want: ErrorNodeNotFound},
		{name: "speed timeout", kind: KindSpeed, err: fmt.Errorf("wrapped: %w", iface.ErrSpeedTimeout), want: ErrorSpeedTimeout},
		{name: "speed unavailable", kind: KindSpeed, err: iface.ErrSpeedUnavailable, want: ErrorSpeedUnavailable},
		{name: "speed failed", kind: KindSpeed, err: errors.New("probe failed"), want: ErrorSpeedFailed},
		{name: "speed core missing", kind: KindSpeed, err: subscription.ErrCoreNotPrepared, want: ErrorCoreNotPrepared},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			catalog := newFakeCatalog("n1")
			if test.kind == KindDelay {
				catalog.delayFn = func(context.Context, string) (subscription.DelayResult, error) {
					return subscription.DelayResult{}, test.err
				}
			}
			speed := &fakeSpeed{fn: func(context.Context, subscription.Node, iface.SpeedTestOptions) (iface.SpeedTestResult, error) {
				return iface.SpeedTestResult{}, test.err
			}}
			service := newTestService(t, newFakeSettings(), catalog, speed)
			started, _, err := service.Start(context.Background(), "n1", test.kind)
			if err != nil {
				t.Fatalf("Start: %v", err)
			}
			finished := waitTerminal(t, service, started.ID)
			if finished.State != StateFailed || finished.ErrorCode != test.want {
				t.Fatalf("finished = %+v, want failed/%s", finished, test.want)
			}
			if finished.FinishedAt == nil {
				t.Fatal("failed task has no finishedAt")
			}
		})
	}
}

func TestStartRejectsInvalidKindAndMissingNode(t *testing.T) {
	settings := newFakeSettings()
	service := newTestService(t, settings, newFakeCatalog("n1"), &fakeSpeed{})
	if _, _, err := service.Start(context.Background(), "n1", Kind("other")); !errors.Is(err, ErrInvalidKind) {
		t.Fatalf("invalid kind error = %v", err)
	}
	if _, _, err := service.Start(context.Background(), "missing", KindDelay); !errors.Is(err, ErrNodeNotFound) {
		t.Fatalf("missing node error = %v", err)
	}
	if len(service.History(0)) != 0 {
		t.Fatalf("rejected starts created history: %+v", service.History(0))
	}
	if _, err := service.Cancel(context.Background(), "missing"); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("missing task cancel error = %v", err)
	}
}

func TestIdempotentAndSingleWorker(t *testing.T) {
	settings := newFakeSettings()
	catalog := newFakeCatalog("n1", "n2")
	release := make(chan struct{})
	started := make(chan string, 4)
	var mu sync.Mutex
	active, maxActive := 0, 0
	speed := &fakeSpeed{fn: func(ctx context.Context, node subscription.Node, opts iface.SpeedTestOptions) (iface.SpeedTestResult, error) {
		mu.Lock()
		active++
		if active > maxActive {
			maxActive = active
		}
		mu.Unlock()
		started <- node.ID
		select {
		case <-release:
		case <-ctx.Done():
			mu.Lock()
			active--
			mu.Unlock()
			return iface.SpeedTestResult{}, ctx.Err()
		}
		mu.Lock()
		active--
		mu.Unlock()
		if opts.OnProgress != nil {
			opts.OnProgress(64)
		}
		return iface.SpeedTestResult{Bytes: 64, ElapsedMs: 10, TTFBMs: 5, BytesPerSecond: 640}, nil
	}}
	service := newTestService(t, settings, catalog, speed)

	first, created, err := service.Start(context.Background(), "n1", KindSpeed)
	if err != nil || !created {
		t.Fatalf("first Start = %+v, %v, %v", first, created, err)
	}
	if got := <-started; got != "n1" {
		t.Fatalf("started node = %q", got)
	}
	again, created, err := service.Start(context.Background(), "n1", KindSpeed)
	if err != nil || created || again.ID != first.ID {
		t.Fatalf("idempotent Start = %+v, created=%v, err=%v", again, created, err)
	}
	delayTask, created, err := service.Start(context.Background(), "n1", KindDelay)
	if err != nil || !created {
		t.Fatalf("delay Start = %+v, %v, %v", delayTask, created, err)
	}
	delayAgain, created, err := service.Start(context.Background(), "n1", KindDelay)
	if err != nil || created || delayAgain.ID != delayTask.ID {
		t.Fatalf("idempotent delay Start = %+v, %v, %v", delayAgain, created, err)
	}
	second, created, err := service.Start(context.Background(), "n2", KindSpeed)
	if err != nil || !created {
		t.Fatalf("second Start = %+v, %v, %v", second, created, err)
	}
	select {
	case got := <-started:
		t.Fatalf("second speed task started concurrently for %s", got)
	case <-time.After(30 * time.Millisecond):
	}
	close(release)
	if done := waitTerminal(t, service, first.ID); done.State != StateSucceeded {
		t.Fatalf("first finished = %+v", done)
	}
	if done := waitTerminal(t, service, delayTask.ID); done.State != StateSucceeded || done.LatencyMs != 42 {
		t.Fatalf("delay finished = %+v", done)
	}
	if done := waitTerminal(t, service, second.ID); done.State != StateSucceeded {
		t.Fatalf("second finished = %+v", done)
	}
	mu.Lock()
	if maxActive != 1 {
		t.Fatalf("max concurrent speed probes = %d, want 1", maxActive)
	}
	mu.Unlock()

	after, created, err := service.Start(context.Background(), "n1", KindSpeed)
	if err != nil || !created || after.ID == first.ID {
		t.Fatalf("new task after terminal = %+v, created=%v, err=%v", after, created, err)
	}
	waitTerminal(t, service, after.ID)
}

func TestCancelRunningAndQueued(t *testing.T) {
	settings := newFakeSettings()
	catalog := newFakeCatalog("n1", "n2")
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	observed := make(chan struct{}, 1)
	var mu sync.Mutex
	calls := 0
	speed := &fakeSpeed{fn: func(ctx context.Context, node subscription.Node, opts iface.SpeedTestOptions) (iface.SpeedTestResult, error) {
		mu.Lock()
		calls++
		call := calls
		mu.Unlock()
		if call == 1 {
			started <- struct{}{}
			<-ctx.Done()
			observed <- struct{}{}
			return iface.SpeedTestResult{}, ctx.Err()
		}
		select {
		case <-release:
		case <-ctx.Done():
			return iface.SpeedTestResult{}, ctx.Err()
		}
		return iface.SpeedTestResult{Bytes: 10, ElapsedMs: 1, TTFBMs: 1, BytesPerSecond: 10}, nil
	}}
	service := newTestService(t, settings, catalog, speed)

	running, _, err := service.Start(context.Background(), "n1", KindSpeed)
	if err != nil {
		t.Fatalf("Start running: %v", err)
	}
	<-started
	canceled, err := service.Cancel(context.Background(), running.ID)
	if err != nil || canceled.State != StateCanceled || canceled.ErrorCode != ErrorCanceled || canceled.FinishedAt == nil {
		t.Fatalf("Cancel running = %+v, %v", canceled, err)
	}
	select {
	case <-observed:
	case <-time.After(2 * time.Second):
		t.Fatal("speed probe did not observe context cancellation")
	}
	again, err := service.Cancel(context.Background(), running.ID)
	if err != nil || again.State != StateCanceled || again.ID != running.ID {
		t.Fatalf("repeated Cancel = %+v, %v", again, err)
	}

	blocking, _, err := service.Start(context.Background(), "n1", KindSpeed)
	if err != nil {
		t.Fatalf("Start blocking: %v", err)
	}
	// Wait until the worker has started the second call (which blocks on release).
	deadline := time.Now().Add(2 * time.Second)
	for {
		task, _ := service.Get(blocking.ID)
		if task.State == StateRunning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("second task did not start: %+v", task)
		}
		time.Sleep(time.Millisecond)
	}
	queued, _, err := service.Start(context.Background(), "n2", KindSpeed)
	if err != nil {
		t.Fatalf("Start queued: %v", err)
	}
	queuedCanceled, err := service.Cancel(context.Background(), queued.ID)
	if err != nil || queuedCanceled.State != StateCanceled || queuedCanceled.ErrorCode != ErrorCanceled {
		t.Fatalf("Cancel queued = %+v, %v", queuedCanceled, err)
	}
	mu.Lock()
	if calls != 2 {
		t.Fatalf("speed calls after queued cancel = %d, want 2", calls)
	}
	mu.Unlock()
	close(release)
	if done := waitTerminal(t, service, blocking.ID); done.State != StateSucceeded {
		t.Fatalf("blocking task finished = %+v", done)
	}
}

func TestShutdownMarksUnfinishedInterrupted(t *testing.T) {
	settings := newFakeSettings()
	catalog := newFakeCatalog("n1", "n2")
	started := make(chan struct{}, 1)
	speed := &fakeSpeed{fn: func(ctx context.Context, _ subscription.Node, _ iface.SpeedTestOptions) (iface.SpeedTestResult, error) {
		started <- struct{}{}
		<-ctx.Done()
		return iface.SpeedTestResult{}, ctx.Err()
	}}
	service := newTestService(t, settings, catalog, speed)

	running, _, err := service.Start(context.Background(), "n1", KindSpeed)
	if err != nil {
		t.Fatalf("Start running: %v", err)
	}
	<-started
	queued, _, err := service.Start(context.Background(), "n2", KindDelay)
	if err != nil {
		t.Fatalf("Start queued: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := service.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if _, _, err := service.Start(context.Background(), "n1", KindSpeed); !errors.Is(err, ErrServiceClosed) {
		t.Fatalf("Start after Shutdown error = %v", err)
	}
	for _, id := range []string{running.ID, queued.ID} {
		task, ok := service.Get(id)
		if !ok || task.State != StateFailed || task.ErrorCode != ErrorInterrupted || task.FinishedAt == nil {
			t.Fatalf("task %s after Shutdown = %+v, ok=%v", id, task, ok)
		}
	}
	if len(service.History(0)) != 2 {
		t.Fatalf("history after Shutdown = %+v", service.History(0))
	}
	// A fresh service reads the same history without re-running old tasks.
	restarted := newTestService(t, settings, newFakeCatalog("n1", "n2"), &fakeSpeed{})
	if got := restarted.History(0); len(got) != 2 {
		t.Fatalf("history after restart = %+v", got)
	}
}

func TestRecoveryMarksPersistedActiveTasksInterrupted(t *testing.T) {
	settings := newFakeSettings()
	created := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	started := created.Add(time.Second)
	document := persistedTasks{Version: 1, Tasks: []Task{
		{ID: "old-success", NodeID: "n1", Kind: KindDelay, State: StateSucceeded, LatencyMs: 77, CreatedAt: created, UpdatedAt: created.Add(2 * time.Second), StartedAt: &started, FinishedAt: ptrTime(created.Add(2 * time.Second))},
		{ID: "old-running", NodeID: "n1", Kind: KindSpeed, State: StateRunning, ProgressBytes: 123, CreatedAt: created.Add(time.Second), UpdatedAt: created.Add(2 * time.Second), StartedAt: &started},
		{ID: "old-queued", NodeID: "n2", Kind: KindDelay, State: StateQueued, CreatedAt: created.Add(3 * time.Second), UpdatedAt: created.Add(3 * time.Second)},
	}}
	raw, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("marshal fixture: %v", err)
	}
	settings.values[HistoryKey] = string(raw)
	now := time.Date(2026, 12, 18, 11, 0, 0, 0, time.UTC)
	service, err := New(context.Background(), Options{
		Catalog: newFakeCatalog("n1", "n2"), Speed: &fakeSpeed{}, Settings: settings,
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = service.Shutdown(ctx)
	})
	history := service.History(0)
	if len(history) != 3 {
		t.Fatalf("history after recovery = %+v", history)
	}
	byID := make(map[string]Task)
	for _, task := range history {
		byID[task.ID] = task
	}
	if got := byID["old-success"]; got.State != StateSucceeded || got.LatencyMs != 77 || got.ErrorCode != "" {
		t.Fatalf("completed task changed: %+v", got)
	}
	for _, id := range []string{"old-running", "old-queued"} {
		got := byID[id]
		if got.State != StateFailed || got.ErrorCode != ErrorInterrupted || got.FinishedAt == nil {
			t.Fatalf("recovered task %s = %+v", id, got)
		}
		if !got.FinishedAt.Equal(now) || !got.UpdatedAt.Equal(now) {
			t.Fatalf("recovered timestamps for %s = %v / %v", id, got.FinishedAt, got.UpdatedAt)
		}
	}
	if byID["old-running"].ProgressBytes != 123 {
		t.Fatalf("recovered progress was lost: %+v", byID["old-running"])
	}
	savedRaw, ok := settings.raw(HistoryKey)
	if !ok {
		t.Fatal("recovered history missing from settings")
	}
	var saved persistedTasks
	if err := json.Unmarshal([]byte(savedRaw), &saved); err != nil {
		t.Fatalf("decode recovered history: %v", err)
	}
	for _, task := range saved.Tasks {
		if task.ID == "old-running" || task.ID == "old-queued" {
			if task.State != StateFailed || task.ErrorCode != ErrorInterrupted {
				t.Fatalf("persisted recovery for %s = %+v", task.ID, task)
			}
		}
	}
}

func TestHistoryPersistenceRoundTripAndLimit(t *testing.T) {
	settings := newFakeSettings()
	service, err := New(context.Background(), Options{
		Catalog: newFakeCatalog("n1"), Speed: &fakeSpeed{}, Settings: settings,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	lastID := ""
	for i := 0; i < MaxHistory+5; i++ {
		task, created, err := service.Start(context.Background(), "n1", KindSpeed)
		if err != nil || !created {
			t.Fatalf("Start %d = %+v, created=%v, err=%v", i, task, created, err)
		}
		lastID = task.ID
		waitTerminal(t, service, task.ID)
	}
	history := service.History(0)
	if len(history) != MaxHistory {
		t.Fatalf("history length = %d, want %d", len(history), MaxHistory)
	}
	if history[0].ID != lastID {
		t.Fatalf("newest history = %s, want %s", history[0].ID, lastID)
	}
	if len(service.History(5)) != 5 {
		t.Fatalf("limited history = %+v", service.History(5))
	}
	if latest, ok := service.Latest("n1", KindSpeed); !ok || latest.ID != lastID {
		t.Fatalf("Latest = %+v, ok=%v", latest, ok)
	}
	if _, ok := service.Get(history[len(history)-1].ID); !ok {
		t.Fatal("oldest retained history task is not queryable")
	}
	raw, ok := settings.raw(HistoryKey)
	if !ok {
		t.Fatal("history was not persisted")
	}
	var document persistedTasks
	if err := json.Unmarshal([]byte(raw), &document); err != nil {
		t.Fatalf("decode persisted history: %v", err)
	}
	if len(document.Tasks) != MaxHistory {
		t.Fatalf("persisted tasks = %d, want %d", len(document.Tasks), MaxHistory)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := service.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	restarted, err := New(context.Background(), Options{
		Catalog: newFakeCatalog("n1"), Speed: &fakeSpeed{}, Settings: settings,
	})
	if err != nil {
		t.Fatalf("restart New: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = restarted.Shutdown(ctx)
	}()
	if got := restarted.History(0); len(got) != MaxHistory || got[0].ID != lastID {
		t.Fatalf("restarted history = %d entries, newest=%v", len(got), got[0].ID)
	}
	if latest, ok := restarted.Latest("n1", KindSpeed); !ok || latest.ID != lastID {
		t.Fatalf("restarted Latest = %+v, ok=%v", latest, ok)
	}
}

func TestStartPersistenceFailureLeavesNoTask(t *testing.T) {
	settings := newFakeSettings()
	settings.setErr = errors.New("database unavailable")
	service := newTestService(t, settings, newFakeCatalog("n1"), &fakeSpeed{})
	if _, _, err := service.Start(context.Background(), "n1", KindDelay); err == nil {
		t.Fatal("Start succeeded while persistence failed")
	}
	if len(service.History(0)) != 0 {
		t.Fatalf("failed persistence left history: %+v", service.History(0))
	}
	settings.setErr = nil
	if _, created, err := service.Start(context.Background(), "n1", KindDelay); err != nil || !created {
		t.Fatalf("Start after persistence recovery: created=%v err=%v", created, err)
	}
}

func ptrTime(value time.Time) *time.Time { return &value }
