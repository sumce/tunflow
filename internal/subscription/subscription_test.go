package subscription

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/sumce/tunflow/internal/storage"
)

const testSubscriptionYAML = `proxies:
  - name: HK-1
    type: ss
    server: 192.0.2.10
    port: 8388
    cipher: aes-256-gcm
    password: fixture-password
  - name: HK-1-alias
    type: ss
    server: 192.0.2.10
    port: 8388
    cipher: aes-256-gcm
    password: fixture-password
  - name: Bad-Entry
    type: ss
    port: 8388
  - name: JP-1
    type: trojan
    server: 203.0.113.20
    port: 443
    password: fixture-password
  - name: Chained
    type: trojan
    server: 203.0.113.30
    port: 443
    password: fixture-password
    dialer-proxy: HK-1
rules:
  - MATCH,DIRECT
dns:
  enable: true
tun:
  enable: true
proxy-groups:
  - name: ignored
    type: select
    proxies: [HK-1]
`

func newTestManager(t *testing.T, client *http.Client) (*Manager, *storage.Store) {
	t.Helper()
	dir := t.TempDir()
	store, err := storage.Open(context.Background(), filepath.Join(dir, storage.FileName))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	manager, err := NewManager(Options{DB: store.DB(), HTTPClient: client})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	return manager, store
}

func TestParseSubscriptionOnlyReadsProxiesAndDeduplicates(t *testing.T) {
	nodes, skipped, err := parseSubscription([]byte(testSubscriptionYAML))
	if err != nil {
		t.Fatalf("parseSubscription: %v", err)
	}
	if skipped != 2 {
		t.Errorf("skipped = %d, want 2", skipped)
	}
	if len(nodes) != 2 {
		t.Fatalf("nodes = %d, want 2", len(nodes))
	}
	first := nodes[0]
	if first.Node.Name != "HK-1" || first.Node.Type != "ss" || first.Node.Port != 8388 {
		t.Errorf("first node = %+v", first.Node)
	}
	if len(first.Origins) != 2 || first.Origins[1] != "HK-1-alias" {
		t.Errorf("origins = %v, want both source names", first.Origins)
	}
	if _, found := first.Node.Config["name"]; !found {
		t.Error("stored config is missing its name")
	}
	for _, systemKey := range []string{"rules", "dns", "tun", "proxy-groups"} {
		if _, found := first.Node.Config[systemKey]; found {
			t.Errorf("node config imported system setting %q", systemKey)
		}
	}
}

func TestRefreshFailureKeepsPreviousNodes(t *testing.T) {
	var fail atomic.Bool
	var invalid atomic.Bool
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		switch {
		case fail.Load():
			http.Error(w, "upstream unavailable", http.StatusBadGateway)
		case invalid.Load():
			_, _ = w.Write([]byte("proxies: not-a-list\n"))
		default:
			_, _ = w.Write([]byte(testSubscriptionYAML))
		}
	}))
	defer server.Close()
	manager, _ := newTestManager(t, server.Client())
	ctx := context.Background()
	rawURL := server.URL + "/sub?token=fixture-token"
	sub, err := manager.Create(ctx, CreateSubscriptionRequest{Name: "Primary", URL: rawURL})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if sub.Status != StatusOK || sub.NodeCount != 2 || sub.LastSuccessAt == "" {
		t.Fatalf("created subscription = %+v", sub)
	}
	if strings.Contains(sub.LastError, "fixture-token") {
		t.Errorf("lastError leaks the subscription token: %q", sub.LastError)
	}
	nodes, err := manager.ListNodes(ctx)
	if err != nil || len(nodes) != 2 {
		t.Fatalf("ListNodes = %d, %v", len(nodes), err)
	}

	fail.Store(true)
	if _, err := manager.Refresh(ctx, sub.ID); !errors.Is(err, ErrFetchFailed) {
		t.Fatalf("Refresh fetch error = %v, want ErrFetchFailed", err)
	}
	current, ok, err := manager.Get(ctx, sub.ID)
	if err != nil || !ok {
		t.Fatalf("Get: ok=%v err=%v", ok, err)
	}
	if current.Status != StatusError || current.NodeCount != 2 || current.LastSuccessAt == "" {
		t.Errorf("subscription after fetch failure = %+v", current)
	}
	if strings.Contains(current.LastError, "fixture-token") {
		t.Errorf("lastError leaks the subscription token: %q", current.LastError)
	}
	nodes, err = manager.ListNodes(ctx)
	if err != nil || len(nodes) != 2 {
		t.Fatalf("ListNodes after fetch failure = %d, %v", len(nodes), err)
	}

	fail.Store(false)
	invalid.Store(true)
	if _, err := manager.Refresh(ctx, sub.ID); !errors.Is(err, ErrParseFailed) {
		t.Fatalf("Refresh parse error = %v, want ErrParseFailed", err)
	}
	nodes, err = manager.ListNodes(ctx)
	if err != nil || len(nodes) != 2 {
		t.Fatalf("ListNodes after parse failure = %d, %v", len(nodes), err)
	}
}

func TestSubscriptionFetchUsesClashCompatibleUserAgent(t *testing.T) {
	var gotUA atomic.Value
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA.Store(r.UserAgent())
		w.Header().Set("Content-Type", "text/html; charset=UTF-8")
		if !strings.Contains(strings.ToLower(r.UserAgent()), "clash") {
			_, _ = w.Write([]byte("<html><body>use a Clash/Mihomo client to fetch this subscription</body></html>"))
			return
		}
		_, _ = w.Write([]byte(testSubscriptionYAML))
	}))
	defer server.Close()

	manager, _ := newTestManager(t, server.Client())
	sub, err := manager.Create(context.Background(), CreateSubscriptionRequest{
		Name: "Provider format", Kind: KindURL,
		URL: server.URL + "/sub?token=fixture-token",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if sub.Status != StatusOK || sub.NodeCount != 2 {
		t.Fatalf("subscription = %+v, want two imported nodes", sub)
	}
	ua, _ := gotUA.Load().(string)
	if !strings.Contains(strings.ToLower(ua), "clash") {
		t.Fatalf("subscription fetch User-Agent = %q, want a Clash-compatible identity", ua)
	}
}

func TestSubscriptionsDeduplicateNodesAndPreserveSources(t *testing.T) {
	manager, _ := newTestManager(t, nil)
	ctx := context.Background()
	first, err := manager.Create(ctx, CreateSubscriptionRequest{
		Name: "First", Kind: KindYAML, Content: `proxies:
  - name: First Name
    type: ss
    server: 192.0.2.30
    port: 8388
    cipher: aes-256-gcm
    password: fixture-password
`,
	})
	if err != nil {
		t.Fatalf("Create first: %v", err)
	}
	second, err := manager.Create(ctx, CreateSubscriptionRequest{
		Name: "Second", Kind: KindYAML, Content: `proxies:
  - name: Second Name
    type: ss
    server: 192.0.2.30
    port: 8388
    cipher: aes-256-gcm
    password: fixture-password
`,
	})
	if err != nil {
		t.Fatalf("Create second: %v", err)
	}
	nodes, err := manager.ListNodes(ctx)
	if err != nil {
		t.Fatalf("ListNodes: %v", err)
	}
	if len(nodes) != 1 || len(nodes[0].Sources) != 2 || nodes[0].Name != "First Name" {
		t.Fatalf("deduplicated node = %+v", nodes)
	}
	for _, sub := range []Subscription{first, second} {
		current, ok, err := manager.Get(ctx, sub.ID)
		if err != nil || !ok || current.NodeCount != 1 {
			t.Errorf("subscription %s node count = %+v, %v", sub.ID, current, err)
		}
	}
	if err := manager.Delete(ctx, first.ID); err != nil {
		t.Fatalf("Delete first subscription: %v", err)
	}
	nodes, err = manager.ListNodes(ctx)
	if err != nil || len(nodes) != 1 || len(nodes[0].Sources) != 1 {
		t.Fatalf("node after one source deletion = %+v, %v", nodes, err)
	}
}

func TestDeletingReferencedSubscriptionOrNodeIsRejected(t *testing.T) {
	manager, store := newTestManager(t, nil)
	ctx := context.Background()
	sub, err := manager.Create(ctx, CreateSubscriptionRequest{
		Name: "Protected", Kind: KindYAML, Content: `proxies:
  - name: Selected
    type: trojan
    server: 203.0.113.40
    port: 443
    password: fixture-password
`,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	nodes, err := manager.ListNodes(ctx)
	if err != nil || len(nodes) != 1 {
		t.Fatalf("ListNodes: %d, %v", len(nodes), err)
	}
	if _, err := store.DB().ExecContext(ctx, `INSERT INTO interfaces
		(id, name, source_ip, exit_mode, node_id, socks5_host, socks5_port,
		 socks5_username, socks5_password, state, last_error, core_version, device, created_at, updated_at)
		VALUES ('if_testnode', 'lan-a', '192.0.2.50', 'node', ?, '', 0, '', '', 'stopped', '', 'v1.19.35', 'tftestnode',
		'2026-12-18T00:00:00Z', '2026-12-18T00:00:00Z')`, nodes[0].ID); err != nil {
		t.Fatalf("insert test interface: %v", err)
	}
	if err := manager.Delete(ctx, sub.ID); !errors.Is(err, ErrSubscriptionInUse) {
		t.Fatalf("Delete referenced subscription = %v, want ErrSubscriptionInUse", err)
	}
	if err := manager.DeleteNode(ctx, nodes[0].ID); !errors.Is(err, ErrNodeManaged) {
		t.Fatalf("Delete subscription node = %v, want ErrNodeManaged", err)
	}
}

func TestRefreshRetainsReferencedNodeAsDetached(t *testing.T) {
	manager, store := newTestManager(t, nil)
	ctx := context.Background()
	sub, err := manager.Create(ctx, CreateSubscriptionRequest{
		Name: "Changing", Kind: KindYAML, Content: `proxies:
  - name: Old
    type: trojan
    server: 203.0.113.70
    port: 443
    password: fixture-password
`,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	nodes, err := manager.ListNodes(ctx)
	if err != nil || len(nodes) != 1 {
		t.Fatalf("ListNodes: %d, %v", len(nodes), err)
	}
	if _, err := store.DB().ExecContext(ctx, `INSERT INTO interfaces
		(id, name, source_ip, exit_mode, node_id, socks5_host, socks5_port,
		 socks5_username, socks5_password, state, last_error, core_version, device, created_at, updated_at)
		VALUES ('if_testdetach', 'lan-a', '192.0.2.51', 'node', ?, '', 0, '', '', 'stopped', '', 'v1.19.35', 'tftestdetach',
		'2026-12-18T00:00:00Z', '2026-12-18T00:00:00Z')`, nodes[0].ID); err != nil {
		t.Fatalf("insert test interface: %v", err)
	}
	newContent := `proxies:
  - name: New
    type: trojan
    server: 203.0.113.71
    port: 443
    password: fixture-password
`
	if _, err := manager.Update(ctx, sub.ID, UpdateSubscriptionRequest{Content: &newContent}); err != nil {
		t.Fatalf("Update content: %v", err)
	}
	oldNode, ok, err := manager.GetNode(ctx, nodes[0].ID)
	if err != nil || !ok {
		t.Fatalf("GetNode(old): ok=%v err=%v", ok, err)
	}
	if !oldNode.Detached || len(oldNode.Sources) != 0 {
		t.Errorf("old node after refresh = %+v, want detached with no sources", oldNode)
	}
	nodes, err = manager.ListNodes(ctx)
	if err != nil || len(nodes) != 2 {
		t.Fatalf("ListNodes after refresh = %d, %v, want old referenced + new", len(nodes), err)
	}
}

func TestGuardedNodesSurviveDeletionAndRefresh(t *testing.T) {
	manager, store := newTestManager(t, nil)
	ctx := context.Background()
	sub, err := manager.Create(ctx, CreateSubscriptionRequest{
		Name: "Guarded", Kind: KindYAML, Content: `proxies:
  - name: Guarded
    type: trojan
    server: 203.0.113.80
    port: 443
    password: fixture-password
`,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	nodes, err := manager.ListNodes(ctx)
	if err != nil || len(nodes) != 1 {
		t.Fatalf("ListNodes: %d, %v", len(nodes), err)
	}
	nodeID := nodes[0].ID
	if _, err := store.DB().ExecContext(ctx, `INSERT INTO node_guards
		(node_id, owner_interface_id, created_at)
		VALUES (?, 'if_switch', '2026-12-18T00:00:00Z')`, nodeID); err != nil {
		t.Fatalf("insert guard: %v", err)
	}
	if err := manager.Delete(ctx, sub.ID); !errors.Is(err, ErrSubscriptionInUse) {
		t.Fatalf("Delete guarded subscription = %v, want ErrSubscriptionInUse", err)
	}

	newContent := `proxies:
  - name: Replacement
    type: trojan
    server: 203.0.113.81
    port: 443
    password: fixture-password
`
	if _, err := manager.Update(ctx, sub.ID, UpdateSubscriptionRequest{Content: &newContent}); err != nil {
		t.Fatalf("refresh guarded subscription: %v", err)
	}
	if guarded, ok, err := manager.GetNode(ctx, nodeID); err != nil || !ok {
		t.Fatalf("guarded node disappeared during refresh: ok=%v err=%v", ok, err)
	} else if !guarded.Detached || len(guarded.Sources) != 0 {
		t.Fatalf("guarded node after refresh = %+v, want detached", guarded)
	}

	if _, err := store.DB().ExecContext(ctx, `DELETE FROM node_guards WHERE node_id = ?`, nodeID); err != nil {
		t.Fatalf("release guard: %v", err)
	}
	finalContent := `proxies:
  - name: Final
    type: trojan
    server: 203.0.113.82
    port: 443
    password: fixture-password
`
	if _, err := manager.Update(ctx, sub.ID, UpdateSubscriptionRequest{Content: &finalContent}); err != nil {
		t.Fatalf("refresh after guard release: %v", err)
	}
	if _, ok, err := manager.GetNode(ctx, nodeID); err != nil || ok {
		t.Fatalf("released orphan node still present: ok=%v err=%v", ok, err)
	}
}
