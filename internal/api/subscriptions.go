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

// SubscriptionService is implemented by subscription.Manager.
type SubscriptionService interface {
	List(ctx context.Context) ([]subscription.Subscription, error)
	Get(ctx context.Context, id string) (subscription.Subscription, bool, error)
	Create(ctx context.Context, req subscription.CreateSubscriptionRequest) (subscription.Subscription, error)
	Update(ctx context.Context, id string, req subscription.UpdateSubscriptionRequest) (subscription.Subscription, error)
	Delete(ctx context.Context, id string) error
	Refresh(ctx context.Context, id string) (subscription.Subscription, error)
}

type SubscriptionResponse struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Kind          string `json:"kind"`
	SourceHost    string `json:"sourceHost"`
	Status        string `json:"status"`
	LastError     string `json:"lastError"`
	LastAttemptAt string `json:"lastAttemptAt"`
	LastSuccessAt string `json:"lastSuccessAt"`
	NodeCount     int    `json:"nodeCount"`
	SkippedCount  int    `json:"skippedCount"`
	CreatedAt     string `json:"createdAt"`
	UpdatedAt     string `json:"updatedAt"`
}

type SubscriptionListResponse struct {
	Subscriptions []SubscriptionResponse `json:"subscriptions"`
}

type subscriptionWriteRequest struct {
	Name    *string `json:"name"`
	Kind    *string `json:"kind"`
	URL     *string `json:"url"`
	Content *string `json:"content"`
}

func newSubscriptionResponse(item subscription.Subscription) SubscriptionResponse {
	return SubscriptionResponse{
		ID: item.ID, Name: item.Name, Kind: item.Kind, SourceHost: item.SourceHost,
		Status: item.Status, LastError: item.LastError,
		LastAttemptAt: item.LastAttemptAt, LastSuccessAt: item.LastSuccessAt,
		NodeCount: item.NodeCount, SkippedCount: item.SkippedCount,
		CreatedAt: item.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt: item.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

func (h *handler) handleListSubscriptions(w http.ResponseWriter, r *http.Request) {
	if h.subscriptions == nil {
		writeInternalError(w)
		return
	}
	items, err := h.subscriptions.List(r.Context())
	if err != nil {
		h.writeSubscriptionError(w, r, err)
		return
	}
	response := SubscriptionListResponse{Subscriptions: make([]SubscriptionResponse, 0, len(items))}
	for _, item := range items {
		response.Subscriptions = append(response.Subscriptions, newSubscriptionResponse(item))
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *handler) handleGetSubscription(w http.ResponseWriter, r *http.Request) {
	if h.subscriptions == nil {
		writeInternalError(w)
		return
	}
	item, ok, err := h.subscriptions.Get(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		h.writeSubscriptionError(w, r, err)
		return
	}
	if !ok {
		writeSubscriptionNotFound(w)
		return
	}
	writeJSON(w, http.StatusOK, newSubscriptionResponse(item))
}

func (h *handler) handleCreateSubscription(w http.ResponseWriter, r *http.Request) {
	if h.subscriptions == nil {
		writeInternalError(w)
		return
	}
	if !h.authorizeWrite(w, r) {
		return
	}
	req, err := decodeSubscriptionWriteRequest(w, r, true)
	if err != nil || req.Name == nil {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "invalid_request", Message: "invalid subscription request body"})
		return
	}
	item, err := h.subscriptions.Create(r.Context(), subscription.CreateSubscriptionRequest{
		Name: *req.Name, Kind: valueOrEmpty(req.Kind), URL: valueOrEmpty(req.URL), Content: valueOrEmpty(req.Content),
	})
	if err != nil {
		h.writeSubscriptionError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, newSubscriptionResponse(item))
}

func (h *handler) handleUpdateSubscription(w http.ResponseWriter, r *http.Request) {
	if h.subscriptions == nil {
		writeInternalError(w)
		return
	}
	if !h.authorizeWrite(w, r) {
		return
	}
	req, err := decodeSubscriptionWriteRequest(w, r, false)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "invalid_request", Message: "invalid subscription request body"})
		return
	}
	item, err := h.subscriptions.Update(r.Context(), chi.URLParam(r, "id"), subscription.UpdateSubscriptionRequest{
		Name: req.Name, URL: req.URL, Content: req.Content,
	})
	if err != nil {
		h.writeSubscriptionError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newSubscriptionResponse(item))
}

func (h *handler) handleDeleteSubscription(w http.ResponseWriter, r *http.Request) {
	if h.subscriptions == nil {
		writeInternalError(w)
		return
	}
	if !h.authorizeWrite(w, r) {
		return
	}
	if err := h.subscriptions.Delete(r.Context(), chi.URLParam(r, "id")); err != nil {
		h.writeSubscriptionError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) handleRefreshSubscription(w http.ResponseWriter, r *http.Request) {
	if h.subscriptions == nil {
		writeInternalError(w)
		return
	}
	if !h.authorizeWrite(w, r) {
		return
	}
	item, err := h.subscriptions.Refresh(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		h.writeSubscriptionError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newSubscriptionResponse(item))
}

func decodeSubscriptionWriteRequest(w http.ResponseWriter, r *http.Request, allowKind bool) (subscriptionWriteRequest, error) {
	var req subscriptionWriteRequest
	body, err := readStrictJSONObject(w, r, subscription.MaxSubscriptionBytes+(64<<10))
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
		case "kind":
			if !allowKind {
				return req, errors.New("kind cannot be changed")
			}
			var value string
			if err := json.Unmarshal(raw, &value); err != nil {
				return req, err
			}
			req.Kind = &value
		case "url":
			var value string
			if err := json.Unmarshal(raw, &value); err != nil {
				return req, err
			}
			req.URL = &value
		case "content":
			var value string
			if err := json.Unmarshal(raw, &value); err != nil {
				return req, err
			}
			req.Content = &value
		default:
			return req, errors.New("unknown field")
		}
	}
	return req, nil
}

func (h *handler) writeSubscriptionError(w http.ResponseWriter, r *http.Request, err error) {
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
	case errors.Is(err, subscription.ErrSubscriptionNotFound):
		writeSubscriptionNotFound(w)
	case errors.Is(err, subscription.ErrSubscriptionInUse):
		writeJSON(w, http.StatusConflict, ErrorResponse{Error: "subscription_in_use", Message: "a node from this subscription is selected by the interface"})
	case errors.Is(err, subscription.ErrFetchFailed), errors.Is(err, subscription.ErrParseFailed):
		writeJSON(w, http.StatusBadGateway, ErrorResponse{Error: "subscription_refresh_failed", Message: "subscription could not be refreshed; previously valid nodes were retained"})
	default:
		writeInternalError(w)
	}
}

func writeSubscriptionNotFound(w http.ResponseWriter) {
	writeJSON(w, http.StatusNotFound, ErrorResponse{Error: "subscription_not_found", Message: "subscription was not found"})
}
