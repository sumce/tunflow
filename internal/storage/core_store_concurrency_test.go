package storage

import (
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/sumce/tunflow/internal/core"
)

// TestCoreStoreConcurrentAccess calls SaveTask, task reads, PrepareStaging,
// CommitArtifact, artifact reads and Recover back to back from several
// goroutines. It exercises the mutex around file operations and the SQLite
// write serialisation at the same time.
func TestCoreStoreConcurrentAccess(t *testing.T) {
	ctx := testContext(t)
	cs, _, _ := newTestCoreStore(t)
	base := testBaseTime()
	const workers = 6

	var wg sync.WaitGroup
	errCh := make(chan error, workers*8)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()

			id := fmt.Sprintf("task-%d", i)
			task := testActiveTask(id, base.Add(time.Duration(i)*time.Second), core.TaskDownloading)
			task.BytesDownloaded = int64(i * 100)
			if err := cs.SaveTask(ctx, task); err != nil {
				errCh <- fmt.Errorf("SaveTask(%s): %w", id, err)
				return
			}
			if _, found, err := cs.GetTask(ctx, id); err != nil || !found {
				errCh <- fmt.Errorf("GetTask(%s): found=%v err=%v", id, found, err)
				return
			}

			version := fmt.Sprintf("v1.1.%d", i)
			asset := testAssetName("amd64", version)
			content := []byte(fmt.Sprintf("archive-%d", i))
			artifact := testArtifact(version, "amd64", asset, content, base.Add(time.Duration(i)*time.Minute))

			staging, err := cs.PrepareStaging(ctx, version, "amd64", asset, int64(len(content)))
			if err != nil {
				errCh <- fmt.Errorf("PrepareStaging(%s): %w", version, err)
				return
			}
			if err := os.WriteFile(staging, content, 0o600); err != nil {
				errCh <- fmt.Errorf("write staging(%s): %w", version, err)
				return
			}
			if err := cs.CommitArtifact(ctx, staging, artifact); err != nil {
				errCh <- fmt.Errorf("CommitArtifact(%s): %w", version, err)
				return
			}
			if _, found, err := cs.GetArtifact(ctx, version, "amd64"); err != nil || !found {
				errCh <- fmt.Errorf("GetArtifact(%s): found=%v err=%v", version, found, err)
				return
			}
			if _, err := cs.ListTasks(ctx, 0); err != nil {
				errCh <- fmt.Errorf("ListTasks(): %w", err)
				return
			}
			if _, err := cs.ListArtifacts(ctx); err != nil {
				errCh <- fmt.Errorf("ListArtifacts(): %w", err)
				return
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Errorf("%v", err)
	}

	tasks, err := cs.ListTasks(ctx, 0)
	if err != nil {
		t.Fatalf("ListTasks() after concurrent work: %v", err)
	}
	if len(tasks) != workers {
		t.Errorf("ListTasks() returned %d tasks, want %d", len(tasks), workers)
	}
	artifacts, err := cs.ListArtifacts(ctx)
	if err != nil {
		t.Fatalf("ListArtifacts() after concurrent work: %v", err)
	}
	if len(artifacts) != workers {
		t.Errorf("ListArtifacts() returned %d artifacts, want %d", len(artifacts), workers)
	}

	if err := cs.Recover(ctx); err != nil {
		t.Fatalf("Recover() after concurrent work: %v", err)
	}
	artifacts, err = cs.ListArtifacts(ctx)
	if err != nil {
		t.Fatalf("ListArtifacts() after Recover: %v", err)
	}
	if len(artifacts) != workers {
		t.Errorf("ListArtifacts() after Recover returned %d artifacts, want %d", len(artifacts), workers)
	}
}
