package subscription

import "gopkg.in/yaml.v3"

type parsedNode struct {
	Node    Node
	Origins []string
}

// parseSubscription reads only the top-level `proxies` list. Rules, DNS, TUN,
// proxy groups and every other system setting in a Clash/Mihomo YAML document
// are intentionally ignored: TunFlow owns those settings and never imports a
// subscription's system configuration.
func parseSubscription(data []byte) ([]parsedNode, int, error) {
	var raw any
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, 0, parseError("subscription YAML is invalid")
	}
	root, err := normalizeMap(raw)
	if err != nil {
		return nil, 0, parseError("subscription response is not a Clash/Mihomo YAML mapping; use a Clash/Mihomo subscription link")
	}
	proxies, ok := root["proxies"]
	if !ok {
		return nil, 0, parseError("subscription does not contain a proxies list")
	}
	items, ok := proxies.([]any)
	if !ok {
		return nil, 0, parseError("subscription proxies must be a list")
	}
	if len(items) > maxSubscriptionNodes {
		return nil, 0, parseError("subscription contains too many proxy entries")
	}

	byFingerprint := make(map[string]int)
	nodes := make([]parsedNode, 0, len(items))
	skipped := 0
	for _, item := range items {
		config, err := normalizeMap(item)
		if err != nil {
			skipped++
			continue
		}
		name, nodeType, server, port, err := nodeMetadata(config)
		if err != nil {
			skipped++
			continue
		}
		config["name"] = name
		config["type"] = nodeType
		config["server"] = server
		config["port"] = int64(port)
		if err := validateNoChain(config); err != nil {
			skipped++
			continue
		}
		fingerprint, err := fingerprintNode(config)
		if err != nil {
			skipped++
			continue
		}
		if _, err := encodeNodeConfig(config); err != nil {
			skipped++
			continue
		}
		if index, exists := byFingerprint[fingerprint]; exists {
			nodes[index].Origins = appendUnique(nodes[index].Origins, name)
			continue
		}
		byFingerprint[fingerprint] = len(nodes)
		nodes = append(nodes, parsedNode{
			Node: Node{
				Name: name, Type: nodeType, Server: server, Port: port,
				Config: config, Fingerprint: fingerprint,
			},
			Origins: []string{name},
		})
	}
	if len(nodes) == 0 {
		return nil, skipped, parseError("no valid proxy nodes were found")
	}
	return nodes, skipped, nil
}

func appendUnique(values []string, value string) []string {
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}
