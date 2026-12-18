package iface

import (
	"context"
	"fmt"
	"time"
)

// detachedOperationContext bounds runtime mutations while removing their
// dependence on the original HTTP request. Once an operation has started
// changing the engine or network state it must run to a consistent end.
func detachedOperationContext(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithTimeout(context.WithoutCancel(ctx), timeout)
}

func guardNodeIDs(items ...Interface) []string {
	seen := make(map[string]bool)
	result := make([]string, 0, len(items))
	for _, item := range items {
		if item.ExitMode != ExitModeNode || item.NodeID == "" || seen[item.NodeID] {
			continue
		}
		seen[item.NodeID] = true
		result = append(result, item.NodeID)
	}
	return result
}

// acquireNodeGuardsLocked protects the old and candidate nodes before a
// running switch starts. The check and insert run in one immediate SQLite
// transaction, so a subscription refresh cannot remove the node between
// validation and protection. The old interface row already references its
// node; the guard is still useful because the switch will eventually log a new
// row and because both nodes must survive the whole operation.
func (m *Manager) acquireNodeGuardsLocked(ctx context.Context, owner string, nodeIDs []string) error {
	if len(nodeIDs) == 0 {
		return nil
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("interface: begin node guard transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	now := m.now().UTC().Format(timestampLayout)
	for _, nodeID := range nodeIDs {
		result, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO node_guards
			(node_id, owner_interface_id, created_at)
			SELECT id, ?, ? FROM nodes WHERE id = ?`, owner, now, nodeID)
		if err != nil {
			return fmt.Errorf("interface: guard node: %w", err)
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return fmt.Errorf("interface: inspect node guard result: %w", err)
		}
		if affected > 0 {
			continue
		}
		var exists int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM nodes WHERE id = ?`, nodeID).Scan(&exists); err != nil {
			return fmt.Errorf("interface: check selected node: %w", err)
		}
		if exists == 0 {
			return invalid("selected node does not exist")
		}
		// The node exists and this owner already held the guard. INSERT OR
		// IGNORE made that idempotent.
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("interface: commit node guards: %w", err)
	}
	return nil
}

// releaseNodeGuards removes operation protection and deletes nodes that became
// orphaned (for example an old node whose subscription refresh removed its
// source while it was protected). It uses its own timeout so a cancelled
// request cannot leave a guard behind.
func (m *Manager) releaseNodeGuards(owner string, nodeIDs []string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := m.db.ExecContext(ctx, `DELETE FROM node_guards WHERE owner_interface_id = ?`, owner); err != nil {
		m.logger.Error("interface failed to release node guards", "interface_id", owner, "error", err)
		return
	}
	for _, nodeID := range nodeIDs {
		if _, err := m.db.ExecContext(ctx, `DELETE FROM nodes
			WHERE id = ?
			  AND NOT EXISTS (SELECT 1 FROM node_sources ns WHERE ns.node_id = nodes.id)
			  AND NOT EXISTS (SELECT 1 FROM interfaces i WHERE i.exit_mode = 'node' AND i.node_id = nodes.id)
			  AND NOT EXISTS (SELECT 1 FROM policy_nodes p WHERE p.node_id = nodes.id)
		  AND NOT EXISTS (SELECT 1 FROM node_guards g WHERE g.node_id = nodes.id)`, nodeID); err != nil {
			m.logger.Warn("interface failed to clean an orphan node", "interface_id", owner, "error", err)
		}
	}
}
