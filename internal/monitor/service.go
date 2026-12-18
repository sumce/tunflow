// Package monitor collects bounded, real observations used by the dashboard.
//
// Traffic counters are read from the interface manager's existing TUN samples.
// High-frequency samples stay in memory. Only cumulative lifetime/daily byte
// totals are persisted, at a low cadence, to the existing settings table so a
// controller restart does not erase usage totals or create hot flash writes.
package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	iface "github.com/sumce/tunflow/internal/interface"
)

const (
	// rawRetentionSeconds is a little over five minutes at the two-second
	// collection cadence. Raw points answer the one- and five-minute ranges.
	rawRetentionSeconds = 6 * 60
	// minuteRetention is the maximum history shown by the 24-hour range.
	minuteRetention = 24 * 60 * 60
	// maxEvents bounds the in-memory recent event ring.
	maxEvents = 80
	usageKey  = "monitor.usage.v1"
)

// Settings is the subset of storage.Store needed for low-frequency usage
// persistence. Optional in tests.
type Settings interface {
	GetSetting(context.Context, string) (string, bool, error)
	SetSetting(context.Context, string, string) error
}

// TrafficSource is implemented by *iface.Manager. It returns freshly sampled
// TUN history and live connection counts for running interfaces.
type TrafficSource interface {
	Traffic(context.Context) map[string]*iface.Traffic
}

// Options configures a Service.
type Options struct {
	Traffic        TrafficSource
	Store          Settings
	Now            func() time.Time
	SampleInterval time.Duration
	Logger         *slog.Logger
	StartedAt      time.Time
}

// Service is the dashboard's bounded observability store.
type Service struct {
	traffic   TrafficSource
	store     Settings
	now       func() time.Time
	interval  time.Duration
	logger    *slog.Logger
	startedAt time.Time

	mu        sync.Mutex
	day       string
	todayUp   uint64
	todayDown uint64
	totalUp   uint64
	totalDown uint64
	dirty     bool
	raw       map[string]rawCounter
	rawPoints map[string][]RatePoint
	minutes   map[string]map[int64]*minuteBucket
	current   map[string]InterfaceTraffic
	firstSeen map[string]time.Time
	conns     *int
	usages    uint64

	events        []Event
	nextEventID   uint64
	systemPrev    *hostSample
	systemStarted bool
}

type rawCounter struct {
	Up   uint64
	Down uint64
	At   int64
}

type minuteBucket struct {
	At      int64
	UpBytes uint64
	Down    uint64
	Seconds float64
}

type savedState struct {
	Day       string `json:"day"`
	TodayUp   uint64 `json:"todayUpBytes"`
	TodayDown uint64 `json:"todayDownBytes"`
	TotalUp   uint64 `json:"totalUpBytes"`
	TotalDown uint64 `json:"totalDownBytes"`
}

// RatePoint is one real throughput point. Values are bytes per second. For
// 1h/24h the value is the average over complete collection intervals inside a
// minute bucket; the current partial minute is divided by its observed
// duration, never padded with invented zeroes.
type RatePoint struct {
	At            int64   `json:"at"`
	UploadBytes   float64 `json:"uploadBytesPerSec"`
	DownloadBytes float64 `json:"downloadBytesPerSec"`
}

// InterfaceTraffic is the latest live observation for one interface.
type InterfaceTraffic struct {
	UploadBytesPerSec   *float64        `json:"uploadBytesPerSec"`
	DownloadBytesPerSec *float64        `json:"downloadBytesPerSec"`
	Connections         *iface.Activity `json:"connections"`
	RunningSince        string          `json:"runningSince,omitempty"`
	UptimeSeconds       *int64          `json:"uptimeSeconds,omitempty"`
}

// Usage is the global byte accounting and live aggregate. Nil numeric
// pointers mean not enough samples yet (or no source); they are never zero
// fabricated from missing data.
type Usage struct {
	Day                 string   `json:"day"`
	TodayUploadBytes    uint64   `json:"todayUploadBytes"`
	TodayDownloadBytes  uint64   `json:"todayDownloadBytes"`
	TotalUploadBytes    uint64   `json:"totalUploadBytes"`
	TotalDownloadBytes  uint64   `json:"totalDownloadBytes"`
	UploadBytesPerSec   *float64 `json:"uploadBytesPerSec"`
	DownloadBytesPerSec *float64 `json:"downloadBytesPerSec"`
	Connections         *int     `json:"connections"`
	ActiveInterfaces    int      `json:"activeInterfaces"`
	LastSampleAt        string   `json:"lastSampleAt,omitempty"`
}

// Series is a range-selectable throughput series for the dashboard chart.
type Series struct {
	InterfaceID string      `json:"interfaceId"`
	Range       string      `json:"range"`
	Points      []RatePoint `json:"points"`
	Coverage    Coverage    `json:"coverage"`
}

type Coverage struct {
	From    string `json:"from,omitempty"`
	To      string `json:"to,omitempty"`
	Partial bool   `json:"partial"`
}

// Event is a bounded, redacted notification suitable for dashboard actions.
// It never carries upstream error strings, URLs, or credentials.
type Event struct {
	ID         uint64    `json:"id"`
	At         time.Time `json:"at"`
	Type       string    `json:"type"`
	Severity   string    `json:"severity"`
	TargetKind string    `json:"targetKind"`
	TargetID   string    `json:"targetId,omitempty"`
	TargetName string    `json:"targetName,omitempty"`
	Code       string    `json:"code,omitempty"`
}

// New constructs a dashboard monitor and restores usage totals.
func New(ctx context.Context, opts Options) (*Service, error) {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.SampleInterval <= 0 {
		opts.SampleInterval = 2 * time.Second
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.StartedAt.IsZero() {
		opts.StartedAt = opts.Now().UTC()
	}
	s := &Service{
		traffic:   opts.Traffic,
		store:     opts.Store,
		now:       opts.Now,
		interval:  opts.SampleInterval,
		logger:    opts.Logger,
		startedAt: opts.StartedAt.UTC(),
		day:       opts.Now().Format("2006-01-02"),
		raw:       map[string]rawCounter{},
		rawPoints: map[string][]RatePoint{},
		minutes:   map[string]map[int64]*minuteBucket{},
		current:   map[string]InterfaceTraffic{},
		firstSeen: map[string]time.Time{},
	}
	if opts.Store != nil {
		raw, ok, err := opts.Store.GetSetting(ctx, usageKey)
		if err != nil {
			return nil, fmt.Errorf("monitor: load usage: %w", err)
		}
		if ok {
			var saved savedState
			if err := json.Unmarshal([]byte(raw), &saved); err != nil {
				return nil, fmt.Errorf("monitor: decode usage: %w", err)
			}
			s.day, s.todayUp, s.todayDown, s.totalUp, s.totalDown = saved.Day, saved.TodayUp, saved.TodayDown, saved.TotalUp, saved.TotalDown
			if s.day == "" {
				s.day = opts.Now().Format("2006-01-02")
			}
			// Roll over totals only after we know the comparison, and keep
			// historical bytes. Today's counters start again on a new local day.
			if today := opts.Now().Format("2006-01-02"); s.day != today {
				s.day = today
				s.todayUp, s.todayDown = 0, 0
				s.dirty = true
			}
		}
	}
	return s, nil
}

// Start begins sampling and periodic persistence. It returns a stop function
// that waits for both loops and flushes the latest totals.
func (s *Service) Start(parent context.Context) func() {
	ctx, cancel := context.WithCancel(parent)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(s.interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				s.Collect(ctx, now)
			}
		}
	}()
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				flushCtx, done := context.WithTimeout(context.Background(), 3*time.Second)
				_ = s.Flush(flushCtx)
				done()
				return
			case <-ticker.C:
				flushCtx, done := context.WithTimeout(ctx, 3*time.Second)
				_ = s.Flush(flushCtx)
				done()
			}
		}
	}()
	return func() { cancel(); wg.Wait() }
}

// Collect merges one Traffic snapshot into bounded histories and usage totals.
func (s *Service) Collect(ctx context.Context, now time.Time) {
	if s.traffic == nil {
		return
	}
	snap := s.traffic.Traffic(ctx)
	if ctx.Err() != nil {
		return
	}
	// Today's bucket follows the controller's configured local timezone; all
	// persisted timestamps and sample timestamps remain UTC.
	day := now.Format("2006-01-02")
	now = now.UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.day != day {
		s.day, s.todayUp, s.todayDown = day, 0, 0
		s.dirty = true
	}
	seen := map[string]bool{}
	// Unknown is distinct from idle/zero. Only return a total when every
	// running interface reported a connection snapshot.
	var total int
	allKnown := true
	for id, item := range snap {
		if item == nil {
			continue
		}
		seen[id] = true
		prior := s.current[id]
		prior.Connections = item.Connections
		if item.Connections == nil {
			allKnown = false
		} else {
			total += item.Connections.Open
		}
		s.current[id] = prior
		if len(item.History) == 0 {
			continue
		}
		last := item.History[len(item.History)-1]
		prev, ok := s.raw[id]
		s.raw[id] = rawCounter{Up: last.Up, Down: last.Down, At: last.At}
		s.rawPoints[id] = trimRatePoints(s.rawPoints[id], last.At)
		if !ok {
			// First observation establishes the baseline. It does not invent
			// a rate for bytes accumulated before the monitor started.
			if s.firstSeen[id].IsZero() {
				s.firstSeen[id] = now
				prior.RunningSince = now.Format(time.RFC3339)
				s.current[id] = prior
			}
			continue
		}
		dt := float64(last.At-prev.At) / 1000
		if dt <= 0 {
			continue
		}
		var up, down uint64
		if last.Up >= prev.Up && last.Down >= prev.Down {
			up, down = last.Up-prev.Up, last.Down-prev.Down
		} else {
			// The TUN was recreated and its statistics reset. Bytes counted
			// since the new device appeared are genuine new traffic.
			up, down = last.Up, last.Down
			s.firstSeen[id] = time.UnixMilli(last.At).UTC()
			prior.RunningSince = s.firstSeen[id].Format(time.RFC3339)
		}
		upRate, downRate := float64(up)/dt, float64(down)/dt
		s.todayUp, s.todayDown = satAdd(s.todayUp, up), satAdd(s.todayDown, down)
		s.totalUp, s.totalDown = satAdd(s.totalUp, up), satAdd(s.totalDown, down)
		s.dirty = true
		s.rawPoints[id] = append(s.rawPoints[id], RatePoint{At: last.At, UploadBytes: upRate, DownloadBytes: downRate})
		s.rawPoints[id] = trimRatePoints(s.rawPoints[id], last.At)
		s.addMinute(id, last.At, up, down, dt)
		prior.UploadBytesPerSec, prior.DownloadBytesPerSec = &upRate, &downRate
		s.current[id] = prior
	}
	// Interfaces no longer present are stopped. Keep their historical points
	// but clear live rates and running-since until they are observed again.
	for id, prior := range s.current {
		if !seen[id] {
			prior.UploadBytesPerSec, prior.DownloadBytesPerSec, prior.Connections = nil, nil, nil
			delete(s.firstSeen, id)
			delete(s.raw, id)
			s.current[id] = prior
		}
	}
	if len(snap) == 0 {
		zero := 0
		s.conns = &zero
	} else if allKnown {
		c := total
		s.conns = &c
	} else {
		s.conns = nil
	}
	s.usages++
}

func satAdd(a, b uint64) uint64 {
	if ^uint64(0)-a < b {
		return ^uint64(0)
	}
	return a + b
}

func trimRatePoints(points []RatePoint, lastAt int64) []RatePoint {
	cutoff := lastAt - rawRetentionSeconds*1000
	i := 0
	for i < len(points) && points[i].At < cutoff {
		i++
	}
	if i > 0 {
		points = append([]RatePoint(nil), points[i:]...)
	}
	return points
}

func (s *Service) addMinute(id string, at int64, up, down uint64, seconds float64) {
	buckets := s.minutes[id]
	if buckets == nil {
		buckets = map[int64]*minuteBucket{}
		s.minutes[id] = buckets
	}
	key := at / 60000
	b := buckets[key]
	if b == nil {
		b = &minuteBucket{At: key * 60000}
		buckets[key] = b
	}
	b.UpBytes = satAdd(b.UpBytes, up)
	b.Down = satAdd(b.Down, down)
	b.Seconds += seconds
	cutoff := at - minuteRetention*1000
	for k := range buckets {
		if k*60000 < cutoff {
			delete(buckets, k)
		}
	}
}

// Usage returns global live values and persisted byte totals.
func (s *Service) Usage() Usage {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := Usage{
		Day: s.day, TodayUploadBytes: s.todayUp, TodayDownloadBytes: s.todayDown,
		TotalUploadBytes: s.totalUp, TotalDownloadBytes: s.totalDown,
	}
	var up, down float64
	var counted, anyRate int
	for _, item := range s.current {
		if item.UploadBytesPerSec != nil && item.DownloadBytesPerSec != nil {
			up += *item.UploadBytesPerSec
			down += *item.DownloadBytesPerSec
			anyRate++
		}
	}
	counted = len(s.current)
	// Keep pointers only when at least one interface produced a real rate.
	// Interface counts come from callers because stopped-but-present entries
	// remain in current only as history holders; the API overlays interfaces.
	if anyRate > 0 {
		u.UploadBytesPerSec, u.DownloadBytesPerSec = &up, &down
	}
	if counted > 0 {
		u.Connections = s.conns
	}
	return u
}

// InterfaceTraffic returns a copy of live per-interface observations.
func (s *Service) InterfaceTraffic() map[string]InterfaceTraffic {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]InterfaceTraffic, len(s.current))
	for id, item := range s.current {
		out[id] = item
	}
	return out
}

// Series returns real throughput history for one interface or all interfaces
// ("all" or ""). Known ranges: 1m, 5m, 1h and 24h.
func (s *Service) Series(rangeName, interfaceID string) Series {
	if rangeName == "" {
		rangeName = "1m"
	}
	if interfaceID == "" {
		interfaceID = "all"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := Series{InterfaceID: interfaceID, Range: rangeName, Points: []RatePoint{}}
	nowMs := s.now().UnixMilli()
	var points []RatePoint
	switch rangeName {
	case "1m", "5m":
		window := int64(60 * 1000)
		if rangeName == "5m" {
			window = 300 * 1000
		}
		points = s.aggregateRaw(interfaceID, nowMs-window)
		out.Coverage = s.coverage(points, nowMs-window, nowMs)
	case "1h", "24h":
		window := int64(60 * 60 * 1000)
		if rangeName == "24h" {
			window = 24 * 60 * 60 * 1000
		}
		points = s.aggregateMinutes(interfaceID, nowMs-window)
		out.Coverage = s.coverage(points, nowMs-window, nowMs)
	}
	if points == nil {
		points = []RatePoint{}
	}
	out.Points = points
	return out
}

func (s *Service) aggregateRaw(interfaceID string, cutoff int64) []RatePoint {
	var ids []string
	if interfaceID == "all" {
		for id := range s.rawPoints {
			ids = append(ids, id)
		}
		sort.Strings(ids)
	} else {
		ids = []string{interfaceID}
	}
	type sum struct {
		up, down float64
		n        int
	}
	byAt := map[int64]*sum{}
	for _, id := range ids {
		for _, p := range s.rawPoints[id] {
			if p.At < cutoff {
				continue
			}
			v := byAt[p.At]
			if v == nil {
				v = &sum{}
				byAt[p.At] = v
			}
			v.up += p.UploadBytes
			v.down += p.DownloadBytes
			v.n++
		}
	}
	ats := make([]int64, 0, len(byAt))
	for at := range byAt {
		ats = append(ats, at)
	}
	sort.Slice(ats, func(i, j int) bool { return ats[i] < ats[j] })
	out := make([]RatePoint, 0, len(ats))
	for _, at := range ats {
		v := byAt[at]
		out = append(out, RatePoint{At: at, UploadBytes: v.up, DownloadBytes: v.down})
	}
	return out
}

func (s *Service) aggregateMinutes(interfaceID string, cutoff int64) []RatePoint {
	var ids []string
	if interfaceID == "all" {
		for id := range s.minutes {
			ids = append(ids, id)
		}
	} else {
		ids = []string{interfaceID}
	}
	type sum struct {
		up, down float64
		seconds  float64
	}
	byAt := map[int64]*sum{}
	for _, id := range ids {
		for key, b := range s.minutes[id] {
			at := key * 60000
			if at < cutoff || b.Seconds <= 0 {
				continue
			}
			v := byAt[at]
			if v == nil {
				v = &sum{}
				byAt[at] = v
			}
			v.up += float64(b.UpBytes)
			v.down += float64(b.Down)
			v.seconds += b.Seconds
		}
	}
	ats := make([]int64, 0, len(byAt))
	for at := range byAt {
		ats = append(ats, at)
	}
	sort.Slice(ats, func(i, j int) bool { return ats[i] < ats[j] })
	out := make([]RatePoint, 0, len(ats))
	for _, at := range ats {
		v := byAt[at]
		if v.seconds <= 0 {
			continue
		}
		out = append(out, RatePoint{At: at, UploadBytes: v.up / v.seconds, DownloadBytes: v.down / v.seconds})
	}
	return out
}

func (s *Service) coverage(points []RatePoint, windowStart, now int64) Coverage {
	if len(points) == 0 {
		return Coverage{Partial: true}
	}
	from := points[0].At
	to := points[len(points)-1].At
	return Coverage{From: time.UnixMilli(from).UTC().Format(time.RFC3339), To: time.UnixMilli(to).UTC().Format(time.RFC3339), Partial: from > windowStart || now-to > 15_000}
}

// Flush persists only cumulative/daily totals. It is a no-op without a store
// or when no counter changed.
func (s *Service) Flush(ctx context.Context) error {
	if s.store == nil {
		return nil
	}
	s.mu.Lock()
	if !s.dirty {
		s.mu.Unlock()
		return nil
	}
	snapshot := savedState{Day: s.day, TodayUp: s.todayUp, TodayDown: s.todayDown, TotalUp: s.totalUp, TotalDown: s.totalDown}
	s.dirty = false
	s.mu.Unlock()
	data, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	if err := s.store.SetSetting(ctx, usageKey, string(data)); err != nil {
		s.mu.Lock()
		s.dirty = true
		s.mu.Unlock()
		return fmt.Errorf("monitor: save usage: %w", err)
	}
	return nil
}

// AddEvent appends a redacted event to the bounded recent ring. A zero time
// uses the service clock. The ID is monotonically increasing within a process.
func (s *Service) AddEvent(at time.Time, typ, severity, targetKind, targetID, targetName, code string) {
	if at.IsZero() {
		at = s.now()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextEventID++
	if s.nextEventID == 1 {
		s.nextEventID = uint64(s.now().UnixNano())
	}
	s.events = append(s.events, Event{ID: s.nextEventID, At: at.UTC(), Type: typ, Severity: severity, TargetKind: targetKind, TargetID: targetID, TargetName: targetName, Code: code})
	if len(s.events) > maxEvents {
		s.events = append([]Event(nil), s.events[len(s.events)-maxEvents:]...)
	}
}

// Events returns recorded events newer than the cutoff, newest first.
func (s *Service) Events(cutoff time.Time) []Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Event, 0, len(s.events))
	for i := len(s.events) - 1; i >= 0; i-- {
		if !s.events[i].At.Before(cutoff) {
			out = append(out, s.events[i])
		}
	}
	return out
}
