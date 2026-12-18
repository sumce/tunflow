package iface

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"reflect"
	"slices"
	"strings"

	"github.com/sumce/tunflow/internal/routing"
)

var ErrIsolationChange = errors.New("stop interface before changing engine isolation")
var ErrStalePolicy = errors.New("interface: draft changed")
var ErrInvalidPolicy = errors.New("interface: policy validation failed")

type PolicyDocument struct {
	Published       []PublishedGroup `json:"published,omitempty"`
	Status          []GroupStatus    `json:"groupStatus,omitempty"`
	Version         int64            `json:"version"`  // optimistic concurrency, including draft edits
	Revision        int64            `json:"revision"` // committed policy only
	RunningRevision int64            `json:"runningRevision"`
	Enabled         bool             `json:"enabled"`
	LogicalName     string           `json:"logicalName"`
	Geo             geoSnapshot      `json:"-"`
	Slot            int              `json:"-"`
	Draft           routing.Policy   `json:"draft"`
	Applied         *routing.Policy  `json:"applied"`
	Layout          routing.Layout   `json:"layout"`
	Issues          []routing.Issue  `json:"issues"`
}

type DraftRequest struct {
	Version int64          `json:"version"`
	Draft   routing.Policy `json:"draft"`
	Layout  routing.Layout `json:"layout"`
}

func (m *Manager) createNative(ctx context.Context, req CreateRequest) (Interface, error) {
	name := strings.TrimSpace(req.Name)
	if !routing.ValidName(name) || req.SourceIP != "" || req.Socks5Host != "" || req.Socks5Port != 0 || req.Socks5Username != "" || req.Socks5Password != "" {
		return Interface{}, invalid("invalid native interface")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.shutdown {
		return Interface{}, ErrBackend
	}
	id, err := newInterfaceID()
	if err != nil {
		return Interface{}, err
	}
	now := m.now().UTC()
	item := Interface{ID: id, Name: name, ExitMode: ExitModePolicy, Device: deviceName(id), LogicalName: "tf_" + id[3:11], State: StateStopped, CreatedAt: now, UpdatedAt: now}
	p := PolicyDocument{Version: 1, LogicalName: item.LogicalName, Draft: routing.Policy{Name: name, Rules: []routing.Rule{}, DefaultNodeID: req.NodeID}, Layout: routing.Layout{Nodes: []string{}, Positions: map[string]routing.Point{}}}
	if req.NodeID != "" {
		if _, err = m.requireNode(ctx, req.NodeID); err != nil {
			return Interface{}, err
		}
		p.Layout.Nodes = append(p.Layout.Nodes, req.NodeID)
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return Interface{}, err
	}
	defer tx.Rollback()
	var conflict bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM interfaces WHERE name=? OR device=?)`, name, item.Device).Scan(&conflict); err != nil {
		return Interface{}, err
	}
	if conflict {
		return Interface{}, ErrExists
	}
	rows, err := tx.QueryContext(ctx, `SELECT slot FROM interface_policies`)
	if err != nil {
		return Interface{}, err
	}
	used := map[int]bool{}
	for rows.Next() {
		var slot int
		if err = rows.Scan(&slot); err != nil {
			rows.Close()
			return Interface{}, err
		}
		used[slot] = true
	}
	if err = rows.Err(); err != nil {
		return Interface{}, err
	}
	// Offline draft creation can run without netlink. The Linux backend
	// always repeats the mandatory overlap check before activating a TUN.
	var local []net.Addr
	if _, native := m.backend.(nativePlatform); native {
		local, _ = net.InterfaceAddrs()
	}
	p.Slot, err = chooseSlot(strings.TrimSpace(req.TunIPv4), used, local)
	if err != nil {
		return Interface{}, err
	}
	item.ConfiguredIPv4 = slotAddress(p.Slot)
	if err = insertInterface(ctx, tx, item); err != nil {
		return Interface{}, err
	}
	draft, _ := json.Marshal(p.Draft)
	layout, _ := json.Marshal(p.Layout)
	if _, err = tx.ExecContext(ctx, `INSERT INTO interface_policies(interface_id,slot,logical_name,draft,layout) VALUES (?,?,?,?,?)`, id, p.Slot, p.LogicalName, string(draft), string(layout)); err != nil {
		return Interface{}, err
	}
	if err = replaceReferences(ctx, tx, id, p); err != nil {
		return Interface{}, err
	}
	return item, tx.Commit()
}

func (m *Manager) policyLocked(ctx context.Context, id string) (PolicyDocument, error) {
	var p PolicyDocument
	var applied, draft, layout, state, geo string
	err := m.db.QueryRowContext(ctx, `SELECT slot,logical_name,version,revision,enabled,draft,applied,layout,i.state,p.geo_snapshot FROM interface_policies p JOIN interfaces i ON i.id=p.interface_id WHERE p.interface_id=?`, id).Scan(&p.Slot, &p.LogicalName, &p.Version, &p.Revision, &p.Enabled, &draft, &applied, &layout, &state, &geo)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	if err != nil {
		return p, err
	}
	if json.Unmarshal([]byte(geo), &p.Geo) != nil || json.Unmarshal([]byte(applied), &p.Applied) != nil || json.Unmarshal([]byte(draft), &p.Draft) != nil || json.Unmarshal([]byte(layout), &p.Layout) != nil {
		return p, ErrBackend
	}
	if state == StateRunning && m.engineFor(id).active(id) {
		p.RunningRevision = p.Revision
	}
	return p, nil
}

func (m *Manager) validateLocked(ctx context.Context, id string, draft routing.Policy) (routing.Policy, []routing.Issue, geoSnapshot, error) {
	available := make(map[string]bool)
	types := map[string]string{}
	for _, nodeID := range draft.References() {
		var kind, network string
		err := m.db.QueryRowContext(ctx, `SELECT type, COALESCE(json_extract(config_json,'$.network'),'') FROM nodes WHERE id=?`, nodeID).Scan(&kind, &network)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return draft, nil, nil, err
		}
		available[nodeID] = policyProxy(kind)
		types[nodeID] = kind
		switch strings.ToLower(network) {
		case "quic", "kcp", "udp":
			types[nodeID] = "udp"
		}
	}
	normalized, issues := routing.Normalize(draft, available)
	var duplicate bool
	if err := m.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM interfaces WHERE id<>? AND name=?)`, id, normalized.Name).Scan(&duplicate); err != nil {
		return draft, nil, nil, err
	}
	if duplicate {
		issues = append(issues, routing.Issue{Object: "interface", Code: "duplicate_name"})
	}
	issues = append(issues, normalized.CheckTransports(types)...)
	var geo geoSnapshot
	if routing.Valid(issues) {
		data, problems := m.geoData(ctx, normalized)
		geo = data
		issues = append(issues, problems...)
	}
	return normalized, issues, geo, nil
}

func (m *Manager) Policy(ctx context.Context, id string) (PolicyDocument, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.policyLocked(ctx, id)
	if err != nil {
		return p, err
	}
	_, p.Issues, _, err = m.validateLocked(ctx, id, p.Draft)
	if err == nil {
		p.Published, err = m.publishedGroups(ctx, id)
	}
	if err == nil && p.RunningRevision != 0 && p.Applied != nil {
		p.Status = m.groupStatus(ctx, id, *p.Applied)
	}
	return p, err
}

// Protect the union of the saved draft and committed policy until the
// candidate passes health checks AND the database transaction commits.
// A single manager lock serializes changes to all shared engine listeners.
func replaceReferences(ctx context.Context, tx *sql.Tx, id string, p PolicyDocument) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM policy_nodes WHERE interface_id=?`, id); err != nil {
		return err
	}
	ids := append(slices.Clone(p.Layout.Nodes), p.Draft.References()...)
	if p.Applied != nil {
		ids = append(ids, p.Applied.References()...)
	}
	// Keep valid template references alive without preventing the repair of
	// templates already missing a node from an older installation.
	for _, tpl := range p.Layout.Templates {
		for _, node := range tpl.Policy.References() {
			if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO policy_nodes(interface_id,node_id) SELECT ?,id FROM nodes WHERE id=?", id, node); err != nil {
				return err
			}
		}
	}
	slices.Sort(ids)
	for _, node := range slices.Compact(ids) {
		result, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO policy_nodes(interface_id,node_id) SELECT ?,id FROM nodes WHERE id=?`, id, node)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return invalid("selected node no longer exists")
		}
	}
	return nil
}

func (m *Manager) persistPolicy(ctx context.Context, id string, p PolicyDocument, commit bool) error {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	draft, err := json.Marshal(p.Draft)
	if err != nil {
		return err
	}
	applied, err := json.Marshal(p.Applied)
	if err != nil {
		return err
	}
	layout, err := json.Marshal(p.Layout)
	if err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE interface_policies SET version=version+1,revision=?,draft=?,applied=?,layout=? WHERE interface_id=? AND version=?`, p.Revision, string(draft), string(applied), string(layout), id, p.Version)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return ErrStalePolicy
	}
	if commit {
		geo, err := json.Marshal(p.Geo)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE interface_policies SET geo_snapshot=? WHERE interface_id=?`, string(geo), id); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE interfaces SET name=?,node_id=?,updated_at=? WHERE id=?`, p.Applied.Name, routing.NodeID(p.Applied.DefaultNodeID), m.now().UTC().Format(timestampLayout), id); err != nil {
			return err
		}
	}
	if err = replaceReferences(ctx, tx, id, p); err != nil {
		return err
	}
	return tx.Commit()
}

func (m *Manager) EditPolicy(ctx context.Context, id string, req DraftRequest, validateOnly bool) (PolicyDocument, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.policyLocked(ctx, id)
	if err != nil {
		return p, err
	}
	if req.Version != p.Version {
		return p, ErrStalePolicy
	}
	if req.Draft.Rules == nil || req.Layout.Nodes == nil || req.Layout.Positions == nil || !routing.CheckShape(req.Draft, req.Layout) {
		return p, invalid("invalid canvas objects or references")
	}
	p.Draft, p.Layout = req.Draft, req.Layout
	_, p.Issues, _, err = m.validateLocked(ctx, id, p.Draft)
	if err != nil || validateOnly {
		return p, err
	}
	if err = m.persistPolicy(ctx, id, p, false); err != nil {
		return p, err
	}
	p.Version++
	return p, nil
}

func (m *Manager) ApplyPolicy(ctx context.Context, id string, version int64) (PolicyDocument, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.shutdown {
		return PolicyDocument{}, ErrBackend
	}
	p, err := m.policyLocked(ctx, id)
	if err != nil {
		return p, err
	}
	if p.Version != version {
		return p, ErrStalePolicy
	}
	normalized, issues, geo, err := m.validateLocked(ctx, id, p.Draft)
	if err != nil {
		return p, err
	}
	p.Issues = issues
	if !routing.Valid(issues) {
		return p, ErrInvalidPolicy
	}
	item, err := m.get(ctx, id)
	if err != nil {
		return p, err
	}
	if p.Enabled && (!m.engineFor(id).active(id) || item.State != StateRunning) {
		return p, ErrNativeNotReady
	}
	op, cancel := detachedOperationContext(ctx, switchOperationTimeout)
	defer cancel()
	old := p.Applied
	p.Draft, p.Applied = normalized, &normalized
	geoChanged := !reflect.DeepEqual(p.Geo, geo)
	p.Geo = geo
	changed := geoChanged || !reflect.DeepEqual(old, p.Applied)
	if changed {
		p.Revision++
	}
	commit := func() error { return m.persistPolicy(op, id, p, true) }
	routesChanged := changed && (old == nil || geoChanged || !normalized.SameRoutes(*old))
	if routesChanged && !p.Enabled {
		if err = m.checkStopped(op, listenerFor(item, p)); err != nil {
			return p, err
		}
	}
	if p.Enabled && routesChanged {
		err = m.transitionLocked(op, item, p, true, commit)
	} else {
		err = commit()
	}
	if err != nil {
		return p, err
	}
	p.Version++
	if p.Enabled {
		p.RunningRevision = p.Revision
	}
	return p, nil
}
