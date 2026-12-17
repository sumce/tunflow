package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

const mgrTestVersion = "v1.19.35"

func mgrTestRelease(version, arch string) Release {
	name := "mihomo-linux-" + arch + "-" + version + ".gz"
	if arch == ArchAMD64 {
		name = "mihomo-linux-amd64-compatible-" + version + ".gz"
	}
	return Release{
		Version:     version,
		OS:          TargetOS,
		Arch:        arch,
		AssetName:   name,
		SizeBytes:   1000,
		SHA256:      strings.Repeat("a", 64),
		DownloadURL: OfficialDownloadBaseURL + "/" + version + "/" + name,
	}
}

func mgrTestCloneTask(t DownloadTask) DownloadTask {
	c := t
	if t.BytesTotal != nil {
		v := *t.BytesTotal
		c.BytesTotal = &v
	}
	if t.CompletedAt != nil {
		v := *t.CompletedAt
		c.CompletedAt = &v
	}
	return c
}

type mgrTestClock struct {
	mu      sync.Mutex
	current time.Time
}

func newMgrTestClock() *mgrTestClock {
	return &mgrTestClock{current: time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)}
}

func (c *mgrTestClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.current = c.current.Add(time.Second)
	return c.current
}

func mgrTestIDs() func() (string, error) {
	var mu sync.Mutex
	n := 0
	return func() (string, error) {
		mu.Lock()
		defer mu.Unlock()
		n++
		return fmt.Sprintf("dl_test_%d", n), nil
	}
}

type mgrTestStore struct {
	mu          sync.Mutex
	tasks       map[string]DownloadTask
	states      map[string][]TaskState
	saves       int
	artifacts   map[string]Artifact
	committed   []Artifact
	stagingDir  string
	stagingSeq  int
	staged      map[string]bool
	discarded   []string
	recovered   bool
	interrupted int

	saveErr           error
	getArtifactErr    error
	listTasksErr      error
	prepareErr        error
	commitErr         error
	failSaveState     TaskState
	failSaveRemaining int

	listTasksHook func()
}

func newMgrTestStore(t *testing.T) *mgrTestStore {
	t.Helper()
	return &mgrTestStore{
		tasks:      make(map[string]DownloadTask),
		states:     make(map[string][]TaskState),
		artifacts:  make(map[string]Artifact),
		stagingDir: t.TempDir(),
		staged:     make(map[string]bool),
	}
}

func mgrTestArtifactKey(version, arch string) string {
	return version + "\x00" + arch
}

func (s *mgrTestStore) SaveTask(_ context.Context, task DownloadTask) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.saveErr != nil {
		return s.saveErr
	}
	if s.failSaveState != "" && task.State == s.failSaveState && s.failSaveRemaining != 0 {
		if s.failSaveRemaining > 0 {
			s.failSaveRemaining--
		}
		return errors.New("injected terminal save failure")
	}
	s.saves++
	s.tasks[task.ID] = mgrTestCloneTask(task)
	s.states[task.ID] = append(s.states[task.ID], task.State)
	return nil
}

func (s *mgrTestStore) GetTask(_ context.Context, id string) (DownloadTask, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	task, ok := s.tasks[id]
	if !ok {
		return DownloadTask{}, false, nil
	}
	return mgrTestCloneTask(task), true, nil
}

func (s *mgrTestStore) ListTasks(_ context.Context, limit int) ([]DownloadTask, error) {
	s.mu.Lock()
	hook := s.listTasksHook
	s.mu.Unlock()
	if hook != nil {
		hook()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listTasksErr != nil {
		return nil, s.listTasksErr
	}
	tasks := make([]DownloadTask, 0, len(s.tasks))
	for _, task := range s.tasks {
		tasks = append(tasks, mgrTestCloneTask(task))
	}
	sort.Slice(tasks, func(i, j int) bool {
		if !tasks[i].CreatedAt.Equal(tasks[j].CreatedAt) {
			return tasks[i].CreatedAt.After(tasks[j].CreatedAt)
		}
		return tasks[i].ID > tasks[j].ID
	})
	if limit > 0 && len(tasks) > limit {
		tasks = tasks[:limit]
	}
	return tasks, nil
}

func (s *mgrTestStore) MarkInterruptedTasks(_ context.Context, now time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := 0
	for id, task := range s.tasks {
		if !task.State.Active() {
			continue
		}
		task.State = TaskFailed
		task.ErrorCode = TaskErrorInterrupted
		task.UpdatedAt = now
		task.CompletedAt = &now
		s.tasks[id] = task
		s.states[id] = append(s.states[id], TaskFailed)
		changed++
	}
	s.interrupted = changed
	return changed, nil
}

func (s *mgrTestStore) GetArtifact(_ context.Context, version, arch string) (Artifact, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.getArtifactErr != nil {
		return Artifact{}, false, s.getArtifactErr
	}
	artifact, ok := s.artifacts[mgrTestArtifactKey(version, arch)]
	return artifact, ok, nil
}

func (s *mgrTestStore) ListArtifacts(_ context.Context) ([]Artifact, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Artifact, 0, len(s.artifacts))
	for _, artifact := range s.artifacts {
		out = append(out, artifact)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DownloadedAt.After(out[j].DownloadedAt) })
	return out, nil
}

func (s *mgrTestStore) PrepareStaging(_ context.Context, version, arch, assetName string, expectedBytes int64) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.prepareErr != nil {
		return "", s.prepareErr
	}
	if expectedBytes <= 0 || version == "" || arch == "" || assetName == "" {
		return "", errors.New("invalid staging request")
	}
	s.stagingSeq++
	path := filepath.Join(s.stagingDir, fmt.Sprintf("stage-%d", s.stagingSeq))
	if err := os.WriteFile(path, []byte("staged"), 0o600); err != nil {
		return "", err
	}
	s.staged[path] = true
	return path, nil
}

func (s *mgrTestStore) CommitArtifact(_ context.Context, stagingPath string, artifact Artifact) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.commitErr != nil {
		return s.commitErr
	}
	if !s.staged[stagingPath] {
		return errors.New("staging path is not owned")
	}
	delete(s.staged, stagingPath)
	_ = os.Remove(stagingPath)
	s.artifacts[mgrTestArtifactKey(artifact.Version, artifact.Arch)] = artifact
	s.committed = append(s.committed, artifact)
	return nil
}

func (s *mgrTestStore) DiscardStaging(stagingPath string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.discarded = append(s.discarded, stagingPath)
	if s.staged[stagingPath] {
		delete(s.staged, stagingPath)
		_ = os.Remove(stagingPath)
	}
	return nil
}

func (s *mgrTestStore) Recover(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recovered = true
	return nil
}

func (s *mgrTestStore) taskStates(id string) []TaskState {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]TaskState, len(s.states[id]))
	copy(out, s.states[id])
	return out
}

func (s *mgrTestStore) storedTask(id string) (DownloadTask, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	task, ok := s.tasks[id]
	if !ok {
		return DownloadTask{}, false
	}
	return mgrTestCloneTask(task), true
}

func (s *mgrTestStore) saveCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saves
}

func (s *mgrTestStore) hasState(id string, state TaskState) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	task, ok := s.tasks[id]
	return ok && task.State == state
}

func (s *mgrTestStore) failSavesWhen(state TaskState, remaining int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failSaveState = state
	s.failSaveRemaining = remaining
}

func (s *mgrTestStore) savedTaskState(id string) (TaskState, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	task, ok := s.tasks[id]
	return task.State, ok
}

type mgrTestResolver struct {
	mu       sync.Mutex
	calls    int
	requests []ResolveRequest
	release  Release
	err      error
	fn       func(ctx context.Context, req ResolveRequest) (Release, error)
}

func (r *mgrTestResolver) Resolve(ctx context.Context, req ResolveRequest) (Release, error) {
	r.mu.Lock()
	r.calls++
	r.requests = append(r.requests, req)
	fn, release, err := r.fn, r.release, r.err
	r.mu.Unlock()
	if fn != nil {
		return fn(ctx, req)
	}
	if err != nil {
		return Release{}, err
	}
	if release.Version == "" {
		release = mgrTestRelease(req.Version, req.Arch)
	}
	return release, nil
}

func (r *mgrTestResolver) callCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

type mgrTestDownloader struct {
	mu            sync.Mutex
	downloadCalls int
	verifyCalls   int
	progressCalls int
	lastMax       int64
	downloadFn    func(ctx context.Context, release Release, destPath string, onProgress func(int64)) error
	verifyFn      func(ctx context.Context, path string, maxDecompressedBytes int64) error
}

func (d *mgrTestDownloader) Download(ctx context.Context, release Release, destPath string, onProgress func(int64)) error {
	d.mu.Lock()
	d.downloadCalls++
	fn := d.downloadFn
	d.mu.Unlock()
	if fn != nil {
		return fn(ctx, release, destPath, onProgress)
	}
	if onProgress != nil {
		onProgress(release.SizeBytes)
	}
	return nil
}

func (d *mgrTestDownloader) VerifyGzip(ctx context.Context, path string, maxDecompressedBytes int64) error {
	d.mu.Lock()
	d.verifyCalls++
	d.lastMax = maxDecompressedBytes
	fn := d.verifyFn
	d.mu.Unlock()
	if fn != nil {
		return fn(ctx, path, maxDecompressedBytes)
	}
	return nil
}

func (d *mgrTestDownloader) counts() (downloads, verifies int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.downloadCalls, d.verifyCalls
}

func newMgrTestManager(t *testing.T, store *mgrTestStore, resolver ReleaseResolver, downloader Downloader, configure func(*DownloadManagerOptions)) *DownloadManager {
	t.Helper()
	opts := DownloadManagerOptions{
		Resolver:   resolver,
		Downloader: downloader,
		Store:      store,
		Now:        newMgrTestClock().Now,
		NewID:      mgrTestIDs(),
	}
	if configure != nil {
		configure(&opts)
	}
	m, err := NewDownloadManager(context.Background(), opts)
	if err != nil {
		t.Fatalf("NewDownloadManager: %v", err)
	}
	return m
}

func mgrTestWaitState(t *testing.T, m *DownloadManager, id string, want TaskState) DownloadTask {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		task, ok, err := m.Get(context.Background(), id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if !ok {
			t.Fatalf("task %s not found", id)
		}
		if task.State == want {
			return task
		}
		if time.Now().After(deadline) {
			t.Fatalf("task %s state = %q, want %q", id, task.State, want)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func mgrTestWaitSignal(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func mgrTestFastPersist(opts *DownloadManagerOptions) {
	opts.PersistAttemptTimeout = 10 * time.Millisecond
	opts.TerminalPersistAttempts = 1
	opts.PersistRetryDelay = 1 * time.Millisecond
	opts.PendingRetryBaseDelay = 5 * time.Millisecond
	opts.PendingRetryMaxDelay = 10 * time.Millisecond
}

func mgrTestWaitStoredState(t *testing.T, store *mgrTestStore, id string, want TaskState) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		state, ok := store.savedTaskState(id)
		if ok && state == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("stored task %s state = %q (ok=%v), want %q", id, state, ok, want)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestDownloadManagerRunsSuccessfully(t *testing.T) {
	store := newMgrTestStore(t)
	resolver := &mgrTestResolver{release: mgrTestRelease(mgrTestVersion, ArchAMD64)}
	downloader := &mgrTestDownloader{
		downloadFn: func(_ context.Context, _ Release, _ string, onProgress func(int64)) error {
			if onProgress != nil {
				onProgress(100)
				onProgress(700)
				onProgress(1000)
			}
			return nil
		},
	}
	m := newMgrTestManager(t, store, resolver, downloader, func(opts *DownloadManagerOptions) {
		opts.MaxDecompressedBytes = 1234
	})

	task, created, err := m.Start(context.Background(), StartDownloadRequest{Arch: ArchAMD64, Version: mgrTestVersion})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if !created {
		t.Fatal("created = false, want true for a new task")
	}
	if task.State != TaskResolving {
		t.Errorf("initial state = %q, want %q", task.State, TaskResolving)
	}
	if task.BytesTotal != nil || task.ErrorCode != "" {
		t.Errorf("new task = %+v, want nil bytesTotal and empty errorCode", task)
	}

	finished := mgrTestWaitState(t, m, task.ID, TaskSucceeded)
	if finished.BytesDownloaded != 1000 || finished.BytesTotal == nil || *finished.BytesTotal != 1000 {
		t.Errorf("finished bytes = %d/%v, want 1000/1000", finished.BytesDownloaded, finished.BytesTotal)
	}
	if finished.ErrorCode != "" {
		t.Errorf("finished errorCode = %q, want empty", finished.ErrorCode)
	}
	if finished.CompletedAt == nil {
		t.Error("finished CompletedAt is nil")
	}
	if finished.AssetName != "mihomo-linux-amd64-compatible-"+mgrTestVersion+".gz" {
		t.Errorf("AssetName = %q", finished.AssetName)
	}

	wantStates := []TaskState{TaskResolving, TaskDownloading, TaskVerifying, TaskSucceeded}
	gotStates := store.taskStates(task.ID)
	if len(gotStates) != len(wantStates) {
		t.Fatalf("persisted states = %v, want %v", gotStates, wantStates)
	}
	for i := range wantStates {
		if gotStates[i] != wantStates[i] {
			t.Errorf("persisted state %d = %q, want %q", i, gotStates[i], wantStates[i])
		}
	}
	if saves := store.saveCount(); saves != len(wantStates) {
		t.Errorf("SaveTask calls = %d, want %d (progress must stay in memory)", saves, len(wantStates))
	}
	if downloads, verifies := downloader.counts(); downloads != 1 || verifies != 1 {
		t.Errorf("downloader calls = %d/%d, want 1/1", downloads, verifies)
	}
	if downloader.lastMax != 1234 {
		t.Errorf("VerifyGzip max = %d, want configured 1234", downloader.lastMax)
	}
	store.mu.Lock()
	committed := append([]Artifact(nil), store.committed...)
	store.mu.Unlock()
	if len(committed) != 1 {
		t.Fatalf("committed artifacts = %d, want 1", len(committed))
	}
	if committed[0].Version != mgrTestVersion || committed[0].Arch != ArchAMD64 || committed[0].OS != TargetOS || committed[0].SizeBytes != 1000 {
		t.Errorf("committed artifact = %+v", committed[0])
	}
	if len(store.discarded) != 0 {
		t.Errorf("staging was discarded on success: %v", store.discarded)
	}
}

func TestDownloadManagerReusesActiveTaskAndRejectsOtherTargets(t *testing.T) {
	store := newMgrTestStore(t)
	resolver := &mgrTestResolver{release: mgrTestRelease(mgrTestVersion, ArchAMD64)}
	started := make(chan struct{})
	releaseCh := make(chan struct{})
	var once sync.Once
	downloader := &mgrTestDownloader{
		downloadFn: func(ctx context.Context, _ Release, _ string, _ func(int64)) error {
			once.Do(func() { close(started) })
			select {
			case <-releaseCh:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	}
	m := newMgrTestManager(t, store, resolver, downloader, nil)

	task, created, err := m.Start(context.Background(), StartDownloadRequest{Arch: ArchAMD64, Version: mgrTestVersion})
	if err != nil || !created {
		t.Fatalf("Start new: task=%+v created=%v err=%v", task, created, err)
	}
	mgrTestWaitSignal(t, started, "download to start")

	same, created, err := m.Start(context.Background(), StartDownloadRequest{Arch: ArchAMD64, Version: mgrTestVersion})
	if err != nil {
		t.Fatalf("Start duplicate: %v", err)
	}
	if created {
		t.Error("duplicate Start reported created = true, want false")
	}
	if same.ID != task.ID {
		t.Errorf("duplicate Start returned id %q, want %q", same.ID, task.ID)
	}

	if _, _, err := m.Start(context.Background(), StartDownloadRequest{Arch: ArchARM64, Version: mgrTestVersion}); !errors.Is(err, ErrDownloadBusy) {
		t.Errorf("other arch Start error = %v, want ErrDownloadBusy", err)
	}
	if _, _, err := m.Start(context.Background(), StartDownloadRequest{Arch: ArchAMD64, Version: "v1.19.36"}); !errors.Is(err, ErrDownloadBusy) {
		t.Errorf("other version Start error = %v, want ErrDownloadBusy", err)
	}
	if got := resolver.callCount(); got != 1 {
		t.Errorf("resolver calls = %d, want 1 while the task is active", got)
	}

	close(releaseCh)
	mgrTestWaitState(t, m, task.ID, TaskSucceeded)

	reused, created, err := m.Start(context.Background(), StartDownloadRequest{Arch: ArchAMD64, Version: mgrTestVersion})
	if err != nil {
		t.Fatalf("Start after success: %v", err)
	}
	if created {
		t.Error("Start after success reported created = true, want false")
	}
	if reused.State != TaskSucceeded || reused.ID != task.ID {
		t.Errorf("reused task = %+v, want the succeeded task %q", reused, task.ID)
	}
	if downloads, _ := downloader.counts(); downloads != 1 {
		t.Errorf("downloads = %d, want 1 (verified archive must be reused)", downloads)
	}
}

func TestDownloadManagerReusesVerifiedArtifactWithoutTask(t *testing.T) {
	store := newMgrTestStore(t)
	artifact := Artifact{
		Version:      mgrTestVersion,
		OS:           TargetOS,
		Arch:         ArchAMD64,
		AssetName:    "mihomo-linux-amd64-compatible-" + mgrTestVersion + ".gz",
		SizeBytes:    1000,
		SHA256:       strings.Repeat("a", 64),
		DownloadedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
	}
	store.artifacts[mgrTestArtifactKey(mgrTestVersion, ArchAMD64)] = artifact
	resolver := &mgrTestResolver{}
	downloader := &mgrTestDownloader{}
	m := newMgrTestManager(t, store, resolver, downloader, nil)

	task, created, err := m.Start(context.Background(), StartDownloadRequest{Arch: ArchAMD64, Version: mgrTestVersion})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if created {
		t.Error("created = true, want false when a verified artifact exists")
	}
	if task.State != TaskSucceeded || task.AssetName != artifact.AssetName || task.BytesDownloaded != 1000 {
		t.Errorf("reused task = %+v, want succeeded artifact task", task)
	}
	if resolver.callCount() != 0 {
		t.Errorf("resolver calls = %d, want 0", resolver.callCount())
	}
	if downloads, verifies := downloader.counts(); downloads != 0 || verifies != 0 {
		t.Errorf("downloader calls = %d/%d, want 0/0", downloads, verifies)
	}
	saves := store.saveCount()
	if saves != 1 {
		t.Fatalf("saves = %d, want 1 synthesized succeeded task", saves)
	}

	again, created, err := m.Start(context.Background(), StartDownloadRequest{Arch: ArchAMD64, Version: mgrTestVersion})
	if err != nil {
		t.Fatalf("second Start: %v", err)
	}
	if created || again.ID != task.ID {
		t.Errorf("second Start reused = %+v created=%v, want task %q", again, created, task.ID)
	}
	if store.saveCount() != saves {
		t.Errorf("second Start saved a new task; saves = %d, want %d", store.saveCount(), saves)
	}
}

func TestDownloadManagerMapsResolverFailures(t *testing.T) {
	cases := []struct {
		err  error
		code string
	}{
		{fmt.Errorf("wrapped: %w", ErrReleaseNotFound), TaskErrorReleaseNotFound},
		{fmt.Errorf("wrapped: %w", ErrAssetNotFound), TaskErrorAssetNotFound},
		{fmt.Errorf("wrapped: %w", ErrRateLimited), TaskErrorRateLimited},
		{fmt.Errorf("wrapped: %w", ErrUpstreamTimeout), TaskErrorUpstreamTimeout},
		{fmt.Errorf("wrapped: %w", ErrInvalidMetadata), TaskErrorInvalidMetadata},
		{fmt.Errorf("wrapped: %w", ErrUpstream), TaskErrorUpstreamError},
		{errors.New("unexpected upstream failure"), TaskErrorUpstreamError},
	}
	for _, tc := range cases {
		t.Run(tc.code, func(t *testing.T) {
			store := newMgrTestStore(t)
			resolver := &mgrTestResolver{err: tc.err}
			downloader := &mgrTestDownloader{}
			m := newMgrTestManager(t, store, resolver, downloader, nil)
			task, _, err := m.Start(context.Background(), StartDownloadRequest{Arch: ArchAMD64, Version: mgrTestVersion})
			if err != nil {
				t.Fatalf("Start: %v", err)
			}
			failed := mgrTestWaitState(t, m, task.ID, TaskFailed)
			if failed.ErrorCode != tc.code {
				t.Errorf("ErrorCode = %q, want %q", failed.ErrorCode, tc.code)
			}
			if failed.CompletedAt == nil {
				t.Error("CompletedAt is nil on failed task")
			}
			if downloads, verifies := downloader.counts(); downloads != 0 || verifies != 0 {
				t.Errorf("downloader calls = %d/%d, want 0/0", downloads, verifies)
			}
		})
	}
}

func TestDownloadManagerMapsDownloadAndVerifyFailures(t *testing.T) {
	cases := []struct {
		name     string
		phase    string
		err      error
		wantCode string
	}{
		{name: "size mismatch", phase: "download", err: fmt.Errorf("x: %w", ErrSizeMismatch), wantCode: TaskErrorSizeMismatch},
		{name: "checksum mismatch", phase: "download", err: fmt.Errorf("x: %w", ErrChecksumMismatch), wantCode: TaskErrorChecksumMismatch},
		{name: "archive too large", phase: "download", err: ErrArchiveTooLarge, wantCode: TaskErrorArchiveTooLarge},
		{name: "disk full while writing", phase: "download", err: fmt.Errorf("write: %w", ErrDiskFull), wantCode: TaskErrorDiskFull},
		{name: "generic download error", phase: "download", err: fmt.Errorf("x: %w", ErrDownloadFailed), wantCode: TaskErrorDownloadFailed},
		{name: "unknown download error", phase: "download", err: errors.New("boom"), wantCode: TaskErrorDownloadFailed},
		{name: "invalid gzip", phase: "verify", err: fmt.Errorf("x: %w", ErrInvalidGzip), wantCode: TaskErrorInvalidGzip},
		{name: "decompressed too large", phase: "verify", err: ErrDecompressedTooLarge, wantCode: TaskErrorDecompressedTooLarge},
		{name: "generic verify error", phase: "verify", err: errors.New("boom"), wantCode: TaskErrorDownloadFailed},
		{name: "disk full before download", phase: "prepare", err: fmt.Errorf("space: %w", ErrDiskFull), wantCode: TaskErrorDiskFull},
		{name: "prepare storage error", phase: "prepare", err: errors.New("io"), wantCode: TaskErrorStorageError},
		{name: "commit disk full", phase: "commit", err: fmt.Errorf("rename: %w", ErrDiskFull), wantCode: TaskErrorDiskFull},
		{name: "commit storage error", phase: "commit", err: errors.New("io"), wantCode: TaskErrorStorageError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := newMgrTestStore(t)
			resolver := &mgrTestResolver{release: mgrTestRelease(mgrTestVersion, ArchAMD64)}
			downloader := &mgrTestDownloader{}
			switch tc.phase {
			case "download":
				downloader.downloadFn = func(context.Context, Release, string, func(int64)) error { return tc.err }
			case "verify":
				downloader.verifyFn = func(context.Context, string, int64) error { return tc.err }
			case "prepare":
				store.prepareErr = tc.err
			case "commit":
				store.commitErr = tc.err
			}
			m := newMgrTestManager(t, store, resolver, downloader, nil)
			task, _, err := m.Start(context.Background(), StartDownloadRequest{Arch: ArchAMD64, Version: mgrTestVersion})
			if err != nil {
				t.Fatalf("Start: %v", err)
			}
			failed := mgrTestWaitState(t, m, task.ID, TaskFailed)
			if failed.ErrorCode != tc.wantCode {
				t.Errorf("ErrorCode = %q, want %q", failed.ErrorCode, tc.wantCode)
			}
			store.mu.Lock()
			artifactCount := len(store.artifacts)
			discarded := len(store.discarded)
			store.mu.Unlock()
			if artifactCount != 0 {
				t.Errorf("artifacts = %d, want 0 after failure", artifactCount)
			}
			if tc.phase == "download" || tc.phase == "verify" || tc.phase == "commit" {
				if discarded == 0 {
					t.Error("staging file was not discarded after failure")
				}
			}
		})
	}
}

func TestDownloadManagerProgressIsInMemoryUntilTerminal(t *testing.T) {
	store := newMgrTestStore(t)
	resolver := &mgrTestResolver{release: mgrTestRelease(mgrTestVersion, ArchAMD64)}
	progressed := make(chan struct{})
	releaseCh := make(chan struct{})
	downloader := &mgrTestDownloader{
		downloadFn: func(ctx context.Context, _ Release, _ string, onProgress func(int64)) error {
			if onProgress != nil {
				onProgress(400)
			}
			close(progressed)
			select {
			case <-releaseCh:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	}
	m := newMgrTestManager(t, store, resolver, downloader, nil)
	task, _, err := m.Start(context.Background(), StartDownloadRequest{Arch: ArchAMD64, Version: mgrTestVersion})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	mgrTestWaitSignal(t, progressed, "progress callback")

	deadline := time.Now().Add(2 * time.Second)
	for {
		live, ok, err := m.Get(context.Background(), task.ID)
		if err != nil || !ok {
			t.Fatalf("Get active: ok=%v err=%v", ok, err)
		}
		if live.BytesDownloaded == 400 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("live progress = %d, want 400", live.BytesDownloaded)
		}
		time.Sleep(2 * time.Millisecond)
	}
	stored, ok := store.storedTask(task.ID)
	if !ok {
		t.Fatal("stored task missing")
	}
	if stored.BytesDownloaded != 0 {
		t.Errorf("persisted bytesDownloaded = %d, want 0 while downloading", stored.BytesDownloaded)
	}
	if stored.State != TaskDownloading {
		t.Errorf("persisted state = %q, want downloading", stored.State)
	}

	close(releaseCh)
	finished := mgrTestWaitState(t, m, task.ID, TaskSucceeded)
	if finished.BytesDownloaded != 1000 {
		t.Errorf("final bytesDownloaded = %d, want 1000", finished.BytesDownloaded)
	}
	if stored, _ := store.storedTask(task.ID); stored.BytesDownloaded != 1000 {
		t.Errorf("persisted final bytesDownloaded = %d, want 1000", stored.BytesDownloaded)
	}
}

func TestDownloadManagerCancelActiveTask(t *testing.T) {
	store := newMgrTestStore(t)
	resolver := &mgrTestResolver{release: mgrTestRelease(mgrTestVersion, ArchAMD64)}
	started := make(chan struct{})
	var once sync.Once
	downloader := &mgrTestDownloader{
		downloadFn: func(ctx context.Context, _ Release, _ string, _ func(int64)) error {
			once.Do(func() { close(started) })
			<-ctx.Done()
			return ctx.Err()
		},
	}
	m := newMgrTestManager(t, store, resolver, downloader, nil)
	task, _, err := m.Start(context.Background(), StartDownloadRequest{Arch: ArchAMD64, Version: mgrTestVersion})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	mgrTestWaitSignal(t, started, "download to start")

	canceled, ok, err := m.Cancel(context.Background(), task.ID)
	if err != nil || !ok {
		t.Fatalf("Cancel: ok=%v err=%v", ok, err)
	}
	if canceled.State != TaskCanceled {
		t.Errorf("state = %q, want canceled", canceled.State)
	}
	if canceled.ErrorCode != "" {
		t.Errorf("ErrorCode = %q, want empty for canceled task", canceled.ErrorCode)
	}
	if canceled.CompletedAt == nil {
		t.Error("CompletedAt is nil on canceled task")
	}
	store.mu.Lock()
	discarded := len(store.discarded)
	artifactCount := len(store.artifacts)
	store.mu.Unlock()
	if discarded == 0 {
		t.Error("staging file was not discarded on cancel")
	}
	if artifactCount != 0 {
		t.Errorf("artifacts = %d, want 0 after cancel", artifactCount)
	}

	again, ok, err := m.Cancel(context.Background(), task.ID)
	if err != nil || !ok {
		t.Fatalf("second Cancel: ok=%v err=%v", ok, err)
	}
	if again.State != TaskCanceled {
		t.Errorf("second Cancel state = %q, want canceled", again.State)
	}
	if _, ok, err := m.Cancel(context.Background(), "missing"); err != nil || ok {
		t.Errorf("Cancel unknown: ok=%v err=%v, want ok=false", ok, err)
	}
}

func TestDownloadManagerCancelDuringResolve(t *testing.T) {
	store := newMgrTestStore(t)
	started := make(chan struct{})
	resolver := &mgrTestResolver{
		fn: func(ctx context.Context, _ ResolveRequest) (Release, error) {
			close(started)
			<-ctx.Done()
			return Release{}, ctx.Err()
		},
	}
	downloader := &mgrTestDownloader{}
	m := newMgrTestManager(t, store, resolver, downloader, nil)
	task, _, err := m.Start(context.Background(), StartDownloadRequest{Arch: ArchAMD64, Version: mgrTestVersion})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	mgrTestWaitSignal(t, started, "resolver to start")
	canceled, ok, err := m.Cancel(context.Background(), task.ID)
	if err != nil || !ok || canceled.State != TaskCanceled {
		t.Fatalf("Cancel = %+v ok=%v err=%v, want canceled", canceled, ok, err)
	}
	if downloads, verifies := downloader.counts(); downloads != 0 || verifies != 0 {
		t.Errorf("downloader calls = %d/%d, want 0/0", downloads, verifies)
	}
}

func TestDownloadManagerCancelTerminalWriteFailureIsRecoverable(t *testing.T) {
	store := newMgrTestStore(t)
	resolver := &mgrTestResolver{release: mgrTestRelease(mgrTestVersion, ArchAMD64)}
	started := make(chan struct{})
	var once sync.Once
	downloader := &mgrTestDownloader{
		downloadFn: func(ctx context.Context, _ Release, _ string, _ func(int64)) error {
			once.Do(func() { close(started) })
			<-ctx.Done()
			return ctx.Err()
		},
	}
	m := newMgrTestManager(t, store, resolver, downloader, mgrTestFastPersist)
	store.failSavesWhen(TaskCanceled, -1)

	task, _, err := m.Start(context.Background(), StartDownloadRequest{Arch: ArchAMD64, Version: mgrTestVersion})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	mgrTestWaitSignal(t, started, "download to start")

	if _, ok, err := m.Cancel(context.Background(), task.ID); !ok || !errors.Is(err, ErrTaskStateUnconfirmed) {
		t.Fatalf("Cancel with failing terminal write = ok=%v err=%v, want ErrTaskStateUnconfirmed", ok, err)
	}

	live, ok, err := m.Get(context.Background(), task.ID)
	if err != nil || !ok {
		t.Fatalf("Get after failed terminal write: ok=%v err=%v", ok, err)
	}
	if live.State != TaskCanceled || live.ErrorCode != "" || live.CompletedAt == nil {
		t.Errorf("live task = %+v, want canceled with no error code", live)
	}
	list, err := m.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if list.Active != nil {
		t.Errorf("List active = %+v, want nil after cancellation", list.Active)
	}
	if len(list.Recent) != 1 || list.Recent[0].ID != task.ID || list.Recent[0].State != TaskCanceled {
		t.Errorf("List recent = %+v, want the canceled task", list.Recent)
	}

	if _, ok, err := m.Cancel(context.Background(), task.ID); !ok || !errors.Is(err, ErrTaskStateUnconfirmed) {
		t.Fatalf("repeated Cancel while still failing = ok=%v err=%v, want ErrTaskStateUnconfirmed", ok, err)
	}

	store.failSavesWhen("", 0)
	canceled, ok, err := m.Cancel(context.Background(), task.ID)
	if err != nil || !ok {
		t.Fatalf("Cancel after write recovery: ok=%v err=%v", ok, err)
	}
	if canceled.State != TaskCanceled {
		t.Errorf("Cancel after write recovery state = %q, want canceled", canceled.State)
	}
	if stored, ok := store.storedTask(task.ID); !ok || stored.State != TaskCanceled {
		t.Errorf("stored task after recovery = %+v ok=%v, want canceled", stored, ok)
	}
}

func TestDownloadManagerFailedTerminalWriteFailureRecovers(t *testing.T) {
	store := newMgrTestStore(t)
	resolver := &mgrTestResolver{err: ErrAssetNotFound}
	downloader := &mgrTestDownloader{}
	m := newMgrTestManager(t, store, resolver, downloader, mgrTestFastPersist)
	store.failSavesWhen(TaskFailed, -1)

	task, _, err := m.Start(context.Background(), StartDownloadRequest{Arch: ArchAMD64, Version: mgrTestVersion})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	failed := mgrTestWaitState(t, m, task.ID, TaskFailed)
	if failed.ErrorCode != TaskErrorAssetNotFound {
		t.Errorf("ErrorCode = %q, want %q", failed.ErrorCode, TaskErrorAssetNotFound)
	}
	list, err := m.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if list.Active != nil || len(list.Recent) != 1 || list.Recent[0].State != TaskFailed {
		t.Errorf("List = active %+v recent %+v, want failed task only", list.Active, list.Recent)
	}

	if _, ok, err := m.Cancel(context.Background(), task.ID); !ok || !errors.Is(err, ErrTaskStateUnconfirmed) {
		t.Fatalf("Cancel with failing failed-state write = ok=%v err=%v, want ErrTaskStateUnconfirmed", ok, err)
	}
	store.failSavesWhen("", 0)
	recovered, ok, err := m.Cancel(context.Background(), task.ID)
	if err != nil || !ok {
		t.Fatalf("Cancel after write recovery: ok=%v err=%v", ok, err)
	}
	if recovered.State != TaskFailed || recovered.ErrorCode != TaskErrorAssetNotFound {
		t.Errorf("recovered = %+v, want failed/asset_not_found", recovered)
	}
	if stored, ok := store.storedTask(task.ID); !ok || stored.State != TaskFailed {
		t.Errorf("stored task = %+v ok=%v, want failed", stored, ok)
	}
}

func TestDownloadManagerSucceededTaskWriteFailureKeepsArtifact(t *testing.T) {
	store := newMgrTestStore(t)
	resolver := &mgrTestResolver{release: mgrTestRelease(mgrTestVersion, ArchAMD64)}
	downloader := &mgrTestDownloader{}
	m := newMgrTestManager(t, store, resolver, downloader, mgrTestFastPersist)
	store.failSavesWhen(TaskSucceeded, -1)

	task, _, err := m.Start(context.Background(), StartDownloadRequest{Arch: ArchAMD64, Version: mgrTestVersion})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	finished := mgrTestWaitState(t, m, task.ID, TaskSucceeded)
	if finished.BytesDownloaded != 1000 || finished.ErrorCode != "" {
		t.Errorf("pending succeeded task = %+v", finished)
	}
	store.mu.Lock()
	artifactCount := len(store.committed)
	store.mu.Unlock()
	if artifactCount != 1 {
		t.Fatalf("committed artifacts = %d, want 1", artifactCount)
	}
	if _, ok, err := m.Cancel(context.Background(), task.ID); !ok || !errors.Is(err, ErrTaskStateUnconfirmed) {
		t.Fatalf("Cancel with failing succeeded-state write = ok=%v err=%v, want ErrTaskStateUnconfirmed", ok, err)
	}

	store.failSavesWhen("", 0)
	succeeded, ok, err := m.Cancel(context.Background(), task.ID)
	if err != nil || !ok {
		t.Fatalf("Cancel after write recovery: ok=%v err=%v", ok, err)
	}
	if succeeded.State != TaskSucceeded {
		t.Errorf("Cancel state = %q, want succeeded", succeeded.State)
	}
	if stored, ok := store.storedTask(task.ID); !ok || stored.State != TaskSucceeded {
		t.Errorf("stored task = %+v ok=%v, want succeeded", stored, ok)
	}
	store.mu.Lock()
	artifactCount = len(store.committed)
	discarded := len(store.discarded)
	store.mu.Unlock()
	if artifactCount != 1 || discarded != 0 {
		t.Errorf("artifacts = %d discarded = %d, want 1/0 after recovery", artifactCount, discarded)
	}
}

func TestDownloadManagerPendingTerminalPersistsInBackground(t *testing.T) {
	store := newMgrTestStore(t)
	resolver := &mgrTestResolver{err: ErrAssetNotFound}
	downloader := &mgrTestDownloader{}
	m := newMgrTestManager(t, store, resolver, downloader, mgrTestFastPersist)
	store.failSavesWhen(TaskFailed, 1)

	task, _, err := m.Start(context.Background(), StartDownloadRequest{Arch: ArchAMD64, Version: mgrTestVersion})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	mgrTestWaitState(t, m, task.ID, TaskFailed)
	mgrTestWaitStoredState(t, store, task.ID, TaskFailed)
	deadline := time.Now().Add(3 * time.Second)
	for {
		m.mu.Lock()
		pending := len(m.pending)
		m.mu.Unlock()
		if pending == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("pending terminal entries = %d, want 0 after background retry", pending)
		}
		time.Sleep(2 * time.Millisecond)
	}
	list, err := m.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if list.Active != nil || len(list.Recent) != 1 || list.Recent[0].ID != task.ID {
		t.Errorf("List = active %+v recent %+v, want one failed task", list.Active, list.Recent)
	}
}

func TestDownloadManagerPendingTerminalSurvivesManyTransientFailures(t *testing.T) {
	store := newMgrTestStore(t)
	resolver := &mgrTestResolver{err: ErrAssetNotFound}
	downloader := &mgrTestDownloader{}
	m := newMgrTestManager(t, store, resolver, downloader, mgrTestFastPersist)
	// One finalization attempt plus more than the old ten-attempt background
	// budget fail before the store becomes writable again.
	store.failSavesWhen(TaskFailed, 12)

	task, _, err := m.Start(context.Background(), StartDownloadRequest{Arch: ArchAMD64, Version: mgrTestVersion})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	mgrTestWaitState(t, m, task.ID, TaskFailed)
	mgrTestWaitStoredState(t, store, task.ID, TaskFailed)
	deadline := time.Now().Add(5 * time.Second)
	for {
		m.mu.Lock()
		pending := len(m.pending)
		m.mu.Unlock()
		if pending == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("pending terminal entries = %d, want 0 after continued retry", pending)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestDownloadManagerShutdownFlushesPendingTerminal(t *testing.T) {
	store := newMgrTestStore(t)
	resolver := &mgrTestResolver{err: ErrAssetNotFound}
	downloader := &mgrTestDownloader{}
	m := newMgrTestManager(t, store, resolver, downloader, func(opts *DownloadManagerOptions) {
		mgrTestFastPersist(opts)
		// Keep the background retry from winning before Shutdown's final flush.
		opts.PendingRetryBaseDelay = time.Hour
		opts.PendingRetryMaxDelay = time.Hour
	})
	store.failSavesWhen(TaskFailed, -1)

	task, _, err := m.Start(context.Background(), StartDownloadRequest{Arch: ArchAMD64, Version: mgrTestVersion})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	mgrTestWaitState(t, m, task.ID, TaskFailed)
	store.failSavesWhen("", 0)

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := m.Shutdown(shutdownCtx); err != nil {
		t.Fatalf("Shutdown with writable store: %v", err)
	}
	if stored, ok := store.storedTask(task.ID); !ok || stored.State != TaskFailed {
		t.Errorf("stored task after shutdown = %+v ok=%v, want failed", stored, ok)
	}
	m.mu.Lock()
	pending := len(m.pending)
	m.mu.Unlock()
	if pending != 0 {
		t.Errorf("pending terminal entries after shutdown = %d, want 0", pending)
	}
}

func TestDownloadManagerShutdownReportsUnpersistedPending(t *testing.T) {
	store := newMgrTestStore(t)
	resolver := &mgrTestResolver{err: ErrAssetNotFound}
	downloader := &mgrTestDownloader{}
	m := newMgrTestManager(t, store, resolver, downloader, mgrTestFastPersist)
	store.failSavesWhen(TaskFailed, -1)

	task, _, err := m.Start(context.Background(), StartDownloadRequest{Arch: ArchAMD64, Version: mgrTestVersion})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	mgrTestWaitState(t, m, task.ID, TaskFailed)

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := m.Shutdown(shutdownCtx); err == nil {
		t.Fatal("Shutdown returned nil while a terminal task could not be persisted")
	}
	m.mu.Lock()
	pending := len(m.pending)
	m.mu.Unlock()
	if pending != 1 {
		t.Errorf("pending terminal entries after failed flush = %d, want 1", pending)
	}
}

func TestDownloadManagerCancelKeepsSucceededArtifact(t *testing.T) {
	store := newMgrTestStore(t)
	resolver := &mgrTestResolver{release: mgrTestRelease(mgrTestVersion, ArchAMD64)}
	downloader := &mgrTestDownloader{}
	m := newMgrTestManager(t, store, resolver, downloader, nil)
	task, _, err := m.Start(context.Background(), StartDownloadRequest{Arch: ArchAMD64, Version: mgrTestVersion})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	mgrTestWaitState(t, m, task.ID, TaskSucceeded)
	got, ok, err := m.Cancel(context.Background(), task.ID)
	if err != nil || !ok {
		t.Fatalf("Cancel: ok=%v err=%v", ok, err)
	}
	if got.State != TaskSucceeded {
		t.Errorf("Cancel state = %q, want succeeded (terminal tasks stay unchanged)", got.State)
	}
	store.mu.Lock()
	artifactCount := len(store.artifacts)
	store.mu.Unlock()
	if artifactCount != 1 {
		t.Errorf("artifacts = %d, want 1 after canceling a succeeded task", artifactCount)
	}
}

func TestDownloadManagerShutdownInterruptsActiveTask(t *testing.T) {
	store := newMgrTestStore(t)
	resolver := &mgrTestResolver{release: mgrTestRelease(mgrTestVersion, ArchAMD64)}
	started := make(chan struct{})
	var once sync.Once
	downloader := &mgrTestDownloader{
		downloadFn: func(ctx context.Context, _ Release, _ string, _ func(int64)) error {
			once.Do(func() { close(started) })
			<-ctx.Done()
			return ctx.Err()
		},
	}
	m := newMgrTestManager(t, store, resolver, downloader, nil)
	task, _, err := m.Start(context.Background(), StartDownloadRequest{Arch: ArchAMD64, Version: mgrTestVersion})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	mgrTestWaitSignal(t, started, "download to start")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := m.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	stored, ok := store.storedTask(task.ID)
	if !ok {
		t.Fatal("task missing after shutdown")
	}
	if stored.State != TaskFailed || stored.ErrorCode != TaskErrorInterrupted {
		t.Errorf("task after shutdown = state %q error %q, want failed/interrupted", stored.State, stored.ErrorCode)
	}
	if stored.CompletedAt == nil {
		t.Error("CompletedAt is nil after shutdown")
	}
	if _, _, err := m.Start(context.Background(), StartDownloadRequest{Arch: ArchAMD64, Version: mgrTestVersion}); err == nil {
		t.Error("Start after Shutdown succeeded, want an error")
	}
}

func TestDownloadManagerShutdownWithoutActiveTask(t *testing.T) {
	store := newMgrTestStore(t)
	m := newMgrTestManager(t, store, &mgrTestResolver{}, &mgrTestDownloader{}, nil)
	if err := m.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
}

func TestDownloadManagerRecoversInterruptedTaskOnStartup(t *testing.T) {
	store := newMgrTestStore(t)
	old := DownloadTask{
		ID:        "dl_old",
		Version:   mgrTestVersion,
		OS:        TargetOS,
		Arch:      ArchAMD64,
		State:     TaskDownloading,
		CreatedAt: time.Date(2026, 12, 17, 11, 0, 0, 0, time.UTC),
		UpdatedAt: time.Date(2026, 12, 17, 11, 0, 0, 0, time.UTC),
	}
	store.tasks[old.ID] = old
	resolver := &mgrTestResolver{release: mgrTestRelease(mgrTestVersion, ArchAMD64)}
	downloader := &mgrTestDownloader{}
	m := newMgrTestManager(t, store, resolver, downloader, nil)
	store.mu.Lock()
	recovered := store.recovered
	interrupted := store.interrupted
	store.mu.Unlock()
	if !recovered || interrupted != 1 {
		t.Errorf("recover=%v interrupted=%d, want true/1", recovered, interrupted)
	}
	stored, _ := store.storedTask(old.ID)
	if stored.State != TaskFailed || stored.ErrorCode != TaskErrorInterrupted {
		t.Errorf("old task = state %q error %q, want failed/interrupted", stored.State, stored.ErrorCode)
	}
	if stored.CompletedAt == nil {
		t.Error("old task CompletedAt is nil")
	}

	task, created, err := m.Start(context.Background(), StartDownloadRequest{Arch: ArchAMD64, Version: mgrTestVersion})
	if err != nil {
		t.Fatalf("Start after recovery: %v", err)
	}
	if !created || task.ID == old.ID {
		t.Errorf("retry started task %+v created=%v, want a new task", task, created)
	}
	mgrTestWaitState(t, m, task.ID, TaskSucceeded)
}

func TestDownloadManagerListIsBoundedAndExcludesActiveTask(t *testing.T) {
	store := newMgrTestStore(t)
	resolver := &mgrTestResolver{
		fn: func(_ context.Context, req ResolveRequest) (Release, error) {
			return mgrTestRelease(req.Version, req.Arch), nil
		},
	}
	started := make(chan struct{})
	releaseCh := make(chan struct{})
	var once sync.Once
	downloader := &mgrTestDownloader{
		downloadFn: func(ctx context.Context, release Release, _ string, onProgress func(int64)) error {
			if release.Version == "v2.0.0" {
				once.Do(func() { close(started) })
				select {
				case <-releaseCh:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			if onProgress != nil {
				onProgress(release.SizeBytes)
			}
			return nil
		},
	}
	m := newMgrTestManager(t, store, resolver, downloader, func(opts *DownloadManagerOptions) {
		opts.RecentLimit = 2
	})
	var succeeded []string
	for _, version := range []string{"v1.0.0", "v1.0.1", "v1.0.2"} {
		task, _, err := m.Start(context.Background(), StartDownloadRequest{Arch: ArchAMD64, Version: version})
		if err != nil {
			t.Fatalf("Start %s: %v", version, err)
		}
		mgrTestWaitState(t, m, task.ID, TaskSucceeded)
		succeeded = append(succeeded, task.ID)
	}
	active, _, err := m.Start(context.Background(), StartDownloadRequest{Arch: ArchARM64, Version: "v2.0.0"})
	if err != nil {
		t.Fatalf("Start active: %v", err)
	}
	mgrTestWaitSignal(t, started, "active download to start")

	list, err := m.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if list.Active == nil || list.Active.ID != active.ID {
		t.Errorf("Active = %+v, want task %q", list.Active, active.ID)
	}
	if len(list.Recent) != 2 {
		t.Fatalf("Recent len = %d, want 2 (bounded by RecentLimit)", len(list.Recent))
	}
	if list.Recent[0].ID != succeeded[2] || list.Recent[1].ID != succeeded[1] {
		t.Errorf("Recent ids = [%s %s], want [%s %s] (newest two terminal tasks)", list.Recent[0].ID, list.Recent[1].ID, succeeded[2], succeeded[1])
	}
	for _, task := range list.Recent {
		if task.ID == active.ID {
			t.Errorf("Recent contains the active task %q", active.ID)
		}
	}
	artifacts, err := m.ListArtifacts(context.Background())
	if err != nil {
		t.Fatalf("ListArtifacts: %v", err)
	}
	if len(artifacts) != 3 {
		t.Errorf("artifacts = %d, want 3", len(artifacts))
	}
	close(releaseCh)
	mgrTestWaitState(t, m, active.ID, TaskSucceeded)
}

func TestDownloadManagerListSnapshotDoesNotSplitCompletion(t *testing.T) {
	store := newMgrTestStore(t)
	resolver := &mgrTestResolver{release: mgrTestRelease(mgrTestVersion, ArchAMD64)}
	downloadStarted := make(chan struct{})
	releaseDownload := make(chan struct{})
	downloadReturned := make(chan struct{})
	var once sync.Once
	downloader := &mgrTestDownloader{
		downloadFn: func(ctx context.Context, _ Release, _ string, _ func(int64)) error {
			once.Do(func() { close(downloadStarted) })
			select {
			case <-releaseDownload:
				close(downloadReturned)
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	}
	m := newMgrTestManager(t, store, resolver, downloader, nil)
	task, _, err := m.Start(context.Background(), StartDownloadRequest{Arch: ArchAMD64, Version: mgrTestVersion})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	mgrTestWaitSignal(t, downloadStarted, "download to start")

	listEntered := make(chan struct{})
	listRelease := make(chan struct{})
	var listOnce sync.Once
	store.mu.Lock()
	store.listTasksHook = func() {
		listOnce.Do(func() {
			close(listEntered)
			<-listRelease
		})
	}
	store.mu.Unlock()

	type listResult struct {
		list DownloadList
		err  error
	}
	resultCh := make(chan listResult, 1)
	go func() {
		list, err := m.List(context.Background())
		resultCh <- listResult{list: list, err: err}
	}()
	mgrTestWaitSignal(t, listEntered, "List store query to start")

	// Let the downloader return. While List is reading the store, a consistent
	// snapshot must not allow the task to advance to verifying/succeeded or be
	// silently omitted from both active and recent.
	close(releaseDownload)
	mgrTestWaitSignal(t, downloadReturned, "downloader to return")
	time.Sleep(100 * time.Millisecond)
	if store.hasState(task.ID, TaskVerifying) || store.hasState(task.ID, TaskSucceeded) {
		t.Fatal("task advanced while List held the snapshot lock")
	}
	close(listRelease)

	select {
	case result := <-resultCh:
		if result.err != nil {
			t.Fatalf("List: %v", result.err)
		}
		if result.list.Active == nil || result.list.Active.ID != task.ID {
			t.Fatalf("List active = %+v, want task %q", result.list.Active, task.ID)
		}
		if result.list.Active.State != TaskDownloading {
			t.Errorf("List active state = %q, want downloading snapshot", result.list.Active.State)
		}
		if len(result.list.Recent) != 0 {
			t.Errorf("List recent = %+v, want empty while the task is still active", result.list.Recent)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("List did not return after the store query was released")
	}

	mgrTestWaitState(t, m, task.ID, TaskSucceeded)
	after, err := m.List(context.Background())
	if err != nil {
		t.Fatalf("List after completion: %v", err)
	}
	if after.Active != nil {
		t.Errorf("after completion Active = %+v, want nil", after.Active)
	}
	if len(after.Recent) != 1 || after.Recent[0].ID != task.ID || after.Recent[0].State != TaskSucceeded {
		t.Errorf("after completion Recent = %+v, want the succeeded task", after.Recent)
	}
}

func TestDownloadManagerRejectsInvalidRequestsAndUnknownIDs(t *testing.T) {
	store := newMgrTestStore(t)
	resolver := &mgrTestResolver{}
	downloader := &mgrTestDownloader{}
	m := newMgrTestManager(t, store, resolver, downloader, nil)
	for _, req := range []StartDownloadRequest{
		{Arch: "arm", Version: mgrTestVersion},
		{Arch: "", Version: mgrTestVersion},
		{Arch: ArchAMD64, Version: ""},
		{Arch: ArchAMD64, Version: "1.19.35"},
		{Arch: ArchAMD64, Version: "v1.19.35-beta.1"},
	} {
		if _, _, err := m.Start(context.Background(), req); !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("Start(%+v) error = %v, want ErrInvalidRequest", req, err)
		}
	}
	if store.saveCount() != 0 {
		t.Errorf("saves = %d, want 0 for invalid requests", store.saveCount())
	}
	if resolver.callCount() != 0 {
		t.Errorf("resolver calls = %d, want 0", resolver.callCount())
	}
	if task, ok, err := m.Get(context.Background(), "missing"); err != nil || ok {
		t.Errorf("Get(missing) = %+v ok=%v err=%v, want not found", task, ok, err)
	}
}
