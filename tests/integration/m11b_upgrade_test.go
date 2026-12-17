//go:build integration

package integration

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/sumce/tunflow/internal/core"
	"github.com/sumce/tunflow/internal/storage"
)

// TestCoreDatabaseV1UpgradeKeepsSettings builds a schema-v1 database directly
// with the same DDL the released migration 1 created, inserts settings rows,
// and then opens it with the current storage package. Migration 2 must add the
// core tables without touching the v1 data, and the new tables must be usable.
func TestCoreDatabaseV1UpgradeKeepsSettings(t *testing.T) {
	ctx := testContext(t)
	dataDir := t.TempDir()
	dbPath := filepath.Join(dataDir, storage.FileName)

	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw v1 database: %v", err)
	}
	t.Cleanup(func() { _ = raw.Close() })

	const appliedAt = "2026-12-17T00:00:00Z"
	if _, err := raw.Exec(`CREATE TABLE schema_migrations (
		version    INTEGER PRIMARY KEY,
		name       TEXT NOT NULL,
		applied_at TEXT NOT NULL
	)`); err != nil {
		t.Fatalf("create schema_migrations: %v", err)
	}
	if _, err := raw.Exec(`CREATE TABLE settings (
		key        TEXT PRIMARY KEY,
		value      TEXT NOT NULL,
		updated_at TEXT NOT NULL
	)`); err != nil {
		t.Fatalf("create settings: %v", err)
	}
	if _, err := raw.Exec(
		`INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?)`,
		1, "initial schema", appliedAt,
	); err != nil {
		t.Fatalf("insert migration 1: %v", err)
	}
	const updatedAt = "2026-12-16T12:34:56Z"
	if _, err := raw.Exec(
		`INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)`,
		"ui.theme", "dark", updatedAt,
	); err != nil {
		t.Fatalf("insert settings row 1: %v", err)
	}
	if _, err := raw.Exec(
		`INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)`,
		"core.marker", "keep-me", updatedAt,
	); err != nil {
		t.Fatalf("insert settings row 2: %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("close raw v1 database: %v", err)
	}

	store, err := storage.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("storage.Open(current) on v1 database: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	version, err := store.SchemaVersion(ctx)
	if err != nil {
		t.Fatalf("SchemaVersion: %v", err)
	}
	if version != 3 {
		t.Fatalf("schema version after upgrade = %d, want 3", version)
	}
	var migrationName string
	if err := store.DB().QueryRowContext(ctx,
		`SELECT name FROM schema_migrations WHERE version = 2`).Scan(&migrationName); err != nil {
		t.Fatalf("read migration 2 row: %v", err)
	}
	if migrationName != "core download tasks and artifacts" {
		t.Errorf("migration 2 name = %q", migrationName)
	}
	var migrationOneName string
	if err := store.DB().QueryRowContext(ctx,
		`SELECT name FROM schema_migrations WHERE version = 1`).Scan(&migrationOneName); err != nil {
		t.Fatalf("read migration 1 row: %v", err)
	}
	if migrationOneName != "initial schema" {
		t.Errorf("migration 1 name = %q", migrationOneName)
	}

	for key, want := range map[string]string{"ui.theme": "dark", "core.marker": "keep-me"} {
		value, ok, err := store.GetSetting(ctx, key)
		if err != nil {
			t.Fatalf("GetSetting(%q): %v", key, err)
		}
		if !ok || value != want {
			t.Errorf("GetSetting(%q) = (%q, %v), want (%q, true)", key, value, ok, want)
		}
	}
	var storedUpdatedAt string
	if err := store.DB().QueryRowContext(ctx,
		`SELECT updated_at FROM settings WHERE key = ?`, "ui.theme").Scan(&storedUpdatedAt); err != nil {
		t.Fatalf("read settings updated_at: %v", err)
	}
	if storedUpdatedAt != updatedAt {
		t.Errorf("settings updated_at changed during migration: %q, want %q", storedUpdatedAt, updatedAt)
	}
	var settingsRows int
	if err := store.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM settings`).Scan(&settingsRows); err != nil {
		t.Fatalf("count settings: %v", err)
	}
	if settingsRows != 2 {
		t.Errorf("settings rows = %d, want 2", settingsRows)
	}

	// The new tables must be created and usable through the public API.
	cs, err := storage.NewCoreStore(store, dataDir)
	if err != nil {
		t.Fatalf("storage.NewCoreStore: %v", err)
	}
	fixture := newArchiveFixture(t, integrationVersionA, core.ArchAMD64)
	manualCommitArtifact(t, ctx, cs, fixture)
	artifacts, err := cs.ListArtifacts(ctx)
	if err != nil {
		t.Fatalf("ListArtifacts on upgraded database: %v", err)
	}
	if len(artifacts) != 1 || artifacts[0].Version != fixture.Version {
		t.Errorf("artifacts on upgraded database = %+v, want the committed fixture", artifacts)
	}
	now := time.Now().UTC()
	size := fixture.Size
	task := core.DownloadTask{
		ID: "dl_upgrade", Version: fixture.Version, OS: core.TargetOS, Arch: fixture.Arch,
		AssetName: fixture.AssetName, State: core.TaskSucceeded,
		BytesDownloaded: size, BytesTotal: &size,
		CreatedAt: now, UpdatedAt: now, CompletedAt: &now,
	}
	if err := cs.SaveTask(ctx, task); err != nil {
		t.Fatalf("SaveTask on upgraded database: %v", err)
	}
	gotTask, ok, err := cs.GetTask(ctx, task.ID)
	if err != nil || !ok {
		t.Fatalf("GetTask on upgraded database: ok=%v err=%v", ok, err)
	}
	if gotTask.State != core.TaskSucceeded || gotTask.Version != fixture.Version {
		t.Errorf("task on upgraded database = %+v", gotTask)
	}

	// Reopening is idempotent and keeps both the settings and the new rows.
	if err := store.Close(); err != nil {
		t.Fatalf("close upgraded store: %v", err)
	}
	reopened, err := storage.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("reopen upgraded database: %v", err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	if version, err := reopened.SchemaVersion(ctx); err != nil || version != 3 {
		t.Errorf("reopened schema version = %d (err=%v), want 3", version, err)
	}
	if value, ok, err := reopened.GetSetting(ctx, "ui.theme"); err != nil || !ok || value != "dark" {
		t.Errorf("setting after reopen = (%q, %v, %v)", value, ok, err)
	}
	reopenedCore, err := storage.NewCoreStore(reopened, dataDir)
	if err != nil {
		t.Fatalf("NewCoreStore after reopen: %v", err)
	}
	if artifacts, err := reopenedCore.ListArtifacts(ctx); err != nil || len(artifacts) != 1 {
		t.Errorf("artifacts after reopen = %+v (err=%v), want 1", artifacts, err)
	}
}
