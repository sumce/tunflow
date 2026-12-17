package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/sumce/tunflow/internal/core"
)

const (
	maxDownloadRequestBody = 4096

	downloadNotFoundMessage = "download task was not found"
)

// CoreDownloadRequest is the body of POST /api/v1/core/downloads. It is the
// only client input: URLs, paths, file names and digests are never accepted.
type CoreDownloadRequest struct {
	Arch    string `json:"arch"`
	Version string `json:"version"`
}

// CoreDownloadTaskResponse is the wire representation of a download task.
type CoreDownloadTaskResponse struct {
	ID              string  `json:"id"`
	Version         string  `json:"version"`
	OS              string  `json:"os"`
	Arch            string  `json:"arch"`
	AssetName       string  `json:"assetName"`
	State           string  `json:"state"`
	BytesDownloaded int64   `json:"bytesDownloaded"`
	BytesTotal      *int64  `json:"bytesTotal"`
	ErrorCode       *string `json:"errorCode"`
	CreatedAt       string  `json:"createdAt"`
	UpdatedAt       string  `json:"updatedAt"`
}

// CoreDownloadListResponse is the body of GET /api/v1/core/downloads.
type CoreDownloadListResponse struct {
	Active *CoreDownloadTaskResponse  `json:"active"`
	Recent []CoreDownloadTaskResponse `json:"recent"`
}

// CoreArtifactResponse is one verified local archive.
type CoreArtifactResponse struct {
	Version      string `json:"version"`
	OS           string `json:"os"`
	Arch         string `json:"arch"`
	AssetName    string `json:"assetName"`
	SizeBytes    int64  `json:"sizeBytes"`
	SHA256       string `json:"sha256"`
	DownloadedAt string `json:"downloadedAt"`
}

// CoreArtifactListResponse is the body of GET /api/v1/core/artifacts.
type CoreArtifactListResponse struct {
	Artifacts []CoreArtifactResponse `json:"artifacts"`
}

func newCoreDownloadTaskResponse(task core.DownloadTask) CoreDownloadTaskResponse {
	resp := CoreDownloadTaskResponse{
		ID:              task.ID,
		Version:         task.Version,
		OS:              task.OS,
		Arch:            task.Arch,
		AssetName:       task.AssetName,
		State:           string(task.State),
		BytesDownloaded: task.BytesDownloaded,
		CreatedAt:       task.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:       task.UpdatedAt.UTC().Format(time.RFC3339),
	}
	if task.BytesTotal != nil {
		value := *task.BytesTotal
		resp.BytesTotal = &value
	}
	if task.ErrorCode != "" {
		value := task.ErrorCode
		resp.ErrorCode = &value
	}
	return resp
}

func newCoreArtifactResponse(artifact core.Artifact) CoreArtifactResponse {
	return CoreArtifactResponse{
		Version:      artifact.Version,
		OS:           artifact.OS,
		Arch:         artifact.Arch,
		AssetName:    artifact.AssetName,
		SizeBytes:    artifact.SizeBytes,
		SHA256:       artifact.SHA256,
		DownloadedAt: artifact.DownloadedAt.UTC().Format(time.RFC3339),
	}
}

func (h *handler) handleCreateCoreDownload(w http.ResponseWriter, r *http.Request) {
	if !h.authorizeWrite(w, r) {
		return
	}
	if h.downloads == nil {
		writeInternalError(w)
		return
	}

	var payload CoreDownloadRequest
	if err := decodeDownloadRequestBody(w, r, &payload); err != nil {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{
			Error:   "invalid_request",
			Message: "request body must contain only arch and a stable version",
		})
		return
	}
	if !core.IsSupportedArch(payload.Arch) || !core.IsValidVersion(payload.Version) {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{
			Error:   "invalid_request",
			Message: "request body must contain only arch and a stable version",
		})
		return
	}

	task, created, err := h.downloads.Start(r.Context(), core.StartDownloadRequest{
		Arch:    payload.Arch,
		Version: payload.Version,
	})
	if err != nil {
		h.writeDownloadError(w, r, err)
		return
	}
	if created {
		w.Header().Set("Location", "/api/v1/core/downloads/"+url.PathEscape(task.ID))
		writeJSON(w, http.StatusAccepted, newCoreDownloadTaskResponse(task))
		return
	}
	writeJSON(w, http.StatusOK, newCoreDownloadTaskResponse(task))
}

func (h *handler) handleListCoreDownloads(w http.ResponseWriter, r *http.Request) {
	if h.downloads == nil {
		writeInternalError(w)
		return
	}
	list, err := h.downloads.List(r.Context())
	if err != nil {
		h.writeDownloadError(w, r, err)
		return
	}
	resp := CoreDownloadListResponse{
		Recent: make([]CoreDownloadTaskResponse, 0, len(list.Recent)),
	}
	if list.Active != nil {
		active := newCoreDownloadTaskResponse(*list.Active)
		resp.Active = &active
	}
	for _, task := range list.Recent {
		resp.Recent = append(resp.Recent, newCoreDownloadTaskResponse(task))
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *handler) handleGetCoreDownload(w http.ResponseWriter, r *http.Request) {
	if h.downloads == nil {
		writeInternalError(w)
		return
	}
	task, ok, err := h.downloads.Get(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		h.writeDownloadError(w, r, err)
		return
	}
	if !ok {
		writeDownloadNotFound(w)
		return
	}
	writeJSON(w, http.StatusOK, newCoreDownloadTaskResponse(task))
}

func (h *handler) handleCancelCoreDownload(w http.ResponseWriter, r *http.Request) {
	if !h.authorizeWrite(w, r) {
		return
	}
	if h.downloads == nil {
		writeInternalError(w)
		return
	}
	task, ok, err := h.downloads.Cancel(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		h.writeDownloadError(w, r, err)
		return
	}
	if !ok {
		writeDownloadNotFound(w)
		return
	}
	if !task.State.Terminal() {
		// A cancellation response must never present an older active record as
		// a successful terminal result.
		writeInternalError(w)
		return
	}
	writeJSON(w, http.StatusOK, newCoreDownloadTaskResponse(task))
}

func (h *handler) handleListCoreArtifacts(w http.ResponseWriter, r *http.Request) {
	if h.downloads == nil {
		writeInternalError(w)
		return
	}
	artifacts, err := h.downloads.ListArtifacts(r.Context())
	if err != nil {
		h.writeDownloadError(w, r, err)
		return
	}
	resp := CoreArtifactListResponse{
		Artifacts: make([]CoreArtifactResponse, 0, len(artifacts)),
	}
	for _, artifact := range artifacts {
		resp.Artifacts = append(resp.Artifacts, newCoreArtifactResponse(artifact))
	}
	writeJSON(w, http.StatusOK, resp)
}

// writeDownloadError maps download service errors onto the API error
// contract. Internal details are never included in the response.
func (h *handler) writeDownloadError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		if r.Context().Err() != nil {
			// The client went away; nobody is left to receive a response.
			return
		}
		writeInternalError(w)
		return
	}
	switch {
	case errors.Is(err, core.ErrInvalidRequest):
		writeJSON(w, http.StatusBadRequest, ErrorResponse{
			Error:   "invalid_request",
			Message: "invalid request",
		})
	case errors.Is(err, core.ErrDownloadBusy):
		writeJSON(w, http.StatusConflict, ErrorResponse{
			Error:   "download_busy",
			Message: "another core download is already active",
		})
	case errors.Is(err, core.ErrDownloadNotFound):
		writeDownloadNotFound(w)
	case errors.Is(err, core.ErrTaskStateUnconfirmed):
		writeInternalError(w)
	default:
		writeInternalError(w)
	}
}

func writeDownloadNotFound(w http.ResponseWriter) {
	writeJSON(w, http.StatusNotFound, ErrorResponse{
		Error:   "download_not_found",
		Message: downloadNotFoundMessage,
	})
}

func writeInternalError(w http.ResponseWriter) {
	writeJSON(w, http.StatusInternalServerError, ErrorResponse{
		Error:   "internal_error",
		Message: "internal server error",
	})
}

// authorizeWrite enforces the write-request safety contract: loopback client
// and Host, same-origin (or local Vite development origin) requests that
// declare a JSON body. It is applied to every state-changing endpoint. No
// wildcard CORS headers are ever emitted.
func (h *handler) authorizeWrite(w http.ResponseWriter, r *http.Request) bool {
	if !trustedWriteRequest(r) {
		writeJSON(w, http.StatusForbidden, ErrorResponse{
			Error:   "forbidden",
			Message: "write requests are restricted to same-origin local requests",
		})
		return false
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || !strings.EqualFold(mediaType, "application/json") {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{
			Error:   "invalid_request",
			Message: "write requests require Content-Type: application/json",
		})
		return false
	}
	return true
}

// trustedWriteRequest accepts only loopback requests for a loopback Host.
// This blocks DNS-rebinding pages (whose Origin and Host are a foreign domain)
// and remote clients even if the listener is accidentally bound to a LAN
// address. Same-origin requests and the local Vite dev/preview origins are
// accepted; requests without an Origin header are accepted only when the
// browser did not mark them as cross-site.
func trustedWriteRequest(r *http.Request) bool {
	if !isLoopbackHost(r.Host) || !isLoopbackRemote(r.RemoteAddr) {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		site := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")))
		return site != "cross-site" && site != "same-site"
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	host := u.Hostname()
	port := u.Port()
	if (host == "localhost" || host == "127.0.0.1" || host == "::1") && (port == "5173" || port == "4173") {
		return true
	}
	return false
}

func isLoopbackHost(hostport string) bool {
	if hostport == "" {
		return false
	}
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func isLoopbackRemote(remoteAddr string) bool {
	host := remoteAddr
	if h, _, err := net.SplitHostPort(remoteAddr); err == nil {
		host = h
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

// decodeDownloadRequestBody reads the small download request object strictly:
// it rejects non-object bodies, unknown or duplicate fields, wrong value types
// and trailing values. The raw parser error is not echoed to clients.
func decodeDownloadRequestBody(w http.ResponseWriter, r *http.Request, dst *CoreDownloadRequest) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxDownloadRequestBody)
	decoder := json.NewDecoder(r.Body)
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	if delim, ok := token.(json.Delim); !ok || delim != '{' {
		return errors.New("request body must be a JSON object")
	}
	seen := make(map[string]bool, 2)
	for decoder.More() {
		keyToken, err := decoder.Token()
		if err != nil {
			return err
		}
		key, ok := keyToken.(string)
		if !ok {
			return errors.New("request body must be a JSON object")
		}
		if seen[key] {
			return errors.New("duplicate field")
		}
		seen[key] = true
		switch key {
		case "arch":
			if err := decoder.Decode(&dst.Arch); err != nil {
				return err
			}
		case "version":
			if err := decoder.Decode(&dst.Version); err != nil {
				return err
			}
		default:
			return errors.New("unknown field")
		}
	}
	if _, err := decoder.Token(); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("request body must contain a single JSON object")
	}
	return nil
}
