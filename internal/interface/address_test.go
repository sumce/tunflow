package iface

import (
	"context"
	"errors"
	"net"
	"testing"
)

func TestAddressSlots(t *testing.T) {
	for _, slot := range []int{0, 1, 63, 64, 16383, 16384, 32767} {
		if got := addressSlot(slotAddress(slot)); got != slot {
			t.Fatalf("slot %d decoded as %d", slot, got)
		}
	}
	if slotAddress(1) != "198.18.0.5/30" || slotAddress(32767) != "198.19.255.253/30" {
		t.Fatal("address pool changed")
	}
	for _, address := range []string{"", "192.0.2.1/30", "198.20.0.5/30", "198.18.0.4/30", "198.18.0.6/30", "198.18.0.7/30", "198.18.0.5/24", "::1/128"} {
		if addressSlot(address) != -1 {
			t.Errorf("unexpected address %q", address)
		}
	}
	_, subnet, _ := net.ParseCIDR("198.18.2.3/24")
	if !overlapsLocal("198.18.2.9/30", []net.Addr{subnet}) || overlapsLocal("198.18.3.9/30", []net.Addr{subnet}) {
		t.Fatal("incorrect overlap")
	}
}

func TestNativeReservationAndDuplicateAddress(t *testing.T) {
	m, _ := newTestManagerWithNodes(t, &fakeNodeProvider{})
	ctx := context.Background()
	for _, bad := range []string{"198.18.0.1/30", "198.18.0.13", "198.19.0.0/30", "192.0.2.1/30"} {
		if _, err := m.Create(ctx, CreateRequest{Name: "bad", ExitMode: ExitModePolicy, TunIPv4: bad}); !errors.Is(err, ErrInvalidAddress) {
			t.Fatalf("%s: %v", bad, err)
		}
	}
	const address = "198.19.1.9/30"
	fixed, err := m.Create(ctx, CreateRequest{Name: "studio", ExitMode: ExitModePolicy, TunIPv4: address})
	if err != nil || fixed.ConfiguredIPv4 != address || fixed.TunIPv4 != "" {
		t.Fatalf("create: %+v %v", fixed, err)
	}
	if _, err = m.Create(ctx, CreateRequest{Name: "other", ExitMode: ExitModePolicy, TunIPv4: address}); !errors.Is(err, ErrAddressInUse) {
		t.Fatalf("duplicate: %v", err)
	}
	auto, err := m.Create(ctx, CreateRequest{Name: "auto", ExitMode: ExitModePolicy})
	if err != nil || auto.ConfiguredIPv4 != "198.18.0.5/30" {
		t.Fatalf("auto: %+v %v", auto, err)
	}
	loaded, ok, err := m.Get(ctx, fixed.ID)
	if !ok || err != nil || loaded.ConfiguredIPv4 != address || loaded.TunIPv4 != "" || loaded.TunMTU != 0 || loaded.NetifdProtocol != "" {
		t.Fatalf("stopped: %+v %v", loaded, err)
	}
}

func TestAutomaticSlotSkipsLocalAndReservedSubnets(t *testing.T) {
	_, prefix, _ := net.ParseCIDR("198.18.0.9/30")
	local := []net.Addr{prefix}
	used := map[int]bool{1: true}
	if slot, err := chooseSlot("", used, local); err != nil || slot != 3 {
		t.Fatal(slot, err)
	}
	if _, err := chooseSlot("198.18.0.9/30", used, local); !errors.Is(err, ErrAddressInUse) {
		t.Fatal(err)
	}
}

func TestFamilyChangeKeepsUnrelatedListeners(t *testing.T) {
	ipv4 := nativeListener{ID: "studio"}
	dual := ipv4
	dual.Policy.IPv6 = true
	old := listeners{"studio": ipv4, "other": {ID: "other"}}
	next := listeners{"studio": dual, "other": {ID: "other"}}
	for _, phase := range []listeners{beforeFamilyChange(old, next), beforeFamilyChange(next, old)} {
		if len(phase) != 1 || phase["other"].ID != "other" {
			t.Fatal(phase)
		}
	}
	if beforeFamilyChange(old, old) != nil || beforeFamilyChange(nil, next) != nil || len(old) != 2 || len(next) != 2 {
		t.Fatal("unrelated listener change")
	}
	// A non-nil empty intermediate set means stop the sole listener.
	if phase := beforeFamilyChange(listeners{"studio": dual}, listeners{"studio": ipv4}); phase == nil || len(phase) != 0 {
		t.Fatal(phase)
	}
}
