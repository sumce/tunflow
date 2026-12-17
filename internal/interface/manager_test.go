package iface

import (
	"compress/gzip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/sumce/tunflow/internal/core"
	"github.com/sumce/tunflow/internal/storage"
)

type fakeArtifacts struct {
	path     string
	artifact core.Artifact
}

func (f *fakeArtifacts) ListArtifacts(context.Context) ([]core.Artifact, error) {
	return []core.Artifact{f.artifact}, nil
}

func (f *fakeArtifacts) VerifiedArtifactPath(context.Context, string, string) (string, core.Artifact, error) {
	return f.path, f.artifact, nil
}

type fakeHandle struct {
	once sync.Once
	done chan struct{}
	err  error
}

func newFakeHandle() *fakeHandle            { return &fakeHandle{done: make(chan struct{})} }
func (h *fakeHandle) Done() <-chan struct{} { return h.done }
func (h *fakeHandle) Wait() error {
	<-h.done
	return h.err
}
func (h *fakeHandle) finish(err error) {
	h.once.Do(func() {
		h.err = err
		close(h.done)
	})
}

type fakeBackend struct {
	mu                sync.Mutex
	handle            *fakeHandle
	started           []EngineSpec
	failSource        string
	stopped           int
	conflictErr       error
	installCalls      int
	repairCalls       int
	verifyNeedsRepair bool
}

func (f *fakeBackend) FreeBytes(string) (uint64, error)                 { return 1 << 40, nil }
func (f *fakeBackend) VerifyCore(context.Context, string, string) error { return nil }
func (f *fakeBackend) CheckConflicts(context.Context, EngineSpec) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.conflictErr
}
func (f *fakeBackend) StartEngine(_ context.Context, spec EngineSpec) (EngineHandle, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.handle = newFakeHandle()
	f.started = append(f.started, spec)
	return f.handle, nil
}
func (f *fakeBackend) InstallPolicy(_ context.Context, spec EngineSpec) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.installCalls++
	if spec.SourceIP == f.failSource {
		return errors.New("synthetic policy failure")
	}
	return nil
}
func (f *fakeBackend) RepairPolicy(_ context.Context, spec EngineSpec) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.repairCalls++
	if spec.SourceIP == f.failSource {
		return errors.New("synthetic repair failure")
	}
	f.verifyNeedsRepair = false
	return nil
}
func (f *fakeBackend) VerifyPolicy(context.Context, EngineSpec) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.verifyNeedsRepair {
		return errors.New("synthetic missing policy")
	}
	return nil
}
func (f *fakeBackend) StopEngine(_ context.Context, handle EngineHandle) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopped++
	if ph, ok := handle.(*fakeHandle); ok {
		ph.finish(nil)
	}
	return nil
}
func (f *fakeBackend) RemovePolicy(context.Context, EngineSpec) error { return nil }
func (f *fakeBackend) RemoveDevice(context.Context, EngineSpec) error { return nil }

func newTestManager(t *testing.T) (*Manager, *fakeBackend) {
	t.Helper()
	dir := t.TempDir()
	store, err := storage.Open(context.Background(), filepath.Join(dir, storage.FileName))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	gzipPath := filepath.Join(dir, "mihomo.gz")
	file, err := os.Create(gzipPath)
	if err != nil {
		t.Fatalf("create gzip: %v", err)
	}
	zw := gzip.NewWriter(file)
	_, _ = zw.Write([]byte("fake mihomo executable bytes"))
	if err := zw.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("close file: %v", err)
	}
	artifact := core.Artifact{
		Version: "v1.19.35", OS: core.TargetOS, Arch: currentArch(),
		AssetName: "mihomo-linux-amd64-compatible-v1.19.35.gz",
		SizeBytes: 1, SHA256: "00",
	}
	backend := &fakeBackend{}
	manager, err := NewManager(Options{
		DB: store.DB(), DataDir: dir,
		Artifacts:           &fakeArtifacts{path: gzipPath, artifact: artifact},
		Backend:             backend,
		PolicyCheckInterval: time.Hour,
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	return manager, backend
}

func TestManagerLifecycleAndApplyRollback(t *testing.T) {
	ctx := context.Background()
	manager, backend := newTestManager(t)
	status, err := manager.PrepareCore(ctx, "v1.19.35")
	if err != nil || !status.Ready {
		t.Fatalf("PrepareCore = %+v, %v", status, err)
	}
	item, err := manager.Create(ctx, CreateRequest{
		Name: "lan-a", SourceIP: "192.168.1.50", Socks5Host: "203.0.113.10",
		Socks5Port: 1080, Socks5Username: "user", Socks5Password: "secret",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if item.HasCredentials != true || item.CoreVersion != "v1.19.35" {
		t.Errorf("created interface = %+v", item)
	}
	started, err := manager.Start(ctx, item.ID)
	if err != nil || started.State != StateRunning {
		t.Fatalf("Start = %+v, %v", started, err)
	}
	if len(backend.started) != 1 {
		t.Fatalf("engine starts = %d, want 1", len(backend.started))
	}
	spec := backend.started[0]
	if spec.Device == "" || spec.Mark != mvpMark || spec.Table != mvpTable {
		t.Errorf("engine spec = %+v", spec)
	}
	if spec.Socks5Host != "203.0.113.10" || spec.Socks5Port != 1080 {
		t.Errorf("socks spec = %+v", spec)
	}
	if _, err := os.Stat(spec.ConfigPath); err != nil {
		t.Fatalf("engine config missing: %v", err)
	}

	// A failed apply must stop the new configuration and restore the previous
	// running source.
	backend.failSource = "192.168.1.51"
	_, err = manager.Update(ctx, item.ID, UpdateRequest{
		Name: "lan-a", SourceIP: "192.168.1.51", Socks5Host: "203.0.113.10",
		Socks5Port: 1080,
	})
	if err == nil {
		t.Fatal("Update with failing policy returned nil")
	}
	current, ok, err := manager.Get(ctx, item.ID)
	if err != nil || !ok {
		t.Fatalf("Get after rollback: ok=%v err=%v", ok, err)
	}
	if current.State != StateRunning || current.SourceIP != "192.168.1.50" {
		t.Errorf("interface after rollback = %+v", current)
	}
	if len(backend.started) != 3 {
		t.Errorf("engine starts after apply/rollback = %d, want 3", len(backend.started))
	}
	stopped, err := manager.Stop(ctx, item.ID)
	if err != nil || stopped.State != StateStopped {
		t.Fatalf("Stop = %+v, %v", stopped, err)
	}
	if err := manager.Delete(ctx, item.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
}

func TestManagerStartRejectsResourceConflict(t *testing.T) {
	ctx := context.Background()
	manager, backend := newTestManager(t)
	if _, err := manager.PrepareCore(ctx, "v1.19.35"); err != nil {
		t.Fatalf("PrepareCore: %v", err)
	}
	item, err := manager.Create(ctx, CreateRequest{
		Name: "lan-a", SourceIP: "192.168.1.50", Socks5Host: "203.0.113.10", Socks5Port: 1080,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	backend.conflictErr = errors.New("foreign static route in table 2001")
	if _, err := manager.Start(ctx, item.ID); err == nil {
		t.Fatal("Start succeeded despite a resource conflict")
	}
	if len(backend.started) != 0 {
		t.Fatalf("engine starts = %d, want 0 on conflict", len(backend.started))
	}
	current, ok, err := manager.Get(ctx, item.ID)
	if err != nil || !ok {
		t.Fatalf("Get: ok=%v err=%v", ok, err)
	}
	if current.State != StateError {
		t.Errorf("state after conflict = %q, want error", current.State)
	}
}

func TestManagerPolicyWatcherReconcilesLostRules(t *testing.T) {
	ctx := context.Background()
	manager, backend := newTestManager(t)
	if _, err := manager.PrepareCore(ctx, "v1.19.35"); err != nil {
		t.Fatalf("PrepareCore: %v", err)
	}
	item, err := manager.Create(ctx, CreateRequest{
		Name: "lan-a", SourceIP: "192.168.1.50", Socks5Host: "203.0.113.10", Socks5Port: 1080,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := manager.Start(ctx, item.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	manager.mu.Lock()
	inst := manager.runtime[item.ID]
	backend.mu.Lock()
	before := backend.repairCalls
	backend.verifyNeedsRepair = true
	backend.mu.Unlock()
	err = manager.reconcilePolicyLocked(ctx, inst)
	manager.mu.Unlock()
	if err != nil {
		t.Fatalf("reconcilePolicyLocked: %v", err)
	}
	backend.mu.Lock()
	after := backend.repairCalls
	backend.mu.Unlock()
	if after != before+1 {
		t.Errorf("policy repair calls = %d, want %d", after, before+1)
	}
}
