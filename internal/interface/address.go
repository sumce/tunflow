package iface

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
)

var (
	ErrAddressInUse   = errors.New("interface: TUN subnet is already in use")
	ErrInvalidAddress = errors.New("interface: invalid TUN address")
)

// Slot 0 belongs to the legacy listener. Keeping the existing allocation
// scheme preserves the IPv6 prefix and oif table across upgrades.
func slotAddress(slot int) string {
	return fmt.Sprintf("198.%d.%d.%d/30", 18+slot/16384, (slot/64)%256, (slot%64)*4+1)
}

func addressSlot(cidr string) int {
	prefix, err := netip.ParsePrefix(cidr)
	if err != nil || !prefix.Addr().Is4() || prefix.Bits() != 30 {
		return -1
	}
	ip := prefix.Addr().As4()
	if ip[0] != 198 || ip[1] < 18 || ip[1] > 19 || ip[3]%4 != 1 {
		return -1
	}
	return int(ip[1]-18)*16384 + int(ip[2])*64 + int(ip[3])/4
}

// The same slot is used by the TUN address, the IPv6 subnet and the
// per-listener oif table. Never allocate a second identity for a manual IP.
func chooseSlot(requested string, used map[int]bool, local []net.Addr) (int, error) {
	if requested != "" {
		slot := addressSlot(requested)
		if slot <= 0 {
			return 0, ErrInvalidAddress
		}
		if used[slot] || overlapsLocal(requested, local) {
			return 0, ErrAddressInUse
		}
		return slot, nil
	}
	for slot := 1; slot <= 32767; slot++ {
		if !used[slot] && !overlapsLocal(slotAddress(slot), local) {
			return slot, nil
		}
	}
	return 0, ErrAddressInUse
}

func (l nativeListener) ipv6Address() string {
	if !l.Policy.IPv6 || addressSlot(l.Address) <= 0 {
		return ""
	}
	ip := netip.MustParsePrefix(l.Address).Addr().As4()
	return fmt.Sprintf("fd72:756e:%x:%x::1/126", ip[1], int(ip[2])*256+int(ip[3]))
}

func overlapsLocal(cidr string, local []net.Addr) bool {
	want, err := netip.ParsePrefix(cidr)
	if err != nil {
		return true
	}
	for _, a := range local {
		if p, err := netip.ParsePrefix(a.String()); err == nil && want.Overlaps(p) {
			return true
		}
	}
	return false
}

// Never substitute an allocated address for a live observation.
func (m *Manager) describeNative(ctx context.Context, item *Interface, p PolicyDocument) {
	item.LogicalName, item.Revision = p.LogicalName, p.Revision
	item.ConfiguredIPv4 = slotAddress(p.Slot)
	if p.Applied != nil {
		item.RuleCount = len(p.Applied.Rules)
	}
	if item.State != StateRunning {
		return
	}
	if !m.engineFor(item.ID).active(item.ID) {
		item.State = StateError
		return
	}
	if observer, ok := m.backend.(nativePlatform); ok {
		observer.observeNative(ctx, listenerFor(*item, p), item)
	}
}
