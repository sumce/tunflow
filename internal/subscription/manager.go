package subscription

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

const timestampLayout = time.RFC3339

// Options configures the subscription manager. HTTPClient is primarily for
// tests; production uses a timeout-bound client that follows only HTTPS
// redirects.
type Options struct {
	DB         *sql.DB
	HTTPClient *http.Client
	Now        func() time.Time
}

// Manager owns subscription persistence, refresh transactions and node
// deduplication. Mutations are serialized because a refresh replaces the
// source rows for one subscription in a single transaction.
type Manager struct {
	db     *sql.DB
	client *http.Client
	now    func() time.Time

	mu          sync.Mutex
	delayTester DelayTester
}

func NewManager(opts Options) (*Manager, error) {
	if opts.DB == nil {
		return nil, errors.New("subscription: database is required")
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &Manager{
		db:     opts.DB,
		client: ensureHTTPClient(opts.HTTPClient),
		now:    now,
	}, nil
}

// SetDelayTester attaches the runtime-owned Mihomo probe. It is called once
// during controller wiring, after the interface manager exists.
func (m *Manager) SetDelayTester(tester DelayTester) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.delayTester = tester
}

func (m *Manager) List(ctx context.Context) ([]Subscription, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT id, name, kind, url, content, status, last_error,
		last_attempt_at, last_success_at, skipped_count,
		(SELECT COUNT(DISTINCT ns.node_id) FROM node_sources ns WHERE ns.subscription_id = subscriptions.id),
		created_at, updated_at
		FROM subscriptions ORDER BY created_at ASC, id ASC`)
	if err != nil {
		return nil, fmt.Errorf("subscription: list: %w", err)
	}
	defer rows.Close()
	var result []Subscription
	for rows.Next() {
		item, err := scanSubscription(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("subscription: list: %w", err)
	}
	return result, nil
}

func (m *Manager) Get(ctx context.Context, id string) (Subscription, bool, error) {
	item, err := m.get(ctx, m.db, id)
	if errors.Is(err, sql.ErrNoRows) {
		return Subscription{}, false, nil
	}
	if err != nil {
		return Subscription{}, false, err
	}
	return item, true, nil
}

type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (m *Manager) get(ctx context.Context, q queryer, id string) (Subscription, error) {
	row := q.QueryRowContext(ctx, `SELECT id, name, kind, url, content, status, last_error,
		last_attempt_at, last_success_at, skipped_count,
		(SELECT COUNT(DISTINCT ns.node_id) FROM node_sources ns WHERE ns.subscription_id = subscriptions.id),
		created_at, updated_at
		FROM subscriptions WHERE id = ?`, id)
	return scanSubscription(row)
}

func scanSubscription(scanner interface{ Scan(...any) error }) (Subscription, error) {
	var (
		item                 Subscription
		createdAt, updatedAt string
	)
	if err := scanner.Scan(&item.ID, &item.Name, &item.Kind, &item.rawURL, &item.content,
		&item.Status, &item.LastError, &item.LastAttemptAt, &item.LastSuccessAt,
		&item.SkippedCount, &item.NodeCount, &createdAt, &updatedAt); err != nil {
		return Subscription{}, err
	}
	item.SourceHost = subscriptionSourceHost(item.rawURL)
	var err error
	if item.CreatedAt, err = time.Parse(timestampLayout, createdAt); err != nil {
		return Subscription{}, fmt.Errorf("subscription: parse created_at: %w", err)
	}
	if item.UpdatedAt, err = time.Parse(timestampLayout, updatedAt); err != nil {
		return Subscription{}, fmt.Errorf("subscription: parse updated_at: %w", err)
	}
	return item, nil
}

func normalizeSubscriptionSource(name, kind, rawURL, content string) (string, string, string, string, error) {
	name, err := validateSubscriptionName(name)
	if err != nil {
		return "", "", "", "", err
	}
	kind = strings.ToLower(strings.TrimSpace(kind))
	if kind == "" {
		switch {
		case strings.TrimSpace(rawURL) != "":
			kind = KindURL
		case strings.TrimSpace(content) != "":
			kind = KindYAML
		}
	}
	switch kind {
	case KindURL:
		rawURL, err = validateSubscriptionURL(rawURL)
		if err != nil {
			return "", "", "", "", err
		}
		if strings.TrimSpace(content) != "" {
			return "", "", "", "", invalid("URL subscriptions must not include YAML content")
		}
		return name, kind, rawURL, "", nil
	case KindYAML:
		content, err = validateSubscriptionYAML(content)
		if err != nil {
			return "", "", "", "", err
		}
		if strings.TrimSpace(rawURL) != "" {
			return "", "", "", "", invalid("local YAML subscriptions must not include a URL")
		}
		return name, kind, "", content, nil
	default:
		return "", "", "", "", invalid("subscription kind must be url or yaml")
	}
}

// Create persists a subscription and attempts its initial import. A failed
// initial fetch/parse is recorded in the subscription and returned as an error
// state, but the source row itself remains available for later refresh.
func (m *Manager) Create(ctx context.Context, req CreateSubscriptionRequest) (Subscription, error) {
	name, kind, rawURL, content, err := normalizeSubscriptionSource(req.Name, req.Kind, req.URL, req.Content)
	if err != nil {
		return Subscription{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	id, err := newID("sub_")
	if err != nil {
		return Subscription{}, err
	}
	now := m.now().UTC()
	if _, err := m.db.ExecContext(ctx, `INSERT INTO subscriptions
		(id, name, kind, url, content, status, last_error, last_attempt_at, last_success_at, skipped_count, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, name, kind, rawURL, content, StatusNever, "", "", "", 0,
		now.Format(timestampLayout), now.Format(timestampLayout)); err != nil {
		return Subscription{}, fmt.Errorf("subscription: insert: %w", err)
	}
	refreshed, refreshErr := m.refreshLocked(ctx, id)
	if refreshErr != nil && !errors.Is(refreshErr, ErrFetchFailed) && !errors.Is(refreshErr, ErrParseFailed) {
		return Subscription{}, refreshErr
	}
	if refreshed.ID == "" {
		item, getErr := m.get(ctx, m.db, id)
		if getErr != nil {
			return Subscription{}, getErr
		}
		return item, nil
	}
	return refreshed, nil
}

// Update changes the subscription name and optionally replaces its secret
// source. A replacement source triggers the same transactional import as a
// manual refresh; old nodes are retained when it fails.
func (m *Manager) Update(ctx context.Context, id string, req UpdateSubscriptionRequest) (Subscription, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	current, err := m.get(ctx, m.db, id)
	if errors.Is(err, sql.ErrNoRows) {
		return Subscription{}, ErrSubscriptionNotFound
	}
	if err != nil {
		return Subscription{}, err
	}
	name := current.Name
	if req.Name != nil {
		name, err = validateSubscriptionName(*req.Name)
		if err != nil {
			return Subscription{}, err
		}
	}
	rawURL, content := current.rawURL, current.content
	sourceChanged := false
	switch current.Kind {
	case KindURL:
		if req.Content != nil {
			return Subscription{}, invalid("a URL subscription cannot receive YAML content")
		}
		if req.URL != nil {
			rawURL, err = validateSubscriptionURL(*req.URL)
			if err != nil {
				return Subscription{}, err
			}
			sourceChanged = true
		}
	case KindYAML:
		if req.URL != nil {
			return Subscription{}, invalid("a local YAML subscription cannot receive a URL")
		}
		if req.Content != nil {
			content, err = validateSubscriptionYAML(*req.Content)
			if err != nil {
				return Subscription{}, err
			}
			sourceChanged = true
		}
	default:
		return Subscription{}, fmt.Errorf("subscription: unsupported kind %q", current.Kind)
	}
	now := m.now().UTC()
	if _, err := m.db.ExecContext(ctx, `UPDATE subscriptions SET name = ?, url = ?, content = ?, updated_at = ?
		WHERE id = ?`, name, rawURL, content, now.Format(timestampLayout), id); err != nil {
		return Subscription{}, fmt.Errorf("subscription: update: %w", err)
	}
	if sourceChanged {
		refreshed, refreshErr := m.refreshLocked(ctx, id)
		if refreshErr != nil && !errors.Is(refreshErr, ErrFetchFailed) && !errors.Is(refreshErr, ErrParseFailed) {
			return Subscription{}, refreshErr
		}
		return refreshed, nil
	}
	return m.get(ctx, m.db, id)
}

// Delete removes a subscription only when no node would become an unreferenced
// interface target. Nodes shared with another subscription or manually created
// survive.
func (m *Manager) Delete(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.get(ctx, m.db, id); errors.Is(err, sql.ErrNoRows) {
		return ErrSubscriptionNotFound
	} else if err != nil {
		return err
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("subscription: begin delete: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var referenced int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM node_sources ns
		WHERE ns.subscription_id = ?
		  AND NOT EXISTS (
			SELECT 1 FROM node_sources other
			WHERE other.node_id = ns.node_id
			  AND (other.subscription_id IS NULL OR other.subscription_id <> ?)
		  )
		  AND (
			EXISTS (
				SELECT 1 FROM interfaces i
				WHERE i.exit_mode = 'node' AND i.node_id = ns.node_id
			)
			OR EXISTS (SELECT 1 FROM policy_nodes p WHERE p.node_id = ns.node_id)
			OR EXISTS (
				SELECT 1 FROM node_guards g WHERE g.node_id = ns.node_id
			)
		  )`, id, id).Scan(&referenced); err != nil {
		return fmt.Errorf("subscription: check references: %w", err)
	}
	if referenced > 0 {
		return ErrSubscriptionInUse
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM subscriptions WHERE id = ?`, id); err != nil {
		return fmt.Errorf("subscription: delete: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM nodes
		WHERE NOT EXISTS (SELECT 1 FROM node_sources ns WHERE ns.node_id = nodes.id)
		  AND NOT EXISTS (SELECT 1 FROM interfaces i WHERE i.exit_mode = 'node' AND i.node_id = nodes.id)
		  AND NOT EXISTS (SELECT 1 FROM policy_nodes p WHERE p.node_id = nodes.id)
		  AND NOT EXISTS (SELECT 1 FROM node_guards g WHERE g.node_id = nodes.id)`); err != nil {
		return fmt.Errorf("subscription: remove orphan nodes: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("subscription: commit delete: %w", err)
	}
	return nil
}

// Refresh fetches and atomically replaces the nodes provided by one
// subscription. A failure updates only the status fields; previously valid
// nodes and their source links stay untouched.
func (m *Manager) Refresh(ctx context.Context, id string) (Subscription, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.refreshLocked(ctx, id)
}

func (m *Manager) refreshLocked(ctx context.Context, id string) (Subscription, error) {
	item, err := m.get(ctx, m.db, id)
	if errors.Is(err, sql.ErrNoRows) {
		return Subscription{}, ErrSubscriptionNotFound
	}
	if err != nil {
		return Subscription{}, err
	}
	data, err := m.loadSource(ctx, item)
	if err == nil {
		var parsed []parsedNode
		var skipped int
		parsed, skipped, err = parseSubscription(data)
		if err == nil {
			now := m.now().UTC()
			if err := m.replaceSourceNodes(ctx, item.ID, parsed, skipped, now); err != nil {
				return Subscription{}, err
			}
			return m.get(ctx, m.db, id)
		}
	}
	if ctx.Err() != nil {
		return Subscription{}, ctx.Err()
	}
	now := m.now().UTC()
	message := statusMessage(err)
	if message == "" {
		message = "subscription refresh failed"
	}
	if _, markErr := m.db.ExecContext(ctx, `UPDATE subscriptions
		SET status = ?, last_error = ?, last_attempt_at = ?, updated_at = ?
		WHERE id = ?`, StatusError, message, now.Format(timestampLayout),
		now.Format(timestampLayout), id); markErr != nil {
		return Subscription{}, fmt.Errorf("subscription: record refresh failure: %w", markErr)
	}
	updated, getErr := m.get(ctx, m.db, id)
	if getErr != nil {
		return Subscription{}, getErr
	}
	return updated, err
}

func (m *Manager) loadSource(ctx context.Context, item Subscription) ([]byte, error) {
	switch item.Kind {
	case KindURL:
		return fetchSubscription(ctx, m.client, item.rawURL)
	case KindYAML:
		return []byte(item.content), nil
	default:
		return nil, parseError("unsupported subscription kind")
	}
}

func (m *Manager) replaceSourceNodes(ctx context.Context, subscriptionID string, parsed []parsedNode, skipped int, now time.Time) error {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("subscription: begin refresh: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `DELETE FROM node_sources WHERE subscription_id = ?`, subscriptionID); err != nil {
		return fmt.Errorf("subscription: clear previous sources: %w", err)
	}
	for _, entry := range parsed {
		node := entry.Node
		configJSON, err := encodeNodeConfig(node.Config)
		if err != nil {
			return fmt.Errorf("subscription: encode node: %w", err)
		}
		var nodeID string
		err = tx.QueryRowContext(ctx, `SELECT id FROM nodes WHERE fingerprint = ?`, node.Fingerprint).Scan(&nodeID)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			nodeID, err = newID("nd_")
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO nodes
				(id, fingerprint, name, type, server, port, config_json, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				nodeID, node.Fingerprint, node.Name, node.Type, node.Server, node.Port, configJSON,
				now.Format(timestampLayout), now.Format(timestampLayout)); err != nil {
				return fmt.Errorf("subscription: insert node: %w", err)
			}
		case err != nil:
			return fmt.Errorf("subscription: find node: %w", err)
		default:
			if _, err := tx.ExecContext(ctx, `UPDATE nodes SET updated_at = ? WHERE id = ?`,
				now.Format(timestampLayout), nodeID); err != nil {
				return fmt.Errorf("subscription: touch node: %w", err)
			}
		}
		for _, origin := range entry.Origins {
			key := sourceKey(SourceSubscription, subscriptionID, origin)
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO node_sources
				(node_id, subscription_id, kind, origin_name, source_key, created_at)
				VALUES (?, ?, ?, ?, ?, ?)`,
				nodeID, subscriptionID, SourceSubscription, origin, key,
				now.Format(timestampLayout)); err != nil {
				return fmt.Errorf("subscription: insert node source: %w", err)
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM nodes
		WHERE NOT EXISTS (SELECT 1 FROM node_sources ns WHERE ns.node_id = nodes.id)
		  AND NOT EXISTS (SELECT 1 FROM interfaces i WHERE i.exit_mode = 'node' AND i.node_id = nodes.id)
		  AND NOT EXISTS (SELECT 1 FROM policy_nodes p WHERE p.node_id = nodes.id)
		  AND NOT EXISTS (SELECT 1 FROM node_guards g WHERE g.node_id = nodes.id)`); err != nil {
		return fmt.Errorf("subscription: remove orphan nodes: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE subscriptions SET status = ?, last_error = '',
		last_attempt_at = ?, last_success_at = ?, skipped_count = ?, updated_at = ?
		WHERE id = ?`,
		StatusOK, now.Format(timestampLayout), now.Format(timestampLayout), skipped,
		now.Format(timestampLayout), subscriptionID); err != nil {
		return fmt.Errorf("subscription: record refresh success: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("subscription: commit refresh: %w", err)
	}
	return nil
}

func newID(prefix string) (string, error) {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("subscription: generate id: %w", err)
	}
	return prefix + hex.EncodeToString(raw[:]), nil
}
