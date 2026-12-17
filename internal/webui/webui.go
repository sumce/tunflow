// Package webui serves the TunFlow WebUI as a static single-page application.
//
// Assets can come from a directory on disk (the -web-dir flag, useful while
// developing the frontend) or from an fs.FS embedded into the binary with
// `go build -tags embedweb` (see the web package). When neither source is
// available the handler stays alive and explains how to build the WebUI
// instead of failing the controller.
package webui

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path"
	"strings"

	"github.com/sumce/tunflow/internal/api"
)

// Source identifies where WebUI assets are served from.
type Source string

const (
	// SourceNone means no WebUI assets are available.
	SourceNone Source = "none"
	// SourceDisk means assets are read from a directory on disk.
	SourceDisk Source = "disk"
	// SourceEmbedded means assets come from the binary's embedded filesystem.
	SourceEmbedded Source = "embedded"

	indexFile = "index.html"
)

// Options configures a Handler.
type Options struct {
	// Dir is an optional WebUI build directory on disk. When non-empty it takes
	// precedence over FS and must contain index.html.
	Dir string

	// FS holds embedded WebUI assets, normally web.Assets(). It may be nil.
	FS fs.FS

	// Logger receives startup diagnostics. It defaults to slog.Default().
	Logger *slog.Logger
}

// Handler serves the WebUI and its SPA fallback.
type Handler struct {
	logger *slog.Logger
	fsys   fs.FS
	source Source
	origin string // Human-readable asset origin for error messages.
}

// New validates the configured asset source and returns a handler.
//
// A non-empty Dir that is missing, not a directory, or does not contain
// index.html is a startup error: an explicitly configured WebUI should not
// silently fall back to a different build. A nil FS with no Dir yields a
// handler that explains how to build the WebUI.
func New(opts Options) (*Handler, error) {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}

	if opts.Dir != "" {
		info, err := os.Stat(opts.Dir)
		if err != nil {
			return nil, fmt.Errorf("webui: web directory %q: %w", opts.Dir, err)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("webui: web path %q is not a directory", opts.Dir)
		}
		dirFS := os.DirFS(opts.Dir)
		if err := requireIndex(dirFS, opts.Dir); err != nil {
			return nil, err
		}
		return &Handler{
			logger: logger,
			fsys:   dirFS,
			source: SourceDisk,
			origin: opts.Dir,
		}, nil
	}

	if opts.FS != nil {
		if err := requireIndex(opts.FS, "embedded assets"); err != nil {
			return nil, err
		}
		return &Handler{
			logger: logger,
			fsys:   opts.FS,
			source: SourceEmbedded,
			origin: "embedded assets",
		}, nil
	}

	logger.Warn("no WebUI assets available; GET / will show setup instructions (use -web-dir or build with -tags embedweb)")
	return &Handler{logger: logger, source: SourceNone}, nil
}

// requireIndex verifies that the asset source has a regular index.html.
func requireIndex(fsys fs.FS, origin string) error {
	info, err := fs.Stat(fsys, indexFile)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("webui: %s: missing %s", origin, indexFile)
		}
		return fmt.Errorf("webui: %s: stat %s: %w", origin, indexFile, err)
	}
	if info.IsDir() {
		return fmt.Errorf("webui: %s: %s is a directory", origin, indexFile)
	}
	return nil
}

// Source reports where the handler serves assets from.
func (h *Handler) Source() Source {
	return h.source
}

// Available reports whether any WebUI assets can be served.
func (h *Handler) Available() bool {
	return h.source != SourceNone
}

// ServeHTTP implements http.Handler.
//
// Rules, in order:
//   - API paths are never swallowed: they always 404 here (the server routes
//     /api to the API handler before the WebUI sees them).
//   - Only GET and HEAD are supported.
//   - An existing regular file is served as-is.
//   - A missing path with a file extension is a 404, never index.html, so a
//     stale or mistyped asset reference fails loudly.
//   - Every other missing path falls back to index.html for client-side
//     routing (SPA fallback).
//   - Without any assets, / and /index.html explain how to build the WebUI and
//     other paths return a plain 404.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if isAPIPath(r.URL.Path) {
		writeTextError(w, r, http.StatusNotFound, "404 page not found")
		return
	}
	if h.source == SourceNone {
		h.serveUnavailable(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeTextError(w, r, http.StatusMethodNotAllowed, http.StatusText(http.StatusMethodNotAllowed))
		return
	}

	clean := cleanURLPath(r.URL.Path)
	rel := strings.TrimPrefix(clean, "/")
	if rel == "" {
		h.serveIndex(w, r)
		return
	}

	if info, ok := h.lookup(rel); ok {
		if info.IsDir() {
			// Directories have no listing of their own; let the SPA handle the route.
			h.serveIndex(w, r)
			return
		}
		h.serveFile(w, r, rel, info)
		return
	}

	if path.Ext(clean) != "" {
		writeTextError(w, r, http.StatusNotFound, "404 page not found")
		return
	}
	h.serveIndex(w, r)
}

// lookup stats rel inside the asset filesystem, rejecting non-clean paths.
func (h *Handler) lookup(rel string) (fs.FileInfo, bool) {
	if !fs.ValidPath(rel) {
		return nil, false
	}
	info, err := fs.Stat(h.fsys, rel)
	if err != nil {
		return nil, false
	}
	return info, true
}

// serveIndex serves the SPA entry point.
func (h *Handler) serveIndex(w http.ResponseWriter, r *http.Request) {
	info, err := fs.Stat(h.fsys, indexFile)
	if err != nil {
		h.logger.Error("WebUI index.html is unavailable", "source", string(h.source), "origin", h.origin, "error", err)
		writeTextError(w, r, http.StatusInternalServerError, "WebUI index.html is unavailable")
		return
	}
	h.serveFile(w, r, indexFile, info)
}

// serveFile streams one asset, letting http.ServeContent handle ranges,
// conditional requests and HEAD.
func (h *Handler) serveFile(w http.ResponseWriter, r *http.Request, rel string, info fs.FileInfo) {
	f, err := h.fsys.Open(rel)
	if err != nil {
		writeTextError(w, r, http.StatusNotFound, "404 page not found")
		return
	}
	defer func() {
		_ = f.Close()
	}()

	if rel == indexFile {
		// index.html names the hashed assets of this build, so browsers must
		// revalidate it instead of caching an old shell across upgrades.
		w.Header().Set("Cache-Control", "no-cache")
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if ct := contentType(rel); ct != "" {
		w.Header().Set("Content-Type", ct)
	}

	var content io.ReadSeeker
	if seeker, ok := f.(io.ReadSeeker); ok {
		content = seeker
	} else {
		data, err := io.ReadAll(f)
		if err != nil {
			h.logger.Error("failed to read WebUI asset", "path", rel, "error", err)
			writeTextError(w, r, http.StatusInternalServerError, "failed to read WebUI asset")
			return
		}
		content = bytes.NewReader(data)
	}
	http.ServeContent(w, r, path.Base(rel), info.ModTime(), content)
}

// serveUnavailable handles requests when no WebUI assets were configured.
func (h *Handler) serveUnavailable(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeTextError(w, r, http.StatusMethodNotAllowed, http.StatusText(http.StatusMethodNotAllowed))
		return
	}

	clean := cleanURLPath(r.URL.Path)
	if clean != "/" && clean != "/"+indexFile {
		// There is no SPA to fall back to, so report the missing route or
		// asset instead of pretending index.html exists.
		writeTextError(w, r, http.StatusNotFound, "WebUI is not available; open / for setup instructions.")
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, unavailablePage)
	}
}

// writeTextError writes a small plain-text error without a body for HEAD
// requests, so handlers behave correctly even when they are invoked directly
// (for example from httptest) rather than through net/http's HEAD handling.
func writeTextError(w http.ResponseWriter, r *http.Request, status int, message string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, message+"\n")
	}
}

// cleanURLPath returns a rooted, cleaned URL path without touching the raw
// request URL. Cleaning before the filesystem lookup removes any ".." segments;
// fs.ValidPath plus os.DirFS reject the rest.
func cleanURLPath(urlPath string) string {
	if urlPath == "" {
		return "/"
	}
	return path.Clean("/" + urlPath)
}

// isAPIPath mirrors api.IsAPIPath. The WebUI is not allowed to answer API
// requests even when it is used without the server's router.
func isAPIPath(p string) bool {
	return api.IsAPIPath(p)
}

// contentTypes pins the MIME types of common WebUI assets so responses do not
// depend on the host's MIME database (notably on minimal OpenWrt systems and
// on Windows during development).
var contentTypes = map[string]string{
	".html":        "text/html; charset=utf-8",
	".htm":         "text/html; charset=utf-8",
	".css":         "text/css; charset=utf-8",
	".js":          "text/javascript; charset=utf-8",
	".mjs":         "text/javascript; charset=utf-8",
	".json":        "application/json; charset=utf-8",
	".map":         "application/json; charset=utf-8",
	".webmanifest": "application/manifest+json",
	".svg":         "image/svg+xml",
	".ico":         "image/x-icon",
	".png":         "image/png",
	".jpg":         "image/jpeg",
	".jpeg":        "image/jpeg",
	".gif":         "image/gif",
	".webp":        "image/webp",
	".woff":        "font/woff",
	".woff2":       "font/woff2",
	".ttf":         "font/ttf",
	".otf":         "font/otf",
	".wasm":        "application/wasm",
	".txt":         "text/plain; charset=utf-8",
	".xml":         "application/xml; charset=utf-8",
}

// contentType returns the MIME type for rel, or "" to let http.ServeContent
// detect it from the file name or content.
func contentType(rel string) string {
	ext := strings.ToLower(path.Ext(rel))
	if ct, ok := contentTypes[ext]; ok {
		return ct
	}
	return mime.TypeByExtension(ext)
}

// unavailablePage is shown at / when the binary has no WebUI assets. It is
// intentionally self-contained (no external resources) so it works offline.
const unavailablePage = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>TunFlow — WebUI 尚未构建 / WebUI not built</title>
<style>
:root { color-scheme: dark; }
body { margin: 0; min-height: 100vh; display: grid; place-items: center; background: #0b1120; color: #e2e8f0; font-family: ui-sans-serif, system-ui, -apple-system, "Segoe UI", sans-serif; }
main { max-width: 44rem; padding: 2.5rem; }
h1 { margin: 0 0 0.75rem; font-size: 1.55rem; letter-spacing: -0.01em; }
p { line-height: 1.7; color: #cbd5e1; }
pre { margin: 0.5rem 0 1.5rem; padding: 1rem; overflow-x: auto; border: 1px solid #1e293b; border-radius: 0.75rem; background: #111c33; color: #a5f3fc; font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; }
a { color: #22d3ee; }
</style>
</head>
<body>
<main>
<h1>TunFlow WebUI 尚未构建 / WebUI not built</h1>
<p>Controller 正在运行，但没有可用的 WebUI 静态资源。The controller is running, but no WebUI assets are available.</p>
<p>开发时可由 Controller 直接提供磁盘上的构建产物（serve a local build）：</p>
<pre>cd web
npm ci
npm run build
./tunflow -web-dir ./web/dist</pre>
<p>发布时可将 WebUI 嵌入二进制（embed the WebUI into the binary）：</p>
<pre>cd web &amp;&amp; npm ci &amp;&amp; npm run build
go build -tags embedweb -o bin/tunflow ./cmd/tunflow</pre>
<p>API 仍然可用：<a href="/api/v1/health">/api/v1/health</a></p>
</main>
</body>
</html>
`
