package iface

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"gopkg.in/yaml.v3"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sumce/tunflow/internal/routing"
	"github.com/sumce/tunflow/internal/subscription"
)

func TestCanvasDraftAndSharedRules(t *testing.T) {
	ctx := context.Background()
	catalog := &fakeNodeProvider{nodes: map[string]subscription.Node{}}
	m, _ := newTestManagerWithNodes(t, catalog)
	for _, id := range []string{"hk", "us", "jp"} {
		node := testNode(id, id, "http", "203.0.113.1", 8080)
		catalog.nodes[id] = node
		insertNodeRecord(t, m, node)
	}
	if policyProxy("DIRECT") || policyProxy("pass") {
		t.Fatal("built-ins must not be proxy targets")
	}
	office, err := m.Create(ctx, CreateRequest{Name: "Office"})
	if err != nil || office.SourceIP != "" || office.ExitMode != ExitModePolicy {
		t.Fatalf("create: %+v %v", office, err)
	}
	guest, err := m.Create(ctx, CreateRequest{Name: "Guest", NodeID: "hk"})
	if err != nil || office.Device == guest.Device || guest.LogicalName == office.LogicalName {
		t.Fatalf("guest: %+v %v", guest, err)
	}
	if _, err = m.ApplyPolicy(ctx, office.ID, 1); !errors.Is(err, ErrInvalidPolicy) {
		t.Fatalf("missing default: %v", err)
	}
	g, err := m.ApplyPolicy(ctx, guest.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	req := DraftRequest{Version: 1,
		Draft: routing.Policy{Name: office.Name, DefaultNodeID: "jp", Rules: []routing.Rule{
			{ID: "a", Direction: "source", CIDR: "192.0.2.10", NodeID: "hk"},
			{ID: "b", Direction: "source", CIDR: "192.0.2.20", NodeID: "us"},
			{ID: "c", Direction: "destination", CIDR: "203.0.113.9/24", NodeID: "hk"},
		}},
		Layout: routing.Layout{Nodes: []string{"jp", "us", "hk"}, Positions: map[string]routing.Point{}}}
	p, err := m.EditPolicy(ctx, office.ID, req, false)
	if err != nil || p.Applied != nil || p.Enabled {
		t.Fatalf("save: %+v %v", p, err)
	}
	if _, err = m.EditPolicy(ctx, office.ID, req, false); !errors.Is(err, ErrStalePolicy) {
		t.Fatalf("stale: %v", err)
	}
	p, err = m.ApplyPolicy(ctx, office.ID, p.Version)
	if err != nil || p.Revision != 1 || p.RunningRevision != 0 {
		t.Fatalf("apply stopped: %+v %v", p, err)
	}
	set := listeners{office.ID: listenerFor(office, p), guest.ID: listenerFor(guest, g)}
	yaml1, err := m.sharedConfig(ctx, set)
	if err != nil {
		t.Fatal(err)
	}
	yaml2, err := m.sharedConfig(ctx, set)
	if err != nil || !bytes.Equal(yaml1, yaml2) {
		t.Fatal("unstable config")
	}
	config := string(yaml1)
	if strings.Count(config, "auto-route: false") != 2 || strings.Contains(config, "DIRECT") || strings.Count(config, "name: tf-out-hk") != 1 {
		t.Fatalf("unexpected listeners or proxies: %s", config)
	}
	for _, l := range set {
		if !strings.Contains(config, "rule: tf-rules-"+l.ID) {
			t.Fatalf("listener lacks its own rules")
		}
	}
	expected := []string{"SRC-IP-CIDR,192.0.2.10/32,tf-out-hk,no-resolve", "SRC-IP-CIDR,192.0.2.20/32,tf-out-us,no-resolve", "IP-CIDR,203.0.113.0/24,tf-out-hk,no-resolve", "MATCH,tf-out-jp"}
	for _, line := range expected {
		var ok bool
		_, config, ok = strings.Cut(config, line)
		if !ok {
			t.Fatalf("missing or misordered rule %s", line)
		}
	}
	req.Version, req.Draft = p.Version, p.Draft
	req.Layout.Positions["default"] = routing.Point{X: 32, Y: 48}
	p, err = m.EditPolicy(ctx, office.ID, req, false)
	if err != nil {
		t.Fatal(err)
	}
	p, err = m.ApplyPolicy(ctx, office.ID, p.Version)
	if err != nil || p.Revision != 1 {
		t.Fatalf("layout changed policy: %v", err)
	}
	req.Version = p.Version
	req.Draft.Rules[0].NodeID = "us"
	req.Draft.Rules[1].CIDR = "bad"
	p, err = m.EditPolicy(ctx, office.ID, req, false)
	if err != nil || routing.Valid(p.Issues) {
		t.Fatalf("incomplete draft: %v", err)
	}
	if _, err = m.ApplyPolicy(ctx, office.ID, p.Version); !errors.Is(err, ErrInvalidPolicy) {
		t.Fatalf("invalid apply: %v", err)
	}
	p, err = m.Policy(ctx, office.ID)
	if err != nil || p.Applied.Rules[0].NodeID != "hk" || p.Draft.Rules[0].NodeID != "us" || p.Revision != 1 {
		t.Fatalf("failed apply lost state: %+v %v", p, err)
	}
}

func TestCanvasIsolatesChainMembersAndPinsGeo(t *testing.T) {
	ctx := context.Background()
	catalog := &fakeNodeProvider{nodes: map[string]subscription.Node{}}
	m, _ := newTestManagerWithNodes(t, catalog)
	for i, id := range []string{"a", "b", "c", "d"} {
		node := testNode(id, id, "http", "203.0.113.1", 8000+i)
		catalog.nodes[id] = node
		insertNodeRecord(t, m, node)
	}
	dir := filepath.Join(m.dataDir, "geoip")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "JP.txt")
	if err := os.WriteFile(file, []byte("203.0.113.81/32\n"), 0600); err != nil {
		t.Fatal(err)
	}
	item, err := m.Create(ctx, CreateRequest{Name: "Office"})
	if err != nil {
		t.Fatal(err)
	}
	policy := routing.Policy{Name: "Office", DefaultNodeID: routing.Reject,
		Rules:  []routing.Rule{{ID: "media", Direction: "domain", Value: "media.example.invalid", NodeID: "chain:m"}, {ID: "jp", Direction: "geoip", Value: "JP", NodeID: "group:out"}},
		Groups: []routing.Group{{ID: "group:in", Name: "Entry", Mode: "load-balance", Members: []string{"a", "b"}}, {ID: "group:out", Name: "Exit", Mode: "select", Members: []string{"c", "d"}, Selected: "d"}},
		Chains: []routing.Chain{{ID: "chain:m", Name: "Media", Hops: []string{"group:in", "group:out"}}}}
	req := DraftRequest{Version: 1, Draft: policy, Layout: routing.Layout{Nodes: []string{}, Positions: map[string]routing.Point{}}}
	doc, err := m.EditPolicy(ctx, item.ID, req, false)
	if err != nil || !routing.Valid(doc.Issues) {
		t.Fatalf("save %v %v", err, doc.Issues)
	}
	doc, err = m.ApplyPolicy(ctx, item.ID, doc.Version)
	if err != nil {
		t.Fatal(err)
	}
	var count int
	if err = m.db.QueryRow("SELECT count(*) FROM policy_nodes WHERE interface_id=?", item.ID).Scan(&count); err != nil || count != 4 {
		t.Fatalf("member guards %d %v", count, err)
	}
	if err = os.WriteFile(file, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = m.ApplyPolicy(ctx, item.ID, doc.Version); !errors.Is(err, ErrInvalidPolicy) {
		t.Fatalf("bad update accepted: %v", err)
	}
	doc, err = m.Policy(ctx, item.ID)
	if err != nil || doc.Revision != 1 || routing.Valid(doc.Issues) {
		t.Fatalf("lost applied snapshot: %v", err)
	}
	raw, err := m.sharedConfig(ctx, listeners{item.ID: listenerFor(item, doc)})
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Proxies []map[string]any `yaml:"proxies"`
		Groups  []map[string]any `yaml:"proxy-groups"`
	}
	if err = yaml.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	for _, g := range cfg.Groups {
		if g["dialer-proxy"] != nil || g["type"] == "relay" {
			t.Fatal("group dialer")
		}
	}
	private := 0
	for _, n := range cfg.Proxies {
		if strings.HasPrefix(n["name"].(string), "tf-hop-") {
			private++
			if !strings.HasPrefix(n["dialer-proxy"].(string), "tf-group-") {
				t.Fatal("missing group upstream")
			}
		} else if n["dialer-proxy"] != nil {
			t.Fatal("changed shared node")
		}
	}
	if private != 2 || len(cfg.Groups) != 3 || !bytes.Contains(raw, []byte("203.0.113.81/32")) || !bytes.Contains(raw, []byte("MATCH,REJECT")) {
		t.Fatal("invalid path or snapshot")
	}
	for _, node := range catalog.nodes {
		if node.Config["dialer-proxy"] != nil {
			t.Fatal("mutated node catalog")
		}
	}
	data, _ := json.Marshal(doc)
	if bytes.Contains(data, []byte("password")) || bytes.Contains(data, []byte("203.0.113.81/32")) {
		t.Fatal("private fields leaked")
	}
}

func TestChangedRulePreflightsAlreadyReferencedFailure(t *testing.T) {
	catalog := &fakeNodeProvider{nodes: map[string]subscription.Node{"bad": testNode("bad", "Offline", "http", "203.0.113.99", 8000)}}
	m, _ := newTestManagerWithNodes(t, catalog)
	m.delay = &fakeDelayBackend{err: ErrProbeUnavailable}
	old := routing.Policy{DefaultNodeID: "bad", Rules: []routing.Rule{{ID: "a", NodeID: "old"}}}
	m.shared = sharedEngine{handle: newFakeHandle(), version: "v1.19.35", listeners: listeners{"office": {ID: "office", Policy: old}}}
	candidate := routing.Policy{DefaultNodeID: "bad", Rules: []routing.Rule{{ID: "a", NodeID: "bad"}}}
	err := m.transitionLocked(context.Background(), Interface{ID: "office"}, PolicyDocument{Applied: &candidate}, true, func() error { t.Fatal("committed failed exit"); return nil })
	if !errors.Is(err, ErrExitUnavailable) || m.shared.listeners["office"].Policy.Rules[0].NodeID != "old" {
		t.Fatalf("unexpected outcome: %v", err)
	}
}

func TestDNSRequiresPrivateEngine(t *testing.T) {
	m, _ := newTestManagerWithNodes(t, &fakeNodeProvider{nodes: map[string]subscription.Node{}})
	ctx := context.Background()
	n, issues := routing.Normalize(routing.Policy{Name: "DNS", DefaultNodeID: routing.Reject, DNS: []string{"192.0.2.53"}, IPv6: true, UDP: true}, nil)
	if !n.Dedicated || !routing.Valid(issues) {
		t.Fatal(n, issues)
	}
	l := nativeListener{ID: "one", Device: "tf1", Address: "198.18.0.5/30", Policy: n}
	e := &sharedEngine{key: "one", port: 2345}
	data, err := m.engineConfig(ctx, e, listeners{"one": l})
	if err != nil || !bytes.Contains(data, []byte("192.0.2.53")) || !bytes.Contains(data, []byte("auto-route: false")) || !bytes.Contains(data, []byte("inet6-address")) || !bytes.Contains(data, []byte("iproute2-table-index: 930001")) {
		t.Fatalf("missing listener settings %v", err)
	}
	if _, err = m.sharedConfig(ctx, listeners{"one": l, "two": l}); !errors.Is(err, ErrInvalidPolicy) {
		t.Fatal("leaked DNS across listeners")
	}
	n.DNS = []string{"localhost"}
	if _, issues = routing.Normalize(n, nil); routing.Valid(issues) {
		t.Fatal("unvalidated DNS input")
	}
}
