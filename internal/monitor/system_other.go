//go:build !linux

package monitor

import (
	"runtime"
	"time"
)

// Host CPU and memory counters are read from Linux procfs on OpenWrt.
// Development builds on other systems still expose real controller memory and
// uptime, while host observations remain explicitly unavailable.
func collectHost(_ *hostSample, _ time.Time) (HostStatus, *hostSample) {
	return HostStatus{Available: false, Arch: runtime.GOARCH}, nil
}
