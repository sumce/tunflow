package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	iface "github.com/sumce/tunflow/internal/interface"
	"github.com/sumce/tunflow/internal/monitor"
	"github.com/sumce/tunflow/internal/quality"
	"github.com/sumce/tunflow/internal/subscription"
)

type dashboardTraffic struct{ snapshot map[string]*iface.Traffic }

func (d *dashboardTraffic) Traffic(context.Context) map[string]*iface.Traffic { return d.snapshot }

type qualitySettings map[string]string

func (s qualitySettings) GetSetting(_ context.Context, key string) (string, bool, error) {
	v, ok := s[key]
	return v, ok, nil
}
func (s qualitySettings) SetSetting(_ context.Context, key, value string) error {
	s[key] = value
	return nil
}

type qualityCatalog struct{ node subscription.Node }

func (c *qualityCatalog) GetNode(_ context.Context, id string) (subscription.Node, bool, error) {
	return c.node, id == c.node.ID, nil
}
func (c *qualityCatalog) TestNodeDelay(_ context.Context, id string) (subscription.DelayResult, error) {
	return subscription.DelayResult{NodeID: id, DelayMs: 37, TestedAt: time.Now().UTC()}, nil
}

type qualitySpeed struct{ delay time.Duration }

func (s *qualitySpeed) TestNodeSpeed(ctx context.Context, _ subscription.Node, opts iface.SpeedTestOptions) (iface.SpeedTestResult, error) {
	if s.delay > 0 {
		select {
		case <-time.After(s.delay):
		case <-ctx.Done():
			return iface.SpeedTestResult{}, ctx.Err()
		}
	}
	if opts.OnProgress != nil {
		opts.OnProgress(1024)
	}
	return iface.SpeedTestResult{Bytes: 1024, ElapsedMs: 100, TTFBMs: 10, BytesPerSecond: 10240}, nil
}

func TestSystemInfoIncludesBuildMetadata(t *testing.T) {
	h := New(Config{Version: "0.1.0-alpha.2-r13", WebUIVersion: "0.1.0-alpha.2-r13", Revision: "r13", Commit: "abc123def456", BuildTime: "2026-12-18T15:00:00Z"})
	got := decodeBody[SystemInfoResponse](t, doRequest(t, h, http.MethodGet, "/api/v1/system/info"))
	if got.Version != "0.1.0-alpha.2-r13" || got.PackageRevision != "r13" || got.WebUIVersion != "0.1.0-alpha.2-r13" || got.Commit != "abc123def456" || got.BuildTime != "2026-12-18T15:00:00Z" {
		t.Fatalf("system info metadata = %+v", got)
	}
}

func TestDashboardReturnsRealMonitorDataAndRejectsInvalidRange(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 18, 15, 0, 0, 0, time.UTC)
	item := sampleInterface()
	item.State, item.ExitMode, item.NodeName = iface.StateRunning, iface.ExitModeNode, "HK Demo"
	item.TunIPv4, item.TunMTU, item.Revision = "198.18.0.5/30", 1500, 2
	source := &dashboardTraffic{snapshot: map[string]*iface.Traffic{
		item.ID: {ID: item.ID, Device: item.Device, History: []iface.Sample{{At: now.Add(-2 * time.Second).UnixMilli(), Up: 1000, Down: 2000}}, Connections: &iface.Activity{Open: 3, TCP: 3, Rules: map[string]int{}}},
	}}
	mon, err := monitor.New(ctx, monitor.Options{Traffic: source, Now: func() time.Time { return now }, StartedAt: now.Add(-time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	mon.Collect(ctx, now.Add(-2*time.Second))
	source.snapshot[item.ID].History = append(source.snapshot[item.ID].History, iface.Sample{At: now.UnixMilli(), Up: 2000, Down: 5000})
	source.snapshot[item.ID].Connections = &iface.Activity{Open: 4, TCP: 2, UDP: 2, Rules: map[string]int{}}
	mon.Collect(ctx, now)
	stub := &stubInterfaces{item: item, runtime: iface.RuntimeStatus{Ready: true, Version: "v1.19.35", Running: true, RunningInterfaces: 1}}
	h := New(Config{Version: "0.1.0-alpha.2-r13", Interfaces: stub, Monitor: mon, Now: func() time.Time { return now }})
	rec := doRequest(t, h, http.MethodGet, "/api/v1/dashboard?range=1m&interface=all")
	if rec.Code != 200 {
		t.Fatalf("dashboard status=%d body=%s", rec.Code, rec.Body.String())
	}
	got := decodeBody[DashboardResponse](t, rec)
	if got.Summary.ActiveInterfaces != 1 || got.Summary.TotalInterfaces != 1 {
		t.Fatalf("interface summary = %+v", got.Summary)
	}
	if got.Summary.DownloadBytesPerSec == nil || *got.Summary.DownloadBytesPerSec != 1500 || got.Summary.UploadBytesPerSec == nil || *got.Summary.UploadBytesPerSec != 500 {
		t.Fatalf("live rate summary = %+v", got.Summary)
	}
	if got.Summary.TodayDownloadBytes != 3000 || got.Summary.TotalUploadBytes != 1000 || got.Summary.Connections == nil || *got.Summary.Connections != 4 {
		t.Fatalf("usage summary = %+v", got.Summary)
	}
	if len(got.Traffic.Points) != 1 || len(got.Interfaces) != 1 || got.Interfaces[0].CurrentExit != "HK Demo" || got.Interfaces[0].UptimeSeconds == nil {
		t.Fatalf("dashboard series/interfaces unexpected: %+v / %+v", got.Traffic, got.Interfaces)
	}
	if len(got.Events) != 0 || !got.System.Mihomo.Available || got.System.Mihomo.Version != "v1.19.35" {
		t.Fatalf("system/events = %+v / %+v", got.System, got.Events)
	}
	if rec := doRequest(t, h, http.MethodGet, "/api/v1/dashboard?range=2h"); rec.Code != 400 {
		t.Fatalf("invalid range status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := doRequest(t, h, http.MethodGet, "/api/v1/dashboard?interface=not-an-interface"); rec.Code != 400 {
		t.Fatalf("invalid interface status=%d", rec.Code)
	}
	if rec := doRequest(t, New(Config{}), http.MethodGet, "/api/v1/dashboard"); rec.Code != 503 {
		t.Fatalf("dashboard without monitor = %d, want 503", rec.Code)
	}
}

func TestQualityAPIRunsRealTaskAndListsHistory(t *testing.T) {
	ctx := context.Background()
	settings := qualitySettings{}
	catalog := &qualityCatalog{node: subscription.Node{ID: "nd_one", Name: "Node One", Type: "socks5", Server: "example.invalid", Port: 1080}}
	q, err := quality.New(ctx, quality.Options{Catalog: catalog, Speed: &qualitySpeed{}, Settings: settings})
	if err != nil {
		t.Fatal(err)
	}
	defer q.Shutdown(context.Background())
	h := New(Config{Quality: q})
	headers := map[string]string{"Content-Type": "application/json"}
	rec := doInterfaceRequest(t, h, http.MethodPost, "/api/v1/nodes/nd_one/speedtest", "{}", headers)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("start status=%d body=%s", rec.Code, rec.Body.String())
	}
	started := decodeBody[quality.Task](t, rec)
	if started.Kind != quality.KindSpeed || started.NodeID != "nd_one" {
		t.Fatalf("started task=%+v", started)
	}
	var done quality.Task
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		task, ok := q.Get(started.ID)
		if ok && task.State.Terminal() {
			done = task
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if done.State != quality.StateSucceeded || done.DownloadBytesPerSecond != 10240 || done.ProgressBytes != 1024 || done.TTFBMs != 10 {
		t.Fatalf("completed task=%+v", done)
	}
	rec = doInterfaceRequest(t, h, http.MethodGet, "/api/v1/node-tests?nodeId=nd_one&kind=speed", "", nil)
	if rec.Code != 200 {
		t.Fatalf("list status=%d body=%s", rec.Code, rec.Body.String())
	}
	list := decodeBody[nodeTestListResponse](t, rec)
	if len(list.Tasks) != 1 || list.Tasks[0].ID != started.ID {
		t.Fatalf("history=%+v", list.Tasks)
	}
	rec = doInterfaceRequest(t, h, http.MethodGet, "/api/v1/node-tests/"+started.ID, "", nil)
	if rec.Code != 200 {
		t.Fatalf("get status=%d", rec.Code)
	}
	if rec := doInterfaceRequest(t, h, http.MethodGet, "/api/v1/node-tests/tq_missing", "", nil); rec.Code != 404 {
		t.Fatalf("missing task status=%d", rec.Code)
	}
	rec = doInterfaceRequest(t, h, http.MethodPost, "/api/v1/node-tests", `{"nodeId":"nd_one","kind":"bogus"}`, headers)
	if rec.Code != 400 {
		t.Fatalf("invalid kind status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = doInterfaceRequest(t, h, http.MethodPost, "/api/v1/node-tests", `{"nodeId":"missing","kind":"delay"}`, headers)
	if rec.Code != 404 {
		t.Fatalf("missing node status=%d body=%s", rec.Code, rec.Body.String())
	}
	// A read-only or cross-site caller must not be able to start background work.
	rec = doInterfaceRequest(t, h, http.MethodPost, "/api/v1/node-tests", `{"nodeId":"nd_one","kind":"delay"}`, map[string]string{"Content-Type": "application/json", "Origin": "https://evil.example"})
	if rec.Code != 403 {
		t.Fatalf("cross-origin start status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestQualityAPIErrorShapesAndAllowMethod(t *testing.T) {
	q, err := quality.New(context.Background(), quality.Options{Catalog: &qualityCatalog{node: subscription.Node{ID: "nd_one"}}, Speed: &qualitySpeed{}, Settings: qualitySettings{}})
	if err != nil {
		t.Fatal(err)
	}
	defer q.Shutdown(context.Background())
	h := New(Config{Quality: q})
	rec := doInterfaceRequest(t, h, http.MethodPost, "/api/v1/nodes/nd_one/speedtest", "{}", map[string]string{"Content-Type": "application/json"})
	if rec.Code != 202 {
		t.Fatalf("start=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := doRequest(t, h, http.MethodGet, "/api/v1/node-tests/none/cancel"); rec.Code != 405 {
		t.Fatalf("GET-only path method = %d, want 405", rec.Code)
	} else if allow := rec.Header().Get("Allow"); allow != http.MethodPost {
		t.Fatalf("Allow=%q, want POST", allow)
	}
	rec = doInterfaceRequest(t, h, http.MethodPost, "/api/v1/node-tests/nope/cancel", "{}", map[string]string{"Content-Type": "application/json"})
	if rec.Code != 404 {
		t.Fatalf("unknown cancel status=%d body=%s", rec.Code, rec.Body.String())
	}
	var errBody ErrorResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &errBody)
	if errBody.Error != "task_not_found" {
		t.Fatalf("error body=%+v", errBody)
	}
}
