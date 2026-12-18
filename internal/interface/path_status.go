package iface

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"regexp"
	"strings"
	"time"

	"github.com/sumce/tunflow/internal/routing"
)

type PublishedGroup struct {
	InterfaceID   string        `json:"interfaceId"`
	InterfaceName string        `json:"interfaceName"`
	Revision      int64         `json:"revision"`
	Group         routing.Group `json:"group"`
}

type GroupStatus struct {
	ID      string `json:"id"`
	ChainID string `json:"chainId,omitempty"`
	Current string `json:"current,omitempty"`
	// Missing means unknown, including before the first probe.
	Availability map[string]bool `json:"availability"`
}

// Published definitions are pinned in the receiving draft. A change in
// another interface must never silently update a live listener.
func (m *Manager) publishedGroups(ctx context.Context, id string) ([]PublishedGroup, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT interface_id,revision,applied FROM interface_policies WHERE interface_id<>? AND revision>0 ORDER BY interface_id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var groups []PublishedGroup
	for rows.Next() {
		var owner, data string
		var revision int64
		var p routing.Policy
		if err := rows.Scan(&owner, &revision, &data); err != nil {
			return nil, err
		}
		if json.Unmarshal([]byte(data), &p) != nil {
			return nil, ErrBackend
		}
		for _, g := range p.Groups {
			groups = append(groups, PublishedGroup{owner, p.Name, revision, g})
		}
	}
	return groups, rows.Err()
}

type adapterState struct {
	Now     string     `json:"now"`
	Alive   bool       `json:"alive"`
	History []struct{} `json:"history"`
}

func readAdapters(body io.Reader) (map[string]adapterState, error) {
	var data struct {
		Proxies map[string]adapterState `json:"proxies"`
	}
	err := json.NewDecoder(io.LimitReader(body, 4<<20)).Decode(&data)
	return data.Proxies, err
}

// Only project known names back to IDs. Do not expose the controller
// response, URLs, credentials or active connections to the browser.
func (m *Manager) groupStatus(ctx context.Context, id string, p routing.Policy) []GroupStatus {
	if len(p.Groups) == 0 || !m.engineFor(id).active(id) {
		return nil
	}
	var b outbounds
	if _, err := b.add(ctx, m, id, p, p.Targets()); err != nil || len(b.observations) == 0 {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/proxies", m.engineFor(id).port), nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Authorization", "Bearer "+m.engineFor(id).secret)
	tr := &http.Transport{Proxy: nil}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 1500 * time.Millisecond, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	proxies, err := readAdapters(res.Body)
	if res.StatusCode != 200 || err != nil {
		return nil
	}
	var states []GroupStatus
	for _, binding := range b.observations {
		group, ok := proxies[binding.name]
		if !ok {
			continue
		}
		state := GroupStatus{ID: binding.id, ChainID: binding.chain, Availability: map[string]bool{}}
		if binding.mode != "load-balance" {
			state.Current = binding.members[group.Now]
		}
		for name, member := range binding.members {
			proxy, found := proxies[name]
			if found && (len(proxy.History) > 0 || !proxy.Alive) {
				state.Availability[member] = proxy.Alive
			}
		}
		states = append(states, state)
	}
	return states
}

type RouteSample struct {
	Source      string `json:"source"`
	Destination string `json:"destination"`
	Ingress     string `json:"ingress"`
}

type RouteResult struct {
	Device   string `json:"device"`
	Expected string `json:"expected"`
	Match    bool   `json:"match"`
	Revision int64  `json:"revision"`
}

var devicePattern = regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,14}$")

// A sample answers one IPv4 TCP FIB lookup only. It cannot certify a whole
// CIDR, nft marks, reachability or forwarding permissions.
func (m *Manager) TraceRoute(ctx context.Context, id string, s RouteSample) (RouteResult, error) {
	src, errS := netip.ParseAddr(s.Source)
	dst, errD := netip.ParseAddr(s.Destination)
	if errS != nil || errD != nil || !src.Is4() || !dst.Is4() || !devicePattern.MatchString(s.Ingress) {
		return RouteResult{}, invalid("invalid route sample")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.policyLocked(ctx, id)
	if err != nil {
		return RouteResult{}, err
	}
	if p.Applied == nil || p.RunningRevision == 0 {
		return RouteResult{}, ErrNativeNotReady
	}
	item, err := m.get(ctx, id)
	if err != nil {
		return RouteResult{}, err
	}
	route := p.Applied.DefaultNodeID
	for _, r := range p.Applied.Rules {
		if r.Direction != "source" && r.Direction != "destination" {
			// Validation excludes later bypasses if this rule is not
			// classifiable at ingress. All remaining paths enter TUN.
			route = r.NodeID
			break
		}
		prefix, err := netip.ParsePrefix(r.CIDR)
		if err != nil {
			return RouteResult{}, ErrInvalidPolicy
		}
		if r.Direction == "source" && prefix.Contains(src) || r.Direction == "destination" && prefix.Contains(dst) {
			route = r.NodeID
			break
		}
	}
	sample, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	device, err := routeDevice(sample, s)
	if err != nil {
		return RouteResult{}, ErrNativeNotReady
	}
	result := RouteResult{Device: device, Revision: p.Revision, Expected: "tun", Match: device == item.Device}
	if route == routing.Original {
		result.Expected = "original"
		result.Match = true
		for _, engine := range m.engines() {
			for _, l := range engine.listeners {
				if l.Device == device {
					result.Match = false
				}
			}
		}
	}
	return result, nil
}

func routeOutput(text string) (string, error) {
	fields := strings.Fields(text)
	for i, key := range fields {
		if key == "dev" && i+1 < len(fields) && devicePattern.MatchString(fields[i+1]) {
			return fields[i+1], nil
		}
	}
	return "", ErrNativeNotReady
}
