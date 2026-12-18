package iface

import (
	"bytes"
	"context"
	"errors"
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
