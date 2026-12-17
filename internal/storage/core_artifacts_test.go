package storage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/sumce/tunflow/internal/core"
)

func TestPrepareStagingValidation(t *testing.T) {
	ctx := testContext(t)
	cs, _, _ := newTestCoreStore(t)

	validVersion := "v1.19.35"
	validArch := "amd64"
	validAsset := testAssetName(validArch, validVersion)

	cases := []struct {
		name     string
		version  string
		arch     string
		asset    string
		expected int64
	}{
		{"empty version", "", validArch, validAsset, 10},
		{"version without v", "1.19.35", validArch, validAsset, 10},
		{"version missing patch", "v1.19", validArch, validAsset, 10},
		{"version leading zero", "v01.2.3", validArch, validAsset, 10},
		{"version prerelease", "v1.19.35-rc1", validArch, validAsset, 10},
		{"version traversal", "v1.2.3/../../evil", validArch, validAsset, 10},
		{"version parent", "..", validArch, validAsset, 10},
		{"invalid arch", validVersion, "386", validAsset, 10},
		{"arch traversal", validVersion, "../amd64", validAsset, 10},
		{"empty asset", validVersion, validArch, "", 10},
		{"asset with slash", validVersion, validArch, "a/b.gz", 10},
		{"asset with backslash", validVersion, validArch, `a\b.gz`, 10},
		{"asset with dotdot", validVersion, validArch, "a..b.gz", 10},
		{"asset absolute", validVersion, validArch, "/etc/passwd", 10},
		{"asset parent", validVersion, validArch, "..", 10},
		{"asset with colon", validVersion, validArch, "a:b.gz", 10},
		{"asset trailing dot", validVersion, validArch, "a.gz.", 10},
		{"asset with space", validVersion, validArch, "a b.gz", 10},
		{"zero expected size", validVersion, validArch, validAsset, 0},
		{"negative expected size", validVersion, validArch, validAsset, -1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path, err := cs.PrepareStaging(ctx, tc.version, tc.arch, tc.asset, tc.expected)
			if err == nil {
				_ = cs.DiscardStaging(path)
				t.Fatalf("PrepareStaging(%q, %q, %q, %d) succeeded, want error",
					tc.version, tc.arch, tc.asset, tc.expected)
			}
			if path != "" {
				t.Errorf("PrepareStaging() path = %q, want empty on error", path)
			}
		})
	}

	entries, err := os.ReadDir(cs.stagingDir)
	if err != nil {
		t.Fatalf("ReadDir(staging): %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("staging directory has %d entries after rejected calls, want 0", len(entries))
	}
}

func TestPrepareStagingCreatesPrivateFile(t *testing.T) {
	ctx := testContext(t)
	cs, _, _ := newTestCoreStore(t)

	const expected = int64(22 * 1024 * 1024)
	asset := testAssetName("amd64", "v1.19.35")
	first, err := cs.PrepareStaging(ctx, "v1.19.35", "amd64", asset, expected)
	if err != nil {
		t.Fatalf("PrepareStaging() first: %v", err)
	}
	second, err := cs.PrepareStaging(ctx, "v1.19.35", "amd64", asset, expected)
	if err != nil {
		t.Fatalf("PrepareStaging() second: %v", err)
	}
	if first == second {
		t.Fatalf("PrepareStaging() returned the same path twice: %q", first)
	}
	for _, path := range []string{first, second} {
		if filepath.Dir(path) != cs.stagingDir {
			t.Errorf("staging path %q is not a direct child of %q", path, cs.stagingDir)
		}
		name := filepath.Base(path)
		if !strings.HasPrefix(name, "core-") || !strings.HasSuffix(name, ".tmp") {
			t.Errorf("staging file name %q does not match core-*.tmp", name)
		}
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatalf("Lstat(%q): %v", path, err)
		}
		if !info.Mode().IsRegular() {
			t.Errorf("%q is not a regular file", path)
		}
		if info.Size() != 0 {
			t.Errorf("%q size = %d, want 0", path, info.Size())
		}
		if runtime.GOOS != "windows" {
			if perm := info.Mode().Perm(); perm != 0o600 {
				t.Errorf("%q mode = %#o, want 0600", path, perm)
			}
		}
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(cs.stagingDir)
		if err != nil {
			t.Fatalf("Stat(staging dir): %v", err)
		}
		if perm := info.Mode().Perm(); perm != 0o700 {
			t.Errorf("staging directory mode = %#o, want 0700", perm)
		}
	}

	for _, path := range []string{first, second} {
		if err := cs.DiscardStaging(path); err != nil {
			t.Fatalf("DiscardStaging(%q): %v", path, err)
		}
	}
	if _, err := os.Stat(cs.stagingDir); err != nil {
		t.Errorf("staging directory was removed: %v", err)
	}
}

func TestPrepareStagingChecksFreeSpace(t *testing.T) {
	ctx := testContext(t)
	cs, _, _ := newTestCoreStore(t)
	asset := testAssetName("amd64", "v1.19.35")
	const expected = int64(22 * 1024 * 1024)
	required, err := requiredFreeBytes(expected)
	if err != nil {
		t.Fatalf("requiredFreeBytes(): %v", err)
	}

	var probedDir string
	cs.freeSpace = func(dir string) (uint64, error) {
		probedDir = dir
		return required - 1, nil
	}
	path, err := cs.PrepareStaging(ctx, "v1.19.35", "amd64", asset, expected)
	if !errors.Is(err, core.ErrDiskFull) {
		t.Fatalf("PrepareStaging() error = %v, want errors.Is(..., core.ErrDiskFull)", err)
	}
	if path != "" {
		t.Errorf("PrepareStaging() path = %q on disk full, want empty", path)
	}
	if probedDir != cs.stagingDir {
		t.Errorf("free-space probe dir = %q, want %q", probedDir, cs.stagingDir)
	}
	if entries, err := os.ReadDir(cs.stagingDir); err != nil || len(entries) != 0 {
		t.Errorf("staging directory after disk full = (%d entries, %v), want (0, nil)", len(entries), err)
	}

	// Exactly the required amount is enough.
	cs.freeSpace = func(string) (uint64, error) { return required, nil }
	path, err = cs.PrepareStaging(ctx, "v1.19.35", "amd64", asset, expected)
	if err != nil {
		t.Fatalf("PrepareStaging() with exactly required free space: %v", err)
	}
	if err := cs.DiscardStaging(path); err != nil {
		t.Fatalf("DiscardStaging(): %v", err)
	}

	// A probe failure that is not the "unsupported" sentinel is reported.
	probeErr := errors.New("probe failed")
	cs.freeSpace = func(string) (uint64, error) { return 0, probeErr }
	if _, err := cs.PrepareStaging(ctx, "v1.19.35", "amd64", asset, expected); !errors.Is(err, probeErr) {
		t.Errorf("PrepareStaging() error = %v, want wrapped probe error", err)
	}

	// An unsupported probe skips the check instead of blocking downloads.
	cs.freeSpace = func(string) (uint64, error) { return 0, errFreeSpaceUnsupported }
	path, err = cs.PrepareStaging(ctx, "v1.19.35", "amd64", asset, expected)
	if err != nil {
		t.Fatalf("PrepareStaging() with unsupported probe: %v", err)
	}
	if err := cs.DiscardStaging(path); err != nil {
		t.Fatalf("DiscardStaging(): %v", err)
	}
}

func TestDiscardStaging(t *testing.T) {
	ctx := testContext(t)
	cs, _, _ := newTestCoreStore(t)
	asset := testAssetName("amd64", "v1.19.35")

	staging, err := cs.PrepareStaging(ctx, "v1.19.35", "amd64", asset, 10)
	if err != nil {
		t.Fatalf("PrepareStaging(): %v", err)
	}
	if err := cs.DiscardStaging(staging); err != nil {
		t.Fatalf("DiscardStaging(): %v", err)
	}
	if _, err := os.Lstat(staging); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("staging file still exists after DiscardStaging: %v", err)
	}
	// Discarding a missing file is success.
	if err := cs.DiscardStaging(staging); err != nil {
		t.Errorf("DiscardStaging() on missing file = %v, want nil", err)
	}
	// The staging root itself is never removed.
	if _, err := os.Stat(cs.stagingDir); err != nil {
		t.Errorf("staging directory was removed: %v", err)
	}

	// A file outside the staging directory must be rejected and left alone.
	outside := filepath.Join(t.TempDir(), "outside.tmp")
	if err := os.WriteFile(outside, []byte("keep"), 0o600); err != nil {
		t.Fatalf("write outside file: %v", err)
	}
	if err := cs.DiscardStaging(outside); err == nil {
		t.Error("DiscardStaging() accepted a path outside the staging directory")
	}
	if _, err := os.Stat(outside); err != nil {
		t.Errorf("outside file was removed: %v", err)
	}

	// A lexical traversal that resolves outside is rejected too.
	if err := cs.DiscardStaging(filepath.Join(cs.stagingDir, "..", "escape.tmp")); err == nil {
		t.Error("DiscardStaging() accepted a path traversing out of the staging directory")
	}
	if err := cs.DiscardStaging(filepath.Join(cs.stagingDir, "..", "..", "escape.tmp")); err == nil {
		t.Error("DiscardStaging() accepted a path traversing out of the cores directory")
	}
	if err := cs.DiscardStaging(cs.stagingDir); err == nil {
		t.Error("DiscardStaging() accepted the staging directory itself")
	}
	if err := cs.DiscardStaging(""); err == nil {
		t.Error("DiscardStaging() accepted an empty path")
	}

	// Nested paths are not direct children and must be rejected.
	nestedDir := filepath.Join(cs.stagingDir, "nested")
	if err := os.Mkdir(nestedDir, 0o700); err != nil {
		t.Fatalf("Mkdir(nested): %v", err)
	}
	nestedFile := filepath.Join(nestedDir, "nested.tmp")
	if err := os.WriteFile(nestedFile, []byte("keep"), 0o600); err != nil {
		t.Fatalf("write nested file: %v", err)
	}
	if err := cs.DiscardStaging(nestedFile); err == nil {
		t.Error("DiscardStaging() accepted a nested path")
	}
	if _, err := os.Stat(nestedFile); err != nil {
		t.Errorf("nested file was removed: %v", err)
	}

	t.Run("symlink is removed without touching its target", func(t *testing.T) {
		target := filepath.Join(t.TempDir(), "target.txt")
		if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
			t.Fatalf("write target: %v", err)
		}
		link := filepath.Join(cs.stagingDir, "core-1000004.tmp")
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("cannot create symlink on this host: %v", err)
		}
		if err := cs.DiscardStaging(link); err != nil {
			t.Fatalf("DiscardStaging(symlink): %v", err)
		}
		if _, err := os.Lstat(link); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("symlink still exists after DiscardStaging: %v", err)
		}
		if _, err := os.Stat(target); err != nil {
			t.Errorf("symlink target was affected: %v", err)
		}
	})
}

func finalArtifactPath(t *testing.T, cs *CoreStore, version, arch, asset string) string {
	t.Helper()
	return filepath.Join(cs.artifactsDir, version, "linux", arch, asset)
}

func TestCommitArtifactAndGet(t *testing.T) {
	ctx := testContext(t)
	cs, _, _ := newTestCoreStore(t)

	downloadedAt := testBaseTime()
	content := []byte("compressed core archive bytes")
	asset := testAssetName("amd64", "v1.19.35")
	artifact := testArtifact("v1.19.35", "amd64", asset, content, downloadedAt)
	staging := writeStaging(t, ctx, cs, artifact, content)

	if err := cs.CommitArtifact(ctx, staging, artifact); err != nil {
		t.Fatalf("CommitArtifact(): %v", err)
	}
	if _, err := os.Lstat(staging); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("staging file still exists after commit: %v", err)
	}

	finalPath := finalArtifactPath(t, cs, "v1.19.35", "amd64", asset)
	info, err := os.Stat(finalPath)
	if err != nil {
		t.Fatalf("final artifact %q missing: %v", finalPath, err)
	}
	if info.Size() != int64(len(content)) {
		t.Errorf("final artifact size = %d, want %d", info.Size(), len(content))
	}
	if runtime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Errorf("artifact file mode = %#o, want 0600", perm)
		}
		for _, dir := range []string{
			filepath.Dir(finalPath),
			filepath.Join(cs.artifactsDir, "v1.19.35", "linux"),
			filepath.Join(cs.artifactsDir, "v1.19.35"),
		} {
			dirInfo, err := os.Stat(dir)
			if err != nil {
				t.Fatalf("Stat(%q): %v", dir, err)
			}
			if perm := dirInfo.Mode().Perm(); perm != 0o700 {
				t.Errorf("artifact directory %q mode = %#o, want 0700", dir, perm)
			}
		}
	}
	stored, err := os.ReadFile(finalPath)
	if err != nil {
		t.Fatalf("ReadFile(final): %v", err)
	}
	if string(stored) != string(content) {
		t.Errorf("final artifact content changed")
	}

	got, ok, err := cs.GetArtifact(ctx, "v1.19.35", "amd64")
	if err != nil {
		t.Fatalf("GetArtifact(): %v", err)
	}
	if !ok {
		t.Fatal("GetArtifact() did not return the committed artifact")
	}
	if !reflect.DeepEqual(got, artifact) {
		t.Errorf("GetArtifact() = %+v, want %+v", got, artifact)
	}

	if _, ok, err := cs.GetArtifact(ctx, "v1.19.35", "arm64"); err != nil || ok {
		t.Errorf("GetArtifact(arm64) = (ok=%v, err=%v), want (false, nil)", ok, err)
	}
	if _, _, err := cs.GetArtifact(ctx, "1.19.35", "amd64"); err == nil {
		t.Error("GetArtifact() accepted an invalid version")
	}
	if _, _, err := cs.GetArtifact(ctx, "v1.19.35", "386"); err == nil {
		t.Error("GetArtifact() accepted an invalid architecture")
	}

	list, err := cs.ListArtifacts(ctx)
	if err != nil {
		t.Fatalf("ListArtifacts(): %v", err)
	}
	if len(list) != 1 || !reflect.DeepEqual(list[0], artifact) {
		t.Errorf("ListArtifacts() = %+v, want the committed artifact", list)
	}
	if rows := countRows(t, ctx, cs.db, `SELECT COUNT(*) FROM core_artifacts`); rows != 1 {
		t.Errorf("core_artifacts rows = %d, want 1", rows)
	}
}

func TestCommitArtifactRejectsInvalidStaging(t *testing.T) {
	ctx := testContext(t)
	base := testBaseTime()
	content := []byte("archive bytes")
	asset := testAssetName("amd64", "v1.0.0")
	artifact := testArtifact("v1.0.0", "amd64", asset, content, base)

	t.Run("path outside staging", func(t *testing.T) {
		cs, _, _ := newTestCoreStore(t)
		outside := filepath.Join(t.TempDir(), "outside.tmp")
		if err := os.WriteFile(outside, content, 0o600); err != nil {
			t.Fatalf("write outside: %v", err)
		}
		if err := cs.CommitArtifact(ctx, outside, artifact); err == nil {
			t.Fatal("CommitArtifact() accepted a path outside the staging directory")
		}
		if _, err := os.Stat(outside); err != nil {
			t.Errorf("outside file was affected: %v", err)
		}
		if rows := countRows(t, ctx, cs.db, `SELECT COUNT(*) FROM core_artifacts`); rows != 0 {
			t.Errorf("core_artifacts rows = %d, want 0", rows)
		}
	})

	t.Run("missing staging file", func(t *testing.T) {
		cs, _, _ := newTestCoreStore(t)
		missing := filepath.Join(cs.stagingDir, "core-1000001.tmp")
		if err := cs.CommitArtifact(ctx, missing, artifact); err == nil {
			t.Fatal("CommitArtifact() accepted a missing staging file")
		}
	})

	t.Run("staging directory as file", func(t *testing.T) {
		cs, _, _ := newTestCoreStore(t)
		if err := cs.CommitArtifact(ctx, cs.stagingDir, artifact); err == nil {
			t.Fatal("CommitArtifact() accepted the staging directory as a staging path")
		}
	})

	t.Run("staging path is a directory", func(t *testing.T) {
		cs, _, _ := newTestCoreStore(t)
		dir := filepath.Join(cs.stagingDir, "core-1000002.tmp")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatalf("Mkdir(): %v", err)
		}
		if err := cs.CommitArtifact(ctx, dir, artifact); err == nil {
			t.Fatal("CommitArtifact() accepted a directory as a staging file")
		}
	})

	t.Run("staging path is a symlink", func(t *testing.T) {
		cs, _, _ := newTestCoreStore(t)
		target := filepath.Join(t.TempDir(), "target.tmp")
		if err := os.WriteFile(target, content, 0o600); err != nil {
			t.Fatalf("write target: %v", err)
		}
		link := filepath.Join(cs.stagingDir, "core-1000003.tmp")
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("cannot create symlink on this host: %v", err)
		}
		if err := cs.CommitArtifact(ctx, link, artifact); err == nil {
			t.Fatal("CommitArtifact() accepted a symlink as a staging file")
		}
		if _, err := os.Stat(target); err != nil {
			t.Errorf("symlink target was affected: %v", err)
		}
		if rows := countRows(t, ctx, cs.db, `SELECT COUNT(*) FROM core_artifacts`); rows != 0 {
			t.Errorf("core_artifacts rows = %d, want 0", rows)
		}
	})

	t.Run("staging file size mismatch", func(t *testing.T) {
		cs, _, _ := newTestCoreStore(t)
		wrongContent := []byte("different length content")
		staging := writeStaging(t, ctx, cs, artifact, wrongContent)
		if err := cs.CommitArtifact(ctx, staging, artifact); err == nil {
			t.Fatal("CommitArtifact() accepted a staging file with the wrong size")
		}
		if _, err := os.Lstat(staging); err != nil {
			t.Errorf("staging file was lost after rejected commit: %v", err)
		}
		if _, err := os.Lstat(finalArtifactPath(t, cs, "v1.0.0", "amd64", asset)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("artifact was created despite size mismatch: %v", err)
		}
		if err := cs.DiscardStaging(staging); err != nil {
			t.Fatalf("DiscardStaging(): %v", err)
		}
	})
}

func TestCommitArtifactValidation(t *testing.T) {
	ctx := testContext(t)
	cs, _, _ := newTestCoreStore(t)
	content := []byte("archive bytes")
	asset := testAssetName("amd64", "v1.0.0")
	base := testArtifact("v1.0.0", "amd64", asset, content, testBaseTime())
	staging := writeStaging(t, ctx, cs, base, content)

	cases := []struct {
		name   string
		mutate func(*core.Artifact)
	}{
		{"invalid version", func(a *core.Artifact) { a.Version = "1.0.0" }},
		{"version traversal", func(a *core.Artifact) { a.Version = "v1.0.0/../../evil" }},
		{"unsupported os", func(a *core.Artifact) { a.OS = "windows" }},
		{"empty os", func(a *core.Artifact) { a.OS = "" }},
		{"unsupported arch", func(a *core.Artifact) { a.Arch = "386" }},
		{"asset slash", func(a *core.Artifact) { a.AssetName = "a/b.gz" }},
		{"asset dotdot", func(a *core.Artifact) { a.AssetName = "a..b.gz" }},
		{"zero size", func(a *core.Artifact) { a.SizeBytes = 0 }},
		{"negative size", func(a *core.Artifact) { a.SizeBytes = -1 }},
		{"short sha", func(a *core.Artifact) { a.SHA256 = "deadbeef" }},
		{"uppercase sha", func(a *core.Artifact) { a.SHA256 = strings.ToUpper(a.SHA256) }},
		{"non hex sha", func(a *core.Artifact) { a.SHA256 = strings.Repeat("z", 64) }},
		{"zero downloaded at", func(a *core.Artifact) { a.DownloadedAt = time.Time{} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bad := base
			tc.mutate(&bad)
			if err := cs.CommitArtifact(ctx, staging, bad); err == nil {
				t.Fatalf("CommitArtifact() accepted an invalid artifact %+v", bad)
			}
			if _, err := os.Lstat(staging); err != nil {
				t.Errorf("staging file was lost after rejected commit: %v", err)
			}
		})
	}
	if rows := countRows(t, ctx, cs.db, `SELECT COUNT(*) FROM core_artifacts`); rows != 0 {
		t.Errorf("core_artifacts rows = %d, want 0", rows)
	}
	if _, err := os.Lstat(finalArtifactPath(t, cs, "v1.0.0", "amd64", asset)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("artifact file was created despite invalid input: %v", err)
	}
	if err := cs.DiscardStaging(staging); err != nil {
		t.Fatalf("DiscardStaging(): %v", err)
	}
}

func TestCommitArtifactDoesNotOverwriteValidArtifact(t *testing.T) {
	ctx := testContext(t)
	cs, _, _ := newTestCoreStore(t)
	asset := testAssetName("amd64", "v1.19.35")
	originalContent := []byte("original archive bytes")
	original := testArtifact("v1.19.35", "amd64", asset, originalContent, testBaseTime())
	stageAndCommit(t, ctx, cs, original, originalContent)
	finalPath := finalArtifactPath(t, cs, "v1.19.35", "amd64", asset)

	replacementContent := []byte("a different set of replacement archive bytes")
	replacement := testArtifact("v1.19.35", "amd64", asset, replacementContent, original.DownloadedAt.Add(time.Hour))
	staging := writeStaging(t, ctx, cs, replacement, replacementContent)
	if err := cs.CommitArtifact(ctx, staging, replacement); err == nil {
		t.Fatal("CommitArtifact() overwrote a valid artifact")
	}
	if _, err := os.Lstat(staging); err != nil {
		t.Errorf("staging file was lost after a rejected commit: %v", err)
	}
	if err := cs.DiscardStaging(staging); err != nil {
		t.Fatalf("DiscardStaging(): %v", err)
	}

	got, ok, err := cs.GetArtifact(ctx, "v1.19.35", "amd64")
	if err != nil || !ok {
		t.Fatalf("GetArtifact() after rejected overwrite = (ok=%v, err=%v)", ok, err)
	}
	if !reflect.DeepEqual(got, original) {
		t.Errorf("GetArtifact() after rejected overwrite = %+v, want %+v", got, original)
	}
	stored, err := os.ReadFile(finalPath)
	if err != nil {
		t.Fatalf("ReadFile(final): %v", err)
	}
	if string(stored) != string(originalContent) {
		t.Errorf("existing artifact file content changed")
	}

	// A different asset name for the same (version, os, arch) is also refused
	// while a valid artifact is recorded.
	otherAsset := "mihomo-linux-amd64-v1-v1.19.35.gz"
	otherContent := []byte("other asset bytes")
	other := testArtifact("v1.19.35", "amd64", otherAsset, otherContent, original.DownloadedAt.Add(2*time.Hour))
	otherStaging := writeStaging(t, ctx, cs, other, otherContent)
	if err := cs.CommitArtifact(ctx, otherStaging, other); err == nil {
		t.Fatal("CommitArtifact() replaced a valid artifact with a different asset")
	}
	if err := cs.DiscardStaging(otherStaging); err != nil {
		t.Fatalf("DiscardStaging(other): %v", err)
	}
	if _, err := os.Lstat(finalArtifactPath(t, cs, "v1.19.35", "amd64", otherAsset)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("rejected asset file exists: %v", err)
	}
	if rows := countRows(t, ctx, cs.db, `SELECT COUNT(*) FROM core_artifacts`); rows != 1 {
		t.Errorf("core_artifacts rows = %d, want 1", rows)
	}
}

func TestCommitArtifactReplacesCorruptArtifact(t *testing.T) {
	ctx := testContext(t)
	base := testBaseTime()

	t.Run("same asset name", func(t *testing.T) {
		cs, _, _ := newTestCoreStore(t)
		asset := testAssetName("amd64", "v1.19.35")
		originalContent := []byte("original archive bytes")
		original := testArtifact("v1.19.35", "amd64", asset, originalContent, base)
		stageAndCommit(t, ctx, cs, original, originalContent)
		finalPath := finalArtifactPath(t, cs, "v1.19.35", "amd64", asset)

		// Corrupt the file with the same size but different bytes so only the
		// digest check detects it.
		if err := os.WriteFile(finalPath, []byte(strings.Repeat("x", len(originalContent))), 0o600); err != nil {
			t.Fatalf("corrupt artifact file: %v", err)
		}

		replacementContent := []byte("replacement archive bytes")
		replacement := testArtifact("v1.19.35", "amd64", asset, replacementContent, base.Add(time.Hour))
		stageAndCommit(t, ctx, cs, replacement, replacementContent)

		got, ok, err := cs.GetArtifact(ctx, "v1.19.35", "amd64")
		if err != nil || !ok {
			t.Fatalf("GetArtifact() after replacement = (ok=%v, err=%v)", ok, err)
		}
		if !reflect.DeepEqual(got, replacement) {
			t.Errorf("GetArtifact() after replacement = %+v, want %+v", got, replacement)
		}
		stored, err := os.ReadFile(finalPath)
		if err != nil {
			t.Fatalf("ReadFile(final): %v", err)
		}
		if string(stored) != string(replacementContent) {
			t.Errorf("replacement content was not stored")
		}
		if rows := countRows(t, ctx, cs.db, `SELECT COUNT(*) FROM core_artifacts`); rows != 1 {
			t.Errorf("core_artifacts rows = %d, want 1", rows)
		}
	})

	t.Run("different asset name", func(t *testing.T) {
		cs, _, _ := newTestCoreStore(t)
		oldAsset := testAssetName("amd64", "v1.19.35")
		oldContent := []byte("old archive bytes")
		oldArtifact := testArtifact("v1.19.35", "amd64", oldAsset, oldContent, base)
		stageAndCommit(t, ctx, cs, oldArtifact, oldContent)
		oldPath := finalArtifactPath(t, cs, "v1.19.35", "amd64", oldAsset)
		if err := os.WriteFile(oldPath, []byte("corrupt"), 0o600); err != nil {
			t.Fatalf("corrupt artifact file: %v", err)
		}

		newAsset := "mihomo-linux-amd64-v1-v1.19.35.gz"
		newContent := []byte("new archive bytes")
		newArtifact := testArtifact("v1.19.35", "amd64", newAsset, newContent, base.Add(time.Hour))
		stageAndCommit(t, ctx, cs, newArtifact, newContent)

		got, ok, err := cs.GetArtifact(ctx, "v1.19.35", "amd64")
		if err != nil || !ok {
			t.Fatalf("GetArtifact() after replacement = (ok=%v, err=%v)", ok, err)
		}
		if !reflect.DeepEqual(got, newArtifact) {
			t.Errorf("GetArtifact() after replacement = %+v, want %+v", got, newArtifact)
		}
		if _, err := os.Lstat(oldPath); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("old corrupt artifact file still exists: %v", err)
		}
		newPath := finalArtifactPath(t, cs, "v1.19.35", "amd64", newAsset)
		if _, err := os.Stat(newPath); err != nil {
			t.Errorf("new artifact file missing: %v", err)
		}
		if rows := countRows(t, ctx, cs.db, `SELECT COUNT(*) FROM core_artifacts`); rows != 1 {
			t.Errorf("core_artifacts rows = %d, want 1", rows)
		}
	})
}

func TestGetArtifactInvalidatesCorruptFiles(t *testing.T) {
	ctx := testContext(t)
	cs, _, _ := newTestCoreStore(t)
	base := testBaseTime()

	versions := []string{"v1.0.0", "v1.0.1", "v1.0.2", "v1.0.3"}
	contents := map[string][]byte{}
	for i, version := range versions {
		content := []byte(fmt.Sprintf("archive-content-%d", i))
		contents[version] = content
		asset := testAssetName("amd64", version)
		artifact := testArtifact(version, "amd64", asset, content, base.Add(time.Duration(i)*time.Minute))
		stageAndCommit(t, ctx, cs, artifact, content)
	}

	// Healthy artifact stays untouched.
	healthyPath := finalArtifactPath(t, cs, "v1.0.0", "amd64", testAssetName("amd64", "v1.0.0"))

	// Missing file.
	missingPath := finalArtifactPath(t, cs, "v1.0.1", "amd64", testAssetName("amd64", "v1.0.1"))
	if err := os.Remove(missingPath); err != nil {
		t.Fatalf("remove missing artifact: %v", err)
	}
	// Same-size tampering.
	tamperedSameSizePath := finalArtifactPath(t, cs, "v1.0.2", "amd64", testAssetName("amd64", "v1.0.2"))
	original := contents["v1.0.2"]
	if err := os.WriteFile(tamperedSameSizePath, []byte(strings.Repeat("x", len(original))), 0o600); err != nil {
		t.Fatalf("tamper same-size artifact: %v", err)
	}
	// Size tampering.
	tamperedSizePath := finalArtifactPath(t, cs, "v1.0.3", "amd64", testAssetName("amd64", "v1.0.3"))
	if err := os.WriteFile(tamperedSizePath, []byte("longer content than recorded"), 0o600); err != nil {
		t.Fatalf("tamper different-size artifact: %v", err)
	}

	for _, version := range []string{"v1.0.1", "v1.0.2", "v1.0.3"} {
		got, ok, err := cs.GetArtifact(ctx, version, "amd64")
		if err != nil {
			t.Fatalf("GetArtifact(%s): %v", version, err)
		}
		if ok {
			t.Errorf("GetArtifact(%s) returned an invalid artifact: %+v", version, got)
		}
	}
	if _, err := os.Lstat(tamperedSameSizePath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("tampered (same size) artifact file was not removed: %v", err)
	}
	if _, err := os.Lstat(tamperedSizePath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("tampered (size) artifact file was not removed: %v", err)
	}
	if rows := countRows(t, ctx, cs.db, `SELECT COUNT(*) FROM core_artifacts`); rows != 1 {
		t.Errorf("core_artifacts rows = %d, want 1", rows)
	}

	// The healthy version is unaffected.
	got, ok, err := cs.GetArtifact(ctx, "v1.0.0", "amd64")
	if err != nil || !ok {
		t.Fatalf("GetArtifact(healthy) = (ok=%v, err=%v)", ok, err)
	}
	if got.Version != "v1.0.0" {
		t.Errorf("healthy artifact version = %q", got.Version)
	}
	stored, err := os.ReadFile(healthyPath)
	if err != nil {
		t.Fatalf("ReadFile(healthy): %v", err)
	}
	if string(stored) != string(contents["v1.0.0"]) {
		t.Errorf("healthy artifact content changed")
	}
	list, err := cs.ListArtifacts(ctx)
	if err != nil {
		t.Fatalf("ListArtifacts(): %v", err)
	}
	if len(list) != 1 || list[0].Version != "v1.0.0" {
		t.Errorf("ListArtifacts() = %+v, want only v1.0.0", list)
	}
}

func TestListArtifactsOnlyValidAndOrdered(t *testing.T) {
	ctx := testContext(t)
	cs, _, _ := newTestCoreStore(t)
	base := testBaseTime()

	// Commit out of timestamp order to make sure ordering comes from
	// downloaded_at, not insertion order.
	entries := []struct {
		version string
		offset  time.Duration
	}{
		{"v1.0.1", time.Minute},
		{"v1.0.2", 2 * time.Minute},
		{"v1.0.0", 0},
	}
	for _, entry := range entries {
		content := []byte("content-" + entry.version)
		asset := testAssetName("amd64", entry.version)
		artifact := testArtifact(entry.version, "amd64", asset, content, base.Add(entry.offset))
		stageAndCommit(t, ctx, cs, artifact, content)
	}

	versions := func(artifacts []core.Artifact) []string {
		result := make([]string, 0, len(artifacts))
		for _, artifact := range artifacts {
			result = append(result, artifact.Version)
		}
		return result
	}

	list, err := cs.ListArtifacts(ctx)
	if err != nil {
		t.Fatalf("ListArtifacts(): %v", err)
	}
	wantOrder := []string{"v1.0.2", "v1.0.1", "v1.0.0"}
	if got := versions(list); !reflect.DeepEqual(got, wantOrder) {
		t.Errorf("ListArtifacts() order = %v, want %v", got, wantOrder)
	}

	// Delete the middle artifact file: the row must disappear and the entry
	// must not be listed.
	middlePath := finalArtifactPath(t, cs, "v1.0.1", "amd64", testAssetName("amd64", "v1.0.1"))
	if err := os.Remove(middlePath); err != nil {
		t.Fatalf("remove middle artifact: %v", err)
	}
	list, err = cs.ListArtifacts(ctx)
	if err != nil {
		t.Fatalf("ListArtifacts() after removal: %v", err)
	}
	wantOrder = []string{"v1.0.2", "v1.0.0"}
	if got := versions(list); !reflect.DeepEqual(got, wantOrder) {
		t.Errorf("ListArtifacts() after removal = %v, want %v", got, wantOrder)
	}
	if rows := countRows(t, ctx, cs.db, `SELECT COUNT(*) FROM core_artifacts`); rows != 2 {
		t.Errorf("core_artifacts rows = %d, want 2", rows)
	}
	// Listing again is stable.
	list, err = cs.ListArtifacts(ctx)
	if err != nil {
		t.Fatalf("second ListArtifacts(): %v", err)
	}
	if got := versions(list); !reflect.DeepEqual(got, wantOrder) {
		t.Errorf("second ListArtifacts() = %v, want %v", got, wantOrder)
	}
}

func TestArtifactsPerArchAreIndependent(t *testing.T) {
	ctx := testContext(t)
	cs, _, _ := newTestCoreStore(t)
	base := testBaseTime()

	amd64Content := []byte("amd64 archive bytes")
	amd64Asset := "mihomo-linux-amd64-compatible-v1.19.35.gz"
	amd64 := testArtifact("v1.19.35", "amd64", amd64Asset, amd64Content, base)
	stageAndCommit(t, ctx, cs, amd64, amd64Content)

	arm64Content := []byte("arm64 archive with different length")
	arm64Asset := "mihomo-linux-arm64-v1.19.35.gz"
	arm64 := testArtifact("v1.19.35", "arm64", arm64Asset, arm64Content, base.Add(time.Minute))
	stageAndCommit(t, ctx, cs, arm64, arm64Content)

	for _, want := range []struct {
		arch string
		a    core.Artifact
	}{
		{"amd64", amd64},
		{"arm64", arm64},
	} {
		got, ok, err := cs.GetArtifact(ctx, "v1.19.35", want.arch)
		if err != nil || !ok {
			t.Errorf("GetArtifact(v1.19.35, %s) = (ok=%v, err=%v), want valid", want.arch, ok, err)
			continue
		}
		if !reflect.DeepEqual(got, want.a) {
			t.Errorf("GetArtifact(v1.19.35, %s) = %+v, want %+v", want.arch, got, want.a)
		}
	}
	if rows := countRows(t, ctx, cs.db, `SELECT COUNT(*) FROM core_artifacts`); rows != 2 {
		t.Errorf("core_artifacts rows = %d, want 2", rows)
	}
	list, err := cs.ListArtifacts(ctx)
	if err != nil {
		t.Fatalf("ListArtifacts(): %v", err)
	}
	if len(list) != 2 || list[0].Arch != "arm64" || list[1].Arch != "amd64" {
		t.Errorf("ListArtifacts() = %+v, want arm64 then amd64", list)
	}

	// Deleting one architecture's file must not affect the other.
	amd64Path := finalArtifactPath(t, cs, "v1.19.35", "amd64", amd64Asset)
	if err := os.Remove(amd64Path); err != nil {
		t.Fatalf("remove amd64 artifact: %v", err)
	}
	if _, ok, err := cs.GetArtifact(ctx, "v1.19.35", "amd64"); err != nil || ok {
		t.Errorf("GetArtifact(amd64) after removal = (ok=%v, err=%v), want (false, nil)", ok, err)
	}
	if got, ok, err := cs.GetArtifact(ctx, "v1.19.35", "arm64"); err != nil || !ok {
		t.Errorf("GetArtifact(arm64) after amd64 removal = (ok=%v, err=%v), want valid", ok, err)
	} else if !reflect.DeepEqual(got, arm64) {
		t.Errorf("GetArtifact(arm64) = %+v, want %+v", got, arm64)
	}
}

func TestCommitArtifactRetentionLimit(t *testing.T) {
	ctx := testContext(t)
	cs, _, _ := newTestCoreStore(t)
	base := testBaseTime()

	for i := 0; i < maxArtifactCount+2; i++ {
		version := fmt.Sprintf("v1.0.%d", i)
		asset := testAssetName("amd64", version)
		content := []byte(fmt.Sprintf("archive-%02d", i))
		artifact := testArtifact(version, "amd64", asset, content, base.Add(time.Duration(i)*time.Minute))
		stageAndCommit(t, ctx, cs, artifact, content)

		if rows := countRows(t, ctx, cs.db, `SELECT COUNT(*) FROM core_artifacts`); rows > maxArtifactCount {
			t.Fatalf("after %d commits core_artifacts rows = %d, want <= %d", i+1, rows, maxArtifactCount)
		}
	}

	list, err := cs.ListArtifacts(ctx)
	if err != nil {
		t.Fatalf("ListArtifacts(): %v", err)
	}
	if len(list) != maxArtifactCount {
		t.Fatalf("ListArtifacts() returned %d artifacts, want %d", len(list), maxArtifactCount)
	}
	if wantNewest, wantOldest := fmt.Sprintf("v1.0.%d", maxArtifactCount+1), "v1.0.2"; list[0].Version != wantNewest || list[len(list)-1].Version != wantOldest {
		t.Errorf("ListArtifacts() spans %s..%s, want %s..%s",
			list[0].Version, list[len(list)-1].Version, wantNewest, wantOldest)
	}

	for _, version := range []string{"v1.0.0", "v1.0.1"} {
		path := finalArtifactPath(t, cs, version, "amd64", testAssetName("amd64", version))
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("pruned artifact %s file still exists: %v", version, err)
		}
		if _, ok, err := cs.GetArtifact(ctx, version, "amd64"); err != nil || ok {
			t.Errorf("GetArtifact(%s) after pruning = (ok=%v, err=%v), want (false, nil)", version, ok, err)
		}
	}
	newest := fmt.Sprintf("v1.0.%d", maxArtifactCount+1)
	if _, ok, err := cs.GetArtifact(ctx, newest, "amd64"); err != nil || !ok {
		t.Errorf("GetArtifact(%s) = (ok=%v, err=%v), want valid", newest, ok, err)
	}
	if rows := countRows(t, ctx, cs.db, `SELECT COUNT(*) FROM core_artifacts`); rows != maxArtifactCount {
		t.Errorf("core_artifacts rows = %d, want %d", rows, maxArtifactCount)
	}
}

func TestCommitArtifactRetainsNewArtifactWithOldTimestamp(t *testing.T) {
	ctx := testContext(t)
	cs, _, _ := newTestCoreStore(t)
	base := testBaseTime()

	// Fill the cache with 16 artifacts whose timestamps are newer than the
	// artifact committed last.
	for i := 0; i < maxArtifactCount; i++ {
		version := fmt.Sprintf("v1.0.%d", i)
		content := []byte(fmt.Sprintf("archive-%02d", i))
		artifact := testArtifact(version, "amd64", testAssetName("amd64", version), content, base.Add(time.Duration(i+1)*time.Minute))
		stageAndCommit(t, ctx, cs, artifact, content)
	}

	oldVersion := "v2.0.0"
	oldContent := []byte("old but newly committed")
	oldArtifact := testArtifact(oldVersion, "amd64", testAssetName("amd64", oldVersion), oldContent, base)
	stageAndCommit(t, ctx, cs, oldArtifact, oldContent)

	if rows := countRows(t, ctx, cs.db, `SELECT COUNT(*) FROM core_artifacts`); rows != maxArtifactCount {
		t.Errorf("core_artifacts rows = %d, want %d", rows, maxArtifactCount)
	}
	if _, ok, err := cs.GetArtifact(ctx, oldVersion, "amd64"); err != nil || !ok {
		t.Errorf("just-committed artifact with old timestamp = (ok=%v, err=%v), want valid", ok, err)
	}
	// The least recent of the previously kept artifacts is dropped to stay at
	// the limit.
	if _, ok, err := cs.GetArtifact(ctx, "v1.0.0", "amd64"); err != nil || ok {
		t.Errorf("GetArtifact(v1.0.0) = (ok=%v, err=%v), want pruned", ok, err)
	}
}

func TestCommitArtifactDatabaseFailureCleansUp(t *testing.T) {
	ctx := testContext(t)
	cs, store, _ := newTestCoreStore(t)
	base := testBaseTime()

	healthyContent := []byte("healthy archive")
	healthyAsset := testAssetName("amd64", "v1.0.0")
	healthy := testArtifact("v1.0.0", "amd64", healthyAsset, healthyContent, base)
	stageAndCommit(t, ctx, cs, healthy, healthyContent)

	if _, err := store.DB().ExecContext(ctx,
		`CREATE TRIGGER block_artifact_insert BEFORE INSERT ON core_artifacts
		 BEGIN SELECT RAISE(ABORT, 'insert blocked'); END`); err != nil {
		t.Fatalf("create trigger: %v", err)
	}

	content := []byte("new archive bytes")
	asset := testAssetName("amd64", "v1.0.1")
	artifact := testArtifact("v1.0.1", "amd64", asset, content, base.Add(time.Minute))
	staging := writeStaging(t, ctx, cs, artifact, content)
	if err := cs.CommitArtifact(ctx, staging, artifact); err == nil {
		t.Fatal("CommitArtifact() succeeded while the database write was blocked")
	}

	// The renamed file must be removed again, the row must be absent, and the
	// staging file was consumed by the failed commit.
	target := finalArtifactPath(t, cs, "v1.0.1", "amd64", asset)
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("new artifact file was left behind after DB failure: %v", err)
	}
	if _, err := os.Lstat(staging); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("staging file still exists after DB failure: %v", err)
	}
	if _, ok, err := cs.GetArtifact(ctx, "v1.0.1", "amd64"); err != nil || ok {
		t.Errorf("GetArtifact(v1.0.1) after DB failure = (ok=%v, err=%v), want (false, nil)", ok, err)
	}

	// The existing artifact is unaffected.
	got, ok, err := cs.GetArtifact(ctx, "v1.0.0", "amd64")
	if err != nil || !ok {
		t.Fatalf("GetArtifact(healthy) after failed commit = (ok=%v, err=%v)", ok, err)
	}
	if !reflect.DeepEqual(got, healthy) {
		t.Errorf("healthy artifact changed: %+v", got)
	}
	if rows := countRows(t, ctx, cs.db, `SELECT COUNT(*) FROM core_artifacts`); rows != 1 {
		t.Errorf("core_artifacts rows = %d, want 1", rows)
	}

	// Once the database accepts writes again the commit succeeds.
	if _, err := store.DB().ExecContext(ctx, `DROP TRIGGER block_artifact_insert`); err != nil {
		t.Fatalf("drop trigger: %v", err)
	}
	stageAndCommit(t, ctx, cs, artifact, content)
	if _, ok, err := cs.GetArtifact(ctx, "v1.0.1", "amd64"); err != nil || !ok {
		t.Errorf("GetArtifact(v1.0.1) after retry = (ok=%v, err=%v), want valid", ok, err)
	}
}

func TestCommitArtifactPruneFailureKeepsOldArtifacts(t *testing.T) {
	ctx := testContext(t)
	cs, store, _ := newTestCoreStore(t)
	base := testBaseTime()

	for i := 0; i < maxArtifactCount; i++ {
		version := fmt.Sprintf("v1.0.%d", i)
		content := []byte(fmt.Sprintf("archive-%02d", i))
		artifact := testArtifact(version, "amd64", testAssetName("amd64", version), content, base.Add(time.Duration(i)*time.Minute))
		stageAndCommit(t, ctx, cs, artifact, content)
	}

	if _, err := store.DB().ExecContext(ctx,
		`CREATE TRIGGER block_artifact_delete BEFORE DELETE ON core_artifacts
		 BEGIN SELECT RAISE(ABORT, 'delete blocked'); END`); err != nil {
		t.Fatalf("create trigger: %v", err)
	}

	newVersion := fmt.Sprintf("v1.0.%d", maxArtifactCount)
	newContent := []byte("triggering commit")
	newArtifact := testArtifact(newVersion, "amd64", testAssetName("amd64", newVersion), newContent, base.Add(time.Duration(maxArtifactCount)*time.Minute))
	staging := writeStaging(t, ctx, cs, newArtifact, newContent)
	if err := cs.CommitArtifact(ctx, staging, newArtifact); err == nil {
		t.Fatal("CommitArtifact() succeeded while retention pruning was blocked")
	}

	// The new file and row must be gone; all old artifacts must still be valid.
	if _, err := os.Lstat(finalArtifactPath(t, cs, newVersion, "amd64", testAssetName("amd64", newVersion))); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("new artifact file was left behind after failed prune: %v", err)
	}
	if _, ok, err := cs.GetArtifact(ctx, newVersion, "amd64"); err != nil || ok {
		t.Errorf("GetArtifact(new) after failed prune = (ok=%v, err=%v), want (false, nil)", ok, err)
	}
	if rows := countRows(t, ctx, cs.db, `SELECT COUNT(*) FROM core_artifacts`); rows != maxArtifactCount {
		t.Errorf("core_artifacts rows = %d, want %d", rows, maxArtifactCount)
	}
	list, err := cs.ListArtifacts(ctx)
	if err != nil {
		t.Fatalf("ListArtifacts(): %v", err)
	}
	if len(list) != maxArtifactCount {
		t.Errorf("ListArtifacts() returned %d artifacts, want %d", len(list), maxArtifactCount)
	}
	if _, ok, err := cs.GetArtifact(ctx, "v1.0.0", "amd64"); err != nil || !ok {
		t.Errorf("oldest artifact after failed prune = (ok=%v, err=%v), want valid", ok, err)
	}

	if _, err := store.DB().ExecContext(ctx, `DROP TRIGGER block_artifact_delete`); err != nil {
		t.Fatalf("drop trigger: %v", err)
	}
	stageAndCommit(t, ctx, cs, newArtifact, newContent)
	if rows := countRows(t, ctx, cs.db, `SELECT COUNT(*) FROM core_artifacts`); rows != maxArtifactCount {
		t.Errorf("core_artifacts rows after retry = %d, want %d", rows, maxArtifactCount)
	}
	if _, ok, err := cs.GetArtifact(ctx, "v1.0.0", "amd64"); err != nil || ok {
		t.Errorf("oldest artifact after successful prune = (ok=%v, err=%v), want pruned", ok, err)
	}
	if _, ok, err := cs.GetArtifact(ctx, newVersion, "amd64"); err != nil || !ok {
		t.Errorf("new artifact after retry = (ok=%v, err=%v), want valid", ok, err)
	}
}
