package iface

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// writeEngineConfig writes a minimal Shared Engine config for one interface.
// DNS is deliberately disabled (clients keep the original resolver path), the
// TUN Listener never installs auto-routes, and IPv6 is disabled. Policy
// routing and the TCP-only selection live in the platform backend.
func writeEngineConfig(spec EngineSpec) error {
	short := strings.TrimPrefix(spec.InterfaceID, "if_")
	if len(short) > 8 {
		short = short[:8]
	}
	proxyName := "tf-proxy-" + short
	groupName := "TF-" + spec.Name
	listenerName := "tf-" + short

	var b strings.Builder
	b.WriteString("mode: rule\n")
	b.WriteString("log-level: warning\n")
	b.WriteString("ipv6: false\n")
	b.WriteString("allow-lan: false\n")
	b.WriteString("dns:\n  enable: false\n")
	b.WriteString("proxies:\n")
	b.WriteString("  - name: " + yamlString(proxyName) + "\n")
	b.WriteString("    type: socks5\n")
	b.WriteString("    server: " + yamlString(spec.Socks5Host) + "\n")
	b.WriteString("    port: " + fmt.Sprintf("%d", spec.Socks5Port) + "\n")
	if spec.Username != "" {
		b.WriteString("    username: " + yamlString(spec.Username) + "\n")
		b.WriteString("    password: " + yamlString(spec.Password) + "\n")
	}
	b.WriteString("    udp: false\n")
	b.WriteString("proxy-groups:\n")
	b.WriteString("  - name: " + yamlString(groupName) + "\n")
	b.WriteString("    type: select\n")
	b.WriteString("    proxies:\n")
	b.WriteString("      - " + yamlString(proxyName) + "\n")
	b.WriteString("      - \"DIRECT\"\n")
	b.WriteString("listeners:\n")
	b.WriteString("  - name: " + yamlString(listenerName) + "\n")
	b.WriteString("    type: tun\n")
	b.WriteString("    device: " + yamlString(spec.Device) + "\n")
	b.WriteString("    stack: system\n")
	b.WriteString("    auto-route: false\n")
	b.WriteString("    auto-detect-interface: false\n")
	b.WriteString("    inet4-address:\n")
	b.WriteString("      - \"198.18.0.1/30\"\n")
	b.WriteString("    mtu: 1500\n")
	b.WriteString("    proxy: " + yamlString(groupName) + "\n")
	b.WriteString("rules:\n")
	b.WriteString("  - " + yamlString("MATCH,"+groupName) + "\n")
	if err := os.WriteFile(spec.ConfigPath, []byte(b.String()), 0o600); err != nil {
		return fmt.Errorf("%w: write engine config: %v", ErrBackend, err)
	}
	return nil
}

func yamlString(value string) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "\"\""
	}
	return string(encoded)
}
