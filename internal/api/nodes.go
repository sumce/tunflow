package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/sumce/tunflow/internal/subscription"
)

// NodeService is implemented by subscription.Manager.
type NodeService interface {
	ListNodes(ctx context.Context) ([]subscription.Node, error)
	GetNode(ctx context.Context, id string) (subscription.Node, bool, error)
	AddNode(ctx context.Context, req subscription.CreateNodeRequest) (subscription.Node, bool, error)
	DeleteNode(ctx context.Context, id string) error
	TestNodeDelay(ctx context.Context, id string) (subscription.DelayResult, error)
}

type NodeSourceResponse struct {
	Kind             string `json:"kind"`
	SubscriptionID   string `json:"subscriptionId"`
	SubscriptionName string `json:"subscriptionName"`
	OriginName       string `json:"originName"`
}

type NodeResponse struct {
	ID        string               `json:"id"`
	Name      string               `json:"name"`
	Type      string               `json:"type"`
	Server    string               `json:"server"`
	Port      int                  `json:"port"`
	Sources   []NodeSourceResponse `json:"sources"`
	Manual    bool                 `json:"manual"`
	Detached  bool                 `json:"detached"`
	CreatedAt string               `json:"createdAt"`
	UpdatedAt string               `json:"updatedAt"`
}

type NodeListResponse struct {
	Nodes []NodeResponse `json:"nodes"`
}

type NodeDelayResponse struct {
	NodeID   string `json:"nodeId"`
	DelayMs  int    `json:"delayMs"`
	TestedAt string `json:"testedAt"`
}

type nodeWriteRequest struct {
	Name   *string        `json:"name"`
	Type   *string        `json:"type"`
	Server *string        `json:"server"`
	Port   *int           `json:"port"`
	Config map[string]any `json:"config"`
}

func newNodeResponse(item subscription.Node) NodeResponse {
	response := NodeResponse{
		ID: item.ID, Name: item.Name, Type: item.Type, Server: item.Server, Port: item.Port,
		Sources: make([]NodeSourceResponse, 0, len(item.Sources)), Manual: item.Manual,
		Detached:  item.Detached,
		CreatedAt: item.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt: item.UpdatedAt.UTC().Format(time.RFC3339),
	}
	for _, source := range item.Sources {
		response.Sources = append(response.Sources, NodeSourceResponse{
			Kind: source.Kind, SubscriptionID: source.SubscriptionID,
			SubscriptionName: source.SubscriptionName, OriginName: source.OriginName,
		})
	}
	return response
}

func (h *handler) handleListNodes(w http.ResponseWriter, r *http.Request) {
	if h.nodes == nil {
		writeInternalError(w)
		return
	}
	items, err := h.nodes.ListNodes(r.Context())
	if err != nil {
		h.writeNodeError(w, r, err)
		return
	}
	response := NodeListResponse{Nodes: make([]NodeResponse, 0, len(items))}
	for _, item := range items {
		response.Nodes = append(response.Nodes, newNodeResponse(item))
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *handler) handleGetNode(w http.ResponseWriter, r *http.Request) {
	if h.nodes == nil {
		writeInternalError(w)
		return
	}
	item, ok, err := h.nodes.GetNode(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		h.writeNodeError(w, r, err)
		return
	}
	if !ok {
		writeNodeNotFound(w)
		return
	}
	writeJSON(w, http.StatusOK, newNodeResponse(item))
}

func (h *handler) handleCreateNode(w http.ResponseWriter, r *http.Request) {
	if h.nodes == nil {
		writeInternalError(w)
		return
	}
	if !h.authorizeWrite(w, r) {
		return
	}
	req, err := decodeNodeWriteRequest(w, r)
	if err != nil || req.Name == nil || req.Type == nil || req.Server == nil || req.Port == nil {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "invalid_request", Message: "invalid node request body"})
		return
	}
	item, created, err := h.nodes.AddNode(r.Context(), subscription.CreateNodeRequest{
		Name: *req.Name, Type: *req.Type, Server: *req.Server, Port: *req.Port, Config: req.Config,
	})
	if err != nil {
		h.writeNodeError(w, r, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, newNodeResponse(item))
}

func (h *handler) handleDeleteNode(w http.ResponseWriter, r *http.Request) {
	if h.nodes == nil {
		writeInternalError(w)
		return
	}
	if !h.authorizeWrite(w, r) {
		return
	}
	if err := h.nodes.DeleteNode(r.Context(), chi.URLParam(r, "id")); err != nil {
		h.writeNodeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) handleTestNodeDelay(w http.ResponseWriter, r *http.Request) {
	if h.nodes == nil {
		writeInternalError(w)
		return
	}
	if !h.authorizeWrite(w, r) {
		return
	}
	result, err := h.nodes.TestNodeDelay(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		h.writeNodeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, NodeDelayResponse{
		NodeID: result.NodeID, DelayMs: result.DelayMs,
		TestedAt: result.TestedAt.UTC().Format(time.RFC3339),
	})
}

func decodeNodeWriteRequest(w http.ResponseWriter, r *http.Request) (nodeWriteRequest, error) {
	var req nodeWriteRequest
	body, err := readStrictJSONObject(w, r, 128<<10)
	if err != nil {
		return req, err
	}
	for key, raw := range body {
		switch key {
		case "name":
			var value string
			if err := json.Unmarshal(raw, &value); err != nil {
				return req, err
			}
			req.Name = &value
		case "type":
			var value string
			if err := json.Unmarshal(raw, &value); err != nil {
				return req, err
			}
			req.Type = &value
		case "server":
			var value string
			if err := json.Unmarshal(raw, &value); err != nil {
				return req, err
			}
			req.Server = &value
		case "port":
			var value int
			if err := json.Unmarshal(raw, &value); err != nil {
				return req, err
			}
			req.Port = &value
		case "config":
			var value map[string]any
			if err := json.Unmarshal(raw, &value); err != nil {
				return req, err
			}
			req.Config = value
		default:
			return req, errors.New("unknown field")
		}
	}
	return req, nil
}

func (h *handler) writeNodeError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		if r.Context().Err() != nil {
			return
		}
		writeInternalError(w)
		return
	}
	switch {
	case errors.Is(err, subscription.ErrInvalid):
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "invalid_request", Message: err.Error()})
	case errors.Is(err, subscription.ErrNodeNotFound):
		writeNodeNotFound(w)
	case errors.Is(err, subscription.ErrNodeInUse):
		writeJSON(w, http.StatusConflict, ErrorResponse{Error: "node_in_use", Message: "node is selected by the interface"})
	case errors.Is(err, subscription.ErrNodeManaged):
		writeJSON(w, http.StatusConflict, ErrorResponse{Error: "node_managed", Message: "only manually added nodes can be removed"})
	case errors.Is(err, subscription.ErrCoreNotPrepared):
		writeJSON(w, http.StatusConflict, ErrorResponse{Error: "core_not_prepared", Message: "prepare a verified Mihomo core first"})
	case errors.Is(err, subscription.ErrDelayTimeout):
		writeJSON(w, http.StatusGatewayTimeout, ErrorResponse{Error: "delay_timeout", Message: "node delay check timed out"})
	case errors.Is(err, subscription.ErrDelayUnavailable):
		writeJSON(w, http.StatusBadGateway, ErrorResponse{Error: "delay_unavailable", Message: "node proxy is unavailable"})
	case errors.Is(err, subscription.ErrDelayFailed):
		writeJSON(w, http.StatusBadGateway, ErrorResponse{Error: "delay_failed", Message: "node delay check failed"})
	default:
		writeInternalError(w)
	}
}

func writeNodeNotFound(w http.ResponseWriter) {
	writeJSON(w, http.StatusNotFound, ErrorResponse{Error: "node_not_found", Message: "node was not found"})
}
