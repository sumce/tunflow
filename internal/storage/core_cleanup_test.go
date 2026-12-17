package storage

import (
	"bytes"
	"compress/gzip"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sumce/tunflow/internal/core"
)

// testSupportedAssetName returns an asset name the Resolver accepts for arch
// and version: the compatible build for amd64 and the only arm64 asset.
func testSupportedAssetName(arch, version string) string {
	if arch == core.ArchAMD64 {
		return "mihomo-linux-amd64-compatible-" + version + ".gz"
	}
	return "mihomo-linux-arm64-" + version + ".gz"
}

// testGzipContent builds a valid single-member gzip stream with a small
// recognizable payload.
func testGzipContent(t *testing.T, payload string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := gzip.NewWriter(&buffer)
	if _, err := writer.Write([]byte(payload)); err != nil {
		t.Fatalf("write gzip payload: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close gzip writer: %v", err)
	}
	return buffer.Bytes()
}

func writeCleanupTestFile(t *testing.T, path string, content []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("MkdirAll(%q): %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatalf("write %q: %v", path, err)
	}
}

func assertCleanupTestFilesUnchanged(t *testing.T, expected map[string][]byte) {
	t.Helper()
	for path, content := range expected {
		got, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("expected file %q was removed or unreadable: %v", path, err)
			continue
		}
		if !bytes.Equal(got, content) {
			t.Errorf("file %q content changed: got %q, want %q", path, got, content)
		}
	}
}

func TestIsOwnedStagingFileName(t *testing.T) {
	for _, name := range []string{
		"core-0.tmp",
		"core-123.tmp",
		"core-4294967295.tmp",
	} {
		if !isOwnedStagingFileName(name) {
			t.Errorf("isOwnedStagingFileName(%q) = false, want true", name)
		}
	}
	for _, name := range []string{
		"",
		"notes.txt",
		"core-.tmp",
		"core-notes.tmp",
		"core-123.tmp.bak",
		"core-123.TMP",
		"core-123.tmp ",
		"core--1.tmp",
		"core-12a.tmp",
		"core-00.tmp",
		"core-0123.tmp",
		"core-0000000000.tmp",
		"core-4294967296.tmp",
		"core-9999999999.tmp",
		"core-42949672950.tmp",
		"CORE-123.tmp",
		"xcore-123.tmp",
		"core-123.tmp/extra",
		"../core-123.tmp",
	} {
		if isOwnedStagingFileName(name) {
			t.Errorf("isOwnedStagingFileName(%q) = true, want false", name)
		}
	}
}

func TestRecoverRemovesOnlyGeneratedStagingFiles(t *testing.T) {
	ctx := testContext(t)
	cs, _, _ := newTestCoreStore(t)

	owned := filepath.Join(cs.stagingDir, "core-123.tmp")
	writeCleanupTestFile(t, owned, []byte("partial download"))

	preserved := map[string][]byte{
		filepath.Join(cs.stagingDir, "core-notes.tmp"):             []byte("notes named like staging"),
		filepath.Join(cs.stagingDir, "core-.tmp"):                  []byte("empty random part"),
		filepath.Join(cs.stagingDir, "notes.txt"):                  []byte("user notes"),
		filepath.Join(cs.stagingDir, "private-backup.bak"):         []byte("private backup"),
		filepath.Join(cs.stagingDir, "core-456.tmp.bak"):           []byte("backup of staging file"),
		filepath.Join(cs.stagingDir, "nested", "core-456.tmp"):     []byte("nested staging name"),
		filepath.Join(cs.stagingDir, "core-888.tmp", "inside.txt"): []byte("directory named like staging"),
	}
	for path, content := range preserved {
		writeCleanupTestFile(t, path, content)
	}

	linkPath := ""
	linkTarget := ""
	if err := func() error {
		linkTarget = filepath.Join(t.TempDir(), "target.dat")
		if err := os.WriteFile(linkTarget, []byte("link target"), 0o600); err != nil {
			return err
		}
		linkPath = filepath.Join(cs.stagingDir, "core-777.tmp")
		return os.Symlink(linkTarget, linkPath)
	}(); err != nil {
		linkPath = ""
		t.Logf("cannot create symlink on this host, skipping symlink staging case: %v", err)
	}

	for i := 0; i < 2; i++ {
		if err := cs.Recover(ctx); err != nil {
			t.Fatalf("Recover() run %d: %v", i+1, err)
		}
		if _, err := os.Lstat(owned); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("owned staging file still exists after Recover run %d: %v", i+1, err)
		}
		if _, err := os.Stat(cs.stagingDir); err != nil {
			t.Errorf("staging directory was removed by Recover: %v", err)
		}
		if linkPath != "" {
			if info, err := os.Lstat(linkPath); err != nil {
				t.Errorf("symlinked staging entry %q was removed: %v", linkPath, err)
			} else if info.Mode()&os.ModeSymlink == 0 {
				t.Errorf("staging entry %q is no longer a symlink: %v", linkPath, info.Mode())
			}
			if got, err := os.ReadFile(linkTarget); err != nil || string(got) != "link target" {
				t.Errorf("symlink target after Recover = (%q, %v), want unchanged", got, err)
			}
		}
		assertCleanupTestFilesUnchanged(t, preserved)
	}
}

func TestDiscardStagingRejectsUnownedNames(t *testing.T) {
	cs, _, _ := newTestCoreStore(t)

	// A generated name is accepted, both when present and when already gone.
	owned := filepath.Join(cs.stagingDir, "core-123.tmp")
	writeCleanupTestFile(t, owned, []byte("partial"))
	if err := cs.DiscardStaging(owned); err != nil {
		t.Fatalf("DiscardStaging(generated name): %v", err)
	}
	if _, err := os.Lstat(owned); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("generated staging file still exists after DiscardStaging: %v", err)
	}
	if err := cs.DiscardStaging(filepath.Join(cs.stagingDir, "core-456.tmp")); err != nil {
		t.Errorf("DiscardStaging(missing generated name) = %v, want nil", err)
	}

	// User files and non-generated names inside the staging directory are
	// rejected and left byte-for-byte intact.
	unowned := map[string][]byte{
		"notes.txt":        []byte("notes"),
		"core-notes.tmp":   []byte("looks like staging but is not"),
		"core-.tmp":        []byte("no random digits"),
		"core-123.tmp.bak": []byte("backup"),
		"core-321.TMP":     []byte("wrong case"),
	}
	for name, content := range unowned {
		path := filepath.Join(cs.stagingDir, name)
		writeCleanupTestFile(t, path, content)
		if err := cs.DiscardStaging(path); err == nil {
			t.Errorf("DiscardStaging(%q) succeeded, want error", name)
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("unowned staging entry %q was removed: %v", name, err)
		} else if !bytes.Equal(got, content) {
			t.Errorf("unowned staging entry %q content changed", name)
		}
	}

	// A directory with a generated-looking name is not a staging file.
	dir := filepath.Join(cs.stagingDir, "core-789.tmp")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatalf("Mkdir(%q): %v", dir, err)
	}
	if err := cs.DiscardStaging(dir); err == nil {
		t.Error("DiscardStaging() accepted a directory")
	}
	if _, err := os.Stat(dir); err != nil {
		t.Errorf("directory was removed by DiscardStaging: %v", err)
	}

	// Lexical traversal and external paths are rejected and never delete the
	// file they point at.
	traversalTarget := filepath.Join(cs.coresDir, "escape.tmp")
	writeCleanupTestFile(t, traversalTarget, []byte("keep"))
	if err := cs.DiscardStaging(filepath.Join(cs.stagingDir, "..", "escape.tmp")); err == nil {
		t.Error("DiscardStaging() accepted a traversal path")
	}
	if got, err := os.ReadFile(traversalTarget); err != nil || string(got) != "keep" {
		t.Errorf("traversal target after DiscardStaging = (%q, %v), want unchanged", got, err)
	}
	outside := filepath.Join(t.TempDir(), "core-123.tmp")
	writeCleanupTestFile(t, outside, []byte("outside"))
	if err := cs.DiscardStaging(outside); err == nil {
		t.Error("DiscardStaging() accepted a path outside the staging directory")
	}
	if got, err := os.ReadFile(outside); err != nil || string(got) != "outside" {
		t.Errorf("outside file after DiscardStaging = (%q, %v), want unchanged", got, err)
	}
}

func TestRecoverOwnedArtifactOrphans(t *testing.T) {
	ctx := testContext(t)
	cs, _, _ := newTestCoreStore(t)
	base := testBaseTime()
	version := "v1.19.35"
	archDir := filepath.Join(cs.artifactsDir, version, core.TargetOS, core.ArchAMD64)

	// A valid registered artifact whose recorded name is not a current
	// Resolver-supported asset name must still be preserved.
	registeredContent := []byte("registered archive bytes")
	registered := testArtifact(version, core.ArchAMD64, testAssetName(core.ArchAMD64, version), registeredContent, base)
	stageAndCommit(t, ctx, cs, registered, registeredContent)
	registeredPath := filepath.Join(archDir, registered.AssetName)

	// A registered artifact whose file is corrupt is still owned by its DB
	// record and removed by the verification path.
	corruptVersion := "v1.19.36"
	corruptContent := testGzipContent(t, "registered before corruption")
	corruptName := testSupportedAssetName(core.ArchAMD64, corruptVersion)
	corrupt := testArtifact(corruptVersion, core.ArchAMD64, corruptName, corruptContent, base.Add(time.Minute))
	stageAndCommit(t, ctx, cs, corrupt, corruptContent)
	corruptPath := filepath.Join(cs.artifactsDir, corruptVersion, core.TargetOS, core.ArchAMD64, corruptName)
	if err := os.WriteFile(corruptPath, []byte("corrupt"), 0o600); err != nil {
		t.Fatalf("corrupt artifact file: %v", err)
	}

	// A real unregistered orphan in the strict managed layout: supported asset
	// name for this exact version/architecture with valid gzip content.
	orphanName := testSupportedAssetName(core.ArchAMD64, version)
	orphanPath := filepath.Join(archDir, orphanName)
	writeCleanupTestFile(t, orphanPath, testGzipContent(t, "interrupted commit residue"))

	// Everything below must survive Recover unchanged.
	preserved := map[string][]byte{
		// Same directory, supported name but not gzip content.
		filepath.Join(archDir, "mihomo-linux-amd64-v1-"+version+".gz"): []byte("not a gzip archive"),
		// Same directory, arbitrary names.
		filepath.Join(archDir, "notes.txt"):            []byte("notes"),
		filepath.Join(archDir, "hashes.json"):          []byte("{}\n"),
		filepath.Join(archDir, "unrelated.zip"):        []byte("PK\x03\x04 not really a zip"),
		filepath.Join(archDir, "hashes.v1.19.35.bak"):  []byte("backup"),
		filepath.Join(archDir, "extra-"+version+".gz"): testGzipContent(t, "arbitrary gzip name"),
		// Supported asset name but for another architecture.
		filepath.Join(archDir, "mihomo-linux-arm64-"+version+".gz"): testGzipContent(t, "arm64 asset in amd64 directory"),
		// Supported asset name but for another version.
		filepath.Join(archDir, "mihomo-linux-amd64-compatible-v1.19.34.gz"): testGzipContent(t, "wrong version asset"),
		// Wrong platform directory.
		filepath.Join(cs.artifactsDir, version, "darwin", core.ArchAMD64, testSupportedAssetName(core.ArchAMD64, version)): testGzipContent(t, "wrong os"),
		// Wrong version directory name.
		filepath.Join(cs.artifactsDir, "not-a-version", core.TargetOS, core.ArchAMD64, testSupportedAssetName(core.ArchAMD64, version)): testGzipContent(t, "invalid version directory"),
		// Another valid version directory with files not owned for it.
		filepath.Join(cs.artifactsDir, corruptVersion, core.TargetOS, core.ArchAMD64, "notes.txt"):                                 []byte("notes in other version"),
		filepath.Join(cs.artifactsDir, corruptVersion, core.TargetOS, core.ArchAMD64, "mihomo-linux-amd64-compatible-v1.19.35.gz"): testGzipContent(t, "asset of another version"),
		// File outside the managed layout.
		filepath.Join(cs.artifactsDir, "notes.txt"): []byte("root notes"),
		// A directory where an asset file would be, with content inside.
		filepath.Join(cs.artifactsDir, "v1.19.38", core.TargetOS, core.ArchAMD64, testSupportedAssetName(core.ArchAMD64, "v1.19.38"), "keep.txt"): []byte("keep inside asset-named directory"),
	}
	for path, content := range preserved {
		writeCleanupTestFile(t, path, content)
	}
	preserved[registeredPath] = registeredContent

	for i := 0; i < 2; i++ {
		if err := cs.Recover(ctx); err != nil {
			t.Fatalf("Recover() run %d: %v", i+1, err)
		}
		if _, err := os.Lstat(orphanPath); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("owned orphan artifact still exists after Recover run %d: %v", i+1, err)
		}
		if _, err := os.Lstat(corruptPath); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("corrupt registered artifact still exists after Recover run %d: %v", i+1, err)
		}
		assertCleanupTestFilesUnchanged(t, preserved)
		if rows := countRows(t, ctx, cs.db, `SELECT COUNT(*) FROM core_artifacts`); rows != 1 {
			t.Errorf("core_artifacts rows after Recover run %d = %d, want 1", i+1, rows)
		}
	}

	got, ok, err := cs.GetArtifact(ctx, version, core.ArchAMD64)
	if err != nil || !ok {
		t.Fatalf("GetArtifact(%s) after Recover = (ok=%v, err=%v), want valid", version, ok, err)
	}
	if got.AssetName != registered.AssetName {
		t.Errorf("GetArtifact(%s).AssetName = %q, want %q", version, got.AssetName, registered.AssetName)
	}
	if _, ok, err := cs.GetArtifact(ctx, corruptVersion, core.ArchAMD64); err != nil || ok {
		t.Errorf("GetArtifact(%s) after Recover = (ok=%v, err=%v), want (false, nil)", corruptVersion, ok, err)
	}
}

func TestRecoverDoesNotRemoveSymlinkedArtifactCandidate(t *testing.T) {
	ctx := testContext(t)
	cs, _, _ := newTestCoreStore(t)
	version := "v1.19.35"
	name := testSupportedAssetName(core.ArchAMD64, version)

	externalDir := t.TempDir()
	external := filepath.Join(externalDir, name)
	if err := os.WriteFile(external, testGzipContent(t, "external archived data"), 0o600); err != nil {
		t.Fatalf("write external file: %v", err)
	}
	link := filepath.Join(cs.artifactsDir, version, core.TargetOS, core.ArchAMD64, name)
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.Symlink(external, link); err != nil {
		t.Skipf("cannot create symlink on this host: %v", err)
	}

	if err := cs.Recover(ctx); err != nil {
		t.Fatalf("Recover(): %v", err)
	}
	if info, err := os.Lstat(link); err != nil {
		t.Errorf("symlinked artifact candidate was removed: %v", err)
	} else if info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("artifact candidate %q is no longer a symlink", link)
	}
	if _, err := os.Lstat(external); err != nil {
		t.Errorf("external symlink target was removed: %v", err)
	}
	if rows := countRows(t, ctx, cs.db, `SELECT COUNT(*) FROM core_artifacts`); rows != 0 {
		t.Errorf("core_artifacts rows = %d, want 0", rows)
	}
}
