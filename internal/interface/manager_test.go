package iface

import (
	"compress/gzip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sumce/tunflow/internal/core"
	"github.com/sumce/tunflow/internal/storage"
	"github.com/sumce/tunflow/internal/subscription"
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
	failNodeID        string
	stopped           int
	protected         string
	protectErr        error
	stopProtected     bool
	conflictErr       error
	installCalls      int
	repairCalls       int
	verifyNeedsRepair bool
	startHook         func(EngineSpec) error
	diagnose          []DiagnosticCheck
}

func (f *fakeBackend) FreeBytes(string) (uint64, error)                 { return 1 << 40, nil }
func (f *fakeBackend) VerifyCore(context.Context, string, string) error { return nil }
func (f *fakeBackend) CheckConflicts(context.Context, EngineSpec) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.conflictErr
}
func (f *fakeBackend) ProtectTraffic(_ context.Context, spec EngineSpec) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.protectErr != nil {
		return f.protectErr
	}
	f.protected = spec.InterfaceID
	return nil
}
func (f *fakeBackend) ReleaseTraffic(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.protected == id {
		f.protected = ""
	}
	return nil
}
func (f *fakeBackend) StartEngine(ctx context.Context, spec EngineSpec) (EngineHandle, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	f.handle = newFakeHandle()
	f.started = append(f.started, spec)
	hook := f.startHook
	f.mu.Unlock()
	if hook != nil {
		if err := hook(spec); err != nil {
			return nil, err
		}
	}
	return f.handle, nil
}
func (f *fakeBackend) InstallPolicy(_ context.Context, spec EngineSpec) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.installCalls++
	if spec.SourceIP == f.failSource {
		return errors.New("synthetic policy failure")
	}
	if f.failNodeID != "" && spec.NodeID == f.failNodeID {
		return errors.New("synthetic node policy failure")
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
func (f *fakeBackend) DiagnosePolicy(context.Context, EngineSpec) []DiagnosticCheck {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.diagnose != nil {
		return append([]DiagnosticCheck(nil), f.diagnose...)
	}
	return []DiagnosticCheck{
		{ID: "tun", Status: DiagnosticOK},
		{ID: "policyRule", Status: DiagnosticOK},
		{ID: "policyRoute", Status: DiagnosticOK},
		{ID: "nftables", Status: DiagnosticOK},
		{ID: "firewall4", Status: DiagnosticOK},
	}
}
func (f *fakeBackend) StopEngine(_ context.Context, handle EngineHandle) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopped++
	f.stopProtected = f.protected != ""
	if ph, ok := handle.(*fakeHandle); ok {
		ph.finish(nil)
	}
	return nil
}
func (f *fakeBackend) RemovePolicy(context.Context, EngineSpec) error { return nil }
func (f *fakeBackend) RemoveDevice(context.Context, EngineSpec) error { return nil }

func newTestManager(t *testing.T) (*Manager, *fakeBackend) {
	t.Helper()
	return newTestManagerWithNodes(t, nil)
}

func newTestManagerWithNodes(t *testing.T, nodes NodeProvider) (*Manager, *fakeBackend) {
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
		Delay:               &fakeDelayBackend{},
		Nodes:               nodes,
		PolicyCheckInterval: time.Hour,
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	return manager, backend
}

type fakeNodeProvider struct {
	mu    sync.Mutex
	nodes map[string]subscription.Node
}

func (f *fakeNodeProvider) GetNode(_ context.Context, id string) (subscription.Node, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	node, ok := f.nodes[id]
	return node, ok, nil
}

func testNode(id, name, nodeType, server string, port int) subscription.Node {
	return subscription.Node{
		ID: id, Name: name, Type: nodeType, Server: server, Port: port,
		Config: map[string]any{
			"name": name, "type": nodeType, "server": server, "port": int64(port),
			"password": "fixture-password",
		},
	}
}

type fakeDelayBackend struct {
	spec   DelaySpec
	delay  int
	config string
	err    error
}

func (f *fakeDelayBackend) ProbeNode(_ context.Context, spec DelaySpec) (int, error) {
	f.spec = spec
	if data, err := os.ReadFile(spec.ConfigPath); err == nil {
		f.config = string(data)
	}
	return f.delay, f.err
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

func TestManagerNodeModeConfigAndRunningSwitchRollback(t *testing.T) {
	ctx := context.Background()
	provider := &fakeNodeProvider{nodes: map[string]subscription.Node{
		"nd_hk": testNode("nd_hk", "HK-1", "trojan", "203.0.113.20", 443),
		"nd_jp": testNode("nd_jp", "JP-1", "trojan", "203.0.113.21", 443),
	}}
	manager, backend := newTestManagerWithNodes(t, provider)
	for id, node := range provider.nodes {
		if _, err := manager.db.ExecContext(ctx, `INSERT INTO nodes
			(id, fingerprint, name, type, server, port, config_json, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, '{}', '2026-12-18T00:00:00Z', '2026-12-18T00:00:00Z')`,
			id, "fp-"+id, node.Name, node.Type, node.Server, node.Port); err != nil {
			t.Fatalf("insert fake node %s: %v", id, err)
		}
	}
	if _, err := manager.PrepareCore(ctx, "v1.19.35"); err != nil {
		t.Fatalf("PrepareCore: %v", err)
	}
	item, err := manager.Create(ctx, CreateRequest{
		Name: "lan-a", SourceIP: "192.168.1.50", ExitMode: ExitModeNode, NodeID: "nd_hk",
	})
	if err != nil {
		t.Fatalf("Create node-mode interface: %v", err)
	}
	if item.NodeName != "HK-1" || item.Socks5Host != "" || item.HasCredentials {
		t.Errorf("node-mode interface = %+v", item)
	}
	if _, err := manager.Start(ctx, item.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if len(backend.started) != 1 {
		t.Fatalf("engine starts = %d, want 1", len(backend.started))
	}
	spec := backend.started[0]
	if spec.ExitMode != ExitModeNode || spec.NodeID != "nd_hk" || spec.NodeConfig["type"] != "trojan" {
		t.Errorf("node engine spec = %+v", spec)
	}
	configBytes, err := os.ReadFile(spec.ConfigPath)
	if err != nil {
		t.Fatalf("read engine config: %v", err)
	}
	configText := string(configBytes)
	for _, want := range []string{"type: trojan", "name: tf-proxy-", "server: 203.0.113.20", "auto-route: false"} {
		if !strings.Contains(configText, want) {
			t.Errorf("engine config is missing %q:\n%s", want, configText)
		}
	}

	// Switching nodes while running must restore the previous node when the
	// candidate configuration fails its health/policy check.
	backend.mu.Lock()
	backend.failNodeID = "nd_jp"
	backend.mu.Unlock()
	_, err = manager.Update(ctx, item.ID, UpdateRequest{
		Name: "lan-a", SourceIP: "192.168.1.50", ExitMode: ExitModeNode, NodeID: "nd_jp",
	})
	if err == nil {
		t.Fatal("Update to failing node returned nil")
	}
	current, ok, err := manager.Get(ctx, item.ID)
	if err != nil || !ok {
		t.Fatalf("Get after rollback: ok=%v err=%v", ok, err)
	}
	if current.State != StateRunning || current.NodeID != "nd_hk" || current.NodeName != "HK-1" {
		t.Errorf("interface after node rollback = %+v", current)
	}
	if len(backend.started) != 3 {
		t.Errorf("engine starts after node apply/rollback = %d, want 3", len(backend.started))
	}
}

func TestNodeDelayConfigUsesOnlyLoopbackController(t *testing.T) {
	node := testNode("nd_hk", "HK-1", "trojan", "203.0.113.20", 443)
	spec := DelaySpec{
		RuntimeDir: t.TempDir(), ConfigPath: filepath.Join(t.TempDir(), "config.yaml"),
		LogPath: "probe.log", ControlPort: 19090, Secret: "fixture-secret",
		ProxyName: "tf-probe-proxy", ProxyGroup: "TF-Probe",
	}
	if err := writeDelayConfig(spec, node); err != nil {
		t.Fatalf("writeDelayConfig: %v", err)
	}
	configBytes, err := os.ReadFile(spec.ConfigPath)
	if err != nil {
		t.Fatalf("read delay config: %v", err)
	}
	configText := string(configBytes)
	for _, want := range []string{
		"external-controller: 127.0.0.1:19090", "secret: fixture-secret",
		"type: trojan", "name: tf-probe-proxy", "mixed-port: 0", "port: 0", "tproxy-port: 0",
	} {
		if !strings.Contains(configText, want) {
			t.Errorf("delay config is missing %q:\n%s", want, configText)
		}
	}
	if strings.Contains(configText, "listeners:") || strings.Contains(configText, "auto-route") {
		t.Errorf("delay config unexpectedly configures a TUN listener:\n%s", configText)
	}
}

func TestManagerNodeDelayPreparesCoreAndCallsProbe(t *testing.T) {
	ctx := context.Background()
	provider := &fakeNodeProvider{nodes: map[string]subscription.Node{
		"nd_hk": testNode("nd_hk", "HK-1", "trojan", "203.0.113.20", 443),
	}}
	manager, _ := newTestManagerWithNodes(t, provider)
	probe := &fakeDelayBackend{delay: 123}
	manager.delay = probe
	if _, err := manager.PrepareCore(ctx, "v1.19.35"); err != nil {
		t.Fatalf("PrepareCore: %v", err)
	}
	delay, err := manager.TestNodeDelay(ctx, provider.nodes["nd_hk"])
	if err != nil {
		t.Fatalf("TestNodeDelay: %v", err)
	}
	if delay != 123 {
		t.Errorf("delay = %d, want 123", delay)
	}
	if probe.spec.ProxyName == "" || probe.spec.ControlPort == 0 || probe.spec.Secret == "" {
		t.Errorf("probe spec = %+v", probe.spec)
	}
	if !strings.Contains(probe.config, "type: trojan") {
		t.Errorf("probe config was not written: %q", probe.config)
	}
}
