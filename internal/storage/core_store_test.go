package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/sumce/tunflow/internal/core"
)

// newTestCoreStore opens a migrated SQLite store in a fresh temporary data
// directory and builds a CoreStore rooted in that directory. The default
// free-space probe is replaced with a constant so tests never depend on the
// host disk; tests that exercise the probe replace cs.freeSpace themselves.
func newTestCoreStore(t *testing.T) (*CoreStore, *Store, string) {
	t.Helper()
	dataDir := t.TempDir()
	store, err := Open(testContext(t), filepath.Join(dataDir, FileName))
	if err != nil {
		t.Fatalf("Open(): %v", err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("Close(): %v", err)
		}
	})
	cs, err := NewCoreStore(store, dataDir)
	if err != nil {
		t.Fatalf("NewCoreStore(): %v", err)
	}
	cs.freeSpace = func(string) (uint64, error) { return 1 << 40, nil }
	return cs, store, dataDir
}

func testBaseTime() time.Time {
	return time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
}

func testAssetName(arch, version string) string {
	return "mihomo-linux-" + arch + "-" + version + ".gz"
}

// testActiveTask builds a valid active task.
func testActiveTask(id string, created time.Time, state core.TaskState) core.DownloadTask {
	task := core.DownloadTask{
		ID:         id,
		Version:    "v1.19.35",
		OS:         "linux",
		Arch:       "amd64",
		AssetName:  "mihomo-linux-amd64-compatible-v1.19.35.gz",
		State:      state,
		CreatedAt:  created,
		UpdatedAt:  created,
		BytesTotal: nil,
	}
	return task
}

// testTerminalTask builds a valid terminal task.
func testTerminalTask(id string, created time.Time, state core.TaskState) core.DownloadTask {
	task := testActiveTask(id, created, state)
	completed := created.Add(time.Second)
	task.UpdatedAt = completed
	task.CompletedAt = &completed
	if state == core.TaskFailed {
		task.ErrorCode = core.TaskErrorDownloadFailed
	}
	return task
}

// testArtifact builds an Artifact whose SHA-256 and size match content.
func testArtifact(version, arch, assetName string, content []byte, downloadedAt time.Time) core.Artifact {
	sum := sha256.Sum256(content)
	return core.Artifact{
		Version:      version,
		OS:           "linux",
		Arch:         arch,
		AssetName:    assetName,
		SizeBytes:    int64(len(content)),
		SHA256:       hex.EncodeToString(sum[:]),
		DownloadedAt: downloadedAt,
	}
}

// writeStaging prepares a staging file and writes content into it.
func writeStaging(t *testing.T, ctx context.Context, cs *CoreStore, artifact core.Artifact, content []byte) string {
	t.Helper()
	path, err := cs.PrepareStaging(ctx, artifact.Version, artifact.Arch, artifact.AssetName, int64(len(content)))
	if err != nil {
		t.Fatalf("PrepareStaging(): %v", err)
	}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatalf("write staging file: %v", err)
	}
	return path
}

// stageAndCommit writes content to a staging file and commits it.
func stageAndCommit(t *testing.T, ctx context.Context, cs *CoreStore, artifact core.Artifact, content []byte) {
	t.Helper()
	path := writeStaging(t, ctx, cs, artifact, content)
	if err := cs.CommitArtifact(ctx, path, artifact); err != nil {
		t.Fatalf("CommitArtifact(): %v", err)
	}
}

func countRows(t *testing.T, ctx context.Context, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var count int
	if err := db.QueryRowContext(ctx, query, args...).Scan(&count); err != nil {
		t.Fatalf("count query %q: %v", query, err)
	}
	return count
}

func TestCoreStoreMigrationFromV1PreservesData(t *testing.T) {
	ctx := testContext(t)
	dataDir := t.TempDir()
	dbPath := filepath.Join(dataDir, FileName)

	raw, err := sql.Open(driverName, dbPath)
	if err != nil {
		t.Fatalf("open raw database: %v", err)
	}
	v1Statements := []string{
		`CREATE TABLE schema_migrations (
			version    INTEGER PRIMARY KEY,
			name       TEXT NOT NULL,
			applied_at TEXT NOT NULL
		)`,
		`CREATE TABLE settings (
			key        TEXT PRIMARY KEY,
			value      TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`INSERT INTO schema_migrations (version, name, applied_at) VALUES (1, 'initial schema', '2026-12-17T20:00:00Z')`,
		`INSERT INTO settings (key, value, updated_at) VALUES ('ui.theme', 'dark', '2026-12-17T20:00:00Z')`,
	}
	for _, statement := range v1Statements {
		if _, err := raw.ExecContext(ctx, statement); err != nil {
			_ = raw.Close()
			t.Fatalf("seed v1 database: %v", err)
		}
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("close raw database: %v", err)
	}

	store, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open() v1 database: %v", err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("Close(): %v", err)
		}
	})

	version, err := store.SchemaVersion(ctx)
	if err != nil {
		t.Fatalf("SchemaVersion(): %v", err)
	}
	if version != latestSchemaVersion() {
		t.Fatalf("SchemaVersion() = %d, want %d", version, latestSchemaVersion())
	}

	value, ok, err := store.GetSetting(ctx, "ui.theme")
	if err != nil {
		t.Fatalf("GetSetting(ui.theme): %v", err)
	}
	if !ok || value != "dark" {
		t.Errorf("GetSetting(ui.theme) = (%q, %v), want (\"dark\", true)", value, ok)
	}

	var v1AppliedAt string
	if err := store.DB().QueryRowContext(ctx,
		`SELECT applied_at FROM schema_migrations WHERE version = 1`).Scan(&v1AppliedAt); err != nil {
		t.Fatalf("read migration 1: %v", err)
	}
	if v1AppliedAt != "2026-12-17T20:00:00Z" {
		t.Errorf("migration 1 applied_at changed to %q", v1AppliedAt)
	}
	var v2Name, v2AppliedAt string
	if err := store.DB().QueryRowContext(ctx,
		`SELECT name, applied_at FROM schema_migrations WHERE version = 2`).Scan(&v2Name, &v2AppliedAt); err != nil {
		t.Fatalf("read migration 2: %v", err)
	}
	if v2Name != "core download tasks and artifacts" {
		t.Errorf("migration 2 name = %q, want %q", v2Name, "core download tasks and artifacts")
	}
	parsed, err := time.Parse(time.RFC3339, v2AppliedAt)
	if err != nil {
		t.Errorf("migration 2 applied_at %q is not RFC3339: %v", v2AppliedAt, err)
	} else if _, offset := parsed.Zone(); offset != 0 {
		t.Errorf("migration 2 applied_at %q is not UTC", v2AppliedAt)
	}

	for _, table := range []string{"core_downloads", "core_artifacts"} {
		var name string
		if err := store.DB().QueryRowContext(ctx,
			`SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&name); err != nil {
			t.Errorf("expected table %q after upgrade: %v", table, err)
		}
	}

	// Repeated Migrate calls stay idempotent and keep the data.
	for i := 0; i < 2; i++ {
		if err := store.Migrate(ctx); err != nil {
			t.Fatalf("Migrate() call %d: %v", i+2, err)
		}
	}
	if rows := countRows(t, ctx, store.DB(), `SELECT COUNT(*) FROM schema_migrations`); rows != latestSchemaVersion() {
		t.Errorf("schema_migrations rows = %d, want %d", rows, latestSchemaVersion())
	}
	value, ok, err = store.GetSetting(ctx, "ui.theme")
	if err != nil || !ok || value != "dark" {
		t.Errorf("setting after repeated migrations = (%q, %v, %v), want (\"dark\", true, nil)", value, ok, err)
	}

	// The upgraded database works for the new core tables.
	cs, err := NewCoreStore(store, dataDir)
	if err != nil {
		t.Fatalf("NewCoreStore() on upgraded database: %v", err)
	}
	task := testActiveTask("upgrade-task", testBaseTime(), core.TaskDownloading)
	if err := cs.SaveTask(ctx, task); err != nil {
		t.Fatalf("SaveTask() on upgraded database: %v", err)
	}
	got, found, err := cs.GetTask(ctx, task.ID)
	if err != nil || !found {
		t.Fatalf("GetTask() on upgraded database = (%v, %v), want found", found, err)
	}
	if got.State != core.TaskDownloading {
		t.Errorf("task state = %q, want %q", got.State, core.TaskDownloading)
	}
}

func TestNewCoreStoreValidation(t *testing.T) {
	ctx := testContext(t)

	t.Run("nil store", func(t *testing.T) {
		if cs, err := NewCoreStore(nil, t.TempDir()); err == nil {
			t.Fatalf("NewCoreStore(nil) = %+v, want error", cs)
		}
	})

	t.Run("empty data directory", func(t *testing.T) {
		store, _ := openTestStore(t)
		if cs, err := NewCoreStore(store, "   "); err == nil {
			t.Fatalf("NewCoreStore(empty) = %+v, want error", cs)
		}
	})

	t.Run("closed store", func(t *testing.T) {
		store, _ := openTestStore(t)
		if err := store.Close(); err != nil {
			t.Fatalf("Close(): %v", err)
		}
		if cs, err := NewCoreStore(store, t.TempDir()); err == nil {
			t.Fatalf("NewCoreStore(closed store) = %+v, want error", cs)
		}
	})

	t.Run("data directory is a file", func(t *testing.T) {
		dir := t.TempDir()
		filePath := filepath.Join(dir, "not-a-directory")
		if err := os.WriteFile(filePath, []byte("x"), 0o600); err != nil {
			t.Fatalf("write file: %v", err)
		}
		store, err := Open(ctx, filepath.Join(dir, FileName))
		if err != nil {
			t.Fatalf("Open(): %v", err)
		}
		t.Cleanup(func() {
			_ = store.Close()
		})
		if cs, err := NewCoreStore(store, filePath); err == nil {
			t.Fatalf("NewCoreStore(file) = %+v, want error", cs)
		}
	})
}

func TestCoreStoreDirectoryLayout(t *testing.T) {
	cs, _, dataDir := newTestCoreStore(t)

	wantStaging := filepath.Join(dataDir, "cores", ".staging")
	wantArtifacts := filepath.Join(dataDir, "cores", "artifacts")
	if cs.stagingDir != wantStaging {
		t.Errorf("stagingDir = %q, want %q", cs.stagingDir, wantStaging)
	}
	if cs.artifactsDir != wantArtifacts {
		t.Errorf("artifactsDir = %q, want %q", cs.artifactsDir, wantArtifacts)
	}
	// Staging must live on the same filesystem as the final artifact
	// directory: both are direct children of <data-dir>/cores.
	if filepath.Dir(cs.stagingDir) != filepath.Dir(cs.artifactsDir) {
		t.Errorf("staging dir %q and artifact dir %q are not siblings", cs.stagingDir, cs.artifactsDir)
	}
	for _, dir := range []string{
		filepath.Join(dataDir, "cores"),
		cs.stagingDir,
		cs.artifactsDir,
	} {
		info, err := os.Lstat(dir)
		if err != nil {
			t.Fatalf("Lstat(%q): %v", dir, err)
		}
		if !info.IsDir() {
			t.Errorf("%q is not a directory", dir)
		}
		if runtime.GOOS != "windows" {
			if perm := info.Mode().Perm(); perm != 0o700 {
				t.Errorf("%q mode = %#o, want 0700", dir, perm)
			}
		}
	}
}

func TestRequiredFreeBytes(t *testing.T) {
	const mib = int64(1 << 20)
	cases := []struct {
		name     string
		expected int64
		want     uint64
	}{
		{"tiny archive", 1, 1 + uint64(4*mib)},
		{"four MiB archive uses minimum margin", 4 * mib, uint64(8 * mib)},
		{"eighty MiB archive uses minimum margin", 80 * mib, uint64(84 * mib)},
		{"percentage margin rounds up", 81 * mib, uint64(81*mib) + uint64((81*mib+19)/20)},
		{"hundred MiB archive uses five percent", 100 * mib, uint64(105 * mib)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := requiredFreeBytes(tc.expected)
			if err != nil {
				t.Fatalf("requiredFreeBytes(%d): %v", tc.expected, err)
			}
			if got != tc.want {
				t.Errorf("requiredFreeBytes(%d) = %d, want %d", tc.expected, got, tc.want)
			}
		})
	}
	for _, invalid := range []int64{0, -1, -1 << 30} {
		if _, err := requiredFreeBytes(invalid); err == nil {
			t.Errorf("requiredFreeBytes(%d) succeeded, want error", invalid)
		}
	}
}

func TestPlatformFreeSpaceProbe(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		t.Skip("free-space probe is only implemented on linux and windows")
	}
	if _, err := platformFreeSpace(t.TempDir()); err != nil {
		t.Fatalf("platformFreeSpace(tempdir): %v", err)
	}
}

// TestWriteStagingHelper sanity-checks shared test fixtures so failures in
// other tests point at the fixture rather than the implementation.
func TestWriteStagingHelper(t *testing.T) {
	ctx := testContext(t)
	cs, _, _ := newTestCoreStore(t)
	content := []byte("fixture")
	artifact := testArtifact("v1.19.35", "amd64", testAssetName("amd64", "v1.19.35"), content, testBaseTime())
	path := writeStaging(t, ctx, cs, artifact, content)
	if filepath.Dir(path) != cs.stagingDir {
		t.Fatalf("staging path %q is not inside %q", path, cs.stagingDir)
	}
	if err := cs.DiscardStaging(path); err != nil {
		t.Fatalf("DiscardStaging(): %v", err)
	}
}
