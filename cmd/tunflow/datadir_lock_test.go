package main

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sumce/tunflow/internal/core"
	"github.com/sumce/tunflow/internal/storage"
)

// forbidListen replaces listenFunc with one that fails, so a test can assert
// that the controller never reaches socket binding.
func forbidListen(t *testing.T) {
	t.Helper()
	failListen(t, errors.New("unexpected listen call"))
}

// failListen replaces listenFunc with one that always returns err. The global
// variable is restored when the test finishes.
func failListen(t *testing.T, err error) {
	t.Helper()
	previous := listenFunc
	listenFunc = func(network, address string) (net.Listener, error) {
		return nil, err
	}
	t.Cleanup(func() { listenFunc = previous })
}

func assertDataDirLockAvailable(t *testing.T, dir string) {
	t.Helper()
	lock, err := storage.AcquireDataDirLock(dir)
	if err != nil {
		t.Fatalf("data directory lock was not released: %v", err)
	}
	if err := lock.Release(); err != nil {
		t.Fatalf("release data directory lock: %v", err)
	}
}

func TestRunRejectsSecondInstanceForSameDataDirectory(t *testing.T) {
	calls := fakeListener(t)
	dataDir := t.TempDir()

	ctxA, cancelA := context.WithCancel(context.Background())
	defer cancelA()
	var stderrA bytes.Buffer
	errACh := make(chan error, 1)
	go func() {
		errACh <- run(ctxA, []string{"-data-dir", dataDir, "-listen", "127.0.0.1:19080"}, &stderrA)
	}()

	callA := waitListenCall(t, calls)
	resp := waitForHealth(t, "http://"+callA.actual)
	resp.Body.Close()

	// Seed state that a second instance would destroy if it ran recovery:
	// an active task row and a staging file owned by the running instance.
	obsStore, err := storage.Open(context.Background(), filepath.Join(dataDir, storage.FileName))
	if err != nil {
		t.Fatalf("open observation store: %v", err)
	}
	defer func() { _ = obsStore.Close() }()
	obsCoreStore, err := storage.NewCoreStore(obsStore, dataDir)
	if err != nil {
		t.Fatalf("open observation core store: %v", err)
	}
	const taskID = "dl_datadir_lock_guard"
	now := time.Now().UTC()
	if err := obsCoreStore.SaveTask(context.Background(), core.DownloadTask{
		ID:              taskID,
		Version:         "v1.0.0",
		OS:              core.TargetOS,
		Arch:            core.ArchAMD64,
		AssetName:       "mihomo-linux-amd64-v1.0.0.gz",
		State:           core.TaskDownloading,
		BytesDownloaded: 1,
		CreatedAt:       now,
		UpdatedAt:       now,
	}); err != nil {
		t.Fatalf("seed active task: %v", err)
	}
	stagingPath := filepath.Join(dataDir, "cores", ".staging", "core-19080.tmp")
	stagingContent := []byte("bytes belonging to an in-flight download")
	if err := os.WriteFile(stagingPath, stagingContent, 0o600); err != nil {
		t.Fatalf("seed staging file: %v", err)
	}

	// A second controller for the same data directory, on a different listen
	// address, must fail at the lock and never run recovery.
	ctxB, cancelB := context.WithCancel(context.Background())
	defer cancelB()
	var stderrB bytes.Buffer
	errBCh := make(chan error, 1)
	go func() {
		errBCh <- run(ctxB, []string{"-data-dir", dataDir, "-listen", "127.0.0.1:19081"}, &stderrB)
	}()
	var errB error
	select {
	case errB = <-errBCh:
	case <-time.After(15 * time.Second):
		cancelB()
		t.Fatal("second controller did not fail while the data directory was locked")
	}
	if errB == nil {
		t.Fatal("second controller succeeded on a locked data directory")
	}
	if !errors.Is(errB, storage.ErrDataDirLocked) {
		t.Fatalf("second controller error = %v, want ErrDataDirLocked", errB)
	}
	if !strings.Contains(errB.Error(), "data directory") || !strings.Contains(errB.Error(), "already in use") {
		t.Errorf("second controller error = %q, want readable data directory conflict details", errB)
	}
	if strings.Contains(stderrB.String(), "starting tunflow controller") {
		t.Errorf("second controller reached startup logging despite the lock conflict: %s", stderrB.String())
	}

	gotStaging, err := os.ReadFile(stagingPath)
	if err != nil {
		t.Fatalf("second controller removed the staging file: %v", err)
	}
	if !bytes.Equal(gotStaging, stagingContent) {
		t.Errorf("staging file content = %q, want %q", gotStaging, stagingContent)
	}
	gotTask, ok, err := obsCoreStore.GetTask(context.Background(), taskID)
	if err != nil {
		t.Fatalf("read active task: %v", err)
	}
	if !ok {
		t.Fatal("second controller removed the active task row")
	}
	if gotTask.State != core.TaskDownloading {
		t.Errorf("task state = %q, want %q (second controller must not mark it interrupted)", gotTask.State, core.TaskDownloading)
	}
	if gotTask.ErrorCode != "" {
		t.Errorf("task error code = %q, want empty", gotTask.ErrorCode)
	}
	if err := obsStore.Close(); err != nil {
		t.Fatalf("close observation store: %v", err)
	}

	// Stop the first controller gracefully. Its shutdown must close the
	// database before releasing the lock.
	cancelA()
	if err := waitForRun(t, errACh, 20*time.Second); err != nil {
		t.Fatalf("first controller after cancellation = %v, want nil", err)
	}

	// A fresh controller for the same directory must be able to take over.
	ctxC, cancelC := context.WithCancel(context.Background())
	defer cancelC()
	var stderrC bytes.Buffer
	errCCh := make(chan error, 1)
	go func() {
		errCCh <- run(ctxC, []string{"-data-dir", dataDir, "-listen", "127.0.0.1:19082"}, &stderrC)
	}()
	callC := waitListenCall(t, calls)
	respC := waitForHealth(t, "http://"+callC.actual)
	respC.Body.Close()
	cancelC()
	if err := waitForRun(t, errCCh, 20*time.Second); err != nil {
		t.Fatalf("takeover controller after cancellation = %v, want nil", err)
	}
}

func TestRunRejectsSecondInstanceForSameDataDirectoryAndSamePort(t *testing.T) {
	calls := fakeListener(t)
	dataDir := t.TempDir()

	ctxA, cancelA := context.WithCancel(context.Background())
	defer cancelA()
	var stderrA bytes.Buffer
	errACh := make(chan error, 1)
	go func() {
		errACh <- run(ctxA, []string{"-data-dir", dataDir, "-listen", "127.0.0.1:19090"}, &stderrA)
	}()
	callA := waitListenCall(t, calls)
	resp := waitForHealth(t, "http://"+callA.actual)
	resp.Body.Close()

	var stderrB bytes.Buffer
	errB := run(context.Background(), []string{"-data-dir", dataDir, "-listen", "127.0.0.1:19090"}, &stderrB)
	if !errors.Is(errB, storage.ErrDataDirLocked) {
		t.Fatalf("second controller on same directory and listen address = %v, want ErrDataDirLocked", errB)
	}
	if strings.Contains(stderrB.String(), "starting tunflow controller") {
		t.Errorf("second controller reached startup logging despite the lock conflict: %s", stderrB.String())
	}
	select {
	case call := <-calls:
		t.Errorf("second controller reached the listener despite the lock: %+v", call)
	default:
	}

	cancelA()
	if err := waitForRun(t, errACh, 20*time.Second); err != nil {
		t.Fatalf("first controller after cancellation = %v, want nil", err)
	}
}

func TestRunAllowsInstancesWithDifferentDataDirectories(t *testing.T) {
	calls := fakeListener(t)
	dirA := t.TempDir()
	dirB := t.TempDir()

	ctxA, cancelA := context.WithCancel(context.Background())
	defer cancelA()
	ctxB, cancelB := context.WithCancel(context.Background())
	defer cancelB()

	var stderrA, stderrB bytes.Buffer
	errACh := make(chan error, 1)
	errBCh := make(chan error, 1)
	go func() {
		errACh <- run(ctxA, []string{"-data-dir", dirA, "-listen", "127.0.0.1:19083"}, &stderrA)
	}()
	go func() {
		errBCh <- run(ctxB, []string{"-data-dir", dirB, "-listen", "127.0.0.1:19084"}, &stderrB)
	}()

	urls := make(map[string]string, 2)
	for i := 0; i < 2; i++ {
		call := waitListenCall(t, calls)
		urls[call.requested] = "http://" + call.actual
	}
	for _, requested := range []string{"127.0.0.1:19083", "127.0.0.1:19084"} {
		baseURL, ok := urls[requested]
		if !ok {
			t.Fatalf("no listener call for %q; got %v", requested, urls)
		}
		resp := waitForHealth(t, baseURL)
		resp.Body.Close()
	}
	for _, dir := range []string{dirA, dirB} {
		if _, err := os.Stat(filepath.Join(dir, storage.FileName)); err != nil {
			t.Errorf("database file was not created in %q: %v", dir, err)
		}
	}

	cancelA()
	cancelB()
	if err := waitForRun(t, errACh, 20*time.Second); err != nil {
		t.Fatalf("controller A after cancellation = %v, want nil", err)
	}
	if err := waitForRun(t, errBCh, 20*time.Second); err != nil {
		t.Fatalf("controller B after cancellation = %v, want nil", err)
	}
}

func TestRunReleasesDataDirLockAfterStartupFailures(t *testing.T) {
	t.Run("server.New failure", func(t *testing.T) {
		forbidListen(t)
		dataDir := t.TempDir()
		missingWebDir := filepath.Join(t.TempDir(), "missing-web-ui")
		var stderr bytes.Buffer
		err := run(context.Background(), []string{
			"-data-dir", dataDir,
			"-web-dir", missingWebDir,
			"-listen", "127.0.0.1:0",
		}, &stderr)
		if err == nil || !strings.Contains(err.Error(), "web directory") {
			t.Fatalf("run() with a missing web directory = %v, want a web directory error", err)
		}
		assertDataDirLockAvailable(t, dataDir)
	})

	t.Run("listen failure", func(t *testing.T) {
		failListen(t, errors.New("synthetic listen failure"))
		dataDir := t.TempDir()
		var stderr bytes.Buffer
		err := run(context.Background(), []string{
			"-data-dir", dataDir,
			"-listen", "127.0.0.1:0",
		}, &stderr)
		if err == nil || !strings.Contains(err.Error(), "listen on") {
			t.Fatalf("run() with a failing listener = %v, want a listen error", err)
		}
		assertDataDirLockAvailable(t, dataDir)
	})

	t.Run("storage open failure", func(t *testing.T) {
		forbidListen(t)
		dataDir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dataDir, storage.FileName), 0o700); err != nil {
			t.Fatalf("create database directory: %v", err)
		}
		var stderr bytes.Buffer
		err := run(context.Background(), []string{
			"-data-dir", dataDir,
			"-listen", "127.0.0.1:0",
		}, &stderr)
		if err == nil {
			t.Fatal("run() succeeded with a database path that is a directory")
		}
		assertDataDirLockAvailable(t, dataDir)
	})
}

func TestRunValidatesArgumentsBeforeAcquiringDataDirLock(t *testing.T) {
	forbidListen(t)
	dataDir := filepath.Join(t.TempDir(), "never-created")
	var stderr bytes.Buffer
	err := run(context.Background(), []string{
		"-data-dir", dataDir,
		"-listen", " ",
	}, &stderr)
	if err == nil || !strings.Contains(err.Error(), "-listen must not be empty") {
		t.Fatalf("run() with an empty listen address = %v, want a validation error", err)
	}
	if _, statErr := os.Stat(dataDir); !os.IsNotExist(statErr) {
		t.Errorf("data directory %q was created despite invalid flags (stat error = %v)", dataDir, statErr)
	}
}

func TestRunLockConflictDoesNotTouchDataDirectory(t *testing.T) {
	forbidListen(t)
	dataDir := t.TempDir()
	lock, err := storage.AcquireDataDirLock(dataDir)
	if err != nil {
		t.Fatalf("AcquireDataDirLock: %v", err)
	}
	t.Cleanup(func() { _ = lock.Release() })

	var stderr bytes.Buffer
	err = run(context.Background(), []string{
		"-data-dir", dataDir,
		"-listen", "127.0.0.1:0",
	}, &stderr)
	if err == nil {
		t.Fatal("run() succeeded while the data directory was locked")
	}
	if !errors.Is(err, storage.ErrDataDirLocked) {
		t.Fatalf("run() error = %v, want ErrDataDirLocked", err)
	}
	for _, name := range []string{storage.FileName, "cores"} {
		if _, statErr := os.Stat(filepath.Join(dataDir, name)); !os.IsNotExist(statErr) {
			t.Errorf("%s was created despite the lock conflict (stat error = %v)", name, statErr)
		}
	}
}
