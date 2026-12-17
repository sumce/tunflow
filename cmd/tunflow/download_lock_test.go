package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sumce/tunflow/internal/core"
	"github.com/sumce/tunflow/internal/storage"
)

type controllerTestRelease struct {
	version   string
	arch      string
	assetName string
	data      []byte
	sha256    string
}

func newControllerTestRelease(t *testing.T) controllerTestRelease {
	t.Helper()
	raw := make([]byte, 256<<10)
	if _, err := rand.Read(raw); err != nil {
		t.Fatalf("generate fixture bytes: %v", err)
	}
	var compressed bytes.Buffer
	zw := gzip.NewWriter(&compressed)
	if _, err := zw.Write(raw); err != nil {
		t.Fatalf("write fixture gzip: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close fixture gzip: %v", err)
	}
	sum := sha256.Sum256(compressed.Bytes())
	return controllerTestRelease{
		version:   "v1.19.35",
		arch:      core.ArchAMD64,
		assetName: "mihomo-linux-amd64-compatible-v1.19.35.gz",
		data:      compressed.Bytes(),
		sha256:    hex.EncodeToString(sum[:]),
	}
}

type controllerTestResolver struct {
	release core.Release
}

func (r *controllerTestResolver) Resolve(ctx context.Context, req core.ResolveRequest) (core.Release, error) {
	if err := ctx.Err(); err != nil {
		return core.Release{}, err
	}
	if req.Version != r.release.Version || req.Arch != r.release.Arch {
		return core.Release{}, core.ErrReleaseNotFound
	}
	return r.release, nil
}

// controllerTestDownloader writes exactly 64 KiB, signals, and then waits for
// the test to release it. This lets the test start a conflicting Controller
// after a real download has already opened and filled its staging file.
type controllerTestDownloader struct {
	data      []byte
	staged    chan struct{}
	release   chan struct{}
	stagedOne sync.Once
}

func (d *controllerTestDownloader) Download(ctx context.Context, _ core.Release, destPath string, onProgress func(int64)) error {
	file, err := os.OpenFile(destPath, os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	const firstChunk = 64 << 10
	if _, err := file.Write(d.data[:firstChunk]); err != nil {
		_ = file.Close()
		return err
	}
	if onProgress != nil {
		onProgress(firstChunk)
	}
	d.stagedOne.Do(func() { close(d.staged) })
	select {
	case <-ctx.Done():
		_ = file.Close()
		return ctx.Err()
	case <-d.release:
	}
	if _, err := file.Write(d.data[firstChunk:]); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if onProgress != nil {
		onProgress(int64(len(d.data)))
	}
	return nil
}

func (d *controllerTestDownloader) VerifyGzip(ctx context.Context, _ string, _ int64) error {
	return ctx.Err()
}

type controllerTaskResponse struct {
	ID              string  `json:"id"`
	State           string  `json:"state"`
	ErrorCode       *string `json:"errorCode"`
	BytesDownloaded int64   `json:"bytesDownloaded"`
}

func controllerJSONRequest(t *testing.T, client *http.Client, method, target, body string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, target, strings.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, target, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	return resp.StatusCode, data
}

func TestRunningControllerKeepsRealDownloadSafeFromDuplicateStartup(t *testing.T) {
	fixture := newControllerTestRelease(t)
	release := core.Release{
		Version:     fixture.version,
		OS:          core.TargetOS,
		Arch:        fixture.arch,
		AssetName:   fixture.assetName,
		SizeBytes:   int64(len(fixture.data)),
		SHA256:      fixture.sha256,
		DownloadURL: core.OfficialDownloadBaseURL + "/" + fixture.version + "/" + fixture.assetName,
	}
	downloader := &controllerTestDownloader{
		data:    fixture.data,
		staged:  make(chan struct{}),
		release: make(chan struct{}),
	}
	previousResolver, previousDownloader := newReleaseResolver, newCoreDownloader
	newReleaseResolver = func() (core.ReleaseResolver, error) {
		return &controllerTestResolver{release: release}, nil
	}
	newCoreDownloader = func() core.Downloader { return downloader }
	t.Cleanup(func() {
		newReleaseResolver = previousResolver
		newCoreDownloader = previousDownloader
	})

	calls := fakeListener(t)
	dataDir := t.TempDir()
	ctxA, cancelA := context.WithCancel(context.Background())
	defer cancelA()
	var stderrA bytes.Buffer
	errACh := make(chan error, 1)
	go func() {
		errACh <- run(ctxA, []string{"-data-dir", dataDir, "-listen", "127.0.0.1:19100"}, &stderrA)
	}()
	callA := waitListenCall(t, calls)
	baseURL := "http://" + callA.actual
	health := waitForHealth(t, baseURL)
	health.Body.Close()

	client := &http.Client{Timeout: 10 * time.Second}
	status, body := controllerJSONRequest(t, client, http.MethodPost,
		baseURL+"/api/v1/core/downloads",
		fmt.Sprintf(`{"version":%q,"arch":%q}`, fixture.version, fixture.arch))
	if status != http.StatusAccepted {
		t.Fatalf("create download status = %d, want 202; body = %s", status, body)
	}
	var created controllerTaskResponse
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatalf("decode created task: %v: %s", err, body)
	}

	select {
	case <-downloader.staged:
	case <-time.After(10 * time.Second):
		t.Fatal("download did not write its first staging chunk")
	}
	stagingDir := filepath.Join(dataDir, "cores", ".staging")
	entries, err := os.ReadDir(stagingDir)
	if err != nil {
		t.Fatalf("read staging directory: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("staging entries = %v, want one active staging file", entries)
	}
	stagingPath := filepath.Join(stagingDir, entries[0].Name())
	before, err := os.ReadFile(stagingPath)
	if err != nil {
		t.Fatalf("read staging file: %v", err)
	}
	if len(before) != 64<<10 {
		t.Fatalf("staging size at conflict point = %d, want %d", len(before), 64<<10)
	}

	// A second Controller on the same data directory (different listen
	// address) must fail at the directory lock before recovery or cleanup.
	ctxB, cancelB := context.WithCancel(context.Background())
	defer cancelB()
	var stderrB bytes.Buffer
	errBCh := make(chan error, 1)
	go func() {
		errBCh <- run(ctxB, []string{"-data-dir", dataDir, "-listen", "127.0.0.1:19101"}, &stderrB)
	}()
	errB := waitForRun(t, errBCh, 15*time.Second)
	if !errors.Is(errB, storage.ErrDataDirLocked) {
		t.Fatalf("second controller error = %v, want ErrDataDirLocked", errB)
	}
	after, err := os.ReadFile(stagingPath)
	if err != nil {
		t.Fatalf("staging file after conflict = %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Errorf("staging file changed while second controller was rejected; before=%d after=%d", len(before), len(after))
	}

	// The persisted task row must still describe the active download, not an
	// interrupted task.
	obsStore, err := storage.Open(context.Background(), filepath.Join(dataDir, storage.FileName))
	if err != nil {
		t.Fatalf("open observation store: %v", err)
	}
	obsCoreStore, err := storage.NewCoreStore(obsStore, dataDir)
	if err != nil {
		_ = obsStore.Close()
		t.Fatalf("open observation core store: %v", err)
	}
	storedTask, ok, err := obsCoreStore.GetTask(context.Background(), created.ID)
	if err != nil || !ok {
		_ = obsStore.Close()
		t.Fatalf("read observation task: ok=%v err=%v", ok, err)
	}
	if storedTask.State != core.TaskDownloading || storedTask.ErrorCode != "" {
		_ = obsStore.Close()
		t.Fatalf("stored task during conflict = %+v, want downloading with no error", storedTask)
	}
	if err := obsStore.Close(); err != nil {
		t.Fatalf("close observation store: %v", err)
	}

	// Release the rest of the download; the original Controller must finish
	// successfully and write the expected verified archive.
	close(downloader.release)
	deadline := time.Now().Add(20 * time.Second)
	var final controllerTaskResponse
	for {
		status, body = controllerJSONRequest(t, client, http.MethodGet,
			baseURL+"/api/v1/core/downloads/"+created.ID, "")
		if status != http.StatusOK {
			t.Fatalf("get task status = %d, want 200; body = %s", status, body)
		}
		if err := json.Unmarshal(body, &final); err != nil {
			t.Fatalf("decode task: %v: %s", err, body)
		}
		if final.State == string(core.TaskSucceeded) {
			break
		}
		if final.State == string(core.TaskFailed) || final.State == string(core.TaskCanceled) {
			t.Fatalf("task ended %q during original download: %s", final.State, body)
		}
		if time.Now().After(deadline) {
			t.Fatalf("task did not succeed after duplicate startup was rejected; body = %s", body)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if final.ID != created.ID || final.BytesDownloaded != int64(len(fixture.data)) {
		t.Errorf("final task = %+v, want id %q and %d bytes", final, created.ID, len(fixture.data))
	}
	artifactPath := filepath.Join(dataDir, "cores", "artifacts", fixture.version, core.TargetOS, fixture.arch, fixture.assetName)
	artifactData, err := os.ReadFile(artifactPath)
	if err != nil {
		t.Fatalf("read verified artifact: %v", err)
	}
	if len(artifactData) != len(fixture.data) {
		t.Fatalf("artifact size = %d, want %d", len(artifactData), len(fixture.data))
	}
	sum := sha256.Sum256(artifactData)
	if got := hex.EncodeToString(sum[:]); got != fixture.sha256 {
		t.Errorf("artifact SHA-256 = %s, want %s", got, fixture.sha256)
	}

	cancelA()
	if err := waitForRun(t, errACh, 20*time.Second); err != nil {
		t.Fatalf("original controller after cancellation = %v", err)
	}
}

type controllerCrashConfig struct {
	DataDir     string `json:"dataDir"`
	AddressFile string `json:"addressFile"`
	Version     string `json:"version"`
	Arch        string `json:"arch"`
	AssetName   string `json:"assetName"`
	DataFile    string `json:"dataFile"`
}

// TestControllerCrashHelperProcess is not a normal test: the parent test
// re-executes the test binary with TUNFLOW_CRASH_HELPER=1 so it can run a real
// controller and then terminate it abnormally (SIGKILL/Process.Kill).
func TestControllerCrashHelperProcess(t *testing.T) {
	if os.Getenv("TUNFLOW_CRASH_HELPER") != "1" {
		t.Skip("helper process only; started by TestControllerCrashThenNewInstanceTakesOver")
	}
	configPath := os.Getenv("TUNFLOW_CRASH_CONFIG")
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read helper config: %v", err)
	}
	var config controllerCrashConfig
	if err := json.Unmarshal(raw, &config); err != nil {
		t.Fatalf("decode helper config: %v", err)
	}
	data, err := os.ReadFile(config.DataFile)
	if err != nil {
		t.Fatalf("read helper fixture: %v", err)
	}
	sum := sha256.Sum256(data)
	release := core.Release{
		Version:     config.Version,
		OS:          core.TargetOS,
		Arch:        config.Arch,
		AssetName:   config.AssetName,
		SizeBytes:   int64(len(data)),
		SHA256:      hex.EncodeToString(sum[:]),
		DownloadURL: core.OfficialDownloadBaseURL + "/" + config.Version + "/" + config.AssetName,
	}
	downloader := &controllerTestDownloader{
		data:    data,
		staged:  make(chan struct{}),
		release: make(chan struct{}), // never released: the parent kills this process
	}
	newReleaseResolver = func() (core.ReleaseResolver, error) {
		return &controllerTestResolver{release: release}, nil
	}
	newCoreDownloader = func() core.Downloader { return downloader }
	listenFunc = func(network, address string) (net.Listener, error) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(config.AddressFile, []byte(ln.Addr().String()), 0o600); err != nil {
			_ = ln.Close()
			return nil, err
		}
		return ln, nil
	}
	if err := run(context.Background(), []string{"-data-dir", config.DataDir, "-listen", "127.0.0.1:0"}, os.Stderr); err != nil {
		t.Fatalf("helper run: %v", err)
	}
}

func TestControllerCrashThenNewInstanceTakesOver(t *testing.T) {
	fixture := newControllerTestRelease(t)
	dataDir := t.TempDir()
	evidenceDir := t.TempDir()
	dataFile := filepath.Join(evidenceDir, "fixture.gz")
	if err := os.WriteFile(dataFile, fixture.data, 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	addressFile := filepath.Join(evidenceDir, "address")
	configPath := filepath.Join(evidenceDir, "config.json")
	config := controllerCrashConfig{
		DataDir:     dataDir,
		AddressFile: addressFile,
		Version:     fixture.version,
		Arch:        fixture.arch,
		AssetName:   fixture.assetName,
		DataFile:    dataFile,
	}
	configJSON, err := json.Marshal(config)
	if err != nil {
		t.Fatalf("encode helper config: %v", err)
	}
	if err := os.WriteFile(configPath, configJSON, 0o600); err != nil {
		t.Fatalf("write helper config: %v", err)
	}

	child := exec.Command(os.Args[0], "-test.run=^TestControllerCrashHelperProcess$")
	child.Env = append(os.Environ(),
		"TUNFLOW_CRASH_HELPER=1",
		"TUNFLOW_CRASH_CONFIG="+configPath,
	)
	var childStderr bytes.Buffer
	child.Stderr = &childStderr
	if err := child.Start(); err != nil {
		t.Fatalf("start helper controller: %v", err)
	}
	childExited := false
	t.Cleanup(func() {
		if !childExited && child.Process != nil {
			_ = child.Process.Kill()
			_ = child.Wait()
		}
	})

	deadline := time.Now().Add(20 * time.Second)
	var baseURL string
	for {
		rawAddress, err := os.ReadFile(addressFile)
		if err == nil && len(bytes.TrimSpace(rawAddress)) > 0 {
			baseURL = "http://" + string(bytes.TrimSpace(rawAddress))
			break
		}
		if time.Now().After(deadline) {
			_ = child.Process.Kill()
			_ = child.Wait()
			childExited = true
			t.Fatalf("helper controller did not publish its listen address; stderr = %s", childStderr.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	status, body := controllerJSONRequest(t, client, http.MethodPost,
		baseURL+"/api/v1/core/downloads",
		fmt.Sprintf(`{"version":%q,"arch":%q}`, fixture.version, fixture.arch))
	if status != http.StatusAccepted {
		t.Fatalf("helper create download status = %d, want 202; body = %s", status, body)
	}
	var created controllerTaskResponse
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatalf("decode helper task: %v: %s", err, body)
	}

	stagingDir := filepath.Join(dataDir, "cores", ".staging")
	staged := false
	for time.Now().Before(deadline) {
		entries, err := os.ReadDir(stagingDir)
		if err == nil && len(entries) > 0 {
			status, body := controllerJSONRequest(t, client, http.MethodGet,
				baseURL+"/api/v1/core/downloads/"+created.ID, "")
			var progress controllerTaskResponse
			if status == http.StatusOK && json.Unmarshal(body, &progress) == nil && progress.BytesDownloaded >= 64<<10 {
				staged = true
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !staged {
		taskStatus, taskBody := controllerJSONRequest(t, client, http.MethodGet,
			baseURL+"/api/v1/core/downloads/"+created.ID, "")
		var files []string
		_ = filepath.WalkDir(dataDir, func(path string, entry os.DirEntry, err error) error {
			if err == nil && !entry.IsDir() {
				if info, infoErr := entry.Info(); infoErr == nil {
					files = append(files, fmt.Sprintf("%s:%d", path, info.Size()))
				}
			}
			return nil
		})
		_ = child.Process.Kill()
		_ = child.Wait()
		childExited = true
		t.Fatalf("helper controller did not write a partial staging file before the simulated crash; task GET %d %s; files = %v; stderr = %s",
			taskStatus, taskBody, files, childStderr.String())
	}

	if err := child.Process.Kill(); err != nil {
		t.Fatalf("kill helper controller: %v", err)
	}
	// Exit status is expected to be non-zero after Kill; Cmd.Wait also releases
	// the process's I/O resources.
	_ = child.Wait()
	childExited = true

	// A fresh instance must be able to take over the OS lock, run recovery,
	// mark the killed task interrupted, and then complete a retry.
	previousResolver, previousDownloader := newReleaseResolver, newCoreDownloader
	newReleaseResolver = func() (core.ReleaseResolver, error) {
		return &controllerTestResolver{release: core.Release{
			Version:     fixture.version,
			OS:          core.TargetOS,
			Arch:        fixture.arch,
			AssetName:   fixture.assetName,
			SizeBytes:   int64(len(fixture.data)),
			SHA256:      fixture.sha256,
			DownloadURL: core.OfficialDownloadBaseURL + "/" + fixture.version + "/" + fixture.assetName,
		}}, nil
	}
	releaseCh := make(chan struct{})
	close(releaseCh)
	newCoreDownloader = func() core.Downloader {
		return &controllerTestDownloader{data: fixture.data, staged: make(chan struct{}), release: releaseCh}
	}
	t.Cleanup(func() {
		newReleaseResolver = previousResolver
		newCoreDownloader = previousDownloader
	})

	calls := fakeListener(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stderr bytes.Buffer
	errCh := make(chan error, 1)
	go func() {
		errCh <- run(ctx, []string{"-data-dir", dataDir, "-listen", "127.0.0.1:19110"}, &stderr)
	}()
	call := waitListenCall(t, calls)
	baseURL = "http://" + call.actual
	health := waitForHealth(t, baseURL)
	health.Body.Close()

	status, body = controllerJSONRequest(t, client, http.MethodGet,
		baseURL+"/api/v1/core/downloads/"+created.ID, "")
	if status != http.StatusOK {
		t.Fatalf("recovered task detail status = %d; body = %s", status, body)
	}
	var recovered controllerTaskResponse
	if err := json.Unmarshal(body, &recovered); err != nil {
		t.Fatalf("decode recovered task: %v: %s", err, body)
	}
	if recovered.State != string(core.TaskFailed) || recovered.ErrorCode == nil || *recovered.ErrorCode != core.TaskErrorInterrupted {
		t.Fatalf("task after takeover = %+v, want failed/interrupted", recovered)
	}
	entries, err := os.ReadDir(stagingDir)
	if err != nil {
		t.Fatalf("read staging directory after takeover: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("staging entries after takeover = %v, want empty after recovery", entries)
	}

	status, body = controllerJSONRequest(t, client, http.MethodPost,
		baseURL+"/api/v1/core/downloads",
		fmt.Sprintf(`{"version":%q,"arch":%q}`, fixture.version, fixture.arch))
	if status != http.StatusAccepted {
		t.Fatalf("retry create status = %d, want 202; body = %s", status, body)
	}
	var retried controllerTaskResponse
	if err := json.Unmarshal(body, &retried); err != nil {
		t.Fatalf("decode retry task: %v: %s", err, body)
	}
	deadline = time.Now().Add(20 * time.Second)
	for {
		status, body = controllerJSONRequest(t, client, http.MethodGet,
			baseURL+"/api/v1/core/downloads/"+retried.ID, "")
		if status != http.StatusOK {
			t.Fatalf("retry detail status = %d; body = %s", status, body)
		}
		if err := json.Unmarshal(body, &retried); err != nil {
			t.Fatalf("decode retried task: %v: %s", err, body)
		}
		if retried.State == string(core.TaskSucceeded) {
			break
		}
		if retried.State == string(core.TaskFailed) || retried.State == string(core.TaskCanceled) {
			t.Fatalf("retry task ended %q; body = %s", retried.State, body)
		}
		if time.Now().After(deadline) {
			t.Fatalf("retry did not succeed after takeover; body = %s", body)
		}
		time.Sleep(20 * time.Millisecond)
	}
	artifactPath := filepath.Join(dataDir, "cores", "artifacts", fixture.version, core.TargetOS, fixture.arch, fixture.assetName)
	artifactData, err := os.ReadFile(artifactPath)
	if err != nil {
		t.Fatalf("read artifact after takeover: %v", err)
	}
	sum := sha256.Sum256(artifactData)
	if got := hex.EncodeToString(sum[:]); got != fixture.sha256 {
		t.Errorf("artifact SHA-256 after takeover = %s, want %s", got, fixture.sha256)
	}

	cancel()
	if err := waitForRun(t, errCh, 20*time.Second); err != nil {
		t.Fatalf("takeover controller after cancellation = %v", err)
	}
}
