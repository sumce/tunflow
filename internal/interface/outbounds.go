package iface

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/sumce/tunflow/internal/routing"
)

// Names never contain display names or credentials. Include the listener and
// chain in every private copy, even for a reusable group at the same hop.
type outbounds struct {
	proxies, groups []map[string]any
	seen            map[string]bool
	observations    []groupBinding
}
type groupBinding struct {
	id, chain, name, mode string
	members               map[string]string // runtime name -> library ID
}

func (b *outbounds) add(ctx context.Context, m *Manager, scope string, p routing.Policy, targets []string) (map[string]string, error) {
	if b.seen == nil {
		b.seen = make(map[string]bool)
	}
	resolved := map[string]string{routing.Direct: "DIRECT", routing.Reject: "REJECT", routing.Original: "REJECT"}
	for _, target := range targets {
		if routing.IsAction(target) {
			continue
		}
		chainID := ""
		hops := []string{target}
		if c, ok := p.Chain(target); ok {
			hops = c.Hops
			chainID = c.ID
		}
		upstream := ""
		for i, hop := range hops {
			g, group := p.Group(hop)
			ids := []string{hop}
			if group {
				ids = slices.Clone(g.Members)
				if g.Mode == "select" {
					index := slices.Index(ids, g.Selected)
					if index < 0 {
						return nil, ErrInvalidPolicy
					}
					ids[0], ids[index] = ids[index], ids[0]
				}
			}
			// A chain's entry uses unmodified nodes. Every later member gets
			// its own dialer, including all members of downstream groups.
			prefix := fmt.Sprintf("%s.%s.%d.", scope, chainID, i)
			names := make([]string, 0, len(ids))
			members := map[string]string{}
			for _, id := range ids {
				name := routing.ProxyName(id)
				if upstream != "" {
					name = "tf-hop-" + prefix + id
				}
				names = append(names, name)
				members[name] = id
				if b.seen[name] {
					continue
				}
				node, err := m.requireNode(ctx, id)
				if err != nil {
					return nil, ErrInvalidPolicy
				}
				kind, _ := node.Config["type"].(string)
				if !policyProxy(node.Type) || !policyProxy(kind) || !strings.EqualFold(kind, node.Type) {
					return nil, ErrInvalidPolicy
				}
				cfg := maps.Clone(node.Config)
				if _, exists := cfg["dialer-proxy"]; exists {
					return nil, ErrInvalidPolicy
				}
				cfg["name"] = name
				if upstream != "" {
					cfg["dialer-proxy"] = upstream
				}
				b.proxies = append(b.proxies, cfg)
				b.seen[name] = true
			}
			if len(names) == 0 {
				return nil, ErrInvalidPolicy
			}
			upstream = names[0]
			if !group {
				continue
			}
			upstream = "tf-group-" + prefix + g.ID
			cfg := map[string]any{"name": upstream, "type": g.Mode, "proxies": names}
			if g.Mode != "select" {
				cfg["url"], cfg["interval"], cfg["lazy"] = delayTargetURL, 300, false
			}
			if g.Mode == "load-balance" {
				cfg["strategy"] = "round-robin"
			}
			b.groups = append(b.groups, cfg)
			b.observations = append(b.observations, groupBinding{g.ID, chainID, upstream, g.Mode, members})
		}
		if upstream == "" {
			return nil, ErrInvalidPolicy
		}
		resolved[target] = upstream
	}
	return resolved, nil
}
