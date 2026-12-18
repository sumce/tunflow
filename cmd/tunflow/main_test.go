package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sumce/tunflow/web"
)

type listenCall struct {
	requested string
	actual    string
}

// fakeListener replaces listenFunc for a test. It records the requested
// address and binds an ephemeral loopback port so the test never races with
// other processes for a fixed port.
func fakeListener(t *testing.T) <-chan listenCall {
	t.Helper()
	calls := make(chan listenCall, 1)
	previous := listenFunc
	listenFunc = func(network, address string) (net.Listener, error) {
		ln, err := net.Listen(network, "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		calls <- listenCall{requested: address, actual: ln.Addr().String()}
		return ln, nil
	}
	t.Cleanup(func() { listenFunc = previous })
	return calls
}

func waitListenCall(t *testing.T, calls <-chan listenCall) listenCall {
	t.Helper()
	select {
	case call := <-calls:
		return call
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for the listener to be created")
		return listenCall{}
	}
}

func waitForRun(t *testing.T, errCh <-chan error, timeout time.Duration) error {
	t.Helper()
	select {
	case err := <-errCh:
		return err
	case <-time.After(timeout):
		t.Fatalf("run did not return within %s", timeout)
		return nil
	}
}

// waitForHealth polls the health endpoint until the server is accepting
// connections. Serve starts asynchronously after the listener is bound, so a
// brief retry loop avoids a flaky first request.
func waitForHealth(t *testing.T, baseURL string) *http.Response {
	t.Helper()
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(10 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		resp, err := client.Get(baseURL + "/api/v1/health")
		if err == nil {
			return resp
		}
		lastErr = err
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("server at %s did not become reachable: %v", baseURL, lastErr)
	return nil
}

func getBody(t *testing.T, client *http.Client, url string) (int, string, http.Header) {
	t.Helper()
	resp, err := client.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body of %s: %v", url, err)
	}
	return resp.StatusCode, string(body), resp.Header
}

func writeUIFile(t *testing.T, dir, marker string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html><html><body>"+marker+"</body></html>"), 0o644); err != nil {
		t.Fatalf("write index.html: %v", err)
	}
}

func parseLogLines(t *testing.T, raw string) []map[string]any {
	t.Helper()
	var entries []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("log line is not JSON (%v): %q", err, line)
		}
		entries = append(entries, entry)
	}
	return entries
}

func findLog(entries []map[string]any, msg string) map[string]any {
	for _, entry := range entries {
		if entry["msg"] == msg {
			return entry
		}
	}
	return nil
}

func TestRunDefaultsFromEnvironmentAndShutsDownGracefully(t *testing.T) {
	calls := fakeListener(t)

	uiDir := t.TempDir()
	writeUIFile(t, uiDir, "env-ui-marker")
	dataDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dataDir, "keep.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	// All configuration comes from the environment; no flags are passed.
	t.Setenv("TUNFLOW_LISTEN", "127.0.0.1:18080")
	t.Setenv("TUNFLOW_WEB_DIR", uiDir)
	t.Setenv("TUNFLOW_DATA_DIR", dataDir)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var stderr bytes.Buffer
	errCh := make(chan error, 1)
	go func() {
		errCh <- run(ctx, nil, &stderr)
	}()

	call := waitListenCall(t, calls)
	if call.requested != "127.0.0.1:18080" {
		t.Errorf("listen address = %q, want TUNFLOW_LISTEN value 127.0.0.1:18080", call.requested)
	}
	baseURL := "http://" + call.actual
	client := &http.Client{Timeout: 2 * time.Second}

	// Health: default version, UTC RFC3339 timestamp, required fields.
	resp := waitForHealth(t, baseURL)
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatalf("read health body: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/health = %d, want 200; body = %q", resp.StatusCode, body)
	}
	var health struct {
		Status  string `json:"status"`
		Name    string `json:"name"`
		Version string `json:"version"`
		Time    string `json:"time"`
	}
	if err := json.Unmarshal(body, &health); err != nil {
		t.Fatalf("health body is not JSON (%v): %q", err, body)
	}
	if health.Status != "ok" || health.Name != "tunflow" {
		t.Errorf("health = %+v, want status ok and name tunflow", health)
	}
	if health.Version != "0.0.1-dev" {
		t.Errorf("health version = %q, want default 0.0.1-dev", health.Version)
	}
	if !strings.HasSuffix(health.Time, "Z") {
		t.Errorf("health time = %q, want UTC RFC3339", health.Time)
	}
	if _, err := time.Parse(time.RFC3339, health.Time); err != nil {
		t.Errorf("health time %q is not RFC3339: %v", health.Time, err)
	}

	// TUNFLOW_WEB_DIR is served from disk.
	status, page, headers := getBody(t, client, baseURL+"/")
	if status != http.StatusOK || !strings.Contains(page, "env-ui-marker") {
		t.Errorf("GET / = %d body %q; want the disk WebUI", status, page)
	}
	if ct := headers.Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Errorf("GET / Content-Type = %q, want text/html", ct)
	}
	status, page, _ = getBody(t, client, baseURL+"/interfaces")
	if status != http.StatusOK || !strings.Contains(page, "env-ui-marker") {
		t.Errorf("GET /interfaces = %d body %q; want SPA fallback", status, page)
	}
	status, page, _ = getBody(t, client, baseURL+"/api/v1/unknown")
	if status != http.StatusNotFound || !strings.Contains(page, `"not_found"`) {
		t.Errorf("GET /api/v1/unknown = %d body %q; want JSON 404", status, page)
	}
	if strings.Contains(page, "env-ui-marker") {
		t.Error("API 404 fell back to the WebUI")
	}

	// TUNFLOW_DATA_DIR is where the SQLite database is created.
	dbPath := filepath.Join(dataDir, "tunflow.db")
	if info, err := os.Stat(dbPath); err != nil {
		t.Errorf("database %q was not created: %v", dbPath, err)
	} else if info.IsDir() {
		t.Errorf("database path %q is a directory", dbPath)
	}

	// Cancel the context to trigger graceful shutdown.
	cancel()
	if err := waitForRun(t, errCh, 15*time.Second); err != nil {
		t.Fatalf("run() after cancellation = %v, want nil", err)
	}

	// Structured lifecycle logs.
	entries := parseLogLines(t, stderr.String())
	start := findLog(entries, "starting tunflow controller")
	if start == nil {
		t.Fatalf("startup log entry missing; logs: %s", stderr.String())
	}
	if start["version"] != "0.0.1-dev" {
		t.Errorf("startup log version = %v, want 0.0.1-dev", start["version"])
	}
	if start["listen"] != call.actual {
		t.Errorf("startup log listen = %v, want %s", start["listen"], call.actual)
	}
	if start["data_dir"] != dataDir {
		t.Errorf("startup log data_dir = %v, want %s", start["data_dir"], dataDir)
	}
	if start["database"] != dbPath {
		t.Errorf("startup log database = %v, want %s", start["database"], dbPath)
	}
	if start["webui_source"] != "disk" {
		t.Errorf("startup log webui_source = %v, want disk", start["webui_source"])
	}
	// The flag mirrors whether the build embedded WebUI assets; tests run both
	// with and without -tags embedweb.
	if start["webui_embedded"] != web.Embedded() {
		t.Errorf("startup log webui_embedded = %v, want %v for this build", start["webui_embedded"], web.Embedded())
	}
	if findLog(entries, "shutdown requested; draining HTTP connections") == nil {
		t.Errorf("shutdown log entry missing; logs: %s", stderr.String())
	}
	if findLog(entries, "tunflow controller stopped") == nil {
		t.Errorf("stopped log entry missing; logs: %s", stderr.String())
	}
	if findLog(entries, "http request") == nil {
		t.Errorf("request log entries missing; logs: %s", stderr.String())
	}
}

func TestRunFlagsOverrideEnvironment(t *testing.T) {
	calls := fakeListener(t)

	envDataDir := t.TempDir()
	flagDataDir := t.TempDir()
	envUIDir := t.TempDir()
	writeUIFile(t, envUIDir, "env-ui-marker")
	flagUIDir := t.TempDir()
	writeUIFile(t, flagUIDir, "flag-ui-marker")

	t.Setenv("TUNFLOW_LISTEN", "127.0.0.1:18081")
	t.Setenv("TUNFLOW_DATA_DIR", envDataDir)
	t.Setenv("TUNFLOW_WEB_DIR", envUIDir)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var stderr bytes.Buffer
	errCh := make(chan error, 1)
	go func() {
		errCh <- run(ctx, []string{
			"-listen", "127.0.0.1:19090",
			"-data-dir", flagDataDir,
			"-web-dir", flagUIDir,
		}, &stderr)
	}()

	call := waitListenCall(t, calls)
	if call.requested != "127.0.0.1:19090" {
		t.Errorf("-listen = %q, want flag value 127.0.0.1:19090 (not env 127.0.0.1:18081)", call.requested)
	}
	baseURL := "http://" + call.actual
	client := &http.Client{Timeout: 2 * time.Second}

	resp := waitForHealth(t, baseURL)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("health status = %d, want 200", resp.StatusCode)
	}

	_, page, _ := getBody(t, client, baseURL+"/")
	if !strings.Contains(page, "flag-ui-marker") {
		t.Errorf("GET / body = %q; want the -web-dir build", page)
	}
	if strings.Contains(page, "env-ui-marker") {
		t.Error("GET / served TUNFLOW_WEB_DIR even though -web-dir was set")
	}

	if _, err := os.Stat(filepath.Join(flagDataDir, "tunflow.db")); err != nil {
		t.Errorf("-data-dir database was not created: %v", err)
	}
	if _, err := os.Stat(filepath.Join(envDataDir, "tunflow.db")); !os.IsNotExist(err) {
		t.Errorf("TUNFLOW_DATA_DIR database was created even though -data-dir was set (err = %v)", err)
	}

	cancel()
	if err := waitForRun(t, errCh, 15*time.Second); err != nil {
		t.Fatalf("run() after cancellation = %v, want nil", err)
	}
}

func TestRunRejectsInvalidConfiguration(t *testing.T) {
	previous := listenFunc
	listenFunc = func(network, address string) (net.Listener, error) {
		t.Errorf("listenFunc(%q, %q) was called despite invalid configuration", network, address)
		return nil, fmt.Errorf("unexpected listen call")
	}
	t.Cleanup(func() { listenFunc = previous })

	ctx := context.Background()
	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "empty listen", args: []string{"-listen", ""}, want: "-listen must not be empty"},
		{name: "empty data dir", args: []string{"-data-dir", ""}, want: "-data-dir must not be empty"},
		{name: "positional argument", args: []string{"serve"}, want: "unexpected positional arguments"},
		{name: "unknown flag", args: []string{"-nope"}, want: "flag provided but not defined"},
		{name: "missing web dir", args: []string{"-data-dir", t.TempDir(), "-web-dir", filepath.Join(t.TempDir(), "missing")}, want: "web directory"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var stderr bytes.Buffer
			err := run(ctx, tc.args, &stderr)
			if err == nil {
				t.Fatalf("run(%v) succeeded, want an error", tc.args)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("run(%v) error = %q, want it to contain %q", tc.args, err, tc.want)
			}
			if tc.name == "unknown flag" && !strings.Contains(stderr.String(), "flag provided but not defined") {
				t.Errorf("stderr = %q, want flag usage error", stderr.String())
			}
		})
	}
}

func TestRunHelpExitsSuccessfully(t *testing.T) {
	var stderr bytes.Buffer
	if err := run(context.Background(), []string{"-h"}, &stderr); err != nil {
		t.Fatalf("run(-h) = %v, want nil", err)
	}
	usage := stderr.String()
	for _, want := range []string{"Usage:", "-listen", "-web-dir", "-data-dir", "TUNFLOW_LISTEN", "TUNFLOW_WEB_DIR", "TUNFLOW_DATA_DIR"} {
		if !strings.Contains(usage, want) {
			t.Errorf("usage output does not mention %q:\n%s", want, usage)
		}
	}
}

func TestEnvOrDefault(t *testing.T) {
	t.Setenv("TUNFLOW_TEST_ENV", "from-env")
	if got := envOrDefault("TUNFLOW_TEST_ENV", "fallback"); got != "from-env" {
		t.Errorf("envOrDefault(set) = %q, want from-env", got)
	}

	t.Setenv("TUNFLOW_TEST_ENV", "")
	if got := envOrDefault("TUNFLOW_TEST_ENV", "fallback"); got != "fallback" {
		t.Errorf("envOrDefault(empty) = %q, want fallback", got)
	}
	if got := envOrDefault("TUNFLOW_TEST_UNSET", "fallback"); got != "fallback" {
		t.Errorf("envOrDefault(unset) = %q, want fallback", got)
	}
}
