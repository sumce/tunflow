package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"
)

func doRequest(t *testing.T, handler http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func decodeBody[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("response body is not valid JSON (%v): %q", err, rec.Body.String())
	}
	return out
}

func assertJSONContentType(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	ct := rec.Header().Get("Content-Type")
	if !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
}

func TestHealth(t *testing.T) {
	fixed := time.Date(2026, 12, 17, 20, 30, 45, 0, time.FixedZone("CST", 8*60*60))
	h := New(Config{
		Version: "1.2.3-test",
		Now:     func() time.Time { return fixed },
	})

	rec := doRequest(t, h, http.MethodGet, "/api/v1/health")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %q", rec.Code, rec.Body.String())
	}
	assertJSONContentType(t, rec)

	// The contract fixes the exact field set; decode into a map to catch
	// accidental additions or renames as well as the typed values.
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode health JSON: %v", err)
	}
	wantKeys := []string{"status", "name", "version", "time"}
	if len(raw) != len(wantKeys) {
		t.Errorf("health keys = %v, want exactly %v", raw, wantKeys)
	}
	for _, key := range wantKeys {
		if _, ok := raw[key]; !ok {
			t.Errorf("health response is missing key %q: %v", key, raw)
		}
	}

	got := decodeBody[HealthResponse](t, rec)
	if got.Status != "ok" {
		t.Errorf("status = %q, want %q", got.Status, "ok")
	}
	if got.Name != "tunflow" {
		t.Errorf("name = %q, want %q", got.Name, "tunflow")
	}
	if got.Version != "1.2.3-test" {
		t.Errorf("version = %q, want %q", got.Version, "1.2.3-test")
	}
	if got.Time != "2026-12-17T12:30:45Z" {
		t.Errorf("time = %q, want UTC RFC3339 %q", got.Time, "2026-12-17T12:30:45Z")
	}
	parsed, err := time.Parse(time.RFC3339, got.Time)
	if err != nil {
		t.Fatalf("time %q is not RFC3339: %v", got.Time, err)
	}
	if _, offset := parsed.Zone(); offset != 0 {
		t.Errorf("time %q is not UTC", got.Time)
	}
}

func TestHealthDefaultVersion(t *testing.T) {
	h := New(Config{})
	rec := doRequest(t, h, http.MethodGet, "/api/v1/health")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	got := decodeBody[HealthResponse](t, rec)
	if got.Version != DefaultVersion {
		t.Errorf("version = %q, want default %q", got.Version, DefaultVersion)
	}
	if DefaultVersion != "0.1.0-dev" {
		t.Errorf("DefaultVersion = %q, want 0.1.0-dev", DefaultVersion)
	}
	parsed, err := time.Parse(time.RFC3339, got.Time)
	if err != nil {
		t.Fatalf("time %q is not RFC3339: %v", got.Time, err)
	}
	if _, offset := parsed.Zone(); offset != 0 {
		t.Errorf("time %q is not UTC", got.Time)
	}
}

func TestSystemInfo(t *testing.T) {
	h := New(Config{
		Version:       "9.9.9",
		WebUIEmbedded: true,
		WebUISource:   "embedded",
	})
	rec := doRequest(t, h, http.MethodGet, "/api/v1/system/info")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %q", rec.Code, rec.Body.String())
	}
	assertJSONContentType(t, rec)

	got := decodeBody[SystemInfoResponse](t, rec)
	if got.Name != "tunflow" {
		t.Errorf("name = %q, want tunflow", got.Name)
	}
	if got.Version != "9.9.9" {
		t.Errorf("version = %q, want 9.9.9", got.Version)
	}
	if got.GoVersion != runtime.Version() {
		t.Errorf("goVersion = %q, want %q", got.GoVersion, runtime.Version())
	}
	if got.OS != runtime.GOOS {
		t.Errorf("os = %q, want %q", got.OS, runtime.GOOS)
	}
	if got.Arch != runtime.GOARCH {
		t.Errorf("arch = %q, want %q", got.Arch, runtime.GOARCH)
	}
	if !got.WebUIEmbedded {
		t.Error("webUIEmbedded = false, want true")
	}
	if got.WebUISource != "embedded" {
		t.Errorf("webUISource = %q, want embedded", got.WebUISource)
	}
}

func TestSystemInfoDefaults(t *testing.T) {
	rec := doRequest(t, New(Config{}), http.MethodGet, "/api/v1/system/info")
	got := decodeBody[SystemInfoResponse](t, rec)
	if got.Version != DefaultVersion {
		t.Errorf("version = %q, want %q", got.Version, DefaultVersion)
	}
	if got.WebUIEmbedded {
		t.Error("webUIEmbedded = true by default, want false")
	}
	if got.WebUISource != "none" {
		t.Errorf("webUISource = %q, want none", got.WebUISource)
	}
}

func TestUnmatchedAPIPathsReturnJSON404(t *testing.T) {
	h := New(Config{Version: "test"})
	for _, target := range []string{
		"/api",
		"/api/",
		"/api/unknown",
		"/api/v1",
		"/api/v1/",
		"/api/v1/unknown",
		"/api/v1/health/extra",
		"/api/v2/health",
		"/api/v1/system",
	} {
		t.Run(target, func(t *testing.T) {
			rec := doRequest(t, h, http.MethodGet, target)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want 404; body = %q", rec.Code, rec.Body.String())
			}
			assertJSONContentType(t, rec)
			got := decodeBody[ErrorResponse](t, rec)
			if got.Error != "not_found" {
				t.Errorf("error = %q, want not_found", got.Error)
			}
			if got.Message == "" {
				t.Error("message is empty")
			}
		})
	}
}

func TestUnsupportedMethodsReturnJSON405(t *testing.T) {
	h := New(Config{Version: "test"})
	for _, tc := range []struct {
		method string
		target string
	}{
		{http.MethodPost, "/api/v1/health"},
		{http.MethodPut, "/api/v1/health"},
		{http.MethodDelete, "/api/v1/health"},
		{http.MethodPost, "/api/v1/system/info"},
		{http.MethodPatch, "/api/v1/system/info"},
	} {
		t.Run(tc.method+" "+tc.target, func(t *testing.T) {
			rec := doRequest(t, h, tc.method, tc.target)
			if rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d, want 405; body = %q", rec.Code, rec.Body.String())
			}
			assertJSONContentType(t, rec)
			if allow := rec.Header().Get("Allow"); allow != http.MethodGet {
				t.Errorf("Allow = %q, want GET", allow)
			}
			got := decodeBody[ErrorResponse](t, rec)
			if got.Error != "method_not_allowed" {
				t.Errorf("error = %q, want method_not_allowed", got.Error)
			}
		})
	}
}

func TestUnknownPathWithUnsupportedMethodIs404(t *testing.T) {
	rec := doRequest(t, New(Config{}), http.MethodDelete, "/api/v1/does-not-exist")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404; body = %q", rec.Code, rec.Body.String())
	}
	got := decodeBody[ErrorResponse](t, rec)
	if got.Error != "not_found" {
		t.Errorf("error = %q, want not_found", got.Error)
	}
}

func TestHealthAllowsQueryParameters(t *testing.T) {
	rec := doRequest(t, New(Config{}), http.MethodGet, "/api/v1/health?verbose=1")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	got := decodeBody[HealthResponse](t, rec)
	if got.Status != "ok" {
		t.Errorf("status = %q, want ok", got.Status)
	}
}

func TestIsAPIPath(t *testing.T) {
	for _, tc := range []struct {
		path string
		want bool
	}{
		{"/api", true},
		{"/api/", true},
		{"/api/v1/health", true},
		{"/api/v1/anything/deep", true},
		{"//api/v1/health", true},
		{"/foo/../api/v1/health", true},
		{"/api/../api/v1/health", true},
		{"/apifoo", false},
		{"/API/v1/health", false},
		{"/api/../health", false},
		{"/", false},
		{"/interfaces", false},
		{"", false},
	} {
		if got := IsAPIPath(tc.path); got != tc.want {
			t.Errorf("IsAPIPath(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}
