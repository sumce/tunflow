//go:build !linux

package iface

import (
	"context"
	"fmt"
	"runtime"
)

type unsupportedDelayBackend struct{}

func newPlatformDelayBackend() DelayBackend { return unsupportedDelayBackend{} }

func (unsupportedDelayBackend) ProbeNode(context.Context, DelaySpec) (int, error) {
	return 0, fmt.Errorf("node delay checks are only implemented on Linux (current: %s)", runtime.GOOS)
}

func (unsupportedDelayBackend) ProbeSpeed(context.Context, DelaySpec, SpeedTestOptions) (SpeedTestResult, error) {
	return SpeedTestResult{}, fmt.Errorf("%w: speed checks are only implemented on Linux (current: %s)", ErrSpeedUnavailable, runtime.GOOS)
}
