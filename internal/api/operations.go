package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"github.com/go-chi/chi/v5"
	"github.com/sumce/tunflow/internal/interface"
	"github.com/sumce/tunflow/internal/operations"
	"io"
	"net/http"
)

func (h *handler) operationsBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if !h.authorizeWrite(w, r) {
		return false
	}
	if h.operations == nil {
		writeInternalError(w)
		return false
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 32768))
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err != nil || !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) || uniqueKeys(json.NewDecoder(bytes.NewReader(raw)), 0) != nil || d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		writeJSON(w, 400, ErrorResponse{"invalid_request", "invalid operation"})
		return false
	}
	return true
}
func (h *handler) operationsState(w http.ResponseWriter, r *http.Request) {
	if h.operations == nil {
		writeInternalError(w)
		return
	}
	if r.Method == http.MethodPut {
		var c operations.Config
		if !h.operationsBody(w, r, &c) {
			return
		}
		err := h.operations.Save(r.Context(), c)
		if errors.Is(err, operations.ErrInvalid) {
			writeJSON(w, 400, ErrorResponse{"invalid_request", "check source IDs and intervals"})
			return
		}
		if err != nil {
			writeInternalError(w)
			return
		}
	}
	state, err := h.operations.Snapshot(r.Context())
	if err != nil {
		writeInternalError(w)
		return
	}
	writeJSON(w, 200, state)
}
func (h *handler) activation(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Version  string `json:"version"`
		Rollback bool   `json:"rollback"`
	}
	if !h.operationsBody(w, r, &body) {
		return
	}
	if (body.Version != "") == body.Rollback {
		writeJSON(w, 400, ErrorResponse{"invalid_request", "choose a version or rollback"})
		return
	}
	if err := h.operations.Activate(r.Context(), body.Version, body.Rollback); err != nil {
		writeInterfaceError(w, err)
		return
	}
	h.operationsState(w, r)
}
func (h *handler) probeExit(w http.ResponseWriter, r *http.Request) {
	if !h.operationsBody(w, r, &struct{}{}) {
		return
	}
	result, err := h.operations.Runtime.ProbeExit(r.Context(), chi.URLParam(r, "id"))
	if errors.Is(err, iface.ErrProbeUnavailable) {
		writeJSON(w, 502, ErrorResponse{"probe_unavailable", "exit probe failed or busy"})
		return
	}
	if err != nil {
		writeInterfaceError(w, err)
		return
	}
	writeJSON(w, 200, result)
}
func (h *handler) metrics(w http.ResponseWriter, r *http.Request) {
	if h.operations == nil {
		writeInternalError(w)
		return
	}
	writeJSON(w, 200, h.operations.Runtime.Traffic(r.Context()))
}
