package storage

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sumce/tunflow/internal/core"
)

func TestRecoverCleansResidueAndKeepsValidArtifacts(t *testing.T) {
	ctx := testContext(t)
	cs, _, _ := newTestCoreStore(t)
	base := testBaseTime()

	commit := func(version string, offset time.Duration) (core.Artifact, []byte, string) {
		content := []byte("content-" + version)
		asset := testAssetName("amd64", version)
		artifact := testArtifact(version, "amd64", asset, content, base.Add(offset))
		stageAndCommit(t, ctx, cs, artifact, content)
		return artifact, content, finalArtifactPath(t, cs, version, "amd64", asset)
	}

	// Healthy artifacts that must survive.
	healthyA, contentA, pathA := commit("v1.0.0", 0)
	healthyB, contentB, pathB := commit("v1.0.1", time.Minute)

	// A recorded artifact whose file is corrupted with the same size.
	_, _, corruptPath := commit("v1.0.2", 2*time.Minute)
	if err := os.WriteFile(corruptPath, []byte(strings.Repeat("x", len([]byte("content-v1.0.2")))), 0o600); err != nil {
		t.Fatalf("corrupt artifact: %v", err)
	}
	// A recorded artifact whose file is missing.
	_, _, missingPath := commit("v1.0.3", 3*time.Minute)
	if err := os.Remove(missingPath); err != nil {
		t.Fatalf("remove artifact: %v", err)
	}

	// Extra unregistered file for a version that already has a valid record.
	// It must carry the strict Resolver-supported asset name for that version
	// and architecture and valid gzip content to be recognized as an
	// interrupted-commit residue. The recorded artifact for v1.0.0 uses a
	// non-canonical name, so the supported name is unregistered and removable.
	extraForHealthy := filepath.Join(cs.artifactsDir, "v1.0.0", "linux", "amd64", testSupportedAssetName("amd64", "v1.0.0"))
	if err := os.WriteFile(extraForHealthy, testGzipContent(t, "orphan-v1.0.0"), 0o600); err != nil {
		t.Fatalf("write extra artifact: %v", err)
	}

	// Orphan files in managed layout (crash between rename and DB commit).
	orphanAmd64 := filepath.Join(cs.artifactsDir, "v1.0.5", "linux", "amd64", testSupportedAssetName("amd64", "v1.0.5"))
	orphanArm64 := filepath.Join(cs.artifactsDir, "v1.0.6", "linux", "arm64", testAssetName("arm64", "v1.0.6"))
	for _, orphan := range []struct {
		path    string
		payload string
	}{
		{orphanAmd64, "orphan-amd64"},
		{orphanArm64, "orphan-arm64"},
	} {
		path := orphan.path
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatalf("MkdirAll(%q): %v", filepath.Dir(path), err)
		}
		if err := os.WriteFile(path, testGzipContent(t, orphan.payload), 0o600); err != nil {
			t.Fatalf("write orphan: %v", err)
		}
	}

	// Files outside the managed layout or naming must not be touched.
	unrelatedRootFile := filepath.Join(cs.artifactsDir, "notes.txt")
	unrelatedVersion := filepath.Join(cs.artifactsDir, "not-a-version", "linux", "amd64", "foo.gz")
	unrelatedOS := filepath.Join(cs.artifactsDir, "v1.0.7", "darwin", "amd64", "foo.gz")
	unrelatedAssetName := filepath.Join(cs.artifactsDir, "v1.0.8", "linux", "amd64", ".hidden")
	unrelated := []string{unrelatedRootFile, unrelatedVersion, unrelatedOS, unrelatedAssetName}
	for _, path := range unrelated {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatalf("MkdirAll(%q): %v", filepath.Dir(path), err)
		}
		if err := os.WriteFile(path, []byte("keep"), 0o600); err != nil {
			t.Fatalf("write unrelated file: %v", err)
		}
	}

	// Leftover staging file from an interrupted download.
	residueArtifact := testArtifact("v1.0.4", "amd64", testAssetName("amd64", "v1.0.4"), []byte("partial"), base)
	stagingResidue := writeStaging(t, ctx, cs, residueArtifact, []byte("partial"))

	if err := cs.Recover(ctx); err != nil {
		t.Fatalf("Recover(): %v", err)
	}

	if _, err := os.Lstat(stagingResidue); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("staging residue still exists after Recover: %v", err)
	}
	if _, err := os.Stat(cs.stagingDir); err != nil {
		t.Errorf("staging directory was removed by Recover: %v", err)
	}
	if _, err := os.Lstat(corruptPath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("corrupt artifact file still exists after Recover: %v", err)
	}
	for _, path := range []string{orphanAmd64, orphanArm64, extraForHealthy} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("orphan artifact %q still exists after Recover: %v", path, err)
		}
	}
	for _, path := range unrelated {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("unrelated file %q was touched by Recover: %v", path, err)
		}
	}

	// Both healthy artifacts remain valid and unchanged.
	for _, want := range []struct {
		artifact core.Artifact
		content  []byte
		path     string
	}{
		{healthyA, contentA, pathA},
		{healthyB, contentB, pathB},
	} {
		got, ok, err := cs.GetArtifact(ctx, want.artifact.Version, want.artifact.Arch)
		if err != nil || !ok {
			t.Errorf("GetArtifact(%s) after Recover = (ok=%v, err=%v), want valid", want.artifact.Version, ok, err)
			continue
		}
		if !reflect.DeepEqual(got, want.artifact) {
			t.Errorf("GetArtifact(%s) = %+v, want %+v", want.artifact.Version, got, want.artifact)
		}
		stored, err := os.ReadFile(want.path)
		if err != nil {
			t.Errorf("ReadFile(%q): %v", want.path, err)
		} else if string(stored) != string(want.content) {
			t.Errorf("healthy artifact %q content changed", want.path)
		}
	}
	for _, version := range []string{"v1.0.2", "v1.0.3"} {
		if _, ok, err := cs.GetArtifact(ctx, version, "amd64"); err != nil || ok {
			t.Errorf("GetArtifact(%s) after Recover = (ok=%v, err=%v), want (false, nil)", version, ok, err)
		}
	}
	if rows := countRows(t, ctx, cs.db, `SELECT COUNT(*) FROM core_artifacts`); rows != 2 {
		t.Errorf("core_artifacts rows after Recover = %d, want 2", rows)
	}

	list, err := cs.ListArtifacts(ctx)
	if err != nil {
		t.Fatalf("ListArtifacts() after Recover: %v", err)
	}
	if len(list) != 2 || list[0].Version != "v1.0.1" || list[1].Version != "v1.0.0" {
		t.Errorf("ListArtifacts() after Recover = %+v, want v1.0.1 then v1.0.0", list)
	}

	// Recover is idempotent.
	if err := cs.Recover(ctx); err != nil {
		t.Fatalf("second Recover(): %v", err)
	}
	if rows := countRows(t, ctx, cs.db, `SELECT COUNT(*) FROM core_artifacts`); rows != 2 {
		t.Errorf("core_artifacts rows after second Recover = %d, want 2", rows)
	}
	list, err = cs.ListArtifacts(ctx)
	if err != nil {
		t.Fatalf("ListArtifacts() after second Recover: %v", err)
	}
	if len(list) != 2 || list[0].Version != "v1.0.1" || list[1].Version != "v1.0.0" {
		t.Errorf("ListArtifacts() after second Recover = %+v, want v1.0.1 then v1.0.0", list)
	}
	for _, path := range []string{pathA, pathB} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("valid artifact %q disappeared after second Recover: %v", path, err)
		}
	}
}

func TestRecoverDoesNotFollowSymlinkedDirectories(t *testing.T) {
	ctx := testContext(t)
	cs, _, _ := newTestCoreStore(t)

	externalDir := t.TempDir()
	externalFile := filepath.Join(externalDir, testAssetName("amd64", "v1.0.0"))
	if err := os.WriteFile(externalFile, []byte("external"), 0o600); err != nil {
		t.Fatalf("write external file: %v", err)
	}

	archDir := filepath.Join(cs.artifactsDir, "v1.0.0", "linux", "amd64")
	if err := os.MkdirAll(filepath.Dir(archDir), 0o700); err != nil {
		t.Fatalf("MkdirAll(): %v", err)
	}
	if err := os.Symlink(externalDir, archDir); err != nil {
		t.Skipf("cannot create symlink on this host: %v", err)
	}

	if err := cs.Recover(ctx); err != nil {
		t.Fatalf("Recover(): %v", err)
	}
	if _, err := os.Stat(externalFile); err != nil {
		t.Errorf("Recover followed a symlinked directory and removed an external file: %v", err)
	}
	if _, err := os.Lstat(archDir); err != nil {
		t.Errorf("Recover removed the symlinked directory entry: %v", err)
	}
}

func TestGetArtifactDoesNotFollowSymlinkedParent(t *testing.T) {
	ctx := testContext(t)
	cs, _, _ := newTestCoreStore(t)

	content := []byte("archive content")
	asset := testAssetName("amd64", "v1.0.0")
	artifact := testArtifact("v1.0.0", "amd64", asset, content, testBaseTime())
	stageAndCommit(t, ctx, cs, artifact, content)
	finalPath := finalArtifactPath(t, cs, "v1.0.0", "amd64", asset)

	archDir := filepath.Dir(finalPath)
	backupDir := filepath.Join(filepath.Dir(archDir), "amd64-moved")
	if err := os.Rename(archDir, backupDir); err != nil {
		t.Fatalf("rename arch dir: %v", err)
	}
	externalDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(externalDir, asset), content, 0o600); err != nil {
		t.Fatalf("write external artifact: %v", err)
	}
	if err := os.Symlink(externalDir, archDir); err != nil {
		t.Skipf("cannot create symlink on this host: %v", err)
	}

	if _, ok, err := cs.GetArtifact(ctx, "v1.0.0", "amd64"); err != nil || ok {
		t.Fatalf("GetArtifact() = (ok=%v, err=%v), want (false, nil) through a symlinked directory", ok, err)
	}
	if _, err := os.Stat(filepath.Join(externalDir, asset)); err != nil {
		t.Errorf("external file behind symlink was removed: %v", err)
	}
	if rows := countRows(t, ctx, cs.db, `SELECT COUNT(*) FROM core_artifacts`); rows != 0 {
		t.Errorf("core_artifacts rows after symlinked lookup = %d, want 0", rows)
	}
}

func TestCommitArtifactRejectsSymlinkedArtifactDirectory(t *testing.T) {
	ctx := testContext(t)
	cs, _, _ := newTestCoreStore(t)

	externalDir := t.TempDir()
	versionDir := filepath.Join(cs.artifactsDir, "v1.0.0")
	if err := os.Symlink(externalDir, versionDir); err != nil {
		t.Skipf("cannot create symlink on this host: %v", err)
	}
	content := []byte("archive content")
	asset := testAssetName("amd64", "v1.0.0")
	artifact := testArtifact("v1.0.0", "amd64", asset, content, testBaseTime())
	staging := writeStaging(t, ctx, cs, artifact, content)

	if err := cs.CommitArtifact(ctx, staging, artifact); err == nil {
		t.Fatal("CommitArtifact() wrote through a symlinked artifact directory")
	}
	if entries, err := os.ReadDir(externalDir); err != nil || len(entries) != 0 {
		t.Errorf("external directory contains %d entries after rejected commit (err=%v), want 0", len(entries), err)
	}
	if _, err := os.Lstat(staging); err != nil {
		t.Errorf("staging file was lost after rejected commit: %v", err)
	}
	if _, err := os.Stat(filepath.Join(versionDir, "linux")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("commit created files inside the symlinked directory: %v", err)
	}
	if err := cs.DiscardStaging(staging); err != nil {
		t.Fatalf("DiscardStaging(): %v", err)
	}
}

func TestCoreStoreRejectsSymlinkedCoresDirectory(t *testing.T) {
	ctx := testContext(t)
	cs, _, dataDir := newTestCoreStore(t)

	backup := filepath.Join(dataDir, "cores-backup")
	if err := os.Rename(cs.coresDir, backup); err != nil {
		t.Fatalf("rename cores dir: %v", err)
	}
	external := t.TempDir()
	externalStaging := filepath.Join(external, ".staging")
	if err := os.MkdirAll(externalStaging, 0o700); err != nil {
		t.Fatalf("MkdirAll(external staging): %v", err)
	}
	externalFile := filepath.Join(externalStaging, "core-1234.tmp")
	if err := os.WriteFile(externalFile, []byte("keep"), 0o600); err != nil {
		t.Fatalf("write external file: %v", err)
	}
	if err := os.Symlink(external, cs.coresDir); err != nil {
		t.Skipf("cannot create symlink on this host: %v", err)
	}

	asset := testAssetName("amd64", "v1.19.35")
	if _, err := cs.PrepareStaging(ctx, "v1.19.35", "amd64", asset, 10); err == nil {
		t.Error("PrepareStaging() accepted a symlinked cores directory")
	}
	// This path is lexically inside the staging directory but physically behind
	// the symlinked cores directory; the discard must be refused.
	if err := cs.DiscardStaging(filepath.Join(cs.stagingDir, "core-1234.tmp")); err == nil {
		t.Error("DiscardStaging() accepted a path behind a symlinked cores directory")
	}
	if _, err := os.Stat(externalFile); err != nil {
		t.Errorf("external staging file was removed through a symlinked cores directory: %v", err)
	}
	if err := cs.Recover(ctx); err == nil {
		t.Error("Recover() accepted a symlinked cores directory")
	}
	if _, err := os.Stat(externalFile); err != nil {
		t.Errorf("Recover touched an external staging file: %v", err)
	}
}
