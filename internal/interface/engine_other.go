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

func (unsupportedBackend) StartEngine(context.Context, EngineSpec) (EngineHandle, error) {
	return nil, unsupported()
}

func (unsupportedBackend) InstallPolicy(context.Context, EngineSpec) error { return unsupported() }

func (unsupportedBackend) RepairPolicy(context.Context, EngineSpec) error { return unsupported() }

func (unsupportedBackend) VerifyPolicy(context.Context, EngineSpec) error { return unsupported() }

func (unsupportedBackend) StopEngine(context.Context, EngineHandle) error { return nil }

func (unsupportedBackend) RemovePolicy(context.Context, EngineSpec) error { return nil }

func (unsupportedBackend) RemoveDevice(context.Context, EngineSpec) error { return nil }
