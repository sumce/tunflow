//go:build linux

package iface

import (
	"context"
	"errors"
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
