//go:build integration

package integration

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sumce/tunflow/internal/core"
	"github.com/sumce/tunflow/internal/server"
	"github.com/sumce/tunflow/internal/storage"
)

const (
	integrationVersionA = "v1.19.35"
	integrationVersionB = "v1.19.36"
	integrationVersionC = "v1.19.37"

	// signedURLSentinel is deliberately distinctive so tests can prove that a
	// signed redirect URL (query token) never reaches API responses or logs.
	signedURLSentinel = "integration-signed-url-secret-do-not-leak"
)

// archiveFixture is one synthetic compressed Mihomo release archive. All tests
// generate gzip bytes locally; no real release archive or network is used.
type archiveFixture struct {
	Version   string
	Arch      string
	AssetName string
	Data      []byte
	Size      int64
	SHA256    string
}

func fixtureAssetName(version, arch string) string {
	if arch == core.ArchAMD64 {
		return "mihomo-linux-amd64-compatible-" + version + ".gz"
	}
	return "mihomo-linux-arm64-" + version + ".gz"
}

func newArchiveFixture(t *testing.T, version, arch string) archiveFixture {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := fmt.Fprintf(zw, "tunflow m1.1b integration fixture %s %s\n", version, arch); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	for i := 0; i < 32; i++ {
		if _, err := io.WriteString(zw, strings.Repeat("0123456789abcdef", 64)+"\n"); err != nil {
			t.Fatalf("write fixture padding: %v", err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close fixture gzip: %v", err)
	}
	data := buf.Bytes()
	sum := sha256.Sum256(data)
	return archiveFixture{
		Version:   version,
		Arch:      arch,
		AssetName: fixtureAssetName(version, arch),
		Data:      data,
		Size:      int64(len(data)),
		SHA256:    hex.EncodeToString(sum[:]),
	}
}

func releaseForFixture(f archiveFixture) core.Release {
	return core.Release{
		Version:     f.Version,
		OS:          core.TargetOS,
		Arch:        f.Arch,
		AssetName:   f.AssetName,
		SizeBytes:   f.Size,
		SHA256:      f.SHA256,
		DownloadURL: core.OfficialDownloadBaseURL + "/" + f.Version + "/" + f.AssetName,
	}
}

// releaseSet is the local stand-in for GitHub Releases metadata. The
// browser_download_url values in the generated JSON always point at the real
// official GitHub prefix so the production URL validator is exercised.
type releaseSet struct {
	latest   string
	fixtures map[string]map[string]archiveFixture
}

func newReleaseSet(latest string, fixtures ...archiveFixture) *releaseSet {
	set := &releaseSet{latest: latest, fixtures: make(map[string]map[string]archiveFixture)}
	for _, f := range fixtures {
		if set.fixtures[f.Version] == nil {
			set.fixtures[f.Version] = make(map[string]archiveFixture)
		}
		set.fixtures[f.Version][f.Arch] = f
	}
	return set
}

func (s *releaseSet) fixture(version, arch string) (archiveFixture, bool) {
	byArch, ok := s.fixtures[version]
	if !ok {
		return archiveFixture{}, false
	}
	f, ok := byArch[arch]
	return f, ok
}

func (s *releaseSet) metadataPayload(version string) ([]byte, bool) {
	byArch, ok := s.fixtures[version]
	if !ok {
		return nil, false
	}
	type assetJSON struct {
		Name               string `json:"name"`
		Size               int64  `json:"size"`
		Digest             string `json:"digest"`
		BrowserDownloadURL string `json:"browser_download_url"`
	}
	type releaseJSON struct {
		TagName    string      `json:"tag_name"`
		Draft      bool        `json:"draft"`
		Prerelease bool        `json:"prerelease"`
		Assets     []assetJSON `json:"assets"`
	}
	payload := releaseJSON{TagName: version}
	for _, arch := range []string{core.ArchAMD64, core.ArchARM64} {
		f, ok := byArch[arch]
		if !ok {
			continue
		}
		payload.Assets = append(payload.Assets, assetJSON{
			Name:               f.AssetName,
			Size:               f.Size,
			Digest:             "sha256:" + f.SHA256,
			BrowserDownloadURL: core.OfficialDownloadBaseURL + "/" + f.Version + "/" + f.AssetName,
		})
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, false
	}
	return data, true
}

// testGate lets a test deterministically hold a request at a pipeline stage and
// then release it. It is safe to release multiple times and from Cleanup.
type testGate struct {
	entered     chan struct{}
	released    chan struct{}
	enterOnce   sync.Once
	releaseOnce sync.Once
}

func newTestGate(t *testing.T) *testGate {
	t.Helper()
	g := &testGate{entered: make(chan struct{}), released: make(chan struct{})}
	t.Cleanup(g.release)
	return g
}

func (g *testGate) enter() {
	g.enterOnce.Do(func() { close(g.entered) })
}

// wait blocks until the gate is released or ctx ends. It reports whether the
// request may proceed.
func (g *testGate) wait(ctx context.Context) bool {
	select {
	case <-g.released:
		return true
	case <-ctx.Done():
		return false
	}
}

func (g *testGate) release() {
	g.releaseOnce.Do(func() { close(g.released) })
}

func waitForChannel(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

// newMetadataServer serves the GitHub Releases API subset used by the
// resolver. When gate is non-nil every metadata request is held at the gate
// until released, so tests can observe the resolving state.
func newMetadataServer(t *testing.T, set *releaseSet, gate *testGate) *httptest.Server {
	t.Helper()
	const prefix = "/repos/MetaCubeX/mihomo/releases/"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var version string
		switch {
		case r.URL.Path == prefix+"latest":
			version = set.latest
		case strings.HasPrefix(r.URL.Path, prefix+"tags/"):
			version = strings.TrimPrefix(r.URL.Path, prefix+"tags/")
		default:
			http.NotFound(w, r)
			return
		}
		if gate != nil {
			gate.enter()
			if !gate.wait(r.Context()) {
				return
			}
		}
		payload, ok := set.metadataPayload(version)
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write(payload)
	}))
	t.Cleanup(srv.Close)
	return srv
}

type recordedRequest struct {
	Host     string
	Path     string
	RawQuery string
	Method   string
	Header   http.Header
}

// downloadTransport is an offline transport for the real HTTPDownloader. It
// answers requests for the official github.com release URL with either a 302
// to the trusted release-assets.githubusercontent.com CDN path or a direct
// 200, and serves the synthetic gzip bytes from its fixture map. Any other host
// fails the test rather than touching the network.
type downloadTransport struct {
	assets   map[string]archiveFixture
	redirect bool
	secret   string
	gate     *testGate
	mu       sync.Mutex
	requests []recordedRequest
}

func newDownloadTransport(t *testing.T, fixtures []archiveFixture, redirect bool, secret string, gate *testGate) *downloadTransport {
	t.Helper()
	assets := make(map[string]archiveFixture, len(fixtures))
	for _, f := range fixtures {
		assets[f.AssetName] = f
	}
	return &downloadTransport{assets: assets, redirect: redirect, secret: secret, gate: gate}
}

func (d *downloadTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	d.mu.Lock()
	d.requests = append(d.requests, recordedRequest{
		Host:     req.URL.Hostname(),
		Path:     req.URL.Path,
		RawQuery: req.URL.RawQuery,
		Method:   req.Method,
		Header:   req.Header.Clone(),
	})
	d.mu.Unlock()

	host := strings.ToLower(req.URL.Hostname())
	switch host {
	case "github.com":
		if d.gate != nil {
			d.gate.enter()
			if !d.gate.wait(req.Context()) {
				return nil, req.Context().Err()
			}
		}
		assetName := path.Base(req.URL.Path)
		if _, ok := d.assets[assetName]; !ok {
			return nil, fmt.Errorf("no fixture for asset %q", assetName)
		}
		if d.redirect {
			location := "https://release-assets.githubusercontent.com/github-production-release-asset/integration/" +
				url.PathEscape(assetName) + "?sp=integration&sig=" + url.QueryEscape(d.secret)
			return &http.Response{
				StatusCode:    http.StatusFound,
				Status:        "302 Found",
				Header:        http.Header{"Location": {location}},
				Body:          http.NoBody,
				ContentLength: 0,
				Request:       req,
			}, nil
		}
		return d.okResponse(req, assetName)
	case "release-assets.githubusercontent.com":
		return d.okResponse(req, path.Base(req.URL.Path))
	default:
		return nil, fmt.Errorf("unexpected download host %q", host)
	}
}

func (d *downloadTransport) okResponse(req *http.Request, assetName string) (*http.Response, error) {
	f, ok := d.assets[assetName]
	if !ok {
		return nil, fmt.Errorf("no fixture for asset %q", assetName)
	}
	header := make(http.Header)
	header.Set("Content-Type", "application/octet-stream")
	return &http.Response{
		StatusCode:    http.StatusOK,
		Status:        "200 OK",
		Header:        header,
		Body:          io.NopCloser(bytes.NewReader(f.Data)),
		ContentLength: f.Size,
		Request:       req,
	}, nil
}

func (d *downloadTransport) recorded() []recordedRequest {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]recordedRequest, len(d.requests))
	copy(out, d.requests)
	return out
}

// gatedVerifyDownloader wraps the real downloader and holds the verifying
// state so the test can observe it deterministically.
type gatedVerifyDownloader struct {
	inner       core.Downloader
	entered     chan struct{}
	releaseCh   chan struct{}
	enterOnce   sync.Once
	releaseOnce sync.Once
}

func newGatedVerifyDownloader(inner core.Downloader) *gatedVerifyDownloader {
	return &gatedVerifyDownloader{
		inner:     inner,
		entered:   make(chan struct{}),
		releaseCh: make(chan struct{}),
	}
}

func (d *gatedVerifyDownloader) Download(ctx context.Context, release core.Release, destPath string, onProgress func(int64)) error {
	return d.inner.Download(ctx, release, destPath, onProgress)
}

func (d *gatedVerifyDownloader) VerifyGzip(ctx context.Context, archivePath string, maxDecompressedBytes int64) error {
	d.enterOnce.Do(func() { close(d.entered) })
	select {
	case <-d.releaseCh:
	case <-ctx.Done():
		return ctx.Err()
	}
	return d.inner.VerifyGzip(ctx, archivePath, maxDecompressedBytes)
}

func (d *gatedVerifyDownloader) allowVerify() {
	d.releaseOnce.Do(func() { close(d.releaseCh) })
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// taskResponse mirrors the OpenAPI CoreDownloadTask and deliberately has a
// fixed field set, so decoding extra fields into it is not possible; exact-key
// assertions are done on raw map responses.
type taskResponse struct {
	ID              string  `json:"id"`
	Version         string  `json:"version"`
	OS              string  `json:"os"`
	Arch            string  `json:"arch"`
	AssetName       string  `json:"assetName"`
	State           string  `json:"state"`
	BytesDownloaded int64   `json:"bytesDownloaded"`
	BytesTotal      *int64  `json:"bytesTotal"`
	ErrorCode       *string `json:"errorCode"`
	CreatedAt       string  `json:"createdAt"`
	UpdatedAt       string  `json:"updatedAt"`
}

func decodeTask(t *testing.T, data []byte) taskResponse {
	t.Helper()
	var task taskResponse
	if err := json.Unmarshal(data, &task); err != nil {
		t.Fatalf("decode task response (%v): %s", err, data)
	}
	return task
}

func decodeRawMap(t *testing.T, data []byte) map[string]any {
	t.Helper()
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("decode JSON object (%v): %s", err, data)
	}
	return raw
}

func assertExactKeys(t *testing.T, raw map[string]any, want ...string) {
	t.Helper()
	if len(raw) != len(want) {
		t.Errorf("keys = %v, want exactly %v", raw, want)
	}
	for _, key := range want {
		if _, ok := raw[key]; !ok {
			t.Errorf("response is missing key %q: %v", key, raw)
		}
	}
}

func assertNoCORS(t *testing.T, header http.Header) {
	t.Helper()
	if v := header.Get("Access-Control-Allow-Origin"); v != "" {
		t.Errorf("unexpected Access-Control-Allow-Origin %q", v)
	}
}

func assertNotContains(t *testing.T, label, body string, forbidden ...string) {
	t.Helper()
	for _, needle := range forbidden {
		if needle != "" && strings.Contains(body, needle) {
			t.Errorf("%s leaks %q: %s", label, needle, body)
		}
	}
}

// testStack wires the real storage.CoreStore, real DownloadManager and the real
// api/server handler behind an httptest.Server on a loopback ephemeral port.
type testStack struct {
	dataDir    string
	store      *storage.Store
	coreStore  core.CoreStore
	manager    *core.DownloadManager
	httpServer *httptest.Server
	client     *http.Client
}

func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func openStoreWithCleanup(t *testing.T, dataDir string) (*storage.Store, *storage.CoreStore) {
	t.Helper()
	ctx := testContext(t)
	store, err := storage.Open(ctx, filepath.Join(dataDir, storage.FileName))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Logf("storage.Close: %v", err)
		}
	})
	coreStore, err := storage.NewCoreStore(store, dataDir)
	if err != nil {
		t.Fatalf("storage.NewCoreStore: %v", err)
	}
	return store, coreStore
}

func startManagerAndServer(t *testing.T, dataDir string, store *storage.Store, coreStore core.CoreStore, resolver core.ReleaseResolver, downloader core.Downloader, logWriter io.Writer) *testStack {
	t.Helper()
	ctx := testContext(t)
	manager, err := core.NewDownloadManager(ctx, core.DownloadManagerOptions{
		Resolver:   resolver,
		Downloader: downloader,
		Store:      coreStore,
	})
	if err != nil {
		t.Fatalf("core.NewDownloadManager: %v", err)
	}
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := manager.Shutdown(shutdownCtx); err != nil {
			t.Logf("DownloadManager.Shutdown: %v", err)
		}
	})
	if logWriter == nil {
		logWriter = io.Discard
	}
	logger := slog.New(slog.NewJSONHandler(logWriter, &slog.HandlerOptions{Level: slog.LevelInfo}))
	app, err := server.New(server.Options{
		Version:   "integration-test",
		Logger:    logger,
		Releases:  resolver,
		Downloads: manager,
	})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	httpServer := httptest.NewServer(app.Handler())
	t.Cleanup(httpServer.Close)
	return &testStack{
		dataDir:    dataDir,
		store:      store,
		coreStore:  coreStore,
		manager:    manager,
		httpServer: httpServer,
		client:     &http.Client{Timeout: 30 * time.Second},
	}
}

func startTestStack(t *testing.T, dataDir string, resolver core.ReleaseResolver, downloader core.Downloader, logWriter io.Writer) *testStack {
	t.Helper()
	store, coreStore := openStoreWithCleanup(t, dataDir)
	return startManagerAndServer(t, dataDir, store, coreStore, resolver, downloader, logWriter)
}

// httpJSONDo performs one request and returns the response metadata and the
// complete body. It is safe to call from a test goroutine (it never calls t).
func httpJSONDo(client *http.Client, method, target, body string, headers map[string]string) (*http.Response, []byte, error) {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, target, reader)
	if err != nil {
		return nil, nil, err
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	data, readErr := io.ReadAll(resp.Body)
	closeErr := resp.Body.Close()
	if readErr != nil {
		return resp, data, readErr
	}
	if closeErr != nil {
		return resp, data, closeErr
	}
	return resp, data, nil
}

func (s *testStack) do(t *testing.T, method, target, body string) (*http.Response, []byte) {
	t.Helper()
	resp, data, err := httpJSONDo(s.client, method, s.httpServer.URL+target, body, nil)
	if err != nil {
		t.Fatalf("%s %s: %v", method, target, err)
	}
	return resp, data
}

func (s *testStack) getTask(t *testing.T, id string) taskResponse {
	t.Helper()
	resp, data := s.do(t, http.MethodGet, "/api/v1/core/downloads/"+url.PathEscape(id), "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET task %s status = %d, body = %s", id, resp.StatusCode, data)
	}
	return decodeTask(t, data)
}

func (s *testStack) waitForTaskState(t *testing.T, id, want string, timeout time.Duration) taskResponse {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last taskResponse
	for {
		last = s.getTask(t, id)
		if last.State == want {
			return last
		}
		if last.State == string(core.TaskFailed) || last.State == string(core.TaskCanceled) || last.State == string(core.TaskSucceeded) {
			t.Fatalf("task %s reached terminal state %q while waiting for %q", id, last.State, want)
		}
		if time.Now().After(deadline) {
			t.Fatalf("task %s did not reach %q in %v (last state %q)", id, want, timeout, last.State)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (s *testStack) waitForTaskTerminal(t *testing.T, id string, timeout time.Duration) taskResponse {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last taskResponse
	for {
		last = s.getTask(t, id)
		switch core.TaskState(last.State) {
		case core.TaskSucceeded, core.TaskFailed, core.TaskCanceled:
			return last
		}
		if time.Now().After(deadline) {
			t.Fatalf("task %s did not reach a terminal state in %v (last state %q)", id, timeout, last.State)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func findArtifactFile(t *testing.T, dataDir, baseName string) string {
	t.Helper()
	var found string
	err := filepath.WalkDir(filepath.Join(dataDir, "cores"), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if d.Name() == baseName {
			if found != "" {
				return fmt.Errorf("more than one artifact file named %s", baseName)
			}
			found = p
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk artifacts: %v", err)
	}
	if found == "" {
		t.Fatalf("artifact file %q was not found below %s", baseName, filepath.Join(dataDir, "cores"))
	}
	return found
}

func stagingEntries(t *testing.T, dataDir string) []os.DirEntry {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(dataDir, "cores", ".staging"))
	if err != nil {
		t.Fatalf("read staging directory: %v", err)
	}
	return entries
}

// manualCommitArtifact writes a synthetic archive through the public
// CoreStore staging/commit API without using the download manager.
func manualCommitArtifact(t *testing.T, ctx context.Context, cs *storage.CoreStore, f archiveFixture) core.Artifact {
	t.Helper()
	staging, err := cs.PrepareStaging(ctx, f.Version, f.Arch, f.AssetName, f.Size)
	if err != nil {
		t.Fatalf("PrepareStaging(%s/%s): %v", f.Version, f.Arch, err)
	}
	if err := os.WriteFile(staging, f.Data, 0o600); err != nil {
		t.Fatalf("write staging file: %v", err)
	}
	artifact := core.Artifact{
		Version:      f.Version,
		OS:           core.TargetOS,
		Arch:         f.Arch,
		AssetName:    f.AssetName,
		SizeBytes:    f.Size,
		SHA256:       f.SHA256,
		DownloadedAt: time.Now().UTC(),
	}
	if err := cs.CommitArtifact(ctx, staging, artifact); err != nil {
		t.Fatalf("CommitArtifact(%s/%s): %v", f.Version, f.Arch, err)
	}
	return artifact
}

func flipLastByte(t *testing.T, filePath string) {
	t.Helper()
	data, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("read file for corruption: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("cannot corrupt an empty file")
	}
	data[len(data)-1] ^= 0xff
	if err := os.WriteFile(filePath, data, 0o600); err != nil {
		t.Fatalf("write corrupt file: %v", err)
	}
}
