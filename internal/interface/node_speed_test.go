package iface

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/sumce/tunflow/internal/subscription"
)

func TestSpeedDefaults(t *testing.T) {
	if DefaultSpeedTestURL != "https://speed.cloudflare.com/__down?bytes=4194304" {
		t.Fatalf("default speed URL = %q", DefaultSpeedTestURL)
	}
	if DefaultSpeedTestMaxBytes != 4<<20 || DefaultSpeedTestTimeout != 15*time.Second {
		t.Fatalf("speed limits = %d bytes / %v", DefaultSpeedTestMaxBytes, DefaultSpeedTestTimeout)
	}
	opts := normalizeSpeedTestOptions(SpeedTestOptions{MaxBytes: DefaultSpeedTestMaxBytes * 10, Timeout: time.Minute})
	if opts.URL != DefaultSpeedTestURL || opts.MaxBytes != DefaultSpeedTestMaxBytes || opts.Timeout != DefaultSpeedTestTimeout {
		t.Fatalf("normalized options = %+v", opts)
	}
}

func TestSpeedProbeConfigUsesOnlyLoopbackAuthenticatedMixedPort(t *testing.T) {
	node := testNode("nd_hk", "HK-1", "trojan", "203.0.113.20", 443)
	spec := DelaySpec{
		RuntimeDir: t.TempDir(), ConfigPath: filepath.Join(t.TempDir(), "config.yaml"),
		LogPath: "probe.log", ControlPort: 19090, Secret: "fixture-secret",
		ProxyName: "tf-probe-proxy", ProxyGroup: "TF-Probe",
		MixedProxyPort: 19091,
	}
	if err := writeDelayConfig(spec, node); err != nil {
		t.Fatalf("writeDelayConfig: %v", err)
	}
	data, err := os.ReadFile(spec.ConfigPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	text := string(data)
	for _, unwanted := range []string{"listeners:", "auto-route", "tun:"} {
		if strings.Contains(text, unwanted) {
			t.Fatalf("speed config unexpectedly contains %q:\n%s", unwanted, text)
		}
	}
	var raw map[string]any
	if err := yaml.Unmarshal(data, &raw); err != nil {
		t.Fatalf("decode config: %v", err)
	}
	checks := map[string]string{
		"mixed-port": "19091", "port": "0", "socks-port": "0", "tproxy-port": "0",
		"bind-address": "127.0.0.1", "allow-lan": "false",
		"authentication":      "- probe:fixture-secret",
		"external-controller": "127.0.0.1:19090",
	}
	for key, want := range checks {
		if got := strings.TrimSpace(strings.ReplaceAll(strings.TrimSpace(toYAMLValue(raw[key])), "\n", " ")); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
}

// toYAMLValue makes map values comparable without depending on YAML scalar Go
// types (for example int vs uint64).
func toYAMLValue(value any) string {
	encoded, _ := yaml.Marshal(value)
	return strings.TrimSpace(string(encoded))
}

func proxyURLForTest(t *testing.T, server *httptest.Server, secret string) *url.URL {
	t.Helper()
	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("parse proxy URL: %v", err)
	}
	parsed.User = url.UserPassword("probe", secret)
	return parsed
}

func TestMeasureSpeedReadsBoundedBodyThroughProxy(t *testing.T) {
	const (
		bodySize = 6000
		maxBytes = 4096
		secret   = "fixture-secret"
	)
	var sawProxyAuth, sawTarget atomic.Bool
	expectedAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("probe:"+secret))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") == expectedAuth {
			sawProxyAuth.Store(true)
		}
		if r.URL.Host == "speed.example.invalid" && r.URL.Path == "/payload" {
			sawTarget.Store(true)
		}
		w.Header().Set("Content-Length", "6000")
		w.WriteHeader(http.StatusOK)
		time.Sleep(15 * time.Millisecond)
		payload := bytes.Repeat([]byte("x"), bodySize)
		flusher, _ := w.(http.Flusher)
		for offset := 0; offset < len(payload); offset += 1024 {
			end := min(offset+1024, len(payload))
			if _, err := w.Write(payload[offset:end]); err != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	defer server.Close()

	var progress []int64
	result, err := measureSpeed(context.Background(), proxyURLForTest(t, server, secret), SpeedTestOptions{
		URL: "http://speed.example.invalid/payload", MaxBytes: maxBytes, Timeout: 2 * time.Second,
		OnProgress: func(bytes int64) { progress = append(progress, bytes) },
	})
	if err != nil {
		t.Fatalf("measureSpeed: %v", err)
	}
	if !sawProxyAuth.Load() {
		t.Error("request did not carry proxy authentication")
	}
	if !sawTarget.Load() {
		t.Error("request was not sent through the configured HTTP proxy")
	}
	if result.Bytes != maxBytes {
		t.Fatalf("bytes = %d, want %d (body was %d)", result.Bytes, maxBytes, bodySize)
	}
	if len(progress) == 0 || progress[0] <= 0 || progress[len(progress)-1] != result.Bytes {
		t.Fatalf("progress = %v, result bytes = %d", progress, result.Bytes)
	}
	for i := 1; i < len(progress); i++ {
		if progress[i] < progress[i-1] {
			t.Fatalf("progress decreased: %v", progress)
		}
	}
	if result.TTFBMs <= 0 || result.ElapsedMs < result.TTFBMs {
		t.Fatalf("latency fields = ttfb %dms elapsed %dms", result.TTFBMs, result.ElapsedMs)
	}
	if result.BytesPerSecond <= 0 {
		t.Fatalf("bytes/sec = %d", result.BytesPerSecond)
	}
}

func TestMeasureSpeedTimeoutAndCancellation(t *testing.T) {
	newBlockingProxy := func(t *testing.T) (*httptest.Server, *url.URL, <-chan struct{}) {
		t.Helper()
		started := make(chan struct{}, 1)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case started <- struct{}{}:
			default:
			}
			<-r.Context().Done()
		}))
		return server, proxyURLForTest(t, server, "fixture-secret"), started
	}

	t.Run("timeout", func(t *testing.T) {
		server, proxyURL, _ := newBlockingProxy(t)
		defer server.Close()
		_, err := measureSpeed(context.Background(), proxyURL, SpeedTestOptions{
			URL: "http://speed.example.invalid/slow", Timeout: 40 * time.Millisecond,
		})
		if !errors.Is(err, ErrSpeedTimeout) || errors.Is(err, ErrSpeedCanceled) {
			t.Fatalf("timeout error = %v", err)
		}
	})

	t.Run("caller cancellation", func(t *testing.T) {
		server, proxyURL, started := newBlockingProxy(t)
		defer server.Close()
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			<-started
			cancel()
		}()
		_, err := measureSpeed(ctx, proxyURL, SpeedTestOptions{
			URL: "http://speed.example.invalid/slow", Timeout: 2 * time.Second,
		})
		if !errors.Is(err, ErrSpeedCanceled) || !errors.Is(err, context.Canceled) || errors.Is(err, ErrSpeedTimeout) {
			t.Fatalf("cancellation error = %v", err)
		}
	})
}

func TestMeasureSpeedClassifiesStatusAndReadFailures(t *testing.T) {
	t.Run("non-200", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
		}))
		defer server.Close()
		_, err := measureSpeed(context.Background(), proxyURLForTest(t, server, "fixture-secret"), SpeedTestOptions{
			URL: "http://speed.example.invalid/status", Timeout: time.Second,
		})
		if !errors.Is(err, ErrSpeedUnavailable) {
			t.Fatalf("status error = %v", err)
		}
	})

	t.Run("truncated body", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "1000")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("0123456789"))
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
		}))
		defer server.Close()
		result, err := measureSpeed(context.Background(), proxyURLForTest(t, server, "fixture-secret"), SpeedTestOptions{
			URL: "http://speed.example.invalid/short", Timeout: time.Second,
		})
		if !errors.Is(err, ErrSpeedFailed) || result.Bytes != 10 {
			t.Fatalf("read failure = result %+v err %v", result, err)
		}
	})
}

type fakeSpeedDelayBackend struct {
	fakeDelayBackend
	speedResult SpeedTestResult
	speedErr    error
	speedOpts   SpeedTestOptions
	speedCalls  int
	block       bool
}

func (f *fakeSpeedDelayBackend) ProbeSpeed(ctx context.Context, spec DelaySpec, opts SpeedTestOptions) (SpeedTestResult, error) {
	f.spec = spec
	f.speedOpts = opts
	f.speedCalls++
	if data, err := os.ReadFile(spec.ConfigPath); err == nil {
		f.config = string(data)
	}
	if f.block {
		<-ctx.Done()
		return SpeedTestResult{}, ctx.Err()
	}
	if f.speedErr != nil {
		return SpeedTestResult{}, f.speedErr
	}
	if opts.OnProgress != nil && f.speedResult.Bytes > 0 {
		opts.OnProgress(f.speedResult.Bytes)
	}
	return f.speedResult, nil
}

func TestManagerNodeSpeedUsesIsolatedBackend(t *testing.T) {
	provider := &fakeNodeProvider{nodes: map[string]subscription.Node{
		"nd_hk": testNode("nd_hk", "HK-1", "trojan", "203.0.113.20", 443),
	}}
	manager, _ := newTestManagerWithNodes(t, provider)
	probe := &fakeSpeedDelayBackend{speedResult: SpeedTestResult{
		Bytes: 2048, ElapsedMs: 200, TTFBMs: 30, BytesPerSecond: 10240,
	}}
	manager.delay = probe
	if _, err := manager.PrepareCore(context.Background(), "v1.19.35"); err != nil {
		t.Fatalf("PrepareCore: %v", err)
	}
	var progress int64
	result, err := manager.TestNodeSpeed(context.Background(), provider.nodes["nd_hk"], SpeedTestOptions{
		OnProgress: func(bytes int64) { progress = bytes },
	})
	if err != nil {
		t.Fatalf("TestNodeSpeed: %v", err)
	}
	if result.Bytes != 2048 || result.BytesPerSecond != 10240 || progress != 2048 {
		t.Fatalf("result = %+v, progress = %d", result, progress)
	}
	if probe.speedCalls != 1 || probe.spec.MixedProxyPort <= 0 || probe.spec.ControlPort <= 0 ||
		probe.spec.MixedProxyPort == probe.spec.ControlPort || probe.spec.Exit != nil {
		t.Fatalf("probe spec = %+v", probe.spec)
	}
	for _, want := range []string{
		"mixed-port: " + strconv.Itoa(probe.spec.MixedProxyPort),
		"bind-address: 127.0.0.1",
		"external-controller: 127.0.0.1:" + strconv.Itoa(probe.spec.ControlPort),
		"authentication:",
		"- probe:" + probe.spec.Secret,
	} {
		if !strings.Contains(probe.config, want) {
			t.Errorf("probe config is missing %q:\n%s", want, probe.config)
		}
	}
	if strings.Contains(probe.config, "listeners:") || strings.Contains(probe.config, "auto-route") {
		t.Errorf("speed probe config configures a TUN listener:\n%s", probe.config)
	}
}

func TestManagerNodeSpeedErrorClassification(t *testing.T) {
	provider := &fakeNodeProvider{nodes: map[string]subscription.Node{
		"nd_hk": testNode("nd_hk", "HK-1", "trojan", "203.0.113.20", 443),
	}}
	manager, _ := newTestManagerWithNodes(t, provider)
	probe := &fakeSpeedDelayBackend{}
	manager.delay = probe
	if _, err := manager.PrepareCore(context.Background(), "v1.19.35"); err != nil {
		t.Fatalf("PrepareCore: %v", err)
	}
	node := provider.nodes["nd_hk"]
	cases := []struct {
		name string
		err  error
		want error
	}{
		{"probe timeout", ErrProbeTimeout, ErrSpeedTimeout},
		{"probe unavailable", ErrProbeUnavailable, ErrSpeedUnavailable},
		{"probe failed", errors.New("raw probe failure"), ErrSpeedFailed},
		{"context canceled", context.Canceled, ErrSpeedCanceled},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			probe.speedErr = test.err
			_, err := manager.TestNodeSpeed(context.Background(), node, SpeedTestOptions{})
			if !errors.Is(err, test.want) {
				t.Fatalf("error = %v, want %v", err, test.want)
			}
		})
	}

	t.Run("overall timeout", func(t *testing.T) {
		probe.speedErr = nil
		probe.block = true
		_, err := manager.TestNodeSpeed(context.Background(), node, SpeedTestOptions{Timeout: 20 * time.Millisecond})
		if !errors.Is(err, ErrSpeedTimeout) || errors.Is(err, ErrSpeedCanceled) {
			t.Fatalf("overall timeout error = %v", err)
		}
	})
}
