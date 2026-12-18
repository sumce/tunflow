package iface

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
	"unicode"
)

// Exit is derived exclusively from a successful HTTPS response via the
// chosen adapter. No direct IP discovery or system proxy is used.
type Exit struct {
	IP      string `json:"ip"`
	Country string `json:"country"`
	Region  string `json:"region"`
	Elapsed int    `json:"elapsedMs"`
}

func (m *Manager) ProbeExit(ctx context.Context, id string) (Exit, error) {
	if !m.exitProbe.TryLock() {
		return Exit{}, ErrProbeUnavailable
	}
	defer m.exitProbe.Unlock()
	ctx, done := context.WithTimeout(ctx, 25*time.Second)
	defer done()
	node, err := m.requireNode(ctx, id)
	if err != nil {
		return Exit{}, err
	}
	if !policyProxy(node.Type) || node.Config == nil || node.Config["dialer-proxy"] != nil {
		return Exit{}, ErrProbeUnavailable
	}
	m.mu.Lock()
	if m.shutdown {
		m.mu.Unlock()
		return Exit{}, ErrBackend
	}
	version, err := m.preparedCoreLocked(ctx)
	m.mu.Unlock()
	if err != nil || version == "" {
		return Exit{}, ErrCoreNotReady
	}
	var result Exit
	_, err = m.runProbe(ctx, m.coreBinaryPath(version), false, func(spec *DelaySpec) error {
		p, err := reserveLoopbackPort()
		if err != nil || p == spec.ControlPort {
			return ErrProbeUnavailable
		}
		spec.Exit = &result
		spec.ExitPort = p
		return writeDelayConfig(*spec, node)
	})
	if err != nil || result.IP == "" {
		return Exit{}, ErrProbeUnavailable
	}
	return result, nil
}

func resolveExit(ctx context.Context, spec DelaySpec) (int, error) {
	proxy := &url.URL{Scheme: "http", Host: fmt.Sprintf("127.0.0.1:%d", spec.ExitPort), User: url.UserPassword("probe", spec.Secret)}
	t := &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true, MaxResponseHeaderBytes: 16 << 10}
	defer t.CloseIdleConnections()
	client := http.Client{Transport: t, Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://ipwho.is/", nil)
	if err != nil {
		return 0, ErrProbeUnavailable
	}
	start := time.Now()
	res, err := client.Do(req)
	if err != nil {
		return 0, ErrProbeUnavailable
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return 0, ErrProbeUnavailable
	}
	result, err := parseExit(res.Body)
	if err != nil {
		return 0, err
	}
	result.Elapsed = int(time.Since(start).Milliseconds())
	*spec.Exit = result
	return result.Elapsed, nil
}
func parseExit(r io.Reader) (Exit, error) {
	var v struct {
		IP, Country, Region string
		Success             bool
	}
	data, err := io.ReadAll(io.LimitReader(r, 16385))
	if err != nil || len(data) > 16384 || json.Unmarshal(data, &v) != nil || !v.Success {
		return Exit{}, ErrProbeUnavailable
	}
	addr, err := netip.ParseAddr(v.IP)
	if err != nil || addr.Zone() != "" || !addr.IsGlobalUnicast() || addr.IsPrivate() || strings.TrimSpace(v.Country) == "" {
		return Exit{}, ErrProbeUnavailable
	}
	for _, s := range []string{v.Country, v.Region} {
		if len(s) > 180 || strings.IndexFunc(s, unicode.IsControl) >= 0 {
			return Exit{}, ErrProbeUnavailable
		}
	}
	return Exit{IP: addr.Unmap().String(), Country: v.Country, Region: v.Region}, nil
}
