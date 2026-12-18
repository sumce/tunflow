package api

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/sumce/tunflow/internal/interface"
	"github.com/sumce/tunflow/internal/monitor"
)

// DashboardSummary combines real, bounded observations. Pointer values are
// null when no observation exists; the WebUI must render them as unavailable,
// never as a zero produced from missing data.
type DashboardSummary struct {
	UploadBytesPerSec   *float64 `json:"uploadBytesPerSec"`
	DownloadBytesPerSec *float64 `json:"downloadBytesPerSec"`
	TodayUploadBytes    uint64   `json:"todayUploadBytes"`
	TodayDownloadBytes  uint64   `json:"todayDownloadBytes"`
	TotalUploadBytes    uint64   `json:"totalUploadBytes"`
	TotalDownloadBytes  uint64   `json:"totalDownloadBytes"`
	Connections         *int     `json:"connections"`
	ActiveInterfaces    int      `json:"activeInterfaces"`
	TotalInterfaces     int      `json:"totalInterfaces"`
	AvailableNodes      *int     `json:"availableNodes"`
	AbnormalNodes       *int     `json:"abnormalNodes"`
	UntestedNodes       *int     `json:"untestedNodes"`
}

type DashboardInterface struct {
	InterfaceResponse
	UploadBytesPerSec   *float64        `json:"uploadBytesPerSec"`
	DownloadBytesPerSec *float64        `json:"downloadBytesPerSec"`
	Connections         *iface.Activity `json:"connections"`
	UptimeSeconds       *int64          `json:"uptimeSeconds,omitempty"`
	RunningSince        string          `json:"runningSince,omitempty"`
	CurrentExit         string          `json:"currentExit,omitempty"`
	CurrentExitID       string          `json:"currentExitId,omitempty"`
}

type DashboardEvent struct {
	ID         string `json:"id"`
	At         string `json:"at"`
	Type       string `json:"type"`
	Severity   string `json:"severity"`
	TargetKind string `json:"targetKind"`
	TargetID   string `json:"targetId,omitempty"`
	TargetName string `json:"targetName,omitempty"`
	Code       string `json:"code,omitempty"`
}

type DashboardResponse struct {
	GeneratedAt time.Time            `json:"generatedAt"`
	Range       string               `json:"range"`
	Summary     DashboardSummary     `json:"summary"`
	Traffic     monitor.Series       `json:"traffic"`
	Interfaces  []DashboardInterface `json:"interfaces"`
	System      SystemStatusResponse `json:"system"`
	Events      []DashboardEvent     `json:"events"`
}

func (h *handler) handleDashboard(w http.ResponseWriter, r *http.Request) {
	if h.monitor == nil {
		writeJSON(w, http.StatusServiceUnavailable, ErrorResponse{Error: "monitor_unavailable", Message: "dashboard monitor is unavailable"})
		return
	}
	rangeName := r.URL.Query().Get("range")
	if rangeName == "" {
		rangeName = "1m"
	}
	switch rangeName {
	case "1m", "5m", "1h", "24h":
	default:
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "invalid_range", Message: "range must be one of 1m, 5m, 1h, 24h"})
		return
	}
	interfaceID := r.URL.Query().Get("interface")
	if interfaceID == "" {
		interfaceID = "all"
	}
	if interfaceID != "all" && !validInterfaceID(interfaceID) {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "invalid_interface", Message: "interface must be all or a valid interface ID"})
		return
	}
	items, err := h.interfaces.List(r.Context())
	if err != nil {
		writeInterfaceError(w, err)
		return
	}
	now := h.now().UTC()
	usage := h.monitor.Usage()
	out := DashboardResponse{
		GeneratedAt: now,
		Range:       rangeName,
		Summary: DashboardSummary{
			UploadBytesPerSec: usage.UploadBytesPerSec, DownloadBytesPerSec: usage.DownloadBytesPerSec,
			TodayUploadBytes: usage.TodayUploadBytes, TodayDownloadBytes: usage.TodayDownloadBytes,
			TotalUploadBytes: usage.TotalUploadBytes, TotalDownloadBytes: usage.TotalDownloadBytes,
			Connections: usage.Connections, TotalInterfaces: len(items),
		},
		Traffic:    h.monitor.Series(rangeName, interfaceID),
		Interfaces: make([]DashboardInterface, 0, len(items)),
		System:     h.systemStatus(r.Context()),
		Events:     h.dashboardEvents(r.Context(), items, now),
	}
	live := h.monitor.InterfaceTraffic()
	for _, item := range items {
		if item.State == iface.StateRunning {
			out.Summary.ActiveInterfaces++
		}
		row := DashboardInterface{InterfaceResponse: h.newInterfaceResponse(r.Context(), item)}
		if t, ok := live[item.ID]; ok {
			row.UploadBytesPerSec, row.DownloadBytesPerSec, row.Connections = t.UploadBytesPerSec, t.DownloadBytesPerSec, t.Connections
			row.RunningSince = t.RunningSince
			if item.State == iface.StateRunning && t.RunningSince != "" {
				if since, err := time.Parse(time.RFC3339, t.RunningSince); err == nil {
					seconds := max(0, int64(now.Sub(since).Seconds()))
					row.UptimeSeconds = &seconds
				}
			}
		}
		row.CurrentExit, row.CurrentExitID = h.currentExitLabel(r.Context(), item)
		out.Interfaces = append(out.Interfaces, row)
	}
	// Dashboard node health is filled by the quality service integration when
	// present. Data remains null when no node probe history exists.
	h.fillDashboardNodeHealth(r.Context(), &out)
	writeJSON(w, http.StatusOK, out)
}

func validInterfaceID(id string) bool {
	if len(id) != 19 || !strings.HasPrefix(id, "if_") {
		return false
	}
	for _, c := range id[3:] {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

type policyReader interface {
	Policy(context.Context, string) (iface.PolicyDocument, error)
}

// currentExitLabel names the applied default target. For a live selection
// group it also names the member currently selected by the engine. It never
// presents a draft target as the running exit.
func (h *handler) currentExitLabel(ctx context.Context, item iface.Interface) (string, string) {
	switch item.ExitMode {
	case iface.ExitModeNode:
		name := item.NodeName
		if name == "" && h.nodes != nil && item.NodeID != "" {
			if node, ok, err := h.nodes.GetNode(ctx, item.NodeID); err == nil && ok {
				name = node.Name
			}
		}
		return name, item.NodeID
	case iface.ExitModeSocks5:
		return fmt.Sprintf("%s:%d", item.Socks5Host, item.Socks5Port), ""
	case iface.ExitModePolicy:
		svc, ok := h.interfaces.(policyReader)
		if !ok {
			return "", ""
		}
		doc, err := svc.Policy(ctx, item.ID)
		if err != nil || doc.Applied == nil {
			return "", ""
		}
		target := doc.Applied.DefaultNodeID
		if target == "action:direct" {
			return "DIRECT", target
		}
		if target == "action:reject" {
			return "REJECT", target
		}
		if target == "action:original" {
			return "ORIGINAL", target
		}
		if group, ok := doc.Applied.Group(target); ok {
			label := group.Name
			for _, status := range doc.Status {
				if status.ID != target || status.Current == "" {
					continue
				}
				if h.nodes != nil {
					if node, found, err := h.nodes.GetNode(ctx, status.Current); err == nil && found {
						label += " \u00b7 " + node.Name
					}
				}
				break
			}
			return label, target
		}
		if chain, ok := doc.Applied.Chain(target); ok {
			return chain.Name, target
		}
		if h.nodes != nil {
			if node, found, err := h.nodes.GetNode(ctx, target); err == nil && found {
				return node.Name, target
			}
		}
		return target, target
	default:
		return "", ""
	}
}

func (h *handler) dashboardEvents(ctx context.Context, items []iface.Interface, now time.Time) []DashboardEvent {
	out := make([]DashboardEvent, 0, 16)
	for _, item := range items {
		if item.State == iface.StateError || item.LastError != "" {
			out = append(out, DashboardEvent{
				ID: "interface:" + item.ID, At: item.UpdatedAt.UTC().Format(time.RFC3339), Type: "interface_error", Severity: "error",
				TargetKind: "interface", TargetID: item.ID, TargetName: item.Name, Code: "interface_error",
			})
		}
	}
	if h.subscriptions != nil {
		if subs, err := h.subscriptions.List(ctx); err == nil {
			for _, sub := range subs {
				if sub.Status == "error" {
					at := sub.UpdatedAt
					if t, err := time.Parse(time.RFC3339Nano, sub.LastAttemptAt); err == nil {
						at = t
					}
					out = append(out, DashboardEvent{
						ID: "subscription:" + sub.ID, At: at.UTC().Format(time.RFC3339), Type: "subscription_error", Severity: "error",
						TargetKind: "subscription", TargetID: sub.ID, TargetName: sub.Name, Code: "refresh_failed",
					})
				}
			}
		}
	}
	for _, event := range h.monitor.Events(now.Add(-24 * time.Hour)) {
		out = append(out, DashboardEvent{
			ID: fmt.Sprintf("event:%d", event.ID), At: event.At.UTC().Format(time.RFC3339), Type: event.Type, Severity: event.Severity,
			TargetKind: event.TargetKind, TargetID: event.TargetID, TargetName: event.TargetName, Code: event.Code,
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At > out[j].At })
	if len(out) > 24 {
		out = out[:24]
	}
	return out
}
