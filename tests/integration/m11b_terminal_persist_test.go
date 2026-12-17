//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/sumce/tunflow/internal/core"
)

// TestCancelWithRealSQLiteWriteContention holds a real SQLite write lock while
// cancellation finishes. The cancel endpoint must not return an older active
// record as HTTP 200; after the lock is released the same task must become a
// consistent canceled result without restarting the Controller.
func TestCancelWithRealSQLiteWriteContention(t *testing.T) {
	ctx := testContext(t)
	fixture := newArchiveFixture(t, "v1.19.35", core.ArchAMD64)
	resolver := &fixedResolver{releases: map[string]core.Release{
		"v1.19.35/amd64": releaseForFixture(fixture),
	}}
	downloader := &scriptedDownloader{}
	downloader.setMode(modeBlock, nil, nil)
	stack := startTestStack(t, t.TempDir(), resolver, downloader, nil)

	resp, data := stack.do(t, http.MethodPost, "/api/v1/core/downloads",
		`{"arch":"amd64","version":"v1.19.35"}`)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("create status = %d, want 202; body = %s", resp.StatusCode, data)
	}
	created := decodeTask(t, data)
	canceled, proceed := downloader.waitStarted(t)

	// A second connection to the same database holds the write lock.
	conn, err := stack.store.DB().Conn(ctx)
	if err != nil {
		t.Fatalf("acquire SQLite connection: %v", err)
	}
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		_ = conn.Close()
		t.Fatalf("hold SQLite write lock: %v", err)
	}
	locked := true
	releaseLock := func() {
		if !locked {
			return
		}
		locked = false
		_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
		_ = conn.Close()
	}
	defer releaseLock()

	type cancelOutcome struct {
		status int
		body   []byte
		err    error
	}
	cancelCh := make(chan cancelOutcome, 1)
	go func() {
		r, b, err := httpJSONDo(stack.client, http.MethodPost,
			stack.httpServer.URL+"/api/v1/core/downloads/"+created.ID+"/cancel", "", nil)
		status := 0
		if r != nil {
			status = r.StatusCode
		}
		cancelCh <- cancelOutcome{status: status, body: b, err: err}
	}()

	// Let the downloader observe the cancellation, then let it return so the
	// manager reaches terminal finalization while the database is still locked.
	waitForChannel(t, canceled, "downloader cancellation")
	close(proceed)

	var outcome cancelOutcome
	select {
	case outcome = <-cancelCh:
	case <-time.After(30 * time.Second):
		t.Fatal("cancel request did not complete within 30s")
	}
	if outcome.err != nil {
		t.Fatalf("cancel request error: %v", outcome.err)
	}
	if outcome.status == http.StatusOK {
		task := decodeTask(t, outcome.body)
		t.Fatalf("cancel with locked database returned 200 state %q; must be terminal or an error", task.State)
	}
	if outcome.status != http.StatusInternalServerError {
		t.Fatalf("cancel with locked database status = %d, want 500; body = %s", outcome.status, outcome.body)
	}
	var errBody map[string]any
	if err := json.Unmarshal(outcome.body, &errBody); err != nil {
		t.Fatalf("cancel error body is not JSON: %v: %s", err, outcome.body)
	}
	if errBody["error"] != "internal_error" {
		t.Errorf("cancel error code = %v, want internal_error", errBody["error"])
	}

	// While the database is still locked, list/detail must describe the task
	// consistently as a terminal cancellation instead of an older active state
	// or an empty list.
	detail := stack.getTask(t, created.ID)
	if detail.State != string(core.TaskCanceled) {
		t.Errorf("detail while pending persistence = state %q, want canceled", detail.State)
	}
	resp, data = stack.do(t, http.MethodGet, "/api/v1/core/downloads", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list status = %d, want 200; body = %s", resp.StatusCode, data)
	}
	var list struct {
		Active *taskResponse  `json:"active"`
		Recent []taskResponse `json:"recent"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		t.Fatalf("decode list: %v: %s", err, data)
	}
	if list.Active != nil {
		t.Errorf("list active while pending cancel = %+v, want nil", list.Active)
	}
	foundCanceled := false
	for _, task := range list.Recent {
		if task.ID == created.ID && task.State == string(core.TaskCanceled) {
			foundCanceled = true
		}
	}
	if !foundCanceled {
		t.Errorf("list recent = %+v, want the canceled task", list.Recent)
	}

	// Release the write lock. Repeated cancel must now confirm and persist the
	// terminal state without a Controller restart.
	releaseLock()
	deadline := time.Now().Add(15 * time.Second)
	var final taskResponse
	for {
		resp, data = stack.do(t, http.MethodPost, "/api/v1/core/downloads/"+created.ID+"/cancel", "")
		if resp.StatusCode == http.StatusOK {
			final = decodeTask(t, data)
			if final.State == string(core.TaskCanceled) {
				break
			}
			t.Fatalf("cancel after unlock returned state %q, want canceled", final.State)
		}
		if resp.StatusCode != http.StatusInternalServerError {
			t.Fatalf("cancel after unlock status = %d, want 200 or bounded 500 retry; body = %s", resp.StatusCode, data)
		}
		if time.Now().After(deadline) {
			t.Fatalf("cancel did not recover after releasing the SQLite lock; last body = %s", data)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if final.ID != created.ID {
		t.Errorf("cancel id = %q, want %q", final.ID, created.ID)
	}
	if final.ErrorCode != nil {
		t.Errorf("canceled task errorCode = %v, want null", *final.ErrorCode)
	}

	stored, ok, err := stack.coreStore.GetTask(ctx, created.ID)
	if err != nil || !ok {
		t.Fatalf("stored task: ok=%v err=%v", ok, err)
	}
	if stored.State != core.TaskCanceled || stored.ErrorCode != "" {
		t.Errorf("stored task = %+v, want canceled with no error code", stored)
	}

	detail = stack.getTask(t, created.ID)
	if detail.State != string(core.TaskCanceled) {
		t.Errorf("final detail state = %q, want canceled", detail.State)
	}

	// Repeated cancellation stays idempotent and consistent.
	resp, data = stack.do(t, http.MethodPost, "/api/v1/core/downloads/"+created.ID+"/cancel", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("repeated cancel status = %d, want 200; body = %s", resp.StatusCode, data)
	}
	repeated := decodeTask(t, data)
	if repeated.State != string(core.TaskCanceled) {
		t.Errorf("repeated cancel state = %q, want canceled", repeated.State)
	}
}
