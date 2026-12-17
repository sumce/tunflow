//go:build integration

package integration

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sumce/tunflow/internal/core"
	"github.com/sumce/tunflow/internal/server"
)

// recordingDownloads is a minimal CoreDownloads used solely to observe what the
// real HTTP layer does (and does not) call.
type recordingDownloads struct {
	mu            sync.Mutex
	startCalls    int
	cancelCalls   int
	getCalls      int
	listCalls     int
	artifactCalls int
	startTask     core.DownloadTask
	startCreated  bool
	getTask       core.DownloadTask
	getOK         bool
	cancelTask    core.DownloadTask
	cancelOK      bool
}

func (r *recordingDownloads) Start(_ context.Context, _ core.StartDownloadRequest) (core.DownloadTask, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.startCalls++
	return r.startTask, r.startCreated, nil
}

func (r *recordingDownloads) Get(_ context.Context, _ string) (core.DownloadTask, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.getCalls++
	return r.getTask, r.getOK, nil
}

func (r *recordingDownloads) List(context.Context) (core.DownloadList, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.listCalls++
	return core.DownloadList{Recent: []core.DownloadTask{}}, nil
}

func (r *recordingDownloads) Cancel(_ context.Context, _ string) (core.DownloadTask, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cancelCalls++
	return r.cancelTask, r.cancelOK, nil
}

func (r *recordingDownloads) ListArtifacts(context.Context) ([]core.Artifact, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.artifactCalls++
	return []core.Artifact{}, nil
}

func (r *recordingDownloads) counts() (starts, cancels, gets, lists, artifacts int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.startCalls, r.cancelCalls, r.getCalls, r.listCalls, r.artifactCalls
}

func sampleGuardTask(state core.TaskState) core.DownloadTask {
	size := int64(1234)
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	return core.DownloadTask{
		ID:              "dl_guard",
		Version:         integrationVersionA,
		OS:              core.TargetOS,
		Arch:            core.ArchAMD64,
		AssetName:       fixtureAssetName(integrationVersionA, core.ArchAMD64),
		State:           state,
		BytesDownloaded: 512,
		BytesTotal:      &size,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
}

// newGuardHandler builds the real composed server (API + middleware). The
// WebUI assets are intentionally absent; only /api endpoints are exercised.
func newGuardHandler(t *testing.T, downloads core.CoreDownloads) http.Handler {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError}))
	app, err := server.New(server.Options{
		Version:   "integration-test",
		Logger:    logger,
		Downloads: downloads,
	})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	return app.Handler()
}

// guardRequest calls the handler directly. httptest.NewRequest defaults to
// Host=example.com and RemoteAddr=192.0.2.1, which the write guard correctly
// rejects, so tests explicitly provide a loopback Host and RemoteAddr.
func guardRequest(t *testing.T, h http.Handler, method, target, body string, headers map[string]string, host, remoteAddr string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	if host == "" {
		host = "127.0.0.1:8080"
	}
	req.Host = host
	if remoteAddr == "" {
		remoteAddr = "127.0.0.1:50000"
	}
	req.RemoteAddr = remoteAddr
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func jsonHeaders() map[string]string {
	return map[string]string{"Content-Type": "application/json"}
}

// TestCoreDownloadHTTPGuards covers the write protection of the real composed
// handler: loopback Host/RemoteAddr, same-origin or local Vite origins, JSON
// Content-Type, and the absence of wildcard CORS headers.
func TestCoreDownloadHTTPGuards(t *testing.T) {
	validBody := `{"arch":"amd64","version":"` + integrationVersionA + `"}`
	withJSON := func(extra map[string]string) map[string]string {
		headers := jsonHeaders()
		for k, v := range extra {
			headers[k] = v
		}
		return headers
	}
	cases := []struct {
		name       string
		headers    map[string]string
		host       string
		remoteAddr string
		wantStatus int
		wantCode   string
	}{
		{name: "no origin header", headers: jsonHeaders(), wantStatus: http.StatusAccepted},
		{name: "same origin 127.0.0.1", headers: withJSON(map[string]string{"Origin": "http://127.0.0.1:8080"}), wantStatus: http.StatusAccepted},
		{name: "same origin localhost", headers: withJSON(map[string]string{"Origin": "http://localhost:8080"}), host: "localhost:8080", wantStatus: http.StatusAccepted},
		{name: "vite dev origin", headers: withJSON(map[string]string{"Origin": "http://localhost:5173"}), wantStatus: http.StatusAccepted},
		{name: "vite preview origin", headers: withJSON(map[string]string{"Origin": "http://127.0.0.1:4173"}), wantStatus: http.StatusAccepted},
		{name: "content type with charset", headers: map[string]string{"Content-Type": "application/json; charset=utf-8"}, wantStatus: http.StatusAccepted},
		{name: "same-origin fetch metadata without origin", headers: withJSON(map[string]string{"Sec-Fetch-Site": "same-origin"}), wantStatus: http.StatusAccepted},
		{name: "ipv6 loopback", headers: withJSON(map[string]string{"Origin": "http://[::1]:8080"}), host: "[::1]:8080", remoteAddr: "[::1]:50000", wantStatus: http.StatusAccepted},
		{name: "cross origin", headers: withJSON(map[string]string{"Origin": "https://evil.example"}), wantStatus: http.StatusForbidden, wantCode: "forbidden"},
		{name: "cross origin lookalike", headers: withJSON(map[string]string{"Origin": "http://example.com.evil.example"}), wantStatus: http.StatusForbidden, wantCode: "forbidden"},
		{name: "null origin", headers: withJSON(map[string]string{"Origin": "null"}), wantStatus: http.StatusForbidden, wantCode: "forbidden"},
		{name: "origin with path", headers: withJSON(map[string]string{"Origin": "http://127.0.0.1:8080/path"}), wantStatus: http.StatusForbidden, wantCode: "forbidden"},
		{name: "other vite port", headers: withJSON(map[string]string{"Origin": "http://localhost:5174"}), wantStatus: http.StatusForbidden, wantCode: "forbidden"},
		{name: "cross-site fetch metadata without origin", headers: withJSON(map[string]string{"Sec-Fetch-Site": "cross-site"}), wantStatus: http.StatusForbidden, wantCode: "forbidden"},
		{name: "same-site fetch metadata without origin", headers: withJSON(map[string]string{"Sec-Fetch-Site": "same-site"}), wantStatus: http.StatusForbidden, wantCode: "forbidden"},
		{name: "missing content type", headers: map[string]string{}, wantStatus: http.StatusBadRequest, wantCode: "invalid_request"},
		{name: "text plain content type", headers: map[string]string{"Content-Type": "text/plain"}, wantStatus: http.StatusBadRequest, wantCode: "invalid_request"},
		{name: "non-loopback host with matching origin", headers: withJSON(map[string]string{"Origin": "http://example.com"}), host: "example.com", wantStatus: http.StatusForbidden, wantCode: "forbidden"},
		{name: "non-loopback host without origin", headers: jsonHeaders(), host: "example.com", wantStatus: http.StatusForbidden, wantCode: "forbidden"},
		{name: "non-loopback remote address", headers: jsonHeaders(), remoteAddr: "192.0.2.10:12345", wantStatus: http.StatusForbidden, wantCode: "forbidden"},
		{name: "forwarded host does not override host", headers: withJSON(map[string]string{"X-Forwarded-Host": "127.0.0.1:8080"}), host: "example.com", wantStatus: http.StatusForbidden, wantCode: "forbidden"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := &recordingDownloads{startTask: sampleGuardTask(core.TaskDownloading), startCreated: true}
			h := newGuardHandler(t, stub)
			rec := guardRequest(t, h, http.MethodPost, "/api/v1/core/downloads", validBody, tc.headers, tc.host, tc.remoteAddr)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, tc.wantStatus, rec.Body.String())
			}
			assertNoCORS(t, rec.Header())
			raw := decodeRawMap(t, rec.Body.Bytes())
			starts, _, _, _, _ := stub.counts()
			if tc.wantStatus == http.StatusAccepted {
				if starts != 1 {
					t.Errorf("Start calls = %d, want 1", starts)
				}
				assertExactKeys(t, raw, "id", "version", "os", "arch", "assetName", "state",
					"bytesDownloaded", "bytesTotal", "errorCode", "createdAt", "updatedAt")
				if raw["state"] != "downloading" || raw["errorCode"] != nil {
					t.Errorf("task response = %v", raw)
				}
				if loc := rec.Header().Get("Location"); loc != "/api/v1/core/downloads/dl_guard" {
					t.Errorf("Location = %q", loc)
				}
				if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
					t.Errorf("Content-Type = %q, want application/json", ct)
				}
				if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
					t.Errorf("Cache-Control = %q, want no-store", cc)
				}
				return
			}
			if starts != 0 {
				t.Errorf("Start calls = %d for a rejected request, want 0", starts)
			}
			assertExactKeys(t, raw, "error", "message")
			if raw["error"] != tc.wantCode {
				t.Errorf("error = %v, want %q", raw["error"], tc.wantCode)
			}
		})
	}
}

// TestCoreDownloadHTTPBodyValidation covers strict JSON decoding and parameter
// validation through the composed handler. Nothing may reach the download
// service for a malformed request.
func TestCoreDownloadHTTPBodyValidation(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{name: "empty body", body: ""},
		{name: "malformed json", body: `{"arch":"amd64"`},
		{name: "not json", body: `arch=amd64`},
		{name: "array", body: `[]`},
		{name: "null", body: `null`},
		{name: "missing arch", body: `{"version":"v1.19.35"}`},
		{name: "missing version", body: `{"arch":"amd64"}`},
		{name: "unknown url field", body: `{"arch":"amd64","version":"v1.19.35","url":"https://example.invalid/x.gz"}`},
		{name: "unknown digest field", body: `{"arch":"amd64","version":"v1.19.35","sha256":"` + strings.Repeat("a", 64) + `"}`},
		{name: "unknown capitalized field", body: `{"Arch":"amd64","version":"v1.19.35"}`},
		{name: "duplicate arch", body: `{"arch":"amd64","arch":"arm64","version":"v1.19.35"}`},
		{name: "duplicate version", body: `{"arch":"amd64","version":"v1.19.35","version":"v1.19.36"}`},
		{name: "trailing json", body: `{"arch":"amd64","version":"v1.19.35"}{"arch":"arm64"}`},
		{name: "numeric version", body: `{"arch":"amd64","version":11935}`},
		{name: "null arch", body: `{"arch":null,"version":"v1.19.35"}`},
		{name: "bad architecture", body: `{"arch":"386","version":"v1.19.35"}`},
		{name: "prerelease version", body: `{"arch":"amd64","version":"v1.19.35-beta.1"}`},
		{name: "path traversal version", body: `{"arch":"amd64","version":"v1.19.35/../v2.0.0"}`},
		{name: "oversized body", body: `{"arch":"amd64","version":"` + strings.Repeat("v1.19.35", 1000) + `"}`},
		{name: "oversized trailing whitespace", body: `{"arch":"amd64","version":"v1.19.35"}` + strings.Repeat(" ", 5000)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := &recordingDownloads{startTask: sampleGuardTask(core.TaskDownloading), startCreated: true}
			h := newGuardHandler(t, stub)
			rec := guardRequest(t, h, http.MethodPost, "/api/v1/core/downloads", tc.body, jsonHeaders(), "", "")
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body = %s", rec.Code, rec.Body.String())
			}
			assertNoCORS(t, rec.Header())
			raw := decodeRawMap(t, rec.Body.Bytes())
			assertExactKeys(t, raw, "error", "message")
			if raw["error"] != "invalid_request" {
				t.Errorf("error = %v, want invalid_request", raw["error"])
			}
			if starts, _, _, _, _ := stub.counts(); starts != 0 {
				t.Errorf("Start calls = %d for an invalid body, want 0", starts)
			}
		})
	}
}

// TestCoreDownloadHTTPMethodsNotFoundAndEmptyLists checks 405 + Allow, 404
// download_not_found, empty shapes, and the write guard on the cancel endpoint.
func TestCoreDownloadHTTPMethodsNotFoundAndEmptyLists(t *testing.T) {
	t.Run("method not allowed with allow header", func(t *testing.T) {
		stub := &recordingDownloads{startTask: sampleGuardTask(core.TaskDownloading), startCreated: true}
		h := newGuardHandler(t, stub)
		cases := []struct {
			method string
			target string
			body   string
			header map[string]string
			allow  string
		}{
			{method: http.MethodDelete, target: "/api/v1/core/downloads", allow: "GET, POST"},
			{method: http.MethodPost, target: "/api/v1/core/downloads/dl_guard", body: `{}`, header: jsonHeaders(), allow: "GET"},
			{method: http.MethodGet, target: "/api/v1/core/downloads/dl_guard/cancel", allow: "POST"},
			{method: http.MethodPost, target: "/api/v1/core/artifacts", body: `{}`, header: jsonHeaders(), allow: "GET"},
			{method: http.MethodDelete, target: "/api/v1/core/downloads/dl_guard/cancel", allow: "POST"},
		}
		for _, tc := range cases {
			rec := guardRequest(t, h, tc.method, tc.target, tc.body, tc.header, "", "")
			if rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("%s %s status = %d, want 405; body = %s", tc.method, tc.target, rec.Code, rec.Body.String())
				continue
			}
			if allow := rec.Header().Get("Allow"); allow != tc.allow {
				t.Errorf("%s %s Allow = %q, want %q", tc.method, tc.target, allow, tc.allow)
			}
			if got := decodeRawMap(t, rec.Body.Bytes()); got["error"] != "method_not_allowed" {
				t.Errorf("%s %s error = %v, want method_not_allowed", tc.method, tc.target, got["error"])
			}
		}
		if starts, cancels, _, _, _ := stub.counts(); starts != 0 || cancels != 0 {
			t.Errorf("unsupported methods reached the service: starts=%d cancels=%d", starts, cancels)
		}
	})

	t.Run("unknown task 404", func(t *testing.T) {
		stub := &recordingDownloads{
			startTask: sampleGuardTask(core.TaskDownloading),
			getOK:     false,
			cancelOK:  false,
		}
		h := newGuardHandler(t, stub)
		rec := guardRequest(t, h, http.MethodGet, "/api/v1/core/downloads/does-not-exist", "", nil, "", "")
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET missing task status = %d, want 404; body = %s", rec.Code, rec.Body.String())
		}
		if got := decodeRawMap(t, rec.Body.Bytes()); got["error"] != "download_not_found" {
			t.Errorf("GET missing task error = %v, want download_not_found", got["error"])
		}
		rec = guardRequest(t, h, http.MethodPost, "/api/v1/core/downloads/does-not-exist/cancel", "", jsonHeaders(), "", "")
		if rec.Code != http.StatusNotFound {
			t.Fatalf("cancel missing task status = %d, want 404; body = %s", rec.Code, rec.Body.String())
		}
		if got := decodeRawMap(t, rec.Body.Bytes()); got["error"] != "download_not_found" {
			t.Errorf("cancel missing task error = %v, want download_not_found", got["error"])
		}
		_, cancels, gets, _, _ := stub.counts()
		if gets != 1 || cancels != 1 {
			t.Errorf("service calls = gets %d cancels %d, want 1/1", gets, cancels)
		}
	})

	t.Run("empty lists are arrays", func(t *testing.T) {
		stub := &recordingDownloads{}
		h := newGuardHandler(t, stub)
		rec := guardRequest(t, h, http.MethodGet, "/api/v1/core/downloads", "", nil, "", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET downloads status = %d, body = %s", rec.Code, rec.Body.String())
		}
		raw := decodeRawMap(t, rec.Body.Bytes())
		assertExactKeys(t, raw, "active", "recent")
		if raw["active"] != nil {
			t.Errorf("active = %v, want null", raw["active"])
		}
		if recent, ok := raw["recent"].([]any); !ok || len(recent) != 0 {
			t.Errorf("recent = %v, want an empty array", raw["recent"])
		}
		rec = guardRequest(t, h, http.MethodGet, "/api/v1/core/artifacts", "", nil, "", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET artifacts status = %d, body = %s", rec.Code, rec.Body.String())
		}
		raw = decodeRawMap(t, rec.Body.Bytes())
		assertExactKeys(t, raw, "artifacts")
		if artifacts, ok := raw["artifacts"].([]any); !ok || len(artifacts) != 0 {
			t.Errorf("artifacts = %v, want an empty array", raw["artifacts"])
		}
	})

	t.Run("cancel endpoint write guard", func(t *testing.T) {
		stub := &recordingDownloads{cancelTask: sampleGuardTask(core.TaskCanceled), cancelOK: true}
		h := newGuardHandler(t, stub)
		rec := guardRequest(t, h, http.MethodPost, "/api/v1/core/downloads/dl_guard/cancel", "",
			map[string]string{"Content-Type": "application/json", "Origin": "https://evil.example"}, "", "")
		if rec.Code != http.StatusForbidden {
			t.Fatalf("cross-origin cancel status = %d, want 403; body = %s", rec.Code, rec.Body.String())
		}
		if _, cancels, _, _, _ := stub.counts(); cancels != 0 {
			t.Errorf("cross-origin cancel reached the service %d times", cancels)
		}
		rec = guardRequest(t, h, http.MethodPost, "/api/v1/core/downloads/dl_guard/cancel", "",
			map[string]string{"Content-Type": "text/plain"}, "", "")
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("non-JSON cancel status = %d, want 400; body = %s", rec.Code, rec.Body.String())
		}
		rec = guardRequest(t, h, http.MethodPost, "/api/v1/core/downloads/dl_guard/cancel", "",
			map[string]string{"Content-Type": "application/json", "Origin": "http://127.0.0.1:8080"}, "", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("same-origin cancel status = %d, want 200; body = %s", rec.Code, rec.Body.String())
		}
		raw := decodeRawMap(t, rec.Body.Bytes())
		assertExactKeys(t, raw, "id", "version", "os", "arch", "assetName", "state",
			"bytesDownloaded", "bytesTotal", "errorCode", "createdAt", "updatedAt")
		if raw["state"] != "canceled" || raw["errorCode"] != nil {
			t.Errorf("cancel response = %v", raw)
		}
		if _, cancels, _, _, _ := stub.counts(); cancels != 1 {
			t.Errorf("cancel calls = %d, want 1", cancels)
		}
	})
}
