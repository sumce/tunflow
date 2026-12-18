package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sumce/tunflow/internal/interface"
)

type stubInterfaces struct {
	item           iface.Interface
	create         iface.CreateRequest
	runtime        iface.RuntimeStatus
	prepareVersion string
	diagnostics    iface.Diagnostics
	err            error
}

func (s *stubInterfaces) List(context.Context) ([]iface.Interface, error) {
	if s.err != nil {
		return nil, s.err
	}
	return []iface.Interface{s.item}, nil
}
func (s *stubInterfaces) Get(context.Context, string) (iface.Interface, bool, error) {
	return s.item, true, nil
}
func (s *stubInterfaces) Create(_ context.Context, req iface.CreateRequest) (iface.Interface, error) {
	s.create = req
	if s.err != nil {
		return iface.Interface{}, s.err
	}
	return s.item, nil
}
func (s *stubInterfaces) Update(context.Context, string, iface.UpdateRequest) (iface.Interface, error) {
	return s.item, s.err
}
func (s *stubInterfaces) Delete(context.Context, string) error { return s.err }
func (s *stubInterfaces) Start(context.Context, string) (iface.Interface, error) {
	return s.item, s.err
}
func (s *stubInterfaces) Stop(context.Context, string) (iface.Interface, error) {
	return s.item, s.err
}
func (s *stubInterfaces) Restart(context.Context, string) (iface.Interface, error) {
	return s.item, s.err
}
func (s *stubInterfaces) Diagnose(context.Context, string) (iface.Diagnostics, error) {
	return s.diagnostics, s.err
}
func (s *stubInterfaces) Runtime(context.Context) (iface.RuntimeStatus, error) {
	return s.runtime, s.err
}
func (s *stubInterfaces) PrepareCore(_ context.Context, version string) (iface.RuntimeStatus, error) {
	s.prepareVersion = version
	return s.runtime, s.err
}

func sampleInterface() iface.Interface {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	return iface.Interface{
		ID: "if_0123456789abcdef", Name: "lan-a", SourceIP: "192.168.1.50",
		ExitMode:   iface.ExitModeSocks5,
		Socks5Host: "203.0.113.10", Socks5Port: 1080,
		Socks5Username: "user", Socks5Password: "secret", HasCredentials: true,
		State: iface.StateStopped, CoreVersion: "v1.19.35", Device: "tf01234567",
		CreatedAt: now, UpdatedAt: now,
	}
}

func doInterfaceRequest(t *testing.T, handler http.Handler, method, target, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Host = "127.0.0.1:8080"
	req.RemoteAddr = "127.0.0.1:54321"
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestInterfaceEndpointsHideCredentials(t *testing.T) {
	stub := &stubInterfaces{item: sampleInterface()}
	handler := New(Config{Interfaces: stub})
	rec := doInterfaceRequest(t, handler, http.MethodGet, "/api/v1/interfaces", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, forbidden := range []string{"secret", "socks5Username", "socks5Password"} {
		if strings.Contains(body, forbidden) {
			t.Errorf("response exposes %q: %s", forbidden, body)
		}
	}
	var payload InterfaceListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(payload.Interfaces) != 1 || !payload.Interfaces[0].HasCredentials || payload.Interfaces[0].SourceIP != "192.168.1.50" {
		t.Errorf("payload = %+v", payload)
	}
}

func TestCreateInterfaceRequiresTrustedWriteAndValidCore(t *testing.T) {
	stub := &stubInterfaces{item: sampleInterface()}
	handler := New(Config{Interfaces: stub})
	body := `{"name":"lan-a","sourceIp":"192.168.1.50","socks5Host":"203.0.113.10","socks5Port":1080,"socks5Username":"user","socks5Password":"secret"}`
	cross := doInterfaceRequest(t, handler, http.MethodPost, "/api/v1/interfaces", body,
		map[string]string{"Content-Type": "application/json", "Origin": "https://evil.example"})
	if cross.Code != http.StatusForbidden {
		t.Fatalf("cross-origin status = %d", cross.Code)
	}
	ok := doInterfaceRequest(t, handler, http.MethodPost, "/api/v1/interfaces", body,
		map[string]string{"Content-Type": "application/json"})
	if ok.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", ok.Code, ok.Body.String())
	}
	if strings.Contains(ok.Body.String(), "secret") {
		t.Errorf("create response exposes password: %s", ok.Body.String())
	}
	if stub.create.SourceIP != "192.168.1.50" || stub.create.Socks5Password != "secret" {
		t.Errorf("create request = %+v", stub.create)
	}
	unknown := doInterfaceRequest(t, handler, http.MethodPost, "/api/v1/interfaces",
		`{"name":"lan-a","sourceIp":"192.168.1.50","socks5Host":"203.0.113.10","socks5Port":1080,"extra":1}`,
		map[string]string{"Content-Type": "application/json"})
	if unknown.Code != http.StatusBadRequest {
		t.Errorf("unknown field status = %d, want 400", unknown.Code)
	}
	stub.err = iface.ErrCoreNotReady
	conflict := doInterfaceRequest(t, handler, http.MethodPost, "/api/v1/interfaces", body,
		map[string]string{"Content-Type": "application/json"})
	if conflict.Code != http.StatusConflict {
		t.Errorf("core-not-ready status = %d, want 409", conflict.Code)
	}
}

func TestCoreRuntimeRoutes(t *testing.T) {
	stub := &stubInterfaces{runtime: iface.RuntimeStatus{
		Ready: true, Version: "v1.19.35", Arch: "amd64",
		Running: true, RunningInterfaces: 1, RunningVersion: "v1.19.35",
	}}
	handler := New(Config{Interfaces: stub})
	for _, target := range []string{"/api/v1/core/runtime"} {
		rec := doInterfaceRequest(t, handler, http.MethodGet, target, "", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d", target, rec.Code)
		}
		for _, field := range []string{`"running":true`, `"runningInterfaces":1`, `"runningVersion":"v1.19.35"`} {
			if !strings.Contains(rec.Body.String(), field) {
				t.Errorf("GET %s body missing %s: %s", target, field, rec.Body.String())
			}
		}
	}
	rec := doInterfaceRequest(t, handler, http.MethodPost, "/api/v1/core/runtime/prepare", `{"version":"v1.19.35"}`,
		map[string]string{"Content-Type": "application/json"})
	if rec.Code != http.StatusOK || stub.prepareVersion != "v1.19.35" {
		t.Errorf("prepare status = %d, version = %q, body = %s", rec.Code, stub.prepareVersion, rec.Body.String())
	}
}

func TestCreateInterfaceAcceptsNodeModeWithoutSocksFields(t *testing.T) {
	stub := &stubInterfaces{item: sampleInterface()}
	handler := New(Config{Interfaces: stub})
	body := `{"name":"lan-a","sourceIp":"192.168.1.50","exitMode":"node","nodeId":"nd_hk01"}`
	rec := doInterfaceRequest(t, handler, http.MethodPost, "/api/v1/interfaces", body,
		map[string]string{"Content-Type": "application/json"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if stub.create.ExitMode != iface.ExitModeNode || stub.create.NodeID != "nd_hk01" {
		t.Errorf("create request = %+v", stub.create)
	}
	if stub.create.Socks5Host != "" || stub.create.Socks5Port != 0 {
		t.Errorf("node mode unexpectedly carried SOCKS5 fields: %+v", stub.create)
	}
}

func TestInterfaceRestartAndDiagnosticsRoutes(t *testing.T) {
	stub := &stubInterfaces{
		item: sampleInterface(),
		diagnostics: iface.Diagnostics{
			InterfaceID: "if_0123456789abcdef",
			State:       iface.StateRunning,
			Overall:     iface.DiagnosticOverallHealthy,
			CheckedAt:   time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC),
			Checks: []iface.DiagnosticCheck{
				{ID: "engine", Status: iface.DiagnosticOK},
				{ID: "proxyEgress", Status: iface.DiagnosticOK},
			},
		},
	}
	handler := New(Config{Interfaces: stub})
	rec := doInterfaceRequest(t, handler, http.MethodPost, "/api/v1/interfaces/if_0123456789abcdef/restart", `{}`,
		map[string]string{"Content-Type": "application/json"})
	if rec.Code != http.StatusOK {
		t.Fatalf("restart status = %d, body = %s", rec.Code, rec.Body.String())
	}
	rec = doInterfaceRequest(t, handler, http.MethodGet, "/api/v1/interfaces/if_0123456789abcdef/diagnostics", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("diagnostics status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"message":""`) {
		t.Fatalf("diagnostics response omits empty check messages: %s", rec.Body.String())
	}
	var diagnostics iface.Diagnostics
	if err := json.Unmarshal(rec.Body.Bytes(), &diagnostics); err != nil {
		t.Fatalf("decode diagnostics: %v", err)
	}
	if diagnostics.Overall != iface.DiagnosticOverallHealthy || len(diagnostics.Checks) != 2 {
		t.Fatalf("diagnostics = %+v", diagnostics)
	}
}

func TestInterfaceSwitchFailureCodesAreExplicit(t *testing.T) {
	body := `{"name":"lan-a","sourceIp":"192.168.1.50","socks5Host":"203.0.113.10","socks5Port":1080}`
	headers := map[string]string{"Content-Type": "application/json"}
	cases := []struct {
		name     string
		err      error
		wantCode int
		wantBody string
	}{
		{name: "preflight", err: iface.ErrExitUnavailable, wantCode: http.StatusConflict, wantBody: "exit_unavailable"},
		{name: "restored", err: iface.ErrApplyFailed, wantCode: http.StatusConflict, wantBody: "apply_failed_restored"},
		{name: "rollback failed", err: iface.ErrRollbackFailed, wantCode: http.StatusInternalServerError, wantBody: "rollback_failed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler := New(Config{Interfaces: &stubInterfaces{item: sampleInterface(), err: tc.err}})
			rec := doInterfaceRequest(t, handler, http.MethodPut,
				"/api/v1/interfaces/if_0123456789abcdef", body, headers)
			if rec.Code != tc.wantCode || !strings.Contains(rec.Body.String(), tc.wantBody) {
				t.Fatalf("status=%d body=%s, want %d %s", rec.Code, rec.Body.String(), tc.wantCode, tc.wantBody)
			}
		})
	}
}

func (s *stubInterfaces) TraceRoute(context.Context, string, iface.RouteSample) (iface.RouteResult, error) {
	return iface.RouteResult{Device: "uplab", Expected: "original", Revision: 3, Match: true}, nil
}

func TestIngressRouteSample(t *testing.T) {
	handler := New(Config{Interfaces: &stubInterfaces{}})
	path := "/api/v1/interfaces/if_example/policy/trace"
	input := `{"source":"192.0.2.10","destination":"203.0.113.80","ingress":"lanlab"}`
	for _, test := range []struct {
		body, origin string
		status       int
	}{
		{input, "", 200}, {input, "https://outside.example.invalid", 403}, {`{"source":"","source":""}`, "", 400}, {`{"raw":true}`, "", 400},
	} {
		rec := doInterfaceRequest(t, handler, http.MethodPost, path, test.body, map[string]string{"Content-Type": "application/json", "Origin": test.origin})
		if rec.Code != test.status {
			t.Fatalf("trace returned %d, want %d", rec.Code, test.status)
		}
	}
}

func TestNativeInterfaceAddresses(t *testing.T) {
	const path = "/api/v1/interfaces"
	const body = `{"name":"studio","exitMode":"policy","tunIPv4":"198.19.1.9/30"}`
	stub := &stubInterfaces{item: iface.Interface{ID: "if_0123456789abcdef", Name: "studio", ExitMode: iface.ExitModePolicy, State: iface.StateStopped, ConfiguredIPv4: "198.19.1.9/30"}}
	handler := New(Config{Interfaces: stub})
	post := func(body string) *httptest.ResponseRecorder {
		return doInterfaceRequest(t, handler, http.MethodPost, path, body, map[string]string{"Content-Type": "application/json"})
	}
	rec := post(body)
	if rec.Code != 201 || stub.create.TunIPv4 != "198.19.1.9/30" || !strings.Contains(rec.Body.String(), `"configuredIPv4":"198.19.1.9/30"`) || strings.Contains(rec.Body.String(), `"tunIPv4"`) {
		t.Fatal(rec.Code, rec.Body.String())
	}
	for _, invalid := range []string{"null", "false", "50"} {
		if rec = post(strings.Replace(body, `"198.19.1.9/30"`, invalid, 1)); rec.Code != 400 {
			t.Fatal(invalid, rec.Code)
		}
	}
	stub.item.State = iface.StateRunning
	stub.item.TunIPv4 = stub.item.ConfiguredIPv4
	stub.item.TunIPv6 = "fd72:756e:13:109::1/126"
	stub.item.TunMTU = 1500
	stub.item.NetifdProtocol = "tunflow"
	rec = doInterfaceRequest(t, handler, http.MethodGet, path, "", nil)
	for _, s := range []string{`"tunIPv4":"198.19.1.9/30"`, `"tunIPv6":"fd72:756e:13:109::1/126"`, `"tunMTU":1500`, `"netifdProtocol":"tunflow"`} {
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), s) {
			t.Fatal(rec.Code, rec.Body.String())
		}
	}
	stub.err = iface.ErrAddressInUse
	if rec = post(body); rec.Code != 409 || !strings.Contains(rec.Body.String(), "tun_address_in_use") {
		t.Fatal(rec.Code, rec.Body.String())
	}
	stub.err = iface.ErrInvalidAddress
	if rec = post(body); rec.Code != 400 || !strings.Contains(rec.Body.String(), "invalid_tun_address") {
		t.Fatal(rec.Code, rec.Body.String())
	}
}
