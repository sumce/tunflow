package core

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"testing/iotest"
	"time"
)

const (
	dlTestVersion = "v1.19.35"
	dlTestAsset   = "mihomo-linux-amd64-compatible-" + dlTestVersion + ".gz"
)

type dlRoundTripperFunc func(*http.Request) (*http.Response, error)

func (f dlRoundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

// dlTestBody is a response body that records whether it was closed.
type dlTestBody struct {
	io.Reader
	onClose func()
}

func (b *dlTestBody) Close() error {
	if b.onClose != nil {
		b.onClose()
	}
	return nil
}

// dlTestFuncBody lets a test decide what one body read does, including blocking
// until the request context is done.
type dlTestFuncBody struct {
	read  func([]byte) (int, error)
	close func() error
}

func (b *dlTestFuncBody) Read(p []byte) (int, error) {
	return b.read(p)
}

func (b *dlTestFuncBody) Close() error {
	if b.close != nil {
		return b.close()
	}
	return nil
}

func dlTestOfficialURL(version, asset string) string {
	return OfficialDownloadBaseURL + "/" + version + "/" + asset
}

func dlTestRelease(t *testing.T, body []byte) Release {
	t.Helper()
	sum := sha256.Sum256(body)
	return Release{
		Version:     dlTestVersion,
		OS:          TargetOS,
		Arch:        ArchAMD64,
		AssetName:   dlTestAsset,
		SizeBytes:   int64(len(body)),
		SHA256:      hex.EncodeToString(sum[:]),
		DownloadURL: dlTestOfficialURL(dlTestVersion, dlTestAsset),
	}
}

func dlTestDownloader(rt http.RoundTripper) *HTTPDownloader {
	return NewHTTPDownloader(DownloaderOptions{HTTPClient: &http.Client{Transport: rt}})
}

func dlTestOKResponse(req *http.Request, body []byte) *http.Response {
	return &http.Response{
		StatusCode:    http.StatusOK,
		Header:        make(http.Header),
		Body:          io.NopCloser(bytes.NewReader(body)),
		ContentLength: int64(len(body)),
		Request:       req,
	}
}

func dlTestMustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %q: %v", raw, err)
	}
	return u
}

func dlTestGzip(t *testing.T, payload []byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := gzip.NewWriter(&buffer)
	if _, err := writer.Write(payload); err != nil {
		t.Fatalf("write gzip payload: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close gzip writer: %v", err)
	}
	return buffer.Bytes()
}

func dlTestWriteFile(t *testing.T, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "archive.bin")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write test archive: %v", err)
	}
	return path
}

type dlRecordingFile struct {
	downloadFile
	syncs  int
	closes int
}

func (f *dlRecordingFile) Sync() error {
	f.syncs++
	return f.downloadFile.Sync()
}

func (f *dlRecordingFile) Close() error {
	f.closes++
	return f.downloadFile.Close()
}

// dlTestFaultyFile wraps a real file and injects write or sync failures.
type dlTestFaultyFile struct {
	downloadFile
	writeErr  error
	failAfter int64
	written   int64
	syncErr   error
}

func (f *dlTestFaultyFile) Write(p []byte) (int, error) {
	if f.writeErr == nil {
		n, err := f.downloadFile.Write(p)
		f.written += int64(n)
		return n, err
	}
	if f.failAfter > 0 && f.written < f.failAfter {
		remaining := f.failAfter - f.written
		if int64(len(p)) > remaining {
			p = p[:remaining]
		}
		n, err := f.downloadFile.Write(p)
		f.written += int64(n)
		return n, err
	}
	return 0, f.writeErr
}

func (f *dlTestFaultyFile) Sync() error {
	if f.syncErr != nil {
		return f.syncErr
	}
	return f.downloadFile.Sync()
}

func TestHTTPDownloaderSuccess(t *testing.T) {
	body := bytes.Repeat([]byte("tunflow-download-payload-0123456789\n"), 4096)
	release := dlTestRelease(t, body)

	var (
		requestCount      int
		gotMethod         string
		gotURL            string
		gotUserAgent      string
		gotAccept         string
		gotAcceptEncoding string
		gotRange          string
		gotAuthorization  string
		gotCookie         string
		gotProxyAuth      string
		bodyClosed        bool
	)
	rt := dlRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
		requestCount++
		gotMethod = req.Method
		gotURL = req.URL.String()
		gotUserAgent = req.Header.Get("User-Agent")
		gotAccept = req.Header.Get("Accept")
		gotAcceptEncoding = req.Header.Get("Accept-Encoding")
		gotRange = req.Header.Get("Range")
		gotAuthorization = req.Header.Get("Authorization")
		gotCookie = req.Header.Get("Cookie")
		gotProxyAuth = req.Header.Get("Proxy-Authorization")
		return &http.Response{
			StatusCode:    http.StatusOK,
			Header:        make(http.Header),
			Body:          &dlTestBody{Reader: bytes.NewReader(body), onClose: func() { bodyClosed = true }},
			ContentLength: int64(len(body)),
			Request:       req,
		}, nil
	})

	downloader := dlTestDownloader(rt)
	dest := filepath.Join(t.TempDir(), "archive.gz")
	var progress []int64
	err := downloader.Download(context.Background(), release, dest, func(downloaded int64) {
		progress = append(progress, downloaded)
	})
	if err != nil {
		t.Fatalf("Download: %v", err)
	}

	if requestCount != 1 {
		t.Fatalf("request count = %d, want 1", requestCount)
	}
	if gotMethod != http.MethodGet {
		t.Errorf("method = %q, want GET", gotMethod)
	}
	if gotURL != release.DownloadURL {
		t.Errorf("request URL = %q, want %q", gotURL, release.DownloadURL)
	}
	if gotUserAgent != downloadUserAgent {
		t.Errorf("User-Agent = %q, want %q", gotUserAgent, downloadUserAgent)
	}
	if gotAccept != "application/octet-stream" {
		t.Errorf("Accept = %q, want application/octet-stream", gotAccept)
	}
	if gotAcceptEncoding != "identity" {
		t.Errorf("Accept-Encoding = %q, want identity", gotAcceptEncoding)
	}
	if gotRange != "" {
		t.Errorf("Range = %q, want empty", gotRange)
	}
	if gotAuthorization != "" || gotCookie != "" || gotProxyAuth != "" {
		t.Errorf("request carried credentials: Authorization=%q Cookie=%q Proxy-Authorization=%q", gotAuthorization, gotCookie, gotProxyAuth)
	}
	if !bodyClosed {
		t.Error("response body was not closed")
	}

	stored, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("read downloaded file: %v", err)
	}
	if !bytes.Equal(stored, body) {
		t.Fatalf("downloaded content differs: got %d bytes, want %d", len(stored), len(body))
	}
	info, err := os.Stat(dest)
	if err != nil {
		t.Fatalf("stat downloaded file: %v", err)
	}
	if !info.Mode().IsRegular() {
		t.Errorf("downloaded file mode = %v, want a regular file", info.Mode())
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("downloaded file permissions = %#o, want 0600", info.Mode().Perm())
	}

	if len(progress) < 2 {
		t.Fatalf("progress callback count = %d, want multiple streaming updates", len(progress))
	}
	previous := int64(0)
	for i, downloaded := range progress {
		if downloaded <= previous {
			t.Fatalf("progress[%d] = %d is not greater than %d", i, downloaded, previous)
		}
		if downloaded-previous > downloadBufferSize {
			t.Fatalf("progress[%d] advanced by %d, above the %d-byte buffer", i, downloaded-previous, downloadBufferSize)
		}
		previous = downloaded
	}
	if progress[len(progress)-1] != int64(len(body)) {
		t.Errorf("final progress = %d, want %d", progress[len(progress)-1], len(body))
	}
}

func TestHTTPDownloaderNilProgress(t *testing.T) {
	body := []byte("payload-for-nil-progress")
	release := dlTestRelease(t, body)
	downloader := dlTestDownloader(dlRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
		return dlTestOKResponse(req, body), nil
	}))
	dest := filepath.Join(t.TempDir(), "archive.gz")
	if err := downloader.Download(context.Background(), release, dest, nil); err != nil {
		t.Fatalf("Download with nil progress callback: %v", err)
	}
	stored, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("read downloaded file: %v", err)
	}
	if !bytes.Equal(stored, body) {
		t.Fatal("downloaded content differs")
	}
}

func TestHTTPDownloaderWithLocalTLSServerAndTestHooks(t *testing.T) {
	body := bytes.Repeat([]byte("local-https-payload\n"), 512)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/asset.gz":
			http.Redirect(w, r, "/redirected/asset.gz?X-Amz-Signature=local-secret", http.StatusFound)
		case "/redirected/asset.gz":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(body)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	release := dlTestRelease(t, body)
	release.DownloadURL = server.URL + "/asset.gz"
	downloader := NewHTTPDownloader(DownloaderOptions{HTTPClient: server.Client()})
	// These two unexported hooks exist so a package-internal test can point the
	// downloader at a local TLS server without weakening production defaults.
	downloader.downloadURLValidator = func(rawURL, version, assetName string) error {
		if rawURL != release.DownloadURL {
			return errors.New("unexpected local test URL")
		}
		return nil
	}
	downloader.redirectPolicy = func(u *url.URL) bool {
		return u.Scheme == "https" && u.Host == strings.TrimPrefix(server.URL, "https://")
	}

	dest := filepath.Join(t.TempDir(), "archive.gz")
	if err := downloader.Download(context.Background(), release, dest, nil); err != nil {
		t.Fatalf("Download through a local HTTPS test server: %v", err)
	}
	stored, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("read downloaded file: %v", err)
	}
	if !bytes.Equal(stored, body) {
		t.Fatal("downloaded content differs from the local test server body")
	}
}

func TestHTTPDownloaderOverwritesExistingStagingFile(t *testing.T) {
	body := []byte("fresh-release-content")
	release := dlTestRelease(t, body)
	dest := filepath.Join(t.TempDir(), "staging.tmp")
	if err := os.WriteFile(dest, []byte("stale bytes"), 0o644); err != nil {
		t.Fatalf("prepare existing staging file: %v", err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(dest, 0o644); err != nil {
			t.Fatalf("chmod existing staging file: %v", err)
		}
	}
	downloader := dlTestDownloader(dlRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
		return dlTestOKResponse(req, body), nil
	}))
	if err := downloader.Download(context.Background(), release, dest, nil); err != nil {
		t.Fatalf("Download over an existing staging file: %v", err)
	}
	stored, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("read overwritten file: %v", err)
	}
	if !bytes.Equal(stored, body) {
		t.Fatal("existing staging file was not replaced with the downloaded content")
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(dest)
		if err != nil {
			t.Fatalf("stat overwritten file: %v", err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("overwritten file permissions = %#o, want 0600", info.Mode().Perm())
		}
	}
}

func TestHTTPDownloaderSyncsAndClosesDestination(t *testing.T) {
	body := []byte("sync-and-close")
	release := dlTestRelease(t, body)
	downloader := dlTestDownloader(dlRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
		return dlTestOKResponse(req, body), nil
	}))
	var recorded *dlRecordingFile
	downloader.openFile = func(path string) (downloadFile, error) {
		file, err := openDownloadFile(path)
		if err != nil {
			return nil, err
		}
		recorded = &dlRecordingFile{downloadFile: file}
		return recorded, nil
	}
	dest := filepath.Join(t.TempDir(), "archive.gz")
	if err := downloader.Download(context.Background(), release, dest, nil); err != nil {
		t.Fatalf("Download: %v", err)
	}
	if recorded == nil {
		t.Fatal("openFile hook was not used")
	}
	if recorded.syncs != 1 {
		t.Errorf("Sync calls = %d, want 1", recorded.syncs)
	}
	if recorded.closes != 1 {
		t.Errorf("Close calls = %d, want 1", recorded.closes)
	}
}

func TestHTTPDownloaderDoesNotFollowDestinationSymlink(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("destination O_NOFOLLOW protection is implemented on Linux only")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "outside")
	original := []byte("must-not-be-overwritten")
	if err := os.WriteFile(target, original, 0o600); err != nil {
		t.Fatalf("write symlink target: %v", err)
	}
	link := filepath.Join(dir, "staging.tmp")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("cannot create symlink on this system: %v", err)
	}

	body := []byte("downloaded-release")
	release := dlTestRelease(t, body)
	downloader := dlTestDownloader(dlRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
		return dlTestOKResponse(req, body), nil
	}))
	err := downloader.Download(context.Background(), release, link, nil)
	if !errors.Is(err, ErrDownloadFailed) {
		t.Fatalf("Download error = %v, want ErrDownloadFailed", err)
	}
	stored, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read symlink target: %v", err)
	}
	if !bytes.Equal(stored, original) {
		t.Fatal("Download followed the destination symlink and overwrote its target")
	}
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatalf("lstat destination symlink: %v", err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Error("the rejected destination symlink was removed or replaced")
	}
}

func TestNewHTTPDownloaderOptions(t *testing.T) {
	if DefaultDownloadTimeout != 15*time.Minute {
		t.Errorf("DefaultDownloadTimeout = %s, want 15m", DefaultDownloadTimeout)
	}
	if DefaultMaxArchiveBytes != 128<<20 {
		t.Errorf("DefaultMaxArchiveBytes = %d, want %d", DefaultMaxArchiveBytes, int64(128<<20))
	}
	if DefaultMaxDecompressedBytes != 256<<20 {
		t.Errorf("DefaultMaxDecompressedBytes = %d, want %d", DefaultMaxDecompressedBytes, int64(256<<20))
	}

	downloader := NewHTTPDownloader(DownloaderOptions{})
	if downloader.timeout != DefaultDownloadTimeout {
		t.Errorf("zero Timeout = %s, want default", downloader.timeout)
	}
	if downloader.maxArchiveBytes != DefaultMaxArchiveBytes {
		t.Errorf("zero MaxArchiveBytes = %d, want default", downloader.maxArchiveBytes)
	}
	if downloader.maxRedirects != DefaultMaxRedirects {
		t.Errorf("zero MaxRedirects = %d, want default", downloader.maxRedirects)
	}
	if downloader.client == nil || downloader.client.Timeout != DefaultDownloadTimeout {
		t.Fatalf("client timeout not controlled by the downloader")
	}
	if downloader.client.CheckRedirect == nil {
		t.Error("client CheckRedirect is nil")
	}
	if downloader.client.Jar != nil {
		t.Error("client carries a cookie jar")
	}
	if downloader.downloadURLValidator == nil || downloader.openFile == nil {
		t.Error("default hooks are not initialized")
	}
	for _, host := range []string{
		"github.com",
		"objects.githubusercontent.com",
		"release-assets.githubusercontent.com",
		"github-releases.githubusercontent.com",
		"objects-origin.githubusercontent.com",
	} {
		if _, ok := downloader.redirectHosts[host]; !ok {
			t.Errorf("redirect host %q is missing from the default allowlist", host)
		}
	}
	if _, ok := downloader.redirectHosts["evil.example"]; ok {
		t.Error("untrusted host is present in the default allowlist")
	}

	negative := NewHTTPDownloader(DownloaderOptions{
		Timeout:         -time.Second,
		MaxArchiveBytes: -1,
		MaxRedirects:    -1,
	})
	if negative.timeout != DefaultDownloadTimeout ||
		negative.maxArchiveBytes != DefaultMaxArchiveBytes ||
		negative.maxRedirects != DefaultMaxRedirects {
		t.Error("negative option values did not select defaults")
	}

	provided := &http.Client{Timeout: time.Millisecond}
	overridden := NewHTTPDownloader(DownloaderOptions{HTTPClient: provided, Timeout: 2 * time.Minute})
	if overridden.client.Timeout != 2*time.Minute {
		t.Error("downloader timeout was not applied to the client")
	}
	if provided.Timeout != time.Millisecond {
		t.Error("provided HTTP client was mutated")
	}
	if overridden.client.CheckRedirect == nil {
		t.Error("redirect policy was not installed on the constructed client")
	}

	transport := NewHTTPDownloader(DownloaderOptions{HTTPClient: &http.Client{Transport: &http.Transport{}}})
	cloned, ok := transport.client.Transport.(*http.Transport)
	if !ok {
		t.Fatal("provided *http.Transport was not retained")
	}
	if !cloned.DisableCompression {
		t.Error("transparent compression is not disabled on the cloned transport")
	}
}

func TestHTTPDownloaderRejectsInvalidRelease(t *testing.T) {
	base := dlTestRelease(t, []byte("trusted-release-payload"))
	cases := []struct {
		name   string
		mutate func(*Release)
	}{
		{name: "unsupported OS", mutate: func(r *Release) { r.OS = "darwin" }},
		{name: "unsupported architecture", mutate: func(r *Release) { r.Arch = "386" }},
		{name: "version without v prefix", mutate: func(r *Release) { r.Version = "1.19.35" }},
		{name: "prerelease version", mutate: func(r *Release) { r.Version = "v1.19.35-rc.1" }},
		{name: "asset with slash", mutate: func(r *Release) { r.AssetName = "dir/" + dlTestAsset }},
		{name: "asset with backslash", mutate: func(r *Release) { r.AssetName = "dir\\" + dlTestAsset }},
		{name: "asset is dot dot", mutate: func(r *Release) { r.AssetName = ".." }},
		{name: "asset is empty", mutate: func(r *Release) { r.AssetName = "" }},
		{name: "uppercase digest", mutate: func(r *Release) { r.SHA256 = strings.Repeat("A", 64) }},
		{name: "short digest", mutate: func(r *Release) { r.SHA256 = strings.Repeat("a", 63) }},
		{name: "non hex digest", mutate: func(r *Release) { r.SHA256 = strings.Repeat("a", 63) + "g" }},
		{name: "zero size", mutate: func(r *Release) { r.SizeBytes = 0 }},
		{name: "negative size", mutate: func(r *Release) { r.SizeBytes = -1 }},
		{name: "http download URL", mutate: func(r *Release) {
			r.DownloadURL = strings.Replace(r.DownloadURL, "https://", "http://", 1)
		}},
		{name: "untrusted download host", mutate: func(r *Release) {
			r.DownloadURL = strings.Replace(r.DownloadURL, "github.com", "evil.example", 1)
		}},
		{name: "lookalike download host", mutate: func(r *Release) {
			r.DownloadURL = strings.Replace(r.DownloadURL, "github.com", "github.com.evil.example", 1)
		}},
		{name: "wrong repository", mutate: func(r *Release) {
			r.DownloadURL = strings.Replace(r.DownloadURL, "/MetaCubeX/mihomo/", "/other/repo/", 1)
		}},
		{name: "wrong asset path", mutate: func(r *Release) {
			r.DownloadURL = strings.Replace(r.DownloadURL, dlTestAsset, "other-asset.gz", 1)
		}},
		{name: "download URL with query", mutate: func(r *Release) { r.DownloadURL += "?download=1" }},
		{name: "download URL with fragment", mutate: func(r *Release) { r.DownloadURL += "#fragment" }},
		{name: "download URL with userinfo", mutate: func(r *Release) {
			r.DownloadURL = strings.Replace(r.DownloadURL, "https://", "https://user:pass@", 1)
		}},
		{name: "download URL with explicit port", mutate: func(r *Release) {
			r.DownloadURL = strings.Replace(r.DownloadURL, "github.com/", "github.com:443/", 1)
		}},
		{name: "download URL missing scheme", mutate: func(r *Release) {
			r.DownloadURL = strings.TrimPrefix(r.DownloadURL, "https://")
		}},
		{name: "download URL path traversal", mutate: func(r *Release) {
			r.DownloadURL = strings.Replace(r.DownloadURL, "/"+dlTestAsset, "/../"+dlTestAsset, 1)
		}},
		{name: "version does not match download URL", mutate: func(r *Release) {
			r.Version = "v1.19.36"
		}},
		{name: "download URL is empty", mutate: func(r *Release) { r.DownloadURL = "" }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			release := base
			tc.mutate(&release)

			var calls int
			downloader := dlTestDownloader(dlRoundTripperFunc(func(*http.Request) (*http.Response, error) {
				calls++
				return nil, errors.New("unexpected upstream request")
			}))
			dest := filepath.Join(t.TempDir(), "archive.gz")
			err := downloader.Download(context.Background(), release, dest, nil)
			if !errors.Is(err, ErrDownloadFailed) {
				t.Fatalf("Download error = %v, want ErrDownloadFailed", err)
			}
			if errors.Is(err, ErrArchiveTooLarge) || errors.Is(err, ErrSizeMismatch) || errors.Is(err, ErrChecksumMismatch) {
				t.Fatalf("Download error = %v, want only ErrDownloadFailed", err)
			}
			if calls != 0 {
				t.Errorf("upstream requests = %d, want 0 for an untrusted release", calls)
			}
			if _, statErr := os.Stat(dest); !errors.Is(statErr, os.ErrNotExist) {
				t.Errorf("destination exists after rejected release: %v", statErr)
			}
		})
	}
}

func TestHTTPDownloaderRejectsArchiveTooLarge(t *testing.T) {
	base := dlTestRelease(t, []byte("trusted-release-payload"))

	t.Run("configured limit", func(t *testing.T) {
		release := base
		release.SizeBytes = 11
		var calls int
		downloader := NewHTTPDownloader(DownloaderOptions{
			MaxArchiveBytes: 10,
			HTTPClient: &http.Client{Transport: dlRoundTripperFunc(func(*http.Request) (*http.Response, error) {
				calls++
				return nil, errors.New("unexpected upstream request")
			})},
		})
		dest := filepath.Join(t.TempDir(), "archive.gz")
		err := downloader.Download(context.Background(), release, dest, nil)
		if !errors.Is(err, ErrArchiveTooLarge) {
			t.Fatalf("Download error = %v, want ErrArchiveTooLarge", err)
		}
		if calls != 0 {
			t.Errorf("upstream requests = %d, want 0", calls)
		}
		if _, statErr := os.Stat(dest); !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("destination exists after oversized release: %v", statErr)
		}
	})

	t.Run("default limit", func(t *testing.T) {
		release := base
		release.SizeBytes = DefaultMaxArchiveBytes + 1
		var calls int
		downloader := dlTestDownloader(dlRoundTripperFunc(func(*http.Request) (*http.Response, error) {
			calls++
			return nil, errors.New("unexpected upstream request")
		}))
		dest := filepath.Join(t.TempDir(), "archive.gz")
		err := downloader.Download(context.Background(), release, dest, nil)
		if !errors.Is(err, ErrArchiveTooLarge) {
			t.Fatalf("Download error = %v, want ErrArchiveTooLarge", err)
		}
		if calls != 0 {
			t.Errorf("upstream requests = %d, want 0", calls)
		}
	})
}

func TestHTTPDownloaderRejectsNonOKStatus(t *testing.T) {
	const secret = "upstream-response-body-secret"
	statuses := []int{
		http.StatusMovedPermanently,
		http.StatusFound,
		http.StatusSeeOther,
		http.StatusTemporaryRedirect,
		http.StatusPermanentRedirect,
		http.StatusNoContent,
		http.StatusPartialContent,
		http.StatusUnauthorized,
		http.StatusForbidden,
		http.StatusNotFound,
		http.StatusInternalServerError,
		http.StatusServiceUnavailable,
	}
	for _, status := range statuses {
		t.Run(http.StatusText(status), func(t *testing.T) {
			release := dlTestRelease(t, []byte("trusted-release-body"))
			bodyClosed := false
			downloader := dlTestDownloader(dlRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode:    status,
					Header:        make(http.Header),
					Body:          &dlTestBody{Reader: strings.NewReader(secret), onClose: func() { bodyClosed = true }},
					ContentLength: int64(len(secret)),
					Request:       req,
				}, nil
			}))
			dest := filepath.Join(t.TempDir(), "archive.gz")
			err := downloader.Download(context.Background(), release, dest, nil)
			if !errors.Is(err, ErrDownloadFailed) {
				t.Fatalf("Download error = %v, want ErrDownloadFailed", err)
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("error leaks the upstream response body")
			}
			if _, statErr := os.Stat(dest); !errors.Is(statErr, os.ErrNotExist) {
				t.Errorf("destination exists after non-200 status: %v", statErr)
			}
			if !bodyClosed {
				t.Error("response body was not closed")
			}
		})
	}
}

func TestHTTPDownloaderRejectsUnexpectedContentEncoding(t *testing.T) {
	body := []byte("opaque-release-bytes")
	release := dlTestRelease(t, body)
	downloader := dlTestDownloader(dlRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode:    http.StatusOK,
			Header:        http.Header{"Content-Encoding": {"gzip"}},
			Body:          io.NopCloser(bytes.NewReader(body)),
			ContentLength: int64(len(body)),
			Request:       req,
		}, nil
	}))
	dest := filepath.Join(t.TempDir(), "archive.gz")
	err := downloader.Download(context.Background(), release, dest, nil)
	if !errors.Is(err, ErrDownloadFailed) {
		t.Fatalf("Download error = %v, want ErrDownloadFailed", err)
	}
	if _, statErr := os.Stat(dest); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("destination exists after unexpected content encoding: %v", statErr)
	}
}

func TestHTTPDownloaderRejectsSizeMismatch(t *testing.T) {
	content := bytes.Repeat([]byte("abcdefgh"), 64)
	base := dlTestRelease(t, content)
	cases := []struct {
		name          string
		size          int64
		contentLength int64
		body          io.Reader
	}{
		{
			name:          "content length above trusted size",
			size:          int64(len(content)) - 1,
			contentLength: int64(len(content)),
			body:          bytes.NewReader(content),
		},
		{
			name:          "content length below trusted size",
			size:          int64(len(content)) + 1,
			contentLength: int64(len(content)),
			body:          bytes.NewReader(content),
		},
		{
			name:          "stream longer than trusted size with unknown length",
			size:          int64(len(content)) - 1,
			contentLength: -1,
			body:          bytes.NewReader(content),
		},
		{
			name:          "stream ends early with unknown length",
			size:          int64(len(content)) + 1,
			contentLength: -1,
			body:          bytes.NewReader(content),
		},
		{
			name:          "unexpected EOF before trusted size",
			size:          int64(len(content)),
			contentLength: int64(len(content)),
			body:          io.MultiReader(bytes.NewReader(content[:len(content)-16]), iotest.ErrReader(io.ErrUnexpectedEOF)),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			release := base
			release.SizeBytes = tc.size
			downloader := dlTestDownloader(dlRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode:    http.StatusOK,
					Header:        make(http.Header),
					Body:          &dlTestBody{Reader: tc.body},
					ContentLength: tc.contentLength,
					Request:       req,
				}, nil
			}))
			dest := filepath.Join(t.TempDir(), "archive.gz")
			err := downloader.Download(context.Background(), release, dest, nil)
			if !errors.Is(err, ErrSizeMismatch) {
				t.Fatalf("Download error = %v, want ErrSizeMismatch", err)
			}
			if errors.Is(err, ErrChecksumMismatch) {
				t.Errorf("size mismatch was also classified as a checksum mismatch")
			}
			if _, statErr := os.Stat(dest); !errors.Is(statErr, os.ErrNotExist) {
				t.Errorf("partial destination remains after size mismatch: %v", statErr)
			}
		})
	}
}

func TestHTTPDownloaderRejectsChecksumMismatch(t *testing.T) {
	trusted := []byte("0123456789abcdef")
	tampered := []byte("fedcba9876543210")
	if len(trusted) != len(tampered) {
		t.Fatal("test setup: fixtures must have equal length")
	}
	release := dlTestRelease(t, trusted)
	downloader := dlTestDownloader(dlRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode:    http.StatusOK,
			Header:        make(http.Header),
			Body:          io.NopCloser(bytes.NewReader(tampered)),
			ContentLength: int64(len(tampered)),
			Request:       req,
		}, nil
	}))
	dest := filepath.Join(t.TempDir(), "archive.gz")
	err := downloader.Download(context.Background(), release, dest, nil)
	if !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("Download error = %v, want ErrChecksumMismatch", err)
	}
	if errors.Is(err, ErrSizeMismatch) {
		t.Errorf("checksum mismatch was also classified as a size mismatch")
	}
	if _, statErr := os.Stat(dest); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("partial destination remains after checksum mismatch: %v", statErr)
	}
}

func TestHTTPDownloaderRemovesPreparedDestinationOnFailure(t *testing.T) {
	trusted := []byte("0123456789abcdef")
	tampered := []byte("fedcba9876543210")
	release := dlTestRelease(t, trusted)
	dest := filepath.Join(t.TempDir(), "prepared.tmp")
	if err := os.WriteFile(dest, nil, 0o600); err != nil {
		t.Fatalf("prepare staging file: %v", err)
	}
	downloader := dlTestDownloader(dlRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode:    http.StatusOK,
			Header:        make(http.Header),
			Body:          io.NopCloser(bytes.NewReader(tampered)),
			ContentLength: int64(len(tampered)),
			Request:       req,
		}, nil
	}))
	if err := downloader.Download(context.Background(), release, dest, nil); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("Download error = %v, want ErrChecksumMismatch", err)
	}
	if _, statErr := os.Stat(dest); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("prepared destination remains after failure: %v", statErr)
	}
}

func TestHTTPDownloaderFollowsTrustedRedirect(t *testing.T) {
	body := bytes.Repeat([]byte("redirected-release-payload\n"), 1024)
	release := dlTestRelease(t, body)
	const signedURL = "https://objects.githubusercontent.com/github-production-release-asset-2e65be/1234/asset?X-Amz-Signature=redirect-query-secret"

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("create cookie jar: %v", err)
	}
	jar.SetCookies(dlTestMustURL(t, "https://objects.githubusercontent.com/"), []*http.Cookie{
		{Name: "session", Value: "cookie-secret"},
	})

	var calls int
	var firstURL, secondURL string
	var secondCookie, secondAuthorization, secondProxyAuth string
	rt := dlRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			firstURL = req.URL.String()
			return &http.Response{
				StatusCode:    http.StatusFound,
				Header:        http.Header{"Location": {signedURL}},
				Body:          io.NopCloser(strings.NewReader("redirect-body")),
				ContentLength: int64(len("redirect-body")),
				Request:       req,
			}, nil
		}
		secondURL = req.URL.String()
		secondCookie = req.Header.Get("Cookie")
		secondAuthorization = req.Header.Get("Authorization")
		secondProxyAuth = req.Header.Get("Proxy-Authorization")
		return dlTestOKResponse(req, body), nil
	})
	downloader := NewHTTPDownloader(DownloaderOptions{HTTPClient: &http.Client{Transport: rt, Jar: jar}})
	dest := filepath.Join(t.TempDir(), "archive.gz")
	if err := downloader.Download(context.Background(), release, dest, nil); err != nil {
		t.Fatalf("Download through a trusted redirect: %v", err)
	}
	if calls != 2 {
		t.Fatalf("request count = %d, want 2", calls)
	}
	if firstURL != release.DownloadURL {
		t.Errorf("first request URL = %q, want %q", firstURL, release.DownloadURL)
	}
	if secondURL != signedURL {
		t.Errorf("redirect request URL = %q, want the trusted signed URL", secondURL)
	}
	if secondCookie != "" || secondAuthorization != "" || secondProxyAuth != "" {
		t.Errorf("redirect forwarded credentials: Cookie=%q Authorization=%q Proxy-Authorization=%q",
			secondCookie, secondAuthorization, secondProxyAuth)
	}
	stored, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("read downloaded file: %v", err)
	}
	if !bytes.Equal(stored, body) {
		t.Fatal("downloaded content differs after redirect")
	}
}

func TestHTTPDownloaderFollowsRelativeTrustedRedirect(t *testing.T) {
	body := []byte("relative-redirect-body")
	release := dlTestRelease(t, body)
	location := githubReleasePathPrefix + dlTestVersion + "/" + dlTestAsset + "?download=1"
	var calls int
	rt := dlRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return &http.Response{
				StatusCode:    http.StatusFound,
				Header:        http.Header{"Location": {location}},
				Body:          io.NopCloser(strings.NewReader("")),
				ContentLength: 0,
				Request:       req,
			}, nil
		}
		if req.URL.Hostname() != "github.com" || req.URL.Path != githubReleasePathPrefix+dlTestVersion+"/"+dlTestAsset {
			t.Errorf("resolved redirect URL = %q, want the trusted github.com release path", req.URL.String())
		}
		return dlTestOKResponse(req, body), nil
	})
	downloader := dlTestDownloader(rt)
	if err := downloader.Download(context.Background(), release, filepath.Join(t.TempDir(), "archive.gz"), nil); err != nil {
		t.Fatalf("Download through a relative trusted redirect: %v", err)
	}
	if calls != 2 {
		t.Fatalf("request count = %d, want 2", calls)
	}
}

func TestHTTPDownloaderRejectsUntrustedRedirects(t *testing.T) {
	const leak = "redirect-query-secret"
	cases := []struct {
		name     string
		location string
	}{
		{
			name:     "untrusted host",
			location: "https://evil.example/github-production-release-asset-2e65be/1/2?X-Amz-Signature=" + leak,
		},
		{
			name:     "http downgrade",
			location: "http://objects.githubusercontent.com/github-production-release-asset-2e65be/1/2?X-Amz-Signature=" + leak,
		},
		{
			name:     "non asset path",
			location: "https://objects.githubusercontent.com/not-an-asset?X-Amz-Signature=" + leak,
		},
		{
			name:     "userinfo",
			location: "https://user:pass@objects.githubusercontent.com/github-production-release-asset-2e65be/1/2?X-Amz-Signature=" + leak,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			release := dlTestRelease(t, []byte("trusted-release-body"))
			var calls int
			downloader := dlTestDownloader(dlRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				return &http.Response{
					StatusCode:    http.StatusFound,
					Header:        http.Header{"Location": {tc.location}},
					Body:          io.NopCloser(strings.NewReader("")),
					ContentLength: 0,
					Request:       req,
				}, nil
			}))
			dest := filepath.Join(t.TempDir(), "archive.gz")
			err := downloader.Download(context.Background(), release, dest, nil)
			if !errors.Is(err, ErrDownloadFailed) {
				t.Fatalf("Download error = %v, want ErrDownloadFailed", err)
			}
			if calls != 1 {
				t.Errorf("request count = %d, want 1 (the rejected redirect must not be fetched)", calls)
			}
			if strings.Contains(err.Error(), leak) {
				t.Errorf("error leaks the signed redirect query")
			}
			if _, statErr := os.Stat(dest); !errors.Is(statErr, os.ErrNotExist) {
				t.Errorf("destination exists after rejected redirect: %v", statErr)
			}
		})
	}
}

func TestHTTPDownloaderRejectsTooManyRedirects(t *testing.T) {
	const leak = "loop-query-secret"
	location := "https://objects.githubusercontent.com/github-production-release-asset-2e65be/1/2?X-Amz-Signature=" + leak
	var calls int
	rt := dlRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{
			StatusCode:    http.StatusFound,
			Header:        http.Header{"Location": {location}},
			Body:          io.NopCloser(strings.NewReader("")),
			ContentLength: 0,
			Request:       req,
		}, nil
	})
	downloader := NewHTTPDownloader(DownloaderOptions{HTTPClient: &http.Client{Transport: rt}, MaxRedirects: 2})
	release := dlTestRelease(t, []byte("trusted-release-body"))
	dest := filepath.Join(t.TempDir(), "archive.gz")
	err := downloader.Download(context.Background(), release, dest, nil)
	if !errors.Is(err, ErrDownloadFailed) {
		t.Fatalf("Download error = %v, want ErrDownloadFailed", err)
	}
	if calls != 3 {
		t.Errorf("request count = %d, want 3 (initial request plus two allowed redirects)", calls)
	}
	if strings.Contains(err.Error(), leak) {
		t.Errorf("error leaks the signed redirect query")
	}
	if _, statErr := os.Stat(dest); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("destination exists after redirect limit: %v", statErr)
	}
}

func TestHTTPDownloaderDoesNotLeakMalformedRedirectLocation(t *testing.T) {
	const leak = "malformed-location-secret"
	rt := dlRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode:    http.StatusFound,
			Header:        http.Header{"Location": {"https://objects.githubusercontent.com/%zz?X-Amz-Signature=" + leak}},
			Body:          io.NopCloser(strings.NewReader("")),
			ContentLength: 0,
			Request:       req,
		}, nil
	})
	downloader := dlTestDownloader(rt)
	release := dlTestRelease(t, []byte("trusted-release-body"))
	err := downloader.Download(context.Background(), release, filepath.Join(t.TempDir(), "archive.gz"), nil)
	if !errors.Is(err, ErrDownloadFailed) {
		t.Fatalf("Download error = %v, want ErrDownloadFailed", err)
	}
	if strings.Contains(err.Error(), leak) {
		t.Errorf("error leaks the malformed redirect location")
	}
}

func TestHTTPDownloaderRedirectPolicy(t *testing.T) {
	initialURL := dlTestOfficialURL(dlTestVersion, dlTestAsset)
	cases := []struct {
		name    string
		target  string
		allowed bool
	}{
		{name: "official release asset path", target: initialURL, allowed: true},
		{name: "github asset with query", target: initialURL + "?download=1", allowed: true},
		{name: "objects CDN", target: "https://objects.githubusercontent.com/github-production-release-asset-2e65be/1234/asset", allowed: true},
		{name: "release-assets CDN", target: "https://release-assets.githubusercontent.com/github-production-release-asset/1234/asset?X-Amz-Signature=secret", allowed: true},
		{name: "github-releases CDN", target: "https://github-releases.githubusercontent.com/github-production-release-asset-2e65be/1234/asset", allowed: true},
		{name: "objects-origin CDN", target: "https://objects-origin.githubusercontent.com/github-production-release-asset-2e65be/1234/asset", allowed: true},
		{name: "CDN with explicit 443", target: "https://objects.githubusercontent.com:443/github-production-release-asset-2e65be/1234/asset", allowed: true},
		{name: "http downgrade", target: "http://objects.githubusercontent.com/github-production-release-asset-2e65be/1234/asset", allowed: false},
		{name: "untrusted host", target: "https://evil.example/github-production-release-asset-2e65be/1234/asset", allowed: false},
		{name: "lookalike host", target: "https://objects.githubusercontent.com.evil.example/github-production-release-asset-2e65be/1234/asset", allowed: false},
		{name: "userinfo", target: "https://user:pass@objects.githubusercontent.com/github-production-release-asset-2e65be/1234/asset", allowed: false},
		{name: "non default port", target: "https://objects.githubusercontent.com:8443/github-production-release-asset-2e65be/1234/asset", allowed: false},
		{name: "empty host", target: "https:///github-production-release-asset-2e65be/1234/asset", allowed: false},
		{name: "opaque URL", target: "https:objects.githubusercontent.com/github-production-release-asset-2e65be/1234/asset", allowed: false},
		{name: "github non asset path", target: "https://github.com/MetaCubeX/mihomo/issues/1", allowed: false},
		{name: "github other repository", target: "https://github.com/other/repo/releases/download/" + dlTestVersion + "/" + dlTestAsset, allowed: false},
		{name: "CDN non asset path", target: "https://objects.githubusercontent.com/not-an-asset", allowed: false},
		{name: "CDN path traversal", target: "https://objects.githubusercontent.com/github-production-release-asset-2e65be/../../evil", allowed: false},
		{name: "fragment", target: "https://objects.githubusercontent.com/github-production-release-asset-2e65be/1234/asset#fragment", allowed: false},
		{name: "missing path", target: "https://objects.githubusercontent.com", allowed: false},
	}
	downloader := NewHTTPDownloader(DownloaderOptions{})
	via := []*http.Request{{URL: dlTestMustURL(t, initialURL)}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := &http.Request{URL: dlTestMustURL(t, tc.target)}
			err := downloader.checkRedirect(req, via)
			if tc.allowed {
				if err != nil {
					t.Fatalf("redirect %q rejected: %v", tc.target, err)
				}
				if req.Header.Get("User-Agent") != downloadUserAgent {
					t.Errorf("allowed redirect did not set the download headers")
				}
				return
			}
			if !errors.Is(err, errDownloadRedirectRejected) {
				t.Fatalf("redirect %q error = %v, want errDownloadRedirectRejected", tc.target, err)
			}
			if strings.Contains(err.Error(), "secret") {
				t.Errorf("error leaks the redirect URL")
			}
		})
	}
}

func TestHTTPDownloaderRedirectStripsSensitiveHeaders(t *testing.T) {
	downloader := NewHTTPDownloader(DownloaderOptions{})
	target := dlTestMustURL(t, "https://objects.githubusercontent.com/github-production-release-asset-2e65be/1234/asset?X-Amz-Signature=secret")
	req := &http.Request{
		URL: target,
		Header: http.Header{
			"Authorization":       {"Bearer secret"},
			"Cookie":              {"session=secret"},
			"Proxy-Authorization": {"Basic secret"},
			"Referer":             {"https://objects.githubusercontent.com/previous?X-Amz-Signature=secret"},
			"Range":               {"bytes=0-1"},
			"X-Custom":            {"keep"},
		},
	}
	via := []*http.Request{{URL: dlTestMustURL(t, dlTestOfficialURL(dlTestVersion, dlTestAsset))}}
	if err := downloader.checkRedirect(req, via); err != nil {
		t.Fatalf("checkRedirect: %v", err)
	}
	for _, name := range []string{"Authorization", "Cookie", "Proxy-Authorization", "Referer", "Range"} {
		if value := req.Header.Get(name); value != "" {
			t.Errorf("%s = %q after redirect, want empty", name, value)
		}
	}
	if req.Header.Get("X-Custom") != "keep" {
		t.Error("unrelated request header was removed")
	}
	if req.Header.Get("User-Agent") != downloadUserAgent {
		t.Errorf("User-Agent = %q, want %q", req.Header.Get("User-Agent"), downloadUserAgent)
	}
	if req.Header.Get("Accept") != "application/octet-stream" {
		t.Errorf("Accept = %q", req.Header.Get("Accept"))
	}
	if req.Header.Get("Accept-Encoding") != "identity" {
		t.Errorf("Accept-Encoding = %q", req.Header.Get("Accept-Encoding"))
	}
}

func TestHTTPDownloaderTimesOut(t *testing.T) {
	releaseBody := []byte("timeout-release-body")
	release := dlTestRelease(t, releaseBody)
	timeout := 50 * time.Millisecond

	t.Run("awaiting headers", func(t *testing.T) {
		rt := dlRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
			select {
			case <-req.Context().Done():
				return nil, req.Context().Err()
			case <-time.After(5 * time.Second):
				return nil, errors.New("request context was not canceled")
			}
		})
		downloader := NewHTTPDownloader(DownloaderOptions{Timeout: timeout, HTTPClient: &http.Client{Transport: rt}})
		dest := filepath.Join(t.TempDir(), "archive.gz")
		err := downloader.Download(context.Background(), release, dest, nil)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Download error = %v, want context.DeadlineExceeded", err)
		}
		if !errors.Is(err, ErrDownloadFailed) {
			t.Errorf("Download error = %v, want ErrDownloadFailed", err)
		}
		if errors.Is(err, context.Canceled) {
			t.Errorf("timeout was reported as caller cancellation")
		}
		if _, statErr := os.Stat(dest); !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("destination exists after timeout: %v", statErr)
		}
	})

	t.Run("reading body", func(t *testing.T) {
		rt := dlRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
			body := &dlTestFuncBody{read: func(p []byte) (int, error) {
				select {
				case <-req.Context().Done():
					return 0, req.Context().Err()
				case <-time.After(5 * time.Second):
					return 0, errors.New("request context was not canceled")
				}
			}}
			return &http.Response{
				StatusCode:    http.StatusOK,
				Header:        make(http.Header),
				Body:          body,
				ContentLength: int64(len(releaseBody)),
				Request:       req,
			}, nil
		})
		downloader := NewHTTPDownloader(DownloaderOptions{Timeout: timeout, HTTPClient: &http.Client{Transport: rt}})
		dest := filepath.Join(t.TempDir(), "archive.gz")
		err := downloader.Download(context.Background(), release, dest, nil)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Download error = %v, want context.DeadlineExceeded", err)
		}
		if !errors.Is(err, ErrDownloadFailed) {
			t.Errorf("Download error = %v, want ErrDownloadFailed", err)
		}
		if _, statErr := os.Stat(dest); !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("destination exists after body read timeout: %v", statErr)
		}
	})
}

func TestHTTPDownloaderCancellation(t *testing.T) {
	body := bytes.Repeat([]byte("payload-"), 100)
	release := dlTestRelease(t, body)

	t.Run("during download", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var requests int
		rt := dlRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
			requests++
			sent := false
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body: &dlTestFuncBody{read: func(p []byte) (int, error) {
					if !sent {
						sent = true
						return copy(p, []byte("partial")), nil
					}
					<-req.Context().Done()
					return 0, req.Context().Err()
				}},
				ContentLength: int64(len(body)),
				Request:       req,
			}, nil
		})
		downloader := dlTestDownloader(rt)
		dest := filepath.Join(t.TempDir(), "archive.gz")
		progressCalls := 0
		err := downloader.Download(ctx, release, dest, func(int64) {
			progressCalls++
			cancel()
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Download error = %v, want context.Canceled", err)
		}
		if errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("caller cancellation was reported as a timeout")
		}
		if requests != 1 {
			t.Errorf("request count = %d, want 1", requests)
		}
		if progressCalls == 0 {
			t.Error("progress callback was not called before cancellation")
		}
		if _, statErr := os.Stat(dest); !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("partial destination remains after cancellation: %v", statErr)
		}
	})

	t.Run("pre canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		var requests int
		downloader := dlTestDownloader(dlRoundTripperFunc(func(*http.Request) (*http.Response, error) {
			requests++
			return nil, errors.New("unexpected upstream request")
		}))
		dest := filepath.Join(t.TempDir(), "archive.gz")
		err := downloader.Download(ctx, release, dest, nil)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Download error = %v, want context.Canceled", err)
		}
		if requests != 0 {
			t.Errorf("upstream requests = %d, want 0", requests)
		}
		if _, statErr := os.Stat(dest); !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("destination exists after pre-canceled download: %v", statErr)
		}
	})
}

func TestHTTPDownloaderMapsDiskFullWriteToErrDiskFull(t *testing.T) {
	body := bytes.Repeat([]byte("0123456789abcdef"), 64)
	release := dlTestRelease(t, body)
	cases := []struct {
		name      string
		writeErr  error
		failAfter int64
	}{
		{name: "ENOSPC on first write", writeErr: syscall.ENOSPC},
		{name: "EDQUOT on first write", writeErr: syscall.EDQUOT},
		{name: "ENOSPC after partial write", writeErr: syscall.ENOSPC, failAfter: 16},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			downloader := dlTestDownloader(dlRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
				return dlTestOKResponse(req, body), nil
			}))
			downloader.openFile = func(path string) (downloadFile, error) {
				file, err := openDownloadFile(path)
				if err != nil {
					return nil, err
				}
				return &dlTestFaultyFile{downloadFile: file, writeErr: tc.writeErr, failAfter: tc.failAfter}, nil
			}
			dest := filepath.Join(t.TempDir(), "archive.gz")
			err := downloader.Download(context.Background(), release, dest, nil)
			if !errors.Is(err, ErrDiskFull) {
				t.Fatalf("Download error = %v, want ErrDiskFull", err)
			}
			if errors.Is(err, ErrDownloadFailed) {
				t.Errorf("disk full was also classified as ErrDownloadFailed")
			}
			if _, statErr := os.Stat(dest); !errors.Is(statErr, os.ErrNotExist) {
				t.Errorf("partial destination remains after disk full: %v", statErr)
			}
		})
	}
}

func TestHTTPDownloaderMapsOtherWriteFailureToErrDownloadFailed(t *testing.T) {
	body := []byte("write-failure-body")
	release := dlTestRelease(t, body)
	writeErr := errors.New("synthetic write failure")
	downloader := dlTestDownloader(dlRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
		return dlTestOKResponse(req, body), nil
	}))
	downloader.openFile = func(path string) (downloadFile, error) {
		file, err := openDownloadFile(path)
		if err != nil {
			return nil, err
		}
		return &dlTestFaultyFile{downloadFile: file, writeErr: writeErr}, nil
	}
	dest := filepath.Join(t.TempDir(), "archive.gz")
	err := downloader.Download(context.Background(), release, dest, nil)
	if !errors.Is(err, ErrDownloadFailed) {
		t.Fatalf("Download error = %v, want ErrDownloadFailed", err)
	}
	if errors.Is(err, ErrDiskFull) {
		t.Errorf("generic write failure was classified as disk full")
	}
	if !errors.Is(err, writeErr) {
		t.Errorf("write failure cause was not preserved: %v", err)
	}
	if _, statErr := os.Stat(dest); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("partial destination remains after write failure: %v", statErr)
	}
}

func TestHTTPDownloaderMapsDiskFullSyncToErrDiskFull(t *testing.T) {
	body := []byte("sync-failure-body")
	release := dlTestRelease(t, body)
	downloader := dlTestDownloader(dlRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
		return dlTestOKResponse(req, body), nil
	}))
	downloader.openFile = func(path string) (downloadFile, error) {
		file, err := openDownloadFile(path)
		if err != nil {
			return nil, err
		}
		return &dlTestFaultyFile{downloadFile: file, syncErr: syscall.ENOSPC}, nil
	}
	dest := filepath.Join(t.TempDir(), "archive.gz")
	err := downloader.Download(context.Background(), release, dest, nil)
	if !errors.Is(err, ErrDiskFull) {
		t.Fatalf("Download error = %v, want ErrDiskFull", err)
	}
	if errors.Is(err, ErrDownloadFailed) {
		t.Errorf("sync disk full was also classified as ErrDownloadFailed")
	}
	if _, statErr := os.Stat(dest); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("partial destination remains after sync failure: %v", statErr)
	}
}

func TestHTTPDownloaderVerifyGzipValid(t *testing.T) {
	payload := bytes.Repeat([]byte("tunflow-gzip-verification-payload\n"), 4096)
	archive := dlTestGzip(t, payload)
	path := dlTestWriteFile(t, archive)
	downloader := NewHTTPDownloader(DownloaderOptions{})

	for _, limit := range []int64{0, -1, int64(len(payload)), int64(len(payload)) + 1} {
		if err := downloader.VerifyGzip(context.Background(), path, limit); err != nil {
			t.Fatalf("VerifyGzip(limit=%d): %v", limit, err)
		}
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read verified archive again: %v", err)
	}
	if !bytes.Equal(after, archive) {
		t.Fatal("VerifyGzip modified the archive")
	}
}

func TestHTTPDownloaderVerifyGzipAcceptsMultipleMembers(t *testing.T) {
	firstPayload := []byte("first-member-payload")
	secondPayload := []byte("second-member-payload")
	archive := append([]byte(nil), dlTestGzip(t, firstPayload)...)
	archive = append(archive, dlTestGzip(t, secondPayload)...)
	path := dlTestWriteFile(t, archive)
	downloader := NewHTTPDownloader(DownloaderOptions{})

	total := int64(len(firstPayload) + len(secondPayload))
	if err := downloader.VerifyGzip(context.Background(), path, total); err != nil {
		t.Fatalf("VerifyGzip with a valid multistream archive: %v", err)
	}
	if err := downloader.VerifyGzip(context.Background(), path, total-1); !errors.Is(err, ErrDecompressedTooLarge) {
		t.Fatalf("VerifyGzip(limit=total-1) error = %v, want ErrDecompressedTooLarge", err)
	}
}

func TestHTTPDownloaderVerifyGzipRejectsInvalidArchives(t *testing.T) {
	payload := bytes.Repeat([]byte("valid-gzip-payload-0123456789\n"), 64)
	archive := dlTestGzip(t, payload)
	if len(archive) < 32 {
		t.Fatalf("test gzip fixture is unexpectedly small: %d bytes", len(archive))
	}

	badMagic := append([]byte(nil), archive...)
	badMagic[0] = 0x00

	corruptCRC := append([]byte(nil), archive...)
	corruptCRC[len(corruptCRC)-8] ^= 0xff

	corruptISIZE := append([]byte(nil), archive...)
	corruptISIZE[len(corruptISIZE)-1] ^= 0xff

	corruptPayload := append([]byte(nil), archive...)
	corruptPayload[len(corruptPayload)/2] ^= 0xff

	truncatedTail := append([]byte(nil), archive[:len(archive)-1]...)
	truncatedMiddle := append([]byte(nil), archive[:len(archive)/2]...)
	truncatedHeader := append([]byte(nil), archive[:10]...)

	trailingGarbage := append([]byte(nil), archive...)
	trailingGarbage = append(trailingGarbage, []byte("trailing-garbage")...)

	trailingZeros := append([]byte(nil), archive...)
	trailingZeros = append(trailingZeros, make([]byte, 16)...)

	cases := []struct {
		name string
		data []byte
	}{
		{name: "empty file", data: []byte{}},
		{name: "not gzip", data: []byte("this is not a gzip stream")},
		{name: "bad magic", data: badMagic},
		{name: "corrupt CRC", data: corruptCRC},
		{name: "corrupt ISIZE", data: corruptISIZE},
		{name: "corrupt compressed payload", data: corruptPayload},
		{name: "truncated tail", data: truncatedTail},
		{name: "truncated middle", data: truncatedMiddle},
		{name: "truncated after header", data: truncatedHeader},
		{name: "trailing garbage", data: trailingGarbage},
		{name: "trailing zeros", data: trailingZeros},
	}
	downloader := NewHTTPDownloader(DownloaderOptions{})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := dlTestWriteFile(t, tc.data)
			err := downloader.VerifyGzip(context.Background(), path, 0)
			if !errors.Is(err, ErrInvalidGzip) {
				t.Fatalf("VerifyGzip error = %v, want ErrInvalidGzip", err)
			}
			if errors.Is(err, ErrDecompressedTooLarge) {
				t.Errorf("invalid archive was classified as too large")
			}
		})
	}
}

func TestHTTPDownloaderVerifyGzipDecompressedLimit(t *testing.T) {
	payload := bytes.Repeat([]byte("a"), 1<<20)
	archive := dlTestGzip(t, payload)
	path := dlTestWriteFile(t, archive)
	downloader := NewHTTPDownloader(DownloaderOptions{})

	if int64(len(payload)) != 1<<20 {
		t.Fatal("test setup: unexpected payload size")
	}
	if err := downloader.VerifyGzip(context.Background(), path, int64(len(payload))); err != nil {
		t.Fatalf("VerifyGzip(limit=exact size): %v", err)
	}
	if err := downloader.VerifyGzip(context.Background(), path, int64(len(payload))-1); !errors.Is(err, ErrDecompressedTooLarge) {
		t.Fatalf("VerifyGzip(limit=size-1) error = %v, want ErrDecompressedTooLarge", err)
	}
	if err := downloader.VerifyGzip(context.Background(), path, 1); !errors.Is(err, ErrDecompressedTooLarge) {
		t.Fatalf("VerifyGzip(limit=1) error = %v, want ErrDecompressedTooLarge", err)
	}
	if errors.Is(downloader.VerifyGzip(context.Background(), path, 1), ErrInvalidGzip) {
		t.Error("limit failure was classified as an invalid gzip archive")
	}
	if err := downloader.VerifyGzip(context.Background(), path, DefaultMaxDecompressedBytes); err != nil {
		t.Fatalf("VerifyGzip(default limit): %v", err)
	}
}

func TestHTTPDownloaderVerifyGzipContext(t *testing.T) {
	archive := dlTestGzip(t, []byte("context-payload"))
	path := dlTestWriteFile(t, archive)
	downloader := NewHTTPDownloader(DownloaderOptions{})

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := downloader.VerifyGzip(canceled, path, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("VerifyGzip(canceled) error = %v, want context.Canceled", err)
	}

	expired, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelExpired()
	if err := downloader.VerifyGzip(expired, path, 0); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("VerifyGzip(expired) error = %v, want context.DeadlineExceeded", err)
	}
}
