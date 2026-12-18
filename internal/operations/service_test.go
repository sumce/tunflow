package operations

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sumce/tunflow/internal/storage"
	"github.com/sumce/tunflow/internal/subscription"
)

func TestScheduledRefreshAndRecovery(t *testing.T) {
	ctx := context.Background()
	db, err := storage.Open(ctx, filepath.Join(t.TempDir(), storage.FileName))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var attempts atomic.Int32
	var fail atomic.Bool
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		if fail.Load() {
			w.WriteHeader(503)
			return
		}
		w.Write([]byte("proxies:\n - {name: lab, type: http, server: 203.0.113.9, port: 1234}\n"))
	}))
	defer server.Close()
	now := time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC)
	subs, err := subscription.NewManager(subscription.Options{DB: db.DB(), HTTPClient: server.Client(), Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	item, err := subs.Create(ctx, subscription.CreateSubscriptionRequest{Name: "one", Kind: subscription.KindURL, URL: server.URL + "/one"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := subs.Create(ctx, subscription.CreateSubscriptionRequest{Name: "two", Kind: subscription.KindURL, URL: server.URL + "/two"})
	if err != nil {
		t.Fatal(err)
	}
	open := func() *Service {
		svc, err := New(ctx, db, subs, nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return svc
	}
	svc := open()
	if svc.Save(ctx, Config{Refresh: map[string]int{item.ID: 4}}) == nil {
		t.Fatal("unbounded refresh accepted")
	}
	if err = svc.Save(ctx, Config{Refresh: map[string]int{item.ID: 10, other.ID: 60}}); err != nil {
		t.Fatal(err)
	}
	svc = open()
	fail.Store(true)
	advance := func(mins int, requests int32) {
		now = now.Add(time.Duration(mins) * time.Minute)
		svc.refresh(ctx, now)
		if attempts.Load() != requests {
			t.Fatalf("at %s expected %d requests, got %d", now, requests, attempts.Load())
		}
	}
	advance(9, 2)
	advance(1, 3)
	advance(1, 4)
	advance(1, 4)
	result, ok, err := subs.Get(ctx, item.ID)
	if err != nil || !ok || result.Status != subscription.StatusError || result.NodeCount != 1 || svc.retry[item.ID].Failures != 2 {
		t.Fatal("failed refresh discarded previous state or retry schedule")
	}
	fail.Store(false)
	advance(1, 5)
	if svc.retry[item.ID].Failures != 0 {
		t.Error("retry not reset on recovery")
	}
	advance(47, 7)
	if err = svc.Save(ctx, Config{Refresh: map[string]int{}}); err != nil {
		t.Fatal(err)
	}
	advance(120, 7)
}
func TestStableVersionsAndOptIn(t *testing.T) {
	for _, v := range [][2]string{{"v1.10.1", "v1.9.22"}, {"v1.0.15", "v1.0.4"}, {"v2.0.0", "v1.999.999"}} {
		if !newer(v[0], v[1]) || newer(v[1], v[0]) || newer(v[0], v[0]) {
			t.Fatal(v)
		}
	}
	if newer("v2.0.0-rc", "v1.0.0") || valid(Config{Refresh: map[string]int{}, AutoActivate: true}) {
		t.Fatal("unsafe automatic activation")
	}
}
