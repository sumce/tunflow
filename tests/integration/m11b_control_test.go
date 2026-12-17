//go:build integration

package integration

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/sumce/tunflow/internal/core"
)

// fixedResolver maps (version, arch) to a canned trusted Release. It is used
// only for the manager/API/control-flow test, where the downloader is also
// scripted; the full-chain test uses the real resolver instead.
type fixedResolver struct {
	mu       sync.Mutex
	calls    int
	releases map[string]core.Release // key: version+"/"+arch
}

func (r *fixedResolver) Resolve(ctx context.Context, req core.ResolveRequest) (core.Release, error) {
	r.mu.Lock()
	r.calls++
	r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return core.Release{}, err
	}
	rel, ok := r.releases[req.Version+"/"+req.Arch]
	if !ok {
		return core.Release{}, fmt.Errorf("no stub release for %s/%s: %w",
			req.Version, req.Arch, core.ErrReleaseNotFound)
	}
	return rel, nil
}

func (r *fixedResolver) callCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

type downloadMode int

const (
	modeBlock downloadMode = iota
	modeOK
	modeFail
)

// scriptedDownloader is a controllable core.Downloader. modeBlock holds the
// task after signaling start until the task context is canceled and the test
// allows the Download call to return; this makes cancellation waiting and
// state transitions deterministic.
type scriptedDownloader struct {
	mu        sync.Mutex
	mode      downloadMode
	data      []byte
	failErr   error
	started   chan struct{}
	canceled  chan struct{}
	proceed   chan struct{}
	downloads int
	verifies  int
}

func (d *scriptedDownloader) setMode(mode downloadMode, data []byte, failErr error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.mode = mode
	d.data = data
	d.failErr = failErr
	d.started = nil
	d.canceled = nil
	d.proceed = nil
}

func (d *scriptedDownloader) Download(ctx context.Context, release core.Release, destPath string, onProgress func(int64)) error {
	d.mu.Lock()
	mode, data, failErr := d.mode, d.data, d.failErr
	started := make(chan struct{})
	canceled := make(chan struct{})
	proceed := make(chan struct{})
	d.started, d.canceled, d.proceed = started, canceled, proceed
	d.downloads++
	d.mu.Unlock()
	close(started)

	switch mode {
	case modeBlock:
		select {
		case <-ctx.Done():
			close(canceled)
		case <-time.After(15 * time.Second):
			return fmt.Errorf("scripted downloader timed out waiting for cancellation")
		}
		select {
		case <-proceed:
		case <-time.After(15 * time.Second):
			return fmt.Errorf("scripted downloader timed out waiting for the test to proceed")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return fmt.Errorf("scripted downloader was released without cancellation")
	case modeFail:
		if failErr == nil {
			failErr = core.ErrDownloadFailed
		}
		return failErr
	case modeOK:
		if err := os.WriteFile(destPath, data, 0o600); err != nil {
			return err
		}
		if onProgress != nil {
			onProgress(int64(len(data)))
		}
		return nil
	default:
		return fmt.Errorf("unknown scripted download mode")
	}
}

func (d *scriptedDownloader) VerifyGzip(ctx context.Context, _ string, _ int64) error {
	d.mu.Lock()
	d.verifies++
	d.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	return nil
}

func (d *scriptedDownloader) waitStarted(t *testing.T) (canceledCh, proceedCh chan struct{}) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		d.mu.Lock()
		started, canceled, proceed := d.started, d.canceled, d.proceed
		d.mu.Unlock()
		if started != nil {
			select {
			case <-started:
				return canceled, proceed
			case <-time.After(time.Until(deadline)):
				t.Fatal("timed out waiting for the scripted download to start")
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("scripted download never started")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (d *scriptedDownloader) downloadCalls() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.downloads
}

// onceCloser returns a function that closes ch at most once.
func onceCloser(ch chan struct{}) func() {
	var once sync.Once
	return func() { once.Do(func() { close(ch) }) }
}
