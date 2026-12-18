package subscription

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const delayTestTimeout = 25 * time.Second

// ListNodes returns all stored nodes. Protocol credentials are not loaded for
// listings; GetNode loads them for runtime and delay testing.
func (m *Manager) ListNodes(ctx context.Context) ([]Node, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT n.id, n.name, n.type, n.server, n.port, n.created_at, n.updated_at
		FROM nodes n
		WHERE EXISTS (SELECT 1 FROM node_sources ns WHERE ns.node_id = n.id)
		   OR EXISTS (
			SELECT 1 FROM interfaces i
			WHERE i.exit_mode = 'node' AND i.node_id = n.id
		   )
		   OR EXISTS (SELECT 1 FROM policy_nodes p WHERE p.node_id = n.id)
		ORDER BY n.name COLLATE NOCASE ASC, n.id ASC`)
	if err != nil {
		return nil, fmt.Errorf("subscription: list nodes: %w", err)
	}
	defer rows.Close()
	var result []Node
	for rows.Next() {
		item, err := scanNode(rows, false)
		if err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("subscription: list nodes: %w", err)
	}
	if err := m.attachSources(ctx, result); err != nil {
		return nil, err
	}
	return result, nil
}

// GetNode returns one node including its private runtime configuration. It is
// also the NodeProvider used by the interface manager.
func (m *Manager) GetNode(ctx context.Context, id string) (Node, bool, error) {
	row := m.db.QueryRowContext(ctx, `SELECT id, name, type, server, port, config_json, created_at, updated_at
		FROM nodes WHERE id = ?`, id)
	item, err := scanNode(row, true)
	if errors.Is(err, sql.ErrNoRows) {
		return Node{}, false, nil
	}
	if err != nil {
		return Node{}, false, err
	}
	nodes := []Node{item}
	if err := m.attachSources(ctx, nodes); err != nil {
		return Node{}, false, err
	}
	return nodes[0], true, nil
}

func scanNode(scanner interface{ Scan(...any) error }, withConfig bool) (Node, error) {
	var (
		item                 Node
		configJSON           string
		createdAt, updatedAt string
	)
	var err error
	if withConfig {
		err = scanner.Scan(&item.ID, &item.Name, &item.Type, &item.Server, &item.Port,
			&configJSON, &createdAt, &updatedAt)
	} else {
		err = scanner.Scan(&item.ID, &item.Name, &item.Type, &item.Server, &item.Port,
			&createdAt, &updatedAt)
	}
	if err != nil {
		return Node{}, err
	}
	if withConfig {
		item.Config, err = decodeNodeConfig(configJSON)
		if err != nil {
			return Node{}, fmt.Errorf("subscription: decode node config: %w", err)
		}
	}
	if item.CreatedAt, err = time.Parse(timestampLayout, createdAt); err != nil {
		return Node{}, fmt.Errorf("subscription: parse node created_at: %w", err)
	}
	if item.UpdatedAt, err = time.Parse(timestampLayout, updatedAt); err != nil {
		return Node{}, fmt.Errorf("subscription: parse node updated_at: %w", err)
	}
	return item, nil
}

func (m *Manager) attachSources(ctx context.Context, nodes []Node) error {
	if len(nodes) == 0 {
		return nil
	}
	index := make(map[string]int, len(nodes))
	for i := range nodes {
		nodes[i].Sources = nil
		nodes[i].Manual = false
		nodes[i].Detached = false
		index[nodes[i].ID] = i
	}
	rows, err := m.db.QueryContext(ctx, `SELECT ns.node_id, ns.kind,
		COALESCE(ns.subscription_id, ''), COALESCE(s.name, ''), ns.origin_name
		FROM node_sources ns
		LEFT JOIN subscriptions s ON s.id = ns.subscription_id
		ORDER BY ns.node_id, ns.kind, ns.id`)
	if err != nil {
		return fmt.Errorf("subscription: list node sources: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var nodeID string
		var source NodeSource
		if err := rows.Scan(&nodeID, &source.Kind, &source.SubscriptionID,
			&source.SubscriptionName, &source.OriginName); err != nil {
			return err
		}
		i, ok := index[nodeID]
		if !ok {
			continue
		}
		nodes[i].Sources = append(nodes[i].Sources, source)
		if source.Kind == SourceManual {
			nodes[i].Manual = true
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("subscription: list node sources: %w", err)
	}
	for i := range nodes {
		nodes[i].Detached = len(nodes[i].Sources) == 0
	}
	return nil
}

// AddNode creates a manual node or adds a manual source to an existing
// deduplicated node with the same protocol configuration.
func (m *Manager) AddNode(ctx context.Context, req CreateNodeRequest) (Node, bool, error) {
	name, err := validateNodeName(req.Name)
	if err != nil {
		return Node{}, false, err
	}
	nodeType, err := validateNodeType(req.Type)
	if err != nil {
		return Node{}, false, err
	}
	server, err := validateNodeServer(req.Server)
	if err != nil {
		return Node{}, false, err
	}
	if err := validatePort(req.Port); err != nil {
		return Node{}, false, err
	}
	config, err := buildProxyConfig(name, nodeType, server, req.Port, req.Config)
	if err != nil {
		return Node{}, false, err
	}
	fingerprint, err := fingerprintNode(config)
	if err != nil {
		return Node{}, false, err
	}
	configJSON, err := encodeNodeConfig(config)
	if err != nil {
		return Node{}, false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return Node{}, false, fmt.Errorf("subscription: begin node insert: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	now := m.now().UTC()
	var nodeID string
	err = tx.QueryRowContext(ctx, `SELECT id FROM nodes WHERE fingerprint = ?`, fingerprint).Scan(&nodeID)
	created := false
	switch {
	case errors.Is(err, sql.ErrNoRows):
		nodeID, err = newID("nd_")
		if err != nil {
			return Node{}, false, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO nodes
			(id, fingerprint, name, type, server, port, config_json, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			nodeID, fingerprint, name, nodeType, server, req.Port, configJSON,
			now.Format(timestampLayout), now.Format(timestampLayout)); err != nil {
			return Node{}, false, fmt.Errorf("subscription: insert node: %w", err)
		}
		created = true
	case err != nil:
		return Node{}, false, fmt.Errorf("subscription: find node: %w", err)
	}
	key := sourceKey(SourceManual, "", name)
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO node_sources
		(node_id, subscription_id, kind, origin_name, source_key, created_at)
		VALUES (?, NULL, ?, ?, ?, ?)`,
		nodeID, SourceManual, name, key, now.Format(timestampLayout)); err != nil {
		return Node{}, false, fmt.Errorf("subscription: insert manual source: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Node{}, false, fmt.Errorf("subscription: commit node insert: %w", err)
	}
	node, ok, err := m.GetNode(ctx, nodeID)
	if err != nil {
		return Node{}, false, err
	}
	if !ok {
		return Node{}, false, ErrNodeNotFound
	}
	return node, created, nil
}

// DeleteNode removes a purely manual node only. Subscription-managed nodes are
// owned by their subscription refresh and cannot be deleted through this path.
func (m *Manager) DeleteNode(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	node, ok, err := m.GetNode(ctx, id)
	if err != nil {
		return err
	}
	if !ok {
		return ErrNodeNotFound
	}
	manualSource := false
	for _, source := range node.Sources {
		if source.Kind != SourceManual {
			return ErrNodeManaged
		}
		manualSource = true
	}
	if !manualSource {
		return ErrNodeManaged
	}
	referenced, err := m.nodeReferenced(ctx, id)
	if err != nil {
		return err
	}
	if referenced {
		return ErrNodeInUse
	}
	if _, err := m.db.ExecContext(ctx, `DELETE FROM nodes WHERE id = ?`, id); err != nil {
		return fmt.Errorf("subscription: delete node: %w", err)
	}
	return nil
}

func (m *Manager) nodeReferenced(ctx context.Context, id string) (bool, error) {
	var exists int
	if err := m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM interfaces
		WHERE exit_mode = 'node' AND node_id = ?`, id).Scan(&exists); err != nil {
		return false, fmt.Errorf("subscription: check node reference: %w", err)
	}
	if exists > 0 {
		return true, nil
	}
	if err := m.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM node_guards WHERE node_id = ?1)
		OR EXISTS(SELECT 1 FROM policy_nodes WHERE node_id = ?1)`, id).Scan(&exists); err != nil {
		return false, fmt.Errorf("subscription: check node guard: %w", err)
	}
	return exists > 0, nil
}

// TestNodeDelay delegates a real proxy delay probe to the runtime owner. The
// result is deliberately not persisted: it is a point-in-time observation.
func (m *Manager) TestNodeDelay(ctx context.Context, id string) (DelayResult, error) {
	node, ok, err := m.GetNode(ctx, id)
	if err != nil {
		return DelayResult{}, err
	}
	if !ok {
		return DelayResult{}, ErrNodeNotFound
	}
	m.mu.Lock()
	tester := m.delayTester
	m.mu.Unlock()
	if tester == nil {
		return DelayResult{}, &safeError{kind: ErrDelayFailed, message: "node delay test failed"}
	}
	probeCtx, cancel := context.WithTimeout(ctx, delayTestTimeout)
	defer cancel()
	delay, err := tester.TestNodeDelay(probeCtx, node)
	if err != nil {
		switch {
		case errors.Is(err, ErrCoreNotPrepared):
			return DelayResult{}, err
		case errors.Is(err, ErrDelayTimeout):
			return DelayResult{}, &safeError{kind: ErrDelayTimeout, message: "node delay test timed out"}
		case errors.Is(err, context.DeadlineExceeded):
			return DelayResult{}, &safeError{kind: ErrDelayTimeout, message: "node delay test timed out"}
		case errors.Is(err, ErrDelayUnavailable):
			return DelayResult{}, &safeError{kind: ErrDelayUnavailable, message: "node proxy is unavailable"}
		}
		return DelayResult{}, &safeError{kind: ErrDelayFailed, message: "node delay test failed"}
	}
	return DelayResult{NodeID: node.ID, DelayMs: delay, TestedAt: m.now().UTC()}, nil
}
