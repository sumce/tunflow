// Package operations schedules opt-in controller work. Credentials, URLs
// and raw upstream errors never enter the settings or status document.
package operations

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/sumce/tunflow/internal/core"
	"github.com/sumce/tunflow/internal/interface"
	"github.com/sumce/tunflow/internal/storage"
	"github.com/sumce/tunflow/internal/subscription"
)

type Config struct {
	Refresh      map[string]int `json:"refreshMinutes"`
	CoreHours    int            `json:"coreIntervalHours"`
	AutoDownload bool           `json:"autoDownload"`
	AutoActivate bool           `json:"autoActivate"`
}
type Check struct {
	At      time.Time `json:"at"`
	Version string    `json:"version"`
	Status  string    `json:"status"`
}
type Retry struct {
	Next     time.Time `json:"next"`
	Failures int       `json:"failures"`
}
type State struct {
	Config   Config              `json:"config"`
	Core     iface.CoreSelection `json:"core"`
	Latest   Check               `json:"latest"`
	Schedule map[string]Retry    `json:"schedule"`
	Arch     string              `json:"arch"`
}

type catalog interface {
	List(context.Context) ([]subscription.Subscription, error)
	Refresh(context.Context, string) (subscription.Subscription, error)
}
type Service struct {
	store      *storage.Store
	subs       catalog
	Runtime    *iface.Manager
	resolver   core.ReleaseResolver
	downloads  core.CoreDownloads
	mu         sync.Mutex
	config     Config
	generation uint64
	latest     Check
	retry      map[string]Retry
	change     sync.Mutex
}

var ErrInvalid = errors.New("operations: invalid schedule")

const key = "operations.v1"

func New(ctx context.Context, store *storage.Store, subs catalog, m *iface.Manager, r core.ReleaseResolver, d core.CoreDownloads) (*Service, error) {
	s := &Service{store: store, subs: subs, Runtime: m, resolver: r, downloads: d, config: Config{Refresh: map[string]int{}}, retry: map[string]Retry{}}
	for k, v := range map[string]any{key: &s.config, key + ".latest": &s.latest} {
		raw, exists, err := store.GetSetting(ctx, k)
		if err != nil {
			return nil, err
		}
		if exists && json.Unmarshal([]byte(raw), v) != nil {
			return nil, ErrInvalid
		}
	}
	if !valid(s.config) {
		return nil, ErrInvalid
	}
	return s, nil
}
func valid(c Config) bool {
	if c.Refresh == nil || len(c.Refresh) > 256 || c.CoreHours < 0 || c.CoreHours > 720 || c.AutoActivate && !c.AutoDownload || c.AutoDownload && c.CoreHours == 0 {
		return false
	}
	for _, interval := range c.Refresh {
		if interval < 5 || interval > 43200 {
			return false
		}
	}
	return true
}
func (s *Service) Save(ctx context.Context, c Config) error {
	if !valid(c) {
		return ErrInvalid
	}
	items, err := s.subs.List(ctx)
	if err != nil {
		return err
	}
	urls := map[string]bool{}
	for _, item := range items {
		urls[item.ID] = item.Kind == subscription.KindURL
	}
	for id := range c.Refresh {
		if !urls[id] {
			return ErrInvalid
		}
	}
	c.Refresh = maps.Clone(c.Refresh)
	data, _ := json.Marshal(c)
	s.change.Lock()
	defer s.change.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if err = s.store.SetSetting(ctx, key, string(data)); err != nil {
		return err
	}
	s.generation++
	s.config = c
	s.retry = map[string]Retry{}
	return nil
}

func (s *Service) Snapshot(ctx context.Context) (State, error) {
	selection, err := s.Runtime.CoreSelection(ctx)
	if err != nil {
		return State{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := State{Config: s.config, Core: selection, Latest: s.latest, Schedule: maps.Clone(s.retry), Arch: runtime.GOARCH}
	out.Config.Refresh = maps.Clone(s.config.Refresh)
	return out, nil
}
func (s *Service) Activate(ctx context.Context, v string, rollback bool) error {
	s.change.Lock()
	defer s.change.Unlock()
	s.mu.Lock()
	s.generation++
	s.mu.Unlock()
	return s.Runtime.ActivateCore(ctx, v, rollback)
}

func (s *Service) Start(parent context.Context) func() {
	ctx, cancel := context.WithCancel(parent)
	var wg sync.WaitGroup
	loop := func(period time.Duration, fn func(context.Context, time.Time)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ticker := time.NewTicker(period)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case now := <-ticker.C:
					fn(ctx, now.UTC())
				}
			}
		}()
	}
	loop(2*time.Second, func(_ context.Context, t time.Time) { s.Runtime.SampleTraffic(t) })
	loop(15*time.Second, s.refresh)
	loop(time.Minute, s.update)
	return func() { cancel(); wg.Wait() }
}
func next(item subscription.Subscription, minutes int, prior Retry) Retry {
	last, _ := time.Parse(time.RFC3339Nano, item.LastAttemptAt)
	if item.Status != subscription.StatusError {
		return Retry{Next: last.Add(time.Duration(minutes) * time.Minute)}
	}
	n := max(1, prior.Failures)
	// Retry after 1, 2, 4, ... minutes, bounded by the normal interval.
	return Retry{Next: last.Add(time.Duration(min(minutes, 1<<min(n-1, 10))) * time.Minute), Failures: n}
}
func (s *Service) refresh(ctx context.Context, now time.Time) {
	s.mu.Lock()
	c, gen := s.config, s.generation
	s.mu.Unlock()
	if len(c.Refresh) == 0 {
		return
	}
	items, err := s.subs.List(ctx)
	if err != nil {
		return
	}
	for _, item := range items {
		if ctx.Err() != nil {
			return
		}
		mins := c.Refresh[item.ID]
		if mins == 0 || item.Kind != subscription.KindURL {
			continue
		}
		s.mu.Lock()
		if gen != s.generation {
			s.mu.Unlock()
			return
		}
		prior := s.retry[item.ID]
		due := next(item, mins, prior)
		if prior.Failures > 0 && item.Status != subscription.StatusOK && prior.Next.After(due.Next) {
			due = prior
		}
		s.retry[item.ID] = due
		s.mu.Unlock()
		if now.Before(due.Next) {
			continue
		}
		result, err := s.subs.Refresh(ctx, item.ID)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			prior.Failures++
			result.Status = subscription.StatusError
			if result.LastAttemptAt == "" {
				result.LastAttemptAt = now.Format(time.RFC3339Nano)
			}
		}
		s.mu.Lock()
		if gen == s.generation {
			s.retry[item.ID] = next(result, mins, prior)
		}
		s.mu.Unlock()
	}
}

func newer(a, b string) bool {
	if !core.IsValidVersion(a) {
		return false
	}
	if b == "" {
		return true
	}
	if !core.IsValidVersion(b) {
		return false
	}
	av, bv := strings.Split(a[1:], "."), strings.Split(b[1:], ".")
	for i, x := range av {
		y := bv[i]
		if len(x) != len(y) {
			return len(x) > len(y)
		}
		if x != y {
			return x > y
		}
	}
	return false
}
func (s *Service) update(parent context.Context, now time.Time) {
	s.mu.Lock()
	c, gen, last := s.config, s.generation, s.latest
	s.mu.Unlock()
	if c.CoreHours == 0 || now.Before(last.At.Add(time.Duration(c.CoreHours)*time.Hour)) {
		return
	}
	ctx, done := context.WithTimeout(parent, 10*time.Minute)
	defer done()
	check := Check{At: now, Status: "resolve_failed"}
	defer func() {
		if parent.Err() != nil {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.generation != gen {
			return
		}
		raw, _ := json.Marshal(check)
		if s.store.SetSetting(parent, key+".latest", string(raw)) == nil {
			s.latest = check
		}
	}()
	release, err := s.resolver.Resolve(ctx, core.ResolveRequest{Arch: runtime.GOARCH})
	if err != nil {
		return
	}
	check.Version = release.Version
	check.Status = "checked"
	if !c.AutoDownload {
		return
	}
	current, err := s.Runtime.CoreSelection(ctx)
	if err != nil {
		check.Status = "runtime_failed"
		return
	}
	if !newer(release.Version, current.Selected) {
		return
	}
	s.mu.Lock()
	stale := gen != s.generation
	s.mu.Unlock()
	if stale {
		return
	}
	check.Status = "download_failed"
	task, _, err := s.downloads.Start(ctx, core.StartDownloadRequest{Version: release.Version, Arch: runtime.GOARCH})
	if err != nil {
		return
	}
	for task.State.Active() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
		var ok bool
		task, ok, err = s.downloads.Get(ctx, task.ID)
		if err != nil || !ok {
			return
		}
	}
	if task.State != core.TaskSucceeded || task.Version != release.Version || task.Arch != runtime.GOARCH {
		return
	}
	check.Status = "downloaded"
	if !c.AutoActivate {
		return
	}
	s.change.Lock()
	defer s.change.Unlock()
	s.mu.Lock()
	stale = gen != s.generation
	s.mu.Unlock()
	if stale {
		return
	}
	if err = s.Runtime.ActivateCore(ctx, release.Version, false); err != nil {
		check.Status = "activation_failed"
		if errors.Is(err, iface.ErrApplyFailed) {
			check.Status = "restored"
		}
		if errors.Is(err, iface.ErrRollbackFailed) {
			check.Status = "rollback_failed"
		}
		return
	}
	check.Status = "activated"
}
