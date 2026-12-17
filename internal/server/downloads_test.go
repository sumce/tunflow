package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sumce/tunflow/internal/api"
	"github.com/sumce/tunflow/internal/core"
)

type serverDownloadsStub struct {
	task core.DownloadTask
}

func (s serverDownloadsStub) Start(context.Context, core.StartDownloadRequest) (core.DownloadTask, bool, error) {
	return s.task, true, nil
}

func (s serverDownloadsStub) Get(context.Context, string) (core.DownloadTask, bool, error) {
	return s.task, true, nil
}

func (s serverDownloadsStub) List(context.Context) (core.DownloadList, error) {
	return core.DownloadList{Active: &s.task}, nil
}

func (s serverDownloadsStub) Cancel(context.Context, string) (core.DownloadTask, bool, error) {
	return s.task, true, nil
}

func (s serverDownloadsStub) ListArtifacts(context.Context) ([]core.Artifact, error) {
	return nil, nil
}

func TestCoreDownloadsThroughServer(t *testing.T) {
	size := int64(22782316)
	task := core.DownloadTask{
		ID:              "dl_abc123",
		Version:         "v1.19.35",
		OS:              "linux",
		Arch:            "amd64",
		AssetName:       "mihomo-linux-amd64-compatible-v1.19.35.gz",
		State:           core.TaskResolving,
		BytesDownloaded: 0,
		BytesTotal:      &size,
		CreatedAt:       time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC),
		UpdatedAt:       time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC),
	}
	s := newTestServer(t, Options{
		Version:   "test",
		WebFS:     testFS(),
		Downloads: serverDownloadsStub{task: task},
	})

	list := doRequest(t, s.Handler(), http.MethodGet, "/api/v1/core/downloads")
	if list.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/core/downloads = %d, want 200; body = %q", list.Code, list.Body.String())
	}
	assertJSON(t, list)
	if got := decodeJSON[api.CoreDownloadListResponse](t, list); got.Active == nil || got.Active.ID != "dl_abc123" {
		t.Errorf("list = %+v, want active dl_abc123", got)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/core/downloads", strings.NewReader(`{"arch":"amd64","version":"v1.19.35"}`))
	req.Host = "127.0.0.1:8080"
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("POST /api/v1/core/downloads = %d, want 202; body = %q", rec.Code, rec.Body.String())
	}
	assertJSON(t, rec)
	if got := decodeJSON[api.CoreDownloadTaskResponse](t, rec); got.ID != "dl_abc123" || got.State != "resolving" {
		t.Errorf("create response = %+v", got)
	}

	// Method mismatches keep the JSON 405 convention and are not swallowed by
	// the WebUI SPA fallback.
	put := doRequest(t, s.Handler(), http.MethodPut, "/api/v1/core/downloads")
	if put.Code != http.StatusMethodNotAllowed {
		t.Fatalf("PUT /api/v1/core/downloads = %d, want 405; body = %q", put.Code, put.Body.String())
	}
	assertJSON(t, put)
	if allow := put.Header().Get("Allow"); allow != "GET, POST" {
		t.Errorf("Allow = %q, want GET, POST", allow)
	}

	artifacts := doRequest(t, s.Handler(), http.MethodGet, "/api/v1/core/artifacts")
	if artifacts.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/core/artifacts = %d, want 200", artifacts.Code)
	}
	if strings.Contains(artifacts.Body.String(), indexMarker) {
		t.Fatalf("artifacts response contains the SPA index: %q", artifacts.Body.String())
	}
}
