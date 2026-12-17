package storage

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sumce/tunflow/internal/core"
)

func TestSaveGetTaskRoundTrip(t *testing.T) {
	ctx := testContext(t)
	cs, store, _ := newTestCoreStore(t)

	created := testBaseTime()
	updated := created.Add(time.Second)
	total := int64(22782316)
	task := testActiveTask("task-1", created, core.TaskDownloading)
	task.UpdatedAt = updated
	task.BytesDownloaded = 1024
	task.BytesTotal = &total

	if err := cs.SaveTask(ctx, task); err != nil {
		t.Fatalf("SaveTask(): %v", err)
	}
	got, found, err := cs.GetTask(ctx, "task-1")
	if err != nil {
		t.Fatalf("GetTask(): %v", err)
	}
	if !found {
		t.Fatal("GetTask() did not find the saved task")
	}
	if !reflect.DeepEqual(got, task) {
		t.Errorf("GetTask() = %+v, want %+v", got, task)
	}

	var createdAt string
	if err := store.DB().QueryRowContext(ctx,
		`SELECT created_at FROM core_downloads WHERE id = ?`, "task-1").Scan(&createdAt); err != nil {
		t.Fatalf("read created_at: %v", err)
	}
	if createdAt != "2026-12-17T10:00:00Z" {
		t.Errorf("stored created_at = %q, want UTC RFC3339 %q", createdAt, "2026-12-17T10:00:00Z")
	}

	if _, found, err := cs.GetTask(ctx, "missing"); err != nil || found {
		t.Errorf("GetTask(missing) = (found=%v, err=%v), want (false, nil)", found, err)
	}
	if _, _, err := cs.GetTask(ctx, ""); err == nil {
		t.Error("GetTask(empty id) succeeded, want error")
	}

	// Updating an existing task must update the row, not insert a duplicate.
	completed := created.Add(2 * time.Second)
	task.State = core.TaskFailed
	task.ErrorCode = core.TaskErrorChecksumMismatch
	task.UpdatedAt = completed
	task.CompletedAt = &completed
	if err := cs.SaveTask(ctx, task); err != nil {
		t.Fatalf("SaveTask() update: %v", err)
	}
	got, found, err = cs.GetTask(ctx, "task-1")
	if err != nil || !found {
		t.Fatalf("GetTask() after update = (found=%v, err=%v)", found, err)
	}
	if !reflect.DeepEqual(got, task) {
		t.Errorf("task after update = %+v, want %+v", got, task)
	}
	if rows := countRows(t, ctx, store.DB(), `SELECT COUNT(*) FROM core_downloads`); rows != 1 {
		t.Errorf("core_downloads rows after update = %d, want 1", rows)
	}
}

func TestSaveTaskValidation(t *testing.T) {
	ctx := testContext(t)
	cs, store, _ := newTestCoreStore(t)

	base := testActiveTask("task-1", testBaseTime(), core.TaskDownloading)
	zeroTime := time.Time{}

	cases := []struct {
		name   string
		mutate func(task *core.DownloadTask)
	}{
		{"empty id", func(task *core.DownloadTask) { task.ID = "" }},
		{"control character id", func(task *core.DownloadTask) { task.ID = "task\x00" }},
		{"long id", func(task *core.DownloadTask) { task.ID = strings.Repeat("a", 129) }},
		{"version without prefix", func(task *core.DownloadTask) { task.Version = "1.19.35" }},
		{"version leading zero", func(task *core.DownloadTask) { task.Version = "v01.2.3" }},
		{"version traversal", func(task *core.DownloadTask) { task.Version = "v1.2.3/../../x" }},
		{"unsupported os", func(task *core.DownloadTask) { task.OS = "windows" }},
		{"unsupported arch", func(task *core.DownloadTask) { task.Arch = "386" }},
		{"asset name with slash", func(task *core.DownloadTask) { task.AssetName = "a/b.gz" }},
		{"asset name dotdot", func(task *core.DownloadTask) { task.AssetName = "a..b.gz" }},
		{"invalid state", func(task *core.DownloadTask) { task.State = "paused" }},
		{"negative bytes downloaded", func(task *core.DownloadTask) { task.BytesDownloaded = -1 }},
		{"zero bytes total", func(task *core.DownloadTask) {
			total := int64(0)
			task.BytesTotal = &total
		}},
		{"unknown error code", func(task *core.DownloadTask) { task.ErrorCode = "something_else" }},
		{"failed without error code", func(task *core.DownloadTask) {
			task.State = core.TaskFailed
			task.ErrorCode = ""
		}},
		{"succeeded with error code", func(task *core.DownloadTask) {
			task.State = core.TaskSucceeded
			task.ErrorCode = core.TaskErrorDownloadFailed
		}},
		{"canceled with error code", func(task *core.DownloadTask) {
			task.State = core.TaskCanceled
			task.ErrorCode = core.TaskErrorDownloadFailed
		}},
		{"zero created at", func(task *core.DownloadTask) { task.CreatedAt = zeroTime }},
		{"zero updated at", func(task *core.DownloadTask) { task.UpdatedAt = zeroTime }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			task := base
			tc.mutate(&task)
			if err := cs.SaveTask(ctx, task); err == nil {
				t.Fatalf("SaveTask() succeeded for invalid task %+v", task)
			}
		})
	}
	if rows := countRows(t, ctx, store.DB(), `SELECT COUNT(*) FROM core_downloads`); rows != 0 {
		t.Fatalf("core_downloads rows after rejected saves = %d, want 0", rows)
	}

	// An asset name is allowed to be empty while metadata is resolving.
	resolving := testActiveTask("resolving", testBaseTime(), core.TaskResolving)
	resolving.AssetName = ""
	if err := cs.SaveTask(ctx, resolving); err != nil {
		t.Fatalf("SaveTask(resolving without asset) = %v, want nil", err)
	}
}

func TestListTasksOrderAndLimit(t *testing.T) {
	ctx := testContext(t)
	cs, _, _ := newTestCoreStore(t)

	base := testBaseTime()
	inputs := []core.DownloadTask{
		testActiveTask("a", base, core.TaskDownloading),
		testActiveTask("b", base, core.TaskDownloading),
		testActiveTask("c", base.Add(time.Second), core.TaskDownloading),
		testActiveTask("d", base.Add(2*time.Second), core.TaskDownloading),
	}
	for _, task := range inputs {
		if err := cs.SaveTask(ctx, task); err != nil {
			t.Fatalf("SaveTask(%s): %v", task.ID, err)
		}
	}

	ids := func(tasks []core.DownloadTask) []string {
		result := make([]string, 0, len(tasks))
		for _, task := range tasks {
			result = append(result, task.ID)
		}
		return result
	}

	cases := []struct {
		name  string
		limit int
		want  []string
	}{
		// Same created_at ties are ordered by descending ID for determinism.
		{"zero uses default", 0, []string{"d", "c", "b", "a"}},
		{"negative uses default", -3, []string{"d", "c", "b", "a"}},
		{"limit smaller than result", 2, []string{"d", "c"}},
		{"limit three", 3, []string{"d", "c", "b"}},
		{"large limit is capped but returns all rows", 1000, []string{"d", "c", "b", "a"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tasks, err := cs.ListTasks(ctx, tc.limit)
			if err != nil {
				t.Fatalf("ListTasks(%d): %v", tc.limit, err)
			}
			if got := ids(tasks); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("ListTasks(%d) ids = %v, want %v", tc.limit, got, tc.want)
			}
		})
	}

	emptyStore, _, _ := newTestCoreStore(t)
	empty, err := emptyStore.ListTasks(ctx, 0)
	if err != nil {
		t.Fatalf("ListTasks() on empty store: %v", err)
	}
	if empty == nil {
		t.Error("ListTasks() returned a nil slice, want an empty slice")
	}
	if len(empty) != 0 {
		t.Errorf("ListTasks() on empty store returned %d tasks, want 0", len(empty))
	}
}

func TestTaskHistoryLimit(t *testing.T) {
	ctx := testContext(t)
	cs, store, _ := newTestCoreStore(t)
	base := testBaseTime()

	// The active task is older than all terminal tasks and must never be
	// pruned, even though it is outside the newest 50 rows.
	active := testActiveTask("active-task", base.Add(-time.Hour), core.TaskDownloading)
	if err := cs.SaveTask(ctx, active); err != nil {
		t.Fatalf("SaveTask(active): %v", err)
	}

	for i := 0; i < taskHistoryLimit+5; i++ {
		task := testTerminalTask(fmt.Sprintf("task-%02d", i), base.Add(time.Duration(i)*time.Second), core.TaskSucceeded)
		if err := cs.SaveTask(ctx, task); err != nil {
			t.Fatalf("SaveTask(task-%02d): %v", i, err)
		}
	}

	terminalCount := countRows(t, ctx, store.DB(),
		`SELECT COUNT(*) FROM core_downloads WHERE state IN ('succeeded', 'failed', 'canceled')`)
	if terminalCount != taskHistoryLimit {
		t.Errorf("terminal task rows = %d, want %d", terminalCount, taskHistoryLimit)
	}
	if total := countRows(t, ctx, store.DB(), `SELECT COUNT(*) FROM core_downloads`); total != taskHistoryLimit+1 {
		t.Errorf("total task rows = %d, want %d (active task must be kept)", total, taskHistoryLimit+1)
	}
	for i := 0; i < 5; i++ {
		if _, found, err := cs.GetTask(ctx, fmt.Sprintf("task-%02d", i)); err != nil || found {
			t.Errorf("old task task-%02d = (found=%v, err=%v), want pruned", i, found, err)
		}
	}
	for i := 5; i < taskHistoryLimit+5; i++ {
		if _, found, err := cs.GetTask(ctx, fmt.Sprintf("task-%02d", i)); err != nil || !found {
			t.Errorf("recent task task-%02d = (found=%v, err=%v), want kept", i, found, err)
		}
	}
	if _, found, err := cs.GetTask(ctx, "active-task"); err != nil || !found {
		t.Errorf("active task = (found=%v, err=%v), want kept", found, err)
	}
}

func TestTaskHistoryPruneFailureRollsBackSave(t *testing.T) {
	ctx := testContext(t)
	cs, store, _ := newTestCoreStore(t)
	base := testBaseTime()

	for i := 0; i < taskHistoryLimit; i++ {
		task := testTerminalTask(fmt.Sprintf("task-%02d", i), base.Add(time.Duration(i)*time.Second), core.TaskSucceeded)
		if err := cs.SaveTask(ctx, task); err != nil {
			t.Fatalf("SaveTask(task-%02d): %v", i, err)
		}
	}

	if _, err := store.DB().ExecContext(ctx,
		`CREATE TRIGGER block_task_delete BEFORE DELETE ON core_downloads
		 BEGIN SELECT RAISE(ABORT, 'delete blocked'); END`); err != nil {
		t.Fatalf("create trigger: %v", err)
	}

	extra := testTerminalTask("task-50", base.Add(50*time.Second), core.TaskSucceeded)
	if err := cs.SaveTask(ctx, extra); err == nil {
		t.Fatal("SaveTask() succeeded while history pruning was blocked")
	}
	// The upsert and the pruning share one transaction, so the new task must
	// not be visible and the existing history must be intact.
	if _, found, err := cs.GetTask(ctx, "task-50"); err != nil || found {
		t.Errorf("task-50 after failed save = (found=%v, err=%v), want absent", found, err)
	}
	if rows := countRows(t, ctx, store.DB(), `SELECT COUNT(*) FROM core_downloads`); rows != taskHistoryLimit {
		t.Errorf("core_downloads rows after failed save = %d, want %d", rows, taskHistoryLimit)
	}
	if _, found, err := cs.GetTask(ctx, "task-00"); err != nil || !found {
		t.Errorf("oldest task after failed save = (found=%v, err=%v), want still present", found, err)
	}

	if _, err := store.DB().ExecContext(ctx, `DROP TRIGGER block_task_delete`); err != nil {
		t.Fatalf("drop trigger: %v", err)
	}
	if err := cs.SaveTask(ctx, extra); err != nil {
		t.Fatalf("SaveTask() after unblocking pruning: %v", err)
	}
	if rows := countRows(t, ctx, store.DB(), `SELECT COUNT(*) FROM core_downloads`); rows != taskHistoryLimit {
		t.Errorf("core_downloads rows after successful save = %d, want %d", rows, taskHistoryLimit)
	}
	if _, found, err := cs.GetTask(ctx, "task-50"); err != nil || !found {
		t.Errorf("task-50 after successful save = (found=%v, err=%v), want present", found, err)
	}
	if _, found, err := cs.GetTask(ctx, "task-00"); err != nil || found {
		t.Errorf("task-00 after successful save = (found=%v, err=%v), want pruned", found, err)
	}
}

func TestMarkInterruptedTasks(t *testing.T) {
	ctx := testContext(t)
	cs, store, _ := newTestCoreStore(t)
	base := testBaseTime()

	activeStates := []core.TaskState{core.TaskResolving, core.TaskDownloading, core.TaskVerifying}
	terminalStates := []core.TaskState{core.TaskSucceeded, core.TaskFailed, core.TaskCanceled}

	for i, state := range activeStates {
		task := testActiveTask(fmt.Sprintf("active-%d", i), base.Add(time.Duration(i)*time.Second), state)
		task.BytesDownloaded = int64(i)
		if err := cs.SaveTask(ctx, task); err != nil {
			t.Fatalf("SaveTask(active-%d): %v", i, err)
		}
	}
	for i, state := range terminalStates {
		task := testTerminalTask(fmt.Sprintf("terminal-%d", i), base.Add(time.Duration(i+10)*time.Second), state)
		if err := cs.SaveTask(ctx, task); err != nil {
			t.Fatalf("SaveTask(terminal-%d): %v", i, err)
		}
	}

	before := make(map[string]core.DownloadTask)
	for i := range activeStates {
		id := fmt.Sprintf("active-%d", i)
		task, found, err := cs.GetTask(ctx, id)
		if err != nil || !found {
			t.Fatalf("GetTask(%s) = (found=%v, err=%v)", id, found, err)
		}
		before[id] = task
	}
	for i := range terminalStates {
		id := fmt.Sprintf("terminal-%d", i)
		task, found, err := cs.GetTask(ctx, id)
		if err != nil || !found {
			t.Fatalf("GetTask(%s) = (found=%v, err=%v)", id, found, err)
		}
		before[id] = task
	}

	now := base.Add(time.Hour)
	changed, err := cs.MarkInterruptedTasks(ctx, now)
	if err != nil {
		t.Fatalf("MarkInterruptedTasks(): %v", err)
	}
	if changed != len(activeStates) {
		t.Errorf("MarkInterruptedTasks() changed %d rows, want %d", changed, len(activeStates))
	}

	for i := range activeStates {
		id := fmt.Sprintf("active-%d", i)
		got, found, err := cs.GetTask(ctx, id)
		if err != nil || !found {
			t.Fatalf("GetTask(%s) after interruption = (found=%v, err=%v)", id, found, err)
		}
		want := before[id]
		want.State = core.TaskFailed
		want.ErrorCode = core.TaskErrorInterrupted
		want.UpdatedAt = now
		completed := now
		want.CompletedAt = &completed
		if !reflect.DeepEqual(got, want) {
			t.Errorf("interrupted task %s = %+v, want %+v", id, got, want)
		}
	}
	for i := range terminalStates {
		id := fmt.Sprintf("terminal-%d", i)
		got, found, err := cs.GetTask(ctx, id)
		if err != nil || !found {
			t.Fatalf("GetTask(%s) after interruption = (found=%v, err=%v)", id, found, err)
		}
		if !reflect.DeepEqual(got, before[id]) {
			t.Errorf("terminal task %s changed = %+v, want %+v", id, got, before[id])
		}
	}

	// A second call finds nothing active and leaves interrupted tasks alone.
	secondNow := now.Add(time.Minute)
	changed, err = cs.MarkInterruptedTasks(ctx, secondNow)
	if err != nil {
		t.Fatalf("second MarkInterruptedTasks(): %v", err)
	}
	if changed != 0 {
		t.Errorf("second MarkInterruptedTasks() changed %d rows, want 0", changed)
	}
	got, _, err := cs.GetTask(ctx, "active-0")
	if err != nil {
		t.Fatalf("GetTask(active-0): %v", err)
	}
	if !got.UpdatedAt.Equal(now) || got.CompletedAt == nil || !got.CompletedAt.Equal(now) {
		t.Errorf("interrupted task timestamps changed by second call: updated=%v completed=%v", got.UpdatedAt, got.CompletedAt)
	}

	if _, err := cs.MarkInterruptedTasks(ctx, time.Time{}); err == nil {
		t.Error("MarkInterruptedTasks(zero time) succeeded, want error")
	}

	// Terminal rows remain untouched and still carry their original error codes.
	failed, _, err := cs.GetTask(ctx, "terminal-1")
	if err != nil {
		t.Fatalf("GetTask(terminal-1): %v", err)
	}
	if failed.ErrorCode != core.TaskErrorDownloadFailed {
		t.Errorf("failed terminal task error code = %q, want %q", failed.ErrorCode, core.TaskErrorDownloadFailed)
	}
	if count := countRows(t, ctx, store.DB(),
		`SELECT COUNT(*) FROM core_downloads WHERE error_code = ?`, core.TaskErrorInterrupted); count != len(activeStates) {
		t.Errorf("interrupted task rows = %d, want %d", count, len(activeStates))
	}
}
