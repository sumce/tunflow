//go:build linux

package iface

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"syscall"
	"time"
)

type linuxDelayBackend struct{}

func newPlatformDelayBackend() DelayBackend { return linuxDelayBackend{} }

// startLinuxProbe owns one short-lived isolated Mihomo process. The returned
// stop function terminates it and must be deferred by the caller.
func startLinuxProbe(ctx context.Context, spec DelaySpec) (string, *http.Client, func(), error) {
	logFile, err := os.OpenFile(spec.LogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return "", nil, nil, fmt.Errorf("%w: open probe log", ErrProbeUnavailable)
	}
	cmd := exec.Command(spec.BinaryPath, "-d", spec.RuntimeDir, "-f", spec.ConfigPath)
	cmd.Dir = spec.RuntimeDir
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return "", nil, nil, fmt.Errorf("%w: start probe engine", ErrProbeUnavailable)
	}
	_ = logFile.Close()
	handle := &processHandle{cmd: cmd, done: make(chan struct{})}
	go func() {
		handle.err = cmd.Wait()
		close(handle.done)
	}()

	baseURL := fmt.Sprintf("http://127.0.0.1:%d", spec.ControlPort)
	transport := &http.Transport{Proxy: nil}
	client := &http.Client{Transport: transport}
	stop := func() {
		transport.CloseIdleConnections()
		(linuxBackend{}).stopProcess(handle)
	}
	if err := waitForDelayAPI(ctx, handle, client, baseURL, spec.Secret); err != nil {
		stop()
		if ctx.Err() != nil {
			return "", nil, nil, ctx.Err()
		}
		return "", nil, nil, fmt.Errorf("%w: %v", ErrProbeUnavailable, err)
	}

	// /version can respond before the proxy registry is ready, including
	// for a single manually tested node. A startup 404 is not a failed dial.
	if err := waitForAdapter(ctx, client, baseURL, spec); err != nil {
		stop()
		return "", nil, nil, err
	}
	return baseURL, client, stop, nil
}

func (linuxDelayBackend) ProbeNode(ctx context.Context, spec DelaySpec) (int, error) {
	baseURL, client, stop, err := startLinuxProbe(ctx, spec)
	if err != nil {
		return 0, err
	}
	defer stop()
	if spec.Exit != nil {
		return resolveExit(ctx, spec)
	}
	return probeTargets(ctx, client, baseURL, spec)
}

func (linuxDelayBackend) ProbeSpeed(ctx context.Context, spec DelaySpec, opts SpeedTestOptions) (SpeedTestResult, error) {
	if spec.MixedProxyPort <= 0 {
		return SpeedTestResult{}, fmt.Errorf("%w: probe mixed proxy port is missing", ErrSpeedUnavailable)
	}
	_, _, stop, err := startLinuxProbe(ctx, spec)
	if err != nil {
		return SpeedTestResult{}, err
	}
	defer stop()
	proxyURL := &url.URL{
		Scheme: "http",
		Host:   fmt.Sprintf("127.0.0.1:%d", spec.MixedProxyPort),
		User:   url.UserPassword("probe", spec.Secret),
	}
	return measureSpeed(ctx, proxyURL, opts)
}

// Reuse one isolated Mihomo instance. A switch should still work when one
// destination is blocked. Manual latency measurements keep a fixed target.
func probeTargets(ctx context.Context, client *http.Client, baseURL string, spec DelaySpec) (int, error) {
	delay, err := requestDelay(ctx, client, baseURL, spec, delayTargetURL)
	if err != nil && spec.Preflight && ctx.Err() == nil {
		return requestDelay(ctx, client, baseURL, spec, "https://www.cloudflare.com/cdn-cgi/trace")
	}
	return delay, err
}

func requestDelay(ctx context.Context, client *http.Client, baseURL string, spec DelaySpec, target string) (int, error) {
	delayCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	endpoint := fmt.Sprintf("%s/proxies/%s/delay?timeout=5000&url=%s",
		baseURL, url.PathEscape(spec.ProxyName), url.QueryEscape(target))
	request, err := http.NewRequestWithContext(delayCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, fmt.Errorf("build delay request")
	}
	request.Header.Set("Authorization", "Bearer "+spec.Secret)
	response, err := client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		if delayCtx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
			return 0, fmt.Errorf("%w: delay request failed", ErrProbeTimeout)
		}
		return 0, fmt.Errorf("%w: delay request failed", ErrProbeUnavailable)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		if response.StatusCode == http.StatusRequestTimeout || response.StatusCode == http.StatusGatewayTimeout {
			return 0, fmt.Errorf("%w: delay check returned HTTP %d", ErrProbeTimeout, response.StatusCode)
		}
		return 0, fmt.Errorf("%w: delay check returned HTTP %d", ErrProbeUnavailable, response.StatusCode)
	}
	var payload struct {
		Delay *int `json:"delay"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&payload); err != nil {
		return 0, fmt.Errorf("%w: invalid delay response", ErrProbeUnavailable)
	}
	if payload.Delay == nil || *payload.Delay < 0 {
		return 0, fmt.Errorf("%w: invalid delay result", ErrProbeUnavailable)
	}
	return *payload.Delay, nil
}

func waitForAdapter(ctx context.Context, client *http.Client, baseURL string, spec DelaySpec) error {
	// A group may initially select its first member even if it is down.
	// Let the isolated engine sample automatic members before using the
	// selected path. Always require the subsequent end-to-end delay probe.
	ready, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	registered := false
	for {
		req, err := http.NewRequestWithContext(ready, http.MethodGet, baseURL+"/proxies", nil)
		if err != nil {
			return ErrProbeUnavailable
		}
		req.Header.Set("Authorization", "Bearer "+spec.Secret)
		resp, err := client.Do(req)
		if err == nil {
			proxies, decodeErr := readAdapters(resp.Body)
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK && decodeErr == nil {
				_, registered = proxies[spec.ProxyName]
				sampled := registered
				for _, name := range spec.HealthMembers {
					if len(proxies[name].History) == 0 {
						sampled = false
						break
					}
				}
				if sampled {
					return nil
				}
			} else if resp.StatusCode != http.StatusNotFound {
				return ErrProbeUnavailable
			}
		}
		select {
		case <-ready.Done():
			// Slow checks should not consume the rest of the probe budget.
			if registered && ctx.Err() == nil {
				return nil
			}
			return ErrProbeUnavailable
		case <-ticker.C:
		}
	}
}
