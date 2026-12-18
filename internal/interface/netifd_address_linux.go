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
)

const nativeProto = "tunflow"
const unmanagedProto = "none"

// OpenWrt 25.12 scans protocol scripts at netifd startup, not on reload.
// A first install must never restart the router's entire network. Keep the
// old mapping until the next cold start with the new handler registered.
func preferredProtocol(ctx context.Context) (string, error) {
	raw, err := runCommand(ctx, "ubus", "call", "network", "get_proto_handlers")
	var handlers map[string]struct {
		NoTask   bool              `json:"no_task"`
		Validate map[string]string `json:"validate"`
	}
	if err != nil || json.Unmarshal([]byte(raw), &handlers) != nil || len(handlers) == 0 {
		return "", ErrNativeNotReady
	}
	if h, present := handlers[nativeProto]; present {
		if !h.NoTask || h.Validate["tunflow_id"] != "string" {
			return "", ErrNativeNotReady
		}
		return nativeProto, nil
	}
	return unmanagedProto, nil
}

type nativeLink struct {
	alias, v4, v6 string
	mtu           int
}

func readNativeLink(l nativeListener) (nativeLink, bool) {
	dev, err := net.InterfaceByName(l.Device)
	if err != nil || dev.Flags&net.FlagUp == 0 {
		return nativeLink{}, false
	}
	data, err := os.ReadFile("/sys/class/net/" + l.Device + "/ifalias")
	if err != nil {
		return nativeLink{}, false
	}
	addresses, err := dev.Addrs()
	if err != nil {
		return nativeLink{}, false
	}
	return matchNativeLink(l, strings.TrimSpace(string(data)), dev.MTU, addresses)
}

func matchNativeLink(l nativeListener, alias string, mtu int, addrs []net.Addr) (nativeLink, bool) {
	link := nativeLink{alias: alias, mtu: mtu}
	v6 := l.ipv6Address()
	for _, a := range addrs {
		if a.String() == l.Address {
			link.v4 = a.String()
		}
		if a.String() == v6 && v6 != "" {
			link.v6 = a.String()
		}
	}
	return link, link.v4 != "" && (!l.Policy.IPv6 || link.v6 != "")
}

type logicalAddress struct {
	Address string `json:"address"`
	Mask    int    `json:"mask"`
}

func matchesCIDR(addrs []logicalAddress, cidr string) bool {
	if cidr == "" {
		return len(addrs) == 0
	}
	want, err := netip.ParsePrefix(cidr)
	if err != nil || len(addrs) != 1 {
		return false
	}
	ip, err := netip.ParseAddr(addrs[0].Address)
	return err == nil && want.Addr() == ip && want.Bits() == addrs[0].Mask
}

type logicalStatus struct {
	Up      bool             `json:"up"`
	Pending bool             `json:"pending"`
	Device  string           `json:"device"`
	L3      string           `json:"l3_device"`
	Proto   string           `json:"proto"`
	V4      []logicalAddress `json:"ipv4-address"`
	V6      []logicalAddress `json:"ipv6-address"`
}

func readLogical(ctx context.Context, l nativeListener) logicalStatus {
	out, err := runCommand(ctx, "ubus", "call", "network.interface."+l.Logical, "status")
	var s logicalStatus
	if err != nil || json.Unmarshal([]byte(out), &s) != nil || s.Device != l.Device {
		return logicalStatus{}
	}
	return s
}

func (s logicalStatus) ready(l nativeListener) bool {
	if !s.Up || s.L3 != l.Device || s.Device != l.Device {
		return false
	}
	if s.Proto == unmanagedProto {
		return true
	}
	return s.Proto == nativeProto && matchesCIDR(s.V4, l.Address) && matchesCIDR(s.V6, l.ipv6Address())
}

func (linuxBackend) observeNative(ctx context.Context, l nativeListener, item *Interface) {
	link, ok := readNativeLink(l)
	if !ok || link.alias != tunAliasPrefix+l.ID {
		return
	}
	item.TunIPv4, item.TunIPv6, item.TunMTU = link.v4, link.v6, link.mtu
	s := readLogical(ctx, l)
	if s.ready(l) {
		item.NetifdProtocol = s.Proto
	}
}

// notify_proto is the asynchronous completion of proto_tunflow_setup.
// With address-external=true netifd reports the addresses but never adds
// or deletes them. Do not pass routes, a gateway, DNS or a different device.
func reportAddresses(ctx context.Context, l nativeListener, link nativeLink, s logicalStatus) error {
	if link.alias != tunAliasPrefix+l.ID || link.v4 == "" || link.v4 != l.Address || link.v6 != l.ipv6Address() ||
		s.Proto != nativeProto || s.Device != l.Device || !(s.Pending || s.Up) || (s.Up && s.L3 != l.Device) {
		return ErrNativeNotReady
	}
	payload := map[string]any{"action": 0, "interface": l.Logical, "link-up": true, "address-external": true, "keep": false}
	for field, cidr := range map[string]string{"ipaddr": link.v4, "ip6addr": link.v6} {
		if cidr == "" {
			continue
		}
		p, err := netip.ParsePrefix(cidr)
		if err != nil {
			return ErrNativeNotReady
		}
		payload[field] = []map[string]string{{"ipaddr": p.Addr().String(), "mask": strconv.Itoa(p.Bits())}}
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = runCommand(ctx, "ubus", "call", "network.interface", "notify_proto", string(data))
	return err
}
