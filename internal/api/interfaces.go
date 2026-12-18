package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/sumce/tunflow/internal/interface"
)

// InterfaceService is implemented by iface.Manager.
type InterfaceService interface {
	List(ctx context.Context) ([]iface.Interface, error)
	Get(ctx context.Context, id string) (iface.Interface, bool, error)
	Create(ctx context.Context, req iface.CreateRequest) (iface.Interface, error)
	Update(ctx context.Context, id string, req iface.UpdateRequest) (iface.Interface, error)
	Delete(ctx context.Context, id string) error
	Start(ctx context.Context, id string) (iface.Interface, error)
	Stop(ctx context.Context, id string) (iface.Interface, error)
	Restart(ctx context.Context, id string) (iface.Interface, error)
	Diagnose(ctx context.Context, id string) (iface.Diagnostics, error)
	Runtime(ctx context.Context) (iface.RuntimeStatus, error)
	PrepareCore(ctx context.Context, version string) (iface.RuntimeStatus, error)
}

type InterfaceResponse struct {
	ConfiguredIPv4 string `json:"configuredIPv4,omitempty"`
	TunIPv4        string `json:"tunIPv4,omitempty"`
	TunIPv6        string `json:"tunIPv6,omitempty"`
	TunMTU         int    `json:"tunMTU,omitempty"`
	NetifdProtocol string `json:"netifdProtocol,omitempty"`
	LogicalName    string `json:"logicalName,omitempty"`
	Revision       int64  `json:"revision"`
	RuleCount      int    `json:"ruleCount"`
	ID             string `json:"id"`
	Name           string `json:"name"`
	SourceIP       string `json:"sourceIp"`
	ExitMode       string `json:"exitMode"`
	NodeID         string `json:"nodeId"`
	NodeName       string `json:"nodeName"`
	Socks5Host     string `json:"socks5Host"`
	Socks5Port     int    `json:"socks5Port"`
	HasCredentials bool   `json:"hasCredentials"`
	State          string `json:"state"`
	LastError      string `json:"lastError"`
	CoreVersion    string `json:"coreVersion"`
	Device         string `json:"device"`
	CreatedAt      string `json:"createdAt"`
	UpdatedAt      string `json:"updatedAt"`
}

type InterfaceListResponse struct {
	Interfaces []InterfaceResponse `json:"interfaces"`
}

type RuntimeStatusResponse struct {
	Ready             bool   `json:"ready"`
	Version           string `json:"version"`
	Arch              string `json:"arch"`
	Running           bool   `json:"running"`
	RunningInterfaces int    `json:"runningInterfaces"`
	RunningVersion    string `json:"runningVersion"`
}

type interfaceWriteRequest struct {
	TunIPv4        *string `json:"tunIPv4"`
	Name           *string `json:"name"`
	SourceIP       *string `json:"sourceIp"`
	ExitMode       *string `json:"exitMode"`
	NodeID         *string `json:"nodeId"`
	Socks5Host     *string `json:"socks5Host"`
	Socks5Port     *int    `json:"socks5Port"`
	Socks5Username *string `json:"socks5Username"`
	Socks5Password *string `json:"socks5Password"`
}

type prepareRuntimeRequest struct {
	Version *string `json:"version"`
}

func newInterfaceResponse(item iface.Interface) InterfaceResponse {
	return InterfaceResponse{
		ConfiguredIPv4: item.ConfiguredIPv4, TunIPv4: item.TunIPv4, TunIPv6: item.TunIPv6, TunMTU: item.TunMTU, NetifdProtocol: item.NetifdProtocol,
		ID: item.ID, Name: item.Name, SourceIP: item.SourceIP, LogicalName: item.LogicalName, Revision: item.Revision, RuleCount: item.RuleCount,
		ExitMode: item.ExitMode, NodeID: item.NodeID, NodeName: item.NodeName,
		Socks5Host: item.Socks5Host, Socks5Port: item.Socks5Port,
		HasCredentials: item.HasCredentials, State: item.State,
		LastError: item.LastError, CoreVersion: item.CoreVersion,
		Device: item.Device, CreatedAt: item.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt: item.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

func (h *handler) newInterfaceResponse(ctx context.Context, item iface.Interface) InterfaceResponse {
	if item.ExitMode == iface.ExitModeNode && item.NodeName == "" {
		if fresh, ok, err := h.interfaces.Get(ctx, item.ID); err == nil && ok {
			item = fresh
		}
	}
	return newInterfaceResponse(item)
}

func (h *handler) handleListInterfaces(w http.ResponseWriter, r *http.Request) {
	if h.interfaces == nil {
		writeInternalError(w)
		return
	}
	items, err := h.interfaces.List(r.Context())
	if err != nil {
		writeInterfaceError(w, err)
		return
	}
	response := InterfaceListResponse{Interfaces: make([]InterfaceResponse, 0, len(items))}
	for _, item := range items {
		response.Interfaces = append(response.Interfaces, h.newInterfaceResponse(r.Context(), item))
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *handler) handleGetInterface(w http.ResponseWriter, r *http.Request) {
	if h.interfaces == nil {
		writeInternalError(w)
		return
	}
	item, ok, err := h.interfaces.Get(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeInterfaceError(w, err)
		return
	}
	if !ok {
		writeInterfaceNotFound(w)
		return
	}
	writeJSON(w, http.StatusOK, h.newInterfaceResponse(r.Context(), item))
}

func (h *handler) handleCreateInterface(w http.ResponseWriter, r *http.Request) {
	if h.interfaces == nil {
		writeInternalError(w)
		return
	}
	if !h.authorizeWrite(w, r) {
		return
	}
	req, err := decodeInterfaceWriteRequest(w, r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "invalid_request", Message: "invalid interface request body"})
		return
	}
	if req.Name == nil {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "invalid_request", Message: "name is required"})
		return
	}
	item, err := h.interfaces.Create(r.Context(), iface.CreateRequest{
		TunIPv4: valueOrEmpty(req.TunIPv4),
		Name:    *req.Name, SourceIP: valueOrEmpty(req.SourceIP), ExitMode: valueOrEmpty(req.ExitMode), NodeID: valueOrEmpty(req.NodeID),
		Socks5Host: valueOrEmpty(req.Socks5Host), Socks5Port: valueOrInt(req.Socks5Port),
		Socks5Username: valueOrEmpty(req.Socks5Username), Socks5Password: valueOrEmpty(req.Socks5Password),
	})
	if err != nil {
		writeInterfaceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, h.newInterfaceResponse(r.Context(), item))
}

func (h *handler) handleUpdateInterface(w http.ResponseWriter, r *http.Request) {
	if h.interfaces == nil {
		writeInternalError(w)
		return
	}
	if !h.authorizeWrite(w, r) {
		return
	}
	req, err := decodeInterfaceWriteRequest(w, r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "invalid_request", Message: "invalid interface request body"})
		return
	}
	if req.TunIPv4 != nil {
		writeJSON(w, 400, ErrorResponse{Error: "invalid_request", Message: "TUN address can only be selected during creation"})
		return
	}
	if req.Name == nil || req.SourceIP == nil {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "invalid_request", Message: "name, sourceIp and an exit configuration are required"})
		return
	}
	item, err := h.interfaces.Update(r.Context(), chi.URLParam(r, "id"), iface.UpdateRequest{
		Name: *req.Name, SourceIP: *req.SourceIP, ExitMode: valueOrEmpty(req.ExitMode), NodeID: valueOrEmpty(req.NodeID),
		Socks5Host: valueOrEmpty(req.Socks5Host), Socks5Port: valueOrInt(req.Socks5Port),
		Socks5Username: valueOrEmpty(req.Socks5Username), Socks5Password: valueOrEmpty(req.Socks5Password),
	})
	if err != nil {
		writeInterfaceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, h.newInterfaceResponse(r.Context(), item))
}

func (h *handler) handleDeleteInterface(w http.ResponseWriter, r *http.Request) {
	if h.interfaces == nil {
		writeInternalError(w)
		return
	}
	if !h.authorizeWrite(w, r) {
		return
	}
	if err := h.interfaces.Delete(r.Context(), chi.URLParam(r, "id")); err != nil {
		writeInterfaceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) handleStartInterface(w http.ResponseWriter, r *http.Request) {
	if h.interfaces == nil {
		writeInternalError(w)
		return
	}
	if !h.authorizeWrite(w, r) {
		return
	}
	item, err := h.interfaces.Start(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeInterfaceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, h.newInterfaceResponse(r.Context(), item))
}

func (h *handler) handleStopInterface(w http.ResponseWriter, r *http.Request) {
	if h.interfaces == nil {
		writeInternalError(w)
		return
	}
	if !h.authorizeWrite(w, r) {
		return
	}
	item, err := h.interfaces.Stop(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeInterfaceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, h.newInterfaceResponse(r.Context(), item))
}

func (h *handler) handleRestartInterface(w http.ResponseWriter, r *http.Request) {
	if h.interfaces == nil {
		writeInternalError(w)
		return
	}
	if !h.authorizeWrite(w, r) {
		return
	}
	item, err := h.interfaces.Restart(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeInterfaceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, h.newInterfaceResponse(r.Context(), item))
}

func (h *handler) handleDiagnoseInterface(w http.ResponseWriter, r *http.Request) {
	if h.interfaces == nil {
		writeInternalError(w)
		return
	}
	diagnostics, err := h.interfaces.Diagnose(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeInterfaceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, diagnostics)
}

func (h *handler) handleGetRuntime(w http.ResponseWriter, r *http.Request) {
	if h.interfaces == nil {
		writeInternalError(w)
		return
	}
	status, err := h.interfaces.Runtime(r.Context())
	if err != nil {
		writeInterfaceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, RuntimeStatusResponse(status))
}

func (h *handler) handlePrepareRuntime(w http.ResponseWriter, r *http.Request) {
	if h.interfaces == nil {
		writeInternalError(w)
		return
	}
	if !h.authorizeWrite(w, r) {
		return
	}
	version, err := decodePrepareRuntimeRequest(w, r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "invalid_request", Message: "invalid runtime prepare body"})
		return
	}
	status, err := h.interfaces.PrepareCore(r.Context(), version)
	if err != nil {
		writeInterfaceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, RuntimeStatusResponse(status))
}

func writeInterfaceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, iface.ErrInvalidAddress):
		writeJSON(w, 400, ErrorResponse{Error: "invalid_tun_address", Message: "choose a /30 first host in 198.18.0.0/15 after the reserved first subnet"})
	case errors.Is(err, iface.ErrAddressInUse):
		writeJSON(w, 409, ErrorResponse{Error: "tun_address_in_use", Message: "TUN address overlaps a local or reserved subnet"})
	case errors.Is(err, iface.ErrIsolationChange):
		writeJSON(w, 409, ErrorResponse{Error: "isolation_change", Message: "stop the interface before changing engine mode"})
	case errors.Is(err, iface.ErrStalePolicy):
		writeJSON(w, 409, ErrorResponse{Error: "stale_policy", Message: "the saved draft has changed"})
	case errors.Is(err, iface.ErrNativeNotReady):
		writeJSON(w, 409, ErrorResponse{Error: "native_not_ready", Message: "check the TUN device, UCI and netifd status"})
	case errors.Is(err, iface.ErrInvalidPolicy):
		writeJSON(w, 409, ErrorResponse{Error: "invalid_policy", Message: "validate and apply a complete policy first"})
	case errors.Is(err, iface.ErrInvalid):
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "invalid_request", Message: err.Error()})
	case errors.Is(err, iface.ErrNotFound):
		writeInterfaceNotFound(w)
	case errors.Is(err, iface.ErrExists):
		writeJSON(w, http.StatusConflict, ErrorResponse{Error: "interface_exists", Message: "interface name or legacy binding already exists"})
	case errors.Is(err, iface.ErrCoreNotReady):
		writeJSON(w, http.StatusConflict, ErrorResponse{Error: "core_not_prepared", Message: "prepare a verified Mihomo core first"})
	case errors.Is(err, iface.ErrExitUnavailable):
		writeJSON(w, http.StatusConflict, ErrorResponse{Error: "exit_unavailable", Message: "candidate exit failed preflight, current configuration unchanged"})
	case errors.Is(err, iface.ErrApplyFailed):
		writeJSON(w, http.StatusConflict, ErrorResponse{Error: "apply_failed_restored", Message: "new configuration failed; previous configuration was restored"})
	case errors.Is(err, iface.ErrRollbackFailed):
		writeJSON(w, http.StatusInternalServerError, ErrorResponse{Error: "rollback_failed", Message: "previous configuration could not be restored; the interface is not running"})
	default:
		writeInternalError(w)
	}
}

func writeInterfaceNotFound(w http.ResponseWriter) {
	writeJSON(w, http.StatusNotFound, ErrorResponse{Error: "interface_not_found", Message: "interface was not found"})
}

func valueOrEmpty(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func valueOrInt(value *int) int {
	if value == nil {
		return 0
	}
	return *value
}

func decodeInterfaceWriteRequest(w http.ResponseWriter, r *http.Request) (interfaceWriteRequest, error) {
	var req interfaceWriteRequest
	body, err := readStrictJSONObject(w, r, 16<<10)
	if err != nil {
		return req, err
	}
	seen := make(map[string]bool)
	for key, raw := range body {
		if seen[key] {
			return req, errors.New("duplicate field")
		}
		seen[key] = true
		switch key {
		case "name":
			var value string
			if err := json.Unmarshal(raw, &value); err != nil {
				return req, err
			}
			req.Name = &value
		case "tunIPv4":
			if err := json.Unmarshal(raw, &req.TunIPv4); err != nil || req.TunIPv4 == nil {
				return req, errors.New("invalid TUN address")
			}
		case "sourceIp":
			var value string
			if err := json.Unmarshal(raw, &value); err != nil {
				return req, err
			}
			req.SourceIP = &value
		case "exitMode":
			var value string
			if err := json.Unmarshal(raw, &value); err != nil {
				return req, err
			}
			req.ExitMode = &value
		case "nodeId":
			var value string
			if err := json.Unmarshal(raw, &value); err != nil {
				return req, err
			}
			req.NodeID = &value
		case "socks5Host":
			var value string
			if err := json.Unmarshal(raw, &value); err != nil {
				return req, err
			}
			req.Socks5Host = &value
		case "socks5Port":
			var value int
			if err := json.Unmarshal(raw, &value); err != nil {
				return req, err
			}
			req.Socks5Port = &value
		case "socks5Username":
			var value string
			if err := json.Unmarshal(raw, &value); err != nil {
				return req, err
			}
			req.Socks5Username = &value
		case "socks5Password":
			var value string
			if err := json.Unmarshal(raw, &value); err != nil {
				return req, err
			}
			req.Socks5Password = &value
		default:
			return req, errors.New("unknown field")
		}
	}
	return req, nil
}

func decodePrepareRuntimeRequest(w http.ResponseWriter, r *http.Request) (string, error) {
	body, err := readStrictJSONObject(w, r, 4<<10)
	if err != nil {
		return "", err
	}
	var version string
	for key, raw := range body {
		if key != "version" {
			return "", errors.New("unknown field")
		}
		if err := json.Unmarshal(raw, &version); err != nil {
			return "", err
		}
	}
	return version, nil
}

// readStrictJSONObject reads a small JSON object without duplicates or trailing
// values. Using RawMessage preserves duplicate detection before typed decoding.
func readStrictJSONObject(w http.ResponseWriter, r *http.Request, limit int64) (map[string]json.RawMessage, error) {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	decoder := json.NewDecoder(r.Body)
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	if delim, ok := token.(json.Delim); !ok || delim != '{' {
		return nil, errors.New("request body must be a JSON object")
	}
	result := make(map[string]json.RawMessage)
	for decoder.More() {
		keyToken, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		key, ok := keyToken.(string)
		if !ok {
			return nil, errors.New("invalid object key")
		}
		if _, exists := result[key]; exists {
			return nil, errors.New("duplicate field")
		}
		var raw json.RawMessage
		if err := decoder.Decode(&raw); err != nil {
			return nil, err
		}
		result[key] = raw
	}
	if _, err := decoder.Token(); err != nil {
		return nil, err
	}
	if decoder.More() {
		return nil, errors.New("trailing JSON values")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, errors.New("trailing JSON values")
	}
	return result, nil
}

func (h *handler) interfaceServiceOrError(w http.ResponseWriter) bool {
	if h.interfaces == nil {
		writeInternalError(w)
		return false
	}
	return true
}
