package monitor

import (
	"context"
	"math"
	"runtime"
	"testing"
	"time"

	iface "github.com/sumce/tunflow/internal/interface"
)

type fakeSettings struct {
	values map[string]string
	err    error
	writes int
}

func (f *fakeSettings) GetSetting(_ context.Context, key string) (string, bool, error) {
	v, ok := f.values[key]
	return v, ok, f.err
}
func (f *fakeSettings) SetSetting(_ context.Context, key, value string) error {
	if f.err != nil {
		return f.err
	}
	if f.values == nil {
		f.values = map[string]string{}
	}
	f.values[key] = value
	f.writes++
	return nil
}

type fakeTraffic struct{ snapshot map[string]*iface.Traffic }

func (f *fakeTraffic) Traffic(context.Context) map[string]*iface.Traffic { return f.snapshot }

func sample(at time.Time, up, down uint64, open int) map[string]*iface.Traffic {
	return map[string]*iface.Traffic{
		"if_one": {ID: "if_one", Device: "tfone", History: []iface.Sample{{At: at.UnixMilli(), Up: up, Down: down}}, Connections: &iface.Activity{Open: open, Rules: map[string]int{}}},
	}
}
func almost(got, want float64) bool { return math.Abs(got-want) < 0.0001 }

func TestCollectUsageRatesSeriesRolloverAndPersistence(t *testing.T) {
	ctx := context.Background()
	store := &fakeSettings{values: map[string]string{}}
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.FixedZone("CST", 8*3600))
	now = now.UTC()
	src := &fakeTraffic{snapshot: sample(now, 100, 200, 3)}
	svc, err := New(ctx, Options{Traffic: src, Store: store, Now: func() time.Time { return now }, SampleInterval: time.Second, StartedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	svc.Collect(ctx, now)
	usage := svc.Usage()
	if usage.UploadBytesPerSec != nil || usage.DownloadBytesPerSec != nil {
		t.Fatalf("first baseline sample must not invent rates: %+v", usage)
	}
	if usage.Connections == nil || *usage.Connections != 3 {
		t.Fatalf("connections = %v, want 3", usage.Connections)
	}
	if usage.TodayUploadBytes != 0 || usage.TotalUploadBytes != 0 {
		t.Fatalf("baseline sample was counted as usage: %+v", usage)
	}
	now = now.Add(2 * time.Second)
	src.snapshot = sample(now, 1100, 2200, 4)
	svc.Collect(ctx, now)
	usage = svc.Usage()
	if usage.TodayUploadBytes != 1000 || usage.TodayDownloadBytes != 2000 || usage.TotalUploadBytes != 1000 || usage.TotalDownloadBytes != 2000 {
		t.Fatalf("usage after second sample = %+v", usage)
	}
	if usage.UploadBytesPerSec == nil || !almost(*usage.UploadBytesPerSec, 500) || usage.DownloadBytesPerSec == nil || !almost(*usage.DownloadBytesPerSec, 1000) {
		t.Fatalf("rates = %+v", usage)
	}
	series := svc.Series("1m", "all")
	if len(series.Points) != 1 || !almost(series.Points[0].UploadBytes, 500) || !almost(series.Points[0].DownloadBytes, 1000) {
		t.Fatalf("1m series = %+v", series)
	}
	if !series.Coverage.Partial {
		t.Fatalf("fresh partial history must report partial coverage: %+v", series.Coverage)
	}
	svc.Flush(ctx)
	if store.writes != 1 {
		t.Fatalf("flush writes = %d, want 1", store.writes)
	}

	// A new local day resets today's bytes only; lifetime totals survive.
	now = now.Add(24 * time.Hour)
	src.snapshot = sample(now, 1300, 2600, 4)
	svc.Collect(ctx, now)
	usage = svc.Usage()
	if usage.TodayUploadBytes != 200 || usage.TodayDownloadBytes != 400 || usage.TotalUploadBytes != 1200 || usage.TotalDownloadBytes != 2400 {
		t.Fatalf("usage after rollover = %+v", usage)
	}
	if err := svc.Flush(ctx); err != nil {
		t.Fatal(err)
	}

	// TUN counter reset: bytes since the new device appeared are new traffic.
	now = now.Add(2 * time.Second)
	src.snapshot = sample(now, 10, 20, 1)
	svc.Collect(ctx, now)
	usage = svc.Usage()
	if usage.TotalUploadBytes != 1210 || usage.TotalDownloadBytes != 2420 {
		t.Fatalf("usage after counter reset = %+v", usage)
	}

	reloaded, err := New(ctx, Options{Traffic: src, Store: store, Now: func() time.Time { return now }, StartedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	restored := reloaded.Usage()
	// The last sample was after the last explicit flush, so only the persisted
	// values (1200/2400) must be restored. That is the bounded-loss contract.
	if restored.TotalUploadBytes != 1200 || restored.TotalDownloadBytes != 2400 {
		t.Fatalf("restored usage = %+v", restored)
	}
}

func TestSeriesRangesBucketsAndFilter(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	src := &fakeTraffic{}
	svc, _ := New(ctx, Options{Traffic: src, Now: func() time.Time { return now }})
	src.snapshot = map[string]*iface.Traffic{
		"if_one": {ID: "if_one", History: []iface.Sample{{At: now.UnixMilli(), Up: 0, Down: 0}}},
		"if_two": {ID: "if_two", History: []iface.Sample{{At: now.UnixMilli(), Up: 0, Down: 0}}},
	}
	svc.Collect(ctx, now)
	now = now.Add(2 * time.Second)
	src.snapshot = map[string]*iface.Traffic{
		"if_one": {ID: "if_one", History: []iface.Sample{{At: now.UnixMilli(), Up: 2000, Down: 4000}}},
		"if_two": {ID: "if_two", History: []iface.Sample{{At: now.UnixMilli(), Up: 1000, Down: 1000}}},
	}
	svc.Collect(ctx, now)
	all := svc.Series("1m", "all")
	if len(all.Points) != 1 || !almost(all.Points[0].UploadBytes, 1500) || !almost(all.Points[0].DownloadBytes, 2500) {
		t.Fatalf("aggregated series = %+v", all.Points)
	}
	one := svc.Series("5m", "if_one")
	if len(one.Points) != 1 || !almost(one.Points[0].UploadBytes, 1000) || !almost(one.Points[0].DownloadBytes, 2000) {
		t.Fatalf("filtered series = %+v", one.Points)
	}
	empty := svc.Series("24h", "missing")
	if len(empty.Points) != 0 || !empty.Coverage.Partial {
		t.Fatalf("missing filter must be explicit partial empty: %+v", empty)
	}
	// A long gap produces a minute bucket whose rate is over observed seconds,
	// not a fabricated 60-second average.
	now = now.Add(90 * time.Second)
	src.snapshot = map[string]*iface.Traffic{
		"if_one": {ID: "if_one", History: []iface.Sample{{At: now.UnixMilli(), Up: 2000 + 18000, Down: 4000}}},
	}
	svc.Collect(ctx, now)
	hour := svc.Series("1h", "if_one")
	if len(hour.Points) != 2 {
		t.Fatalf("1h buckets = %+v", hour.Points)
	}
	if !almost(hour.Points[1].UploadBytes, 18000.0/90.0) {
		t.Fatalf("minute bucket average = %v, want %v", hour.Points[1].UploadBytes, 18000.0/90.0)
	}
}

func TestEventsAreBoundedNewestFirstAndRedacted(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	svc, _ := New(context.Background(), Options{Now: func() time.Time { return now }})
	for i := 0; i < maxEvents+5; i++ {
		svc.AddEvent(now.Add(time.Duration(i)*time.Second), "node_unreachable", "warning", "node", "nd_one", "node one", "timeout")
	}
	events := svc.Events(now)
	if len(events) != maxEvents {
		t.Fatalf("events = %d, want %d", len(events), maxEvents)
	}
	if events[0].ID <= events[len(events)-1].ID {
		t.Fatalf("events must be newest first: first=%d last=%d", events[0].ID, events[len(events)-1].ID)
	}
	if got := svc.Events(now.Add(100 * time.Second)); len(got) != 0 {
		t.Fatalf("cutoff returned %d events", len(got))
	}
}

func TestSystemStatusReportsRealControllerValues(t *testing.T) {
	started := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	svc, _ := New(context.Background(), Options{Now: func() time.Time { return started.Add(42 * time.Second) }, StartedAt: started})
	status := svc.System(context.Background())
	if status.Controller.UptimeSeconds != 42 || status.Controller.GoVersion != runtime.Version() || status.Controller.Goroutines <= 0 {
		t.Fatalf("controller status = %+v", status.Controller)
	}
	if runtime.GOOS == "linux" && !status.Host.Available {
		t.Fatalf("linux host observations unavailable: %+v", status.Host)
	}
	if runtime.GOOS != "linux" && status.Host.Available {
		t.Fatalf("non-linux host should not fabricate host stats: %+v", status.Host)
	}
}
