package routing

import (
	"reflect"
	"slices"
	"strings"
)

// Bare IDs retain the P0 wire format. The colon is outside the node ID
// alphabet, so an action cannot shadow a library node or a display name.
const (
	Direct   = "action:direct"
	Reject   = "action:reject"
	Original = "action:original"
)

type Group struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Mode     string   `json:"mode"`
	Members  []string `json:"members"`
	Selected string   `json:"selected,omitempty"`
}

type Chain struct {
	ID   string   `json:"id"`
	Name string   `json:"name"`
	Hops []string `json:"hops"` // client-facing hop first
}

func IsAction(id string) bool { return id == Direct || id == Reject || id == Original }
func NodeID(id string) string {
	if idPattern.MatchString(id) {
		return id
	}
	return ""
}

func (p Policy) Group(id string) (Group, bool) {
	for _, g := range p.Groups {
		if g.ID == id {
			return g, true
		}
	}
	return Group{}, false
}
func (p Policy) Chain(id string) (Chain, bool) {
	for _, c := range p.Chains {
		if c.ID == id {
			return c, true
		}
	}
	return Chain{}, false
}

// Include unused definitions in the guard set, but never emit health
// checks for unreachable objects.
func (p Policy) References() []string {
	ids := []string{}
	add := func(id string) {
		if NodeID(id) != "" {
			ids = append(ids, id)
		}
	}
	for _, r := range p.Rules {
		add(r.NodeID)
	}
	add(p.DefaultNodeID)
	for _, g := range p.Groups {
		for _, id := range g.Members {
			add(id)
		}
	}
	for _, c := range p.Chains {
		for _, id := range c.Hops {
			add(id)
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

func (p Policy) Targets() []string {
	ids := []string{p.DefaultNodeID}
	for _, r := range p.Rules {
		ids = append(ids, r.NodeID)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

func (p Policy) checkDefinitions(available map[string]bool, report func(string, string)) {
	for _, g := range p.Groups {
		if !ValidName(g.Name) {
			report(g.ID, "invalid_name")
		}
		if len(g.Members) == 0 {
			report(g.ID, "empty_group")
		}
		seen := map[string]bool{}
		for _, id := range g.Members {
			if !available[id] || NodeID(id) == "" {
				report(g.ID, "missing_node")
				break
			}
			if seen[id] {
				report(g.ID, "duplicate_member")
				break
			}
			seen[id] = true
		}
		switch g.Mode {
		case "select":
			if !seen[g.Selected] {
				report(g.ID, "missing_selection")
			}
		case "url-test", "fallback", "load-balance":
			if g.Selected != "" {
				report(g.ID, "invalid_mode")
			}
		default:
			report(g.ID, "invalid_mode")
		}
	}
	for _, c := range p.Chains {
		if !ValidName(c.Name) {
			report(c.ID, "invalid_name")
		}
		if len(c.Hops) < 2 {
			report(c.ID, "short_chain")
		}
		seen := map[string]bool{}
		for _, hop := range c.Hops {
			members := []string{hop}
			if g, ok := p.Group(hop); ok {
				members = g.Members
			} else if !available[hop] || NodeID(hop) == "" {
				report(c.ID, "invalid_hop")
				break
			}
			for _, id := range members {
				if seen[id] {
					report(c.ID, "cycle")
					break
				}
				seen[id] = true
			}
		}
	}
}

// Each downstream transport needs a TCP dialer. A UDP-only transport can
// be an entry, but is not assumed to work over arbitrary upstreams.
func (p Policy) CheckTransports(types map[string]string) []Issue {
	var issues []Issue
	for _, c := range p.Chains {
		for i, hop := range c.Hops {
			if i == 0 {
				continue
			}
			members := []string{hop}
			if g, ok := p.Group(hop); ok {
				members = g.Members
			}
			for _, id := range members {
				switch strings.ToLower(types[id]) {
				case "ss", "socks5", "http", "trojan", "vmess", "vless":
				default:
					issues = append(issues, Issue{Object: c.ID, Code: "incompatible_hop", Hop: i + 1})
					goto next
				}
			}
		}
	next:
	}
	return issues
}

// Compare assignments by stable rule ID, not by global set membership.
// Changing a definition in place also changes every path using it.
func (p Policy) ChangedTargets(old Policy) []string {
	prev := map[string]string{"default": old.DefaultNodeID}
	for _, r := range old.Rules {
		prev[r.ID] = r.NodeID
	}
	var ids []string
	add := func(key, id string) {
		if !IsAction(id) && (prev[key] != id || !p.samePath(old, id)) {
			ids = append(ids, id)
		}
	}
	add("default", p.DefaultNodeID)
	for _, r := range p.Rules {
		add(r.ID, r.NodeID)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

func (p Policy) samePath(old Policy, id string) bool {
	if g, ok := p.Group(id); ok {
		before, exists := old.Group(id)
		return exists && g.Mode == before.Mode && g.Selected == before.Selected && slices.Equal(g.Members, before.Members)
	}
	if c, ok := p.Chain(id); ok {
		before, exists := old.Chain(id)
		if !exists || !slices.Equal(c.Hops, before.Hops) {
			return false
		}
		for _, hop := range c.Hops {
			if strings.HasPrefix(hop, "group:") && !p.samePath(old, hop) {
				return false
			}
		}
	}
	return true
}

func (p Policy) SameRoutes(old Policy) bool {
	return p.Dedicated == old.Dedicated && slices.Equal(p.DNS, old.DNS) && p.IPv6 == old.IPv6 && p.UDP == old.UDP && reflect.DeepEqual(p.Sets, old.Sets) && p.DefaultNodeID == old.DefaultNodeID && reflect.DeepEqual(p.Rules, old.Rules) && len(p.ChangedTargets(old)) == 0
}
