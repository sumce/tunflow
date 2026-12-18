package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os/exec"
	"time"

	"github.com/sumce/tunflow/internal/monitor"
)

// MihomoStatusResponse is the dashboard-safe projection of the core runtime.
// Raw process details, secrets and filesystem paths stay out of the API.
type MihomoStatusResponse struct {
	Available         bool   `json:"available"`
	Ready             bool   `json:"ready"`
	Version           string `json:"version,omitempty"`
	Running           bool   `json:"running"`
	RunningInterfaces int    `json:"runningInterfaces"`
	RunningVersion    string `json:"runningVersion,omitempty"`
}

// NetifdStatusResponse reports whether the live OpenWrt netifd has registered
// the optional tunflow protocol handler. A missing ubus (development hosts)
// is "probed:false", never a fabricated compatibility-mode result.
type NetifdStatusResponse struct {
	Probed            bool `json:"probed"`
	Loaded            bool `json:"loaded"`
	CompatibilityMode bool `json:"compatibilityMode"`
}

type SystemStatusResponse struct {
	CollectedAt time.Time                `json:"collectedAt"`
	Host        monitor.HostStatus       `json:"host"`
	Controller  monitor.ControllerStatus `json:"controller"`
	Mihomo      MihomoStatusResponse     `json:"mihomo"`
	Netifd      NetifdStatusResponse     `json:"netifd"`
}

func (h *handler) handleSystemStatus(w http.ResponseWriter, r *http.Request) {
	if h.monitor == nil {
		writeJSON(w, http.StatusServiceUnavailable, ErrorResponse{Error: "monitor_unavailable", Message: "system monitor is unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, h.systemStatus(r.Context()))
}

func (h *handler) systemStatus(ctx context.Context) SystemStatusResponse {
	status := h.monitor.System(ctx)
	out := SystemStatusResponse{CollectedAt: status.CollectedAt, Host: status.Host, Controller: status.Controller}
	if h.interfaces != nil {
		if runtime, err := h.interfaces.Runtime(ctx); err == nil {
			out.Mihomo = MihomoStatusResponse{Available: true, Ready: runtime.Ready, Version: runtime.Version, Running: runtime.Running, RunningInterfaces: runtime.RunningInterfaces, RunningVersion: runtime.RunningVersion}
		}
	}
	out.Netifd = readNetifdStatus(ctx)
	return out
}

// readNetifdStatus runs only the read-only ubus query. It never reloads
// network configuration and never treats a missing handler as ready.
func readNetifdStatus(parent context.Context) NetifdStatusResponse {
	ctx, cancel := context.WithTimeout(parent, 1500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ubus", "call", "network", "get_proto_handlers").Output()
	if err != nil {
		return NetifdStatusResponse{}
	}
	var handlers map[string]struct {
		NoTask   bool              `json:"no_task"`
		Validate map[string]string `json:"validate"`
	}
	if json.Unmarshal(out, &handlers) != nil || len(handlers) == 0 {
		return NetifdStatusResponse{}
	}
	handler, ok := handlers["tunflow"]
	loaded := ok && handler.NoTask && handler.Validate["tunflow_id"] == "string"
	return NetifdStatusResponse{Probed: true, Loaded: loaded, CompatibilityMode: !loaded}
}
