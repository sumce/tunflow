//go:build linux

package iface

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

// Return the protocol of the owned mapping, or an empty string if absent.
func nativeSection(ctx context.Context, l nativeListener) (string, error) {
	text, err := runCommand(ctx, "uci", "-q", "show", "network")
	if err != nil {
		return "", ErrNativeNotReady
	}
	prefix := "network." + l.Logical
	fields := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		k, v, ok := strings.Cut(line, "=")
		if ok && (k == prefix || strings.HasPrefix(k, prefix+".")) {
			fields[strings.TrimPrefix(k, prefix)] = strings.Trim(v, "'")
		}
		if ok && strings.HasSuffix(k, ".device") && strings.Trim(v, "'") == l.Device && !strings.HasPrefix(k, prefix+".") && strings.HasPrefix(k, "network.") {
			// A route or firewall user may legitimately reference an interface.
			base := strings.TrimSuffix(k, ".device")
			if strings.Contains(text, base+"=interface\n") {
				return "", ErrNativeNotReady
			}
		}
	}
	if len(fields) == 0 {
		return "", nil
	}
	if fields[""] != "interface" || (fields[".proto"] != unmanagedProto && fields[".proto"] != nativeProto) || fields[".device"] != l.Device || fields[".tunflow_id"] != l.ID {
		return "", ErrNativeNotReady
	}
	return fields[".proto"], nil
}

func cleanNetwork(ctx context.Context) bool {
	pending, err := runCommand(ctx, "uci", "-q", "changes", "network")
	return err == nil && strings.TrimSpace(pending) == ""
}

func writeNativeSection(ctx context.Context, l nativeListener, previous, proto string) error {
	if !cleanNetwork(ctx) {
		return ErrNativeNotReady
	}
	dir, err := os.MkdirTemp("", "tunflow-uci-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	uci := func(args ...string) error {
		_, err := runCommand(ctx, "uci", append([]string{"-t", dir}, args...)...)
		return err
	}
	prefix := "network." + l.Logical
	if proto == "" {
		if err = uci("delete", prefix); err != nil {
			return err
		}
	} else if previous != "" {
		// Only migrate the protocol. Retain unrelated settings and references.
		if err = uci("set", prefix+".proto="+proto); err != nil {
			return err
		}
	} else {
		for _, suffix := range []string{"=interface", ".proto=" + proto, ".device=" + l.Device, ".tunflow_id=" + l.ID, ".defaultroute=0", ".peerdns=0", ".delegate=0"} {
			if err = uci("set", prefix+suffix); err != nil {
				return err
			}
		}
	}
	current, err := nativeSection(ctx, l)
	if err != nil || current != previous || !cleanNetwork(ctx) {
		return ErrNativeNotReady
	}
	if err = uci("commit", "network"); err != nil {
		return err
	}
	_, err = runCommand(ctx, "ubus", "call", "network", "reload")
	return err
}

// Mihomo may leave a detached oif rule when the kernel removes a TUN.
// Only the exact rule for a registered listener's dedicated IPv6 table
// can be removed. No routes, main table entries or ingress rules are owned.
func detachedRule(text, table, device string) (int, error) {
	var rows []map[string]json.RawMessage
	if json.Unmarshal([]byte(text), &rows) != nil || rows == nil {
		return 0, ErrNativeNotReady
	}
	priority := 0
	for _, row := range rows {
		if string(row["table"]) != strconv.Quote(table) && string(row["table"]) != table {
			continue
		}
		if priority != 0 || len(row) != 5 || string(row["src"]) != `"all"` || string(row["oif"]) != strconv.Quote(device) ||
			string(row["oif_detached"]) != "null" || json.Unmarshal(row["priority"], &priority) != nil ||
			priority < 1 || priority >= 32766 {
			return 0, ErrNativeNotReady
		}
	}
	return priority, nil
}

func (linuxBackend) releaseNative(ctx context.Context, l nativeListener) error {
	if !l.Policy.IPv6 {
		return nil
	}
	if l.ipv6Table() <= 930000 || len(l.ID) != 19 || !strings.HasPrefix(l.ID, "if_") || l.Device != deviceName(l.ID) || l.Logical != "tf_"+l.ID[3:11] {
		return ErrNativeNotReady
	}
	table := strconv.Itoa(l.ipv6Table())
	text, err := runCommand(ctx, "ip", "-6", "-j", "-N", "rule", "show")
	if err != nil {
		return ErrNativeNotReady
	}
	priority, err := detachedRule(text, table, l.Device)
	if err != nil || priority == 0 {
		return err
	}
	if proto, err := nativeSection(ctx, l); err != nil || proto == "" {
		return ErrNativeNotReady
	}
	if _, err := os.Lstat("/sys/class/net/" + l.Device); !os.IsNotExist(err) {
		return ErrNativeNotReady
	}
	routes, err := runCommand(ctx, "ip", "-6", "-j", "-N", "route", "show", "table", "all")
	var entries []struct{ Table string }
	if err != nil || json.Unmarshal([]byte(routes), &entries) != nil || entries == nil {
		return ErrNativeNotReady
	}
	for _, entry := range entries {
		if entry.Table == table {
			return ErrNativeNotReady
		}
	}
	if _, err = runCommand(ctx, "ip", "-6", "rule", "del", "priority", strconv.Itoa(priority), "from", "all", "oif", l.Device, "lookup", table); err != nil {
		return ErrNativeNotReady
	}
	return nil
}

func (b linuxBackend) checkNative(ctx context.Context, l nativeListener, known bool) error {
	proto, err := nativeSection(ctx, l)
	exists := proto != ""
	if err != nil {
		return err
	}
	if exists && !known && l.Policy.IPv6 {
		if err := b.releaseNative(ctx, l); err != nil {
			return err
		}
	}
	if l.Policy.IPv6 {
		table := strconv.Itoa(l.ipv6Table())
		if table == "0" {
			return ErrNativeNotReady
		}
		for _, args := range [][]string{{"route", "show", "table", "all"}, {"rule", "show"}} {
			text, err := runCommand(ctx, "ip", append([]string{"-6", "-j", "-N"}, args...)...)
			var entries []struct{ Table, Dev, Oif, Dst string }
			if err != nil || json.Unmarshal([]byte(text), &entries) != nil {
				return ErrNativeNotReady
			}
			for _, entry := range entries {
				if entry.Table != table {
					continue
				}
				if !known || (args[0] == "rule" && entry.Oif != l.Device) || (args[0] == "route" && (entry.Dev != l.Device || entry.Dst != "default")) {
					return ErrNativeNotReady
				}
			}
		}
	}
	if !exists {
		objects, err := runCommand(ctx, "ubus", "list")
		if err != nil || strings.Contains("\n"+objects+"\n", "\nnetwork.interface."+l.Logical+"\n") || !cleanNetwork(ctx) {
			return ErrNativeNotReady
		}
	}
	if _, err = net.InterfaceByName(l.Device); err == nil {
		// A live reload must never adopt a device or a UCI section that
		// changed owners since the last successful activation.
		if known && exists {
			// The candidate may enable IPv6 on a previously IPv4-only link.
			// Verify the new family only after Mihomo has applied the change.
			if link, _ := readNativeLink(l); link.v4 == l.Address && link.alias == tunAliasPrefix+l.ID {
				return nil
			}
		}
		return ErrNativeNotReady
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return err
	}
	if overlapsLocal(l.Address, addrs) || (l.Policy.IPv6 && overlapsLocal(l.ipv6Address(), addrs)) {
		return ErrNativeNotReady
	}
	// Change the mapping only when the listener is offline. Reloading a
	// protocol underneath a live TUN can destroy external routes.
	want, err := preferredProtocol(ctx)
	if err != nil {
		return err
	}
	if proto != want {
		return writeNativeSection(ctx, l, proto, want)
	}
	return nil
}

func (linuxBackend) nativeStatus(ctx context.Context, l nativeListener) (bool, bool) {
	link, ready := readNativeLink(l)
	tun := ready && link.alias == tunAliasPrefix+l.ID
	s := readLogical(ctx, l)
	return tun, s.ready(l)
}

func (b linuxBackend) syncNative(ctx context.Context, l nativeListener) error {
	readyCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	proto, err := nativeSection(readyCtx, l)
	if err != nil || proto == "" {
		return ErrNativeNotReady
	}
	requested := false
	for {
		if link, ready := readNativeLink(l); ready {
			if link.alias != "" && link.alias != tunAliasPrefix+l.ID {
				return ErrNativeNotReady
			}
			if link.alias == "" {
				if _, err = runCommand(readyCtx, "ip", "link", "set", "dev", l.Device, "alias", tunAliasPrefix+l.ID); err != nil {
					return err
				}
				continue
			}
			s := readLogical(readyCtx, l)
			if s.Proto == proto && s.ready(l) {
				return nil
			}
			if proto == nativeProto && s.Proto == nativeProto && (s.Pending || s.Up) {
				// Re-read ubus on the next pass. A successful RPC alone is
				// insufficient evidence that both families were published.
				_ = reportAddresses(readyCtx, l, link, s)
			} else if !requested && !s.Pending && !s.Up {
				_, err = runCommand(readyCtx, "ubus", "call", "network.interface."+l.Logical, "up")
				requested = err == nil
			}
		}
		select {
		case <-readyCtx.Done():
			return ErrNativeNotReady
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func (linuxBackend) removeNative(ctx context.Context, l nativeListener) error {
	if _, err := os.Stat("/etc/config/network"); os.IsNotExist(err) {
		return nil
	}
	proto, err := nativeSection(ctx, l)
	if err != nil || proto == "" {
		return err
	}
	return writeNativeSection(ctx, l, proto, "")
}

func routeDevice(ctx context.Context, s RouteSample) (string, error) {
	text, err := runCommand(ctx, "ip", "-4", "route", "get", s.Destination, "from", s.Source, "iif", s.Ingress, "ipproto", "tcp")
	if err != nil {
		return "", err
	}
	return routeOutput(text)
}
