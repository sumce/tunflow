//go:build linux

package iface

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
)

type fakeResponse struct {
	output string
	err    error
}

type fakeRunner struct {
	mu        sync.Mutex
	responses map[string][]fakeResponse
	calls     [][]string
}

func newFakeRunner(base map[string]fakeResponse) *fakeRunner {
	responses := make(map[string][]fakeResponse, len(base))
	for key, response := range base {
		responses[key] = []fakeResponse{response}
	}
	return &fakeRunner{responses: responses}
}

func (f *fakeRunner) set(command string, responses ...fakeResponse) {
	f.responses[command] = responses
}

func (f *fakeRunner) run(_ context.Context, name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, append([]string{name}, args...))
	key := name + " " + strings.Join(args, " ")
	responses := f.responses[key]
	if len(responses) == 0 {
		return "", errors.New("unexpected command: " + key)
	}
	response := responses[0]
	if len(responses) > 1 {
		f.responses[key] = responses[1:]
	}
	return response.output, response.err
}

func (f *fakeRunner) hasCall(prefix string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, call := range f.calls {
		if strings.HasPrefix(strings.Join(call, " "), prefix) {
			return true
		}
	}
	return false
}

func (f *fakeRunner) callsMatching(substr string) [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var matched [][]string
	for _, call := range f.calls {
		if strings.Contains(strings.Join(call, " "), substr) {
			matched = append(matched, call)
		}
	}
	return matched
}

func useFakeRunner(t *testing.T, runner *fakeRunner) {
	t.Helper()
	previous := runNetCommand
	runNetCommand = runner.run
	t.Cleanup(func() { runNetCommand = previous })
}

func testSpec() EngineSpec {
	return EngineSpec{
		InterfaceID: "if_0123456789abcdef", Name: "lan-a", Device: "tf01234567",
		SourceIP: "192.168.1.50", Socks5Host: "203.0.113.10", Socks5Port: 1080,
		Table: mvpTable, Mark: mvpMark, Mask: mvpMark, RulePref: mvpRulePref,
	}
}

func TestTransitionGuardScopeAndOwnership(t *testing.T) {
	spec := testSpec()
	spec.RuntimeDir = t.TempDir()
	spec.ExcludeCIDRs = []string{"192.168.0.0/16", "203.0.113.10/32"}
	backend := linuxBackend{}
	ctx := context.Background()
	original := runNetCommand
	t.Cleanup(func() { runNetCommand = original })
	var batch string
	runNetCommand = func(_ context.Context, name string, args ...string) (string, error) {
		if name != "nft" || len(args) != 2 || args[0] != "-f" || batch != "" {
			t.Fatal("guard must be installed in a single batch")
		}
		content, err := os.ReadFile(args[1])
		batch = string(content)
		return "", err
	}
	if err := backend.ProtectTraffic(ctx, spec); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"create table inet tunflow_guard", "ip saddr != " + spec.SourceIP + " return",
		"ip daddr { 192.168.0.0/16, 203.0.113.10/32 } return", "ip protocol != tcp return", "tcp dport 53 return",
		`drop comment "tunflow-guard:` + spec.InterfaceID + `"`} {
		if !strings.Contains(batch, want) {
			t.Fatalf("guard missing %q", want)
		}
	}
	runner := newFakeRunner(map[string]fakeResponse{
		"nft list tables inet":                {output: "table inet tunflow_guard\n"},
		"nft list table inet tunflow_guard":   {output: batch},
		"nft delete table inet tunflow_guard": {},
	})
	useFakeRunner(t, runner)
	if err := backend.ReleaseTraffic(ctx, spec.InterfaceID+"0"); err == nil || runner.hasCall("nft delete") {
		t.Fatal("guard released for the wrong interface")
	}
	if err := backend.ReleaseTraffic(ctx, spec.InterfaceID); err != nil || !runner.hasCall("nft delete table inet tunflow_guard") {
		t.Fatalf("owner could not release guard: %v", err)
	}
}

func TestOnlySwitchPreflightRetriesAnotherTarget(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("url") == delayTargetURL {
			_, _ = w.Write([]byte(`{}`))
			return
		}
		_, _ = w.Write([]byte(`{"delay":12}`))
	}))
	defer server.Close()
	spec := DelaySpec{ProxyName: "probe"}
	if _, err := probeTargets(context.Background(), server.Client(), server.URL, spec); !errors.Is(err, ErrProbeUnavailable) {
		t.Fatalf("manual measurement accepted a missing delay: %v", err)
	}
	spec.Preflight = true
	if delay, err := probeTargets(context.Background(), server.Client(), server.URL, spec); err != nil || delay != 12 {
		t.Fatalf("fallback probe = %d, %v", delay, err)
	}
}

func TestCheckConflictsRequiresOwnership(t *testing.T) {
	spec := testSpec()
	ownedRule := "9000: from all fwmark 0x1001/0x1001 lookup 2001\n"
	ownedRoute := "default dev tf01234567 scope link proto 200\n"
	base := func() map[string]fakeResponse {
		return map[string]fakeResponse{
			"ip -4 rule show":                {output: ""},
			"ip -4 route show table 2001":    {output: ""},
			"ip -d link show dev tf01234567": {err: errors.New("not found")},
			"nft list table inet tunflow":    {err: errors.New("not found")},
		}
	}
	cases := []struct {
		name    string
		mutate  func(map[string]fakeResponse)
		wantErr bool
	}{
		{
			name: "unowned TUN",
			mutate: func(m map[string]fakeResponse) {
				m["ip -d link show dev tf01234567"] = fakeResponse{output: "2: tf01234567: <UP> mtu 1500"}
			},
			wantErr: true,
		},
		{
			name: "owned stale TUN",
			mutate: func(m map[string]fakeResponse) {
				m["ip -d link show dev tf01234567"] = fakeResponse{output: "2: tf01234567: <UP> mtu 1500 alias tunflow:if_0123456789abcdef"}
			},
		},
		{
			name: "unowned nft table",
			mutate: func(m map[string]fakeResponse) {
				m["nft list table inet tunflow"] = fakeResponse{output: "table inet tunflow { chain prerouting {} }"}
			},
			wantErr: true,
		},
		{
			name: "owned nft table",
			mutate: func(m map[string]fakeResponse) {
				m["nft list table inet tunflow"] = fakeResponse{output: `table inet tunflow { chain prerouting { meta mark set meta mark | 0x1001 comment "tunflow" } }`}
			},
		},
		{
			name: "conflicting rule",
			mutate: func(m map[string]fakeResponse) {
				m["ip -4 rule show"] = fakeResponse{output: "9000: from all fwmark 0x2002 lookup 2001\n"}
			},
			wantErr: true,
		},
		{
			name: "owned rule",
			mutate: func(m map[string]fakeResponse) {
				m["ip -4 rule show"] = fakeResponse{output: ownedRule}
			},
		},
		{
			name: "unrelated table route",
			mutate: func(m map[string]fakeResponse) {
				m["ip -4 route show table 2001"] = fakeResponse{output: "192.0.2.0/24 dev br-lan scope link\n"}
			},
			wantErr: true,
		},
		{
			name: "owned stale route",
			mutate: func(m map[string]fakeResponse) {
				m["ip -d link show dev tf01234567"] = fakeResponse{output: "2: tf01234567: <UP> mtu 1500 alias tunflow:if_0123456789abcdef"}
				m["ip -4 route show table 2001"] = fakeResponse{output: ownedRoute}
			},
		},
		{
			name: "missing route table",
			mutate: func(m map[string]fakeResponse) {
				m["ip -4 route show table 2001"] = fakeResponse{
					output: "Error: ipv4: FIB table does not exist.\n",
					err:    errors.New("exit status 2"),
				}
			},
		},
		{
			name: "route query failure",
			mutate: func(m map[string]fakeResponse) {
				m["ip -4 route show table 2001"] = fakeResponse{
					output: "Error: ipv4: permission denied\n",
					err:    errors.New("exit status 2"),
				}
			},
			wantErr: true,
		},
		{
			name: "route without proto marker",
			mutate: func(m map[string]fakeResponse) {
				m["ip -4 route show table 2001"] = fakeResponse{output: "default dev tf01234567 scope link proto 100\n"}
			},
			wantErr: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			responses := base()
			tc.mutate(responses)
			runner := newFakeRunner(responses)
			useFakeRunner(t, runner)
			err := linuxBackend{}.CheckConflicts(context.Background(), spec)
			if (err != nil) != tc.wantErr {
				t.Fatalf("CheckConflicts error = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func TestRemovePolicyOnlyRemovesOwnedResources(t *testing.T) {
	spec := testSpec()
	runner := newFakeRunner(map[string]fakeResponse{
		"nft list table inet tunflow": {
			output: `table inet tunflow { chain prerouting { meta mark set meta mark | 0x1001 comment "tunflow" } }`,
		},
		"ip -d link show dev tf01234567":                              {output: "2: tf01234567: <UP> mtu 1500 alias tunflow:if_0123456789abcdef"},
		"nft delete table inet tunflow":                               {output: ""},
		"nft -a list chain inet fw4 forward":                          {output: ""},
		"nft -a list chain inet fw4 input":                            {output: ""},
		"ip -4 rule del fwmark 0x1001/0x1001 lookup 2001 pref 9000":   {output: ""},
		"ip -4 route del default dev tf01234567 table 2001 proto 200": {output: ""},
		"ip -4 rule show":                                             {output: ""},
		"ip -4 route show table 2001":                                 {output: "192.0.2.0/24 dev br-lan scope link\n"},
	})
	// The first list verifies ownership; after deletion the table is gone.
	runner.responses["nft list table inet tunflow"] = []fakeResponse{
		{output: `table inet tunflow { chain prerouting { meta mark set meta mark | 0x1001 comment "tunflow" } }`},
		{err: errors.New("not found")},
	}
	// Forward/input are listed for removal, then again for verification.
	runner.responses["nft -a list chain inet fw4 forward"] = []fakeResponse{{output: ""}, {output: ""}}
	runner.responses["nft -a list chain inet fw4 input"] = []fakeResponse{{output: ""}, {output: ""}}
	runner.responses["ip -4 route show table 2001"] = []fakeResponse{
		{output: "default dev tf01234567 scope link proto 200\n192.0.2.0/24 dev br-lan scope link\n"},
		{output: "192.0.2.0/24 dev br-lan scope link\n"},
	}
	useFakeRunner(t, runner)
	if err := (linuxBackend{}).RemovePolicy(context.Background(), spec); err != nil {
		t.Fatalf("RemovePolicy: %v", err)
	}
	if runner.hasCall("ip -4 route flush") {
		t.Fatal("RemovePolicy still flushes the whole routing table")
	}
	if calls := runner.callsMatching("ip -4 route del default dev tf01234567 table 2001 proto 200"); len(calls) != 1 {
		t.Errorf("owned route delete calls = %d, want 1", len(calls))
	}
	if calls := runner.callsMatching("nft delete table inet tunflow"); len(calls) != 1 {
		t.Errorf("nft table delete calls = %d, want 1", len(calls))
	}
}

func TestEnsureFw4AllowAddsScopedInputRuleWithoutDynamicPort(t *testing.T) {
	spec := testSpec()
	runner := newFakeRunner(map[string]fakeResponse{
		"nft list table inet fw4":            {output: "table inet fw4 {}"},
		"nft -a list chain inet fw4 forward": {output: ""},
		"nft -a list chain inet fw4 input":   {output: ""},
	})
	runner.set("nft insert rule inet fw4 forward ip saddr 192.168.1.50 oifname tf01234567 ip protocol tcp accept comment tunflow", fakeResponse{output: ""})
	runner.set("nft insert rule inet fw4 input iifname tf01234567 ip saddr 198.18.0.2 ip daddr 198.18.0.1 ip protocol tcp accept comment tunflow", fakeResponse{output: ""})
	useFakeRunner(t, runner)
	if err := (linuxBackend{}).ensureFw4Allow(context.Background(), spec); err != nil {
		t.Fatalf("ensureFw4Allow: %v", err)
	}
	inputCalls := runner.callsMatching("nft insert rule inet fw4 input")
	if len(inputCalls) != 1 {
		t.Fatalf("fw4 input allow calls = %d, want 1", len(inputCalls))
	}
	call := strings.Join(inputCalls[0], " ")
	for _, want := range []string{"iifname tf01234567", "ip saddr 198.18.0.2", "ip daddr 198.18.0.1", "ip protocol tcp", "comment tunflow"} {
		if !strings.Contains(call, want) {
			t.Errorf("fw4 input allow rule missing %q: %s", want, call)
		}
	}
	if strings.Contains(call, "dport") {
		t.Errorf("fw4 input allow rule must not hardcode the dynamic proxy port: %s", call)
	}
}

func TestRemoveDeviceRequiresOwnershipAlias(t *testing.T) {
	spec := testSpec()
	runner := newFakeRunner(map[string]fakeResponse{
		"ip -d link show dev tf01234567": {output: "2: tf01234567: <UP> mtu 1500"},
	})
	useFakeRunner(t, runner)
	if err := (linuxBackend{}).RemoveDevice(context.Background(), spec); err == nil {
		t.Fatal("RemoveDevice removed a TUN without the TunFlow ownership alias")
	}
	if runner.hasCall("ip link delete") {
		t.Fatal("RemoveDevice issued a delete for an unowned TUN")
	}

	ownedRunner := newFakeRunner(map[string]fakeResponse{
		"ip -d link show dev tf01234567": {output: "2: tf01234567: <UP> mtu 1500 alias tunflow:if_0123456789abcdef"},
		"ip link delete dev tf01234567":  {output: ""},
	})
	useFakeRunner(t, ownedRunner)
	if err := (linuxBackend{}).RemoveDevice(context.Background(), spec); err != nil {
		t.Fatalf("RemoveDevice for owned TUN: %v", err)
	}
}

func TestRepairPolicyOnlyAddsMissingFw4Rules(t *testing.T) {
	spec := testSpec()
	ownedRule := "9000: from all fwmark 0x1001/0x1001 lookup 2001\n"
	ownedRoute := "default dev tf01234567 scope link proto 200\n"
	runner := newFakeRunner(map[string]fakeResponse{
		"ip -d link show dev tf01234567": {output: "2: tf01234567: <UP> mtu 1500 alias tunflow:if_0123456789abcdef"},
		"nft list table inet tunflow": {
			output: `table inet tunflow { chain prerouting { meta mark set meta mark | 0x1001 comment "tunflow" } }`,
		},
		"ip -4 rule show":                 {output: ownedRule},
		"ip -4 route show table 2001":     {output: ownedRoute},
		"nft list table inet fw4":         {output: "table inet fw4 {}"},
		"nft list chain inet fw4 forward": {output: "chain forward { type filter hook forward priority filter; policy drop; }"},
		"nft list chain inet fw4 input":   {output: "chain input { type filter hook input priority filter; policy drop; }"},
		"nft insert rule inet fw4 forward ip saddr 192.168.1.50 oifname tf01234567 ip protocol tcp accept comment tunflow":                 {output: ""},
		"nft insert rule inet fw4 input iifname tf01234567 ip saddr 198.18.0.2 ip daddr 198.18.0.1 ip protocol tcp accept comment tunflow": {output: ""},
	})
	useFakeRunner(t, runner)
	if err := (linuxBackend{}).RepairPolicy(context.Background(), spec); err != nil {
		t.Fatalf("RepairPolicy: %v", err)
	}
	if runner.hasCall("nft delete") || runner.hasCall("ip -4 rule del") || runner.hasCall("ip -4 route del") {
		t.Fatal("incremental repair deleted existing policy instead of only adding missing rules")
	}
	if calls := runner.callsMatching("nft insert rule inet fw4 input"); len(calls) != 1 {
		t.Errorf("fw4 input insert calls = %d, want 1", len(calls))
	}
	if calls := runner.callsMatching("nft insert rule inet fw4 forward"); len(calls) != 1 {
		t.Errorf("fw4 forward insert calls = %d, want 1", len(calls))
	}
}

func TestRemovePolicyDoesNotDeleteRouteViaUnownedSameNameTUN(t *testing.T) {
	spec := testSpec()
	runner := newFakeRunner(map[string]fakeResponse{
		"ip -d link show dev tf01234567":     {output: "2: tf01234567: <UP> mtu 1500"},
		"nft list table inet tunflow":        {err: errors.New("not found")},
		"nft -a list chain inet fw4 forward": {err: errors.New("not found")},
		"nft -a list chain inet fw4 input":   {err: errors.New("not found")},
		"ip -4 rule show":                    {output: ""},
		"ip -4 route show table 2001":        {output: "default dev tf01234567 scope link proto 200\n"},
	})
	useFakeRunner(t, runner)
	err := (linuxBackend{}).RemovePolicy(context.Background(), spec)
	if err == nil {
		t.Fatal("RemovePolicy succeeded while a route used a non-owned same-name TUN")
	}
	if runner.hasCall("ip -4 route del") {
		t.Fatal("RemovePolicy deleted a route via a non-owned same-name TUN")
	}
}

func TestPreflightWaitsForGroupHealthBeforeProbing(t *testing.T) {
	var mu sync.Mutex
	count := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		count++
		switch count {
		case 1:
			_, _ = w.Write([]byte(`{"proxies":{}}`))
		case 2:
			_, _ = w.Write([]byte(`{"proxies":{"auto":{"now":"a"},"a":{"history":[]},"b":{"history":[{"delay":10}]}}}`))
		default:
			_, _ = w.Write([]byte(`{"proxies":{"auto":{"now":"b"},"a":{"alive":false,"history":[{"delay":0}]},"b":{"history":[{"delay":10}]}}}`))
		}
	}))
	defer server.Close()
	spec := DelaySpec{ProxyName: "auto", Preflight: true, HealthMembers: []string{"a", "b"}}
	if err := waitForAdapter(context.Background(), server.Client(), server.URL, spec); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if count != 3 {
		t.Fatalf("expected registry and member observations, got %d checks", count)
	}
}

func TestManualProbeWaitsForExactAdapter(t *testing.T) {
	var mu sync.Mutex
	count := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		count++
		if count == 1 {
			_, _ = w.Write([]byte(`{"proxies":{"DIRECT":{}}}`))
			return
		}
		_, _ = w.Write([]byte(`{"proxies":{"tf-probe-proxy":{"history":[]}}}`))
	}))
	defer server.Close()
	if err := waitForAdapter(context.Background(), server.Client(), server.URL, DelaySpec{ProxyName: "tf-probe-proxy"}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if count != 2 {
		t.Fatalf("expected to wait for the requested adapter, got %d queries", count)
	}
}
