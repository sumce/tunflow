package server

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/sumce/tunflow/internal/api"
)

const (
	indexMarker = "<!doctype html><html><body>tunflow-server-spa-index</body></html>"
)

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func testFS() fstest.MapFS {
	return fstest.MapFS{
		"index.html":       &fstest.MapFile{Data: []byte(indexMarker)},
		"assets/app.js":    &fstest.MapFile{Data: []byte("console.log('embedded');")},
		"assets/style.css": &fstest.MapFile{Data: []byte("body{margin:0}")},
	}
}

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		full := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir for %q: %v", name, err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("write %q: %v", name, err)
		}
	}
}

func newTestServer(t *testing.T, opts Options) *Server {
	t.Helper()
	if opts.Logger == nil {
		opts.Logger = quietLogger()
	}
	s, err := New(opts)
	if err != nil {
		t.Fatalf("New(%+v): %v", opts, err)
	}
	return s
}

func doRequest(t *testing.T, h http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decodeJSON[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("response body is not valid JSON (%v): %q", err, rec.Body.String())
	}
	return out
}

func assertJSON(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
}

func TestHealthAndSystemInfoThroughServer(t *testing.T) {
	s := newTestServer(t, Options{
		Version:       "1.2.3",
		WebFS:         testFS(),
		WebUIEmbedded: true,
	})
	if s.WebUISource() != "embedded" {
		t.Errorf("WebUISource() = %q, want embedded", s.WebUISource())
	}

	health := doRequest(t, s.Handler(), http.MethodGet, "/api/v1/health")
	if health.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/health = %d, want 200; body = %q", health.Code, health.Body.String())
	}
	assertJSON(t, health)
	if cc := health.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	if rid := health.Header().Get("X-Request-Id"); rid == "" {
		t.Error("X-Request-Id response header is empty")
	}
	body := decodeJSON[api.HealthResponse](t, health)
	if body.Status != "ok" || body.Name != "tunflow" || body.Version != "1.2.3" {
		t.Errorf("health = %+v, want status ok, name tunflow, version 1.2.3", body)
	}
	if !strings.HasSuffix(body.Time, "Z") {
		t.Errorf("health time = %q, want UTC RFC3339 ending in Z", body.Time)
	}

	info := doRequest(t, s.Handler(), http.MethodGet, "/api/v1/system/info")
	if info.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/system/info = %d, want 200; body = %q", info.Code, info.Body.String())
	}
	assertJSON(t, info)
	sys := decodeJSON[api.SystemInfoResponse](t, info)
	if sys.Name != "tunflow" || sys.Version != "1.2.3" {
		t.Errorf("system info name/version = %q/%q, want tunflow/1.2.3", sys.Name, sys.Version)
	}
	if !sys.WebUIEmbedded {
		t.Error("webUIEmbedded = false, want true")
	}
	if sys.WebUISource != "embedded" {
		t.Errorf("webUISource = %q, want embedded", sys.WebUISource)
	}
	if sys.GoVersion == "" || sys.OS == "" || sys.Arch == "" {
		t.Errorf("system info is missing runtime fields: %+v", sys)
	}
}

func TestAPIPathsAreNeverSwallowedByWebUI(t *testing.T) {
	// The WebUI has an index.html and a catch-all SPA fallback; the API must
	// still win for every /api path, including unknown ones and asset-looking
	// paths that would otherwise fall back to index.html.
	s := newTestServer(t, Options{Version: "test", WebFS: testFS()})

	for _, target := range []string{
		"/api",
		"/api/",
		"/api/unknown",
		"/api/v1/unknown",
		"/api/v1/health/extra",
		"/api/v2/health",
		"/api/assets/app.js",
		"/api/v1/missing.js",
		// Raw paths that chi cannot route into the API subrouter must still be
		// answered with JSON 404 instead of dropping into the SPA fallback.
		"/api%2Fv1%2Fhealth",
		"/%2Fapi%2Fv1%2Fhealth",
		"/api/../api/v1/health",
		"/foo/../api/v1/health",
	} {
		t.Run("404 "+target, func(t *testing.T) {
			rec := doRequest(t, s.Handler(), http.MethodGet, target)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want 404; body = %q", rec.Code, rec.Body.String())
			}
			assertJSON(t, rec)
			if strings.Contains(rec.Body.String(), indexMarker) {
				t.Fatalf("body contains the WebUI index; /api path was swallowed: %q", rec.Body.String())
			}
			got := decodeJSON[api.ErrorResponse](t, rec)
			if got.Error != "not_found" {
				t.Errorf("error = %q, want not_found", got.Error)
			}
		})
	}

	post := doRequest(t, s.Handler(), http.MethodPost, "/api/v1/health")
	if post.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /api/v1/health = %d, want 405; body = %q", post.Code, post.Body.String())
	}
	assertJSON(t, post)
	if allow := post.Header().Get("Allow"); allow != http.MethodGet {
		t.Errorf("Allow = %q, want GET", allow)
	}
	if got := decodeJSON[api.ErrorResponse](t, post); got.Error != "method_not_allowed" {
		t.Errorf("error = %q, want method_not_allowed", got.Error)
	}
}

func TestWebUIStaticAndSPAFallbackThroughServer(t *testing.T) {
	webDir := t.TempDir()
	writeFiles(t, webDir, map[string]string{
		"index.html":       "<!doctype html><html><body>disk-index</body></html>",
		"assets/app.js":    "console.log('disk');",
		"assets/style.css": "body{margin:0}",
	})

	s := newTestServer(t, Options{
		Version: "test",
		WebDir:  webDir,
		WebFS:   testFS(), // Must be ignored while WebDir is set.
	})
	if s.WebUISource() != "disk" {
		t.Errorf("WebUISource() = %q, want disk", s.WebUISource())
	}

	root := doRequest(t, s.Handler(), http.MethodGet, "/")
	if root.Code != http.StatusOK || !strings.Contains(root.Body.String(), "disk-index") {
		t.Errorf("GET / = %d body %q; want disk index", root.Code, root.Body.String())
	}
	if ct := root.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Errorf("GET / Content-Type = %q, want text/html", ct)
	}

	js := doRequest(t, s.Handler(), http.MethodGet, "/assets/app.js")
	if js.Code != http.StatusOK || js.Body.String() != "console.log('disk');" {
		t.Errorf("GET /assets/app.js = %d body %q; want disk asset", js.Code, js.Body.String())
	}
	if ct := js.Header().Get("Content-Type"); ct != "text/javascript; charset=utf-8" {
		t.Errorf("GET /assets/app.js Content-Type = %q", ct)
	}

	for _, route := range []string{"/interfaces", "/topology", "/interfaces/tunflow0"} {
		rec := doRequest(t, s.Handler(), http.MethodGet, route)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "disk-index") {
			t.Errorf("GET %s = %d body %q; want SPA fallback to index", route, rec.Code, rec.Body.String())
		}
	}

	for _, missing := range []string{"/assets/missing.js", "/missing.css", "/favicon.ico"} {
		rec := doRequest(t, s.Handler(), http.MethodGet, missing)
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", missing, rec.Code)
		}
		if strings.Contains(rec.Body.String(), "disk-index") {
			t.Errorf("GET %s fell back to index.html; missing assets must 404", missing)
		}
	}

	// System info reflects the disk source and that the binary has no embedded UI.
	info := doRequest(t, s.Handler(), http.MethodGet, "/api/v1/system/info")
	sys := decodeJSON[api.SystemInfoResponse](t, info)
	if sys.WebUISource != "disk" {
		t.Errorf("webUISource = %q, want disk", sys.WebUISource)
	}
	if sys.WebUIEmbedded {
		t.Error("webUIEmbedded = true, want false for a disk-only build")
	}

	// The API keeps working next to the WebUI.
	health := doRequest(t, s.Handler(), http.MethodGet, "/api/v1/health")
	if health.Code != http.StatusOK {
		t.Errorf("GET /api/v1/health = %d, want 200", health.Code)
	}
}

func TestServerWithoutWebUI(t *testing.T) {
	s := newTestServer(t, Options{Version: "test"})
	if s.WebUISource() != "none" {
		t.Errorf("WebUISource() = %q, want none", s.WebUISource())
	}

	root := doRequest(t, s.Handler(), http.MethodGet, "/")
	if root.Code != http.StatusOK {
		t.Fatalf("GET / = %d, want 200; body = %q", root.Code, root.Body.String())
	}
	if ct := root.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Errorf("GET / Content-Type = %q, want text/html", ct)
	}
	for _, want := range []string{"WebUI", "-web-dir", "-tags embedweb", "npm run build"} {
		if !strings.Contains(root.Body.String(), want) {
			t.Errorf("GET / setup page does not mention %q", want)
		}
	}

	// API still works without a WebUI.
	health := doRequest(t, s.Handler(), http.MethodGet, "/api/v1/health")
	if health.Code != http.StatusOK {
		t.Errorf("GET /api/v1/health = %d, want 200", health.Code)
	}
	info := decodeJSON[api.SystemInfoResponse](t, doRequest(t, s.Handler(), http.MethodGet, "/api/v1/system/info"))
	if info.WebUISource != "none" || info.WebUIEmbedded {
		t.Errorf("system info webUI = (%q, %v), want (none, false)", info.WebUISource, info.WebUIEmbedded)
	}

	// Non-root routes have no SPA to fall back to.
	route := doRequest(t, s.Handler(), http.MethodGet, "/interfaces")
	if route.Code != http.StatusNotFound {
		t.Errorf("GET /interfaces without WebUI = %d, want 404", route.Code)
	}
	if !strings.Contains(route.Body.String(), "WebUI is not available") {
		t.Errorf("GET /interfaces body = %q, want a clear hint", route.Body.String())
	}

	post := doRequest(t, s.Handler(), http.MethodPost, "/")
	if post.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST / without WebUI = %d, want 405", post.Code)
	}
	if allow := post.Header().Get("Allow"); allow != "GET, HEAD" {
		t.Errorf("Allow = %q, want GET, HEAD", allow)
	}
}

func TestNewPropagatesWebUIErrors(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing-web-dir")
	if _, err := New(Options{WebDir: missing, Logger: quietLogger()}); err == nil {
		t.Fatal("New() succeeded with a missing -web-dir")
	} else if !strings.Contains(err.Error(), "server:") || !strings.Contains(err.Error(), "web directory") {
		t.Errorf("error = %q, want a wrapped web directory error", err)
	}

	empty := t.TempDir()
	if _, err := New(Options{WebDir: empty, Logger: quietLogger()}); err == nil {
		t.Fatal("New() succeeded with a web directory that has no index.html")
	} else if !strings.Contains(err.Error(), "index.html") {
		t.Errorf("error = %q, want it to mention index.html", err)
	}
}

func TestRequestLogging(t *testing.T) {
	var logBuf strings.Builder
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	s := newTestServer(t, Options{Version: "test", Logger: logger, WebFS: testFS()})

	doRequest(t, s.Handler(), http.MethodGet, "/api/v1/health")
	doRequest(t, s.Handler(), http.MethodGet, "/api/v1/missing")
	doRequest(t, s.Handler(), http.MethodGet, "/interfaces")

	lines := strings.Split(strings.TrimSpace(logBuf.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("log lines = %d, want 3: %s", len(lines), logBuf.String())
	}
	var entries []map[string]any
	for _, line := range lines {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("log line is not JSON (%v): %q", err, line)
		}
		entries = append(entries, entry)
	}
	if entries[0]["path"] != "/api/v1/health" || entries[0]["status"] != float64(200) {
		t.Errorf("first log entry = %v, want GET /api/v1/health 200", entries[0])
	}
	if entries[1]["path"] != "/api/v1/missing" || entries[1]["status"] != float64(404) {
		t.Errorf("second log entry = %v, want GET /api/v1/missing 404", entries[1])
	}
	if entries[2]["path"] != "/interfaces" || entries[2]["status"] != float64(200) {
		t.Errorf("third log entry = %v, want GET /interfaces 200", entries[2])
	}
	for i, entry := range entries {
		if entry["request_id"] == "" || entry["request_id"] == nil {
			t.Errorf("log entry %d has no request_id: %v", i, entry)
		}
		if entry["method"] != "GET" {
			t.Errorf("log entry %d method = %v, want GET", i, entry["method"])
		}
	}
}
