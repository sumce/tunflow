//go:build integration

package integration

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/sumce/tunflow/internal/core"
	"github.com/sumce/tunflow/internal/storage"
)

// TestRecoverLeavesUnownedFilesAlone runs the real startup recovery over a
// directory that mixes module-owned residue with user files. Only files that
// this module can prove it owns may be removed; everything else must remain
// byte-for-byte unchanged, including repeated recoveries.
func TestRecoverLeavesUnownedFilesAlone(t *testing.T) {
	ctx := testContext(t)
	dataDir := t.TempDir()
	store, err := storage.Open(ctx, filepath.Join(dataDir, storage.FileName))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer func() { _ = store.Close() }()
	coreStore, err := storage.NewCoreStore(store, dataDir)
	if err != nil {
		t.Fatalf("storage.NewCoreStore: %v", err)
	}

	const version = "v1.19.35"
	stagingDir := filepath.Join(dataDir, "cores", ".staging")
	if err := os.MkdirAll(stagingDir, 0o700); err != nil {
		t.Fatalf("mkdir staging: %v", err)
	}
	archDir := filepath.Join(dataDir, "cores", "artifacts", version, core.TargetOS, core.ArchAMD64)
	if err := os.MkdirAll(archDir, 0o700); err != nil {
		t.Fatalf("mkdir arch dir: %v", err)
	}

	ownedStaging := filepath.Join(stagingDir, "core-1234.tmp")
	if err := os.WriteFile(ownedStaging, []byte("stale staging"), 0o600); err != nil {
		t.Fatalf("write owned staging: %v", err)
	}
	keep := map[string][]byte{
		filepath.Join(stagingDir, "notes.txt"):                                 []byte("user notes"),
		filepath.Join(stagingDir, "private-backup.bak"):                        []byte("private backup"),
		filepath.Join(stagingDir, "core-notes.tmp"):                            []byte("not a generated staging name"),
		filepath.Join(archDir, "notes.txt"):                                    []byte("artifact notes"),
		filepath.Join(archDir, "hashes.json"):                                  []byte(`{"sha256":"keep"}`),
		filepath.Join(archDir, "unrelated.zip"):                                []byte("PK\x03\x04not-mihomo"),
		filepath.Join(archDir, "mihomo-linux-amd64-compatible-"+version+".gz"): []byte("not a gzip stream"),
	}
	for path, content := range keep {
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatalf("write kept file %s: %v", path, err)
		}
	}

	// A real, unregistered gzip archive with the resolver-accepted asset name
	// is module residue from a crash between rename and DB commit.
	orphan := newArchiveFixture(t, "v1.19.36", core.ArchAMD64)
	orphanDir := filepath.Join(dataDir, "cores", "artifacts", orphan.Version, core.TargetOS, orphan.Arch)
	if err := os.MkdirAll(orphanDir, 0o700); err != nil {
		t.Fatalf("mkdir orphan dir: %v", err)
	}
	orphanPath := filepath.Join(orphanDir, orphan.AssetName)
	if err := os.WriteFile(orphanPath, orphan.Data, 0o600); err != nil {
		t.Fatalf("write orphan archive: %v", err)
	}

	for attempt := 1; attempt <= 2; attempt++ {
		if err := coreStore.Recover(ctx); err != nil {
			t.Fatalf("Recover attempt %d: %v", attempt, err)
		}
		if _, err := os.Stat(ownedStaging); !os.IsNotExist(err) {
			t.Errorf("attempt %d: owned staging file still exists (err=%v)", attempt, err)
		}
		if _, err := os.Stat(orphanPath); !os.IsNotExist(err) {
			t.Errorf("attempt %d: owned orphan gzip still exists (err=%v)", attempt, err)
		}
		for path, want := range keep {
			got, err := os.ReadFile(path)
			if err != nil {
				t.Errorf("attempt %d: kept file %s was removed: %v", attempt, path, err)
				continue
			}
			if !bytes.Equal(got, want) {
				t.Errorf("attempt %d: kept file %s changed: got %q want %q", attempt, path, got, want)
			}
		}
	}
}
