package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sumce/tunflow/internal/core"
)

// stubReleaseResolver is a ReleaseResolver whose result is fixed by the test.
type stubReleaseResolver struct {
	release  core.Release
	err      error
	requests []core.ResolveRequest
}

func (s *stubReleaseResolver) Resolve(_ context.Context, req core.ResolveRequest) (core.Release, error) {
	s.requests = append(s.requests, req)
	if s.err != nil {
		return core.Release{}, s.err
	}
	return s.release, nil
}

func sampleRelease() core.Release {
	return core.Release{
		Version:     "v1.19.35",
		OS:          "linux",
		Arch:        "amd64",
		AssetName:   "mihomo-linux-amd64-compatible-v1.19.35.gz",
		SizeBytes:   22782316,
		SHA256:      strings.Repeat("ab", 32),
		DownloadURL: "https://github.com/MetaCubeX/mihomo/releases/download/v1.19.35/mihomo-linux-amd64-compatible-v1.19.35.gz",
	}
}

func TestCoreReleaseResolveResponseContract(t *testing.T) {
	stub := &stubReleaseResolver{release: sampleRelease()}
	h := New(Config{Version: "test", Releases: stub})

	rec := doRequest(t, h, http.MethodGet, "/api/v1/core/releases/resolve?arch=amd64")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %q", rec.Code, rec.Body.String())
	}
	assertJSONContentType(t, rec)

	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("response body is not valid JSON (%v): %q", err, rec.Body.String())
	}
	wantKeys := []string{"version", "os", "arch", "assetName", "sizeBytes", "sha256"}
	if len(raw) != len(wantKeys) {
		t.Errorf("response keys = %v, want exactly %v", raw, wantKeys)
	}
	for _, key := range wantKeys {
		if _, ok := raw[key]; !ok {
			t.Errorf("response is missing key %q: %v", key, raw)
		}
	}

	got := decodeBody[CoreReleaseResponse](t, rec)
	want := CoreReleaseResponse{
		Version:   "v1.19.35",
		OS:        "linux",
		Arch:      "amd64",
		AssetName: "mihomo-linux-amd64-compatible-v1.19.35.gz",
		SizeBytes: 22782316,
		SHA256:    strings.Repeat("ab", 32),
	}
	if got != want {
		t.Errorf("response = %+v, want %+v", got, want)
	}
	if raw["sizeBytes"] != float64(22782316) {
		t.Errorf("sizeBytes = %v, want a JSON integer", raw["sizeBytes"])
	}

	// The download URL is internal only and must never reach the client.
	if strings.Contains(rec.Body.String(), "github.com") || strings.Contains(rec.Body.String(), "download") {
		t.Errorf("response leaks the download URL: %q", rec.Body.String())
	}
	if len(stub.requests) != 1 || stub.requests[0] != (core.ResolveRequest{Arch: "amd64"}) {
		t.Errorf("resolver requests = %+v, want one latest amd64 request", stub.requests)
	}
}

func TestCoreReleaseResolvePassesQueryParameters(t *testing.T) {
	cases := []struct {
		target string
		want   core.ResolveRequest
	}{
		{
			target: "/api/v1/core/releases/resolve?arch=amd64",
			want:   core.ResolveRequest{Arch: "amd64"},
		},
		{
			target: "/api/v1/core/releases/resolve?arch=arm64&version=v1.19.35",
			want:   core.ResolveRequest{Arch: "arm64", Version: "v1.19.35"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.target, func(t *testing.T) {
			stub := &stubReleaseResolver{release: sampleRelease()}
			h := New(Config{Version: "test", Releases: stub})
			rec := doRequest(t, h, http.MethodGet, tc.target)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body = %q", rec.Code, rec.Body.String())
			}
			if len(stub.requests) != 1 || stub.requests[0] != tc.want {
				t.Errorf("resolver requests = %+v, want %+v", stub.requests, tc.want)
			}
		})
	}
}

func TestCoreReleaseResolveRejectsInvalidQuery(t *testing.T) {
	targets := []string{
		"/api/v1/core/releases/resolve",
		"/api/v1/core/releases/resolve?arch=",
		"/api/v1/core/releases/resolve?arch=386",
		"/api/v1/core/releases/resolve?arch=AMD64",
		"/api/v1/core/releases/resolve?arch=arm",
		"/api/v1/core/releases/resolve?arch=amd64&arch=arm64",
		"/api/v1/core/releases/resolve?arch=amd64&version=",
		"/api/v1/core/releases/resolve?arch=amd64&version=1.19.35",
		"/api/v1/core/releases/resolve?arch=amd64&version=v1.19",
		"/api/v1/core/releases/resolve?arch=amd64&version=v1.19.35-beta.1",
		"/api/v1/core/releases/resolve?arch=amd64&version=v1.19.35%2F..%2Fevil",
		"/api/v1/core/releases/resolve?arch=amd64&version=v1.19.35&version=v1.19.36",
	}
	for _, target := range targets {
		t.Run(target, func(t *testing.T) {
			stub := &stubReleaseResolver{release: sampleRelease()}
			h := New(Config{Version: "test", Releases: stub})
			rec := doRequest(t, h, http.MethodGet, target)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body = %q", rec.Code, rec.Body.String())
			}
			assertJSONContentType(t, rec)
			got := decodeBody[ErrorResponse](t, rec)
			if got.Error != "invalid_request" {
				t.Errorf("error = %q, want invalid_request", got.Error)
			}
			if got.Message == "" {
				t.Error("message is empty")
			}
			if len(stub.requests) != 0 {
				t.Errorf("resolver was called %d times for an invalid request", len(stub.requests))
			}
		})
	}
}

func TestCoreReleaseResolveRejectsMalformedQueryString(t *testing.T) {
	cases := []struct {
		name   string
		target string
	}{
		{
			name:   "invalid percent encoding in version",
			target: "/api/v1/core/releases/resolve?arch=amd64&version=v1.19.%ZZ",
		},
		{
			name:   "unescaped semicolon in version",
			target: "/api/v1/core/releases/resolve?arch=amd64&version=v1.19.34;",
		},
		{
			name:   "valid parameters mixed with malformed parameter",
			target: "/api/v1/core/releases/resolve?arch=amd64&version=v1.19.35&bad=%ZZ",
		},
		{
			name:   "invalid percent encoding in arch",
			target: "/api/v1/core/releases/resolve?arch=%ZZ",
		},
		{
			name:   "unescaped semicolon separator",
			target: "/api/v1/core/releases/resolve?arch=amd64;version=v1.19.35",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := &stubReleaseResolver{release: sampleRelease()}
			h := New(Config{Version: "test", Releases: stub})
			rec := doRequest(t, h, http.MethodGet, tc.target)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body = %q", rec.Code, rec.Body.String())
			}
			assertJSONContentType(t, rec)
			got := decodeBody[ErrorResponse](t, rec)
			if got.Error != "invalid_request" {
				t.Errorf("error = %q, want invalid_request", got.Error)
			}
			// The raw parse error and the raw query must never reach the client.
			if got.Message != "query string is malformed" {
				t.Errorf("message = %q, want the fixed malformed-query message", got.Message)
			}
			body := rec.Body.String()
			for _, forbidden := range []string{"%ZZ", "v1.19", "invalid URL escape", "semicolon", "bad"} {
				if strings.Contains(body, forbidden) {
					t.Errorf("response body leaks raw query details (%q): %q", forbidden, body)
				}
			}
			if len(stub.requests) != 0 {
				t.Errorf("resolver was called %d times for a malformed query string", len(stub.requests))
			}
		})
	}
}

func TestCoreReleaseResolveErrorMapping(t *testing.T) {
	cases := []struct {
		name        string
		err         error
		wantStatus  int
		wantCode    string
		wantMessage string
	}{
		{
			name:        "invalid request",
			err:         fmt.Errorf("wrapped: %w", core.ErrInvalidRequest),
			wantStatus:  http.StatusBadRequest,
			wantCode:    "invalid_request",
			wantMessage: "invalid request",
		},
		{
			name:        "release not found",
			err:         fmt.Errorf("wrapped: %w", core.ErrReleaseNotFound),
			wantStatus:  http.StatusNotFound,
			wantCode:    "release_not_found",
			wantMessage: "requested release was not found",
		},
		{
			name:        "asset not found",
			err:         core.ErrAssetNotFound,
			wantStatus:  http.StatusUnprocessableEntity,
			wantCode:    "asset_not_found",
			wantMessage: "release does not provide an asset for the requested architecture",
		},
		{
			name:        "rate limited",
			err:         core.ErrRateLimited,
			wantStatus:  http.StatusTooManyRequests,
			wantCode:    "rate_limited",
			wantMessage: "release source rate limit exceeded",
		},
		{
			name:        "upstream error",
			err:         fmt.Errorf("wrapped: %w", core.ErrUpstream),
			wantStatus:  http.StatusBadGateway,
			wantCode:    "upstream_error",
			wantMessage: "release source request failed",
		},
		{
			name:        "invalid metadata",
			err:         core.ErrInvalidMetadata,
			wantStatus:  http.StatusBadGateway,
			wantCode:    "invalid_metadata",
			wantMessage: "release metadata failed integrity validation",
		},
		{
			name:        "upstream timeout",
			err:         core.ErrUpstreamTimeout,
			wantStatus:  http.StatusGatewayTimeout,
			wantCode:    "upstream_timeout",
			wantMessage: "release source request timed out",
		},
		{
			name:        "unknown error does not leak details",
			err:         errors.New("secret-internal-detail"),
			wantStatus:  http.StatusInternalServerError,
			wantCode:    "internal_error",
			wantMessage: "internal server error",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := &stubReleaseResolver{err: tc.err}
			h := New(Config{Version: "test", Releases: stub})
			rec := doRequest(t, h, http.MethodGet, "/api/v1/core/releases/resolve?arch=amd64")
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body = %q", rec.Code, tc.wantStatus, rec.Body.String())
			}
			assertJSONContentType(t, rec)
			got := decodeBody[ErrorResponse](t, rec)
			if got.Error != tc.wantCode {
				t.Errorf("error = %q, want %q", got.Error, tc.wantCode)
			}
			if got.Message != tc.wantMessage {
				t.Errorf("message = %q, want %q", got.Message, tc.wantMessage)
			}
			if strings.Contains(rec.Body.String(), "secret-internal-detail") {
				t.Errorf("response leaks internal error detail: %q", rec.Body.String())
			}
			var raw map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
				t.Fatalf("error body is not valid JSON: %v", err)
			}
			if len(raw) != 2 {
				t.Errorf("error response keys = %v, want exactly error and message", raw)
			}
		})
	}
}

func TestCoreReleaseResolveUnsupportedMethods(t *testing.T) {
	stub := &stubReleaseResolver{release: sampleRelease()}
	h := New(Config{Version: "test", Releases: stub})
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		rec := doRequest(t, h, method, "/api/v1/core/releases/resolve?arch=amd64")
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s status = %d, want 405; body = %q", method, rec.Code, rec.Body.String())
		}
		assertJSONContentType(t, rec)
		if allow := rec.Header().Get("Allow"); allow != http.MethodGet {
			t.Errorf("%s Allow = %q, want GET", method, allow)
		}
		if got := decodeBody[ErrorResponse](t, rec); got.Error != "method_not_allowed" {
			t.Errorf("%s error = %q, want method_not_allowed", method, got.Error)
		}
	}
	if len(stub.requests) != 0 {
		t.Errorf("resolver was called %d times for unsupported methods", len(stub.requests))
	}
}

func TestCoreReleaseResolveEndToEndWithGitHubResolver(t *testing.T) {
	body, err := json.Marshal(map[string]any{
		"tag_name":   "v1.19.35",
		"draft":      false,
		"prerelease": false,
		"assets": []map[string]any{
			{
				"name":                 "mihomo-linux-amd64-compatible-v1.19.35.gz",
				"size":                 22782316,
				"digest":               "sha256:" + strings.Repeat("ab", 32),
				"browser_download_url": "https://github.com/MetaCubeX/mihomo/releases/download/v1.19.35/mihomo-linux-amd64-compatible-v1.19.35.gz",
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal upstream payload: %v", err)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/MetaCubeX/mihomo/releases/latest" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	t.Cleanup(upstream.Close)

	resolver, err := core.NewResolver(core.ResolverOptions{BaseURL: upstream.URL, CacheTTL: -1})
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}
	h := New(Config{Version: "test", Releases: resolver})
	rec := doRequest(t, h, http.MethodGet, "/api/v1/core/releases/resolve?arch=amd64")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %q", rec.Code, rec.Body.String())
	}
	got := decodeBody[CoreReleaseResponse](t, rec)
	if got.Version != "v1.19.35" || got.OS != "linux" || got.Arch != "amd64" {
		t.Errorf("response = %+v, want linux/amd64 v1.19.35", got)
	}
	if got.AssetName != "mihomo-linux-amd64-compatible-v1.19.35.gz" || got.SizeBytes != 22782316 {
		t.Errorf("response asset = %q (%d bytes)", got.AssetName, got.SizeBytes)
	}
	if got.SHA256 != strings.Repeat("ab", 32) {
		t.Errorf("sha256 = %q, want lowercase 64-char digest", got.SHA256)
	}

	// An upstream 404 surfaces as the contract's release_not_found error.
	missing := doRequest(t, h, http.MethodGet, "/api/v1/core/releases/resolve?arch=amd64&version=v9.9.9")
	if missing.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404; body = %q", missing.Code, missing.Body.String())
	}
	if got := decodeBody[ErrorResponse](t, missing); got.Error != "release_not_found" {
		t.Errorf("error = %q, want release_not_found", got.Error)
	}
}
