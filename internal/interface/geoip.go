package iface

import (
	"bufio"
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"strings"

	"github.com/sumce/tunflow/internal/routing"
)

// Capture only the countries used by the policy. Never reopen a different
// listener's GeoIP files during a swap or rollback.
type geoSnapshot map[string][]string

func (m *Manager) geoData(ctx context.Context, p routing.Policy) (geoSnapshot, []routing.Issue) {
	var snapshot geoSnapshot
	var issues []routing.Issue
	remaining := 200000
	for _, r := range p.Rules {
		if r.Direction != "geoip" {
			continue
		}
		if snapshot == nil {
			snapshot = make(geoSnapshot)
		}
		prefixes, loaded := snapshot[r.Value]
		if !loaded {
			prefixes = regionPrefixes(ctx, m.dataDir, r.Value, remaining)
			remaining -= len(prefixes)
			snapshot[r.Value] = prefixes
		}
		if len(prefixes) == 0 {
			issues = append(issues, routing.Issue{Object: r.ID, Code: "missing_geoip"})
		}
	}
	return snapshot, issues
}

// Input is an ISO code already validated by routing.Normalize. Reject the
// whole update on a malformed line instead of silently shrinking a region.
func regionPrefixes(ctx context.Context, dir, code string, limit int) []string {
	if len(code) != 2 || limit <= 0 {
		return nil
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil
	}
	defer root.Close()
	path := filepath.Join("geoip", code+".txt")
	info, err := root.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 8<<20 {
		return nil
	}
	file, err := root.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	var result []string
	scan := bufio.NewScanner(file)
	for scan.Scan() {
		s := strings.TrimSpace(scan.Text())
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		prefix, err := netip.ParsePrefix(s)
		if err != nil || !prefix.Addr().Is4() || prefix != prefix.Masked() || len(result) >= limit || ctx.Err() != nil {
			return nil
		}
		result = append(result, prefix.String())
	}
	if scan.Err() != nil {
		return nil
	}
	return result
}
