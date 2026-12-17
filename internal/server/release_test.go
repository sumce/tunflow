package server

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/sumce/tunflow/internal/api"
	"github.com/sumce/tunflow/internal/core"
)

type stubReleaseResolver struct {
	release core.Release
}

func (s stubReleaseResolver) Resolve(_ context.Context, _ core.ResolveRequest) (core.Release, error) {
	return s.release, nil
}

func TestCoreReleaseResolveThroughServer(t *testing.T) {
	s := newTestServer(t, Options{
		Version: "test",
		WebFS:   testFS(),
		Releases: stubReleaseResolver{release: core.Release{
			Version:   "v1.19.35",
			OS:        "linux",
			Arch:      "amd64",
			AssetName: "mihomo-linux-amd64-compatible-v1.19.35.gz",
			SizeBytes: 22782316,
			SHA256:    strings.Repeat("ab", 32),
		}},
	})

	rec := doRequest(t, s.Handler(), http.MethodGet, "/api/v1/core/releases/resolve?arch=amd64")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %q", rec.Code, rec.Body.String())
	}
	assertJSON(t, rec)
	if rid := rec.Header().Get("X-Request-Id"); rid == "" {
		t.Error("X-Request-Id response header is empty")
	}
	got := decodeJSON[api.CoreReleaseResponse](t, rec)
	if got.Version != "v1.19.35" || got.Arch != "amd64" || got.OS != "linux" {
		t.Errorf("response = %+v, want linux/amd64 v1.19.35", got)
	}
	if got.SHA256 != strings.Repeat("ab", 32) {
		t.Errorf("sha256 = %q", got.SHA256)
	}

	// The new endpoint must not be swallowed by the WebUI SPA fallback and must
	// keep the JSON 405 convention for unsupported methods.
	post := doRequest(t, s.Handler(), http.MethodPost, "/api/v1/core/releases/resolve?arch=amd64")
	if post.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want 405; body = %q", post.Code, post.Body.String())
	}
	assertJSON(t, post)
	if allow := post.Header().Get("Allow"); allow != http.MethodGet {
		t.Errorf("Allow = %q, want GET", allow)
	}
	if got := decodeJSON[api.ErrorResponse](t, post); got.Error != "method_not_allowed" {
		t.Errorf("error = %q, want method_not_allowed", got.Error)
	}

	// Existing surfaces keep working next to the new endpoint.
	if health := doRequest(t, s.Handler(), http.MethodGet, "/api/v1/health"); health.Code != http.StatusOK {
		t.Errorf("GET /api/v1/health = %d, want 200", health.Code)
	}
	if info := doRequest(t, s.Handler(), http.MethodGet, "/api/v1/system/info"); info.Code != http.StatusOK {
		t.Errorf("GET /api/v1/system/info = %d, want 200", info.Code)
	}
	if spa := doRequest(t, s.Handler(), http.MethodGet, "/interfaces"); spa.Code != http.StatusOK || !strings.Contains(spa.Body.String(), indexMarker) {
		t.Errorf("GET /interfaces = %d body %q; want SPA fallback", spa.Code, spa.Body.String())
	}
}
