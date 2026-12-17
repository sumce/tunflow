// Package api implements the versioned TunFlow HTTP API.
//
// The first development baseline exposes only the endpoints needed to verify
// that the controller is alive and to describe the running build. Business
// endpoints (virtual interfaces, subscriptions, revisions, ...) will be added
// here as their domains are implemented.
package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path"
	"runtime"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

const (
	// Name is the product name reported by the API.
	Name = "tunflow"

	// DefaultVersion is reported when the caller does not supply a version.
	DefaultVersion = "0.1.0-dev"

	// apiPrefix is the URL namespace owned by this package. Requests below it
	// must always be answered with JSON and must never reach the WebUI fallback.
	apiPrefix = "/api"
)

// Config configures the API handler.
type Config struct {
	// Version is the controller version reported by health and system info.
	// An empty value falls back to DefaultVersion.
	Version string

	// WebUIEmbedded reports whether WebUI assets were compiled into the binary.
	WebUIEmbedded bool

	// WebUISource describes where the WebUI is served from: "disk", "embedded"
	// or "none". It is informational and reported by system info.
	WebUISource string

	// Now returns the current time. It defaults to time.Now and exists so that
	// tests can assert deterministic timestamps.
	Now func() time.Time
}

// HealthResponse is the body returned by GET /api/v1/health.
type HealthResponse struct {
	Status  string `json:"status"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Time    string `json:"time"`
}

// SystemInfoResponse is the body returned by GET /api/v1/system/info.
type SystemInfoResponse struct {
	Name          string `json:"name"`
	Version       string `json:"version"`
	GoVersion     string `json:"goVersion"`
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	WebUIEmbedded bool   `json:"webUIEmbedded"`
	WebUISource   string `json:"webUISource"`
}

// ErrorResponse is the JSON body returned for API errors, including 404s for
// unmatched /api paths and 405s for unsupported methods.
type ErrorResponse struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

// IsAPIPath reports whether rawPath belongs to the /api namespace. The path is
// cleaned first so variants such as "//api", "/api/" or "/x/../api/v1/health"
// cannot slip past the API guard and reach the WebUI's SPA fallback. It is used
// by the server and WebUI handlers to keep API requests out of that fallback.
func IsAPIPath(rawPath string) bool {
	if rawPath == "" {
		return false
	}
	cleaned := path.Clean("/" + rawPath)
	return cleaned == apiPrefix || strings.HasPrefix(cleaned, apiPrefix+"/")
}

// handler holds the resolved configuration and serves the API routes.
type handler struct {
	version       string
	webUIEmbedded bool
	webUISource   string
	now           func() time.Time
}

func newHandler(cfg Config) *handler {
	if cfg.Version == "" {
		cfg.Version = DefaultVersion
	}
	if cfg.WebUISource == "" {
		cfg.WebUISource = "none"
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &handler{
		version:       cfg.Version,
		webUIEmbedded: cfg.WebUIEmbedded,
		webUISource:   cfg.WebUISource,
		now:           cfg.Now,
	}
}

// Mount registers the versioned API routes on r under /api.
//
// Unmatched paths below /api return a JSON 404 and unsupported methods return
// a JSON 405. Routes outside /api are left untouched so the caller can attach
// the WebUI and its SPA fallback.
func Mount(r chi.Router, cfg Config) {
	h := newHandler(cfg)
	r.Route(apiPrefix, func(api chi.Router) {
		api.Use(apiHeaders)
		api.NotFound(h.handleNotFound)
		api.MethodNotAllowed(h.handleMethodNotAllowed)
		api.Get("/v1/health", h.handleHealth)
		api.Get("/v1/system/info", h.handleSystemInfo)
	})
}

// New returns a standalone handler that serves the API (including JSON 404s
// for unmatched /api paths). The controller server composes it with the WebUI
// by calling Mount instead.
func New(cfg Config) http.Handler {
	r := chi.NewRouter()
	Mount(r, cfg)
	return r
}

// apiHeaders marks every API response as non-cacheable JSON-safe output.
func apiHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

func (h *handler) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, HealthResponse{
		Status:  "ok",
		Name:    Name,
		Version: h.version,
		Time:    h.now().UTC().Format(time.RFC3339),
	})
}

func (h *handler) handleSystemInfo(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, SystemInfoResponse{
		Name:          Name,
		Version:       h.version,
		GoVersion:     runtime.Version(),
		OS:            runtime.GOOS,
		Arch:          runtime.GOARCH,
		WebUIEmbedded: h.webUIEmbedded,
		WebUISource:   h.webUISource,
	})
}

func (h *handler) handleNotFound(w http.ResponseWriter, r *http.Request) {
	WriteNotFound(w, r)
}

// WriteNotFound writes the standard JSON 404 response for an unmatched API
// path. The server uses it as a fallback for API-shaped requests whose raw
// path never reached the API subrouter (for example paths containing encoded
// slashes or dot segments).
func WriteNotFound(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusNotFound, ErrorResponse{
		Error:   "not_found",
		Message: fmt.Sprintf("no API route matches %s %s", r.Method, r.URL.Path),
	})
}

func (h *handler) handleMethodNotAllowed(w http.ResponseWriter, r *http.Request) {
	if allow := allowedMethods(r.URL.Path); allow != "" {
		w.Header().Set("Allow", allow)
	}
	writeJSON(w, http.StatusMethodNotAllowed, ErrorResponse{
		Error:   "method_not_allowed",
		Message: fmt.Sprintf("method %s is not allowed for %s", r.Method, r.URL.Path),
	})
}

// allowedMethods reports the methods a known API path accepts so that 405
// responses carry the Allow header required by RFC 9110.
func allowedMethods(path string) string {
	switch path {
	case "/api/v1/health", "/api/v1/system/info":
		return http.MethodGet
	default:
		return ""
	}
}

// writeJSON writes payload as a JSON response with the given status code.
func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	// The status line is already committed; an encoding failure on these
	// fixed response types leaves the client with a truncated body at most.
	_ = enc.Encode(payload)
}
