package iface

import (
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// writeEngineConfig writes a minimal Shared Engine config for one interface.
// DNS is deliberately disabled (clients keep the original resolver path), the
// TUN Listener never installs auto-routes, and IPv6 is disabled. Policy
// routing and the TCP-only selection live in the platform backend.
//
// A node-mode interface places the chosen Mihomo proxy definition under an
// internal generated name. That keeps its transport-specific fields intact
// (including credentials and plugin options) while avoiding collisions with
// the generated proxy group, the TUN listener or reserved names such as DIRECT.
func writeEngineConfig(spec EngineSpec) error {
	short := strings.TrimPrefix(spec.InterfaceID, "if_")
	if len(short) > 8 {
		short = short[:8]
	}
	proxyName := "tf-proxy-" + short
	groupName := "TF-" + spec.Name
	listenerName := "tf-" + short

	var proxy map[string]any
	if spec.ExitMode == ExitModeNode {
		if spec.NodeConfig == nil {
			return fmt.Errorf("%w: selected node config is missing", ErrBackend)
		}
		proxy = make(map[string]any, len(spec.NodeConfig))
		for key, value := range spec.NodeConfig {
			proxy[key] = value
		}
		proxy["name"] = proxyName
	} else {
		proxy = map[string]any{
			"name":   proxyName,
			"type":   "socks5",
			"server": spec.Socks5Host,
			"port":   spec.Socks5Port,
			"udp":    false,
		}
		if spec.Username != "" {
			proxy["username"] = spec.Username
			proxy["password"] = spec.Password
		}
	}

	engine := map[string]any{
		"mode":       "rule",
		"log-level":  "warning",
		"ipv6":       false,
		"allow-lan":  false,
		"mixed-port": 0,
		"port":       0,
		"socks-port": 0,
		"dns":        map[string]any{"enable": false},
		"proxies":    []any{proxy},
		"proxy-groups": []any{
			map[string]any{
				"name":    groupName,
				"type":    "select",
				"proxies": []any{proxyName, "DIRECT"},
			},
		},
		"listeners": []any{
			map[string]any{
				"name":                  listenerName,
				"type":                  "tun",
				"device":                spec.Device,
				"stack":                 "system",
				"auto-route":            false,
				"auto-detect-interface": false,
				"inet4-address":         []any{tunLocalIP + "/30"},
				"mtu":                   1500,
				"proxy":                 groupName,
			},
		},
		"rules": []any{"MATCH," + groupName},
	}
	encoded, err := yaml.Marshal(engine)
	if err != nil {
		return fmt.Errorf("%w: encode engine config: %v", ErrBackend, err)
	}
	if err := os.WriteFile(spec.ConfigPath, encoded, 0o600); err != nil {
		return fmt.Errorf("%w: write engine config: %v", ErrBackend, err)
	}
	return nil
}
