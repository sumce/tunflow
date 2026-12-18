//go:build !linux

package iface

import (
	"context"
	"fmt"
	"math"
	"runtime"
)

type unsupportedBackend struct{}

func newPlatformBackend() Backend { return unsupportedBackend{} }

func unsupported() error {
	return fmt.Errorf("%w: TUN/policy runtime is only implemented on Linux (current: %s)", ErrBackend, runtime.GOOS)
}

func (unsupportedBackend) FreeBytes(string) (uint64, error) { return math.MaxUint64, nil }

func (unsupportedBackend) VerifyCore(context.Context, string, string) error { return unsupported() }

func (unsupportedBackend) CheckConflicts(context.Context, EngineSpec) error { return nil }

func (unsupportedBackend) ProtectTraffic(context.Context, EngineSpec) error { return unsupported() }
func (unsupportedBackend) ReleaseTraffic(context.Context, string) error     { return nil }

func (unsupportedBackend) StartEngine(context.Context, EngineSpec) (EngineHandle, error) {
	return nil, unsupported()
}

func (unsupportedBackend) InstallPolicy(context.Context, EngineSpec) error { return unsupported() }

func (unsupportedBackend) RepairPolicy(context.Context, EngineSpec) error { return unsupported() }

func (unsupportedBackend) VerifyPolicy(context.Context, EngineSpec) error { return unsupported() }

func (unsupportedBackend) DiagnosePolicy(context.Context, EngineSpec) []DiagnosticCheck {
	return []DiagnosticCheck{
		{ID: "tun", Status: DiagnosticSkipped, Message: "TUN diagnostics require Linux"},
		{ID: "policyRule", Status: DiagnosticSkipped, Message: "policy routing diagnostics require Linux"},
		{ID: "policyRoute", Status: DiagnosticSkipped, Message: "policy routing diagnostics require Linux"},
		{ID: "nftables", Status: DiagnosticSkipped, Message: "nftables diagnostics require Linux"},
		{ID: "firewall4", Status: DiagnosticSkipped, Message: "firewall4 diagnostics require Linux"},
	}
}

func (unsupportedBackend) StopEngine(context.Context, EngineHandle) error { return nil }

func (unsupportedBackend) RemovePolicy(context.Context, EngineSpec) error { return nil }

func (unsupportedBackend) RemoveDevice(context.Context, EngineSpec) error { return nil }

func routeDevice(context.Context, RouteSample) (string, error) { return "", unsupported() }
