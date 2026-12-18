// Package api implements the versioned TunFlow HTTP API.
//
// The first development baseline exposes only the endpoints needed to verify
// that the controller is alive and to describe the running build. Business
// endpoints (virtual interfaces, subscriptions, revisions, ...) will be added
// here as their domains are implemented.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"runtime"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/sumce/tunflow/internal/core"
	"github.com/sumce/tunflow/internal/monitor"
	"github.com/sumce/tunflow/internal/operations"
	"github.com/sumce/tunflow/internal/quality"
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
	Operations *operations.Service
	// Version is the controller version reported by health and system info.
	// An empty value falls back to DefaultVersion.
	Version string
	// WebUIVersion is the version of the embedded WebUI asset. Revision,
	// Commit and BuildTime are optional release metadata stamped by the build.
	WebUIVersion string
	Revision     string
	Commit       string
	BuildTime    string

	// WebUIEmbedded reports whether WebUI assets were compiled into the binary.
	WebUIEmbedded bool

	// WebUISource describes where the WebUI is served from: "disk", "embedded"
	// or "none". It is informational and reported by system info.
	WebUISource string

	// Now returns the current time. It defaults to time.Now and exists so that
	// tests can assert deterministic timestamps.
	Now func() time.Time

	// Releases resolves official Mihomo release metadata for
	// GET /api/v1/core/releases/resolve. A nil value builds the default
	// resolver backed by the fixed official GitHub Releases source.
	Releases core.ReleaseResolver

	// Downloads serves the core archive download and artifact endpoints. A
	// nil value makes those endpoints return 500 internal_error.
	Downloads core.CoreDownloads

	// Interfaces serves the virtual interface and core runtime endpoints. A
	// nil value makes those endpoints return 500 internal_error.
	Interfaces InterfaceService

	// Subscriptions serves subscription import, refresh and source lifecycle.
	Subscriptions SubscriptionService

	// Nodes serves the deduplicated node catalog, manual nodes and delay
	// checks. A nil value makes those endpoints return 500 internal_error.
	Nodes NodeService

	// Monitor supplies real, bounded dashboard observations. When nil the
	// monitoring endpoints return 503 instead of fabricated zeroes.
	Monitor *monitor.Service

	// Quality owns asynchronous node delay/speed probes and their bounded
	// history. When nil the node-test endpoints return 503.
	Quality *quality.Service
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
	Name            string `json:"name"`
	Version         string `json:"version"`
	PackageRevision string `json:"packageRevision,omitempty"`
	WebUIVersion    string `json:"webUIVersion,omitempty"`
	Commit          string `json:"commit,omitempty"`
	BuildTime       string `json:"buildTime,omitempty"`
	GoVersion       string `json:"goVersion"`
	OS              string `json:"os"`
	Arch            string `json:"arch"`
	WebUIEmbedded   bool   `json:"webUIEmbedded"`
	WebUISource     string `json:"webUISource"`
}

// ErrorResponse is the JSON body returned for API errors, including 404s for
// unmatched /api paths and 405s for unsupported methods.
type ErrorResponse struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

// CoreReleaseResponse is the body returned by
// GET /api/v1/core/releases/resolve. It intentionally carries only trusted
// metadata: the download URL is not part of the API contract.
type CoreReleaseResponse struct {
	Version   string `json:"version"`
	OS        string `json:"os"`
	Arch      string `json:"arch"`
	AssetName string `json:"assetName"`
	SizeBytes int64  `json:"sizeBytes"`
	SHA256    string `json:"sha256"`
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
	operations    *operations.Service
	version       string
	webuiVersion  string
	revision      string
	commit        string
	buildTime     string
	webUIEmbedded bool
	webUISource   string
	now           func() time.Time
	releases      core.ReleaseResolver
	releaseErr    error
	downloads     core.CoreDownloads
	interfaces    InterfaceService
	subscriptions SubscriptionService
	nodes         NodeService
	monitor       *monitor.Service
	quality       *quality.Service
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
	h := &handler{
		version:       cfg.Version,
		webuiVersion:  cfg.WebUIVersion,
		revision:      cfg.Revision,
		commit:        cfg.Commit,
		buildTime:     cfg.BuildTime,
		webUIEmbedded: cfg.WebUIEmbedded,
		webUISource:   cfg.WebUISource,
		now:           cfg.Now,
		releases:      cfg.Releases,
		downloads:     cfg.Downloads,
		interfaces:    cfg.Interfaces,
		subscriptions: cfg.Subscriptions,
		nodes:         cfg.Nodes,
		monitor:       cfg.Monitor,
		quality:       cfg.Quality,
		operations:    cfg.Operations,
	}
	if h.releases == nil {
		resolver, err := core.NewResolver(core.ResolverOptions{})
		if err != nil {
			h.releaseErr = err
		} else {
			h.releases = resolver
		}
	}
	return h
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
		api.Get("/v1/operations", h.operationsState)
		api.Put("/v1/operations", h.operationsState)
		api.Post("/v1/core/activate", h.activation)
		api.Post("/v1/nodes/{id}/exit", h.probeExit)
		api.Get("/v1/metrics", h.metrics)
		api.Get("/v1/dashboard", h.handleDashboard)
		api.Get("/v1/system/status", h.handleSystemStatus)
		api.Get("/v1/node-tests", h.handleListNodeTests)
		api.Post("/v1/node-tests", h.handleStartNodeTest)
		api.Get("/v1/node-tests/{id}", h.handleGetNodeTest)
		api.Post("/v1/node-tests/{id}/cancel", h.handleCancelNodeTest)
		api.Get("/v1/system/info", h.handleSystemInfo)
		api.Get("/v1/core/releases/resolve", h.handleCoreReleaseResolve)
		api.Get("/v1/core/downloads", h.handleListCoreDownloads)
		api.Post("/v1/core/downloads", h.handleCreateCoreDownload)
		api.Get("/v1/core/downloads/{id}", h.handleGetCoreDownload)
		api.Post("/v1/core/downloads/{id}/cancel", h.handleCancelCoreDownload)
		api.Get("/v1/core/artifacts", h.handleListCoreArtifacts)
		api.Get("/v1/core/runtime", h.handleGetRuntime)
		api.Post("/v1/core/runtime/prepare", h.handlePrepareRuntime)
		api.Get("/v1/interfaces", h.handleListInterfaces)
		api.Post("/v1/interfaces", h.handleCreateInterface)
		api.Get("/v1/interfaces/{id}", h.handleGetInterface)
		api.Put("/v1/interfaces/{id}", h.handleUpdateInterface)
		api.Delete("/v1/interfaces/{id}", h.handleDeleteInterface)
		api.Post("/v1/interfaces/{id}/start", h.handleStartInterface)
		api.Post("/v1/interfaces/{id}/stop", h.handleStopInterface)
		api.Post("/v1/interfaces/{id}/restart", h.handleRestartInterface)
		api.Get("/v1/interfaces/{id}/diagnostics", h.handleDiagnoseInterface)
		api.Get("/v1/interfaces/{id}/policy", h.handlePolicy)
		api.Put("/v1/interfaces/{id}/policy", h.handlePolicy)
		api.Post("/v1/interfaces/{id}/policy/validate", h.handlePolicy)
		api.Post("/v1/interfaces/{id}/policy/apply", h.handlePolicy)
		api.Post("/v1/interfaces/{id}/policy/trace", h.handleRouteSample)
		api.Get("/v1/subscriptions", h.handleListSubscriptions)
		api.Post("/v1/subscriptions", h.handleCreateSubscription)
		api.Get("/v1/subscriptions/{id}", h.handleGetSubscription)
		api.Put("/v1/subscriptions/{id}", h.handleUpdateSubscription)
		api.Delete("/v1/subscriptions/{id}", h.handleDeleteSubscription)
		api.Post("/v1/subscriptions/{id}/refresh", h.handleRefreshSubscription)
		api.Get("/v1/nodes", h.handleListNodes)
		api.Post("/v1/nodes", h.handleCreateNode)
		api.Get("/v1/nodes/{id}", h.handleGetNode)
		api.Delete("/v1/nodes/{id}", h.handleDeleteNode)
		api.Post("/v1/nodes/{id}/delay", h.handleTestNodeDelay)
		api.Post("/v1/nodes/{id}/speedtest", h.handleSpeedtestNode)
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
		Name:            Name,
		Version:         h.version,
		PackageRevision: h.revision,
		WebUIVersion:    h.webuiVersion,
		Commit:          h.commit,
		BuildTime:       h.buildTime,
		GoVersion:       runtime.Version(),
		OS:              runtime.GOOS,
		Arch:            runtime.GOARCH,
		WebUIEmbedded:   h.webUIEmbedded,
		WebUISource:     h.webUISource,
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

// handleCoreReleaseResolve implements GET /api/v1/core/releases/resolve.
func (h *handler) handleCoreReleaseResolve(w http.ResponseWriter, r *http.Request) {
	req, err := parseResolveQuery(r.URL.RawQuery)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{
			Error:   "invalid_request",
			Message: err.Error(),
		})
		return
	}
	if h.releaseErr != nil || h.releases == nil {
		writeJSON(w, http.StatusInternalServerError, ErrorResponse{
			Error:   "internal_error",
			Message: "internal server error",
		})
		return
	}

	release, err := h.releases.Resolve(r.Context(), req)
	if err != nil {
		h.writeResolveError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, CoreReleaseResponse{
		Version:   release.Version,
		OS:        release.OS,
		Arch:      release.Arch,
		AssetName: release.AssetName,
		SizeBytes: release.SizeBytes,
		SHA256:    release.SHA256,
	})
}

// parseResolveQuery parses the raw query string explicitly. url.Values can be
// read without checking the parse error, which silently drops malformed
// parameters; a corrupted version parameter would then look like an omitted
// one and wrongly resolve the latest release. Any parse error rejects the
// whole request with a fixed message that never echoes the raw input.
func parseResolveQuery(rawQuery string) (core.ResolveRequest, error) {
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return core.ResolveRequest{}, errors.New("query string is malformed")
	}
	return parseResolveRequest(query)
}

// parseResolveRequest validates the frozen query contract. An absent version
// means "latest stable"; a present but empty or malformed version is rejected.
func parseResolveRequest(query url.Values) (core.ResolveRequest, error) {
	var req core.ResolveRequest

	archValues, ok := query["arch"]
	if !ok || len(archValues) == 0 || archValues[0] == "" {
		return req, errors.New(`query parameter "arch" is required`)
	}
	if len(archValues) > 1 {
		return req, errors.New(`query parameter "arch" must be provided exactly once`)
	}
	if !core.IsSupportedArch(archValues[0]) {
		return req, errors.New(`query parameter "arch" must be one of: amd64, arm64`)
	}
	req.Arch = archValues[0]

	if versionValues, ok := query["version"]; ok {
		if len(versionValues) != 1 || versionValues[0] == "" {
			return req, errors.New(`query parameter "version" must not be empty`)
		}
		if !core.IsValidVersion(versionValues[0]) {
			return req, errors.New(`query parameter "version" must be a stable version in the form vMAJOR.MINOR.PATCH`)
		}
		req.Version = versionValues[0]
	}
	return req, nil
}

// writeResolveError maps resolver errors onto the frozen error codes. Messages
// are fixed strings so upstream bodies, URLs and credentials never reach a
// client.
func (h *handler) writeResolveError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, context.Canceled) {
		if r.Context().Err() != nil {
			// The client went away; nobody is left to receive a response.
			return
		}
		writeJSON(w, http.StatusInternalServerError, ErrorResponse{
			Error:   "internal_error",
			Message: "internal server error",
		})
		return
	}

	status := http.StatusInternalServerError
	code := "internal_error"
	message := "internal server error"
	switch {
	case errors.Is(err, core.ErrInvalidRequest):
		status, code, message = http.StatusBadRequest, "invalid_request", "invalid request"
	case errors.Is(err, core.ErrReleaseNotFound):
		status, code, message = http.StatusNotFound, "release_not_found", "requested release was not found"
	case errors.Is(err, core.ErrAssetNotFound):
		status, code, message = http.StatusUnprocessableEntity, "asset_not_found", "release does not provide an asset for the requested architecture"
	case errors.Is(err, core.ErrRateLimited):
		status, code, message = http.StatusTooManyRequests, "rate_limited", "release source rate limit exceeded"
	case errors.Is(err, core.ErrUpstreamTimeout):
		status, code, message = http.StatusGatewayTimeout, "upstream_timeout", "release source request timed out"
	case errors.Is(err, core.ErrInvalidMetadata):
		status, code, message = http.StatusBadGateway, "invalid_metadata", "release metadata failed integrity validation"
	case errors.Is(err, core.ErrUpstream):
		status, code, message = http.StatusBadGateway, "upstream_error", "release source request failed"
	}
	writeJSON(w, status, ErrorResponse{Error: code, Message: message})
}

// allowedMethods reports the methods a known API path accepts so that 405
// responses carry the Allow header required by RFC 9110.
func allowedMethods(path string) string {
	switch path {
	case "/api/v1/health", "/api/v1/system/info", "/api/v1/system/status", "/api/v1/dashboard", "/api/v1/metrics",
		"/api/v1/core/releases/resolve", "/api/v1/core/artifacts", "/api/v1/core/runtime":
		return http.MethodGet
	case "/api/v1/node-tests":
		return http.MethodGet + ", " + http.MethodPost
	case "/api/v1/operations":
		return http.MethodGet + ", " + http.MethodPut
	case "/api/v1/core/runtime/prepare":
		return http.MethodPost
	case "/api/v1/core/activate":
		return http.MethodPost
	case "/api/v1/core/downloads":
		return http.MethodGet + ", " + http.MethodPost
	case "/api/v1/interfaces":
		return http.MethodGet + ", " + http.MethodPost
	case "/api/v1/subscriptions":
		return http.MethodGet + ", " + http.MethodPost
	case "/api/v1/nodes":
		return http.MethodGet + ", " + http.MethodPost
	}
	if rest, ok := strings.CutPrefix(path, "/api/v1/core/downloads/"); ok && rest != "" {
		if id, isCancel := strings.CutSuffix(rest, "/cancel"); isCancel {
			if id != "" && !strings.Contains(id, "/") {
				return http.MethodPost
			}
			return ""
		}
		if !strings.Contains(rest, "/") {
			return http.MethodGet
		}
	}
	if rest, ok := strings.CutPrefix(path, "/api/v1/interfaces/"); ok && rest != "" {
		if id, action, isAction := strings.Cut(rest, "/"); isAction {
			if (action == "start" || action == "stop" || action == "restart") && id != "" {
				return http.MethodPost
			}
			if action == "policy" && id != "" {
				return http.MethodGet + ", " + http.MethodPut
			}
			if (action == "policy/validate" || action == "policy/apply" || action == "policy/trace") && id != "" {
				return http.MethodPost
			}
			if action == "diagnostics" && id != "" {
				return http.MethodGet
			}
			return ""
		}
		if !strings.Contains(rest, "/") {
			return http.MethodGet + ", " + http.MethodPut + ", " + http.MethodDelete
		}
	}
	if rest, ok := strings.CutPrefix(path, "/api/v1/subscriptions/"); ok && rest != "" {
		if id, action, isAction := strings.Cut(rest, "/"); isAction {
			if action == "refresh" && id != "" && !strings.Contains(id, "/") {
				return http.MethodPost
			}
			return ""
		}
		if !strings.Contains(rest, "/") {
			return http.MethodGet + ", " + http.MethodPut + ", " + http.MethodDelete
		}
	}
	if rest, ok := strings.CutPrefix(path, "/api/v1/nodes/"); ok && rest != "" {
		if id, action, isAction := strings.Cut(rest, "/"); isAction {
			if (action == "delay" || action == "exit" || action == "speedtest") && id != "" && !strings.Contains(id, "/") {
				return http.MethodPost
			}
			return ""
		}
		if !strings.Contains(rest, "/") {
			return http.MethodGet + ", " + http.MethodDelete
		}
	}
	if rest, ok := strings.CutPrefix(path, "/api/v1/node-tests/"); ok && rest != "" {
		if id, action, isAction := strings.Cut(rest, "/"); isAction {
			if action == "cancel" && id != "" && !strings.Contains(id, "/") {
				return http.MethodPost
			}
			return ""
		}
		if !strings.Contains(rest, "/") {
			return http.MethodGet
		}
	}
	return ""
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
