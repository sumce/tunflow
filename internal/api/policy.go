package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/sumce/tunflow/internal/interface"
)

type policyService interface {
	Policy(context.Context, string) (iface.PolicyDocument, error)
	EditPolicy(context.Context, string, iface.DraftRequest, bool) (iface.PolicyDocument, error)
	ApplyPolicy(context.Context, string, int64) (iface.PolicyDocument, error)
}

// A repeated JSON key must not turn two outbound connections into silent
// last-writer-wins. Check nested rule objects as well as the top level.
func uniqueKeys(d *json.Decoder, depth int) error {
	if depth > 12 {
		return errors.New("policy too deep")
	}
	token, err := d.Token()
	if err != nil {
		return err
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	keys := map[string]bool{}
	for d.More() {
		if delim == '{' {
			k, err := d.Token()
			if err != nil {
				return err
			}
			key, ok := k.(string)
			if !ok || keys[strings.ToLower(key)] {
				return errors.New("duplicate key")
			}
			keys[strings.ToLower(key)] = true
		}
		if err = uniqueKeys(d, depth+1); err != nil {
			return err
		}
	}
	_, err = d.Token()
	return err
}

func (h *handler) handlePolicy(w http.ResponseWriter, r *http.Request) {
	svc, ok := h.interfaces.(policyService)
	if !ok {
		writeInternalError(w)
		return
	}
	id := chi.URLParam(r, "id")
	var result iface.PolicyDocument
	var err error
	if r.Method == http.MethodGet {
		result, err = svc.Policy(r.Context(), id)
	} else {
		if !h.authorizeWrite(w, r) {
			return
		}
		raw, readErr := io.ReadAll(http.MaxBytesReader(w, r.Body, 256<<10))
		forKeys := json.NewDecoder(bytes.NewReader(raw))
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		apply := strings.HasSuffix(r.URL.Path, "/apply")
		var req iface.DraftRequest
		var version struct {
			Version int64 `json:"version"`
		}
		var dst any = &req
		if apply {
			dst = &version
		}
		if readErr != nil || uniqueKeys(forKeys, 0) != nil || dec.Decode(dst) != nil || dec.Decode(new(any)) != io.EOF || (apply && version.Version <= 0) || (!apply && req.Version <= 0) {
			writeJSON(w, 400, ErrorResponse{Error: "invalid_request", Message: "invalid policy document"})
			return
		}
		if apply {
			result, err = svc.ApplyPolicy(r.Context(), id, version.Version)
		} else {
			result, err = svc.EditPolicy(r.Context(), id, req, r.Method == http.MethodPost)
		}
	}
	if err != nil {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/apply") && h.monitor != nil {
			name := id
			if h.interfaces != nil {
				if item, ok, lookupErr := h.interfaces.Get(r.Context(), id); lookupErr == nil && ok {
					name = item.Name
				}
			}
			code := "apply_failed"
			switch {
			case errors.Is(err, iface.ErrStalePolicy):
				code = "stale_policy"
			case errors.Is(err, iface.ErrInvalidPolicy):
				code = "invalid_policy"
			case errors.Is(err, iface.ErrApplyFailed):
				code = "restored"
			case errors.Is(err, iface.ErrRollbackFailed):
				code = "rollback_failed"
			}
			h.monitor.AddEvent(h.now(), "policy_apply_failed", "error", "interface", id, name, code)
		}
		writeInterfaceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) handleRouteSample(w http.ResponseWriter, r *http.Request) {
	if !h.authorizeWrite(w, r) {
		return
	}
	svc, ok := h.interfaces.(interface {
		TraceRoute(context.Context, string, iface.RouteSample) (iface.RouteResult, error)
	})
	if !ok {
		writeInternalError(w)
		return
	}
	var sample iface.RouteSample
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1024))
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err != nil || uniqueKeys(json.NewDecoder(bytes.NewReader(raw)), 0) != nil || d.Decode(&sample) != nil || d.Decode(new(any)) != io.EOF {
		writeJSON(w, 400, ErrorResponse{Error: "invalid_request", Message: "invalid route sample"})
		return
	}
	result, err := svc.TraceRoute(r.Context(), chi.URLParam(r, "id"), sample)
	if err != nil {
		writeInterfaceError(w, err)
		return
	}
	writeJSON(w, 200, result)
}
