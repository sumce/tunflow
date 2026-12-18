package monitor

import (
	"context"
	"runtime"
	"time"
)

// HostStatus contains only observations that were actually readable. Nil
// pointers and an unavailable host are rendered as "unavailable" by the UI.
type HostStatus struct {
	Available            bool     `json:"available"`
	Hostname             string   `json:"hostname,omitempty"`
	OSName               string   `json:"osName,omitempty"`
	KernelVersion        string   `json:"kernelVersion,omitempty"`
	Arch                 string   `json:"arch,omitempty"`
	UptimeSeconds        *uint64  `json:"uptimeSeconds,omitempty"`
	CPUPercent           *float64 `json:"cpuPercent,omitempty"`
	CPUCount             int      `json:"cpuCount,omitempty"`
	MemoryTotalBytes     *uint64  `json:"memoryTotalBytes,omitempty"`
	MemoryUsedBytes      *uint64  `json:"memoryUsedBytes,omitempty"`
	MemoryAvailableBytes *uint64  `json:"memoryAvailableBytes,omitempty"`
	MemoryPercent        *float64 `json:"memoryPercent,omitempty"`
	Load1                *float64 `json:"load1,omitempty"`
}

type ControllerStatus struct {
	StartedAt     string `json:"startedAt"`
	UptimeSeconds int64  `json:"uptimeSeconds"`
	GoVersion     string `json:"goVersion"`
	Goroutines    int    `json:"goroutines"`
	AllocBytes    uint64 `json:"allocBytes"`
	SysBytes      uint64 `json:"sysBytes"`
}

type SystemStatus struct {
	CollectedAt time.Time        `json:"collectedAt"`
	Host        HostStatus       `json:"host"`
	Controller  ControllerStatus `json:"controller"`
}

// hostSample is the platform-specific previous CPU counter snapshot.
type hostSample struct {
	total uint64
	idle  uint64
}

// System returns real host and controller resource observations. Platforms
// without host collectors return available:false rather than invented zeroes.
func (s *Service) System(_ context.Context) SystemStatus {
	now := s.now()
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	out := SystemStatus{
		CollectedAt: now.UTC(),
		Controller: ControllerStatus{
			StartedAt:     s.startedAt.Format(time.RFC3339),
			UptimeSeconds: max(0, int64(now.Sub(s.startedAt).Seconds())),
			GoVersion:     runtime.Version(),
			Goroutines:    runtime.NumGoroutine(),
			AllocBytes:    mem.Alloc,
			SysBytes:      mem.Sys,
		},
	}
	s.mu.Lock()
	host, prev := collectHost(s.systemPrev, now)
	s.systemPrev = prev
	s.mu.Unlock()
	out.Host = host
	return out
}
