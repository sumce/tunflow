package webui

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

const (
	indexMarker    = "<!doctype html><html><body>tunflow-spa-index</body></html>"
	embeddedMarker = "<!doctype html><html><body>embedded-spa-index</body></html>"
	diskMarker     = "<!doctype html><html><body>disk-spa-index</body></html>"
)

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func testFS() fstest.MapFS {
	return fstest.MapFS{
		"index.html":       &fstest.MapFile{Data: []byte(indexMarker)},
		"assets/app.js":    &fstest.MapFile{Data: []byte("console.log('tunflow');")},
		"assets/style.css": &fstest.MapFile{Data: []byte("body{color:#0f172a}")},
		"favicon.ico":      &fstest.MapFile{Data: []byte{0, 0, 1, 0}},
	}
}

// writeFiles creates a directory tree from slash-separated relative paths.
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

func request(t *testing.T, h http.Handler, method, target string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func mustNew(t *testing.T, opts Options) *Handler {
	t.Helper()
	if opts.Logger == nil {
		opts.Logger = quietLogger()
	}
	h, err := New(opts)
	if err != nil {
		t.Fatalf("New(%+v): %v", opts, err)
	}
	return h
}

func TestEmbeddedAssetsAndSPAFallback(t *testing.T) {
	h := mustNew(t, Options{FS: testFS()})
	if h.Source() != SourceEmbedded {
		t.Errorf("Source() = %q, want %q", h.Source(), SourceEmbedded)
	}
	if !h.Available() {
		t.Error("Available() = false, want true")
	}

	tests := []struct {
		name        string
		method      string
		target      string
		wantStatus  int
		wantType    string
		wantBody    string
		rejectBody  string
		wantNoCache bool
	}{
		{
			name:        "root serves index",
			method:      http.MethodGet,
			target:      "/",
			wantStatus:  http.StatusOK,
			wantType:    "text/html; charset=utf-8",
			wantBody:    indexMarker,
			wantNoCache: true,
		},
		{
			name:        "explicit index.html",
			method:      http.MethodGet,
			target:      "/index.html",
			wantStatus:  http.StatusOK,
			wantType:    "text/html; charset=utf-8",
			wantBody:    indexMarker,
			wantNoCache: true,
		},
		{
			name:       "javascript asset",
			method:     http.MethodGet,
			target:     "/assets/app.js",
			wantStatus: http.StatusOK,
			wantType:   "text/javascript; charset=utf-8",
			wantBody:   "console.log('tunflow');",
		},
		{
			name:       "css asset with cache-busting query",
			method:     http.MethodGet,
			target:     "/assets/style.css?v=2",
			wantStatus: http.StatusOK,
			wantType:   "text/css; charset=utf-8",
			wantBody:   "body{color:#0f172a}",
		},
		{
			name:       "icon asset",
			method:     http.MethodGet,
			target:     "/favicon.ico",
			wantStatus: http.StatusOK,
			wantType:   "image/x-icon",
		},
		{
			name:       "SPA route falls back to index",
			method:     http.MethodGet,
			target:     "/interfaces",
			wantStatus: http.StatusOK,
			wantType:   "text/html; charset=utf-8",
			wantBody:   indexMarker,
		},
		{
			name:       "nested SPA route falls back to index",
			method:     http.MethodGet,
			target:     "/interfaces/tunflow0/diagnostics",
			wantStatus: http.StatusOK,
			wantType:   "text/html; charset=utf-8",
			wantBody:   indexMarker,
		},
		{
			name:       "SPA route with trailing slash",
			method:     http.MethodGet,
			target:     "/settings/",
			wantStatus: http.StatusOK,
			wantType:   "text/html; charset=utf-8",
			wantBody:   indexMarker,
		},
		{
			name:       "missing javascript asset is 404",
			method:     http.MethodGet,
			target:     "/assets/missing.js",
			wantStatus: http.StatusNotFound,
			rejectBody: indexMarker,
		},
		{
			name:       "missing css asset is 404",
			method:     http.MethodGet,
			target:     "/assets/app.css",
			wantStatus: http.StatusNotFound,
			rejectBody: indexMarker,
		},
		{
			name:       "missing root asset is 404",
			method:     http.MethodGet,
			target:     "/robots.txt",
			wantStatus: http.StatusNotFound,
			rejectBody: indexMarker,
		},
		{
			name:       "missing asset in SPA-like directory is 404",
			method:     http.MethodGet,
			target:     "/interfaces/app.js",
			wantStatus: http.StatusNotFound,
			rejectBody: indexMarker,
		},
		{
			name:       "api root is not swallowed",
			method:     http.MethodGet,
			target:     "/api",
			wantStatus: http.StatusNotFound,
			rejectBody: indexMarker,
		},
		{
			name:       "api route is not swallowed",
			method:     http.MethodGet,
			target:     "/api/v1/health",
			wantStatus: http.StatusNotFound,
			rejectBody: indexMarker,
		},
		{
			name:       "api asset-like path is not swallowed",
			method:     http.MethodGet,
			target:     "/api/v1/health.json",
			wantStatus: http.StatusNotFound,
			rejectBody: indexMarker,
		},
		{
			name:       "encoded slash api path is not swallowed",
			method:     http.MethodGet,
			target:     "/%2Fapi/v1/health",
			wantStatus: http.StatusNotFound,
			rejectBody: indexMarker,
		},
		{
			name:       "post to root is 405",
			method:     http.MethodPost,
			target:     "/",
			wantStatus: http.StatusMethodNotAllowed,
		},
		{
			name:       "delete to asset is 405",
			method:     http.MethodDelete,
			target:     "/assets/app.js",
			wantStatus: http.StatusMethodNotAllowed,
		},
		{
			name:       "head on root has no body",
			method:     http.MethodHead,
			target:     "/",
			wantStatus: http.StatusOK,
			wantType:   "text/html; charset=utf-8",
		},
		{
			name:       "head on SPA route has no body",
			method:     http.MethodHead,
			target:     "/diagnostics",
			wantStatus: http.StatusOK,
			wantType:   "text/html; charset=utf-8",
		},
		{
			name:       "head on missing asset is 404",
			method:     http.MethodHead,
			target:     "/assets/missing.js",
			wantStatus: http.StatusNotFound,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := request(t, h, tc.method, tc.target, nil)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body = %q", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if tc.method == http.MethodHead {
				if rec.Body.Len() != 0 {
					t.Errorf("HEAD response body = %q, want empty", rec.Body.String())
				}
			}
			if tc.wantType != "" {
				if got := rec.Header().Get("Content-Type"); got != tc.wantType {
					t.Errorf("Content-Type = %q, want %q", got, tc.wantType)
				}
			}
			if tc.wantBody != "" && !strings.Contains(rec.Body.String(), tc.wantBody) {
				t.Errorf("body = %q, want it to contain %q", rec.Body.String(), tc.wantBody)
			}
			if tc.rejectBody != "" && strings.Contains(rec.Body.String(), tc.rejectBody) {
				t.Errorf("body = %q, must not contain %q", rec.Body.String(), tc.rejectBody)
			}
			if tc.wantNoCache {
				if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
					t.Errorf("Cache-Control = %q, want no-cache", got)
				}
			}
			if tc.wantStatus == http.StatusMethodNotAllowed {
				if got := rec.Header().Get("Allow"); got != "GET, HEAD" {
					t.Errorf("Allow = %q, want %q", got, "GET, HEAD")
				}
			}
			if got := rec.Header().Get("X-Content-Type-Options"); got != "" && got != "nosniff" {
				t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
			}
		})
	}
}

func TestRangeRequestOnAsset(t *testing.T) {
	h := mustNew(t, Options{FS: testFS()})
	rec := request(t, h, http.MethodGet, "/assets/app.js", map[string]string{"Range": "bytes=0-6"})
	if rec.Code != http.StatusPartialContent {
		t.Fatalf("status = %d, want 206; body = %q", rec.Code, rec.Body.String())
	}
	if got := rec.Body.String(); got != "console" {
		t.Errorf("range body = %q, want %q", got, "console")
	}
}

func TestUnavailableWebUI(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))
	h := mustNew(t, Options{Logger: logger})

	if h.Source() != SourceNone {
		t.Errorf("Source() = %q, want %q", h.Source(), SourceNone)
	}
	if h.Available() {
		t.Error("Available() = true, want false")
	}
	if !strings.Contains(logBuf.String(), "no WebUI assets available") {
		t.Errorf("startup log = %q, want a warning about missing WebUI assets", logBuf.String())
	}

	root := request(t, h, http.MethodGet, "/", nil)
	if root.Code != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", root.Code)
	}
	if ct := root.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Errorf("GET / Content-Type = %q, want text/html", ct)
	}
	body := root.Body.String()
	for _, want := range []string{"WebUI", "-web-dir", "-tags embedweb", "npm run build", "/api/v1/health"} {
		if !strings.Contains(body, want) {
			t.Errorf("GET / body does not mention %q: %q", want, body)
		}
	}

	if rec := request(t, h, http.MethodGet, "/index.html", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "-web-dir") {
		t.Errorf("GET /index.html = %d, body = %q; want the setup page", rec.Code, rec.Body.String())
	}
	if rec := request(t, h, http.MethodHead, "/", nil); rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Errorf("HEAD / = %d body %q; want 200 with empty body", rec.Code, rec.Body.String())
	}

	for _, target := range []string{"/interfaces", "/assets/app.js", "/favicon.ico"} {
		rec := request(t, h, http.MethodGet, target, nil)
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s status = %d, want 404", target, rec.Code)
		}
		if strings.Contains(rec.Body.String(), "npm run build") {
			t.Errorf("GET %s served the setup page; want a plain 404", target)
		}
		if !strings.Contains(rec.Body.String(), "WebUI is not available") {
			t.Errorf("GET %s body = %q, want a clear not-available hint", target, rec.Body.String())
		}
	}

	// API paths are never swallowed, with or without assets.
	for _, target := range []string{"/api", "/api/v1/health"} {
		if rec := request(t, h, http.MethodGet, target, nil); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s with no WebUI: status = %d, want 404", target, rec.Code)
		}
	}

	post := request(t, h, http.MethodPost, "/", nil)
	if post.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST / = %d, want 405", post.Code)
	}
	if allow := post.Header().Get("Allow"); allow != "GET, HEAD" {
		t.Errorf("Allow = %q, want GET, HEAD", allow)
	}
}

func TestDiskAssetsTakePrecedenceOverEmbedded(t *testing.T) {
	diskDir := t.TempDir()
	writeFiles(t, diskDir, map[string]string{
		"index.html":       diskMarker,
		"assets/app.js":    "console.log('disk');",
		"assets/style.css": "body{background:#000}",
	})
	embedded := fstest.MapFS{
		"index.html":        &fstest.MapFile{Data: []byte(embeddedMarker)},
		"assets/app.js":     &fstest.MapFile{Data: []byte("console.log('embedded');")},
		"embedded-only.txt": &fstest.MapFile{Data: []byte("embedded only")},
	}

	disk := mustNew(t, Options{Dir: diskDir, FS: embedded})
	if disk.Source() != SourceDisk {
		t.Errorf("Source() = %q, want %q", disk.Source(), SourceDisk)
	}
	if !disk.Available() {
		t.Error("Available() = false, want true")
	}

	root := request(t, disk, http.MethodGet, "/", nil)
	if root.Code != http.StatusOK || !strings.Contains(root.Body.String(), diskMarker) {
		t.Errorf("GET / = %d body %q; want disk index", root.Code, root.Body.String())
	}
	if strings.Contains(root.Body.String(), embeddedMarker) {
		t.Error("GET / served embedded index even though -web-dir is set")
	}
	js := request(t, disk, http.MethodGet, "/assets/app.js", nil)
	if js.Code != http.StatusOK || js.Body.String() != "console.log('disk');" {
		t.Errorf("GET /assets/app.js = %d body %q; want disk asset", js.Code, js.Body.String())
	}
	// Files that only exist in the embedded FS must not leak through while the
	// disk directory is active.
	if rec := request(t, disk, http.MethodGet, "/embedded-only.txt", nil); rec.Code != http.StatusNotFound {
		t.Errorf("GET /embedded-only.txt = %d, want 404 while disk dir is active", rec.Code)
	}
	route := request(t, disk, http.MethodGet, "/topology", nil)
	if route.Code != http.StatusOK || !strings.Contains(route.Body.String(), diskMarker) {
		t.Errorf("GET /topology = %d body %q; want disk SPA fallback", route.Code, route.Body.String())
	}
	if rec := request(t, disk, http.MethodGet, "/missing.js", nil); rec.Code != http.StatusNotFound {
		t.Errorf("GET /missing.js = %d, want 404", rec.Code)
	}

	// Without Dir the embedded build is used, so a disk-only file disappears.
	emb := mustNew(t, Options{FS: embedded})
	if emb.Source() != SourceEmbedded {
		t.Errorf("Source() = %q, want %q", emb.Source(), SourceEmbedded)
	}
	if rec := request(t, emb, http.MethodGet, "/", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), embeddedMarker) {
		t.Errorf("GET / with embedded FS = %d body %q; want embedded index", rec.Code, rec.Body.String())
	}
	if rec := request(t, emb, http.MethodGet, "/assets/style.css", nil); rec.Code != http.StatusNotFound {
		t.Errorf("GET /assets/style.css with embedded FS = %d, want 404", rec.Code)
	}
}

func TestNewValidatesAssetSources(t *testing.T) {
	t.Run("missing disk directory", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "does-not-exist")
		h, err := New(Options{Dir: missing, Logger: quietLogger()})
		if err == nil {
			_ = h
			t.Fatal("New() succeeded with a missing web directory")
		}
		if !strings.Contains(err.Error(), "web directory") {
			t.Errorf("error = %q, want it to mention the web directory", err)
		}
	})

	t.Run("disk path is a file", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "index.html")
		if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		h, err := New(Options{Dir: file, Logger: quietLogger()})
		if err == nil {
			_ = h
			t.Fatal("New() succeeded with a file as web directory")
		}
		if !strings.Contains(err.Error(), "not a directory") {
			t.Errorf("error = %q, want it to mention not a directory", err)
		}
	})

	t.Run("disk directory without index", func(t *testing.T) {
		dir := t.TempDir()
		writeFiles(t, dir, map[string]string{"assets/app.js": "x"})
		h, err := New(Options{Dir: dir, Logger: quietLogger()})
		if err == nil {
			_ = h
			t.Fatal("New() succeeded without index.html")
		}
		if !strings.Contains(err.Error(), "index.html") {
			t.Errorf("error = %q, want it to mention index.html", err)
		}
	})

	t.Run("embedded filesystem without index", func(t *testing.T) {
		fsys := fstest.MapFS{"assets/app.js": &fstest.MapFile{Data: []byte("x")}}
		h, err := New(Options{FS: fsys, Logger: quietLogger()})
		if err == nil {
			_ = h
			t.Fatal("New() succeeded without an embedded index.html")
		}
		if !strings.Contains(err.Error(), "index.html") {
			t.Errorf("error = %q, want it to mention index.html", err)
		}
	})

	t.Run("index is a directory", func(t *testing.T) {
		fsys := fstest.MapFS{"index.html/placeholder": &fstest.MapFile{Data: []byte("x")}}
		h, err := New(Options{FS: fsys, Logger: quietLogger()})
		if err == nil {
			_ = h
			t.Fatal("New() succeeded with index.html as a directory")
		}
		if !strings.Contains(err.Error(), "directory") {
			t.Errorf("error = %q, want it to mention a directory", err)
		}
	})
}

func TestDiskAssetsDoNotEscapeWebRoot(t *testing.T) {
	root := t.TempDir()
	webDir := filepath.Join(root, "dist")
	writeFiles(t, webDir, map[string]string{
		"index.html":    diskMarker,
		"assets/app.js": "console.log('disk');",
	})
	if err := os.WriteFile(filepath.Join(root, "secret.txt"), []byte("top-secret"), 0o644); err != nil {
		t.Fatal(err)
	}

	h := mustNew(t, Options{Dir: webDir})
	for _, target := range []string{
		"/../secret.txt",
		"/..%2Fsecret.txt",
		"/assets/../../secret.txt",
		"/%2e%2e/secret.txt",
		"/..%5Csecret.txt",
	} {
		t.Run(target, func(t *testing.T) {
			rec := request(t, h, http.MethodGet, target, nil)
			if rec.Code != http.StatusNotFound {
				t.Errorf("status = %d, want 404; body = %q", rec.Code, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), "top-secret") {
				t.Fatalf("response leaked a file outside the WebUI root: %q", rec.Body.String())
			}
		})
	}

	// Cleaning stays inside the root and still serves legitimate files.
	if rec := request(t, h, http.MethodGet, "/assets/../index.html", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), diskMarker) {
		t.Errorf("GET /assets/../index.html = %d body %q; want the index page", rec.Code, rec.Body.String())
	}
}

func TestContentTypes(t *testing.T) {
	fsys := fstest.MapFS{
		"index.html":        &fstest.MapFile{Data: []byte(indexMarker)},
		"assets/app.mjs":    &fstest.MapFile{Data: []byte("export {}")},
		"assets/app.wasm":   &fstest.MapFile{Data: []byte{0x00, 0x61, 0x73, 0x6d}},
		"assets/font.woff2": &fstest.MapFile{Data: []byte("font")},
		"assets/logo.svg":   &fstest.MapFile{Data: []byte("<svg></svg>")},
		"assets/data.json":  &fstest.MapFile{Data: []byte("{}")},
		"assets/vendor.bin": &fstest.MapFile{Data: []byte{0x01, 0x02, 0x03}},
	}
	h := mustNew(t, Options{FS: fsys})

	for target, want := range map[string]string{
		"/assets/app.mjs":    "text/javascript; charset=utf-8",
		"/assets/app.wasm":   "application/wasm",
		"/assets/font.woff2": "font/woff2",
		"/assets/logo.svg":   "image/svg+xml",
		"/assets/data.json":  "application/json; charset=utf-8",
	} {
		rec := request(t, h, http.MethodGet, target, nil)
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", target, rec.Code)
			continue
		}
		if got := rec.Header().Get("Content-Type"); got != want {
			t.Errorf("GET %s Content-Type = %q, want %q", target, got, want)
		}
	}
	// Unknown extensions fall back to content sniffing by http.ServeContent.
	bin := request(t, h, http.MethodGet, "/assets/vendor.bin", nil)
	if bin.Code != http.StatusOK {
		t.Errorf("GET /assets/vendor.bin = %d, want 200", bin.Code)
	}
	if got := bin.Header().Get("Content-Type"); got == "" {
		t.Error("GET /assets/vendor.bin has no Content-Type")
	}
}

// Ensure Handler satisfies http.Handler.
var _ http.Handler = (*Handler)(nil)
