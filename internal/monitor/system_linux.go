//go:build linux

package monitor

import (
	"bufio"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
)

func collectHost(prev *hostSample, _ time.Time) (HostStatus, *hostSample) {
	out := HostStatus{Arch: runtime.GOARCH}
	observed := false
	if hostname, err := os.Hostname(); err == nil {
		out.Hostname = hostname
	}
	if raw, err := os.ReadFile("/etc/os-release"); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			if value, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
				out.OSName = strings.Trim(strings.TrimSpace(value), `"'`)
				break
			}
		}
	}
	if raw, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		out.KernelVersion = strings.TrimSpace(string(raw))
		observed = true
	}
	if raw, err := os.ReadFile("/proc/uptime"); err == nil {
		if fields := strings.Fields(string(raw)); len(fields) > 0 {
			if seconds, err := strconv.ParseFloat(fields[0], 64); err == nil && seconds >= 0 {
				value := uint64(seconds)
				out.UptimeSeconds = &value
				observed = true
			}
		}
	}
	var next *hostSample
	if raw, err := os.ReadFile("/proc/stat"); err == nil {
		lines := strings.Split(string(raw), "\n")
		for _, line := range lines {
			if strings.HasPrefix(line, "cpu") && len(line) > 3 && line[3] >= '0' && line[3] <= '9' {
				out.CPUCount++
			}
		}
		if out.CPUCount == 0 {
			out.CPUCount = runtime.NumCPU()
		}
		if fields := strings.Fields(lines[0]); len(fields) >= 5 && fields[0] == "cpu" {
			var values []uint64
			for _, field := range fields[1:] {
				n, err := strconv.ParseUint(field, 10, 64)
				if err != nil {
					break
				}
				values = append(values, n)
			}
			if len(values) >= 4 {
				// user nice system idle iowait irq softirq steal. guest and
				// guest_nice are already included in user/nice on Linux.
				if len(values) > 8 {
					values = values[:8]
				}
				var total uint64
				for _, v := range values {
					total += v
				}
				idle := values[3]
				if len(values) > 4 {
					idle += values[4]
				}
				if prev != nil && total > prev.total && idle >= prev.idle {
					dt := float64(total - prev.total)
					di := float64(idle - prev.idle)
					pct := (dt - di) / dt * 100
					if pct < 0 {
						pct = 0
					} else if pct > 100 {
						pct = 100
					}
					out.CPUPercent = &pct
				}
				next = &hostSample{total: total, idle: idle}
				observed = true
			}
		}
	}
	if raw, err := os.ReadFile("/proc/loadavg"); err == nil {
		if fields := strings.Fields(string(raw)); len(fields) > 0 {
			if value, err := strconv.ParseFloat(fields[0], 64); err == nil {
				out.Load1 = &value
			}
		}
	}
	if raw, err := os.ReadFile("/proc/meminfo"); err == nil {
		info := map[string]uint64{}
		scanner := bufio.NewScanner(strings.NewReader(string(raw)))
		for scanner.Scan() {
			fields := strings.Fields(scanner.Text())
			if len(fields) >= 2 {
				if n, err := strconv.ParseUint(fields[1], 10, 64); err == nil {
					info[strings.TrimSuffix(fields[0], ":")] = n * 1024
				}
			}
		}
		total := info["MemTotal"]
		avail, ok := info["MemAvailable"]
		if !ok && info["MemFree"] > 0 {
			avail = info["MemFree"] + info["Buffers"] + info["Cached"] + info["SReclaimable"]
			ok = true
		}
		if total > 0 && ok {
			used := total - min(total, avail)
			pct := float64(used) / float64(total) * 100
			out.MemoryTotalBytes, out.MemoryUsedBytes, out.MemoryAvailableBytes, out.MemoryPercent = &total, &used, &avail, &pct
			observed = true
		}
	}
	out.Available = observed
	return out, next
}
