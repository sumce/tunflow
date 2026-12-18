//go:build linux

package iface

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"
)

func TestDetachedIPv6RuleHasExactProvenance(t *testing.T) {
	const ok = `{"priority":32762,"src":"all","oif":"tf12345678","oif_detached":null,"table":"930001"}`
	parse := func(raw string) (int, error) { return detachedRule(raw, "930001", "tf12345678") }
	if n, err := parse("[" + ok + "]"); err != nil || n != 32762 {
		t.Fatal(n, err)
	}
	for _, raw := range []string{
		"[]", "[" + strings.Replace(ok, "930001", "2022", 1) + "]",
	} {
		if n, err := parse(raw); err != nil || n != 0 {
			t.Fatal(n, err)
		}
	}
	for _, raw := range []string{
		"null", "not json", "[" + ok + "," + ok + "]",
		"[" + strings.Replace(ok, `"oif_detached":null,`, "", 1) + "]",
		"[" + strings.Replace(ok, "tf12345678", "br-lan", 1) + "]",
		"[" + strings.Replace(ok, "32762", "0", 1) + "]",
		"[" + strings.Replace(ok, `"all"`, `"2001:db8::/64"`, 1) + "]",
		"[" + strings.Replace(ok, `"src"`, `"fwmark":"1","src"`, 1) + "]",
	} {
		if _, err := parse(raw); !errors.Is(err, ErrNativeNotReady) {
			t.Fatal("accepted conflict", raw)
		}
	}
}

func TestReleaseOnlyDetachedOwnedIPv6Rule(t *testing.T) {
	l := nativeListener{ID: "if_1234567890abcdef", Logical: "tf_12345678", Device: "tf12345678", Address: "198.18.0.5/30"}
	l.Policy.IPv6 = true
	orig := runNetCommand
	t.Cleanup(func() { runNetCommand = orig })
	for _, tc := range []string{"no mapping", "foreign", "in use", "owned"} {
		deleted := false
		runNetCommand = func(_ context.Context, name string, args ...string) (string, error) {
			cmd := name + " " + strings.Join(args, " ")
			switch cmd {
			case "ip -6 -j -N rule show":
				return `[{"priority":32763,"src":"all","oif":"tf12345678","oif_detached":null,"table":"930001"}]`, nil
			case "uci -q show network":
				if tc == "no mapping" {
					return "", nil
				}
				id := l.ID
				if tc == "foreign" {
					id = "another"
				}
				return "network.tf_12345678=interface\nnetwork.tf_12345678.device='tf12345678'\nnetwork.tf_12345678.tunflow_id='" + id + "'\nnetwork.tf_12345678.proto='none'\n", nil
			case "ip -6 -j -N route show table all":
				if tc == "in use" {
					return `[{"table":"930001","dst":"2001:db8::/64"}]`, nil
				}
				return `[{"table":"254","dst":"default"}]`, nil
			case "ip -6 rule del priority 32763 from all oif tf12345678 lookup 930001":
				deleted = true
				return "", nil
			default:
				t.Fatal("unexpected command", cmd)
				return "", ErrNativeNotReady
			}
		}
		err := (linuxBackend{}).releaseNative(context.Background(), l)
		if deleted != (tc == "owned") || (err == nil) != deleted {
			t.Fatalf("%s deletion=%v error=%v", tc, deleted, err)
		}
	}
}

func TestNativeAddressNotification(t *testing.T) {
	l := nativeListener{ID: "if_1234567890abcdef", Logical: "tf_12345678", Device: "tf12345678", Address: "198.18.0.5/30"}
	l.Policy.IPv6 = true
	link := nativeLink{alias: tunAliasPrefix + l.ID, v4: l.Address, v6: "fd72:756e:12:5::1/126", mtu: 1500}
	s := logicalStatus{Pending: true, Device: l.Device, Proto: nativeProto}
	orig := runNetCommand
	t.Cleanup(func() { runNetCommand = orig })
	var records []map[string]any
	runNetCommand = func(_ context.Context, name string, args ...string) (string, error) {
		if name != "ubus" || len(args) != 4 || strings.Join(args[:3], " ") != "call network.interface notify_proto" {
			t.Fatal(name, args)
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(args[3]), &obj); err != nil {
			t.Fatal(err)
		}
		records = append(records, obj)
		return "{}", nil
	}
	for _, bad := range []nativeLink{{alias: "wrong", v4: link.v4, v6: link.v6}, {alias: link.alias, v4: link.v4}, {alias: link.alias, v4: "198.18.0.9/30", v6: link.v6}} {
		if err := reportAddresses(context.Background(), l, bad, s); !errors.Is(err, ErrNativeNotReady) {
			t.Fatalf("published %+v", bad)
		}
	}
	if err := reportAddresses(context.Background(), l, link, s); err != nil {
		t.Fatal(err)
	}
	l.Policy.IPv6 = false
	link.v6 = ""
	if err := reportAddresses(context.Background(), l, link, s); err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 {
		t.Fatal(records)
	}
	for i, r := range records {
		if r["address-external"] != true || r["interface"] != l.Logical || r["link-up"] != true || r["action"] != float64(0) {
			t.Fatal(r)
		}
		if r["routes"] != nil || r["dns"] != nil || r["ifname"] != nil || r["gateway"] != nil || r["routes6"] != nil {
			t.Fatal(r)
		}
		v4, _ := json.Marshal(r["ipaddr"])
		v6, _ := json.Marshal(r["ip6addr"])
		if string(v4) != `[{"ipaddr":"198.18.0.5","mask":"30"}]` || (i == 0 && string(v6) != `[{"ipaddr":"fd72:756e:12:5::1","mask":"126"}]`) || (i == 1 && string(v6) != "null") {
			t.Fatal(r)
		}
	}
}

func TestNativeAddressReadback(t *testing.T) {
	l := nativeListener{Device: "tf12345678", Address: "198.18.0.5/30"}
	s := logicalStatus{Up: true, Device: l.Device, L3: l.Device, Proto: nativeProto}
	if s.ready(l) {
		t.Fatal("accepted missing ipv4")
	}
	s.V4 = []logicalAddress{{Address: "198.18.0.5", Mask: 24}}
	if s.ready(l) {
		t.Fatal("accepted wrong mask")
	}
	s.V4[0].Mask = 30
	if !s.ready(l) {
		t.Fatal("rejected active IPv4")
	}
	l.Policy.IPv6 = true
	if s.ready(l) {
		t.Fatal("accepted missing IPv6")
	}
	s.V6 = []logicalAddress{{Address: "fd72:756e:12:5:0:0:0:1", Mask: 126}}
	if !s.ready(l) {
		t.Fatal("rejected equivalent IPv6")
	}
	s.L3 = "foreign"
	if s.ready(l) {
		t.Fatal("wrong l3 device")
	}
	addrs := []net.Addr{&net.IPNet{IP: net.ParseIP("198.18.0.5"), Mask: net.CIDRMask(30, 32)}, &net.IPNet{IP: net.ParseIP("fe80::123"), Mask: net.CIDRMask(64, 128)}}
	if _, ok := matchNativeLink(l, "", 1500, addrs); ok {
		t.Fatal("accepted link local IPv6")
	}
	l.Policy.IPv6 = false
	if observed, ok := matchNativeLink(l, "", 1500, addrs); !ok || observed.v6 != "" || observed.v4 != l.Address {
		t.Fatal(observed)
	}
}

func TestProtocolRegistrationAndMigration(t *testing.T) {
	l := nativeListener{ID: "if_1234567890abcdef", Device: "tf12345678", Logical: "tf_12345678"}
	orig := runNetCommand
	t.Cleanup(func() { runNetCommand = orig })
	ctx := context.Background()
	var pending, foreign bool
	var changes []string
	handlers := `{"static":{}}`
	runNetCommand = func(_ context.Context, name string, args ...string) (string, error) {
		s := name + " " + strings.Join(args, " ")
		switch s {
		case "ubus call network get_proto_handlers":
			return handlers, nil
		case "uci -q show network":
			id := l.ID
			if foreign {
				id = "if_ffffffffffffffff"
			}
			return "network.tf_12345678=interface\nnetwork.tf_12345678.device='tf12345678'\nnetwork.tf_12345678.tunflow_id='" + id + "'\nnetwork.tf_12345678.proto='none'\n", nil
		case "uci -q changes network":
			if pending {
				return "network.lan.ipaddr='192.0.2.1'", nil
			}
			return "", nil
		case "ubus call network reload":
			changes = append(changes, "reload")
			return "", nil
		default:
			if name != "uci" || len(args) < 4 || args[0] != "-t" {
				t.Fatal(s)
			}
			changes = append(changes, strings.Join(args[2:], " "))
			return "", nil
		}
	}
	if proto, err := preferredProtocol(ctx); err != nil || proto != unmanagedProto {
		t.Fatal(proto, err)
	}
	handlers = `{"tunflow":{"no_task":true}}`
	if _, err := preferredProtocol(ctx); err == nil {
		t.Fatal("unrecognized protocol accepted")
	}
	handlers = `{"tunflow":{"no_task":true,"validate":{"tunflow_id":"string"}}}`
	if proto, err := preferredProtocol(ctx); err != nil || proto != nativeProto {
		t.Fatal(proto, err)
	}
	pending = true
	if err := writeNativeSection(ctx, l, unmanagedProto, nativeProto); err == nil || len(changes) != 0 {
		t.Fatal("pending UCI settings touched")
	}
	pending, foreign = false, true
	if _, err := nativeSection(ctx, l); err == nil {
		t.Fatal("foreign mapping")
	}
	foreign = false
	if err := writeNativeSection(ctx, l, unmanagedProto, nativeProto); err != nil {
		t.Fatal(err)
	}
	if strings.Join(changes, ",") != "set network.tf_12345678.proto=tunflow,commit network,reload" {
		t.Fatal(changes)
	}
}
