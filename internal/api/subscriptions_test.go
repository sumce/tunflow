package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/sumce/tunflow/internal/storage"
	"github.com/sumce/tunflow/internal/subscription"
)

type failingDelayTester struct {
	err error
}

func (f failingDelayTester) TestNodeDelay(context.Context, subscription.Node) (int, error) {
	return 0, f.err
}

const apiNodeYAML = `proxies:
  - name: API-Node
    type: ss
    server: 192.0.2.90
    port: 8388
    cipher: aes-256-gcm
    password: fixture-password
`

func newAPISubscriptionManager(t *testing.T, client *http.Client) *subscription.Manager {
	t.Helper()
	dir := t.TempDir()
	store, err := storage.Open(context.Background(), filepath.Join(dir, storage.FileName))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	manager, err := subscription.NewManager(subscription.Options{DB: store.DB(), HTTPClient: client})
	if err != nil {
		t.Fatalf("subscription.NewManager: %v", err)
	}
	return manager
}

func TestSubscriptionAndNodeResponsesHideSecrets(t *testing.T) {
	manager := newAPISubscriptionManager(t, nil)
	handler := New(Config{Subscriptions: manager, Nodes: manager})
	createBody, _ := json.Marshal(map[string]any{
		"name": "Local", "kind": "yaml", "content": apiNodeYAML,
	})
	rec := doInterfaceRequest(t, handler, http.MethodPost, "/api/v1/subscriptions", string(createBody),
		map[string]string{"Content-Type": "application/json"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create subscription status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "fixture-password") || strings.Contains(rec.Body.String(), "content") {
		t.Errorf("subscription response leaks source secret: %s", rec.Body.String())
	}
	created := decodeBody[SubscriptionResponse](t, rec)
	if created.Status != "ok" || created.NodeCount != 1 {
		t.Errorf("created subscription = %+v", created)
	}

	rec = doInterfaceRequest(t, handler, http.MethodGet, "/api/v1/nodes", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list nodes status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "fixture-password") || strings.Contains(rec.Body.String(), "config") {
		t.Errorf("node response leaks proxy config: %s", rec.Body.String())
	}
	nodes := decodeBody[NodeListResponse](t, rec)
	if len(nodes.Nodes) != 1 || nodes.Nodes[0].Sources[0].Kind != "subscription" {
		t.Errorf("nodes = %+v", nodes.Nodes)
	}

	manualBody := `{"name":"Manual","type":"trojan","server":"203.0.113.60","port":443,"config":{"password":"manual-password"}}`
	rec = doInterfaceRequest(t, handler, http.MethodPost, "/api/v1/nodes", manualBody,
		map[string]string{"Content-Type": "application/json"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create manual node status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "manual-password") {
		t.Errorf("manual node response leaks credentials: %s", rec.Body.String())
	}
}

func TestSubscriptionURLIsRedactedAndRefreshFailureIsReported(t *testing.T) {
	var fail atomic.Bool
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if fail.Load() {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(apiNodeYAML))
	}))
	defer server.Close()
	manager := newAPISubscriptionManager(t, server.Client())
	handler := New(Config{Subscriptions: manager, Nodes: manager})
	createBody, _ := json.Marshal(map[string]any{
		"name": "Remote", "kind": "url", "url": server.URL + "/private-path?token=fixture-token",
	})
	rec := doInterfaceRequest(t, handler, http.MethodPost, "/api/v1/subscriptions", string(createBody),
		map[string]string{"Content-Type": "application/json"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create subscription status = %d, body = %s", rec.Code, rec.Body.String())
	}
	for _, forbidden := range []string{"fixture-token", "private-path", "userinfo"} {
		if strings.Contains(rec.Body.String(), forbidden) {
			t.Errorf("subscription URL secret %q appears in response: %s", forbidden, rec.Body.String())
		}
	}
	created := decodeBody[SubscriptionResponse](t, rec)
	if created.SourceHost == "" || strings.Contains(created.SourceHost, "/") {
		t.Errorf("sourceHost = %q, want host only", created.SourceHost)
	}

	fail.Store(true)
	rec = doInterfaceRequest(t, handler, http.MethodPost, "/api/v1/subscriptions/"+created.ID+"/refresh", "{}",
		map[string]string{"Content-Type": "application/json"})
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "subscription_refresh_failed") {
		t.Fatalf("refresh failure = %d, body = %s", rec.Code, rec.Body.String())
	}
	rec = doInterfaceRequest(t, handler, http.MethodGet, "/api/v1/nodes", "", nil)
	nodes := decodeBody[NodeListResponse](t, rec)
	if len(nodes.Nodes) != 1 {
		t.Errorf("refresh failure removed previous nodes: %+v", nodes.Nodes)
	}
}

func TestNodeDelayErrorsHaveDistinctCodes(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		wantCode int
		wantBody string
	}{
		{name: "timeout", err: subscription.ErrDelayTimeout, wantCode: http.StatusGatewayTimeout, wantBody: "delay_timeout"},
		{name: "unavailable", err: subscription.ErrDelayUnavailable, wantCode: http.StatusBadGateway, wantBody: "delay_unavailable"},
		{name: "generic", err: subscription.ErrDelayFailed, wantCode: http.StatusBadGateway, wantBody: "delay_failed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			manager := newAPISubscriptionManager(t, nil)
			manager.SetDelayTester(failingDelayTester{err: tc.err})
			handler := New(Config{Subscriptions: manager, Nodes: manager})
			createBody, _ := json.Marshal(map[string]any{
				"name": "Local", "kind": "yaml", "content": apiNodeYAML,
			})
			rec := doInterfaceRequest(t, handler, http.MethodPost, "/api/v1/subscriptions", string(createBody),
				map[string]string{"Content-Type": "application/json"})
			if rec.Code != http.StatusCreated {
				t.Fatalf("create subscription status = %d, body = %s", rec.Code, rec.Body.String())
			}
			nodes := decodeBody[NodeListResponse](t, doInterfaceRequest(t, handler, http.MethodGet, "/api/v1/nodes", "", nil))
			if len(nodes.Nodes) != 1 {
				t.Fatalf("nodes = %+v", nodes.Nodes)
			}
			rec = doInterfaceRequest(t, handler, http.MethodPost, "/api/v1/nodes/"+nodes.Nodes[0].ID+"/delay", "{}",
				map[string]string{"Content-Type": "application/json"})
			if rec.Code != tc.wantCode || !strings.Contains(rec.Body.String(), tc.wantBody) {
				t.Fatalf("status=%d body=%s, want %d %s", rec.Code, rec.Body.String(), tc.wantCode, tc.wantBody)
			}
		})
	}
}
