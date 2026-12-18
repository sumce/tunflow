// Package storage owns TunFlow's embedded SQLite database.
//
// It opens the database file, applies versioned schema migrations and exposes
// a small API for the rest of the controller. The database is a plain file
// inside the configured data directory; no external database service is
// required on the router.
package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite" // CGO-free SQLite driver, registered as "sqlite".
)

const (
	// FileName is the SQLite database file name inside the data directory.
	FileName = "tunflow.db"

	// driverName is the database/sql driver registered by modernc.org/sqlite.
	driverName = "sqlite"

	// timestampLayout is used for all TEXT timestamps written by this package.
	timestampLayout = time.RFC3339
)

// dsnOptions configures every pooled connection. busy_timeout makes writers
// wait for a competing lock instead of failing immediately; WAL keeps readers
// from blocking the single writer; immediate transactions take the write lock
// up front so migrations and future state changes cannot deadlock on upgrade.
const dsnOptions = "_busy_timeout=5000&_foreign_keys=on&_journal_mode=WAL&_synchronous=NORMAL&_txlock=immediate"

// Store is a handle to the TunFlow SQLite database.
type Store struct {
	db   *sql.DB
	path string
}

// Open opens (creating the file and its parent directory when needed) the
// SQLite database at path, checks connectivity and applies pending migrations.
//
// Callers own the returned Store and must call Close when done.
func Open(ctx context.Context, path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("storage: database path must not be empty")
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("storage: create data directory %q: %w", dir, err)
	}

	db, err := sql.Open(driverName, path+"?"+dsnOptions)
	if err != nil {
		return nil, fmt.Errorf("storage: open %q: %w", path, err)
	}
	// SQLite has a single writer; a small pool allows concurrent readers while
	// busy_timeout serialises writers.
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(4)

	store := &Store{db: db, path: path}
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("storage: ping %q: %w", path, err)
	}
	if err := store.Migrate(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

// Close releases the database connections. It is safe to call on a nil Store.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	if err := s.db.Close(); err != nil {
		return fmt.Errorf("storage: close %q: %w", s.path, err)
	}
	return nil
}

// Path returns the filesystem path of the database file.
func (s *Store) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

// DB exposes the underlying connection pool for packages that need SQL access.
// Most callers should prefer the helpers in this package.
func (s *Store) DB() *sql.DB {
	if s == nil {
		return nil
	}
	return s.db
}

// SchemaVersion returns the highest migration version recorded in the
// database. It must be called on an open store; an unmigrated database that
// has no schema_migrations table yields an error.
func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	if s == nil || s.db == nil {
		return 0, errors.New("storage: store is not open")
	}
	var version int
	if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&version); err != nil {
		return 0, fmt.Errorf("storage: read schema version: %w", err)
	}
	return version, nil
}

// GetSetting returns the value stored for key and whether the key exists.
func (s *Store) GetSetting(ctx context.Context, key string) (string, bool, error) {
	if s == nil || s.db == nil {
		return "", false, errors.New("storage: store is not open")
	}
	if key == "" {
		return "", false, errors.New("storage: setting key must not be empty")
	}
	var value string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&value)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", false, nil
	case err != nil:
		return "", false, fmt.Errorf("storage: get setting %q: %w", key, err)
	default:
		return value, true, nil
	}
}

// SetSetting inserts or updates the value stored for key.
func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	if s == nil || s.db == nil {
		return errors.New("storage: store is not open")
	}
	if key == "" {
		return errors.New("storage: setting key must not be empty")
	}
	const statement = `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`
	if _, err := s.db.ExecContext(ctx, statement, key, value, time.Now().UTC().Format(timestampLayout)); err != nil {
		return fmt.Errorf("storage: set setting %q: %w", key, err)
	}
	return nil
}

// migration is one forward-only schema step. Migrations are append-only: once
// released, an entry must never change; add a new entry instead.
type migration struct {
	version int
	name    string
	apply   func(ctx context.Context, tx *sql.Tx) error
}

// migrations lists every schema step known to this binary in ascending order.
var migrations = []migration{
	{
		version: 1,
		name:    "initial schema",
		apply: func(ctx context.Context, tx *sql.Tx) error {
			const createSettings = `CREATE TABLE settings (
				key        TEXT PRIMARY KEY,
				value      TEXT NOT NULL,
				updated_at TEXT NOT NULL
			)`
			_, err := tx.ExecContext(ctx, createSettings)
			return err
		},
	},
	{
		version: 2,
		name:    "core download tasks and artifacts",
		apply: func(ctx context.Context, tx *sql.Tx) error {
			// core_downloads stores only the state of a core archive download.
			// Progress counters live in memory in the download manager; this
			// table keeps the bounded task history plus metadata so the API can
			// restore recent tasks after a restart. Timestamps are UTC RFC3339
			// text, consistent with timestampLayout.
			//
			// core_artifacts has one row per (version, os, arch). The compressed
			// archives themselves live on the filesystem (never in SQLite); this
			// table records the size and SHA-256 that a file must still match to
			// be considered valid.
			statements := []string{
				`CREATE TABLE IF NOT EXISTS core_downloads (
					id               TEXT PRIMARY KEY,
					version          TEXT NOT NULL,
					os               TEXT NOT NULL,
					arch             TEXT NOT NULL,
					asset_name       TEXT NOT NULL,
					state            TEXT NOT NULL,
					bytes_downloaded INTEGER NOT NULL,
					bytes_total      INTEGER NULL,
					error_code       TEXT NOT NULL,
					created_at       TEXT NOT NULL,
					updated_at       TEXT NOT NULL,
					completed_at     TEXT NULL
				)`,
				`CREATE INDEX IF NOT EXISTS idx_core_downloads_created_at ON core_downloads (created_at DESC, id DESC)`,
				`CREATE INDEX IF NOT EXISTS idx_core_downloads_state ON core_downloads (state)`,
				`CREATE TABLE IF NOT EXISTS core_artifacts (
					version       TEXT NOT NULL,
					os            TEXT NOT NULL,
					arch          TEXT NOT NULL,
					asset_name    TEXT NOT NULL,
					size_bytes    INTEGER NOT NULL,
					sha256        TEXT NOT NULL,
					downloaded_at TEXT NOT NULL,
					PRIMARY KEY (version, os, arch)
				)`,
				`CREATE INDEX IF NOT EXISTS idx_core_artifacts_downloaded_at ON core_artifacts (downloaded_at DESC)`,
			}
			for _, statement := range statements {
				if _, err := tx.ExecContext(ctx, statement); err != nil {
					return err
				}
			}
			return nil
		},
	},
	{
		version: 3,
		name:    "interfaces",
		apply: func(ctx context.Context, tx *sql.Tx) error {
			// Interfaces hold the minimal M1 MVP binding: one LAN source IPv4
			// address and one authorized SOCKS5 exit. Credentials stay in this
			// private database and are never returned by the API.
			const createInterfaces = `CREATE TABLE IF NOT EXISTS interfaces (
				id               TEXT PRIMARY KEY,
				name             TEXT NOT NULL UNIQUE,
				source_ip        TEXT NOT NULL,
				socks5_host      TEXT NOT NULL,
				socks5_port      INTEGER NOT NULL,
				socks5_username  TEXT NOT NULL,
				socks5_password  TEXT NOT NULL,
				state            TEXT NOT NULL,
				last_error       TEXT NOT NULL,
				core_version     TEXT NOT NULL,
				device           TEXT NOT NULL,
				created_at       TEXT NOT NULL,
				updated_at       TEXT NOT NULL
			)`
			_, err := tx.ExecContext(ctx, createInterfaces)
			return err
		},
	},
	{
		version: 4,
		name:    "subscriptions, nodes and interface exit mode",
		apply: func(ctx context.Context, tx *sql.Tx) error {
			// Subscriptions keep their raw URL or local YAML only in this
			// private database. The API never returns those fields. A node is
			// deduplicated by its canonical proxy configuration; node_sources
			// preserves every subscription (or manual) origin that provides it.
			statements := []string{
				`ALTER TABLE interfaces ADD COLUMN exit_mode TEXT NOT NULL DEFAULT 'socks5'`,
				`ALTER TABLE interfaces ADD COLUMN node_id TEXT NOT NULL DEFAULT ''`,
				`CREATE TABLE IF NOT EXISTS subscriptions (
					id               TEXT PRIMARY KEY,
					name             TEXT NOT NULL,
					kind             TEXT NOT NULL,
					url              TEXT NOT NULL,
					content          TEXT NOT NULL,
					status           TEXT NOT NULL,
					last_error       TEXT NOT NULL,
					last_attempt_at  TEXT NOT NULL,
					last_success_at  TEXT NOT NULL,
					skipped_count    INTEGER NOT NULL DEFAULT 0,
					created_at       TEXT NOT NULL,
					updated_at       TEXT NOT NULL
				)`,
				`CREATE TABLE IF NOT EXISTS nodes (
					id           TEXT PRIMARY KEY,
					fingerprint  TEXT NOT NULL UNIQUE,
					name         TEXT NOT NULL,
					type         TEXT NOT NULL,
					server       TEXT NOT NULL,
					port         INTEGER NOT NULL,
					config_json  TEXT NOT NULL,
					created_at   TEXT NOT NULL,
					updated_at   TEXT NOT NULL
				)`,
				`CREATE TABLE IF NOT EXISTS node_sources (
					id               INTEGER PRIMARY KEY AUTOINCREMENT,
					node_id          TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
					subscription_id  TEXT NULL REFERENCES subscriptions(id) ON DELETE CASCADE,
					kind             TEXT NOT NULL,
					origin_name      TEXT NOT NULL,
					source_key       TEXT NOT NULL,
					created_at       TEXT NOT NULL,
					UNIQUE(node_id, source_key)
				)`,
				`CREATE INDEX IF NOT EXISTS idx_node_sources_subscription ON node_sources (subscription_id)`,
				`CREATE INDEX IF NOT EXISTS idx_node_sources_node ON node_sources (node_id)`,
				`CREATE INDEX IF NOT EXISTS idx_interfaces_node ON interfaces (node_id)`,
				// Application checks give the API useful errors; these triggers
				// close the race where a node is deleted while an interface is
				// being created or switched to that node.
				`CREATE TRIGGER IF NOT EXISTS trg_nodes_in_use_delete
					BEFORE DELETE ON nodes
					WHEN EXISTS (
						SELECT 1 FROM interfaces
						WHERE exit_mode = 'node' AND node_id = OLD.id
					)
					BEGIN
						SELECT RAISE(ABORT, 'node is referenced by an interface');
					END`,
				`CREATE TRIGGER IF NOT EXISTS trg_interfaces_node_insert
					BEFORE INSERT ON interfaces
					WHEN NEW.exit_mode = 'node'
						AND NOT EXISTS (SELECT 1 FROM nodes WHERE id = NEW.node_id)
					BEGIN
						SELECT RAISE(ABORT, 'interface node does not exist');
					END`,
				`CREATE TRIGGER IF NOT EXISTS trg_interfaces_node_update
					BEFORE UPDATE OF exit_mode, node_id ON interfaces
					WHEN NEW.exit_mode = 'node'
						AND NOT EXISTS (SELECT 1 FROM nodes WHERE id = NEW.node_id)
					BEGIN
						SELECT RAISE(ABORT, 'interface node does not exist');
					END`,
			}
			for _, statement := range statements {
				if _, err := tx.ExecContext(ctx, statement); err != nil {
					return err
				}
			}
			return nil
		},
	},
	{
		version: 5,
		name:    "node operation guards",
		apply: func(ctx context.Context, tx *sql.Tx) error {
			// A running interface switch temporarily stops the old engine and
			// starts a candidate before the interface row points at the new
			// exit. A concurrent subscription refresh must not delete either
			// node during that window: without this guard, a failed switch
			// could no longer rebuild the old configuration and SQLite's
			// interface trigger would reject the rollback. Interface
			// operations insert rows here before touching the runtime and
			// remove them after the final state is persisted. Restore clears
			// leftover rows at startup because no operation can be in flight
			// then.
			statements := []string{
				`CREATE TABLE IF NOT EXISTS node_guards (
					node_id             TEXT NOT NULL REFERENCES nodes(id),
					owner_interface_id  TEXT NOT NULL,
					created_at          TEXT NOT NULL,
					PRIMARY KEY (node_id, owner_interface_id)
				)`,
				`CREATE INDEX IF NOT EXISTS idx_node_guards_owner ON node_guards (owner_interface_id)`,
				`CREATE TRIGGER IF NOT EXISTS trg_nodes_guard_delete
					BEFORE DELETE ON nodes
					WHEN EXISTS (SELECT 1 FROM node_guards WHERE node_id = OLD.id)
					BEGIN
						SELECT RAISE(ABORT, 'node is protected by an interface operation');
					END`,
			}
			for _, statement := range statements {
				if _, err := tx.ExecContext(ctx, statement); err != nil {
					return err
				}
			}
			return nil
		},
	},
	{
		version: 6, name: "native interface policies and canvas",
		apply: func(ctx context.Context, tx *sql.Tx) error {
			// Old single-source rows have no policy and are never reinterpreted.
			for _, stmt := range []string{
				`CREATE TABLE interface_policies (
      interface_id TEXT PRIMARY KEY REFERENCES interfaces(id) ON DELETE CASCADE,
      slot INTEGER NOT NULL UNIQUE CHECK(slot BETWEEN 1 AND 32767),
      logical_name TEXT NOT NULL UNIQUE,
      enabled INTEGER NOT NULL DEFAULT 0,
      version INTEGER NOT NULL DEFAULT 1,
      revision INTEGER NOT NULL DEFAULT 0,
      draft TEXT NOT NULL, applied TEXT NOT NULL DEFAULT 'null',
      layout TEXT NOT NULL)`,
				`CREATE TABLE policy_nodes (
      interface_id TEXT NOT NULL REFERENCES interface_policies(interface_id) ON DELETE CASCADE,
      node_id TEXT NOT NULL REFERENCES nodes(id),
      PRIMARY KEY (node_id,interface_id))`,
				`CREATE INDEX idx_policy_nodes_interface ON policy_nodes (interface_id)`,
				`CREATE TRIGGER trg_policy_nodes_delete BEFORE DELETE ON nodes
     WHEN EXISTS (SELECT 1 FROM policy_nodes WHERE node_id=OLD.id)
     BEGIN SELECT RAISE(ABORT,'node is referenced by a policy or canvas'); END`,
			} {
				if _, err := tx.ExecContext(ctx, stmt); err != nil {
					return err
				}
			}
			return nil
		},
	},
	{
		version: 7, name: "pin destination GeoIP data to committed policy",
		apply: func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `ALTER TABLE interface_policies ADD COLUMN geo_snapshot TEXT NOT NULL DEFAULT 'null'`)
			return err
		},
	},
}

// latestSchemaVersion is the highest migration version this binary supports.
func latestSchemaVersion() int {
	if len(migrations) == 0 {
		return 0
	}
	return migrations[len(migrations)-1].version
}

// Migrate applies every pending schema migration in ascending version order
// and records each one in schema_migrations. It is idempotent and safe to call
// on every startup. A database written by a newer binary is rejected rather
// than downgraded.
func (s *Store) Migrate(ctx context.Context) error {
	if s == nil || s.db == nil {
		return errors.New("storage: store is not open")
	}

	const createMigrations = `CREATE TABLE IF NOT EXISTS schema_migrations (
		version    INTEGER PRIMARY KEY,
		name       TEXT NOT NULL,
		applied_at TEXT NOT NULL
	)`
	if _, err := s.db.ExecContext(ctx, createMigrations); err != nil {
		return fmt.Errorf("storage: create schema_migrations: %w", err)
	}

	var current int
	if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&current); err != nil {
		return fmt.Errorf("storage: read schema version: %w", err)
	}
	if latest := latestSchemaVersion(); current > latest {
		return fmt.Errorf("storage: database schema version %d is newer than the supported version %d", current, latest)
	}

	for _, m := range migrations {
		if err := s.applyMigration(ctx, m); err != nil {
			return err
		}
	}
	return nil
}

// applyMigration runs a single migration in its own transaction. The
// schema_migrations row is re-checked inside the transaction because
// _txlock=immediate serialises concurrent migrators: a second process that
// raced past the pre-check observes the committed row and does nothing.
func (s *Store) applyMigration(ctx context.Context, m migration) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("storage: begin migration %d (%s): %w", m.version, m.name, err)
	}
	defer func() {
		_ = tx.Rollback() // No-op after a successful Commit.
	}()

	var applied int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = ?`, m.version).Scan(&applied); err != nil {
		return fmt.Errorf("storage: check migration %d (%s): %w", m.version, m.name, err)
	}
	if applied > 0 {
		return nil
	}

	if err := m.apply(ctx, tx); err != nil {
		return fmt.Errorf("storage: apply migration %d (%s): %w", m.version, m.name, err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?)`,
		m.version, m.name, time.Now().UTC().Format(timestampLayout),
	); err != nil {
		return fmt.Errorf("storage: record migration %d (%s): %w", m.version, m.name, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("storage: commit migration %d (%s): %w", m.version, m.name, err)
	}
	return nil
}
