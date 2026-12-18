// Package routing compiles interface-local policies. There is deliberately
// no arbitrary graph, raw rule text or proxy configuration in the wire model.
package routing

import (
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"
)

type Policy struct {
	Name          string `json:"name"`
	DefaultNodeID string `json:"defaultNodeId"`
	Rules         []Rule `json:"rules"` // array order is explicit priority
}

type Rule struct {
	ID        string `json:"id"`
	Direction string `json:"direction"`
	CIDR      string `json:"cidr"`
	NodeID    string `json:"nodeId"`
}

type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type Layout struct {
	Nodes     []string         `json:"nodes"` // library nodes on the canvas, including unused ones
	Positions map[string]Point `json:"positions"`
	Viewport  *struct {
		Point
		Zoom float64 `json:"zoom"`
	} `json:"viewport,omitempty"`
}

type Issue struct {
	Object     string `json:"object"`
	Code       string `json:"code"`
	ShadowedBy string `json:"shadowedBy,omitempty"`
}

func Valid(issues []Issue) bool {
	for _, v := range issues {
		if v.Code != "shadowed" {
			return false
		}
	}
	return true
}

var idPattern = regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")
var namePattern = regexp.MustCompile(`^[\pL\pN][\pL\pN _.-]{0,47}$`)

func ValidName(name string) bool { return namePattern.MatchString(name) }

func (p Policy) References() []string {
	ids := []string{}
	for _, r := range p.Rules {
		if r.NodeID != "" {
			ids = append(ids, r.NodeID)
		}
	}
	if p.DefaultNodeID != "" {
		ids = append(ids, p.DefaultNodeID)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// CheckShape also applies to incomplete drafts. A rule belongs only to the
// enclosing interface. Its sole outbound can only reference a library ID.
func CheckShape(p Policy, l Layout) bool {
	if len(p.Rules) > 512 || len(l.Nodes) > 512 || len(l.Positions) > 1026 || len(p.Name) > 192 {
		return false
	}
	objects := map[string]bool{"interface": true, "default": true}
	for _, r := range p.Rules {
		if !idPattern.MatchString(r.ID) || r.ID == "library" || objects[r.ID] || len(r.CIDR) > 64 || (r.Direction != "source" && r.Direction != "destination") {
			return false
		}
		objects[r.ID] = true
	}
	for _, id := range l.Nodes {
		if !idPattern.MatchString(id) || objects[id] {
			return false
		}
		objects[id] = true
	}
	for _, id := range p.References() {
		if !slices.Contains(l.Nodes, id) {
			return false
		}
	}
	for k, v := range l.Positions {
		if !objects[k] || !inBounds(v) {
			return false
		}
	}
	return l.Viewport == nil || (inBounds(l.Viewport.Point) && l.Viewport.Zoom >= 0.05 && l.Viewport.Zoom <= 5)
}

func inBounds(p Point) bool { return p.X >= -1e6 && p.X <= 1e6 && p.Y >= -1e6 && p.Y <= 1e6 }

// Normalize returns a copy. Invalid edits must survive a failed validation.
func Normalize(p Policy, available map[string]bool) (Policy, []Issue) {
	p.Rules = slices.Clone(p.Rules)
	p.Name = strings.TrimSpace(p.Name)
	issues := []Issue{}
	check := func(object, id string) {
		if id == "" {
			issues = append(issues, Issue{Object: object, Code: "missing_target"})
		} else if !available[id] {
			issues = append(issues, Issue{Object: object, Code: "missing_node"})
		}
	}
	if !ValidName(p.Name) {
		issues = append(issues, Issue{Object: "interface", Code: "invalid_name"})
	}
	check("interface", p.DefaultNodeID)
	prefixes := make([]netip.Prefix, len(p.Rules))
	for i, r := range p.Rules {
		check(r.ID, r.NodeID)
		cidr := strings.TrimSpace(r.CIDR)
		if !strings.Contains(cidr, "/") {
			cidr += "/32"
		}
		prefix, err := netip.ParsePrefix(cidr)
		if err != nil || !prefix.Addr().Is4() {
			issues = append(issues, Issue{Object: r.ID, Code: "invalid_cidr"})
			continue
		}
		prefix = prefix.Masked()
		prefixes[i] = prefix
		p.Rules[i].CIDR = prefix.String()
		for j, prior := range prefixes[:i] {
			if prior.IsValid() && (p.Rules[j].Direction == r.Direction || prior.Bits() == 0) && prior.Bits() <= prefix.Bits() && prior.Contains(prefix.Addr()) {
				issues = append(issues, Issue{Object: r.ID, Code: "shadowed", ShadowedBy: p.Rules[j].ID})
				break
			}
		}
	}
	return p, issues
}

func ProxyName(id string) string { return "tf-out-" + id }

// Compile receives only a validated, normalized policy. Every path terminates
// at an explicit proxy. The caller uses MATCH,REJECT outside these sub-rules.
func (p Policy) Compile() []string {
	rules := make([]string, 0, len(p.Rules)+1)
	for _, r := range p.Rules {
		kind := "SRC-IP-CIDR"
		if r.Direction == "destination" {
			kind = "IP-CIDR"
		}
		rules = append(rules, fmt.Sprintf("%s,%s,%s,no-resolve", kind, r.CIDR, ProxyName(r.NodeID)))
	}
	return append(rules, "MATCH,"+ProxyName(p.DefaultNodeID))
}
