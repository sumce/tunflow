//go:build integration

package integration

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sumce/tunflow/internal/core"
)

// TestFullDownloadFlowWithRealResolverDownloaderStorageAndAPI exercises the
// complete M1.1-B path with production components: a local httptest server
// stands in for the GitHub Releases API, the real resolver validates the
// official download URL, the real HTTPDownloader receives bytes through an
// injected transport that follows the production redirect policy, the real
// CoreStore persists the archive, the real DownloadManager runs the task and
// the real api/server handler is served over loopback HTTP.
//
// The metadata server and the download transport are each held at a gate so
// the resolving, downloading and verifying states can be observed through the
// public API deterministically.
func TestFullDownloadFlowWithRealResolverDownloaderStorageAndAPI(t *testing.T) {
	fixture := newArchiveFixture(t, integrationVersionA, core.ArchAMD64)
	set := newReleaseSet(integrationVersionA, fixture)
	resolveGate := newTestGate(t)
	metadata := newMetadataServer(t, set, resolveGate)

	downloadGate := newTestGate(t)
	transport := newDownloadTransport(t, []archiveFixture{fixture}, true, signedURLSentinel, downloadGate)
	realDownloader := core.NewHTTPDownloader(core.DownloaderOptions{
		HTTPClient: &http.Client{Transport: transport},
	})
	downloader := newGatedVerifyDownloader(realDownloader)
	t.Cleanup(downloader.allowVerify)

	resolver, err := core.NewResolver(core.ResolverOptions{BaseURL: metadata.URL, CacheTTL: -1})
	if err != nil {
		t.Fatalf("core.NewResolver: %v", err)
	}

	dataDir := t.TempDir()
	var logs lockedBuffer
	stack := startTestStack(t, dataDir, resolver, downloader, &logs)

	createBody := `{"arch":"amd64","version":"` + integrationVersionA + `"}`
	resp, body := stack.do(t, http.MethodPost, "/api/v1/core/downloads", createBody)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("POST /downloads status = %d, want 202; body = %s", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("POST Content-Type = %q, want application/json", ct)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("POST Cache-Control = %q, want no-store", cc)
	}
	assertNoCORS(t, resp.Header)
	raw := decodeRawMap(t, body)
	assertExactKeys(t, raw, "id", "version", "os", "arch", "assetName", "state",
		"bytesDownloaded", "bytesTotal", "errorCode", "createdAt", "updatedAt")
	if raw["bytesTotal"] != nil {
		t.Errorf("bytesTotal = %v, want null before metadata resolution", raw["bytesTotal"])
	}
	task := decodeTask(t, body)
	if task.ID == "" {
		t.Fatal("create response has an empty task id")
	}
	if task.State != string(core.TaskResolving) {
		t.Errorf("initial state = %q, want resolving", task.State)
	}
	if task.AssetName != "" || task.BytesDownloaded != 0 {
		t.Errorf("initial task = %+v, want no asset name and zero progress", task)
	}
	if loc := resp.Header.Get("Location"); loc != "/api/v1/core/downloads/"+task.ID {
		t.Errorf("Location = %q, want /api/v1/core/downloads/%s", loc, task.ID)
	}
	assertNotContains(t, "create response", string(body),
		dataDir, "github.com", "release-assets", signedURLSentinel)

	// resolving: held at the metadata fetch, progress total still unknown.
	waitForChannel(t, resolveGate.entered, "resolver metadata request")
	resolving := stack.waitForTaskState(t, task.ID, string(core.TaskResolving), 5*time.Second)
	if resolving.BytesTotal != nil || resolving.BytesDownloaded != 0 {
		t.Errorf("resolving task = %+v, want bytesTotal nil and zero downloaded", resolving)
	}
	resolveGate.release()

	// downloading: held at the first official asset request.
	waitForChannel(t, downloadGate.entered, "download request")
	downloading := stack.waitForTaskState(t, task.ID, string(core.TaskDownloading), 5*time.Second)
	if downloading.BytesTotal == nil || *downloading.BytesTotal != fixture.Size {
		t.Errorf("downloading task bytesTotal = %v, want %d", downloading.BytesTotal, fixture.Size)
	}
	if downloading.AssetName != fixture.AssetName {
		t.Errorf("downloading task assetName = %q, want %q", downloading.AssetName, fixture.AssetName)
	}
	downloadGate.release()

	// verifying: held inside the real downloader wrapper before VerifyGzip.
	waitForChannel(t, downloader.entered, "gzip verification stage")
	verifying := stack.waitForTaskState(t, task.ID, string(core.TaskVerifying), 5*time.Second)
	if verifying.BytesDownloaded != fixture.Size {
		t.Errorf("verifying task bytesDownloaded = %d, want %d", verifying.BytesDownloaded, fixture.Size)
	}
	downloader.allowVerify()

	terminal := stack.waitForTaskTerminal(t, task.ID, 15*time.Second)
	if terminal.State != string(core.TaskSucceeded) {
		t.Fatalf("terminal state = %q (%v), want succeeded", terminal.State, terminal.ErrorCode)
	}
	if terminal.ErrorCode != nil {
		t.Errorf("succeeded task errorCode = %v, want nil", *terminal.ErrorCode)
	}
	if terminal.BytesDownloaded != fixture.Size {
		t.Errorf("succeeded task bytesDownloaded = %d, want %d", terminal.BytesDownloaded, fixture.Size)
	}
	if terminal.AssetName != fixture.AssetName {
		t.Errorf("succeeded task assetName = %q, want %q", terminal.AssetName, fixture.AssetName)
	}

	// List: no active task; the task appears once in recent.
	resp, body = stack.do(t, http.MethodGet, "/api/v1/core/downloads", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /downloads status = %d, body = %s", resp.StatusCode, body)
	}
	listRaw := decodeRawMap(t, body)
	assertExactKeys(t, listRaw, "active", "recent")
	if listRaw["active"] != nil {
		t.Errorf("active = %v, want null after completion", listRaw["active"])
	}
	recent, ok := listRaw["recent"].([]any)
	if !ok || len(recent) != 1 {
		t.Fatalf("recent = %v, want exactly the completed task", listRaw["recent"])
	}
	recentTask, ok := recent[0].(map[string]any)
	if !ok || recentTask["id"] != task.ID || recentTask["state"] != string(core.TaskSucceeded) {
		t.Errorf("recent[0] = %v, want the succeeded task %s", recent[0], task.ID)
	}

	// Artifacts: exact contract, no path/URL/secret.
	resp, body = stack.do(t, http.MethodGet, "/api/v1/core/artifacts", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /artifacts status = %d, body = %s", resp.StatusCode, body)
	}
	artifactRaw := decodeRawMap(t, body)
	assertExactKeys(t, artifactRaw, "artifacts")
	artifacts, ok := artifactRaw["artifacts"].([]any)
	if !ok || len(artifacts) != 1 {
		t.Fatalf("artifacts = %v, want one verified artifact", artifactRaw["artifacts"])
	}
	artifact := artifacts[0].(map[string]any)
	assertExactKeys(t, artifact, "version", "os", "arch", "assetName", "sizeBytes", "sha256", "downloadedAt")
	if artifact["version"] != integrationVersionA || artifact["os"] != core.TargetOS ||
		artifact["arch"] != core.ArchAMD64 || artifact["assetName"] != fixture.AssetName {
		t.Errorf("artifact metadata = %v, want %s linux/amd64 %s", artifact, integrationVersionA, fixture.AssetName)
	}
	if artifact["sizeBytes"] != float64(fixture.Size) || artifact["sha256"] != fixture.SHA256 {
		t.Errorf("artifact size/sha = %v/%v, want %d/%s", artifact["sizeBytes"], artifact["sha256"], fixture.Size, fixture.SHA256)
	}
	assertNotContains(t, "artifacts response", string(body),
		dataDir, "github.com", "release-assets", signedURLSentinel, "cores")

	// The verified file on disk is byte-for-byte the downloaded archive.
	artifactPath := findArtifactFile(t, dataDir, fixture.AssetName)
	onDisk, err := os.ReadFile(artifactPath)
	if err != nil {
		t.Fatalf("read artifact: %v", err)
	}
	if !bytes.Equal(onDisk, fixture.Data) {
		t.Errorf("artifact file bytes differ from the downloaded gzip (%d vs %d bytes)", len(onDisk), len(fixture.Data))
	}
	sum := sha256.Sum256(onDisk)
	if got := hex.EncodeToString(sum[:]); got != fixture.SHA256 {
		t.Errorf("artifact file sha256 = %s, want %s", got, fixture.SHA256)
	}
	if entries := stagingEntries(t, dataDir); len(entries) != 0 {
		t.Errorf("staging directory still has %d entries after success", len(entries))
	}

	// The injected transport proves the production redirect policy was used:
	// official GitHub URL -> trusted release-assets CDN path, with no
	// credentials or signed query strings copied into logs/responses.
	requests := transport.recorded()
	if len(requests) < 2 {
		t.Fatalf("download requests = %d, want at least 2 (GitHub then CDN)", len(requests))
	}
	if requests[0].Host != "github.com" {
		t.Errorf("first download host = %q, want github.com", requests[0].Host)
	}
	wantPath := "/" + core.OfficialRepository + "/releases/download/" + integrationVersionA + "/" + fixture.AssetName
	if requests[0].Path != wantPath {
		t.Errorf("first download path = %q, want %q", requests[0].Path, wantPath)
	}
	if requests[1].Host != "release-assets.githubusercontent.com" {
		t.Errorf("redirect host = %q, want release-assets.githubusercontent.com", requests[1].Host)
	}
	if !strings.HasPrefix(requests[1].Path, "/github-production-release-asset/") {
		t.Errorf("redirect path = %q, want the release-assets path prefix", requests[1].Path)
	}
	if !strings.Contains(requests[1].RawQuery, signedURLSentinel) {
		t.Errorf("redirect query did not carry the signed sentinel: %q", requests[1].RawQuery)
	}
	for i, req := range requests {
		for _, header := range []string{"Authorization", "Cookie", "Proxy-Authorization", "Referer", "Range"} {
			if value := req.Header.Get(header); value != "" {
				t.Errorf("download request %d forwarded %s = %q", i, header, value)
			}
		}
		if ua := req.Header.Get("User-Agent"); ua != "tunflow-core-downloader" {
			t.Errorf("download request %d User-Agent = %q", i, ua)
		}
		if ae := req.Header.Get("Accept-Encoding"); ae != "identity" {
			t.Errorf("download request %d Accept-Encoding = %q, want identity", i, ae)
		}
	}

	logText := logs.String()
	assertNotContains(t, "controller logs", logText,
		signedURLSentinel, "release-assets.githubusercontent.com", "github.com", dataDir)
}

// TestCancelAndRetryAfterFailure covers reuse, 409 download_busy, cancel
// idempotency and the "canceled only after the worker stopped" rule, then a
// failed task followed by a successful retry and cancel of a succeeded task.
// It uses the real manager/storage/API with a controllable Downloader and
// resolver so timing is deterministic.
func TestReuseBusyCancelAndRetry(t *testing.T) {
	fA := newArchiveFixture(t, integrationVersionA, core.ArchAMD64)
	fB := newArchiveFixture(t, integrationVersionB, core.ArchAMD64)
	resolver := &fixedResolver{releases: map[string]core.Release{
		integrationVersionA + "/" + core.ArchAMD64: releaseForFixture(fA),
		integrationVersionB + "/" + core.ArchAMD64: releaseForFixture(fB),
	}}
	downloader := &scriptedDownloader{}
	dataDir := t.TempDir()
	stack := startTestStack(t, dataDir, resolver, downloader, nil)

	// --- Start target A and hold it inside Download. ---
	downloader.setMode(modeBlock, nil, nil)
	resp, body := stack.do(t, http.MethodPost, "/api/v1/core/downloads",
		`{"arch":"amd64","version":"`+integrationVersionA+`"}`)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("create A status = %d, want 202; body = %s", resp.StatusCode, body)
	}
	taskA := decodeTask(t, body)
	canceledCh, proceedA := downloader.waitStarted(t)
	releaseA := onceCloser(proceedA)
	t.Cleanup(releaseA)

	// Repeated request for the same target reuses the active task (HTTP 200).
	resp, body = stack.do(t, http.MethodPost, "/api/v1/core/downloads",
		`{"arch":"amd64","version":"`+integrationVersionA+`"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("reuse active status = %d, want 200; body = %s", resp.StatusCode, body)
	}
	if reused := decodeTask(t, body); reused.ID != taskA.ID {
		t.Errorf("reused task id = %q, want %q", reused.ID, taskA.ID)
	}
	if loc := resp.Header.Get("Location"); loc != "" {
		t.Errorf("reused task Location = %q, want empty", loc)
	}

	// Same version, different architecture is a different target -> 409 busy.
	resp, body = stack.do(t, http.MethodPost, "/api/v1/core/downloads",
		`{"arch":"arm64","version":"`+integrationVersionA+`"}`)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("busy status = %d, want 409; body = %s", resp.StatusCode, body)
	}
	if got := decodeRawMap(t, body); got["error"] != "download_busy" {
		t.Errorf("busy error = %v, want download_busy", got["error"])
	}

	// --- Cancel while the worker is blocked; the response must wait until the
	// worker actually stops and returns the terminal canceled task. ---
	type cancelResult struct {
		resp *http.Response
		body []byte
		err  error
	}
	cancelCh := make(chan cancelResult, 1)
	go func() {
		r, b, err := httpJSONDo(stack.client, http.MethodPost,
			stack.httpServer.URL+"/api/v1/core/downloads/"+taskA.ID+"/cancel", "", nil)
		cancelCh <- cancelResult{resp: r, body: b, err: err}
	}()
	waitForChannel(t, canceledCh, "download worker cancellation signal")
	select {
	case res := <-cancelCh:
		t.Fatalf("cancel returned before the download worker stopped (err=%v, status=%v)", res.err, res.resp)
	case <-time.After(100 * time.Millisecond):
	}
	releaseA()
	var cancelRes cancelResult
	select {
	case cancelRes = <-cancelCh:
	case <-time.After(10 * time.Second):
		t.Fatal("cancel did not return after the download worker stopped")
	}
	if cancelRes.err != nil {
		t.Fatalf("cancel request: %v", cancelRes.err)
	}
	if cancelRes.resp.StatusCode != http.StatusOK {
		t.Fatalf("cancel status = %d, want 200; body = %s", cancelRes.resp.StatusCode, cancelRes.body)
	}
	canceledTask := decodeTask(t, cancelRes.body)
	if canceledTask.ID != taskA.ID || canceledTask.State != string(core.TaskCanceled) {
		t.Errorf("cancel response = %+v, want canceled task %s", canceledTask, taskA.ID)
	}
	if canceledTask.ErrorCode != nil {
		t.Errorf("canceled task errorCode = %v, want nil", *canceledTask.ErrorCode)
	}
	if entries := stagingEntries(t, dataDir); len(entries) != 0 {
		t.Errorf("staging directory has %d entries after cancel", len(entries))
	}
	resp, body = stack.do(t, http.MethodGet, "/api/v1/core/artifacts", "")
	if got := decodeRawMap(t, body)["artifacts"].([]any); len(got) != 0 {
		t.Errorf("artifacts after cancel = %v, want none", got)
	}

	// Cancellation is idempotent for a terminal task.
	resp, body = stack.do(t, http.MethodPost, "/api/v1/core/downloads/"+taskA.ID+"/cancel", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("repeat cancel status = %d, want 200; body = %s", resp.StatusCode, body)
	}
	if repeated := decodeTask(t, body); repeated.ID != taskA.ID || repeated.State != string(core.TaskCanceled) {
		t.Errorf("repeat cancel = %+v, want unchanged canceled task", repeated)
	}

	// --- Failure then retry: a checksum failure must map to a stable code and a
	// retry must create a new task rather than reuse the failed one. ---
	downloader.setMode(modeFail, nil, core.ErrChecksumMismatch)
	resp, body = stack.do(t, http.MethodPost, "/api/v1/core/downloads",
		`{"arch":"amd64","version":"`+integrationVersionA+`"}`)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("retry-after-cancel status = %d, want 202; body = %s", resp.StatusCode, body)
	}
	failedStart := decodeTask(t, body)
	if failedStart.ID == taskA.ID {
		t.Errorf("new task reused canceled id %q", taskA.ID)
	}
	failed := stack.waitForTaskTerminal(t, failedStart.ID, 10*time.Second)
	if failed.State != string(core.TaskFailed) {
		t.Fatalf("failed task state = %q, want failed", failed.State)
	}
	if failed.ErrorCode == nil || *failed.ErrorCode != core.TaskErrorChecksumMismatch {
		t.Errorf("failed task errorCode = %v, want %s", failed.ErrorCode, core.TaskErrorChecksumMismatch)
	}
	if entries := stagingEntries(t, dataDir); len(entries) != 0 {
		t.Errorf("staging directory has %d entries after failure", len(entries))
	}

	downloader.setMode(modeOK, fA.Data, nil)
	resp, body = stack.do(t, http.MethodPost, "/api/v1/core/downloads",
		`{"arch":"amd64","version":"`+integrationVersionA+`"}`)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("successful retry status = %d, want 202; body = %s", resp.StatusCode, body)
	}
	successStart := decodeTask(t, body)
	if successStart.ID == failedStart.ID {
		t.Errorf("retry reused failed id %q", failedStart.ID)
	}
	succeeded := stack.waitForTaskTerminal(t, successStart.ID, 10*time.Second)
	if succeeded.State != string(core.TaskSucceeded) {
		t.Fatalf("retry state = %q (%v), want succeeded", succeeded.State, succeeded.ErrorCode)
	}
	if succeeded.BytesDownloaded != fA.Size {
		t.Errorf("succeeded bytesDownloaded = %d, want %d", succeeded.BytesDownloaded, fA.Size)
	}
	onDisk, err := os.ReadFile(findArtifactFile(t, dataDir, fA.AssetName))
	if err != nil {
		t.Fatalf("read artifact: %v", err)
	}
	if !bytes.Equal(onDisk, fA.Data) {
		t.Error("artifact bytes do not match the downloaded fixture")
	}

	// A verified artifact is reused with HTTP 200 and no new download; the
	// existing succeeded task is returned.
	downloadCallsBefore := downloader.downloadCalls()
	resp, body = stack.do(t, http.MethodPost, "/api/v1/core/downloads",
		`{"arch":"amd64","version":"`+integrationVersionA+`"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("artifact reuse status = %d, want 200; body = %s", resp.StatusCode, body)
	}
	reused := decodeTask(t, body)
	if reused.ID != succeeded.ID || reused.State != string(core.TaskSucceeded) {
		t.Errorf("artifact reuse = %+v, want existing succeeded task %s", reused, succeeded.ID)
	}
	if got := downloader.downloadCalls(); got != downloadCallsBefore {
		t.Errorf("download calls after reuse = %d, want unchanged %d", got, downloadCallsBefore)
	}

	// Canceling an already succeeded task keeps it succeeded and keeps the
	// verified artifact valid.
	resp, body = stack.do(t, http.MethodPost, "/api/v1/core/downloads/"+succeeded.ID+"/cancel", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("cancel succeeded status = %d, want 200; body = %s", resp.StatusCode, body)
	}
	kept := decodeTask(t, body)
	if kept.ID != succeeded.ID || kept.State != string(core.TaskSucceeded) || kept.ErrorCode != nil {
		t.Errorf("cancel of succeeded task = %+v, want unchanged succeeded task", kept)
	}
	resp, body = stack.do(t, http.MethodGet, "/api/v1/core/artifacts", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET artifacts status = %d, body = %s", resp.StatusCode, body)
	}
	artifacts, ok := decodeRawMap(t, body)["artifacts"].([]any)
	if !ok || len(artifacts) != 1 {
		t.Fatalf("artifacts after canceling succeeded task = %v, want one", artifacts)
	}
	if _, err := os.Stat(findArtifactFile(t, dataDir, fA.AssetName)); err != nil {
		t.Errorf("artifact file disappeared after canceling succeeded task: %v", err)
	}
}
