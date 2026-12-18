package iface

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/sumce/tunflow/internal/subscription"
)

const (
	diagnosticTCPTimeout  = 3 * time.Second
	diagnosticProbeWindow = 35 * time.Second
)

var diagnosticCheckIDs = []string{
	"engine", "tun", "policyRule", "policyRoute", "nftables", "firewall4",
	"nodeConnectivity", "proxyEgress",
}

var udpOnlyExitTypes = map[string]bool{
	"hysteria":  true,
	"hysteria2": true,
	"tuic":      true,
	"wireguard": true,
}

// probeExitTCP is replaced by deterministic tests.
var probeExitTCP = probeTCP

// Diagnose inspects each layer of the live interface independently. A running
// engine, TUN device and policy rules are necessary but not sufficient: only
// an actual HTTP request through the selected exit marks proxy egress as ok.
// The probe still cannot prove that a specific LAN client traversed the TUN;
// that final acceptance step belongs to a test device.
func (m *Manager) Diagnose(ctx context.Context, id string) (Diagnostics, error) {
	m.mu.Lock()
	item, err := m.get(ctx, id)
	if err != nil {
		m.mu.Unlock()
		if errors.Is(err, sql.ErrNoRows) {
			return Diagnostics{}, ErrNotFound
		}
		return Diagnostics{}, err
	}
	if item.ExitMode == ExitModePolicy {
		defer m.mu.Unlock()
		return m.nativeDiagnosticsLocked(ctx, item)
	}
	inst := m.runtime[id]
	var (
		handle      EngineHandle
		spec        EngineSpec
		hasRuntime  = inst != nil
		engineAlive bool
	)
	if inst != nil {
		handle = inst.handle
		spec = inst.spec
		engineAlive = !inst.stopping && engineHandleAlive(handle)
	} else {
		spec = m.specForRecord(item)
	}
	m.mu.Unlock()

	diag := Diagnostics{
		InterfaceID: id,
		State:       item.State,
		CheckedAt:   m.now().UTC(),
	}
	add := func(id, status, message string) {
		diag.Checks = append(diag.Checks, DiagnosticCheck{ID: id, Status: status, Message: message})
	}

	if item.State == StateStopped && !hasRuntime {
		diag.Overall = DiagnosticOverallStopped
		for _, checkID := range diagnosticCheckIDs {
			add(checkID, DiagnosticSkipped, "interface is not running")
		}
		return diag, nil
	}

	baseFailed := false
	if !hasRuntime {
		baseFailed = true
		add("engine", DiagnosticFailed, "engine process is not running")
	} else if !engineAlive {
		baseFailed = true
		add("engine", DiagnosticFailed, "engine process has exited")
	} else {
		add("engine", DiagnosticOK, "")
	}

	for _, check := range m.backend.DiagnosePolicy(ctx, spec) {
		diag.Checks = append(diag.Checks, check)
		if check.Status == DiagnosticFailed {
			baseFailed = true
		}
	}

	exitFailed, err := m.diagnoseExit(ctx, item, &diag)
	if err != nil {
		return Diagnostics{}, err
	}

	switch {
	case baseFailed:
		diag.Overall = DiagnosticOverallFailed
	case exitFailed:
		diag.Overall = DiagnosticOverallDegraded
	default:
		diag.Overall = DiagnosticOverallHealthy
	}
	return diag, nil
}

func (m *Manager) diagnoseExit(ctx context.Context, item Interface, diag *Diagnostics) (bool, error) {
	node, err := m.exitProbeNode(ctx, item)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		diag.Checks = append(diag.Checks,
			DiagnosticCheck{ID: "nodeConnectivity", Status: DiagnosticFailed, Message: "selected exit is unavailable"},
			DiagnosticCheck{ID: "proxyEgress", Status: DiagnosticFailed, Message: "selected exit is unavailable"},
		)
		return true, nil
	}

	exitFailed := false
	if udpOnlyExitTypes[strings.ToLower(node.Type)] {
		diag.Checks = append(diag.Checks, DiagnosticCheck{
			ID: "nodeConnectivity", Status: DiagnosticSkipped,
			Message: "UDP-based exit; reachability is verified by the proxy egress check",
		})
	} else {
		probeCtx, cancel := context.WithTimeout(ctx, diagnosticTCPTimeout)
		tcpErr := probeExitTCP(probeCtx, node.Server, node.Port)
		cancel()
		if tcpErr != nil {
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			exitFailed = true
			diag.Checks = append(diag.Checks, DiagnosticCheck{
				ID: "nodeConnectivity", Status: DiagnosticFailed,
				Message: tcpProbeMessage(node.Server, node.Port, tcpErr),
			})
		} else {
			diag.Checks = append(diag.Checks, DiagnosticCheck{ID: "nodeConnectivity", Status: DiagnosticOK})
		}
	}

	probeCtx, cancel := context.WithTimeout(ctx, diagnosticProbeWindow)
	delay, egressErr := m.TestNodeDelay(probeCtx, node)
	cancel()
	if egressErr != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		exitFailed = true
		diag.Checks = append(diag.Checks, DiagnosticCheck{
			ID: "proxyEgress", Status: DiagnosticFailed, Message: egressProbeMessage(egressErr),
		})
	} else {
		latency := delay
		diag.Checks = append(diag.Checks, DiagnosticCheck{
			ID: "proxyEgress", Status: DiagnosticOK, LatencyMs: &latency,
		})
	}
	return exitFailed, nil
}

func (m *Manager) exitProbeNode(ctx context.Context, item Interface) (subscription.Node, error) {
	switch item.ExitMode {
	case ExitModeNode:
		node, err := m.requireNode(ctx, item.NodeID)
		if err != nil {
			return subscription.Node{}, err
		}
		return node, nil
	case ExitModeSocks5:
		config := map[string]any{
			"name":   "tf-diagnostic-exit",
			"type":   "socks5",
			"server": item.Socks5Host,
			"port":   item.Socks5Port,
			"udp":    false,
		}
		if item.Socks5Username != "" {
			config["username"] = item.Socks5Username
			config["password"] = item.Socks5Password
		}
		return subscription.Node{
			Name: "diagnostic", Type: "socks5",
			Server: item.Socks5Host, Port: item.Socks5Port,
			Config: config,
		}, nil
	default:
		return subscription.Node{}, fmt.Errorf("unsupported exit mode")
	}
}

func probeTCP(ctx context.Context, host string, port int) error {
	dialer := net.Dialer{Timeout: diagnosticTCPTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return err
	}
	_ = conn.Close()
	return nil
}

func tcpProbeMessage(host string, port int, err error) string {
	var netErr net.Error
	reason := "connection failed"
	switch {
	case errors.As(err, &netErr) && netErr.Timeout():
		reason = "connection timed out"
	default:
		text := strings.ToLower(err.Error())
		switch {
		case strings.Contains(text, "refused"):
			reason = "connection refused"
		case strings.Contains(text, "no such host"), strings.Contains(text, "name or service not known"):
			reason = "server name could not be resolved"
		case strings.Contains(text, "network is unreachable"):
			reason = "network is unreachable"
		}
	}
	return fmt.Sprintf("connection to %s:%d: %s", host, port, reason)
}

func egressProbeMessage(err error) string {
	switch {
	case errors.Is(err, subscription.ErrCoreNotPrepared):
		return "Mihomo core is not prepared"
	case errors.Is(err, subscription.ErrDelayTimeout):
		return "exit timed out while requesting the egress target"
	case errors.Is(err, subscription.ErrDelayUnavailable):
		return "exit could not complete a request to the egress target"
	case errors.Is(err, context.DeadlineExceeded):
		return "egress check timed out"
	default:
		return "exit egress check failed"
	}
}
