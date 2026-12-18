package iface

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/sumce/tunflow/internal/routing"
	"gopkg.in/yaml.v3"
)

var ErrNativeNotReady = errors.New("interface: native listener or netifd unavailable")

type nativeListener struct {
	ID, Device, Logical, Address string
	Policy                       routing.Policy
	Geo                          geoSnapshot
}

// Mihomo installs an oif-only IPv6 rule even with auto-route off. Its
// default table 2022 collides as soon as a second IPv6 TUN starts.
func (l nativeListener) ipv6Table() int {
	slot := addressSlot(l.Address)
	if slot < 0 {
		return 0
	}
	return 930000 + slot
}

func listenerFor(item Interface, p PolicyDocument) nativeListener {
	l := nativeListener{ID: item.ID, Device: item.Device, Logical: p.LogicalName,
		Address: slotAddress(p.Slot)}
	if p.Applied != nil {
		l.Policy = *p.Applied
		l.Geo = p.Geo
	}
	return l
}

type listeners map[string]nativeListener

func (m *Manager) engineFor(id string) *sharedEngine {
	if e := m.dedicated[id]; e != nil {
		return e
	}
	return &m.shared
}

func (m *Manager) engines() []*sharedEngine {
	all := []*sharedEngine{&m.shared}
	for _, id := range slices.Sorted(maps.Keys(m.dedicated)) {
		all = append(all, m.dedicated[id])
	}
	return all
}

type sharedEngine struct {
	key             string
	handle          EngineHandle
	version, secret string
	port            int
	listeners       listeners
}

func (e *sharedEngine) active(id string) bool {
	_, ok := e.listeners[id]
	return ok && engineHandleAlive(e.handle)
}

// Kept separate from the legacy routing backend. Native listeners never
// install ingress classification, fw4 rules or policy routes.
type nativePlatform interface {
	observeNative(context.Context, nativeListener, *Interface)
	checkNative(context.Context, nativeListener, bool) error
	syncNative(context.Context, nativeListener) error
	nativeStatus(context.Context, nativeListener) (bool, bool)
	releaseNative(context.Context, nativeListener) error
	removeNative(context.Context, nativeListener) error
}

// A subscription may contain Mihomo built-ins. They cannot be chosen as
// proxy nodes, even if other metadata looks like a normal library entry.
func policyProxy(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "", "direct", "reject", "reject-drop", "pass", "compatible":
		return false
	}
	return true
}

func (m *Manager) sharedConfig(ctx context.Context, set listeners) ([]byte, error) {
	return m.engineConfig(ctx, &m.shared, set)
}
func (m *Manager) engineConfig(ctx context.Context, e *sharedEngine, set listeners) ([]byte, error) {
	var dns = map[string]any{"enable": false}
	var inbound []map[string]any
	var b outbounds
	providers := map[string]any{}
	sniff, ipv6, quic := false, false, false
	sub := make(map[string][]string)

	for _, id := range slices.Sorted(maps.Keys(set)) {
		l := set[id]
		rule := "tf-rules-" + id
		inbound = append(inbound, map[string]any{
			"name": "tf-in-" + id, "type": "tun", "device": l.Device, "stack": "gvisor",
			"auto-route": false, "auto-detect-interface": false, "auto-redirect": false,
			"inet4-address": []string{l.Address}, "mtu": 1500, "rule": rule,
		})
		if l.Policy.Dedicated && len(set) != 1 {
			return nil, ErrInvalidPolicy
		}
		if len(l.Policy.DNS) > 0 {
			if len(set) != 1 || !l.Policy.Dedicated {
				return nil, ErrInvalidPolicy
			}
			dns = map[string]any{"enable": true, "ipv6": l.Policy.IPv6, "nameserver": l.Policy.DNS, "default-nameserver": l.Policy.DNS, "enhanced-mode": "redir-host"}
			inbound[len(inbound)-1]["dns-hijack"] = []string{"any:53", "tcp://any:53"}
		}
		if l.Policy.IPv6 {
			ipv6 = true
			address := l.ipv6Address()
			if address == "" {
				return nil, ErrInvalidPolicy
			}
			inbound[len(inbound)-1]["iproute2-table-index"] = l.ipv6Table()
			inbound[len(inbound)-1]["inet6-address"] = []string{address}
		}
		if l.Policy.UDP {
			quic = true
		}
		available := map[string]bool{}
		for _, nodeID := range l.Policy.References() {
			available[nodeID] = true
		}
		normalized, issues := routing.Normalize(l.Policy, available)
		if !routing.Valid(issues) {
			return nil, ErrInvalidPolicy
		}
		names, err := b.add(ctx, m, id, normalized, normalized.Targets())
		if err != nil {
			return nil, err
		}
		prefix := "tf-geo-" + id + "-"
		for _, set := range normalized.Sets {
			entries := set.Entries
			behavior := "ipcidr"
			if set.Kind == "domain-set" {
				behavior = "domain"
				entries = slices.Clone(entries)
				for i := range entries {
					entries[i] = "+." + entries[i]
				}
			}
			providers[prefix+set.ID] = map[string]any{"type": "inline", "behavior": behavior, "payload": entries}
		}
		for _, r := range normalized.Rules {
			switch r.Direction {
			case "domain", "suffix", "keyword", "domain-set":
				sniff = true
			case "geoip":
				if len(l.Geo[r.Value]) == 0 {
					return nil, ErrInvalidPolicy
				}
				providers[prefix+r.Value] = map[string]any{"type": "inline", "behavior": "ipcidr", "payload": l.Geo[r.Value]}
			}
		}
		sub[rule] = normalized.Compile(func(target string) string { return names[target] }, prefix)
		if !l.Policy.UDP {
			sub[rule] = append([]string{"NETWORK,UDP,REJECT"}, sub[rule]...)
		}
	}
	cfg := map[string]any{
		"mode": "rule", "ipv6": ipv6, "log-level": "silent", "allow-lan": false,
		"dns": dns, "proxies": b.proxies, "listeners": inbound,
		"proxy-groups": b.groups, "profile": map[string]bool{"store-selected": false},
		"sub-rules": sub, "rules": []string{"MATCH,REJECT"},
		"external-controller": fmt.Sprintf("127.0.0.1:%d", e.port), "secret": e.secret,
	}
	if len(providers) > 0 {
		cfg["rule-providers"] = providers
	}
	if sniff {
		cfg["sniffer"] = map[string]any{"enable": true, "parse-pure-ip": true, "override-destination": false,
			"sniff": map[string]any{
				"HTTP": map[string]any{"ports": []int{80, 8080, 8000, 8888}, "override-destination": false},
				"TLS":  map[string]any{"ports": []int{443, 8443}, "override-destination": false},
			}}
	}
	if sniff && quic {
		cfg["sniffer"].(map[string]any)["sniff"].(map[string]any)["QUIC"] = map[string]any{"ports": []int{443, 8443}, "override-destination": false}
	}
	return yaml.Marshal(cfg)
}

func (m *Manager) prepareShared(ctx context.Context, e *sharedEngine, version string) error {
	if engineHandleAlive(e.handle) {
		return nil
	}
	if version == "" {
		var err error
		version, err = m.preparedCoreLocked(ctx)
		if err != nil {
			return err
		}
		if version == "" {
			return ErrCoreNotReady
		}
	}
	if validateVersion(version) != nil || m.ensureRuntimeLocked(ctx, version) != nil {
		return ErrCoreNotReady
	}
	port, err := reserveLoopbackPort()
	if err != nil {
		return err
	}
	secret, err := newDelaySecret()
	if err != nil {
		return err
	}
	e.port, e.secret, e.version = port, secret, version
	return nil
}

func checkedCandidate(ctx context.Context, data []byte, dir, binary string) (string, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(dir, "candidate-*.yaml")
	if err != nil {
		return "", err
	}
	_, err = file.Write(data)
	if closeErr := file.Close(); err != nil || closeErr != nil {
		os.Remove(file.Name())
		return "", ErrBackend
	}
	if err = exec.CommandContext(ctx, binary, "-t", "-d", dir, "-f", file.Name()).Run(); err != nil {
		os.Remove(file.Name())
		return "", ErrInvalidPolicy
	}
	return file.Name(), nil
}

// A stopped interface can be edited before a core is installed. Always
// compile it, and also run Mihomo's parser when a verified core is available.
func (m *Manager) checkStopped(ctx context.Context, l nativeListener) error {
	data, err := m.sharedConfig(ctx, listeners{l.ID: l})
	if err != nil {
		return err
	}
	version, err := m.preparedCoreLocked(ctx)
	if err != nil || version == "" {
		return err
	}
	path, err := checkedCandidate(ctx, data, m.interfaceRuntimeDir("shared"), m.coreBinaryPath(version))
	if err != nil {
		return err
	}
	return os.Remove(path)
}

// Mihomo may leave an oif rule bound to a TUN name when an IPv6 listener
// is replaced in one reload. Remove only listeners changing address family
// first, so the existing detached-rule checks run before a name is reused.
func beforeFamilyChange(previous, next listeners) listeners {
	var interim listeners
	for id, candidate := range next {
		if prior, ok := previous[id]; ok && prior.Policy.IPv6 != candidate.Policy.IPv6 {
			if interim == nil {
				interim = maps.Clone(next)
			}
			delete(interim, id)
		}
	}
	return interim
}

func (m *Manager) releaseListeners(ctx context.Context, previous, next listeners) error {
	platform, ok := m.backend.(nativePlatform)
	if !ok {
		return nil
	}
	var failures []error
	for id, l := range previous {
		if _, stillPresent := next[id]; !stillPresent && l.Policy.IPv6 {
			if err := platform.releaseNative(ctx, l); err != nil {
				failures = append(failures, err)
			}
		}
	}
	return errors.Join(failures...)
}

// The private file is only needed for static checking and initial process
// startup. Hot reload uses the same bytes over the authenticated loopback API.
func (m *Manager) loadShared(ctx context.Context, e *sharedEngine, set listeners, previous listeners, touched *bool) error {
	if len(set) == 0 {
		if e.handle != nil {
			*touched = true
			if err := m.backend.StopEngine(ctx, e.handle); err != nil {
				return err
			}
			e.handle = nil
		}
		return m.releaseListeners(ctx, previous, set)
	}
	platform, ok := m.backend.(nativePlatform)
	if !ok {
		return ErrNativeNotReady
	}
	data, err := m.engineConfig(ctx, e, set)
	if err != nil {
		return err
	}
	dir, binary := m.interfaceRuntimeDir("shared"+e.key), m.coreBinaryPath(e.version)
	path, err := checkedCandidate(ctx, data, dir, binary)
	if err != nil {
		return err
	}
	defer os.Remove(path)
	for id, l := range set {
		_, known := previous[id]
		if err := platform.checkNative(ctx, l, known && engineHandleAlive(e.handle)); err != nil {
			return ErrNativeNotReady
		}
	}
	if interim := beforeFamilyChange(previous, set); interim != nil && engineHandleAlive(e.handle) {
		if err := m.loadShared(ctx, e, interim, previous, touched); err != nil {
			return err
		}
		for id, l := range set {
			if _, kept := interim[id]; !kept {
				if err := platform.checkNative(ctx, l, false); err != nil {
					return ErrNativeNotReady
				}
			}
		}
		previous = interim
	}
	transport := &http.Transport{Proxy: nil}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	url := fmt.Sprintf("http://127.0.0.1:%d", e.port)
	if !engineHandleAlive(e.handle) {
		first := set[slices.Sorted(maps.Keys(set))[0]]
		spec := EngineSpec{InterfaceID: first.ID, Device: first.Device, CoreVersion: e.version, BinaryPath: binary, RuntimeDir: dir, ConfigPath: path, LogPath: os.DevNull}
		*touched = true
		e.handle, err = m.backend.StartEngine(ctx, spec)
		if err != nil {
			return ErrNativeNotReady
		}
		if err = waitForDelayAPI(ctx, e.handle, client, url, e.secret); err != nil {
			return ErrNativeNotReady
		}
		go m.watchShared(e, e.handle)
	} else {
		body, err := json.Marshal(map[string]string{"payload": string(data)})
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, url+"/configs?force=true", bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+e.secret)
		req.Header.Set("Content-Type", "application/json")
		*touched = true
		res, err := client.Do(req)
		if err != nil {
			return ErrNativeNotReady
		}
		res.Body.Close()
		if res.StatusCode != http.StatusNoContent {
			return ErrNativeNotReady
		}
	}
	for _, l := range set {
		if err = platform.syncNative(ctx, l); err != nil {
			return ErrNativeNotReady
		}
	}
	if !engineHandleAlive(e.handle) {
		return ErrNativeNotReady
	}
	return m.releaseListeners(ctx, previous, set)
}

// Preserve the complete old set until both the live swap and SQLite commit
// succeed. A failed reload may already have changed several listeners.
func (m *Manager) transitionLocked(ctx context.Context, item Interface, p PolicyDocument, on bool, commit func() error) error {
	e := m.engineFor(item.ID)
	if on && p.Applied != nil {
		dedicated := p.Applied.Dedicated
		if (e != &m.shared) != dedicated {
			if e.active(item.ID) {
				return ErrIsolationChange
			}
			if dedicated {
				if m.dedicated == nil {
					m.dedicated = map[string]*sharedEngine{}
				}
				e = &sharedEngine{key: item.ID}
				m.dedicated[item.ID] = e
			} else {
				delete(m.dedicated, item.ID)
				e = &m.shared
			}
		}
	}
	if e != &m.shared {
		defer func() {
			if e.handle == nil && len(e.listeners) == 0 {
				delete(m.dedicated, item.ID)
			}
		}()
	}
	old := e.listeners
	next := maps.Clone(old)
	if next == nil {
		next = make(listeners)
	}
	if on {
		if p.Applied == nil {
			return ErrInvalidPolicy
		}
		if err := m.prepareShared(ctx, e, item.CoreVersion); err != nil {
			return err
		}
		next[item.ID] = listenerFor(item, p)
		if prior, live := old[item.ID]; live {
			// Probe the full changed path while the old listeners still serve.
			for _, target := range p.Applied.ChangedTargets(prior.Policy) {
				probe, cancel := context.WithTimeout(ctx, exitPreflightTimeout)
				err := m.probePath(probe, m.coreBinaryPath(e.version), item.ID, *p.Applied, target)
				cancel()
				if err != nil {
					return ErrExitUnavailable
				}
			}
		}
	} else {
		if _, ok := old[item.ID]; !ok {
			return commit()
		}
		delete(next, item.ID)
	}
	var touched bool
	err := m.loadShared(ctx, e, next, old, &touched)
	if err != nil && !touched {
		return err
	}
	if err == nil {
		err = commit()
	}
	if err == nil {
		e.listeners = next
		return nil
	}
	rollback, cancel := context.WithTimeout(context.Background(), rollbackOperationTimeout)
	defer cancel()
	// A partial reload can leave either set of devices live. Check the
	// ownership of retained listeners and clean up any newly added one.
	possiblyLive := maps.Clone(old)
	if possiblyLive == nil {
		possiblyLive = listeners{}
	}
	maps.Copy(possiblyLive, next)
	if restoreErr := m.loadShared(rollback, e, old, possiblyLive, &touched); restoreErr != nil {
		m.failSharedLocked(e, "rollback failed")
		return ErrRollbackFailed
	}
	if _, wasLive := old[item.ID]; wasLive {
		return ErrApplyFailed
	}
	return err
}

func (m *Manager) failSharedLocked(e *sharedEngine, reason string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if e.handle != nil {
		_ = m.backend.StopEngine(ctx, e.handle)
	}
	_ = m.releaseListeners(ctx, e.listeners, nil)
	for id := range e.listeners {
		_, _ = m.db.ExecContext(ctx, `UPDATE interfaces SET state='error',last_error=? WHERE id=? AND state='running'`, reason, id)
	}
	*e = sharedEngine{key: e.key}

}

func (m *Manager) watchShared(e *sharedEngine, handle EngineHandle) {
	ticker := time.NewTicker(max(5*time.Second, m.policyCheckInterval))
	defer ticker.Stop()
	for {
		select {
		case <-handle.Done():
		case <-ticker.C:
		}
		m.mu.Lock()
		if e.handle != handle || m.shutdown {
			m.mu.Unlock()
			return
		}
		if !engineHandleAlive(handle) {
			m.failSharedLocked(e, "shared engine exited")
			m.mu.Unlock()
			return
		}
		platform := m.backend.(nativePlatform)
		for id, l := range e.listeners {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			tun, logical := platform.nativeStatus(ctx, l)
			ready := tun && logical
			// Never claim an unowned replacement device from the watcher.
			if tun && !logical {
				ready = platform.syncNative(ctx, l) == nil
			}
			cancel()
			persist, done := context.WithTimeout(context.Background(), 3*time.Second)
			if !ready {
				_, _ = m.db.ExecContext(persist, `UPDATE interfaces SET state='error',last_error='native interface unavailable' WHERE id=? AND state<>'error'`, id)
			} else {
				_, _ = m.db.ExecContext(persist, `UPDATE interfaces SET state='running',last_error='' WHERE id=? AND state='error'`, id)
			}
			done()
		}
		m.mu.Unlock()
	}
}

func (m *Manager) setNativeLocked(ctx context.Context, item Interface, on, restart bool) (Interface, error) {
	p, err := m.policyLocked(ctx, item.ID)
	if err != nil {
		return Interface{}, err
	}
	if on && !restart && m.engineFor(item.ID).active(item.ID) && item.State == StateRunning {
		m.describeNative(ctx, &item, p)
		return item, nil
	}
	op, cancel := detachedOperationContext(ctx, runtimeOperationTimeout)
	defer cancel()
	if on && p.Applied == nil {
		return Interface{}, ErrInvalidPolicy
	}
	item.LogicalName, item.Revision = p.LogicalName, p.Revision
	item.UpdatedAt = m.now().UTC()
	item.State, item.LastError = StateStopped, ""
	if p.Applied != nil {
		item.RuleCount = len(p.Applied.Rules)
	}
	commit := func() error {
		if on {
			item.State, item.CoreVersion = StateRunning, m.engineFor(item.ID).version
		}
		tx, err := m.db.BeginTx(op, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err = tx.ExecContext(op, `UPDATE interface_policies SET enabled=? WHERE interface_id=?`, on, item.ID); err != nil {
			return err
		}
		if _, err = tx.ExecContext(op, `UPDATE interfaces SET state=?,last_error='',core_version=?,updated_at=? WHERE id=?`, item.State, item.CoreVersion, item.UpdatedAt.Format(timestampLayout), item.ID); err != nil {
			return err
		}
		return tx.Commit()
	}
	err = m.transitionLocked(op, item, p, on, commit)
	if err != nil && !m.engineFor(item.ID).active(item.ID) {
		failure, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		_, _ = m.db.ExecContext(failure, `UPDATE interfaces SET state='error',last_error='native interface unavailable' WHERE id=?`, item.ID)
	}
	if err == nil {
		m.describeNative(op, &item, p)
	}
	return item, err
}

func (m *Manager) deleteNativeLocked(ctx context.Context, item Interface) error {
	p, err := m.policyLocked(ctx, item.ID)
	if err != nil {
		return err
	}
	if _, err = m.setNativeLocked(ctx, item, false, false); err != nil {
		return err
	}
	op, cancel := detachedOperationContext(ctx, runtimeOperationTimeout)
	defer cancel()
	if platform, ok := m.backend.(nativePlatform); ok {
		if err = platform.removeNative(op, listenerFor(item, p)); err != nil {
			return ErrNativeNotReady
		}
	}
	tx, err := m.db.BeginTx(op, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, stmt := range []string{`DELETE FROM policy_nodes WHERE interface_id=?`, `DELETE FROM interface_policies WHERE interface_id=?`, `DELETE FROM interfaces WHERE id=?`} {
		if _, err = tx.ExecContext(op, stmt, item.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (m *Manager) nativeDiagnosticsLocked(ctx context.Context, item Interface) (Diagnostics, error) {
	p, err := m.policyLocked(ctx, item.ID)
	if err != nil {
		return Diagnostics{}, err
	}
	d := Diagnostics{InterfaceID: item.ID, State: item.State, Overall: DiagnosticOverallHealthy, CheckedAt: m.now().UTC()}
	live := m.engineFor(item.ID).active(item.ID)
	var tun, logical bool
	if platform, ok := m.backend.(nativePlatform); ok {
		tun, logical = platform.nativeStatus(ctx, listenerFor(item, p))
	}
	for _, check := range []struct {
		id string
		ok bool
	}{{"engine", live}, {"tun", tun}, {"netifd", logical}} {
		status := DiagnosticOK
		if item.State == StateStopped {
			status = DiagnosticSkipped
			d.Overall = DiagnosticOverallStopped
		} else if !check.ok {
			status = DiagnosticFailed
			d.Overall = DiagnosticOverallFailed
		}
		d.Checks = append(d.Checks, DiagnosticCheck{ID: check.id, Status: status})
	}
	d.Checks = append(d.Checks, DiagnosticCheck{ID: "ingress", Status: DiagnosticSkipped, Message: "External routing and original source IP must be verified in OpenWrt"})
	return d, nil
}

func waitForDelayAPI(ctx context.Context, handle EngineHandle, client *http.Client, baseURL, secret string) error {
	readyCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		request, err := http.NewRequestWithContext(readyCtx, http.MethodGet, baseURL+"/version", nil)
		if err != nil {
			return fmt.Errorf("build probe readiness request")
		}
		request.Header.Set("Authorization", "Bearer "+secret)
		response, err := client.Do(request)
		if err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
			_ = response.Body.Close()
			if response.StatusCode == http.StatusOK {
				return nil
			}
		}
		select {
		case <-readyCtx.Done():
			return fmt.Errorf("probe engine did not become ready")
		case <-handle.Done():
			return fmt.Errorf("probe engine exited before becoming ready")
		case <-ticker.C:
		}
	}
}
