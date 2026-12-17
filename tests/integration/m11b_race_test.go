//go:build integration

package integration

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/sumce/tunflow/internal/core"
)

// beforeCommitGate holds the manager inside CommitArtifact until the task
// context is canceled, then delegates to the real store with the canceled
// context (which rejects the commit). This exercises the window after the
// manager's post-verify context check and before the store commits.
type beforeCommitGate struct {
	core.CoreStore
	entered chan struct{}
	once    sync.Once
}

func (g *beforeCommitGate) CommitArtifact(ctx context.Context, stagingPath string, artifact core.Artifact) error {
	g.once.Do(func() { close(g.entered) })
	select {
	case <-ctx.Done():
	case <-time.After(10 * time.Second):
		return fmt.Errorf("cancel was not observed at the commit boundary")
	}
	return g.CoreStore.CommitArtifact(ctx, stagingPath, artifact)
}

// afterCommitGate lets the real store commit the artifact and then holds the
// manager before it can mark the task succeeded. The task context is canceled
// while the manager is in this window; cancellation must not downgrade the
// already-committed artifact, so the task finishes succeeded.
type afterCommitGate struct {
	core.CoreStore
	committed   chan struct{}
	cancelSeen  chan struct{}
	releaseCh   chan struct{}
	commitOnce  sync.Once
	cancelOnce  sync.Once
	releaseOnce sync.Once
}

func (g *afterCommitGate) CommitArtifact(ctx context.Context, stagingPath string, artifact core.Artifact) error {
	if err := g.CoreStore.CommitArtifact(ctx, stagingPath, artifact); err != nil {
		return err
	}
	g.commitOnce.Do(func() { close(g.committed) })
	select {
	case <-ctx.Done():
	case <-time.After(10 * time.Second):
		return fmt.Errorf("cancel was not observed after commit")
	}
	g.cancelOnce.Do(func() { close(g.cancelSeen) })
	select {
	case <-g.releaseCh:
	case <-time.After(10 * time.Second):
		return fmt.Errorf("test did not release the post-commit gate")
	}
	return nil
}

func (g *afterCommitGate) release() {
	g.releaseOnce.Do(func() { close(g.releaseCh) })
}

// TestCancelAtCommitBoundary deterministically covers the cancel-vs-complete
// race at both sides of the artifact commit. The task must end canceled with
// no artifact when cancellation reaches the store before commit, and must stay
// succeeded with a valid artifact when the commit already completed.
func TestCancelAtCommitBoundary(t *testing.T) {
	fixture := newArchiveFixture(t, integrationVersionA, core.ArchAMD64)
	resolver := &fixedResolver{releases: map[string]core.Release{
		integrationVersionA + "/" + core.ArchAMD64: releaseForFixture(fixture),
	}}

	t.Run("cancel before commit wins", func(t *testing.T) {
		ctx := testContext(t)
		dataDir := t.TempDir()
		downloader := &scriptedDownloader{}
		downloader.setMode(modeOK, fixture.Data, nil)
		realStore, realCore := openStoreWithCleanup(t, dataDir)
		gate := &beforeCommitGate{CoreStore: realCore, entered: make(chan struct{})}
		stack := startManagerAndServer(t, dataDir, realStore, gate, resolver, downloader, nil)

		resp, body := stack.do(t, http.MethodPost, "/api/v1/core/downloads",
			`{"arch":"amd64","version":"`+integrationVersionA+`"}`)
		if resp.StatusCode != http.StatusAccepted {
			t.Fatalf("create status = %d, want 202; body = %s", resp.StatusCode, body)
		}
		task := decodeTask(t, body)
		waitForChannel(t, gate.entered, "commit boundary")

		// Cancellation arrives while the manager has already passed its
		// post-verify context check and is waiting to commit.
		resp, body = stack.do(t, http.MethodPost, "/api/v1/core/downloads/"+task.ID+"/cancel", "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("cancel status = %d, want 200; body = %s", resp.StatusCode, body)
		}
		canceled := decodeTask(t, body)
		if canceled.ID != task.ID || canceled.State != string(core.TaskCanceled) {
			t.Errorf("cancel result = %+v, want canceled task %s", canceled, task.ID)
		}
		artifacts, err := realCore.ListArtifacts(ctx)
		if err != nil {
			t.Fatalf("ListArtifacts: %v", err)
		}
		if len(artifacts) != 0 {
			t.Errorf("artifacts after canceled commit = %+v, want none", artifacts)
		}
		if entries := stagingEntries(t, dataDir); len(entries) != 0 {
			t.Errorf("staging directory has %d entries after canceled commit", len(entries))
		}
	})

	t.Run("cancel after commit keeps succeeded", func(t *testing.T) {
		ctx := testContext(t)
		dataDir := t.TempDir()
		downloader := &scriptedDownloader{}
		downloader.setMode(modeOK, fixture.Data, nil)
		realStore, realCore := openStoreWithCleanup(t, dataDir)
		gate := &afterCommitGate{
			CoreStore:  realCore,
			committed:  make(chan struct{}),
			cancelSeen: make(chan struct{}),
			releaseCh:  make(chan struct{}),
		}
		t.Cleanup(gate.release)
		stack := startManagerAndServer(t, dataDir, realStore, gate, resolver, downloader, nil)

		resp, body := stack.do(t, http.MethodPost, "/api/v1/core/downloads",
			`{"arch":"amd64","version":"`+integrationVersionA+`"}`)
		if resp.StatusCode != http.StatusAccepted {
			t.Fatalf("create status = %d, want 202; body = %s", resp.StatusCode, body)
		}
		task := decodeTask(t, body)
		waitForChannel(t, gate.committed, "artifact commit")

		type cancelResult struct {
			resp *http.Response
			body []byte
			err  error
		}
		cancelCh := make(chan cancelResult, 1)
		go func() {
			r, b, err := httpJSONDo(stack.client, http.MethodPost,
				stack.httpServer.URL+"/api/v1/core/downloads/"+task.ID+"/cancel", "", nil)
			cancelCh <- cancelResult{resp: r, body: b, err: err}
		}()
		waitForChannel(t, gate.cancelSeen, "cancellation after commit")
		select {
		case res := <-cancelCh:
			t.Fatalf("cancel returned before the manager finished the committed task (err=%v)", res.err)
		case <-time.After(100 * time.Millisecond):
		}
		gate.release()

		select {
		case res := <-cancelCh:
			if res.err != nil {
				t.Fatalf("cancel request: %v", res.err)
			}
			if res.resp.StatusCode != http.StatusOK {
				t.Fatalf("cancel status = %d, want 200; body = %s", res.resp.StatusCode, res.body)
			}
			result := decodeTask(t, res.body)
			if result.ID != task.ID || result.State != string(core.TaskSucceeded) || result.ErrorCode != nil {
				t.Errorf("cancel result = %+v, want unchanged succeeded task", result)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("cancel did not return after the post-commit gate was released")
		}
		artifacts, err := realCore.ListArtifacts(ctx)
		if err != nil {
			t.Fatalf("ListArtifacts: %v", err)
		}
		if len(artifacts) != 1 || artifacts[0].Version != fixture.Version {
			t.Errorf("artifacts after committed-then-canceled task = %+v, want the valid artifact", artifacts)
		}
	})
}
