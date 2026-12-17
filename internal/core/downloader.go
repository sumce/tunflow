package core

import (
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"
)

const (
	// DefaultDownloadTimeout bounds one archive download, including reading the
	// response body. Zero or negative DownloaderOptions.Timeout values use it.
	DefaultDownloadTimeout = 15 * time.Minute

	// DefaultMaxArchiveBytes is the default compressed archive size limit. Zero
	// or negative DownloaderOptions.MaxArchiveBytes values use it.
	DefaultMaxArchiveBytes int64 = 128 << 20

	// DefaultMaxDecompressedBytes is the decompressed-byte limit used by
	// VerifyGzip when its caller passes a non-positive limit.
	DefaultMaxDecompressedBytes int64 = 256 << 20

	// DefaultMaxRedirects is how many redirects one archive download may follow.
	DefaultMaxRedirects = 5

	// downloadBufferSize is the fixed buffer used to stream archives to disk and
	// to stream gzip verification. Neither operation retains a whole file.
	downloadBufferSize = 32 * 1024

	// downloadUserAgent identifies TunFlow requests to the trusted release
	// source.
	downloadUserAgent = "tunflow-core-downloader"

	// Official download redirects either stay on github.com below the official
	// release directory or move to a GitHub release-asset CDN path. The CDN path
	// prefix is shared by objects.githubusercontent.com,
	// release-assets.githubusercontent.com, github-releases.githubusercontent.com
	// and objects-origin.githubusercontent.com; signed CDN URLs use the query
	// string for authorization and never the path for trust.
	githubReleasePathPrefix      = "/" + OfficialRepository + "/releases/download/"
	githubReleaseAssetPathPrefix = "/github-production-release-asset"
)

// Errors used internally to distinguish redirect policy failures from network
// failures without ever returning the redirect URL itself.
var (
	errDownloadTooManyRedirects = errors.New("core: too many redirects")
	errDownloadRedirectRejected = errors.New("core: redirect target rejected")
)

// DownloaderOptions configures an HTTPDownloader.
type DownloaderOptions struct {
	// HTTPClient optionally supplies the Transport used for archive requests.
	// The downloader always applies its own timeout, redirect policy and empty
	// cookie jar, so the client's Timeout, CheckRedirect and Jar are ignored. A
	// *http.Transport is cloned with transparent compression disabled; other
	// RoundTrippers are expected to return the original archive bytes.
	HTTPClient *http.Client

	// Timeout bounds one download, including reading the response body. Zero or
	// negative values use DefaultDownloadTimeout.
	Timeout time.Duration

	// MaxArchiveBytes is the largest trusted archive size accepted. Zero or
	// negative values use DefaultMaxArchiveBytes.
	MaxArchiveBytes int64

	// MaxRedirects is the maximum number of redirects followed while
	// downloading one archive. Zero or negative values use DefaultMaxRedirects.
	MaxRedirects int
}

// HTTPDownloader downloads a trusted Mihomo release archive over HTTPS and
// verifies its gzip structure. It is safe for concurrent use; a download never
// shares mutable state with another download except the HTTP connection pool.
type HTTPDownloader struct {
	client          *http.Client
	timeout         time.Duration
	maxArchiveBytes int64
	maxRedirects    int

	// redirectHosts maps an exact redirect host to the cleaned path prefix that
	// host may serve. The production defaults are built by
	// defaultDownloadRedirectHosts. The field is read-only during downloads and
	// exists so package-internal tests can replace the trusted-host policy.
	redirectHosts map[string]string

	// redirectPolicy replaces the whole redirect URL policy when non-nil. It is
	// a package-internal test hook so tests can point at a local TLS server; the
	// production value is nil and redirectAllowed is always used.
	redirectPolicy func(*url.URL) bool

	// downloadURLValidator re-validates every Release.DownloadURL immediately
	// before use. It defaults to validateAssetURL, which restricts downloads to
	// the exact official release asset path on github.com. It is never replaced
	// in production; tests may replace it to point at a local TLS test server.
	downloadURLValidator func(rawURL, version, assetName string) error

	// openFile opens the staging destination. It defaults to openDownloadFile;
	// tests may replace it to inject write or sync failures through a wrapping
	// downloadFile.
	openFile func(path string) (downloadFile, error)
}

var _ Downloader = (*HTTPDownloader)(nil)

// downloadFile is the subset of *os.File used by Download. Tests wrap a real
// file with this interface to exercise write, sync and close failure mapping.
type downloadFile interface {
	io.Writer
	Chmod(mode os.FileMode) error
	Sync() error
	Close() error
}

// NewHTTPDownloader builds a downloader. Only the Transport of opts.HTTPClient
// is reused; timeouts, redirect validation and the empty cookie jar are always
// controlled here. Zero or negative option values select the exported defaults.
func NewHTTPDownloader(opts DownloaderOptions) *HTTPDownloader {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultDownloadTimeout
	}
	maxArchiveBytes := opts.MaxArchiveBytes
	if maxArchiveBytes <= 0 {
		maxArchiveBytes = DefaultMaxArchiveBytes
	}
	maxRedirects := opts.MaxRedirects
	if maxRedirects <= 0 {
		maxRedirects = DefaultMaxRedirects
	}

	d := &HTTPDownloader{
		timeout:              timeout,
		maxArchiveBytes:      maxArchiveBytes,
		maxRedirects:         maxRedirects,
		redirectHosts:        defaultDownloadRedirectHosts(),
		downloadURLValidator: validateAssetURL,
		openFile:             openDownloadFile,
	}

	var transport http.RoundTripper
	if opts.HTTPClient != nil {
		transport = opts.HTTPClient.Transport
	}
	switch t := transport.(type) {
	case nil:
		if base, ok := http.DefaultTransport.(*http.Transport); ok {
			clone := base.Clone()
			clone.DisableCompression = true
			transport = clone
		} else {
			transport = http.DefaultTransport
		}
	case *http.Transport:
		// Accept-Encoding is set explicitly too, but disabling compression on
		// the transport is an extra guard that the hashed bytes are the raw
		// .gz asset and never a transport-decoded body.
		clone := t.Clone()
		clone.DisableCompression = true
		transport = clone
	}

	d.client = &http.Client{
		Transport:     transport,
		Timeout:       timeout,
		CheckRedirect: d.checkRedirect,
		// No cookie jar is carried over: redirects must never forward cookies
		// from an injected client.
		Jar: nil,
	}
	return d
}

// defaultDownloadRedirectHosts returns the exact production redirect host
// allowlist together with the only path prefix each host may serve. A redirect
// to any other host, scheme, port, userinfo or path is rejected.
func defaultDownloadRedirectHosts() map[string]string {
	return map[string]string{
		"github.com":                            githubReleasePathPrefix,
		"objects.githubusercontent.com":         githubReleaseAssetPathPrefix,
		"release-assets.githubusercontent.com":  githubReleaseAssetPathPrefix,
		"github-releases.githubusercontent.com": githubReleaseAssetPathPrefix,
		"objects-origin.githubusercontent.com":  githubReleaseAssetPathPrefix,
	}
}

// Download fetches and verifies one trusted release archive and writes it to
// destPath.
//
// The downloaded bytes must match release.SizeBytes and release.SHA256 exactly;
// the response is streamed with a fixed buffer and hashed while it is written.
// On any failure or cancellation, a destination file opened by this call is
// closed and removed. onProgress is optional and receives the cumulative number
// of bytes written, monotonically.
//
// Errors preserve context.Canceled / context.DeadlineExceeded and wrap
// ErrDownloadFailed, ErrArchiveTooLarge, ErrSizeMismatch, ErrChecksumMismatch or
// ErrDiskFull as appropriate.
func (d *HTTPDownloader) Download(ctx context.Context, release Release, destPath string, onProgress func(downloaded int64)) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := d.validateDownloadRelease(release); err != nil {
		return err
	}
	if strings.TrimSpace(destPath) == "" {
		return fmt.Errorf("%w: destination path is empty", ErrDownloadFailed)
	}
	if err := downloadContextError(ctx); err != nil {
		return err
	}

	requestCtx, cancel := context.WithTimeout(ctx, d.timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, release.DownloadURL, nil)
	if err != nil {
		return fmt.Errorf("%w: could not build the release request", ErrDownloadFailed)
	}
	setDownloadRequestHeaders(req)

	resp, err := d.client.Do(req)
	if err != nil {
		closeDownloadResponse(resp)
		return classifyDownloadError(ctx, requestCtx, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		// The body is never read or echoed: it is untrusted upstream data.
		return fmt.Errorf("%w: release source returned HTTP status %d", ErrDownloadFailed, resp.StatusCode)
	}
	if !isIdentityContentEncoding(resp.Header) {
		return fmt.Errorf("%w: release source applied an unexpected content encoding", ErrDownloadFailed)
	}
	// A declared length above the trusted metadata size is a protocol
	// violation and is rejected before opening the staging file.
	if resp.ContentLength > release.SizeBytes {
		return fmt.Errorf("%w: response content length exceeds the trusted release size", ErrSizeMismatch)
	}
	expectedDigest, err := hex.DecodeString(release.SHA256)
	if err != nil || len(expectedDigest) != sha256.Size {
		// validateDownloadRelease already guarantees this; keep the check local
		// so future callers cannot bypass it.
		return fmt.Errorf("%w: trusted release digest is malformed", ErrDownloadFailed)
	}
	if err := downloadRequestContextError(ctx, requestCtx); err != nil {
		return err
	}

	file, err := d.openFile(destPath)
	if err != nil {
		return mapDownloadWriteError(err)
	}
	succeeded := false
	closed := false
	defer func() {
		if succeeded {
			return
		}
		if !closed {
			_ = file.Close()
		}
		// The staging file is owned by this module's download path. Remove it
		// on every failure so a partial archive is never left behind; callers
		// may also call DiscardStaging, which is required to be idempotent.
		_ = os.Remove(destPath)
	}()

	if err := d.downloadArchive(ctx, requestCtx, resp.Body, file, release.SizeBytes, expectedDigest, onProgress); err != nil {
		return err
	}
	if err := downloadRequestContextError(ctx, requestCtx); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return mapDownloadWriteError(err)
	}
	if err := file.Close(); err != nil {
		closed = true
		return mapDownloadWriteError(err)
	}
	closed = true
	succeeded = true
	return nil
}

// VerifyGzip streams path through a gzip reader to EOF and discards the
// decompressed bytes. It validates gzip headers, CRCs and ISIZE values and
// rejects truncated streams and trailing bytes that do not form valid gzip
// members. It never rewrites the file.
//
// A valid archive may consist of multiple concatenated gzip members; all
// members are decompressed and validated. Because gzip.Reader's default
// Multistream(true) treats any bytes after a member as the start of another
// member, trailing garbage fails header/trailer validation and is rejected.
//
// The total number of decompressed bytes is limited to maxDecompressedBytes
// (DefaultMaxDecompressedBytes when the value is non-positive) and only a
// fixed-size buffer is retained. ErrInvalidGzip, ErrDecompressedTooLarge and
// context cancellation are reported with errors.Is-compatible wrapping.
func (d *HTTPDownloader) VerifyGzip(ctx context.Context, archivePath string, maxDecompressedBytes int64) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if maxDecompressedBytes <= 0 {
		maxDecompressedBytes = DefaultMaxDecompressedBytes
	}
	if err := verifyGzipContextError(ctx); err != nil {
		return err
	}
	if strings.TrimSpace(archivePath) == "" {
		return fmt.Errorf("%w: archive path is empty", ErrInvalidGzip)
	}

	file, err := os.Open(archivePath)
	if err != nil {
		return fmt.Errorf("%w: could not open archive for verification: %w", ErrInvalidGzip, err)
	}
	defer file.Close()

	// gzip.Reader wraps a non-ByteReader input in its own bufio.Reader. Passing
	// our bounded reader keeps the buffering explicit and the file read-only.
	reader := bufio.NewReaderSize(file, downloadBufferSize)
	decompressor, err := gzip.NewReader(reader)
	if err != nil {
		if ctxErr := verifyGzipContextError(ctx); ctxErr != nil {
			return ctxErr
		}
		return fmt.Errorf("%w: %w", ErrInvalidGzip, err)
	}
	defer decompressor.Close()
	// Multistream stays at its default (true): a concatenation of valid gzip
	// members is a valid archive, while bytes that do not form another valid
	// member are rejected by gzip's header/trailer checks below.

	buffer := make([]byte, downloadBufferSize)
	var total int64
	for {
		if err := verifyGzipContextError(ctx); err != nil {
			return err
		}
		n, readErr := decompressor.Read(buffer)
		if n > 0 {
			total += int64(n)
			if total > maxDecompressedBytes {
				return fmt.Errorf("%w: decompressed data exceeds the configured limit", ErrDecompressedTooLarge)
			}
		}
		if readErr == nil {
			continue
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if ctxErr := verifyGzipContextError(ctx); ctxErr != nil {
			return ctxErr
		}
		return fmt.Errorf("%w: %w", ErrInvalidGzip, readErr)
	}
}

// validateDownloadRelease defensively re-checks the trusted metadata before a
// request is made. The metadata normally comes from the resolver, but the
// downloader is a security boundary of its own.
func (d *HTTPDownloader) validateDownloadRelease(release Release) error {
	if release.OS != TargetOS {
		return fmt.Errorf("%w: unsupported release operating system", ErrDownloadFailed)
	}
	if !IsSupportedArch(release.Arch) {
		return fmt.Errorf("%w: unsupported release architecture", ErrDownloadFailed)
	}
	if !IsValidVersion(release.Version) {
		return fmt.Errorf("%w: invalid release version", ErrDownloadFailed)
	}
	if !isLowerSHA256Hex(release.SHA256) {
		return fmt.Errorf("%w: release SHA-256 must be 64 lowercase hex characters", ErrDownloadFailed)
	}
	if release.SizeBytes <= 0 {
		return fmt.Errorf("%w: release size must be positive", ErrDownloadFailed)
	}
	if !isSafeDownloadAssetName(release.AssetName) {
		return fmt.Errorf("%w: release asset name is not a plain file name", ErrDownloadFailed)
	}
	validator := d.downloadURLValidator
	if validator == nil {
		validator = validateAssetURL
	}
	if err := validator(release.DownloadURL, release.Version, release.AssetName); err != nil {
		// Do not wrap validateAssetURL's error: the only observable failure is
		// that the release download source is not trusted. This also keeps the
		// returned error free of any URL content.
		return fmt.Errorf("%w: release download URL is not a trusted release asset", ErrDownloadFailed)
	}
	if release.SizeBytes > d.maxArchiveBytes {
		return fmt.Errorf("%w: release size %d exceeds the configured limit %d", ErrArchiveTooLarge, release.SizeBytes, d.maxArchiveBytes)
	}
	return nil
}

// isLowerSHA256Hex reports whether s is exactly 64 lowercase hexadecimal
// characters, matching the normalized digest from the resolver.
func isLowerSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// isSafeDownloadAssetName rejects separators, traversal names and control
// characters in the asset name.
func isSafeDownloadAssetName(name string) bool {
	if name == "" || name == "." || name == ".." || len(name) > 255 {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c == '/' || c == '\\' || c == 0 || c < 0x20 || c == 0x7f {
			return false
		}
	}
	return true
}

// setDownloadRequestHeaders applies the fixed request contract and removes any
// credential-like header. It is used for the initial request and for every
// redirect hop.
func setDownloadRequestHeaders(req *http.Request) {
	if req.Header == nil {
		req.Header = make(http.Header)
	}
	for _, name := range []string{"Authorization", "Cookie", "Proxy-Authorization", "Referer", "Range"} {
		req.Header.Del(name)
	}
	req.Header.Set("User-Agent", downloadUserAgent)
	req.Header.Set("Accept", "application/octet-stream")
	req.Header.Set("Accept-Encoding", "identity")
}

// checkRedirect validates every redirect hop before the request is sent. Only
// HTTPS requests to the exact allowlisted host, on the default port and on an
// asset path are allowed, and the redirect chain is bounded. Redirect URLs can
// contain signed query strings and are never included in returned errors.
func (d *HTTPDownloader) checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) > d.maxRedirects {
		return errDownloadTooManyRedirects
	}
	allowed := d.redirectAllowed
	if d.redirectPolicy != nil {
		allowed = d.redirectPolicy
	}
	if req == nil || !allowed(req.URL) {
		return errDownloadRedirectRejected
	}
	// net/http copies headers from the initial request and may add a Referer or
	// cookies from a jar. Remove credentials explicitly on every hop.
	setDownloadRequestHeaders(req)
	return nil
}

// redirectAllowed applies the exact host allowlist and per-host path policy.
func (d *HTTPDownloader) redirectAllowed(target *url.URL) bool {
	if target == nil || target.Scheme != "https" || target.Opaque != "" || target.User != nil {
		return false
	}
	if target.Fragment != "" {
		return false
	}
	if port := target.Port(); port != "" && port != "443" {
		return false
	}
	host := strings.ToLower(target.Hostname())
	if host == "" {
		return false
	}
	prefix, ok := d.redirectHosts[host]
	if !ok {
		return false
	}
	if target.Path == "" || !strings.HasPrefix(target.Path, "/") || strings.Contains(target.Path, "\\") {
		return false
	}
	clean := path.Clean(target.Path)
	if clean != target.Path {
		return false
	}
	return len(clean) > len(prefix) && strings.HasPrefix(clean, prefix)
}

// isIdentityContentEncoding reports whether the response has no content
// coding, or only the identity coding. The archive is already gzip data, so
// anything else would change the bytes whose SHA-256 is verified.
func isIdentityContentEncoding(header http.Header) bool {
	for _, value := range header.Values("Content-Encoding") {
		for _, coding := range strings.Split(value, ",") {
			coding = strings.TrimSpace(coding)
			if coding != "" && !strings.EqualFold(coding, "identity") {
				return false
			}
		}
	}
	return true
}

// downloadArchive streams the response body into dst while hashing it and
// enforces the exact trusted size. Progress is cumulative and monotonic.
func (d *HTTPDownloader) downloadArchive(ctx, requestCtx context.Context, body io.Reader, dst io.Writer, expectedSize int64, expectedDigest []byte, onProgress func(int64)) error {
	hash := sha256.New()
	buffer := make([]byte, downloadBufferSize)
	var written int64
	for {
		if err := downloadRequestContextError(ctx, requestCtx); err != nil {
			return err
		}
		n, readErr := body.Read(buffer)
		if n > 0 {
			if written+int64(n) > expectedSize {
				return fmt.Errorf("%w: release source sent more than the trusted release size", ErrSizeMismatch)
			}
			if err := writeDownloadedBytes(dst, buffer[:n]); err != nil {
				return mapDownloadWriteError(err)
			}
			_, _ = hash.Write(buffer[:n])
			written += int64(n)
			if onProgress != nil {
				onProgress(written)
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			if errors.Is(readErr, io.ErrUnexpectedEOF) && written < expectedSize {
				return fmt.Errorf("%w: release source closed the connection before the trusted release size", ErrSizeMismatch)
			}
			return classifyDownloadError(ctx, requestCtx, readErr)
		}
	}
	if written != expectedSize {
		return fmt.Errorf("%w: received %d bytes, expected %d", ErrSizeMismatch, written, expectedSize)
	}
	if subtle.ConstantTimeCompare(hash.Sum(nil), expectedDigest) != 1 {
		return fmt.Errorf("%w: downloaded archive does not match the trusted SHA-256", ErrChecksumMismatch)
	}
	return nil
}

// writeDownloadedBytes writes all of p, failing on a short write.
func writeDownloadedBytes(w io.Writer, p []byte) error {
	for len(p) > 0 {
		n, err := w.Write(p)
		if n > 0 {
			p = p[n:]
		}
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
	}
	return nil
}

// downloadContextError maps a finished caller context to the contract errors.
// The original sentinel is preserved with %w.
func downloadContextError(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	err := ctx.Err()
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return downloadTimeoutError()
	}
	return fmt.Errorf("core: download canceled: %w", context.Canceled)
}

// downloadRequestContextError checks the caller's context before the
// downloader's own timeout context, so caller cancellation stays distinct from
// a download timeout.
func downloadRequestContextError(parent, requestCtx context.Context) error {
	if err := downloadContextError(parent); err != nil {
		return err
	}
	return downloadContextError(requestCtx)
}

// downloadTimeoutError keeps context.DeadlineExceeded distinguishable while
// classifying download-stage timeout as a download failure.
func downloadTimeoutError() error {
	return fmt.Errorf("%w: %w", ErrDownloadFailed, context.DeadlineExceeded)
}

// classifyDownloadError maps transport, HTTP and redirect errors onto the
// contract sentinels. The raw error is deliberately never wrapped: net/http's
// *url.Error embeds the request URL, which can contain a signed redirect query.
func classifyDownloadError(parent, requestCtx context.Context, err error) error {
	if ctxErr := downloadRequestContextError(parent, requestCtx); ctxErr != nil {
		return ctxErr
	}
	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("core: download canceled: %w", context.Canceled)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return downloadTimeoutError()
	}
	if errors.Is(err, errDownloadTooManyRedirects) {
		return fmt.Errorf("%w: release source redirect limit exceeded", ErrDownloadFailed)
	}
	if errors.Is(err, errDownloadRedirectRejected) {
		return fmt.Errorf("%w: release source redirect target rejected", ErrDownloadFailed)
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return downloadTimeoutError()
	}
	return fmt.Errorf("%w: release source request failed", ErrDownloadFailed)
}

// mapDownloadWriteError maps destination write, sync and close failures.
// Insufficient space is a distinct contract error so callers never mistake it
// for a transient upstream failure.
func mapDownloadWriteError(err error) error {
	if isDiskFullError(err) {
		return fmt.Errorf("%w: %w", ErrDiskFull, err)
	}
	return fmt.Errorf("%w: could not write the release archive: %w", ErrDownloadFailed, err)
}

// closeDownloadResponse closes a response when Client.Do returned both a
// response and an error, as it does when CheckRedirect rejects a hop.
func closeDownloadResponse(resp *http.Response) {
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
}

// openDownloadFile opens the staging file with private permissions. On Linux
// openDownloadDestination refuses to follow a symlink in the final component.
// If permissions cannot be restricted the file is closed and removed.
func openDownloadFile(destPath string) (downloadFile, error) {
	file, err := openDownloadDestination(destPath)
	if err != nil {
		return nil, err
	}
	if err := file.Chmod(0o600); err != nil {
		_ = file.Close()
		_ = os.Remove(destPath)
		return nil, err
	}
	return file, nil
}

// verifyGzipContextError maps a finished verification context to the contract
// errors while preserving cancellation.
func verifyGzipContextError(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	err := ctx.Err()
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("core: gzip verification timed out: %w", context.DeadlineExceeded)
	}
	return fmt.Errorf("core: gzip verification canceled: %w", context.Canceled)
}
