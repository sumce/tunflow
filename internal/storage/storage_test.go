package storage

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func openTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), FileName)
	store, err := Open(testContext(t), dbPath)
	if err != nil {
		t.Fatalf("Open(%q): %v", dbPath, err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("Close(): %v", err)
		}
	})
	return store, dbPath
}

func TestOpenCreatesDatabaseAndAppliesMigrations(t *testing.T) {
	ctx := testContext(t)
	dbPath := filepath.Join(t.TempDir(), "nested", "data", FileName)

	store, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open(%q): %v", dbPath, err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("Close(): %v", err)
		}
	})

	if store.Path() != dbPath {
		t.Errorf("Path() = %q, want %q", store.Path(), dbPath)
	}
	info, err := os.Stat(dbPath)
	if err != nil {
		t.Fatalf("database file %q was not created: %v", dbPath, err)
	}
	if info.IsDir() {
		t.Fatalf("database path %q is a directory", dbPath)
	}

	version, err := store.SchemaVersion(ctx)
	if err != nil {
		t.Fatalf("SchemaVersion(): %v", err)
	}
	if want := latestSchemaVersion(); version != want {
		t.Errorf("SchemaVersion() = %d, want %d", version, want)
	}
	if version < 1 {
		t.Fatalf("expected at least one applied migration, got version %d", version)
	}

	for _, table := range []string{"schema_migrations", "settings", "core_downloads", "core_artifacts"} {
		var name string
		err := store.DB().QueryRowContext(ctx,
			`SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, table,
		).Scan(&name)
		if err != nil {
			t.Errorf("expected table %q to exist: %v", table, err)
		}
	}
	for _, table := range []string{"interfaces", "subscriptions", "nodes", "node_sources", "node_guards"} {
		var name string
		err := store.DB().QueryRowContext(ctx,
			`SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, table,
		).Scan(&name)
		if err != nil {
			t.Errorf("expected table %q to exist: %v", table, err)
		}
	}

	var recordedName, appliedAt string
	if err := store.DB().QueryRowContext(ctx,
		`SELECT name, applied_at FROM schema_migrations WHERE version = 1`,
	).Scan(&recordedName, &appliedAt); err != nil {
		t.Fatalf("read migration 1 row: %v", err)
	}
	if recordedName != "initial schema" {
		t.Errorf("migration 1 name = %q, want %q", recordedName, "initial schema")
	}
	parsed, err := time.Parse(time.RFC3339, appliedAt)
	if err != nil {
		t.Errorf("applied_at %q is not RFC3339: %v", appliedAt, err)
	} else if _, offset := parsed.Zone(); offset != 0 {
		t.Errorf("applied_at %q is not UTC", appliedAt)
	}

	var coreName, coreAppliedAt string
	if err := store.DB().QueryRowContext(ctx,
		`SELECT name, applied_at FROM schema_migrations WHERE version = 2`,
	).Scan(&coreName, &coreAppliedAt); err != nil {
		t.Fatalf("read migration 2 row: %v", err)
	}
	if coreName != "core download tasks and artifacts" {
		t.Errorf("migration 2 name = %q, want %q", coreName, "core download tasks and artifacts")
	}
	parsedCore, err := time.Parse(time.RFC3339, coreAppliedAt)
	if err != nil {
		t.Errorf("migration 2 applied_at %q is not RFC3339: %v", coreAppliedAt, err)
	} else if _, offset := parsedCore.Zone(); offset != 0 {
		t.Errorf("migration 2 applied_at %q is not UTC", coreAppliedAt)
	}
}

func TestGuardedNodeCannotBeDeleted(t *testing.T) {
	ctx := testContext(t)
	store, _ := openTestStore(t)
	if _, err := store.DB().ExecContext(ctx, `INSERT INTO nodes
		(id, fingerprint, name, type, server, port, config_json, created_at, updated_at)
		VALUES ('nd_guard', 'fp-guard', 'Guarded', 'trojan', '203.0.113.9', 443, '{}',
		'2026-12-18T00:00:00Z', '2026-12-18T00:00:00Z')`); err != nil {
		t.Fatalf("insert node: %v", err)
	}
	if _, err := store.DB().ExecContext(ctx, `INSERT INTO node_guards
		(node_id, owner_interface_id, created_at)
		VALUES ('nd_guard', 'if_test', '2026-12-18T00:00:00Z')`); err != nil {
		t.Fatalf("insert guard: %v", err)
	}
	if _, err := store.DB().ExecContext(ctx, `DELETE FROM nodes WHERE id = 'nd_guard'`); err == nil {
		t.Fatal("deleted a node protected by an interface operation guard")
	} else if !strings.Contains(err.Error(), "protected") {
		t.Fatalf("delete error = %v, want protection message", err)
	}
	if _, err := store.DB().ExecContext(ctx, `DELETE FROM node_guards WHERE node_id = 'nd_guard'`); err != nil {
		t.Fatalf("delete guard: %v", err)
	}
	if _, err := store.DB().ExecContext(ctx, `DELETE FROM nodes WHERE id = 'nd_guard'`); err != nil {
		t.Fatalf("delete node after releasing guard: %v", err)
	}
}

func TestMigrateIsIdempotent(t *testing.T) {
	ctx := testContext(t)
	store, _ := openTestStore(t)

	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("second Migrate(): %v", err)
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("third Migrate(): %v", err)
	}

	version, err := store.SchemaVersion(ctx)
	if err != nil {
		t.Fatalf("SchemaVersion(): %v", err)
	}
	if want := latestSchemaVersion(); version != want {
		t.Errorf("SchemaVersion() = %d, want %d", version, want)
	}

	var rows int
	if err := store.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&rows); err != nil {
		t.Fatalf("count schema_migrations: %v", err)
	}
	if want := len(migrations); rows != want {
		t.Errorf("schema_migrations rows = %d, want %d", rows, want)
	}
}

func TestSettingsRoundTripAcrossReopen(t *testing.T) {
	ctx := testContext(t)
	store, dbPath := openTestStore(t)

	value, ok, err := store.GetSetting(ctx, "missing")
	if err != nil {
		t.Fatalf("GetSetting(missing): %v", err)
	}
	if ok || value != "" {
		t.Errorf("GetSetting(missing) = (%q, %v), want (\"\", false)", value, ok)
	}

	before := time.Now().UTC().Add(-time.Second)
	if err := store.SetSetting(ctx, "ui.theme", "dark"); err != nil {
		t.Fatalf("SetSetting(ui.theme): %v", err)
	}
	after := time.Now().UTC().Add(time.Second)

	value, ok, err = store.GetSetting(ctx, "ui.theme")
	if err != nil {
		t.Fatalf("GetSetting(ui.theme): %v", err)
	}
	if !ok || value != "dark" {
		t.Errorf("GetSetting(ui.theme) = (%q, %v), want (\"dark\", true)", value, ok)
	}

	var updatedAt string
	if err := store.DB().QueryRowContext(ctx, `SELECT updated_at FROM settings WHERE key = ?`, "ui.theme").Scan(&updatedAt); err != nil {
		t.Fatalf("read updated_at: %v", err)
	}
	parsed, err := time.Parse(time.RFC3339, updatedAt)
	if err != nil {
		t.Fatalf("updated_at %q is not RFC3339: %v", updatedAt, err)
	}
	if parsed.Before(before) || parsed.After(after) {
		t.Errorf("updated_at %v is outside [%v, %v]", parsed, before, after)
	}
	if _, offset := parsed.Zone(); offset != 0 {
		t.Errorf("updated_at %q is not UTC", updatedAt)
	}

	// Upsert updates the existing row and must not create a duplicate.
	if err := store.SetSetting(ctx, "ui.theme", "light"); err != nil {
		t.Fatalf("SetSetting(ui.theme) update: %v", err)
	}
	var rows int
	if err := store.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM settings`).Scan(&rows); err != nil {
		t.Fatalf("count settings: %v", err)
	}
	if rows != 1 {
		t.Errorf("settings rows after upsert = %d, want 1", rows)
	}

	if err := store.Close(); err != nil {
		t.Fatalf("Close(): %v", err)
	}

	reopened, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("reopen Open(): %v", err)
	}
	t.Cleanup(func() {
		if err := reopened.Close(); err != nil {
			t.Errorf("Close() reopened: %v", err)
		}
	})

	value, ok, err = reopened.GetSetting(ctx, "ui.theme")
	if err != nil {
		t.Fatalf("GetSetting after reopen: %v", err)
	}
	if !ok || value != "light" {
		t.Errorf("GetSetting after reopen = (%q, %v), want (\"light\", true)", value, ok)
	}

	version, err := reopened.SchemaVersion(ctx)
	if err != nil {
		t.Fatalf("SchemaVersion after reopen: %v", err)
	}
	if version != latestSchemaVersion() {
		t.Errorf("SchemaVersion after reopen = %d, want %d", version, latestSchemaVersion())
	}
}

func TestOpenRejectsNewerSchemaVersion(t *testing.T) {
	ctx := testContext(t)
	dbPath := filepath.Join(t.TempDir(), FileName)

	raw, err := sql.Open(driverName, dbPath)
	if err != nil {
		t.Fatalf("open raw database: %v", err)
	}
	if _, err := raw.ExecContext(ctx, `CREATE TABLE schema_migrations (
		version    INTEGER PRIMARY KEY,
		name       TEXT NOT NULL,
		applied_at TEXT NOT NULL
	)`); err != nil {
		_ = raw.Close()
		t.Fatalf("create schema_migrations: %v", err)
	}
	if _, err := raw.ExecContext(ctx,
		`INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?)`,
		999, "from the future", time.Now().UTC().Format(time.RFC3339),
	); err != nil {
		_ = raw.Close()
		t.Fatalf("insert future migration: %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("close raw database: %v", err)
	}

	store, err := Open(ctx, dbPath)
	if err == nil {
		_ = store.Close()
		t.Fatal("Open() succeeded on a database with a newer schema version")
	}
	if !strings.Contains(err.Error(), "newer") {
		t.Errorf("Open() error = %q, want it to mention a newer schema", err)
	}
}

func TestMigrationAddsExitModeWithoutChangingExistingInterface(t *testing.T) {
	ctx := testContext(t)
	dbPath := filepath.Join(t.TempDir(), FileName)
	raw, err := sql.Open(driverName, dbPath)
	if err != nil {
		t.Fatalf("open raw database: %v", err)
	}
	statements := []string{
		`CREATE TABLE schema_migrations (
			version INTEGER PRIMARY KEY,
			name TEXT NOT NULL,
			applied_at TEXT NOT NULL
		)`,
		`CREATE TABLE interfaces (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL UNIQUE,
			source_ip TEXT NOT NULL,
			socks5_host TEXT NOT NULL,
			socks5_port INTEGER NOT NULL,
			socks5_username TEXT NOT NULL,
			socks5_password TEXT NOT NULL,
			state TEXT NOT NULL,
			last_error TEXT NOT NULL,
			core_version TEXT NOT NULL,
			device TEXT NOT NULL,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`INSERT INTO schema_migrations (version, name, applied_at) VALUES
			(1, 'initial schema', '2026-12-17T00:00:00Z'),
			(2, 'core download tasks and artifacts', '2026-12-17T00:00:00Z'),
			(3, 'interfaces', '2026-12-17T00:00:00Z')`,
		`INSERT INTO interfaces
			(id, name, source_ip, socks5_host, socks5_port, socks5_username, socks5_password,
			 state, last_error, core_version, device, created_at, updated_at)
			VALUES ('if_old', 'lan-a', '192.168.1.50', '203.0.113.10', 1080, '', '',
			 'stopped', '', 'v1.19.35', 'tf01234567', '2026-12-17T00:00:00Z', '2026-12-17T00:00:00Z')`,
	}
	for _, statement := range statements {
		if _, err := raw.ExecContext(ctx, statement); err != nil {
			_ = raw.Close()
			t.Fatalf("prepare old schema: %v", err)
		}
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("close raw database: %v", err)
	}

	store, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open upgraded database: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	var exitMode, nodeID string
	if err := store.DB().QueryRowContext(ctx,
		`SELECT exit_mode, node_id FROM interfaces WHERE id = 'if_old'`).Scan(&exitMode, &nodeID); err != nil {
		t.Fatalf("read upgraded interface: %v", err)
	}
	if exitMode != "socks5" || nodeID != "" {
		t.Errorf("upgraded interface exit = (%q, %q), want (socks5, empty)", exitMode, nodeID)
	}
	for _, table := range []string{"subscriptions", "nodes", "node_sources"} {
		var name string
		if err := store.DB().QueryRowContext(ctx,
			`SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&name); err != nil {
			t.Errorf("expected table %q after upgrade: %v", table, err)
		}
	}
}

func TestOpenRejectsInvalidInput(t *testing.T) {
	ctx := testContext(t)

	t.Run("empty path", func(t *testing.T) {
		if store, err := Open(ctx, ""); err == nil {
			_ = store.Close()
			t.Fatal("Open(\"\") succeeded")
		}
	})

	t.Run("directory as database", func(t *testing.T) {
		dir := t.TempDir()
		if store, err := Open(ctx, dir); err == nil {
			_ = store.Close()
			t.Fatalf("Open(%q) succeeded for a directory", dir)
		}
	})
}

func TestOperationsOnClosedOrZeroStore(t *testing.T) {
	ctx := testContext(t)

	var zero *Store
	if err := zero.Close(); err != nil {
		t.Errorf("nil Close() = %v, want nil", err)
	}
	if _, err := zero.SchemaVersion(ctx); err == nil {
		t.Error("nil SchemaVersion() succeeded")
	}
	if err := zero.SetSetting(ctx, "k", "v"); err == nil {
		t.Error("nil SetSetting() succeeded")
	}

	store, _ := openTestStore(t)
	if err := store.SetSetting(ctx, "", "v"); err == nil {
		t.Error("SetSetting() with empty key succeeded")
	}
	if _, _, err := store.GetSetting(ctx, ""); err == nil {
		t.Error("GetSetting() with empty key succeeded")
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close(): %v", err)
	}
	if _, err := store.SchemaVersion(ctx); err == nil {
		t.Error("SchemaVersion() on closed store succeeded")
	}
	if _, _, err := store.GetSetting(ctx, "k"); err == nil {
		t.Error("GetSetting() on closed store succeeded")
	}
	if err := store.SetSetting(ctx, "k", "v"); err == nil {
		t.Error("SetSetting() on closed store succeeded")
	}
}
