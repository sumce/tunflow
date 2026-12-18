package iface

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sumce/tunflow/internal/core"
	"github.com/sumce/tunflow/internal/subscription"
)

const (
	// DefaultSpeedTestURL is a fixed, bounded download endpoint. It is exposed
	// only so a future controller configuration can replace it deliberately;
	// the HTTP API must not accept arbitrary targets from clients.
	DefaultSpeedTestURL      = "https://speed.cloudflare.com/__down?bytes=4194304"
	DefaultSpeedTestMaxBytes = int64(4 << 20)
	DefaultSpeedTestTimeout  = 15 * time.Second
)

var (
	// ErrSpeedTimeout, ErrSpeedUnavailable, ErrSpeedFailed and
	// ErrSpeedCanceled are the stable outcomes of a node speed probe.
	ErrSpeedTimeout     = errors.New("interface: node speed test timed out")
	ErrSpeedUnavailable = errors.New("interface: node speed test unavailable")
	ErrSpeedFailed      = errors.New("interface: node speed test failed")
	ErrSpeedCanceled    = errors.New("interface: node speed test canceled")
)

// SpeedTestOptions bounds one download measurement. The zero value uses the
// fixed default target, a hard 4 MiB read cap and a 15 second overall timeout.
type SpeedTestOptions struct {
	// URL is the HTTPS download target. Empty selects DefaultSpeedTestURL.
	URL string
	// MaxBytes caps body bytes read. Values <= 0 or above 4 MiB are clamped to
	// DefaultSpeedTestMaxBytes.
	MaxBytes int64
	// Timeout bounds the complete probe, including temporary engine startup.
	// Values <= 0 or above 15s are clamped to DefaultSpeedTestTimeout.
	Timeout time.Duration
	// OnProgress, when set, receives the cumulative number of body bytes read.
	OnProgress func(bytes int64)
}

// SpeedTestResult reports only bytes read from the response body. ElapsedMs and
// TTFBMs are measured from the start of the proxy request to the last/first
// body byte respectively. BytesPerSecond is Bytes divided by the real elapsed
// duration (including TTFB).
type SpeedTestResult struct {
	Bytes          int64 `json:"bytes"`
	ElapsedMs      int64 `json:"elapsedMs"`
	TTFBMs         int64 `json:"ttfbMs"`
	BytesPerSecond int64 `json:"bytesPerSecond"`
}

// SpeedBackend is implemented by the platform probe backend. The Linux
// implementation starts the same isolated probe engine used by node delay
// checks and measures through its authenticated loopback mixed proxy.
type SpeedBackend interface {
	ProbeSpeed(ctx context.Context, spec DelaySpec, opts SpeedTestOptions) (SpeedTestResult, error)
}

func normalizeSpeedTestOptions(opts SpeedTestOptions) SpeedTestOptions {
	if strings.TrimSpace(opts.URL) == "" {
		opts.URL = DefaultSpeedTestURL
	}
	if opts.MaxBytes <= 0 || opts.MaxBytes > DefaultSpeedTestMaxBytes {
		opts.MaxBytes = DefaultSpeedTestMaxBytes
	}
	if opts.Timeout <= 0 || opts.Timeout > DefaultSpeedTestTimeout {
		opts.Timeout = DefaultSpeedTestTimeout
	}
	return opts
}

// TestNodeSpeed downloads a bounded body through one node using a short-lived
// isolated Mihomo process. It never changes a running interface, policy route
// or TUN listener. The caller keeps ownership of node credentials; errors
// deliberately contain no configuration, URL credentials or proxy secret.
func (m *Manager) TestNodeSpeed(ctx context.Context, node subscription.Node, opts SpeedTestOptions) (SpeedTestResult, error) {
	opts = normalizeSpeedTestOptions(opts)
	if node.Config == nil {
		return SpeedTestResult{}, fmt.Errorf("%w: node configuration is missing", ErrSpeedFailed)
	}
	if !policyProxy(node.Type) || node.Config["dialer-proxy"] != nil {
		return SpeedTestResult{}, fmt.Errorf("%w: node cannot be used for an isolated speed probe", ErrSpeedUnavailable)
	}
	if _, ok := m.delay.(SpeedBackend); !ok {
		return SpeedTestResult{}, fmt.Errorf("%w: platform backend does not support speed probes", ErrSpeedUnavailable)
	}

	// The timeout covers core lookup/preparation as well as engine startup and
	// the download itself. Parent cancellation remains distinguishable below.
	probeCtx, cancel := context.WithTimeout(ctx, opts.Timeout)
	defer cancel()

	m.mu.Lock()
	if m.shutdown {
		m.mu.Unlock()
		return SpeedTestResult{}, fmt.Errorf("%w: interface runtime is shutting down", ErrSpeedUnavailable)
	}
	version, err := m.preparedCoreLocked(probeCtx)
	if err != nil {
		m.mu.Unlock()
		if ctxErr := speedContextError(probeCtx); ctxErr != nil {
			return SpeedTestResult{}, ctxErr
		}
		return SpeedTestResult{}, fmt.Errorf("%w: inspect prepared core", ErrSpeedFailed)
	}
	if version == "" {
		artifacts, listErr := m.artifacts.ListArtifacts(probeCtx)
		if listErr != nil {
			m.mu.Unlock()
			if ctxErr := speedContextError(probeCtx); ctxErr != nil {
				return SpeedTestResult{}, ctxErr
			}
			return SpeedTestResult{}, fmt.Errorf("%w: list verified cores", ErrSpeedFailed)
		}
		for _, artifact := range artifacts {
			if artifact.OS == core.TargetOS && artifact.Arch == currentArch() {
				version = artifact.Version
				break
			}
		}
		if version == "" {
			m.mu.Unlock()
			return SpeedTestResult{}, subscription.ErrCoreNotPrepared
		}
		if prepareErr := m.prepareCoreLocked(probeCtx, version); prepareErr != nil {
			m.mu.Unlock()
			if ctxErr := speedContextError(probeCtx); ctxErr != nil {
				return SpeedTestResult{}, ctxErr
			}
			return SpeedTestResult{}, fmt.Errorf("%w: prepare core", ErrSpeedFailed)
		}
	}
	binaryPath := m.coreBinaryPath(version)
	m.mu.Unlock()

	result, err := m.runSpeedProbe(probeCtx, binaryPath, node, opts)
	if err == nil {
		if ctxErr := speedContextError(probeCtx); ctxErr != nil {
			return result, ctxErr
		}
		return result, nil
	}
	return result, normalizeSpeedProbeError(probeCtx, err)
}

func (m *Manager) runSpeedProbe(ctx context.Context, binaryPath string, node subscription.Node, opts SpeedTestOptions) (SpeedTestResult, error) {
	backend, ok := m.delay.(SpeedBackend)
	if !ok {
		return SpeedTestResult{}, ErrSpeedUnavailable
	}
	delayRoot := filepath.Join(m.runtimeDir, "node-speed")
	if err := os.MkdirAll(delayRoot, 0o700); err != nil {
		return SpeedTestResult{}, fmt.Errorf("%w: create probe directory", ErrSpeedFailed)
	}
	dir, err := os.MkdirTemp(delayRoot, "probe-*")
	if err != nil {
		return SpeedTestResult{}, fmt.Errorf("%w: create probe directory", ErrSpeedFailed)
	}
	defer os.RemoveAll(dir)

	controlPort, err := reserveLoopbackPort()
	if err != nil {
		return SpeedTestResult{}, fmt.Errorf("%w: reserve probe controller port", ErrSpeedFailed)
	}
	proxyPort := 0
	for attempt := 0; attempt < 5; attempt++ {
		port, reserveErr := reserveLoopbackPort()
		if reserveErr != nil {
			return SpeedTestResult{}, fmt.Errorf("%w: reserve probe proxy port", ErrSpeedFailed)
		}
		if port != controlPort {
			proxyPort = port
			break
		}
	}
	if proxyPort == 0 {
		return SpeedTestResult{}, fmt.Errorf("%w: reserve distinct probe proxy port", ErrSpeedUnavailable)
	}
	secret, err := newDelaySecret()
	if err != nil {
		return SpeedTestResult{}, fmt.Errorf("%w: generate probe secret", ErrSpeedFailed)
	}
	spec := DelaySpec{
		BinaryPath:     binaryPath,
		RuntimeDir:     dir,
		ConfigPath:     filepath.Join(dir, "config.yaml"),
		LogPath:        filepath.Join(dir, "probe.log"),
		ControlPort:    controlPort,
		Secret:         secret,
		ProxyName:      "tf-probe-proxy",
		ProxyGroup:     "TF-Probe",
		MixedProxyPort: proxyPort,
	}
	if err := writeDelayConfig(spec, node); err != nil {
		return SpeedTestResult{}, fmt.Errorf("%w: write probe config", ErrSpeedFailed)
	}
	result, err := backend.ProbeSpeed(ctx, spec, opts)
	if err != nil {
		return result, normalizeSpeedProbeError(ctx, err)
	}
	return result, nil
}

func speedContextError(ctx context.Context) error {
	switch err := ctx.Err(); {
	case errors.Is(err, context.Canceled):
		return fmt.Errorf("%w: %w", ErrSpeedCanceled, err)
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("%w: %w", ErrSpeedTimeout, err)
	default:
		return nil
	}
}

func normalizeSpeedProbeError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if ctxErr := speedContextError(ctx); ctxErr != nil {
		return ctxErr
	}
	switch {
	case errors.Is(err, ErrSpeedTimeout), errors.Is(err, ErrSpeedUnavailable),
		errors.Is(err, ErrSpeedFailed), errors.Is(err, ErrSpeedCanceled):
		return err
	case errors.Is(err, context.Canceled):
		return fmt.Errorf("%w: %w", ErrSpeedCanceled, context.Canceled)
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("%w: %w", ErrSpeedTimeout, context.DeadlineExceeded)
	case errors.Is(err, ErrProbeTimeout):
		return fmt.Errorf("%w: %w", ErrSpeedTimeout, ErrProbeTimeout)
	case errors.Is(err, ErrProbeUnavailable):
		return fmt.Errorf("%w: %w", ErrSpeedUnavailable, ErrProbeUnavailable)
	case errors.Is(err, subscription.ErrCoreNotPrepared):
		return subscription.ErrCoreNotPrepared
	default:
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			return fmt.Errorf("%w: %w", ErrSpeedTimeout, context.DeadlineExceeded)
		}
		return fmt.Errorf("%w: probe failed", ErrSpeedFailed)
	}
}

// measureSpeed downloads opts.URL through an authenticated HTTP proxy. It
// counts only bytes read from the response body, stops at opts.MaxBytes and
// reports the first body byte as TTFB. proxyURL contains the probe secret, so
// it is never included in an error or log message.
func measureSpeed(ctx context.Context, proxyURL *url.URL, opts SpeedTestOptions) (SpeedTestResult, error) {
	opts = normalizeSpeedTestOptions(opts)
	if proxyURL == nil || proxyURL.Host == "" {
		return SpeedTestResult{}, fmt.Errorf("%w: probe proxy is missing", ErrSpeedUnavailable)
	}
	target, err := url.Parse(opts.URL)
	if err != nil || (target.Scheme != "http" && target.Scheme != "https") || target.Host == "" || target.User != nil {
		return SpeedTestResult{}, fmt.Errorf("%w: invalid speed target", ErrSpeedFailed)
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, opts.Timeout)
		defer cancel()
	}

	transport := &http.Transport{
		Proxy:                  http.ProxyURL(proxyURL),
		DisableKeepAlives:      true,
		DisableCompression:     true,
		MaxResponseHeaderBytes: 16 << 10,
		ForceAttemptHTTP2:      false,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	start := time.Now()
	var (
		result    SpeedTestResult
		firstByte time.Time
	)
	finish := func() SpeedTestResult {
		elapsed := time.Since(start)
		result.ElapsedMs = elapsed.Milliseconds()
		if !firstByte.IsZero() {
			result.TTFBMs = firstByte.Sub(start).Milliseconds()
		}
		if elapsed > 0 {
			result.BytesPerSecond = int64(float64(result.Bytes) / elapsed.Seconds())
		}
		return result
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return SpeedTestResult{}, fmt.Errorf("%w: build speed request", ErrSpeedFailed)
	}
	// Ask for the identity representation so progress and the cap count bytes
	// actually transferred rather than a decompressed body.
	req.Header.Set("Accept-Encoding", "identity")
	res, err := client.Do(req)
	if err != nil {
		return finish(), classifySpeedRequestError(ctx, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
		return finish(), fmt.Errorf("%w: speed target returned HTTP %d", ErrSpeedUnavailable, res.StatusCode)
	}

	limited := io.LimitReader(res.Body, opts.MaxBytes)
	buffer := make([]byte, 32<<10)
	for result.Bytes < opts.MaxBytes {
		n, readErr := limited.Read(buffer)
		if n > 0 {
			if firstByte.IsZero() {
				firstByte = time.Now()
			}
			result.Bytes += int64(n)
			if opts.OnProgress != nil {
				opts.OnProgress(result.Bytes)
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return finish(), classifySpeedReadError(ctx, readErr)
		}
	}
	if result.Bytes == 0 {
		return finish(), fmt.Errorf("%w: empty speed response", ErrSpeedFailed)
	}
	return finish(), nil
}

func classifySpeedRequestError(ctx context.Context, err error) error {
	if ctxErr := speedContextError(ctx); ctxErr != nil {
		return ctxErr
	}
	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("%w: %w", ErrSpeedCanceled, context.Canceled)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: %w", ErrSpeedTimeout, context.DeadlineExceeded)
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return fmt.Errorf("%w: %w", ErrSpeedTimeout, context.DeadlineExceeded)
	}
	return fmt.Errorf("%w: proxy request failed", ErrSpeedUnavailable)
}

func classifySpeedReadError(ctx context.Context, err error) error {
	if ctxErr := speedContextError(ctx); ctxErr != nil {
		return ctxErr
	}
	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("%w: %w", ErrSpeedCanceled, context.Canceled)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: %w", ErrSpeedTimeout, context.DeadlineExceeded)
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return fmt.Errorf("%w: %w", ErrSpeedTimeout, context.DeadlineExceeded)
	}
	return fmt.Errorf("%w: read speed response body", ErrSpeedFailed)
}
