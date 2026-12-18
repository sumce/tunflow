package iface

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"

	"github.com/sumce/tunflow/internal/core"
	"github.com/sumce/tunflow/internal/routing"
	"github.com/sumce/tunflow/internal/subscription"
)

const delayTargetURL = "https://www.gstatic.com/generate_204"

var (
	// ErrProbeTimeout and ErrProbeUnavailable let the manager translate an
	// actual Mihomo probe failure into a stable user-facing reason instead of
	// collapsing every failure into one generic error.
	ErrProbeTimeout     = errors.New("interface: node probe timed out")
	ErrProbeUnavailable = errors.New("interface: node probe unavailable")
)

// TestNodeDelay performs a real Mihomo delay check for one manual or
// subscription node. It prepares the verified runtime if necessary, starts a
// short-lived probe engine with this node only (no TUN listener and no system
// policy changes), asks Mihomo's proxy API for the delay, and removes the
// temporary runtime directory afterwards.
//
// The public interface policy remains unchanged: the probe listens only on a
// loopback controller port and rejects all inbound proxy ports by configuring
// them as zero.
func (m *Manager) TestNodeDelay(ctx context.Context, node subscription.Node) (int, error) {
	if node.Config == nil {
		return 0, fmt.Errorf("%w: node configuration is missing", subscription.ErrDelayFailed)
	}
	m.mu.Lock()
	if m.shutdown {
		m.mu.Unlock()
		return 0, fmt.Errorf("%w: interface runtime is shutting down", subscription.ErrDelayFailed)
	}
	version, err := m.preparedCoreLocked(ctx)
	if err != nil {
		m.mu.Unlock()
		return 0, fmt.Errorf("%w: inspect prepared core: %v", subscription.ErrDelayFailed, err)
	}
	if version == "" {
		artifacts, listErr := m.artifacts.ListArtifacts(ctx)
		if listErr != nil {
			m.mu.Unlock()
			return 0, fmt.Errorf("%w: list verified cores: %v", subscription.ErrDelayFailed, listErr)
		}
		for _, artifact := range artifacts {
			if artifact.OS == core.TargetOS && artifact.Arch == currentArch() {
				version = artifact.Version
				break
			}
		}
		if version == "" {
			m.mu.Unlock()
			return 0, subscription.ErrCoreNotPrepared
		}
		if prepareErr := m.prepareCoreLocked(ctx, version); prepareErr != nil {
			m.mu.Unlock()
			return 0, fmt.Errorf("%w: prepare core: %v", subscription.ErrDelayFailed, prepareErr)
		}
	}
	binaryPath := m.coreBinaryPath(version)
	m.mu.Unlock()

	return m.probeNode(ctx, binaryPath, node, false)
}

// probeNode does not acquire m.mu. A switch already holds the mutation lock
// and uses the same core as the running interface, not the newest download.
func (m *Manager) probeNode(ctx context.Context, binaryPath string, node subscription.Node, preflight bool) (int, error) {
	return m.runProbe(ctx, binaryPath, preflight, func(spec *DelaySpec) error { return writeDelayConfig(*spec, node) })
}

func (m *Manager) probePath(ctx context.Context, binary, scope string, p routing.Policy, target string) error {
	if routing.NodeID(target) != "" {
		node, err := m.requireNode(ctx, target)
		if err != nil {
			return err
		}
		_, err = m.probeNode(ctx, binary, node, true)
		return err
	}
	var b outbounds
	names, err := b.add(ctx, m, scope, p, []string{target})
	if err != nil {
		return err
	}
	_, err = m.runProbe(ctx, binary, true, func(spec *DelaySpec) error {
		spec.ProxyName = names[target]
		for _, group := range b.observations {
			if group.mode != "select" {
				for name := range group.members {
					spec.HealthMembers = append(spec.HealthMembers, name)
				}
			}
		}
		data, err := yaml.Marshal(map[string]any{
			"mode": "rule", "log-level": "silent", "ipv6": false, "allow-lan": false,
			"external-controller": fmt.Sprintf("127.0.0.1:%d", spec.ControlPort), "secret": spec.Secret,
			"proxies": b.proxies, "proxy-groups": b.groups, "rules": []string{"MATCH,REJECT"},
		})
		if err != nil {
			return err
		}
		return os.WriteFile(spec.ConfigPath, data, 0600)
	})
	return err
}

func (m *Manager) runProbe(ctx context.Context, binaryPath string, preflight bool, write func(*DelaySpec) error) (int, error) {
	delayRoot := filepath.Join(m.runtimeDir, "node-delay")
	if err := os.MkdirAll(delayRoot, 0o700); err != nil {
		return 0, fmt.Errorf("%w: create probe directory: %v", subscription.ErrDelayFailed, err)
	}
	dir, err := os.MkdirTemp(delayRoot, "probe-*")
	if err != nil {
		return 0, fmt.Errorf("%w: create probe directory: %v", subscription.ErrDelayFailed, err)
	}
	defer os.RemoveAll(dir)

	port, err := reserveLoopbackPort()
	if err != nil {
		return 0, fmt.Errorf("%w: reserve probe controller port: %v", subscription.ErrDelayFailed, err)
	}
	secret, err := newDelaySecret()
	if err != nil {
		return 0, fmt.Errorf("%w: generate probe secret: %v", subscription.ErrDelayFailed, err)
	}
	spec := DelaySpec{
		BinaryPath:  binaryPath,
		RuntimeDir:  dir,
		ConfigPath:  filepath.Join(dir, "config.yaml"),
		LogPath:     filepath.Join(dir, "probe.log"),
		ControlPort: port,
		Secret:      secret,
		ProxyName:   "tf-probe-proxy",
		ProxyGroup:  "TF-Probe",
		Preflight:   preflight,
	}
	if err := write(&spec); err != nil {
		return 0, err
	}
	delay, err := m.delay.ProbeNode(ctx, spec)
	if err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		switch {
		case errors.Is(err, ErrProbeTimeout) || errors.Is(err, context.DeadlineExceeded):
			return 0, fmt.Errorf("%w: %v", subscription.ErrDelayTimeout, err)
		case errors.Is(err, ErrProbeUnavailable):
			return 0, fmt.Errorf("%w: %v", subscription.ErrDelayUnavailable, err)
		default:
			return 0, fmt.Errorf("%w: %v", subscription.ErrDelayFailed, err)
		}
	}
	return delay, nil
}

func reserveLoopbackPort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer listener.Close()
	addr, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		return 0, fmt.Errorf("unexpected listener address %s", listener.Addr())
	}
	return addr.Port, nil
}

func newDelaySecret() (string, error) {
	var raw [24]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

func writeDelayConfig(spec DelaySpec, node subscription.Node) error {
	proxy := make(map[string]any, len(node.Config))
	for key, value := range node.Config {
		proxy[key] = value
	}
	proxy["name"] = spec.ProxyName
	config := map[string]any{
		"mode":                "rule",
		"log-level":           "silent",
		"ipv6":                false,
		"allow-lan":           false,
		"mixed-port":          0,
		"port":                0,
		"socks-port":          0,
		"redir-port":          0,
		"tproxy-port":         0,
		"dns":                 map[string]any{"enable": false},
		"external-controller": fmt.Sprintf("127.0.0.1:%d", spec.ControlPort),
		"secret":              spec.Secret,
		"proxies":             []any{proxy},
		"proxy-groups": []any{
			map[string]any{
				"name":    spec.ProxyGroup,
				"type":    "select",
				"proxies": []any{spec.ProxyName},
			},
		},
		"rules": []any{"MATCH," + spec.ProxyGroup},
	}
	if spec.Exit != nil {
		config["port"] = spec.ExitPort
		config["bind-address"] = "127.0.0.1"
		config["authentication"] = []string{"probe:" + spec.Secret}
	}
	if spec.MixedProxyPort > 0 {
		config["mixed-port"] = spec.MixedProxyPort
		config["bind-address"] = "127.0.0.1"
		config["authentication"] = []string{"probe:" + spec.Secret}
	}
	encoded, err := yaml.Marshal(config)
	if err != nil {
		return fmt.Errorf("%w: encode probe config: %v", subscription.ErrDelayFailed, err)
	}
	if err := os.WriteFile(spec.ConfigPath, encoded, 0o600); err != nil {
		return fmt.Errorf("%w: write probe config: %v", subscription.ErrDelayFailed, err)
	}
	return nil
}
