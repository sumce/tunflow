// Package server composes the TunFlow HTTP surface.
//
// It wires the request-scoped middleware, the versioned API mounted under
// /api and the WebUI handler (including its SPA fallback) into one http.Handler
// that cmd/tunflow serves. Keeping composition here lets tests exercise the
// real routing behaviour without opening sockets or databases.
package server

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/sumce/tunflow/internal/api"
	"github.com/sumce/tunflow/internal/core"
	"github.com/sumce/tunflow/internal/monitor"
	"github.com/sumce/tunflow/internal/operations"
	"github.com/sumce/tunflow/internal/quality"
	"github.com/sumce/tunflow/internal/webui"
)

// Options configures a Server.
type Options struct {
	Operations *operations.Service
	// Version is the controller version reported by the API. An empty value
	// falls back to api.DefaultVersion.
	Version      string
	WebUIVersion string
	Revision     string
	Commit       string
	BuildTime    string
	StartedAt    time.Time

	// Logger receives request and error logs. It defaults to slog.Default().
	Logger *slog.Logger

	// WebDir optionally points to a WebUI build directory on disk. When set it
	// takes precedence over WebFS.
	WebDir string

	// WebFS holds embedded WebUI assets, normally web.Assets(). It may be nil.
	WebFS fs.FS

	// WebUIEmbedded reports whether WebFS was compiled into the binary,
	// normally web.Embedded(). It is reported by GET /api/v1/system/info.
	WebUIEmbedded bool

	// Releases resolves official Mihomo release metadata for
	// GET /api/v1/core/releases/resolve. A nil value uses the default resolver
	// backed by the fixed official GitHub Releases source.
	Releases core.ReleaseResolver

	// Downloads serves the core archive download and artifact endpoints. A nil
	// value makes those endpoints return 500 internal_error.
	Downloads core.CoreDownloads

	// Interfaces serves the interface and core runtime endpoints. A nil value
	// makes those endpoints return 500 internal_error.
	Interfaces api.InterfaceService

	// Subscriptions and Nodes serve the subscription/node catalog endpoints.
	Subscriptions api.SubscriptionService
	Nodes         api.NodeService
	Monitor       *monitor.Service
	Quality       *quality.Service
}

// Server is the composed HTTP handler for the TunFlow controller.
type Server struct {
	handler http.Handler
	webUI   *webui.Handler
	logger  *slog.Logger
}

// New builds the HTTP handler. It fails when an explicitly configured WebUI
// source is unusable (for example -web-dir does not contain index.html); a
// controller without any WebUI assets is valid and serves setup instructions
// at /.
func New(opts Options) (*Server, error) {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}

	ui, err := webui.New(webui.Options{
		Dir:    opts.WebDir,
		FS:     opts.WebFS,
		Logger: logger,
	})
	if err != nil {
		return nil, fmt.Errorf("server: %w", err)
	}

	s := &Server{webUI: ui, logger: logger}

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(s.requestLogger)
	r.Use(s.recoverer)

	api.Mount(r, api.Config{
		Version:       opts.Version,
		WebUIVersion:  opts.WebUIVersion,
		Revision:      opts.Revision,
		Commit:        opts.Commit,
		BuildTime:     opts.BuildTime,
		WebUIEmbedded: opts.WebUIEmbedded,
		WebUISource:   string(ui.Source()),
		Releases:      opts.Releases,
		Downloads:     opts.Downloads,
		Interfaces:    opts.Interfaces,
		Subscriptions: opts.Subscriptions,
		Nodes:         opts.Nodes,
		Monitor:       opts.Monitor,
		Quality:       opts.Quality,
		Operations:    opts.Operations,
	})

	// Everything outside /api belongs to the WebUI, including the SPA
	// fallback and the "not built" page. Method mismatches are delegated too,
	// so POST / yields the WebUI's 405 instead of chi's plain default. API
	// paths normally never reach these handlers because api.Mount owns /api;
	// the IsAPIPath guard catches API-shaped raw paths that chi could not route
	// (encoded slashes, dot segments) and answers them with JSON instead of
	// letting the SPA fallback claim them.
	fallback := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if api.IsAPIPath(r.URL.Path) {
			api.WriteNotFound(w, r)
			return
		}
		ui.ServeHTTP(w, r)
	})
	r.NotFound(fallback)
	r.MethodNotAllowed(fallback)

	s.handler = r
	return s, nil
}

// Handler returns the composed HTTP handler.
func (s *Server) Handler() http.Handler {
	return s.handler
}

// WebUISource reports where the WebUI assets are served from.
func (s *Server) WebUISource() webui.Source {
	return s.webUI.Source()
}

// recoverer converts a handler panic into a 500 response and a structured
// error log instead of dropping the connection with a stack trace on stderr.
func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			rec := recover()
			if rec == nil {
				return
			}
			if rec == http.ErrAbortHandler {
				// Preserve net/http's deliberate abort semantics.
				panic(rec)
			}
			s.logger.Error("panic while handling HTTP request",
				"method", r.Method,
				"path", r.URL.Path,
				"panic", fmt.Sprint(rec),
				"stack", string(debug.Stack()),
			)
			if api.IsAPIPath(r.URL.Path) {
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.Header().Set("Cache-Control", "no-store")
				w.Header().Set("X-Content-Type-Options", "nosniff")
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(api.ErrorResponse{
					Error:   "internal_error",
					Message: "internal server error",
				})
				return
			}
			if r.Method == http.MethodHead {
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			http.Error(w, "internal server error", http.StatusInternalServerError)
		}()
		next.ServeHTTP(w, r)
	})
}

// requestLogger logs one structured line per request after it completes.
func (s *Server) requestLogger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		requestID := middleware.GetReqID(r.Context())
		if requestID != "" {
			w.Header().Set("X-Request-Id", requestID)
		}

		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)

		status := rec.status
		if status == 0 {
			status = http.StatusOK
		}
		attrs := []any{
			"request_id", requestID,
			"method", r.Method,
			"path", r.URL.Path,
			"status", status,
			"bytes", rec.bytes,
			"duration_ms", float64(time.Since(start).Microseconds()) / 1000.0,
			"remote_addr", r.RemoteAddr,
		}
		if status >= http.StatusInternalServerError {
			s.logger.Error("http request", attrs...)
			return
		}
		s.logger.Info("http request", attrs...)
	})
}

// statusRecorder captures the status code and byte count written by a handler.
// Flush and Unwrap keep streaming responses (SSE/WebSocket later) and
// http.ResponseController working through the wrapper.
type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (r *statusRecorder) WriteHeader(code int) {
	if r.status != 0 {
		return
	}
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(p []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(p)
	r.bytes += int64(n)
	return n, err
}

func (r *statusRecorder) Flush() {
	if flusher, ok := r.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (r *statusRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}
