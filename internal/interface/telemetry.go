package iface

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const sampleCount = 300

type Sample struct {
	At   int64  `json:"at"`
	Up   uint64 `json:"up"`
	Down uint64 `json:"down"`
}
type Activity struct {
	Open  int            `json:"open"`
	TCP   int            `json:"tcp"`
	UDP   int            `json:"udp"`
	Rules map[string]int `json:"rules"`
}
type Traffic struct {
	ID          string    `json:"id"`
	Device      string    `json:"device"`
	Version     string    `json:"version"`
	Dedicated   bool      `json:"dedicated"`
	History     []Sample  `json:"history"`
	Connections *Activity `json:"connections"`
}
type series struct {
	index       string
	samples     [sampleCount]Sample
	next, count int
}

func (s *series) push(idx string, p Sample) {
	if s.count > 0 {
		last := s.samples[(s.next+sampleCount-1)%sampleCount]
		if s.index != idx || p.Up < last.Up || p.Down < last.Down || p.At <= last.At {
			s.count = 0
			s.next = 0
		}
	}
	s.index = idx
	s.samples[s.next] = p
	s.next = (s.next + 1) % sampleCount
	s.count = min(sampleCount, s.count+1)
}
func (s *series) history() []Sample {
	a := make([]Sample, s.count)
	for i := range a {
		a[i] = s.samples[(s.next+sampleCount-s.count+i)%sampleCount]
	}
	return a
}

type historyStore struct {
	sync.Mutex
	data map[string]*series
}
type liveController struct {
	port   int
	secret string
	set    listeners
}

// The kernel reports bytes transmitted to the TUN reader as upload. A
// recreated link starts a new series, even if it has the same name.
func (m *Manager) SampleTraffic(now time.Time) {
	if !m.mu.TryLock() {
		return
	}
	devices := map[string]string{}
	for _, e := range m.engines() {
		for id, l := range e.listeners {
			if e.active(id) {
				devices[id] = l.Device
			}
		}
	}
	for id, i := range m.runtime {
		if !i.stopping && engineHandleAlive(i.handle) {
			devices[id] = i.spec.Device
		}
	}
	m.mu.Unlock()
	h := &m.history
	h.Lock()
	defer h.Unlock()
	if h.data == nil {
		h.data = map[string]*series{}
	}
	for id := range h.data {
		if _, ok := devices[id]; !ok {
			delete(h.data, id)
		}
	}
	for id, device := range devices {
		if device != deviceName(id) || strings.ContainsAny(device, "/.") {
			continue
		}
		root := "/sys/class/net/" + device + "/"
		idx, err := os.ReadFile(root + "ifindex")
		if err != nil {
			continue
		}
		read := func(f string) (uint64, error) {
			raw, err := os.ReadFile(root + "statistics/" + f)
			if err != nil {
				return 0, err
			}
			return strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 64)
		}
		up, a := read("tx_bytes")
		down, b := read("rx_bytes")
		end, c := os.ReadFile(root + "ifindex")
		if a != nil || b != nil || c != nil || string(idx) != string(end) {
			continue
		}
		if h.data[id] == nil {
			h.data[id] = &series{}
		}
		h.data[id].push(string(idx), Sample{now.UnixMilli(), up, down})
	}
}

func (m *Manager) Traffic(ctx context.Context) map[string]*Traffic {
	out := map[string]*Traffic{}
	var controllers []liveController
	m.mu.Lock()
	for _, e := range m.engines() {
		if !engineHandleAlive(e.handle) {
			continue
		}
		set := listeners{}
		for id, l := range e.listeners {
			set[id] = l
			out[id] = &Traffic{ID: id, Device: l.Device, Version: e.version, Dedicated: e != &m.shared, History: []Sample{}}
		}
		controllers = append(controllers, liveController{e.port, e.secret, set})
	}
	for id, i := range m.runtime {
		if !i.stopping && engineHandleAlive(i.handle) {
			out[id] = &Traffic{ID: id, Device: i.spec.Device, Version: i.spec.CoreVersion, Dedicated: true, History: []Sample{}}
		}
	}
	m.mu.Unlock()
	m.history.Lock()
	for id, v := range out {
		if s := m.history.data[id]; s != nil {
			v.History = s.history()
		}
	}
	m.history.Unlock()
	ctx, done := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer done()
	tr := &http.Transport{DisableKeepAlives: true, MaxResponseHeaderBytes: 8192}
	defer tr.CloseIdleConnections()
	client := http.Client{Transport: tr, Timeout: 900 * time.Millisecond, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, c := range controllers {
		if ctx.Err() != nil {
			break
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/connections", c.port), nil)
		if err != nil {
			continue
		}
		req.Header.Set("Authorization", "Bearer "+c.secret)
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		if resp.StatusCode == 200 {
			for id, a := range summarize(resp.Body, c.set) {
				out[id].Connections = a
			}
		}
		resp.Body.Close()
	}
	return out
}

// Discard peer addresses, domains and adapter names. Attribute a rule only
// when both its type and payload have a known mapping in the live policy.
func summarize(r io.Reader, set listeners) map[string]*Activity {
	// Mihomo uses an explicit null `connections` value when there are no live
	// connections. Only an absent field (or an undecodable payload) means the
	// snapshot is unknown; null is a real zero observed from the engine.
	var v struct {
		Connections json.RawMessage `json:"connections"`
	}
	if json.NewDecoder(io.LimitReader(r, 4<<20)).Decode(&v) != nil {
		return nil
	}
	raw := strings.TrimSpace(string(v.Connections))
	if raw == "" {
		return nil
	}
	var connections []struct {
		Metadata          struct{ InboundName, Network string }
		Rule, RulePayload string
	}
	if raw != "null" && json.Unmarshal(v.Connections, &connections) != nil {
		return nil
	}
	out := map[string]*Activity{}
	keys := map[string]map[string]string{}
	key := func(kind, payload string) string {
		return strings.ReplaceAll(strings.ToLower(kind), "-", "") + "|" + payload
	}
	for id, l := range set {
		out[id] = &Activity{Rules: map[string]int{}}
		index := map[string]string{key("match", ""): "$default"}
		compiled := l.Policy.Compile(func(string) string { return "X" }, "tf-geo-"+id+"-")
		for i, rule := range l.Policy.Rules {
			parts := strings.SplitN(compiled[i], ",", 3)
			k := key(parts[0], parts[1])
			if _, ok := index[k]; !ok {
				index[k] = rule.ID
			}
		}
		keys[id] = index
	}
	for _, c := range connections {
		id, ok := strings.CutPrefix(c.Metadata.InboundName, "tf-in-")
		a := out[id]
		if !ok || a == nil {
			continue
		}
		a.Open++
		switch strings.ToLower(c.Metadata.Network) {
		case "tcp":
			a.TCP++
		case "udp":
			a.UDP++
		}
		if rule := keys[id][key(c.Rule, c.RulePayload)]; rule != "" {
			a.Rules[rule]++
		}
	}
	return out
}
