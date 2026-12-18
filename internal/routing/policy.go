// Package routing compiles interface-local policies. There is deliberately
// no arbitrary graph, raw rule text or proxy configuration in the wire model.
package routing

import (
	"net/netip"
	"regexp"
	"slices"
	"strings"
)

type Policy struct {
	Dedicated bool       `json:"dedicated,omitempty"`
	DNS       []string   `json:"dns,omitempty"`
	Sets      []MatchSet `json:"sets,omitempty"`
	IPv6      bool       `json:"ipv6,omitempty"`
	UDP       bool       `json:"udp,omitempty"`

	Name          string  `json:"name"`
	DefaultNodeID string  `json:"defaultNodeId"`
	Rules         []Rule  `json:"rules"` // array order is explicit priority
	Groups        []Group `json:"groups,omitempty"`
	Chains        []Chain `json:"chains,omitempty"`
}

type Rule struct {
	ID        string `json:"id"`
	Direction string `json:"direction"`
	CIDR      string `json:"cidr"`
	NodeID    string `json:"nodeId"`
	Value     string `json:"value,omitempty"`
}

type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type Layout struct {
	Frames    []Frame            `json:"frames,omitempty"`
	Templates []Template         `json:"templates,omitempty"`
	Bends     map[string][]Point `json:"bends,omitempty"`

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
	Hop        int    `json:"hop,omitempty"`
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

var wirePattern = regexp.MustCompile("^[a-zA-Z0-9_:/-]{1,240}$")
var idPattern = regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")
var namePattern = regexp.MustCompile(`^[\pL\pN][\pL\pN _.-]{0,47}$`)

func ValidName(name string) bool { return namePattern.MatchString(name) }

// CheckShape bounds the wire format, including incomplete drafts. References
// to missing definitions are reported on the owning object by Normalize.
func CheckShape(p Policy, l Layout) bool {
	if len(p.DNS) > 4 || !p.setShape() || len(p.Rules) > 512 || len(l.Nodes) > 512 || len(l.Positions) > 1536 || len(p.Name) > 192 || len(p.Groups) > 128 || len(p.Chains) > 64 {
		return false
	}
	objects := map[string]bool{"interface": true, "default": true, Direct: true, Reject: true, Original: true}
	typed := func(id, prefix string) bool {
		return strings.HasPrefix(id, prefix) && idPattern.MatchString(strings.TrimPrefix(id, prefix))
	}
	validTarget := func(id string) bool {
		return id == "" || IsAction(id) || NodeID(id) != "" || typed(id, "group:") || typed(id, "chain:")
	}
	if !validTarget(p.DefaultNodeID) {
		return false
	}
	for _, r := range p.Rules {
		if !idPattern.MatchString(r.ID) || r.ID == "library" || objects[r.ID] || len(r.CIDR) > 64 || len(r.Value) > 253 || !validTarget(r.NodeID) || kinds[r.Direction] == "" {
			return false
		}
		objects[r.ID] = true
	}
	for _, g := range p.Groups {
		if !typed(g.ID, "group:") || objects[g.ID] || len(g.Name) > 192 || g.Members == nil || len(g.Members) > 256 || len(g.Mode) > 32 || (g.Selected != "" && NodeID(g.Selected) == "") {
			return false
		}
		for _, node := range g.Members {
			if NodeID(node) == "" {
				return false
			}
		}
		objects[g.ID] = true
	}
	for _, c := range p.Chains {
		if !typed(c.ID, "chain:") || objects[c.ID] || len(c.Name) > 192 || c.Hops == nil || len(c.Hops) > 8 {
			return false
		}
		for _, id := range c.Hops {
			if !validTarget(id) {
				return false
			}
		}
		objects[c.ID] = true
	}
	for _, id := range l.Nodes {
		if !idPattern.MatchString(id) || id == "library" || objects[id] {
			return false
		}
		objects[id] = true
	}
	for _, id := range p.References() {
		if objects[id] && !slices.Contains(l.Nodes, id) {
			return false
		}
		objects[id] = true
	}
	if len(p.References()) > 512 {
		return false
	}
	if !l.validateFrames(objects) || len(l.Bends) > 2048 {
		return false
	}
	for key, points := range l.Bends {
		if !wirePattern.MatchString(key) || len(points) > 16 {
			return false
		}
		for _, point := range points {
			if !inBounds(point) {
				return false
			}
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
	report := func(obj, code string) { issues = append(issues, Issue{Object: obj, Code: code}) }
	p.checkDefinitions(available, report)
	sets := normalizeSets(&p, report)
	p.DNS = slices.Clone(p.DNS)
	for i, v := range p.DNS {
		a, err := netip.ParseAddr(strings.TrimSpace(v))
		if err != nil || a.Zone() != "" || a.Is4In6() || !a.IsGlobalUnicast() || a.Is6() && !p.IPv6 {
			report("interface", "invalid_dns")
			break
		}
		p.DNS[i] = a.String()
	}
	if len(p.DNS) > 0 {
		p.Dedicated = true
	}
	check := func(object, id string) {
		_, group := p.Group(id)
		_, chain := p.Chain(id)
		switch {
		case id == "":
			report(object, "missing_target")
		case group || chain || IsAction(id):
		case NodeID(id) == "" || !available[id]:
			report(object, "missing_node")
		}
	}
	if !ValidName(p.Name) {
		issues = append(issues, Issue{Object: "interface", Code: "invalid_name"})
	}
	check("interface", p.DefaultNodeID)
	// An external bypass depends on knowing the result of every earlier
	// match. Host, SNI and GeoIP are not classifiers in the OpenWrt plan.
	lastBypass := -1
	for i, r := range p.Rules {
		if r.NodeID == Original {
			lastBypass = i
		}
	}
	if p.DefaultNodeID == Original {
		lastBypass = len(p.Rules)
	}
	prefixes := make([]netip.Prefix, len(p.Rules))
	for i, r := range p.Rules {
		check(r.ID, r.NodeID)
		if setKind(r.Direction) {
			if i <= lastBypass {
				report(r.ID, "ingress_conflict")
			}
			if sets[r.Value].Kind != r.Direction {
				report(r.ID, "invalid_set")
			}
			p.Rules[i].CIDR = ""
			continue
		}
		if r.Direction != "source" && r.Direction != "destination" {
			if i <= lastBypass {
				report(r.ID, "ingress_conflict")
			}
			v := strings.ToLower(strings.TrimSpace(r.Value))
			p.Rules[i].CIDR = ""
			switch r.Direction {
			case "geoip":
				v = strings.ToUpper(v)
				if !countryCodes[v] {
					report(r.ID, "invalid_country")
				}
			case "keyword":
				if !keywordPattern.MatchString(v) {
					report(r.ID, "invalid_domain")
				}
			case "domain", "suffix":
				v = strings.TrimSuffix(v, ".")
				if r.Direction == "suffix" {
					v = strings.TrimPrefix(v, ".")
				}
				if v == "" || len(v) > 253 {
					report(r.ID, "invalid_domain")
				} else {
					for _, label := range strings.Split(v, ".") {
						if !labelPattern.MatchString(label) {
							report(r.ID, "invalid_domain")
							break
						}
					}
				}
			default:
				report(r.ID, "invalid_domain")
			}
			p.Rules[i].Value = v
			continue
		}
		p.Rules[i].Value = ""
		prefix, ok := network(r.CIDR, p.IPv6)
		if !ok {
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

var labelPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
var keywordPattern = regexp.MustCompile(`^[a-z0-9_.-]{1,253}$`)
var kinds = map[string]string{"ip-set": "RULE-SET", "source-set": "RULE-SET", "device": "RULE-SET", "domain-set": "RULE-SET", "source": "SRC-IP-CIDR", "destination": "IP-CIDR", "domain": "DOMAIN", "suffix": "DOMAIN-SUFFIX", "keyword": "DOMAIN-KEYWORD", "geoip": "RULE-SET"}

// The ingress plan excludes Original before TUN. Reject an unexpected
// packet reaching that branch. It must never become a DIRECT connection.
func (p Policy) Compile(resolve func(string) string, geoPrefix string) []string {
	rules := make([]string, 0, len(p.Rules)+1)
	for _, r := range p.Rules {
		v, flags := r.Value, ""
		switch r.Direction {
		case "source", "destination":
			v, flags = r.CIDR, ",no-resolve"
		case "geoip", "ip-set":
			v, flags = geoPrefix+r.Value, ",no-resolve"
		case "device", "source-set":
			v, flags = geoPrefix+r.Value, ",src,no-resolve"
		case "domain-set":
			v = geoPrefix + r.Value
		}
		rules = append(rules, kinds[r.Direction]+","+v+","+resolve(r.NodeID)+flags)
	}
	return append(rules, "MATCH,"+resolve(p.DefaultNodeID))
}

// ISO 3166-1 alpha-2. Display names come from Intl.DisplayNames in the UI.
var countryCodes = func() map[string]bool {
	result := map[string]bool{}
	for _, code := range strings.Fields("AD AE AF AG AI AL AM AO AQ AR AS AT AU AW AX AZ BA BB BD BE BF BG BH BI BJ BL BM BN BO BQ BR BS BT BV BW BY BZ CA CC CD CF CG CH CI CK CL CM CN CO CR CU CV CW CX CY CZ DE DJ DK DM DO DZ EC EE EG EH ER ES ET FI FJ FK FM FO FR GA GB GD GE GF GG GH GI GL GM GN GP GQ GR GS GT GU GW GY HK HM HN HR HT HU ID IE IL IM IN IO IQ IR IS IT JE JM JO JP KE KG KH KI KM KN KP KR KW KY KZ LA LB LC LI LK LR LS LT LU LV LY MA MC MD ME MF MG MH MK ML MM MN MO MP MQ MR MS MT MU MV MW MX MY MZ NA NC NE NF NG NI NL NO NP NR NU NZ OM PA PE PF PG PH PK PL PM PN PR PS PT PW PY QA RE RO RS RU RW SA SB SC SD SE SG SH SI SJ SK SL SM SN SO SR SS ST SV SX SY SZ TC TD TF TG TH TJ TK TL TM TN TO TR TT TV TW TZ UA UG UM US UY UZ VA VC VE VG VI VN VU WF WS YE YT ZA ZM ZW") {
		result[code] = true
	}
	return result
}()
