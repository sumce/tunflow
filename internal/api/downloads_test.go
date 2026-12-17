package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sumce/tunflow/internal/core"
)

type stubCoreDownloads struct {
	startTask    core.DownloadTask
	startCreated bool
	startErr     error
	startReqs    []core.StartDownloadRequest

	getTask core.DownloadTask
	getOK   bool
	getErr  error
	getIDs  []string

	list    core.DownloadList
	listErr error

	cancelTask core.DownloadTask
	cancelOK   bool
	cancelErr  error
	cancelIDs  []string

	artifacts    []core.Artifact
	artifactsErr error
}

func (s *stubCoreDownloads) Start(_ context.Context, req core.StartDownloadRequest) (core.DownloadTask, bool, error) {
	s.startReqs = append(s.startReqs, req)
	if s.startErr != nil {
		return core.DownloadTask{}, false, s.startErr
	}
	return s.startTask, s.startCreated, nil
}

func (s *stubCoreDownloads) Get(_ context.Context, id string) (core.DownloadTask, bool, error) {
	s.getIDs = append(s.getIDs, id)
	if s.getErr != nil {
		return core.DownloadTask{}, false, s.getErr
	}
	return s.getTask, s.getOK, nil
}

func (s *stubCoreDownloads) List(context.Context) (core.DownloadList, error) {
	if s.listErr != nil {
		return core.DownloadList{}, s.listErr
	}
	return s.list, nil
}

func (s *stubCoreDownloads) Cancel(_ context.Context, id string) (core.DownloadTask, bool, error) {
	s.cancelIDs = append(s.cancelIDs, id)
	if s.cancelErr != nil {
		return core.DownloadTask{}, false, s.cancelErr
	}
	return s.cancelTask, s.cancelOK, nil
}

func (s *stubCoreDownloads) ListArtifacts(context.Context) ([]core.Artifact, error) {
	if s.artifactsErr != nil {
		return nil, s.artifactsErr
	}
	return s.artifacts, nil
}

func sampleDownloadTask() core.DownloadTask {
	size := int64(22782316)
	return core.DownloadTask{
		ID:              "dl_abc123",
		Version:         "v1.19.35",
		OS:              "linux",
		Arch:            "amd64",
		AssetName:       "mihomo-linux-amd64-compatible-v1.19.35.gz",
		State:           core.TaskDownloading,
		BytesDownloaded: 1024,
		BytesTotal:      &size,
		CreatedAt:       time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC),
		UpdatedAt:       time.Date(2026, 12, 17, 12, 0, 1, 0, time.UTC),
	}
}

func sampleArtifact() core.Artifact {
	return core.Artifact{
		Version:      "v1.19.35",
		OS:           "linux",
		Arch:         "amd64",
		AssetName:    "mihomo-linux-amd64-compatible-v1.19.35.gz",
		SizeBytes:    22782316,
		SHA256:       strings.Repeat("ab", 32),
		DownloadedAt: time.Date(2026, 12, 17, 12, 30, 0, 0, time.UTC),
	}
}

func doDownloadRequest(t *testing.T, h http.Handler, method, target, body string, headers map[string]string, host string) *httptest.ResponseRecorder {
	t.Helper()
	return doDownloadRequestFrom(t, h, method, target, body, headers, host, "127.0.0.1:12345")
}

func doDownloadRequestFrom(t *testing.T, h http.Handler, method, target, body string, headers map[string]string, host, remoteAddr string) *httptest.ResponseRecorder {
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

func decodeRawMap(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("response body is not a JSON object (%v): %q", err, rec.Body.String())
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

func TestCreateCoreDownloadAccepted(t *testing.T) {
	stub := &stubCoreDownloads{startTask: sampleDownloadTask(), startCreated: true}
	h := New(Config{Version: "test", Downloads: stub})
	rec := doDownloadRequest(t, h, http.MethodPost, "/api/v1/core/downloads",
		`{"arch":"amd64","version":"v1.19.35"}`, jsonHeaders(), "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202; body = %q", rec.Code, rec.Body.String())
	}
	assertJSONContentType(t, rec)
	if loc := rec.Header().Get("Location"); loc != "/api/v1/core/downloads/dl_abc123" {
		t.Errorf("Location = %q, want /api/v1/core/downloads/dl_abc123", loc)
	}
	if cors := rec.Header().Get("Access-Control-Allow-Origin"); cors != "" {
		t.Errorf("unexpected CORS header %q", cors)
	}
	raw := decodeRawMap(t, rec)
	assertExactKeys(t, raw, "id", "version", "os", "arch", "assetName", "state",
		"bytesDownloaded", "bytesTotal", "errorCode", "createdAt", "updatedAt")
	if raw["state"] != "downloading" || raw["bytesDownloaded"] != float64(1024) || raw["bytesTotal"] != float64(22782316) {
		t.Errorf("task body = %v", raw)
	}
	if raw["errorCode"] != nil {
		t.Errorf("errorCode = %v, want null", raw["errorCode"])
	}
	if raw["createdAt"] != "2026-12-17T12:00:00Z" || raw["updatedAt"] != "2026-12-17T12:00:01Z" {
		t.Errorf("timestamps = %v / %v", raw["createdAt"], raw["updatedAt"])
	}
	if len(stub.startReqs) != 1 || stub.startReqs[0] != (core.StartDownloadRequest{Arch: "amd64", Version: "v1.19.35"}) {
		t.Errorf("Start requests = %+v", stub.startReqs)
	}
}

func TestCreateCoreDownloadReusesTaskWithOK(t *testing.T) {
	stub := &stubCoreDownloads{startTask: sampleDownloadTask(), startCreated: false}
	h := New(Config{Version: "test", Downloads: stub})
	rec := doDownloadRequest(t, h, http.MethodPost, "/api/v1/core/downloads",
		`{"arch":"amd64","version":"v1.19.35"}`, jsonHeaders(), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %q", rec.Code, rec.Body.String())
	}
	if loc := rec.Header().Get("Location"); loc != "" {
		t.Errorf("Location = %q, want empty for reused task", loc)
	}
}

func TestCreateCoreDownloadRejectsInvalidBodies(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{name: "empty body", body: ""},
		{name: "malformed json", body: `{"arch":"amd64"`},
		{name: "not json", body: "arch=amd64"},
		{name: "array", body: `[]`},
		{name: "missing arch", body: `{"version":"v1.19.35"}`},
		{name: "missing version", body: `{"arch":"amd64"}`},
		{name: "empty arch", body: `{"arch":"","version":"v1.19.35"}`},
		{name: "empty version", body: `{"arch":"amd64","version":""}`},
		{name: "bad arch", body: `{"arch":"arm","version":"v1.19.35"}`},
		{name: "soft float version", body: `{"arch":"amd64","version":"1.19.35"}`},
		{name: "prerelease version", body: `{"arch":"amd64","version":"v1.19.35-beta.1"}`},
		{name: "path version", body: `{"arch":"amd64","version":"v1.19.35/../v2.0.0"}`},
		{name: "unknown url field", body: `{"arch":"amd64","version":"v1.19.35","url":"https://example.invalid/x.gz"}`},
		{name: "unknown digest field", body: `{"arch":"amd64","version":"v1.19.35","sha256":"` + strings.Repeat("a", 64) + `"}`},
		{name: "duplicate arch field", body: `{"arch":"amd64","arch":"arm64","version":"v1.19.35"}`},
		{name: "duplicate version field", body: `{"arch":"amd64","version":"v1.19.35","version":"v1.19.36"}`},
		{name: "null arch", body: `{"arch":null,"version":"v1.19.35"}`},
		{name: "numeric version", body: `{"arch":"amd64","version":11935}`},
		{name: "trailing json", body: `{"arch":"amd64","version":"v1.19.35"}{"arch":"arm64"}`},
		{name: "oversized body", body: `{"arch":"amd64","version":"v1.19.35","padding":"` + strings.Repeat("x", 5000) + `"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := &stubCoreDownloads{startTask: sampleDownloadTask(), startCreated: true}
			h := New(Config{Version: "test", Downloads: stub})
			rec := doDownloadRequest(t, h, http.MethodPost, "/api/v1/core/downloads", tc.body, jsonHeaders(), "")
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body = %q", rec.Code, rec.Body.String())
			}
			assertJSONContentType(t, rec)
			got := decodeBody[ErrorResponse](t, rec)
			if got.Error != "invalid_request" {
				t.Errorf("error = %q, want invalid_request", got.Error)
			}
			if got.Message != "request body must contain only arch and a stable version" {
				t.Errorf("message = %q, want the fixed validation message", got.Message)
			}
			if len(stub.startReqs) != 0 {
				t.Errorf("Start was called %d times for an invalid body", len(stub.startReqs))
			}
		})
	}
}

func TestCoreDownloadWriteOriginAndContentTypeGuards(t *testing.T) {
	validBody := `{"arch":"amd64","version":"v1.19.35"}`
	cases := []struct {
		name       string
		headers    map[string]string
		host       string
		remoteAddr string
		wantStatus int
		wantCode   string
	}{
		{
			name:       "no origin header",
			headers:    map[string]string{"Content-Type": "application/json"},
			wantStatus: http.StatusAccepted,
		},
		{
			name:       "same origin",
			headers:    map[string]string{"Content-Type": "application/json", "Origin": "http://127.0.0.1:8080"},
			wantStatus: http.StatusAccepted,
		},
		{
			name:       "same origin localhost",
			headers:    map[string]string{"Content-Type": "application/json", "Origin": "http://localhost:8080"},
			host:       "localhost:8080",
			wantStatus: http.StatusAccepted,
		},
		{
			name:       "vite dev origin",
			headers:    map[string]string{"Content-Type": "application/json", "Origin": "http://localhost:5173"},
			wantStatus: http.StatusAccepted,
		},
		{
			name:       "vite preview origin",
			headers:    map[string]string{"Content-Type": "application/json", "Origin": "http://127.0.0.1:4173"},
			wantStatus: http.StatusAccepted,
		},
		{
			name:       "content type with charset",
			headers:    map[string]string{"Content-Type": "application/json; charset=utf-8"},
			wantStatus: http.StatusAccepted,
		},
		{
			name:       "same-origin fetch metadata",
			headers:    map[string]string{"Content-Type": "application/json", "Sec-Fetch-Site": "same-origin"},
			wantStatus: http.StatusAccepted,
		},
		{
			name:       "cross origin",
			headers:    map[string]string{"Content-Type": "application/json", "Origin": "https://evil.example"},
			wantStatus: http.StatusForbidden,
			wantCode:   "forbidden",
		},
		{
			name:       "cross site subdomain",
			headers:    map[string]string{"Content-Type": "application/json", "Origin": "http://example.com.evil.example"},
			wantStatus: http.StatusForbidden,
			wantCode:   "forbidden",
		},
		{
			name:       "null origin",
			headers:    map[string]string{"Content-Type": "application/json", "Origin": "null"},
			wantStatus: http.StatusForbidden,
			wantCode:   "forbidden",
		},
		{
			name:       "origin with path",
			headers:    map[string]string{"Content-Type": "application/json", "Origin": "http://127.0.0.1:8080/path"},
			wantStatus: http.StatusForbidden,
			wantCode:   "forbidden",
		},
		{
			name:       "unexpected vite port",
			headers:    map[string]string{"Content-Type": "application/json", "Origin": "http://localhost:5174"},
			wantStatus: http.StatusForbidden,
			wantCode:   "forbidden",
		},
		{
			name:       "cross-site fetch metadata without origin",
			headers:    map[string]string{"Content-Type": "application/json", "Sec-Fetch-Site": "cross-site"},
			wantStatus: http.StatusForbidden,
			wantCode:   "forbidden",
		},
		{
			name:       "same-site fetch metadata without origin",
			headers:    map[string]string{"Content-Type": "application/json", "Sec-Fetch-Site": "same-site"},
			wantStatus: http.StatusForbidden,
			wantCode:   "forbidden",
		},
		{
			name:       "missing content type",
			headers:    map[string]string{},
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
		},
		{
			name:       "text plain content type",
			headers:    map[string]string{"Content-Type": "text/plain"},
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
		},
		{
			name:       "non-loopback host with matching origin",
			headers:    map[string]string{"Content-Type": "application/json", "Origin": "http://example.com"},
			host:       "example.com",
			wantStatus: http.StatusForbidden,
			wantCode:   "forbidden",
		},
		{
			name:       "non-loopback host without origin",
			headers:    map[string]string{"Content-Type": "application/json"},
			host:       "example.com",
			wantStatus: http.StatusForbidden,
			wantCode:   "forbidden",
		},
		{
			name:       "non-loopback remote address",
			headers:    map[string]string{"Content-Type": "application/json"},
			remoteAddr: "192.0.2.10:12345",
			wantStatus: http.StatusForbidden,
			wantCode:   "forbidden",
		},
		{
			name:       "ipv6 loopback host and remote",
			headers:    map[string]string{"Content-Type": "application/json", "Origin": "http://[::1]:8080"},
			host:       "[::1]:8080",
			remoteAddr: "[::1]:12345",
			wantStatus: http.StatusAccepted,
		},
		{
			name:       "forwarded host does not bypass loopback host check",
			headers:    map[string]string{"Content-Type": "application/json", "X-Forwarded-Host": "127.0.0.1:8080"},
			host:       "evil.example",
			wantStatus: http.StatusForbidden,
			wantCode:   "forbidden",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := &stubCoreDownloads{startTask: sampleDownloadTask(), startCreated: true}
			h := New(Config{Version: "test", Downloads: stub})
			remoteAddr := tc.remoteAddr
			if remoteAddr == "" {
				remoteAddr = "127.0.0.1:12345"
			}
			rec := doDownloadRequestFrom(t, h, http.MethodPost, "/api/v1/core/downloads", validBody, tc.headers, tc.host, remoteAddr)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body = %q", rec.Code, tc.wantStatus, rec.Body.String())
			}
			assertJSONContentType(t, rec)
			if cors := rec.Header().Get("Access-Control-Allow-Origin"); cors != "" {
				t.Errorf("unexpected CORS header %q", cors)
			}
			if tc.wantCode != "" {
				if got := decodeBody[ErrorResponse](t, rec); got.Error != tc.wantCode {
					t.Errorf("error = %q, want %q", got.Error, tc.wantCode)
				}
			}
			if tc.wantStatus != http.StatusAccepted && len(stub.startReqs) != 0 {
				t.Errorf("Start was called %d times for a rejected write request", len(stub.startReqs))
			}
		})
	}
}

func TestListCoreDownloads(t *testing.T) {
	active := sampleDownloadTask()
	recent := sampleDownloadTask()
	recent.ID = "dl_recent"
	recent.State = core.TaskSucceeded
	recent.BytesDownloaded = 22782316
	stub := &stubCoreDownloads{list: core.DownloadList{Active: &active, Recent: []core.DownloadTask{recent}}}
	h := New(Config{Version: "test", Downloads: stub})
	rec := doDownloadRequest(t, h, http.MethodGet, "/api/v1/core/downloads", "", nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %q", rec.Code, rec.Body.String())
	}
	assertJSONContentType(t, rec)
	raw := decodeRawMap(t, rec)
	assertExactKeys(t, raw, "active", "recent")
	activeRaw, ok := raw["active"].(map[string]any)
	if !ok || activeRaw["id"] != "dl_abc123" {
		t.Errorf("active = %v", raw["active"])
	}
	recentRaw, ok := raw["recent"].([]any)
	if !ok || len(recentRaw) != 1 {
		t.Fatalf("recent = %v, want one task", raw["recent"])
	}
	first, ok := recentRaw[0].(map[string]any)
	if !ok || first["id"] != "dl_recent" || first["state"] != "succeeded" {
		t.Errorf("recent[0] = %v", recentRaw[0])
	}
}

func TestListCoreDownloadsEmptyArrays(t *testing.T) {
	stub := &stubCoreDownloads{list: core.DownloadList{}}
	h := New(Config{Version: "test", Downloads: stub})
	rec := doDownloadRequest(t, h, http.MethodGet, "/api/v1/core/downloads", "", nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	raw := decodeRawMap(t, rec)
	if raw["active"] != nil {
		t.Errorf("active = %v, want null", raw["active"])
	}
	recent, ok := raw["recent"].([]any)
	if !ok || len(recent) != 0 {
		t.Errorf("recent = %v, want an empty array (not null)", raw["recent"])
	}
}

func TestGetCoreDownload(t *testing.T) {
	stub := &stubCoreDownloads{getTask: sampleDownloadTask(), getOK: true}
	h := New(Config{Version: "test", Downloads: stub})
	rec := doDownloadRequest(t, h, http.MethodGet, "/api/v1/core/downloads/dl_abc123", "", nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %q", rec.Code, rec.Body.String())
	}
	assertJSONContentType(t, rec)
	if len(stub.getIDs) != 1 || stub.getIDs[0] != "dl_abc123" {
		t.Errorf("Get ids = %v, want [dl_abc123]", stub.getIDs)
	}
	raw := decodeRawMap(t, rec)
	assertExactKeys(t, raw, "id", "version", "os", "arch", "assetName", "state",
		"bytesDownloaded", "bytesTotal", "errorCode", "createdAt", "updatedAt")

	stub.getOK = false
	missing := doDownloadRequest(t, h, http.MethodGet, "/api/v1/core/downloads/missing", "", nil, "")
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing status = %d, want 404; body = %q", missing.Code, missing.Body.String())
	}
	assertJSONContentType(t, missing)
	if got := decodeBody[ErrorResponse](t, missing); got.Error != "download_not_found" || got.Message != "download task was not found" {
		t.Errorf("missing error = %+v", got)
	}
}

func TestGetCoreDownloadFailedTaskFields(t *testing.T) {
	task := sampleDownloadTask()
	task.State = core.TaskFailed
	task.BytesTotal = nil
	task.ErrorCode = core.TaskErrorChecksumMismatch
	stub := &stubCoreDownloads{getTask: task, getOK: true}
	h := New(Config{Version: "test", Downloads: stub})
	rec := doDownloadRequest(t, h, http.MethodGet, "/api/v1/core/downloads/dl_abc123", "", nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	raw := decodeRawMap(t, rec)
	if raw["bytesTotal"] != nil {
		t.Errorf("bytesTotal = %v, want null", raw["bytesTotal"])
	}
	if raw["errorCode"] != "checksum_mismatch" {
		t.Errorf("errorCode = %v, want checksum_mismatch", raw["errorCode"])
	}
	if raw["state"] != "failed" {
		t.Errorf("state = %v, want failed", raw["state"])
	}
}

func TestCancelCoreDownload(t *testing.T) {
	canceled := sampleDownloadTask()
	canceled.State = core.TaskCanceled
	stub := &stubCoreDownloads{cancelTask: canceled, cancelOK: true}
	h := New(Config{Version: "test", Downloads: stub})
	rec := doDownloadRequest(t, h, http.MethodPost, "/api/v1/core/downloads/dl_abc123/cancel", "",
		jsonHeaders(), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %q", rec.Code, rec.Body.String())
	}
	assertJSONContentType(t, rec)
	raw := decodeRawMap(t, rec)
	if raw["state"] != "canceled" {
		t.Errorf("state = %v, want canceled", raw["state"])
	}
	if len(stub.cancelIDs) != 1 || stub.cancelIDs[0] != "dl_abc123" {
		t.Errorf("Cancel ids = %v, want [dl_abc123]", stub.cancelIDs)
	}

	stub.cancelOK = false
	missing := doDownloadRequest(t, h, http.MethodPost, "/api/v1/core/downloads/missing/cancel", "",
		jsonHeaders(), "")
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing status = %d, want 404; body = %q", missing.Code, missing.Body.String())
	}
	if got := decodeBody[ErrorResponse](t, missing); got.Error != "download_not_found" {
		t.Errorf("missing error = %q, want download_not_found", got.Error)
	}
}

func TestCancelCoreDownloadRequiresTrustedWrite(t *testing.T) {
	canceled := sampleDownloadTask()
	canceled.State = core.TaskCanceled
	stub := &stubCoreDownloads{cancelTask: canceled, cancelOK: true}
	h := New(Config{Version: "test", Downloads: stub})

	crossOrigin := doDownloadRequest(t, h, http.MethodPost, "/api/v1/core/downloads/dl_abc123/cancel", "",
		map[string]string{"Content-Type": "application/json", "Origin": "https://evil.example"}, "")
	if crossOrigin.Code != http.StatusForbidden {
		t.Fatalf("cross-origin cancel status = %d, want 403; body = %q", crossOrigin.Code, crossOrigin.Body.String())
	}
	if got := decodeBody[ErrorResponse](t, crossOrigin); got.Error != "forbidden" {
		t.Errorf("cross-origin cancel error = %q, want forbidden", got.Error)
	}
	missingContentType := doDownloadRequest(t, h, http.MethodPost, "/api/v1/core/downloads/dl_abc123/cancel", "",
		map[string]string{}, "")
	if missingContentType.Code != http.StatusBadRequest {
		t.Fatalf("missing content-type cancel status = %d, want 400", missingContentType.Code)
	}
	if len(stub.cancelIDs) != 0 {
		t.Errorf("Cancel was called %d times for rejected write requests", len(stub.cancelIDs))
	}
}

func TestCancelCoreDownloadRejectsNonTerminalResult(t *testing.T) {
	// A successful cancellation must only expose a terminal state; an older
	// active record must never be returned as HTTP 200.
	stub := &stubCoreDownloads{cancelTask: sampleDownloadTask(), cancelOK: true}
	h := New(Config{Version: "test", Downloads: stub})
	rec := doDownloadRequest(t, h, http.MethodPost, "/api/v1/core/downloads/dl_abc123/cancel", "",
		jsonHeaders(), "")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500; body = %q", rec.Code, rec.Body.String())
	}
	assertJSONContentType(t, rec)
	got := decodeBody[ErrorResponse](t, rec)
	if got.Error != "internal_error" || got.Message != "internal server error" {
		t.Errorf("error = %+v, want internal_error/internal server error", got)
	}
	if strings.Contains(rec.Body.String(), "downloading") {
		t.Errorf("response exposes the non-terminal state: %q", rec.Body.String())
	}
}

func TestListCoreArtifacts(t *testing.T) {
	stub := &stubCoreDownloads{artifacts: []core.Artifact{sampleArtifact()}}
	h := New(Config{Version: "test", Downloads: stub})
	rec := doDownloadRequest(t, h, http.MethodGet, "/api/v1/core/artifacts", "", nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %q", rec.Code, rec.Body.String())
	}
	assertJSONContentType(t, rec)
	raw := decodeRawMap(t, rec)
	assertExactKeys(t, raw, "artifacts")
	list, ok := raw["artifacts"].([]any)
	if !ok || len(list) != 1 {
		t.Fatalf("artifacts = %v, want one artifact", raw["artifacts"])
	}
	artifact, ok := list[0].(map[string]any)
	if !ok {
		t.Fatalf("artifact = %v", list[0])
	}
	assertExactKeys(t, artifact, "version", "os", "arch", "assetName", "sizeBytes", "sha256", "downloadedAt")
	if artifact["sha256"] != strings.Repeat("ab", 32) || artifact["downloadedAt"] != "2026-12-17T12:30:00Z" {
		t.Errorf("artifact = %v", artifact)
	}

	stub.artifacts = nil
	empty := doDownloadRequest(t, h, http.MethodGet, "/api/v1/core/artifacts", "", nil, "")
	emptyRaw := decodeRawMap(t, empty)
	if list, ok := emptyRaw["artifacts"].([]any); !ok || len(list) != 0 {
		t.Errorf("empty artifacts = %v, want []", emptyRaw["artifacts"])
	}
}

func TestCoreDownloadErrorMapping(t *testing.T) {
	cases := []struct {
		name        string
		err         error
		wantStatus  int
		wantCode    string
		wantMessage string
	}{
		{
			name:        "invalid request",
			err:         core.ErrInvalidRequest,
			wantStatus:  http.StatusBadRequest,
			wantCode:    "invalid_request",
			wantMessage: "invalid request",
		},
		{
			name:        "download busy",
			err:         core.ErrDownloadBusy,
			wantStatus:  http.StatusConflict,
			wantCode:    "download_busy",
			wantMessage: "another core download is already active",
		},
		{
			name:        "download not found",
			err:         core.ErrDownloadNotFound,
			wantStatus:  http.StatusNotFound,
			wantCode:    "download_not_found",
			wantMessage: "download task was not found",
		},
		{
			name:        "task state unconfirmed",
			err:         fmt.Errorf("wrapped: %w", core.ErrTaskStateUnconfirmed),
			wantStatus:  http.StatusInternalServerError,
			wantCode:    "internal_error",
			wantMessage: "internal server error",
		},
		{
			name:        "internal error hides details",
			err:         errors.New("secret-internal-detail"),
			wantStatus:  http.StatusInternalServerError,
			wantCode:    "internal_error",
			wantMessage: "internal server error",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := &stubCoreDownloads{startErr: tc.err}
			h := New(Config{Version: "test", Downloads: stub})
			rec := doDownloadRequest(t, h, http.MethodPost, "/api/v1/core/downloads",
				`{"arch":"amd64","version":"v1.19.35"}`, jsonHeaders(), "")
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body = %q", rec.Code, tc.wantStatus, rec.Body.String())
			}
			assertJSONContentType(t, rec)
			got := decodeBody[ErrorResponse](t, rec)
			if got.Error != tc.wantCode || got.Message != tc.wantMessage {
				t.Errorf("error = %+v, want code %q message %q", got, tc.wantCode, tc.wantMessage)
			}
			if strings.Contains(rec.Body.String(), "secret-internal-detail") {
				t.Errorf("response leaks internal detail: %q", rec.Body.String())
			}
		})
	}
}

func TestCoreDownloadServiceErrorsBecomeInternalError(t *testing.T) {
	stub := &stubCoreDownloads{
		listErr:      errors.New("secret list detail"),
		getErr:       errors.New("secret get detail"),
		cancelErr:    errors.New("secret cancel detail"),
		artifactsErr: errors.New("secret artifacts detail"),
	}
	h := New(Config{Version: "test", Downloads: stub})
	requests := []struct {
		method  string
		target  string
		body    string
		headers map[string]string
	}{
		{method: http.MethodGet, target: "/api/v1/core/downloads"},
		{method: http.MethodGet, target: "/api/v1/core/downloads/dl_x"},
		{method: http.MethodPost, target: "/api/v1/core/downloads/dl_x/cancel", headers: jsonHeaders()},
		{method: http.MethodGet, target: "/api/v1/core/artifacts"},
	}
	for _, req := range requests {
		rec := doDownloadRequest(t, h, req.method, req.target, req.body, req.headers, "")
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("%s %s status = %d, want 500; body = %q", req.method, req.target, rec.Code, rec.Body.String())
		}
		assertJSONContentType(t, rec)
		got := decodeBody[ErrorResponse](t, rec)
		if got.Error != "internal_error" || got.Message != "internal server error" {
			t.Errorf("%s %s error = %+v", req.method, req.target, got)
		}
		if strings.Contains(rec.Body.String(), "secret") {
			t.Errorf("%s %s leaks internal detail: %q", req.method, req.target, rec.Body.String())
		}
	}
}

func TestCoreDownloadServiceMissingIsInternalError(t *testing.T) {
	h := New(Config{Version: "test"})
	rec := doDownloadRequest(t, h, http.MethodGet, "/api/v1/core/downloads", "", nil, "")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500; body = %q", rec.Code, rec.Body.String())
	}
	if got := decodeBody[ErrorResponse](t, rec); got.Error != "internal_error" {
		t.Errorf("error = %q, want internal_error", got.Error)
	}
}

func TestCoreDownloadUnsupportedMethods(t *testing.T) {
	stub := &stubCoreDownloads{startTask: sampleDownloadTask(), startCreated: true, getTask: sampleDownloadTask(), getOK: true}
	h := New(Config{Version: "test", Downloads: stub})
	cases := []struct {
		method    string
		target    string
		wantAllow string
	}{
		{method: http.MethodPut, target: "/api/v1/core/downloads", wantAllow: "GET, POST"},
		{method: http.MethodDelete, target: "/api/v1/core/downloads", wantAllow: "GET, POST"},
		{method: http.MethodPatch, target: "/api/v1/core/downloads", wantAllow: "GET, POST"},
		{method: http.MethodPost, target: "/api/v1/core/downloads/dl_x", wantAllow: "GET"},
		{method: http.MethodGet, target: "/api/v1/core/downloads/dl_x/cancel", wantAllow: "POST"},
		{method: http.MethodPost, target: "/api/v1/core/artifacts", wantAllow: "GET"},
	}
	for _, tc := range cases {
		rec := doDownloadRequest(t, h, tc.method, tc.target, "", nil, "")
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s %s status = %d, want 405; body = %q", tc.method, tc.target, rec.Code, rec.Body.String())
			continue
		}
		assertJSONContentType(t, rec)
		if allow := rec.Header().Get("Allow"); allow != tc.wantAllow {
			t.Errorf("%s %s Allow = %q, want %q", tc.method, tc.target, allow, tc.wantAllow)
		}
		if got := decodeBody[ErrorResponse](t, rec); got.Error != "method_not_allowed" {
			t.Errorf("%s %s error = %q, want method_not_allowed", tc.method, tc.target, got.Error)
		}
	}
}

func TestCoreDownloadUnknownPathsReturnJSON404(t *testing.T) {
	stub := &stubCoreDownloads{}
	h := New(Config{Version: "test", Downloads: stub})
	for _, target := range []string{
		"/api/v1/core/downloads/dl_x/extra",
		"/api/v1/core/artifacts/extra",
		"/api/v1/core/downloads/",
	} {
		rec := doDownloadRequest(t, h, http.MethodGet, target, "", nil, "")
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s status = %d, want 404; body = %q", target, rec.Code, rec.Body.String())
		}
		assertJSONContentType(t, rec)
		if got := decodeBody[ErrorResponse](t, rec); got.Error != "not_found" {
			t.Errorf("GET %s error = %q, want not_found", target, got.Error)
		}
	}
}
