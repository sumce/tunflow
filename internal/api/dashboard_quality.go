package api

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/sumce/tunflow/internal/quality"
)

// fillDashboardNodeHealth projects newest non-canceled probe results onto the
// node catalog. Nodes without any completed measurement stay explicitly
// "untested"; a 0/0 pair is never presented as a successful node health check.
func (h *handler) fillDashboardNodeHealth(ctx context.Context, out *DashboardResponse) {
	if h.quality == nil || h.nodes == nil {
		return
	}
	nodes, err := h.nodes.ListNodes(ctx)
	if err != nil || len(nodes) == 0 {
		return
	}
	names := make(map[string]string, len(nodes))
	for _, node := range nodes {
		names[node.ID] = node.Name
	}
	known := make(map[string]bool, len(names))
	for id := range names {
		known[id] = true
	}
	latestByNode := map[string]quality.Task{}
	for _, task := range h.quality.LatestResults() {
		if task.State == quality.StateCanceled {
			continue
		}
		if _, seen := latestByNode[task.NodeID]; seen {
			continue
		}
		latestByNode[task.NodeID] = task
	}
	available, abnormal, untested := 0, 0, 0
	for id := range names {
		task, ok := latestByNode[id]
		switch {
		case !ok:
			untested++
		case task.State == quality.StateSucceeded:
			available++
		case task.State == quality.StateFailed:
			abnormal++
			at := task.UpdatedAt
			if task.FinishedAt != nil {
				at = *task.FinishedAt
			}
			eventType := "node_unreachable"
			if task.Kind == quality.KindSpeed {
				if strings.Contains(task.ErrorCode, "timeout") {
					eventType = "node_probe_timeout"
				} else {
					eventType = "node_probe_failed"
				}
			}
			out.Events = append(out.Events, DashboardEvent{
				ID: "probe:" + task.ID, At: at.UTC().Format(time.RFC3339), Type: eventType, Severity: "error",
				TargetKind: "node", TargetID: task.NodeID, TargetName: names[task.NodeID], Code: task.ErrorCode,
			})
		default:
			untested++
		}
	}
	out.Summary.AvailableNodes = &available
	out.Summary.AbnormalNodes = &abnormal
	out.Summary.UntestedNodes = &untested
	sort.SliceStable(out.Events, func(i, j int) bool { return out.Events[i].At > out.Events[j].At })
	if len(out.Events) > 24 {
		out.Events = out.Events[:24]
	}
}
