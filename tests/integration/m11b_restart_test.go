//go:build integration

package integration

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sumce/tunflow/internal/core"
	"github.com/sumce/tunflow/internal/storage"
)

// TestRestartRecoveryKeepsValidArtifactAndRetriesInterruptedTask simulates a
// Controller restart on the same data directory. Before the "crash" it leaves
// one valid artifact, one artifact with a corrupted file, one artifact whose
// file is missing, an unregistered orphan file and a staging leftover, plus
// active and terminal task rows. The reopened manager must run Recover and
// MarkInterruptedTasks: keep the valid artifact, drop the corrupt/missing
// records and files, remove the orphan/staging leftovers, turn the active tasks
// into failed(interrupted), and allow a new download for the same target.
func TestRestartRecoveryKeepsValidArtifactAndRetriesInterruptedTask(t *testing.T) {
	ctx := testContext(t)
	dataDir := t.TempDir()

	valid := newArchiveFixture(t, integrationVersionA, core.ArchAMD64)
	corrupt := newArchiveFixture(t, integrationVersionA, core.ArchARM64)
	missing := newArchiveFixture(t, integrationVersionB, core.ArchAMD64)
	orphan := newArchiveFixture(t, integrationVersionC, core.ArchAMD64)
	set := newReleaseSet(integrationVersionA, valid, corrupt, missing, orphan)

	// --- Seed the data directory through the production storage API. ---
	store1, err := storage.Open(ctx, filepath.Join(dataDir, storage.FileName))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = store1.Close() })
	cs1, err := storage.NewCoreStore(store1, dataDir)
	if err != nil {
		t.Fatalf("storage.NewCoreStore: %v", err)
	}
	manualCommitArtifact(t, ctx, cs1, valid)
	manualCommitArtifact(t, ctx, cs1, corrupt)
	manualCommitArtifact(t, ctx, cs1, missing)

	corruptPath := findArtifactFile(t, dataDir, corrupt.AssetName)
	flipLastByte(t, corruptPath)
	missingPath := findArtifactFile(t, dataDir, missing.AssetName)
	if err := os.Remove(missingPath); err != nil {
		t.Fatalf("remove artifact file: %v", err)
	}

	orphanDir := filepath.Join(dataDir, "cores", "artifacts", orphan.Version, core.TargetOS, orphan.Arch)
	if err := os.MkdirAll(orphanDir, 0o700); err != nil {
		t.Fatalf("create orphan directory: %v", err)
	}
	orphanPath := filepath.Join(orphanDir, orphan.AssetName)
	if err := os.WriteFile(orphanPath, orphan.Data, 0o600); err != nil {
		t.Fatalf("write orphan artifact: %v", err)
	}
	stagingLeftover := filepath.Join(dataDir, "cores", ".staging", "core-orphan.tmp")
	if err := os.WriteFile(stagingLeftover, []byte("partial download"), 0o600); err != nil {
		t.Fatalf("write staging leftover: %v", err)
	}

	now := time.Now().UTC()
	validSize := valid.Size
	corruptSize := corrupt.Size
	lastCompleted := now
	tasks := []core.DownloadTask{
		{
			ID: "dl_it_restart_downloading", Version: corrupt.Version, OS: core.TargetOS, Arch: corrupt.Arch,
			AssetName: corrupt.AssetName, State: core.TaskDownloading,
			BytesDownloaded: 123, BytesTotal: &corruptSize,
			CreatedAt: now.Add(-2 * time.Minute), UpdatedAt: now.Add(-1 * time.Minute),
		},
		{
			ID: "dl_it_restart_verifying", Version: valid.Version, OS: core.TargetOS, Arch: valid.Arch,
			AssetName: valid.AssetName, State: core.TaskVerifying,
			BytesDownloaded: validSize, BytesTotal: &validSize,
			CreatedAt: now.Add(-2 * time.Minute), UpdatedAt: now.Add(-1 * time.Minute),
		},
		{
			ID: "dl_it_restart_succeeded", Version: valid.Version, OS: core.TargetOS, Arch: valid.Arch,
			AssetName: valid.AssetName, State: core.TaskSucceeded,
			BytesDownloaded: validSize, BytesTotal: &validSize,
			CreatedAt: now.Add(-5 * time.Minute), UpdatedAt: now.Add(-4 * time.Minute),
			CompletedAt: &lastCompleted,
		},
	}
	for _, task := range tasks {
		if err := cs1.SaveTask(ctx, task); err != nil {
			t.Fatalf("SaveTask(%s): %v", task.ID, err)
		}
	}
	if err := store1.Close(); err != nil {
		t.Fatalf("close first store: %v", err)
	}

	// --- Restart: new store, new manager on the same data directory. ---
	metadata := newMetadataServer(t, set, nil)
	transport := newDownloadTransport(t, []archiveFixture{valid, corrupt, missing, orphan}, false, "", nil)
	downloader := core.NewHTTPDownloader(core.DownloaderOptions{
		HTTPClient: &http.Client{Transport: transport},
	})
	resolver, err := core.NewResolver(core.ResolverOptions{BaseURL: metadata.URL, CacheTTL: -1})
	if err != nil {
		t.Fatalf("core.NewResolver: %v", err)
	}
	store2, cs2 := openStoreWithCleanup(t, dataDir)
	stack := startManagerAndServer(t, dataDir, store2, cs2, resolver, downloader, nil)

	// Non-terminal tasks become failed(interrupted); the terminal task is kept.
	for _, id := range []string{"dl_it_restart_downloading", "dl_it_restart_verifying"} {
		task, ok, err := stack.manager.Get(ctx, id)
		if err != nil {
			t.Fatalf("manager.Get(%s): %v", id, err)
		}
		if !ok {
			t.Fatalf("task %s disappeared after restart", id)
		}
		if task.State != core.TaskFailed || task.ErrorCode != core.TaskErrorInterrupted {
			t.Errorf("task %s after restart = state %q error %q, want failed/%s",
				id, task.State, task.ErrorCode, core.TaskErrorInterrupted)
		}
		if task.CompletedAt == nil {
			t.Errorf("task %s has no CompletedAt after being marked interrupted", id)
		}
	}
	kept, ok, err := stack.manager.Get(ctx, "dl_it_restart_succeeded")
	if err != nil || !ok {
		t.Fatalf("manager.Get(succeeded task): ok=%v err=%v", ok, err)
	}
	if kept.State != core.TaskSucceeded || kept.ErrorCode != "" {
		t.Errorf("terminal task changed on restart: %+v", kept)
	}

	// Recover keeps only the valid artifact and removes the invalid records.
	artifacts, err := stack.manager.ListArtifacts(ctx)
	if err != nil {
		t.Fatalf("ListArtifacts: %v", err)
	}
	if len(artifacts) != 1 || artifacts[0].Version != valid.Version ||
		artifacts[0].Arch != valid.Arch || artifacts[0].SHA256 != valid.SHA256 {
		t.Fatalf("artifacts after restart = %+v, want only the valid %s/%s artifact", artifacts, valid.Version, valid.Arch)
	}
	if _, ok, err := cs2.GetArtifact(ctx, corrupt.Version, corrupt.Arch); err != nil || ok {
		t.Errorf("corrupt artifact still valid after restart: ok=%v err=%v", ok, err)
	}
	if _, ok, err := cs2.GetArtifact(ctx, missing.Version, missing.Arch); err != nil || ok {
		t.Errorf("missing-file artifact still valid after restart: ok=%v err=%v", ok, err)
	}
	if _, ok, err := cs2.GetArtifact(ctx, valid.Version, valid.Arch); err != nil || !ok {
		t.Errorf("valid artifact not found after restart: ok=%v err=%v", ok, err)
	}
	for name, p := range map[string]string{
		"corrupt artifact file": corruptPath,
		"staging leftover":      stagingLeftover,
		"orphan artifact file":  orphanPath,
	} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s was not cleaned up: err=%v", name, err)
		}
	}
	if entries := stagingEntries(t, dataDir); len(entries) != 0 {
		t.Errorf("staging directory has %d entries after recovery", len(entries))
	}
	resp, body := stack.do(t, http.MethodGet, "/api/v1/core/artifacts", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET artifacts after restart status = %d, body = %s", resp.StatusCode, body)
	}
	apiArtifacts, ok := decodeRawMap(t, body)["artifacts"].([]any)
	if !ok || len(apiArtifacts) != 1 {
		t.Errorf("artifacts API after restart = %s, want exactly the valid artifact", body)
	}

	// Retry the interrupted arm64 target through the real manager: a new task
	// must be created (not the failed task reused) and complete successfully.
	retryTask, created, err := stack.manager.Start(ctx, core.StartDownloadRequest{
		Arch: corrupt.Arch, Version: corrupt.Version,
	})
	if err != nil {
		t.Fatalf("manager.Start(retry): %v", err)
	}
	if !created {
		t.Fatal("retry of an interrupted task reused an existing task/artifact")
	}
	if retryTask.ID == "dl_it_restart_downloading" {
		t.Fatalf("retry reused interrupted task id %q", retryTask.ID)
	}
	retried := stack.waitForTaskTerminal(t, retryTask.ID, 15*time.Second)
	if retried.State != string(core.TaskSucceeded) {
		t.Fatalf("retry task terminal state = %q (%v), want succeeded", retried.State, retried.ErrorCode)
	}
	retriedBytes, err := os.ReadFile(findArtifactFile(t, dataDir, corrupt.AssetName))
	if err != nil {
		t.Fatalf("read retried artifact: %v", err)
	}
	if string(retriedBytes) != string(corrupt.Data) {
		t.Error("retried artifact bytes differ from the fixture")
	}
	artifacts, err = stack.manager.ListArtifacts(ctx)
	if err != nil {
		t.Fatalf("ListArtifacts after retry: %v", err)
	}
	if len(artifacts) != 2 {
		t.Errorf("artifacts after retry = %d, want 2 (amd64 and arm64)", len(artifacts))
	}

	// The existing valid artifact is reused without any new download.
	transportCallsBefore := len(transport.recorded())
	reused, created, err := stack.manager.Start(ctx, core.StartDownloadRequest{
		Arch: valid.Arch, Version: valid.Version,
	})
	if err != nil {
		t.Fatalf("manager.Start(reuse valid): %v", err)
	}
	if created || reused.State != core.TaskSucceeded {
		t.Errorf("reuse of valid artifact: created=%v state=%q, want created=false succeeded", created, reused.State)
	}
	if got := len(transport.recorded()); got != transportCallsBefore {
		t.Errorf("download transport calls after reuse = %d, want unchanged %d", got, transportCallsBefore)
	}
}
