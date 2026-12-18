package routing

import (
	"slices"
	"testing"
)

func TestChangedTargetsUseAssignmentsAndDefinitions(t *testing.T) {
	old := Policy{DefaultNodeID: "a", Rules: []Rule{{ID: "one", NodeID: "a"}, {ID: "two", NodeID: "b"}}}
	next := Policy{DefaultNodeID: "b", Rules: []Rule{{ID: "two", NodeID: "b"}, {ID: "one", NodeID: "b"}}}
	if got := next.ChangedTargets(old); !slices.Equal(got, []string{"b"}) {
		t.Fatalf("rewire probes %v", got)
	}
	if got := next.ChangedTargets(next); len(got) != 0 {
		t.Fatalf("unchanged targets %v", got)
	}
	old = Policy{DefaultNodeID: "chain:media", Groups: []Group{{ID: "group:in", Mode: "select", Members: []string{"a", "b"}, Selected: "a"}}, Chains: []Chain{{ID: "chain:media", Hops: []string{"group:in", "c"}}}}
	next = old
	next.Groups = slices.Clone(old.Groups)
	next.Groups[0].Selected = "b"
	if next.SameRoutes(old) || !slices.Equal(next.ChangedTargets(old), []string{"chain:media"}) {
		t.Fatal("changed entry not probed")
	}
}

func TestIngressAndMatcherBoundaries(t *testing.T) {
	p := Policy{Name: "Lab", DefaultNodeID: Original, Rules: []Rule{{ID: "one", Direction: "domain", Value: "Media.Example.invalid.", NodeID: Reject}}}
	check := func(code, obj string) {
		t.Helper()
		_, issues := Normalize(p, nil)
		if !slices.ContainsFunc(issues, func(i Issue) bool { return i.Object == obj && i.Code == code }) {
			t.Fatalf("missing %s for %s in %+v", code, obj, issues)
		}
	}
	check("ingress_conflict", "one")
	p.DefaultNodeID = ""
	check("missing_target", "interface")
	p.DefaultNodeID = Direct
	p.Rules = append([]Rule{{ID: "except", Direction: "source", CIDR: "192.0.2.1", NodeID: Original}}, p.Rules...)
	n, issues := Normalize(p, nil)
	if !Valid(issues) || n.Rules[1].Value != "media.example.invalid" {
		t.Fatalf("ordered bypass: %+v %v", n, issues)
	}
	p.Rules[1].Value = "example.invalid,DIRECT"
	check("invalid_domain", "one")
	p.Rules[1] = Rule{ID: "country", Direction: "geoip", Value: "ZZ", NodeID: Reject}
	check("invalid_country", "country")
}

func TestChainRejectsLoopsDanglingAndUnsupportedHops(t *testing.T) {
	p := Policy{Name: "Office", DefaultNodeID: "chain:test", Groups: []Group{{ID: "group:a", Name: "Group", Mode: "fallback", Members: []string{"a", "b"}}}, Chains: []Chain{{ID: "chain:test", Name: "Test", Hops: []string{"group:a", "b"}}}}
	for _, id := range []string{"a", "chain:test", "group:missing", Direct, ""} {
		p.Chains[0].Hops[1] = id
		_, issues := Normalize(p, map[string]bool{"a": true, "b": true})
		if Valid(issues) || issues[0].Object != "chain:test" {
			t.Fatalf("invalid hop %q accepted: %v", id, issues)
		}
	}
	p.Chains[0].Hops[1] = "c"
	if issues := p.CheckTransports(map[string]string{"c": "tuic"}); len(issues) != 1 || issues[0].Hop != 2 {
		t.Fatalf("bad transport: %v", issues)
	}
}

func TestWaypointsAreBounded(t *testing.T) {
	p := Policy{Name: "test", DefaultNodeID: Reject}
	l := Layout{Bends: map[string][]Point{"default/action:reject": {{X: -2, Y: 20}}}}
	if !CheckShape(p, l) {
		t.Fatal("valid waypoint rejected")
	}
	l.Bends["default/action:reject"] = make([]Point, 17)
	if CheckShape(p, l) {
		t.Fatal("waypoint limit")
	}
	l.Bends["default/action:reject"] = []Point{{Y: 1e7}}
	if CheckShape(p, l) {
		t.Fatal("point out of range")
	}
}

func TestSetPolicy(t *testing.T) {
	p := Policy{Name: "test", DefaultNodeID: Reject, IPv6: true}
	for i, kind := range []string{"ip-set", "source-set", "device", "domain-set"} {
		s := MatchSet{ID: "set:" + kind, Name: "Lab", Kind: kind, Entries: []string{[]string{"2001:db8::1", "192.0.2.32/24", "192.0.2.10", "Media.Example.invalid."}[i]}}
		p.Sets = append(p.Sets, s)
		p.Rules = append(p.Rules, Rule{ID: "rule" + kind, Direction: kind, Value: s.ID, NodeID: Reject})
	}
	n, issues := Normalize(p, nil)
	if !Valid(issues) || !CheckShape(p, Layout{}) {
		t.Fatal(issues)
	}
	if n.Sets[0].Entries[0] != "2001:db8::1/128" || n.Sets[3].Entries[0] != "media.example.invalid" || p.Sets[3].Entries[0] != "Media.Example.invalid." {
		t.Fatal("normalization must not mutate drafts")
	}
	got := n.Compile(func(string) string { return "REJECT" }, "lab-")
	if got[2] != "RULE-SET,lab-set:device,REJECT,src,no-resolve" || got[3] != "RULE-SET,lab-set:domain-set,REJECT" {
		t.Fatal(got)
	}
	if n.SameRoutes(p) {
		t.Fatal("changed set not applied")
	}
	for i, bad := range []string{"2001:db8::1%zone", "bad", "192.0.2.0/24", "example.invalid,DIRECT"} {
		original := p.Sets[i].Entries[0]
		p.Sets[i].Entries[0] = bad
		if _, issues := Normalize(p, nil); Valid(issues) {
			t.Fatal(bad)
		}
		p.Sets[i].Entries[0] = original
	}
	p.IPv6 = false
	if _, issues := Normalize(p, nil); Valid(issues) {
		t.Fatal("ipv6 requires explicit opt in")
	}
}
