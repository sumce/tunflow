package routing

import (
	"net/netip"
	"slices"
	"strings"
)

// Match sets belong to the revision, not to a mutable external address book.
// Device entries are exact source addresses; L2 policy stays upstream of TUN.
type MatchSet struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	Entries []string `json:"entries"`
}

func setKind(s string) bool {
	switch s {
	case "ip-set", "source-set", "domain-set", "device":
		return true
	}
	return false
}
func (p Policy) setShape() bool {
	if len(p.Sets) > 128 {
		return false
	}
	total := 0
	seen := map[string]bool{}
	for _, s := range p.Sets {
		if !strings.HasPrefix(s.ID, "set:") || !idPattern.MatchString(strings.TrimPrefix(s.ID, "set:")) || seen[s.ID] || !setKind(s.Kind) || len(s.Name) > 192 || s.Entries == nil || len(s.Entries) > 4096 {
			return false
		}
		seen[s.ID] = true
		total += len(s.Entries)
		for _, entry := range s.Entries {
			if len(entry) > 254 {
				return false
			}
		}
	}
	return total <= 8192
}
func network(s string, ipv6 bool) (netip.Prefix, bool) {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "/") {
		a, err := netip.ParseAddr(s)
		if err != nil || a.Zone() != "" {
			return netip.Prefix{}, false
		}
		s = netip.PrefixFrom(a, a.BitLen()).String()
	}
	prefix, err := netip.ParsePrefix(s)
	return prefix.Masked(), err == nil && !prefix.Addr().Is4In6() && (ipv6 || prefix.Addr().Is4())
}
func normalizeSets(p *Policy, report func(string, string)) map[string]MatchSet {
	p.Sets = slices.Clone(p.Sets)
	sets := map[string]MatchSet{}
	for i, s := range p.Sets {
		s.Name = strings.TrimSpace(s.Name)
		normalized := []string{}
		valid := ValidName(s.Name) && len(s.Entries) > 0
		for _, entry := range s.Entries {
			value := strings.TrimSpace(entry)
			if s.Kind == "domain-set" {
				value = strings.TrimSuffix(strings.TrimPrefix(strings.ToLower(value), "."), ".")
				if len(value) > 253 {
					valid = false
				}
				for _, label := range strings.Split(value, ".") {
					if !labelPattern.MatchString(label) {
						valid = false
					}
				}
			} else {
				prefix, ok := network(value, p.IPv6)
				if !ok || s.Kind == "device" && prefix.Bits() != prefix.Addr().BitLen() {
					valid = false
				}
				value = prefix.String()
			}
			normalized = append(normalized, value)
		}
		if !valid {
			report(s.ID, "invalid_set")
			continue
		}
		slices.Sort(normalized)
		s.Entries = slices.Compact(normalized)
		p.Sets[i] = s
		sets[s.ID] = s
	}
	return sets
}
