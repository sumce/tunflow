//go:build linux

package iface

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"
)

// UCI makes the interface visible in LuCI even while stopped. proto none
// leaves all addressing to Mihomo. No zone, forward, route or LAN is added.
func nativeSection(ctx context.Context, l nativeListener) (bool, error) {
	text, err := runCommand(ctx, "uci", "-q", "show", "network")
	if err != nil {
		return false, ErrNativeNotReady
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
				return false, ErrNativeNotReady
			}
		}
	}
	if len(fields) == 0 {
		return false, nil
	}
	if fields[""] != "interface" || fields[".proto"] != "none" || fields[".device"] != l.Device || fields[".tunflow_id"] != l.ID {
		return false, ErrNativeNotReady
	}
	return true, nil
}

func cleanNetwork(ctx context.Context) bool {
	pending, err := runCommand(ctx, "uci", "-q", "changes", "network")
	return err == nil && strings.TrimSpace(pending) == ""
}

func writeNativeSection(ctx context.Context, l nativeListener, remove bool) error {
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
	if remove {
		if err = uci("delete", prefix); err != nil {
			return err
		}
	} else {
		for _, suffix := range []string{"=interface", ".proto=none", ".device=" + l.Device, ".tunflow_id=" + l.ID, ".defaultroute=0", ".peerdns=0", ".delegate=0"} {
			if err = uci("set", prefix+suffix); err != nil {
				return err
			}
		}
	}
	if !cleanNetwork(ctx) {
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
	if ok, err := nativeSection(ctx, l); err != nil || !ok {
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
	exists, err := nativeSection(ctx, l)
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
			if ready, alias := nativeDevice(l); ready && alias == tunAliasPrefix+l.ID {
				return nil
			}
		}
		return ErrNativeNotReady
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return err
	}
	want, err := netip.ParsePrefix(l.Address)
	if err != nil {
		return err
	}
	for _, a := range addrs {
		if p, err := netip.ParsePrefix(a.String()); err == nil && want.Overlaps(p) {
			return ErrNativeNotReady
		}
	}
	// Register before Mihomo creates the link. On first discovery netifd can
	// reset addresses already assigned to an unmanaged device.
	if !exists {
		return writeNativeSection(ctx, l, false)
	}
	return nil
}

func nativeDevice(l nativeListener) (ready bool, alias string) {
	dev, err := net.InterfaceByName(l.Device)
	if err != nil || dev.Flags&net.FlagUp == 0 {
		return false, ""
	}
	data, err := os.ReadFile("/sys/class/net/" + l.Device + "/ifalias")
	if err != nil {
		return false, ""
	}
	addresses, err := dev.Addrs()
	if err != nil {
		return false, ""
	}
	for _, a := range addresses {
		if a.String() == l.Address {
			return true, strings.TrimSpace(string(data))
		}
	}
	return false, ""
}

func (linuxBackend) nativeStatus(ctx context.Context, l nativeListener) (bool, bool) {
	ready, alias := nativeDevice(l)
	tun := ready && alias == tunAliasPrefix+l.ID
	out, err := runCommand(ctx, "ubus", "call", "network.interface."+l.Logical, "status")
	var s struct {
		Up     bool   `json:"up"`
		Device string `json:"device"`
		L3     string `json:"l3_device"`
		Proto  string `json:"proto"`
	}
	return tun, err == nil && json.Unmarshal([]byte(out), &s) == nil && s.Up && s.Device == l.Device && s.L3 == l.Device && s.Proto == "none"
}

func (b linuxBackend) syncNative(ctx context.Context, l nativeListener) error {
	readyCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	exists, err := nativeSection(readyCtx, l)
	if err != nil || !exists {
		return ErrNativeNotReady
	}
	// A re-created device produces a fresh link event. Only ask netifd
	// to bring up our own mapping, never recreate an external route.
	requested := false
	for {
		if ready, alias := nativeDevice(l); ready {
			if alias != "" && alias != tunAliasPrefix+l.ID {
				return ErrNativeNotReady
			}
			if alias == "" {
				if _, err = runCommand(readyCtx, "ip", "link", "set", "dev", l.Device, "alias", tunAliasPrefix+l.ID); err != nil {
					return err
				}
			}
			if tun, up := b.nativeStatus(readyCtx, l); tun && up {
				return nil
			}
			if !requested {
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
	exists, err := nativeSection(ctx, l)
	if err != nil || !exists {
		return err
	}
	return writeNativeSection(ctx, l, true)
}

func routeDevice(ctx context.Context, s RouteSample) (string, error) {
	text, err := runCommand(ctx, "ip", "-4", "route", "get", s.Destination, "from", s.Source, "iif", s.Ingress, "ipproto", "tcp")
	if err != nil {
		return "", err
	}
	return routeOutput(text)
}
