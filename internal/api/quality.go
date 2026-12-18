package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/sumce/tunflow/internal/quality"
)

type nodeTestListResponse struct {
	Tasks []quality.Task `json:"tasks"`
}

func (h *handler) handleStartNodeTest(w http.ResponseWriter, r *http.Request) {
	if h.quality == nil {
		writeJSON(w, http.StatusServiceUnavailable, ErrorResponse{Error: "quality_unavailable", Message: "node test service is unavailable"})
		return
	}
	if !h.authorizeWrite(w, r) {
		return
	}
	fields, err := readStrictJSONObject(w, r, 4096)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "invalid_request", Message: "invalid node test request"})
		return
	}
	var nodeID string
	var kind quality.Kind
	for key, raw := range fields {
		switch key {
		case "nodeId":
			if err := json.Unmarshal(raw, &nodeID); err != nil {
				writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "invalid_request", Message: "invalid nodeId"})
				return
			}
		case "kind":
			if err := json.Unmarshal(raw, &kind); err != nil {
				writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "invalid_request", Message: "invalid kind"})
				return
			}
		default:
			writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "invalid_request", Message: "unknown field"})
			return
		}
	}
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" || len(nodeID) > 96 || !kind.Valid() {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "invalid_request", Message: "nodeId and a valid kind are required"})
		return
	}
	h.startNodeTest(w, r, nodeID, kind)
}

func (h *handler) handleSpeedtestNode(w http.ResponseWriter, r *http.Request) {
	if h.quality == nil {
		writeJSON(w, http.StatusServiceUnavailable, ErrorResponse{Error: "quality_unavailable", Message: "node test service is unavailable"})
		return
	}
	if !h.authorizeWrite(w, r) {
		return
	}
	fields, err := readStrictJSONObject(w, r, 4096)
	if err != nil || len(fields) != 0 {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "invalid_request", Message: "speedtest expects an empty JSON object"})
		return
	}
	h.startNodeTest(w, r, chi.URLParam(r, "id"), quality.KindSpeed)
}

func (h *handler) startNodeTest(w http.ResponseWriter, r *http.Request, nodeID string, kind quality.Kind) {
	task, created, err := h.quality.Start(r.Context(), nodeID, kind)
	if err != nil {
		writeQualityError(w, err)
		return
	}
	status := http.StatusAccepted
	if !created {
		status = http.StatusOK
	}
	writeJSON(w, status, task)
}

func (h *handler) handleListNodeTests(w http.ResponseWriter, r *http.Request) {
	if h.quality == nil {
		writeJSON(w, http.StatusServiceUnavailable, ErrorResponse{Error: "quality_unavailable", Message: "node test service is unavailable"})
		return
	}
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > quality.MaxHistory {
			writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "invalid_request", Message: "limit must be between 1 and 200"})
			return
		}
		limit = n
	}
	nodeID := r.URL.Query().Get("nodeId")
	kindRaw := r.URL.Query().Get("kind")
	var kind quality.Kind
	if kindRaw != "" {
		kind = quality.Kind(kindRaw)
		if !kind.Valid() {
			writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "invalid_request", Message: "invalid task kind"})
			return
		}
	}
	all := append(h.quality.Active(), h.quality.History(0)...)
	seen := map[string]bool{}
	out := make([]quality.Task, 0, min(limit, len(all)))
	for _, task := range all {
		if seen[task.ID] || (nodeID != "" && task.NodeID != nodeID) || (kind != "" && task.Kind != kind) {
			continue
		}
		seen[task.ID] = true
		out = append(out, task)
		if len(out) == limit {
			break
		}
	}
	writeJSON(w, http.StatusOK, nodeTestListResponse{Tasks: out})
}

func (h *handler) handleGetNodeTest(w http.ResponseWriter, r *http.Request) {
	if h.quality == nil {
		writeJSON(w, http.StatusServiceUnavailable, ErrorResponse{Error: "quality_unavailable", Message: "node test service is unavailable"})
		return
	}
	task, ok := h.quality.Get(chi.URLParam(r, "id"))
	if !ok {
		writeJSON(w, http.StatusNotFound, ErrorResponse{Error: "task_not_found", Message: "node test task was not found"})
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (h *handler) handleCancelNodeTest(w http.ResponseWriter, r *http.Request) {
	if h.quality == nil {
		writeJSON(w, http.StatusServiceUnavailable, ErrorResponse{Error: "quality_unavailable", Message: "node test service is unavailable"})
		return
	}
	if !h.authorizeWrite(w, r) {
		return
	}
	fields, err := readStrictJSONObject(w, r, 4096)
	if err != nil || len(fields) != 0 {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "invalid_request", Message: "cancel expects an empty JSON object"})
		return
	}
	task, err := h.quality.Cancel(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			if task.ID != "" {
				writeJSON(w, http.StatusAccepted, task)
				return
			}
			writeJSON(w, http.StatusGatewayTimeout, ErrorResponse{Error: "cancel_pending", Message: "cancellation is still being applied"})
			return
		}
		writeQualityError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func writeQualityError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, quality.ErrNodeNotFound):
		writeJSON(w, http.StatusNotFound, ErrorResponse{Error: "node_not_found", Message: "node was not found"})
	case errors.Is(err, quality.ErrTaskNotFound):
		writeJSON(w, http.StatusNotFound, ErrorResponse{Error: "task_not_found", Message: "node test task was not found"})
	case errors.Is(err, quality.ErrInvalidKind):
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "invalid_request", Message: "invalid task kind"})
	case errors.Is(err, quality.ErrServiceClosed):
		writeJSON(w, http.StatusServiceUnavailable, ErrorResponse{Error: "quality_unavailable", Message: "node test service is shutting down"})
	default:
		writeInternalError(w)
	}
}
