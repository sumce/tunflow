package iface

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sumce/tunflow/internal/subscription"
)

func insertNodeRecord(t *testing.T, manager *Manager, node subscription.Node) {
	t.Helper()
	if _, err := manager.db.ExecContext(context.Background(), `INSERT INTO nodes
		(id, fingerprint, name, type, server, port, config_json, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, '{}', '2026-12-18T00:00:00Z', '2026-12-18T00:00:00Z')`,
		node.ID, "fp-"+node.ID, node.Name, node.Type, node.Server, node.Port); err != nil {
		t.Fatalf("insert node %s: %v", node.ID, err)
	}
}

func TestManagerSwitchProtectsNewNodeDuringConcurrentSubscriptionRefresh(t *testing.T) {
	ctx := context.Background()
	manager, backend := newTestManager(t)
	subscriptionManager, err := subscription.NewManager(subscription.Options{DB: manager.db})
	if err != nil {
		t.Fatalf("subscription.NewManager: %v", err)
	}
	manager.nodes = subscriptionManager

	sub, err := subscriptionManager.Create(ctx, subscription.CreateSubscriptionRequest{
		Name: "switching", Kind: subscription.KindYAML, Content: `proxies:
  - name: Node-A
    type: trojan
    server: 203.0.113.11
    port: 443
    password: fixture-password
  - name: Node-B
    type: trojan
    server: 203.0.113.12
    port: 443
    password: fixture-password
`})
	if err != nil {
		t.Fatalf("create subscription: %v", err)
	}
	nodes, err := subscriptionManager.ListNodes(ctx)
	if err != nil {
		t.Fatalf("ListNodes: %v", err)
	}
	ids := make(map[string]string, len(nodes))
	for _, node := range nodes {
		ids[node.Name] = node.ID
	}
	aID, bID := ids["Node-A"], ids["Node-B"]
	if aID == "" || bID == "" {
		t.Fatalf("node IDs = %v", ids)
	}
	if _, err := manager.PrepareCore(ctx, "v1.19.35"); err != nil {
		t.Fatalf("PrepareCore: %v", err)
	}
	item, err := manager.Create(ctx, CreateRequest{
		Name: "lan-a", SourceIP: "192.168.1.50", ExitMode: ExitModeNode, NodeID: aID,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := manager.Start(ctx, item.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}

	entered := make(chan struct{})
	release := make(chan struct{})
	backend.mu.Lock()
	backend.startHook = func(spec EngineSpec) error {
		if spec.NodeID != bID {
			return nil
		}
		close(entered)
		<-release
		return errors.New("synthetic candidate failure")
	}
	backend.mu.Unlock()

	done := make(chan error, 1)
	go func() {
		_, updateErr := manager.Update(ctx, item.ID, UpdateRequest{
			Name: "lan-a", SourceIP: "192.168.1.50", ExitMode: ExitModeNode, NodeID: bID,
		})
		done <- updateErr
	}()

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("switch did not reach the candidate engine start")
	}

	// The refresh removes both old node sources while the candidate engine is
	// being started. The new node is protected by its operation guard; the old
	// node is still referenced by the uncommitted interface row.
	newContent := `proxies:
  - name: Node-C
    type: trojan
    server: 203.0.113.13
    port: 443
    password: fixture-password
`
	if _, err := subscriptionManager.Update(ctx, sub.ID, subscription.UpdateSubscriptionRequest{Content: &newContent}); err != nil {
		t.Fatalf("refresh during switch: %v", err)
	}
	for name, id := range map[string]string{"Node-A": aID, "Node-B": bID} {
		if _, ok, err := subscriptionManager.GetNode(ctx, id); err != nil || !ok {
			t.Fatalf("%s disappeared during switch: ok=%v err=%v", name, ok, err)
		}
	}

	close(release)
	select {
	case err := <-done:
		if !errors.Is(err, ErrApplyFailed) {
			t.Fatalf("Update error = %v, want ErrApplyFailed", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Update did not finish after the candidate failure")
	}

	current, ok, err := manager.Get(ctx, item.ID)
	if err != nil || !ok {
		t.Fatalf("Get after rollback: ok=%v err=%v", ok, err)
	}
	if current.State != StateRunning || current.NodeID != aID {
		t.Fatalf("interface after rollback = %+v", current)
	}
	if _, ok, err := subscriptionManager.GetNode(ctx, aID); err != nil || !ok {
		t.Fatalf("old node was not restored: ok=%v err=%v", ok, err)
	}
	// The failed candidate is no longer referenced, so guard release cleans it.
	if _, ok, err := subscriptionManager.GetNode(ctx, bID); err != nil {
		t.Fatalf("GetNode(candidate): %v", err)
	} else if ok {
		t.Fatalf("candidate node %s survived as an orphan after the failed switch", bID)
	}
}

func TestManagerSwitchCompletesAfterRequestCancellation(t *testing.T) {
	ctx := context.Background()
	provider := &fakeNodeProvider{nodes: map[string]subscription.Node{
		"nd_a": testNode("nd_a", "A", "trojan", "203.0.113.21", 443),
		"nd_b": testNode("nd_b", "B", "trojan", "203.0.113.22", 443),
	}}
	manager, backend := newTestManagerWithNodes(t, provider)
	for _, node := range provider.nodes {
		insertNodeRecord(t, manager, node)
	}
	if _, err := manager.PrepareCore(ctx, "v1.19.35"); err != nil {
		t.Fatalf("PrepareCore: %v", err)
	}
	item, err := manager.Create(ctx, CreateRequest{
		Name: "lan-a", SourceIP: "192.168.1.50", ExitMode: ExitModeNode, NodeID: "nd_a",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := manager.Start(ctx, item.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}

	entered := make(chan struct{})
	release := make(chan struct{})
	backend.mu.Lock()
	backend.startHook = func(spec EngineSpec) error {
		if spec.NodeID != "nd_b" {
			return nil
		}
		close(entered)
		<-release
		return errors.New("synthetic candidate failure")
	}
	backend.mu.Unlock()

	requestCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, updateErr := manager.Update(requestCtx, item.ID, UpdateRequest{
			Name: "lan-a", SourceIP: "192.168.1.50", ExitMode: ExitModeNode, NodeID: "nd_b",
		})
		done <- updateErr
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("switch did not reach the candidate engine start")
	}
	cancel()
	close(release)
	select {
	case err := <-done:
		if !errors.Is(err, ErrApplyFailed) {
			t.Fatalf("Update error = %v, want ErrApplyFailed (not request cancellation)", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Update did not finish after the request was cancelled")
	}
	current, ok, err := manager.Get(ctx, item.ID)
	if err != nil || !ok {
		t.Fatalf("Get after cancellation rollback: ok=%v err=%v", ok, err)
	}
	if current.State != StateRunning || current.NodeID != "nd_a" {
		t.Fatalf("interface after cancellation = %+v", current)
	}
}

func TestManagerSwitchRollsBackWhenCandidatePersistenceFails(t *testing.T) {
	ctx := context.Background()
	provider := &fakeNodeProvider{nodes: map[string]subscription.Node{
		"nd_a": testNode("nd_a", "A", "trojan", "203.0.113.31", 443),
		"nd_b": testNode("nd_b", "B", "trojan", "203.0.113.32", 443),
	}}
	manager, backend := newTestManagerWithNodes(t, provider)
	for _, node := range provider.nodes {
		insertNodeRecord(t, manager, node)
	}
	if _, err := manager.PrepareCore(ctx, "v1.19.35"); err != nil {
		t.Fatalf("PrepareCore: %v", err)
	}
	item, err := manager.Create(ctx, CreateRequest{
		Name: "lan-a", SourceIP: "192.168.1.50", ExitMode: ExitModeNode, NodeID: "nd_a",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := manager.Start(ctx, item.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if _, err := manager.db.ExecContext(ctx, `CREATE TRIGGER fail_candidate_update
		BEFORE UPDATE ON interfaces
		WHEN NEW.node_id = 'nd_b'
		BEGIN
			SELECT RAISE(ABORT, 'injected candidate persistence failure');
		END`); err != nil {
		t.Fatalf("create failure trigger: %v", err)
	}

	_, err = manager.Update(ctx, item.ID, UpdateRequest{
		Name: "lan-a", SourceIP: "192.168.1.50", ExitMode: ExitModeNode, NodeID: "nd_b",
	})
	if !errors.Is(err, ErrApplyFailed) {
		t.Fatalf("Update error = %v, want ErrApplyFailed", err)
	}
	current, ok, err := manager.Get(ctx, item.ID)
	if err != nil || !ok {
		t.Fatalf("Get after persistence failure: ok=%v err=%v", ok, err)
	}
	if current.State != StateRunning || current.NodeID != "nd_a" {
		t.Fatalf("interface after persistence failure = %+v", current)
	}
	backend.mu.Lock()
	starts := len(backend.started)
	if !backend.stopProtected || backend.protected != "" {
		t.Error("rollback must keep protection through candidate cleanup then release it")
	}
	backend.mu.Unlock()
	if starts != 3 {
		t.Fatalf("engine starts = %d, want old + candidate + restored old", starts)
	}
}

func TestManagerSwitchFailureWithoutRestoreIsReported(t *testing.T) {
	ctx := context.Background()
	provider := &fakeNodeProvider{nodes: map[string]subscription.Node{
		"nd_a": testNode("nd_a", "A", "trojan", "203.0.113.41", 443),
		"nd_b": testNode("nd_b", "B", "trojan", "203.0.113.42", 443),
	}}
	manager, backend := newTestManagerWithNodes(t, provider)
	for _, node := range provider.nodes {
		insertNodeRecord(t, manager, node)
	}
	if _, err := manager.PrepareCore(ctx, "v1.19.35"); err != nil {
		t.Fatalf("PrepareCore: %v", err)
	}
	item, err := manager.Create(ctx, CreateRequest{
		Name: "lan-a", SourceIP: "192.168.1.50", ExitMode: ExitModeNode, NodeID: "nd_a",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := manager.Start(ctx, item.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	// Reject the candidate and the rollback of the old node.
	backend.mu.Lock()
	backend.startHook = func(spec EngineSpec) error {
		if spec.NodeID == "nd_b" || spec.NodeID == "nd_a" {
			return errors.New("synthetic engine failure")
		}
		return nil
	}
	backend.mu.Unlock()
	_, err = manager.Update(ctx, item.ID, UpdateRequest{
		Name: "lan-a", SourceIP: "192.168.1.50", ExitMode: ExitModeNode, NodeID: "nd_b",
	})
	if !errors.Is(err, ErrRollbackFailed) {
		t.Fatalf("Update error = %v, want ErrRollbackFailed", err)
	}
	if !strings.Contains(err.Error(), "new configuration error") {
		t.Errorf("rollback error does not describe both failures: %v", err)
	}
	current, ok, err := manager.Get(ctx, item.ID)
	if err != nil || !ok {
		t.Fatalf("Get after failed rollback: ok=%v err=%v", ok, err)
	}
	if current.State == StateRunning {
		t.Fatalf("interface still reports running after failed rollback: %+v", current)
	}
	if current.NodeID != "nd_a" {
		t.Fatalf("interface after failed rollback = %+v, want previous node", current)
	}
	if backend.protected != item.ID {
		t.Fatal("failed rollback released the old traffic selection")
	}
	if _, err := manager.Stop(ctx, item.ID); err != nil || backend.protected != "" {
		t.Fatalf("explicit stop did not release protection: %v", err)
	}
}

func TestManagerRestartRebuildsRuntime(t *testing.T) {
	ctx := context.Background()
	manager, backend := newTestManager(t)
	if _, err := manager.PrepareCore(ctx, "v1.19.35"); err != nil {
		t.Fatalf("PrepareCore: %v", err)
	}
	item, err := manager.Create(ctx, CreateRequest{
		Name: "lan-a", SourceIP: "192.168.1.50", Socks5Host: "203.0.113.50", Socks5Port: 1080,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := manager.Start(ctx, item.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	backend.protectErr = errors.New("guard collision")
	if _, err := manager.Restart(ctx, item.ID); err == nil || backend.stopped != 0 {
		t.Fatal("restart must not stop the engine if protection is unavailable")
	}
	backend.protectErr = nil
	restarted, err := manager.Restart(ctx, item.ID)
	if err != nil || restarted.State != StateRunning {
		t.Fatalf("Restart = %+v, %v", restarted, err)
	}
	status, err := manager.Runtime(ctx)
	if err != nil {
		t.Fatalf("Runtime: %v", err)
	}
	if !status.Running || status.RunningInterfaces != 1 || status.RunningVersion != "v1.19.35" {
		t.Fatalf("runtime status after start = %+v", status)
	}
	backend.mu.Lock()
	starts := len(backend.started)
	stops := backend.stopped
	if !backend.stopProtected || backend.protected != "" {
		t.Error("restart must protect before stopping and release after verification")
	}
	backend.mu.Unlock()
	if starts != 2 || stops < 1 {
		t.Fatalf("starts=%d stops=%d, want a rebuilt engine", starts, stops)
	}
}

func TestUnavailableExitKeepsOriginalEngine(t *testing.T) {
	ctx := context.Background()
	manager, backend := newTestManager(t)
	if _, err := manager.PrepareCore(ctx, "v1.19.35"); err != nil {
		t.Fatal(err)
	}
	item, err := manager.Create(ctx, CreateRequest{
		Name: "lan-a", SourceIP: "192.168.1.50", Socks5Host: "203.0.113.50", Socks5Port: 1080,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = manager.Start(ctx, item.ID); err != nil {
		t.Fatal(err)
	}
	defer manager.Shutdown(ctx)
	probe := &fakeDelayBackend{err: ErrProbeUnavailable}
	manager.delay = probe
	change := UpdateRequest{Name: item.Name, SourceIP: item.SourceIP, Socks5Host: "203.0.113.51", Socks5Port: 1080}
	if _, err := manager.Update(ctx, item.ID, change); !errors.Is(err, ErrExitUnavailable) {
		t.Fatalf("preflight failure = %v", err)
	}
	current, ok, err := manager.Get(ctx, item.ID)
	if err != nil || !ok || current.Socks5Host != item.Socks5Host || current.State != StateRunning ||
		backend.stopped != 0 || backend.protected != "" || !probe.spec.Preflight ||
		!strings.Contains(probe.config, change.Socks5Host) {
		t.Fatalf("failed preflight disturbed the old exit or probed the wrong one: %v", err)
	}
	probe.err = nil
	updated, err := manager.Update(ctx, item.ID, change)
	if err != nil || updated.Socks5Host != change.Socks5Host || !backend.stopProtected || backend.protected != "" {
		t.Fatalf("switch after recovery failed: %v", err)
	}
}

func TestManagerDiagnosticsDistinguishesEgressFailure(t *testing.T) {
	provider := &fakeNodeProvider{nodes: map[string]subscription.Node{
		"nd_a": testNode("nd_a", "A", "trojan", "203.0.113.61", 443),
	}}
	manager, backend := newTestManagerWithNodes(t, provider)
	insertNodeRecord(t, manager, provider.nodes["nd_a"])
	if _, err := manager.PrepareCore(context.Background(), "v1.19.35"); err != nil {
		t.Fatalf("PrepareCore: %v", err)
	}
	item, err := manager.Create(context.Background(), CreateRequest{
		Name: "lan-a", SourceIP: "192.168.1.50", ExitMode: ExitModeNode, NodeID: "nd_a",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := manager.Start(context.Background(), item.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	probe := &fakeDelayBackend{delay: 37}
	manager.delay = probe
	originalProbe := probeExitTCP
	probeExitTCP = func(context.Context, string, int) error { return nil }
	t.Cleanup(func() { probeExitTCP = originalProbe })

	healthy, err := manager.Diagnose(context.Background(), item.ID)
	if err != nil {
		t.Fatalf("Diagnose: %v", err)
	}
	if healthy.Overall != DiagnosticOverallHealthy {
		t.Fatalf("healthy diagnostics = %+v", healthy)
	}
	if len(healthy.Checks) != len(diagnosticCheckIDs) {
		t.Fatalf("checks = %d, want %d", len(healthy.Checks), len(diagnosticCheckIDs))
	}
	egress := findCheck(healthy.Checks, "proxyEgress")
	if egress == nil || egress.Status != DiagnosticOK || egress.LatencyMs == nil || *egress.LatencyMs != 37 {
		t.Fatalf("egress check = %+v", egress)
	}

	probe.err = ErrProbeTimeout
	degraded, err := manager.Diagnose(context.Background(), item.ID)
	if err != nil {
		t.Fatalf("Diagnose with egress failure: %v", err)
	}
	if degraded.Overall != DiagnosticOverallDegraded {
		t.Fatalf("degraded diagnostics = %+v", degraded)
	}
	egress = findCheck(degraded.Checks, "proxyEgress")
	if egress == nil || egress.Status != DiagnosticFailed || !strings.Contains(egress.Message, "timed out") {
		t.Fatalf("failed egress check = %+v", egress)
	}

	// An unreachable TCP exit must stay visible even if the separate egress
	// probe happens to succeed. Otherwise a failed exit could be reported as
	// healthy just because one component check passed.
	probe.err = nil
	probeExitTCP = func(context.Context, string, int) error { return errors.New("connection refused") }
	tcpFailed, err := manager.Diagnose(context.Background(), item.ID)
	if err != nil {
		t.Fatalf("Diagnose with TCP failure: %v", err)
	}
	if tcpFailed.Overall != DiagnosticOverallDegraded {
		t.Fatalf("TCP failure diagnostics = %+v", tcpFailed)
	}
	connectivity := findCheck(tcpFailed.Checks, "nodeConnectivity")
	if connectivity == nil || connectivity.Status != DiagnosticFailed || !strings.Contains(connectivity.Message, "refused") {
		t.Fatalf("connectivity check = %+v", connectivity)
	}
	if egress = findCheck(tcpFailed.Checks, "proxyEgress"); egress == nil || egress.Status != DiagnosticOK {
		t.Fatalf("egress check after TCP failure = %+v", egress)
	}
	probeExitTCP = func(context.Context, string, int) error { return nil }

	backend.mu.Lock()
	backend.diagnose = []DiagnosticCheck{{ID: "tun", Status: DiagnosticFailed, Message: "TUN device disappeared"}}
	backend.mu.Unlock()
	failed, err := manager.Diagnose(context.Background(), item.ID)
	if err != nil {
		t.Fatalf("Diagnose with TUN failure: %v", err)
	}
	if failed.Overall != DiagnosticOverallFailed {
		t.Fatalf("failed diagnostics = %+v", failed)
	}
}

func findCheck(checks []DiagnosticCheck, id string) *DiagnosticCheck {
	for i := range checks {
		if checks[i].ID == id {
			return &checks[i]
		}
	}
	return nil
}
