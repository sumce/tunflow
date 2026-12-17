package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	// defaultBaseURL is the fixed, trusted release metadata source.
	defaultBaseURL = "https://api.github.com"

	defaultTimeout = 10 * time.Second

	// defaultCacheTTL keeps repeated lookups from consuming the GitHub API rate
	// limit. Release metadata for a version does not change in practice.
	defaultCacheTTL = 5 * time.Minute

	// maxResponseBytes bounds how much upstream metadata is read. Real release
	// payloads are a few tens of KiB.
	maxResponseBytes = 1 << 20

	// maxErrorBodyBytes bounds the body read when classifying 403/429 responses.
	maxErrorBodyBytes = 4 << 10

	maxRedirects    = 5
	maxCacheEntries = 32

	userAgent = "tunflow-core-resolver"
)

// ReleaseResolver resolves trusted metadata for a Mihomo release asset.
type ReleaseResolver interface {
	Resolve(ctx context.Context, req ResolveRequest) (Release, error)
}

// ResolverOptions configures a Resolver.
type ResolverOptions struct {
	// HTTPClient is an optional HTTP client whose Transport and Jar are reused.
	// The resolver always sets its own timeout and redirect policy.
	HTTPClient *http.Client

	// BaseURL overrides the release source. It exists for tests and local
	// simulation; it defaults to the official GitHub API and is never derived
	// from HTTP request input.
	BaseURL string

	// Token is an optional GitHub token sent only to the trusted release
	// source. It is never logged or returned.
	Token string

	// Timeout bounds one metadata request. Zero uses the default; negative
	// values are treated as the default as well.
	Timeout time.Duration

	// CacheTTL is how long validated release metadata is cached. Zero uses the
	// default; a negative value disables caching.
	CacheTTL time.Duration

	// Now returns the current time. It defaults to time.Now and exists so that
	// cache expiry is testable.
	Now func() time.Time
}

// Resolver resolves Mihomo release metadata from the official GitHub Releases
// API and selects a release asset for a target architecture.
type Resolver struct {
	client  *http.Client
	base    *url.URL
	token   string
	timeout time.Duration
	cache   *releaseCache
}

// NewResolver validates opts and builds a resolver. The returned resolver is
// safe for concurrent use.
func NewResolver(opts ResolverOptions) (*Resolver, error) {
	rawBase := opts.BaseURL
	if rawBase == "" {
		rawBase = defaultBaseURL
	}
	base, err := url.Parse(rawBase)
	if err != nil {
		return nil, fmt.Errorf("core: invalid release source URL: %w", err)
	}
	if base.Scheme != "https" && base.Scheme != "http" {
		return nil, errors.New("core: release source URL must use http or https")
	}
	if base.Host == "" {
		return nil, errors.New("core: release source URL must include a host")
	}
	if base.User != nil {
		return nil, errors.New("core: release source URL must not include credentials")
	}
	if base.RawQuery != "" || base.Fragment != "" {
		return nil, errors.New("core: release source URL must not include a query or fragment")
	}
	base.Path = strings.TrimRight(base.Path, "/")
	base.RawPath = ""

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}

	r := &Resolver{base: base, token: opts.Token, timeout: timeout}
	if opts.HTTPClient != nil {
		client := *opts.HTTPClient
		r.client = &client
	} else {
		r.client = &http.Client{}
	}
	r.client.Timeout = timeout
	r.client.CheckRedirect = r.checkRedirect

	if opts.CacheTTL >= 0 {
		ttl := opts.CacheTTL
		if ttl == 0 {
			ttl = defaultCacheTTL
		}
		r.cache = newReleaseCache(ttl, now)
	}
	return r, nil
}

// Resolve returns the trusted metadata of the stable release asset that
// matches req.Arch. An empty req.Version selects the latest stable release.
func (r *Resolver) Resolve(ctx context.Context, req ResolveRequest) (Release, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := req.Validate(); err != nil {
		return Release{}, err
	}
	md, err := r.metadata(ctx, req.Version)
	if err != nil {
		return Release{}, err
	}
	return buildRelease(md, req)
}

// metadata returns validated release metadata, reusing the cache when
// possible. Both the latest channel and concrete versions are cached; a
// resolved "latest" release is also cached under its tag so that a later
// version lookup does not hit the API again.
func (r *Resolver) metadata(ctx context.Context, version string) (releaseMetadata, error) {
	key := version
	if key == "" {
		key = "latest"
	}
	if r.cache != nil {
		if md, ok := r.cache.get(key); ok {
			return md, nil
		}
	}
	md, err := r.fetchMetadata(ctx, version)
	if err != nil {
		return releaseMetadata{}, err
	}
	if r.cache != nil {
		r.cache.put(key, md)
		if version == "" {
			r.cache.put(md.TagName, md)
		}
	}
	return md, nil
}

// fetchMetadata performs the single upstream metadata request.
func (r *Resolver) fetchMetadata(ctx context.Context, version string) (releaseMetadata, error) {
	requestCtx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, r.releaseURL(version), nil)
	if err != nil {
		return releaseMetadata{}, fmt.Errorf("%w: could not build request", ErrUpstream)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", userAgent)
	if r.token != "" {
		req.Header.Set("Authorization", "Bearer "+r.token)
	}

	resp, err := r.client.Do(req)
	if err != nil {
		return releaseMetadata{}, classifyRequestError(ctx, requestCtx, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return releaseMetadata{}, classifyStatus(resp)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return releaseMetadata{}, classifyRequestError(ctx, requestCtx, err)
	}
	if len(body) > maxResponseBytes {
		return releaseMetadata{}, fmt.Errorf("%w: release metadata response is too large", ErrInvalidMetadata)
	}

	md, err := decodeRelease(body)
	if err != nil {
		return releaseMetadata{}, err
	}
	if version != "" && md.TagName != version {
		return releaseMetadata{}, fmt.Errorf("%w: release tag does not match the requested version", ErrInvalidMetadata)
	}
	return md, nil
}

// releaseURL builds the upstream metadata URL from the fixed base URL and the
// validated request. version is either empty (latest) or a validated stable
// version.
func (r *Resolver) releaseURL(version string) string {
	u := *r.base
	u.Path = strings.TrimRight(u.Path, "/") + "/repos/" + OfficialRepository + "/releases/"
	if version == "" {
		u.Path += "latest"
	} else {
		u.Path += "tags/" + version
	}
	u.RawPath = ""
	return u.String()
}

// checkRedirect keeps redirects on the configured release source. A redirect
// to any other scheme or host, or a redirect chain that is too long, is
// rejected as an upstream failure.
func (r *Resolver) checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return fmt.Errorf("%w: too many redirects", ErrUpstream)
	}
	if req.URL.Scheme != r.base.Scheme || !strings.EqualFold(req.URL.Host, r.base.Host) {
		return fmt.Errorf("%w: redirect to an untrusted host was rejected", ErrUpstream)
	}
	return nil
}

// classifyStatus maps an unexpected upstream status onto a sentinel error.
// Response bodies are only inspected (bounded) to recognise rate limiting.
func classifyStatus(resp *http.Response) error {
	switch resp.StatusCode {
	case http.StatusNotFound:
		return fmt.Errorf("%w: release source returned 404", ErrReleaseNotFound)
	case http.StatusForbidden, http.StatusTooManyRequests:
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
		if resp.StatusCode == http.StatusTooManyRequests || rateLimited(resp.Header, body) {
			return fmt.Errorf("%w: release source rejected the request due to rate limiting", ErrRateLimited)
		}
		return fmt.Errorf("%w: release source returned %d", ErrUpstream, resp.StatusCode)
	default:
		return fmt.Errorf("%w: release source returned %d", ErrUpstream, resp.StatusCode)
	}
}

// rateLimited recognises GitHub primary and secondary rate limit responses.
func rateLimited(header http.Header, body []byte) bool {
	if strings.TrimSpace(header.Get("X-RateLimit-Remaining")) == "0" {
		return true
	}
	if header.Get("Retry-After") != "" {
		return true
	}
	return strings.Contains(strings.ToLower(string(body)), "rate limit")
}

// classifyRequestError maps a transport error onto a sentinel error. Caller
// cancellation stays distinguishable from an upstream timeout.
func classifyRequestError(ctx, requestCtx context.Context, err error) error {
	if errors.Is(err, ErrUpstream) {
		return err
	}
	if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
		return fmt.Errorf("core: release resolution canceled: %w", context.Canceled)
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(requestCtx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("%w: %w", ErrUpstreamTimeout, err)
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return fmt.Errorf("%w: %w", ErrUpstreamTimeout, err)
	}
	return fmt.Errorf("%w: %w", ErrUpstream, err)
}

// decodeRelease parses upstream metadata and rejects releases that are not
// stable. It never echoes untrusted upstream strings in its errors.
func decodeRelease(body []byte) (releaseMetadata, error) {
	var payload releasePayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return releaseMetadata{}, fmt.Errorf("%w: release metadata is not valid JSON", ErrInvalidMetadata)
	}
	if payload.Draft || payload.Prerelease {
		return releaseMetadata{}, fmt.Errorf("%w: release is not a stable release", ErrReleaseNotFound)
	}
	if !IsValidVersion(payload.TagName) {
		return releaseMetadata{}, fmt.Errorf("%w: release tag is not a stable version", ErrInvalidMetadata)
	}
	return releaseMetadata{TagName: payload.TagName, Assets: payload.Assets}, nil
}

type releaseCache struct {
	mu      sync.Mutex
	ttl     time.Duration
	now     func() time.Time
	entries map[string]releaseCacheEntry
}

type releaseCacheEntry struct {
	metadata  releaseMetadata
	fetchedAt time.Time
}

func newReleaseCache(ttl time.Duration, now func() time.Time) *releaseCache {
	return &releaseCache{ttl: ttl, now: now, entries: make(map[string]releaseCacheEntry)}
}

func (c *releaseCache) get(key string) (releaseMetadata, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok {
		return releaseMetadata{}, false
	}
	if c.now().Sub(entry.fetchedAt) >= c.ttl {
		delete(c.entries, key)
		return releaseMetadata{}, false
	}
	return entry.metadata, true
}

func (c *releaseCache) put(key string, md releaseMetadata) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if _, exists := c.entries[key]; !exists && len(c.entries) >= maxCacheEntries {
		var oldestKey string
		var oldestAt time.Time
		for k, entry := range c.entries {
			if oldestKey == "" || entry.fetchedAt.Before(oldestAt) {
				oldestKey, oldestAt = k, entry.fetchedAt
			}
		}
		delete(c.entries, oldestKey)
	}
	c.entries[key] = releaseCacheEntry{metadata: md, fetchedAt: now}
}
