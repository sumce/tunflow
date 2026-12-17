package core

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const testVersion = "v1.19.35"

type fakeAsset struct {
	Name   string
	Size   int64
	Digest string
	URL    string
}

// releaseBody builds a GitHub Releases API shaped payload. An empty Digest or
// URL is omitted, mirroring an asset for which the field is absent.
func releaseBody(t *testing.T, tag string, draft, prerelease bool, assets []fakeAsset) []byte {
	t.Helper()
	type wireAsset struct {
		Name               string `json:"name"`
		Size               int64  `json:"size"`
		Digest             string `json:"digest,omitempty"`
		BrowserDownloadURL string `json:"browser_download_url,omitempty"`
	}
	payload := struct {
		TagName    string      `json:"tag_name"`
		Draft      bool        `json:"draft"`
		Prerelease bool        `json:"prerelease"`
		Assets     []wireAsset `json:"assets"`
	}{
		TagName:    tag,
		Draft:      draft,
		Prerelease: prerelease,
		Assets:     make([]wireAsset, 0, len(assets)),
	}
	for _, asset := range assets {
		payload.Assets = append(payload.Assets, wireAsset{
			Name:               asset.Name,
			Size:               asset.Size,
			Digest:             asset.Digest,
			BrowserDownloadURL: asset.URL,
		})
	}
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal release payload: %v", err)
	}
	return body
}

func hexDigest(fill string) string {
	return "sha256:" + strings.Repeat(fill, 64)
}

func officialURL(tag, asset string) string {
	return OfficialDownloadBaseURL + "/" + tag + "/" + asset
}

func fakeAssetFor(tag, name string, size int64, fill string) fakeAsset {
	return fakeAsset{Name: name, Size: size, Digest: hexDigest(fill), URL: officialURL(tag, name)}
}

// standardAssets mirrors the shape of the real v1.19.35 release: the
// compatible amd64 build, the plain amd64 build, several amd64 instruction-set
// variants, arm64 and unrelated platforms.
func standardAssets(tag string) []fakeAsset {
	return []fakeAsset{
		fakeAssetFor(tag, "mihomo-linux-amd64-compatible-"+tag+".gz", 22782316, "a"),
		fakeAssetFor(tag, "mihomo-linux-amd64-"+tag+".gz", 22748602, "b"),
		fakeAssetFor(tag, "mihomo-linux-amd64-v1-"+tag+".gz", 22782307, "c"),
		fakeAssetFor(tag, "mihomo-linux-amd64-v2-go123-"+tag+".gz", 22576614, "d"),
		fakeAssetFor(tag, "mihomo-linux-amd64-v3-go120-"+tag+".gz", 25550841, "e"),
		fakeAssetFor(tag, "mihomo-linux-arm64-"+tag+".gz", 20698645, "f"),
		fakeAssetFor(tag, "mihomo-linux-arm64-"+tag+".deb", 20605636, "1"),
		fakeAssetFor(tag, "mihomo-linux-armv7-"+tag+".gz", 21064406, "2"),
		fakeAssetFor(tag, "mihomo-linux-386-"+tag+".gz", 21322459, "3"),
		fakeAssetFor(tag, "mihomo-darwin-amd64-"+tag+".gz", 22000000, "4"),
	}
}

func newReleaseServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv
}

func writeRelease(w http.ResponseWriter, status int, body []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// testResolver builds a resolver pointing at a local test server. Caching is
// disabled by default so each test observes its own upstream responses.
func testResolver(t *testing.T, baseURL string, mutate func(*ResolverOptions)) *Resolver {
	t.Helper()
	opts := ResolverOptions{BaseURL: baseURL, CacheTTL: -1}
	if mutate != nil {
		mutate(&opts)
	}
	resolver, err := NewResolver(opts)
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}
	return resolver
}

func TestResolveLatestStableRelease(t *testing.T) {
	body := releaseBody(t, testVersion, false, false, standardAssets(testVersion))

	var mu sync.Mutex
	var (
		hits          int
		method        string
		requestPath   string
		accept        string
		userAgent     string
		apiVersion    string
		authorization string
	)
	srv := newReleaseServer(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		method = r.Method
		requestPath = r.URL.Path
		accept = r.Header.Get("Accept")
		userAgent = r.Header.Get("User-Agent")
		apiVersion = r.Header.Get("X-GitHub-Api-Version")
		authorization = r.Header.Get("Authorization")
		mu.Unlock()
		writeRelease(w, http.StatusOK, body)
	})

	resolver := testResolver(t, srv.URL, nil)
	release, err := resolver.Resolve(context.Background(), ResolveRequest{Arch: ArchAMD64})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	mu.Lock()
	gotHits, gotMethod, gotPath := hits, method, requestPath
	gotAccept, gotUserAgent, gotAPIVersion, gotAuth := accept, userAgent, apiVersion, authorization
	mu.Unlock()

	if gotHits != 1 {
		t.Errorf("upstream requests = %d, want 1", gotHits)
	}
	if gotMethod != http.MethodGet {
		t.Errorf("method = %q, want GET", gotMethod)
	}
	if gotPath != "/repos/MetaCubeX/mihomo/releases/latest" {
		t.Errorf("upstream path = %q, want /repos/MetaCubeX/mihomo/releases/latest", gotPath)
	}
	if gotAccept != "application/vnd.github+json" {
		t.Errorf("Accept = %q", gotAccept)
	}
	if gotUserAgent == "" {
		t.Error("User-Agent is empty; GitHub requires one")
	}
	if gotAPIVersion != "2022-11-28" {
		t.Errorf("X-GitHub-Api-Version = %q", gotAPIVersion)
	}
	if gotAuth != "" {
		t.Errorf("Authorization = %q, want empty without a token", gotAuth)
	}

	assetName := "mihomo-linux-amd64-compatible-" + testVersion + ".gz"
	want := Release{
		Version:     testVersion,
		OS:          "linux",
		Arch:        ArchAMD64,
		AssetName:   assetName,
		SizeBytes:   22782316,
		SHA256:      strings.Repeat("a", 64),
		DownloadURL: officialURL(testVersion, assetName),
	}
	if release != want {
		t.Errorf("Release = %+v\nwant      %+v", release, want)
	}
	if len(release.SHA256) != 64 || release.SHA256 != strings.ToLower(release.SHA256) {
		t.Errorf("sha256 = %q, want 64 lowercase hex characters", release.SHA256)
	}
}

func TestResolveSpecifiedVersion(t *testing.T) {
	body := releaseBody(t, testVersion, false, false, standardAssets(testVersion))

	var mu sync.Mutex
	var requestPath, rawQuery string
	srv := newReleaseServer(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requestPath = r.URL.Path
		rawQuery = r.URL.RawQuery
		mu.Unlock()
		writeRelease(w, http.StatusOK, body)
	})

	resolver := testResolver(t, srv.URL, nil)
	release, err := resolver.Resolve(context.Background(), ResolveRequest{Arch: ArchARM64, Version: testVersion})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	mu.Lock()
	gotPath, gotQuery := requestPath, rawQuery
	mu.Unlock()
	if gotPath != "/repos/MetaCubeX/mihomo/releases/tags/v1.19.35" {
		t.Errorf("upstream path = %q, want the release tag endpoint", gotPath)
	}
	if gotQuery != "" {
		t.Errorf("upstream query = %q, want empty", gotQuery)
	}
	assetName := "mihomo-linux-arm64-" + testVersion + ".gz"
	want := Release{
		Version:     testVersion,
		OS:          "linux",
		Arch:        ArchARM64,
		AssetName:   assetName,
		SizeBytes:   20698645,
		SHA256:      strings.Repeat("f", 64),
		DownloadURL: officialURL(testVersion, assetName),
	}
	if release != want {
		t.Errorf("Release = %+v\nwant      %+v", release, want)
	}
}

func TestResolveAMD64PrefersCompatibleAsset(t *testing.T) {
	assets := []fakeAsset{
		fakeAssetFor(testVersion, "mihomo-linux-amd64-v1-"+testVersion+".gz", 22782307, "c"),
		fakeAssetFor(testVersion, "mihomo-linux-amd64-compatible-"+testVersion+".gz", 22782316, "a"),
	}
	body := releaseBody(t, testVersion, false, false, assets)
	srv := newReleaseServer(t, func(w http.ResponseWriter, _ *http.Request) {
		writeRelease(w, http.StatusOK, body)
	})
	resolver := testResolver(t, srv.URL, nil)
	release, err := resolver.Resolve(context.Background(), ResolveRequest{Arch: ArchAMD64})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	wantName := "mihomo-linux-amd64-compatible-" + testVersion + ".gz"
	if release.AssetName != wantName {
		t.Errorf("AssetName = %q, want %q", release.AssetName, wantName)
	}
	if release.SHA256 != strings.Repeat("a", 64) || release.SizeBytes != 22782316 {
		t.Errorf("Release = %+v, want the compatible asset metadata", release)
	}
}

func TestResolveAMD64FallsBackToV1Build(t *testing.T) {
	assets := []fakeAsset{
		fakeAssetFor(testVersion, "mihomo-linux-amd64-v1-"+testVersion+".gz", 22782307, "c"),
		fakeAssetFor(testVersion, "mihomo-linux-amd64-"+testVersion+".gz", 22748602, "b"),
		fakeAssetFor(testVersion, "mihomo-linux-amd64-v2-go123-"+testVersion+".gz", 22576614, "d"),
		fakeAssetFor(testVersion, "mihomo-linux-amd64-v3-go120-"+testVersion+".gz", 25550841, "e"),
	}
	body := releaseBody(t, testVersion, false, false, assets)
	srv := newReleaseServer(t, func(w http.ResponseWriter, _ *http.Request) {
		writeRelease(w, http.StatusOK, body)
	})
	resolver := testResolver(t, srv.URL, nil)
	release, err := resolver.Resolve(context.Background(), ResolveRequest{Arch: ArchAMD64})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	wantName := "mihomo-linux-amd64-v1-" + testVersion + ".gz"
	if release.AssetName != wantName {
		t.Errorf("AssetName = %q, want %q", release.AssetName, wantName)
	}
	if release.SHA256 != strings.Repeat("c", 64) {
		t.Errorf("SHA256 = %q, want the v1 amd64 asset digest", release.SHA256)
	}
	if release.SizeBytes != 22782307 {
		t.Errorf("SizeBytes = %d, want the v1 amd64 asset size", release.SizeBytes)
	}
	if release.DownloadURL != officialURL(testVersion, wantName) {
		t.Errorf("DownloadURL = %q, want the v1 amd64 asset URL", release.DownloadURL)
	}
	if release.Arch != ArchAMD64 || release.OS != TargetOS {
		t.Errorf("Release = %+v, want linux/amd64", release)
	}
}

func TestResolveAMD64RejectsUnsupportedInstructionSets(t *testing.T) {
	cases := []struct {
		name   string
		assets []fakeAsset
	}{
		{
			name: "only plain amd64 (GOAMD64=v3)",
			assets: []fakeAsset{
				fakeAssetFor(testVersion, "mihomo-linux-amd64-"+testVersion+".gz", 22748602, "b"),
			},
		},
		{
			name: "only v2 and v3 variants",
			assets: []fakeAsset{
				fakeAssetFor(testVersion, "mihomo-linux-amd64-v2-"+testVersion+".gz", 1, "a"),
				fakeAssetFor(testVersion, "mihomo-linux-amd64-v2-go123-"+testVersion+".gz", 2, "b"),
				fakeAssetFor(testVersion, "mihomo-linux-amd64-v3-"+testVersion+".gz", 3, "c"),
				fakeAssetFor(testVersion, "mihomo-linux-amd64-v3-go120-"+testVersion+".gz", 4, "d"),
			},
		},
		{
			name: "only special go120 and go123 suffix assets",
			assets: []fakeAsset{
				fakeAssetFor(testVersion, "mihomo-linux-amd64-go120-"+testVersion+".gz", 1, "a"),
				fakeAssetFor(testVersion, "mihomo-linux-amd64-go123-"+testVersion+".gz", 2, "b"),
				fakeAssetFor(testVersion, "mihomo-linux-amd64-v1-go120-"+testVersion+".gz", 3, "c"),
				fakeAssetFor(testVersion, "mihomo-linux-amd64-v1-go123-"+testVersion+".gz", 4, "d"),
				fakeAssetFor(testVersion, "mihomo-linux-amd64-compatible-go120-"+testVersion+".gz", 5, "e"),
				fakeAssetFor(testVersion, "mihomo-linux-amd64-compatible-go123-"+testVersion+".gz", 6, "f"),
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := releaseBody(t, testVersion, false, false, tc.assets)
			srv := newReleaseServer(t, func(w http.ResponseWriter, _ *http.Request) {
				writeRelease(w, http.StatusOK, body)
			})
			resolver := testResolver(t, srv.URL, nil)
			_, err := resolver.Resolve(context.Background(), ResolveRequest{Arch: ArchAMD64})
			if !errors.Is(err, ErrAssetNotFound) {
				t.Fatalf("Resolve error = %v, want ErrAssetNotFound", err)
			}
		})
	}
}

func TestResolveRejectsInvalidPreferredAssetMetadata(t *testing.T) {
	compatName := "mihomo-linux-amd64-compatible-" + testVersion + ".gz"
	v1Name := "mihomo-linux-amd64-v1-" + testVersion + ".gz"
	cases := []struct {
		name   string
		mutate func(*fakeAsset)
	}{
		{
			name: "missing digest",
			mutate: func(a *fakeAsset) {
				a.Digest = ""
			},
		},
		{
			name: "malformed digest",
			mutate: func(a *fakeAsset) {
				a.Digest = "sha256:not-a-sha256"
			},
		},
		{
			name: "invalid size",
			mutate: func(a *fakeAsset) {
				a.Size = 0
			},
		},
		{
			name: "untrusted download URL",
			mutate: func(a *fakeAsset) {
				a.URL = "https://github.com/Other/mihomo/releases/download/" + testVersion + "/" + compatName
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			preferred := fakeAssetFor(testVersion, compatName, 22782316, "a")
			tc.mutate(&preferred)
			assets := []fakeAsset{
				preferred,
				fakeAssetFor(testVersion, v1Name, 22782307, "c"),
			}
			body := releaseBody(t, testVersion, false, false, assets)
			srv := newReleaseServer(t, func(w http.ResponseWriter, _ *http.Request) {
				writeRelease(w, http.StatusOK, body)
			})
			resolver := testResolver(t, srv.URL, nil)
			_, err := resolver.Resolve(context.Background(), ResolveRequest{Arch: ArchAMD64})
			if !errors.Is(err, ErrInvalidMetadata) {
				t.Fatalf("Resolve error = %v, want ErrInvalidMetadata (no fallback around invalid preferred metadata)", err)
			}
		})
	}
}

func TestResolveValidatesV1FallbackMetadata(t *testing.T) {
	v1Name := "mihomo-linux-amd64-v1-" + testVersion + ".gz"
	cases := []struct {
		name   string
		mutate func(*fakeAsset)
	}{
		{
			name: "missing digest",
			mutate: func(a *fakeAsset) {
				a.Digest = ""
			},
		},
		{
			name: "malformed digest",
			mutate: func(a *fakeAsset) {
				a.Digest = "sha256:" + strings.Repeat("z", 64)
			},
		},
		{
			name: "zero size",
			mutate: func(a *fakeAsset) {
				a.Size = 0
			},
		},
		{
			name: "negative size",
			mutate: func(a *fakeAsset) {
				a.Size = -1
			},
		},
		{
			name: "untrusted download URL",
			mutate: func(a *fakeAsset) {
				a.URL = "https://github.com/Other/mihomo/releases/download/" + testVersion + "/" + v1Name
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			asset := fakeAssetFor(testVersion, v1Name, 22782307, "c")
			tc.mutate(&asset)
			body := releaseBody(t, testVersion, false, false, []fakeAsset{asset})
			srv := newReleaseServer(t, func(w http.ResponseWriter, _ *http.Request) {
				writeRelease(w, http.StatusOK, body)
			})
			resolver := testResolver(t, srv.URL, nil)
			_, err := resolver.Resolve(context.Background(), ResolveRequest{Arch: ArchAMD64})
			if !errors.Is(err, ErrInvalidMetadata) {
				t.Fatalf("Resolve error = %v, want ErrInvalidMetadata", err)
			}
		})
	}
}

func TestResolveARM64Regression(t *testing.T) {
	body := releaseBody(t, testVersion, false, false, standardAssets(testVersion))
	srv := newReleaseServer(t, func(w http.ResponseWriter, _ *http.Request) {
		writeRelease(w, http.StatusOK, body)
	})
	resolver := testResolver(t, srv.URL, nil)
	release, err := resolver.Resolve(context.Background(), ResolveRequest{Arch: ArchARM64})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	assetName := "mihomo-linux-arm64-" + testVersion + ".gz"
	want := Release{
		Version:     testVersion,
		OS:          "linux",
		Arch:        ArchARM64,
		AssetName:   assetName,
		SizeBytes:   20698645,
		SHA256:      strings.Repeat("f", 64),
		DownloadURL: officialURL(testVersion, assetName),
	}
	if release != want {
		t.Errorf("Release = %+v\nwant      %+v", release, want)
	}
}

func TestResolveDoesNotSelectOtherArchitectureAssets(t *testing.T) {
	cases := []struct {
		name   string
		arch   string
		assets []fakeAsset
	}{
		{
			name: "amd64 request with only arm64 assets",
			arch: ArchAMD64,
			assets: []fakeAsset{
				fakeAssetFor(testVersion, "mihomo-linux-arm64-"+testVersion+".gz", 1, "a"),
			},
		},
		{
			name: "arm64 request with only amd64 assets",
			arch: ArchARM64,
			assets: []fakeAsset{
				fakeAssetFor(testVersion, "mihomo-linux-amd64-compatible-"+testVersion+".gz", 1, "a"),
				fakeAssetFor(testVersion, "mihomo-linux-amd64-"+testVersion+".gz", 1, "b"),
			},
		},
		{
			name: "amd64 request with only other instruction-set variants",
			arch: ArchAMD64,
			assets: []fakeAsset{
				fakeAssetFor(testVersion, "mihomo-linux-amd64-v2-go123-"+testVersion+".gz", 1, "b"),
				fakeAssetFor(testVersion, "mihomo-linux-amd64-compatible-go120-"+testVersion+".gz", 1, "c"),
			},
		},
		{
			name: "arm64 request with only armv7 asset",
			arch: ArchARM64,
			assets: []fakeAsset{
				fakeAssetFor(testVersion, "mihomo-linux-armv7-"+testVersion+".gz", 1, "a"),
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := releaseBody(t, testVersion, false, false, tc.assets)
			srv := newReleaseServer(t, func(w http.ResponseWriter, _ *http.Request) {
				writeRelease(w, http.StatusOK, body)
			})
			resolver := testResolver(t, srv.URL, nil)
			_, err := resolver.Resolve(context.Background(), ResolveRequest{Arch: tc.arch})
			if !errors.Is(err, ErrAssetNotFound) {
				t.Fatalf("Resolve error = %v, want ErrAssetNotFound", err)
			}
		})
	}
}

func TestResolveRejectsInvalidArchitecture(t *testing.T) {
	var hits atomic.Int32
	body := releaseBody(t, testVersion, false, false, standardAssets(testVersion))
	srv := newReleaseServer(t, func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		writeRelease(w, http.StatusOK, body)
	})
	resolver := testResolver(t, srv.URL, nil)
	for _, arch := range []string{"", "386", "AMD64", "arm", "armv7", "linux/amd64", "amd64 "} {
		if _, err := resolver.Resolve(context.Background(), ResolveRequest{Arch: arch}); !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("Resolve(arch=%q) error = %v, want ErrInvalidRequest", arch, err)
		}
	}
	if got := hits.Load(); got != 0 {
		t.Errorf("upstream requests = %d, want 0 for invalid requests", got)
	}
}

func TestResolveRejectsInvalidVersion(t *testing.T) {
	var hits atomic.Int32
	body := releaseBody(t, testVersion, false, false, standardAssets(testVersion))
	srv := newReleaseServer(t, func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		writeRelease(w, http.StatusOK, body)
	})
	resolver := testResolver(t, srv.URL, nil)
	versions := []string{
		"latest",
		"1.19.35",
		"v1.19",
		"v01.19.35",
		"v1.19.35-beta.1",
		"v1.19.35+build",
		"v1.19.35/../v2.0.0",
		"v1.19.35 ",
	}
	for _, version := range versions {
		if _, err := resolver.Resolve(context.Background(), ResolveRequest{Arch: ArchAMD64, Version: version}); !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("Resolve(version=%q) error = %v, want ErrInvalidRequest", version, err)
		}
	}
	if got := hits.Load(); got != 0 {
		t.Errorf("upstream requests = %d, want 0 for invalid requests", got)
	}
}

func TestResolveVersionNotFound(t *testing.T) {
	body := []byte(`{"message":"Not Found"}`)
	srv := newReleaseServer(t, func(w http.ResponseWriter, _ *http.Request) {
		writeRelease(w, http.StatusNotFound, body)
	})
	resolver := testResolver(t, srv.URL, nil)
	for _, version := range []string{"", "v9.9.9"} {
		_, err := resolver.Resolve(context.Background(), ResolveRequest{Arch: ArchAMD64, Version: version})
		if !errors.Is(err, ErrReleaseNotFound) {
			t.Errorf("Resolve(version=%q) error = %v, want ErrReleaseNotFound", version, err)
		}
	}
}

func TestResolveRejectsDraftAndPrereleaseReleases(t *testing.T) {
	cases := []struct {
		name       string
		version    string
		draft      bool
		prerelease bool
	}{
		{name: "latest draft", draft: true},
		{name: "latest prerelease", prerelease: true},
		{name: "requested draft", version: testVersion, draft: true},
		{name: "requested prerelease", version: testVersion, prerelease: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := releaseBody(t, testVersion, tc.draft, tc.prerelease, standardAssets(testVersion))
			srv := newReleaseServer(t, func(w http.ResponseWriter, _ *http.Request) {
				writeRelease(w, http.StatusOK, body)
			})
			resolver := testResolver(t, srv.URL, nil)
			_, err := resolver.Resolve(context.Background(), ResolveRequest{Arch: ArchAMD64, Version: tc.version})
			if !errors.Is(err, ErrReleaseNotFound) {
				t.Fatalf("Resolve error = %v, want ErrReleaseNotFound", err)
			}
			if errors.Is(err, ErrInvalidMetadata) {
				t.Fatalf("Resolve error = %v, must not be classified as invalid metadata", err)
			}
		})
	}
}

func TestResolveAssetNotFound(t *testing.T) {
	body := releaseBody(t, testVersion, false, false, nil)
	srv := newReleaseServer(t, func(w http.ResponseWriter, _ *http.Request) {
		writeRelease(w, http.StatusOK, body)
	})
	resolver := testResolver(t, srv.URL, nil)
	if _, err := resolver.Resolve(context.Background(), ResolveRequest{Arch: ArchAMD64}); !errors.Is(err, ErrAssetNotFound) {
		t.Fatalf("Resolve error = %v, want ErrAssetNotFound", err)
	}
}

func TestResolveRejectsMissingDigest(t *testing.T) {
	assetName := "mihomo-linux-amd64-compatible-" + testVersion + ".gz"
	assets := []fakeAsset{{
		Name: assetName,
		Size: 22782316,
		URL:  officialURL(testVersion, assetName),
		// Digest deliberately absent.
	}}
	body := releaseBody(t, testVersion, false, false, assets)
	srv := newReleaseServer(t, func(w http.ResponseWriter, _ *http.Request) {
		writeRelease(w, http.StatusOK, body)
	})
	resolver := testResolver(t, srv.URL, nil)
	if _, err := resolver.Resolve(context.Background(), ResolveRequest{Arch: ArchAMD64}); !errors.Is(err, ErrInvalidMetadata) {
		t.Fatalf("Resolve error = %v, want ErrInvalidMetadata", err)
	}
}

func TestResolveRejectsMalformedDigests(t *testing.T) {
	assetName := "mihomo-linux-amd64-compatible-" + testVersion + ".gz"
	cases := []struct {
		name   string
		digest string
	}{
		{name: "missing sha256 prefix", digest: strings.Repeat("a", 64)},
		{name: "wrong algorithm", digest: "sha512:" + strings.Repeat("a", 128)},
		{name: "too short", digest: "sha256:" + strings.Repeat("a", 63)},
		{name: "too long", digest: "sha256:" + strings.Repeat("a", 65)},
		{name: "non hex", digest: "sha256:" + strings.Repeat("z", 64)},
		{name: "uppercase prefix", digest: "SHA256:" + strings.Repeat("a", 64)},
		{name: "trailing space", digest: "sha256:" + strings.Repeat("a", 64) + " "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assets := []fakeAsset{{
				Name:   assetName,
				Size:   22782316,
				Digest: tc.digest,
				URL:    officialURL(testVersion, assetName),
			}}
			body := releaseBody(t, testVersion, false, false, assets)
			srv := newReleaseServer(t, func(w http.ResponseWriter, _ *http.Request) {
				writeRelease(w, http.StatusOK, body)
			})
			resolver := testResolver(t, srv.URL, nil)
			_, err := resolver.Resolve(context.Background(), ResolveRequest{Arch: ArchAMD64})
			if !errors.Is(err, ErrInvalidMetadata) {
				t.Fatalf("Resolve error = %v, want ErrInvalidMetadata", err)
			}
		})
	}
}

func TestResolveNormalizesDigestCase(t *testing.T) {
	assetName := "mihomo-linux-amd64-compatible-" + testVersion + ".gz"
	assets := []fakeAsset{{
		Name:   assetName,
		Size:   22782316,
		Digest: "sha256:" + strings.Repeat("AB", 32),
		URL:    officialURL(testVersion, assetName),
	}}
	body := releaseBody(t, testVersion, false, false, assets)
	srv := newReleaseServer(t, func(w http.ResponseWriter, _ *http.Request) {
		writeRelease(w, http.StatusOK, body)
	})
	resolver := testResolver(t, srv.URL, nil)
	release, err := resolver.Resolve(context.Background(), ResolveRequest{Arch: ArchAMD64})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	want := strings.Repeat("ab", 32)
	if release.SHA256 != want {
		t.Errorf("SHA256 = %q, want lowercase %q", release.SHA256, want)
	}
}

func TestResolveRejectsInvalidAssetSize(t *testing.T) {
	assetName := "mihomo-linux-amd64-compatible-" + testVersion + ".gz"
	for _, size := range []int64{0, -1, -22782316} {
		assets := []fakeAsset{{
			Name:   assetName,
			Size:   size,
			Digest: hexDigest("a"),
			URL:    officialURL(testVersion, assetName),
		}}
		body := releaseBody(t, testVersion, false, false, assets)
		srv := newReleaseServer(t, func(w http.ResponseWriter, _ *http.Request) {
			writeRelease(w, http.StatusOK, body)
		})
		resolver := testResolver(t, srv.URL, nil)
		if _, err := resolver.Resolve(context.Background(), ResolveRequest{Arch: ArchAMD64}); !errors.Is(err, ErrInvalidMetadata) {
			t.Errorf("size %d: Resolve error = %v, want ErrInvalidMetadata", size, err)
		}
	}
}

func TestResolveRejectsUntrustedAssetDownloadURLs(t *testing.T) {
	assetName := "mihomo-linux-amd64-compatible-" + testVersion + ".gz"
	good := officialURL(testVersion, assetName)
	cases := []struct {
		name string
		url  string
	}{
		{name: "missing URL", url: ""},
		{name: "http scheme", url: "http://github.com/MetaCubeX/mihomo/releases/download/" + testVersion + "/" + assetName},
		{name: "lookalike host", url: "https://github.com.evil.invalid/MetaCubeX/mihomo/releases/download/" + testVersion + "/" + assetName},
		{name: "wrong repository", url: "https://github.com/Other/mihomo/releases/download/" + testVersion + "/" + assetName},
		{name: "different asset name", url: "https://github.com/MetaCubeX/mihomo/releases/download/" + testVersion + "/other.gz"},
		{name: "query string", url: good + "?download=1"},
		{name: "fragment", url: good + "#fragment"},
		{name: "userinfo", url: "https://user@github.com/MetaCubeX/mihomo/releases/download/" + testVersion + "/" + assetName},
		{name: "explicit port", url: "https://github.com:443/MetaCubeX/mihomo/releases/download/" + testVersion + "/" + assetName},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assets := []fakeAsset{{
				Name:   assetName,
				Size:   22782316,
				Digest: hexDigest("a"),
				URL:    tc.url,
			}}
			body := releaseBody(t, testVersion, false, false, assets)
			srv := newReleaseServer(t, func(w http.ResponseWriter, _ *http.Request) {
				writeRelease(w, http.StatusOK, body)
			})
			resolver := testResolver(t, srv.URL, nil)
			_, err := resolver.Resolve(context.Background(), ResolveRequest{Arch: ArchAMD64})
			if !errors.Is(err, ErrInvalidMetadata) {
				t.Fatalf("Resolve error = %v, want ErrInvalidMetadata", err)
			}
		})
	}
}

func TestResolveRejectsVersionTagMismatch(t *testing.T) {
	body := releaseBody(t, "v1.19.36", false, false, standardAssets("v1.19.36"))
	srv := newReleaseServer(t, func(w http.ResponseWriter, _ *http.Request) {
		writeRelease(w, http.StatusOK, body)
	})
	resolver := testResolver(t, srv.URL, nil)
	_, err := resolver.Resolve(context.Background(), ResolveRequest{Arch: ArchAMD64, Version: testVersion})
	if !errors.Is(err, ErrInvalidMetadata) {
		t.Fatalf("Resolve error = %v, want ErrInvalidMetadata", err)
	}
}

func TestResolveRejectsInvalidReleaseTags(t *testing.T) {
	for _, tag := range []string{"", "latest", "1.19.35", "v1.19", "v1.19.35-beta.1", "v1.19.35/../v2.0.0"} {
		body := releaseBody(t, tag, false, false, nil)
		srv := newReleaseServer(t, func(w http.ResponseWriter, _ *http.Request) {
			writeRelease(w, http.StatusOK, body)
		})
		resolver := testResolver(t, srv.URL, nil)
		if _, err := resolver.Resolve(context.Background(), ResolveRequest{Arch: ArchAMD64}); !errors.Is(err, ErrInvalidMetadata) {
			t.Errorf("tag %q: Resolve error = %v, want ErrInvalidMetadata", tag, err)
		}
	}
}

func TestResolveRejectsDuplicateSelectedAsset(t *testing.T) {
	name := "mihomo-linux-amd64-compatible-" + testVersion + ".gz"
	assets := []fakeAsset{
		fakeAssetFor(testVersion, name, 22782316, "a"),
		fakeAssetFor(testVersion, name, 22782317, "b"),
	}
	body := releaseBody(t, testVersion, false, false, assets)
	srv := newReleaseServer(t, func(w http.ResponseWriter, _ *http.Request) {
		writeRelease(w, http.StatusOK, body)
	})
	resolver := testResolver(t, srv.URL, nil)
	if _, err := resolver.Resolve(context.Background(), ResolveRequest{Arch: ArchAMD64}); !errors.Is(err, ErrInvalidMetadata) {
		t.Fatalf("Resolve error = %v, want ErrInvalidMetadata", err)
	}
}

func TestResolveRejectsOversizedResponse(t *testing.T) {
	body := []byte(`{"tag_name":"` + testVersion + `","draft":false,"prerelease":false,"assets":[],"padding":"` +
		strings.Repeat("x", maxResponseBytes) + `"}`)
	srv := newReleaseServer(t, func(w http.ResponseWriter, _ *http.Request) {
		writeRelease(w, http.StatusOK, body)
	})
	resolver := testResolver(t, srv.URL, nil)
	if _, err := resolver.Resolve(context.Background(), ResolveRequest{Arch: ArchAMD64}); !errors.Is(err, ErrInvalidMetadata) {
		t.Fatalf("Resolve error = %v, want ErrInvalidMetadata", err)
	}
}

func TestResolveRejectsInvalidJSON(t *testing.T) {
	bodies := map[string]string{
		"empty body":        "",
		"plain text":        "not json",
		"truncated object":  `{"tag_name":"v1.19.35"`,
		"null":              "null",
		"array":             "[]",
		"wrong tag type":    `{"tag_name":123,"draft":false,"prerelease":false,"assets":[]}`,
		"wrong assets type": `{"tag_name":"v1.19.35","draft":false,"prerelease":false,"assets":"nope"}`,
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			srv := newReleaseServer(t, func(w http.ResponseWriter, _ *http.Request) {
				writeRelease(w, http.StatusOK, []byte(body))
			})
			resolver := testResolver(t, srv.URL, nil)
			if _, err := resolver.Resolve(context.Background(), ResolveRequest{Arch: ArchAMD64}); !errors.Is(err, ErrInvalidMetadata) {
				t.Fatalf("Resolve error = %v, want ErrInvalidMetadata", err)
			}
		})
	}
}

func TestResolveUpstreamErrorStatuses(t *testing.T) {
	for _, status := range []int{400, 401, 418, 500, 502, 503} {
		body := []byte(`{"message":"upstream failure"}`)
		srv := newReleaseServer(t, func(w http.ResponseWriter, _ *http.Request) {
			writeRelease(w, status, body)
		})
		resolver := testResolver(t, srv.URL, nil)
		_, err := resolver.Resolve(context.Background(), ResolveRequest{Arch: ArchAMD64})
		if !errors.Is(err, ErrUpstream) {
			t.Errorf("status %d: Resolve error = %v, want ErrUpstream", status, err)
		}
		if errors.Is(err, ErrRateLimited) {
			t.Errorf("status %d: Resolve error = %v, must not be ErrRateLimited", status, err)
		}
	}
}

func TestResolveRateLimited(t *testing.T) {
	cases := []struct {
		name   string
		status int
		header map[string]string
		body   string
		want   error
	}{
		{
			name:   "403 with exhausted quota",
			status: http.StatusForbidden,
			header: map[string]string{"X-RateLimit-Remaining": "0"},
			body:   `{"message":"API rate limit exceeded"}`,
			want:   ErrRateLimited,
		},
		{
			name:   "403 with retry-after",
			status: http.StatusForbidden,
			header: map[string]string{"Retry-After": "60"},
			body:   `{"message":"You have exceeded a secondary rate limit"}`,
			want:   ErrRateLimited,
		},
		{
			name:   "403 with rate limit message",
			status: http.StatusForbidden,
			body:   `{"message":"API rate limit exceeded for 203.0.113.10"}`,
			want:   ErrRateLimited,
		},
		{
			name:   "429 too many requests",
			status: http.StatusTooManyRequests,
			body:   `{"message":"Too Many Requests"}`,
			want:   ErrRateLimited,
		},
		{
			name:   "403 without rate limit signal",
			status: http.StatusForbidden,
			body:   `{"message":"Forbidden"}`,
			want:   ErrUpstream,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := newReleaseServer(t, func(w http.ResponseWriter, _ *http.Request) {
				for key, value := range tc.header {
					w.Header().Set(key, value)
				}
				writeRelease(w, tc.status, []byte(tc.body))
			})
			resolver := testResolver(t, srv.URL, nil)
			_, err := resolver.Resolve(context.Background(), ResolveRequest{Arch: ArchAMD64})
			if !errors.Is(err, tc.want) {
				t.Fatalf("Resolve error = %v, want %v", err, tc.want)
			}
			if tc.want == ErrRateLimited && errors.Is(err, ErrUpstream) {
				t.Errorf("rate limited error = %v, must not be ErrUpstream", err)
			}
		})
	}
}

func TestResolveTimesOut(t *testing.T) {
	srv := newReleaseServer(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	})
	resolver := testResolver(t, srv.URL, func(opts *ResolverOptions) {
		opts.Timeout = 25 * time.Millisecond
	})
	start := time.Now()
	_, err := resolver.Resolve(context.Background(), ResolveRequest{Arch: ArchAMD64})
	elapsed := time.Since(start)
	if !errors.Is(err, ErrUpstreamTimeout) {
		t.Fatalf("Resolve error = %v, want ErrUpstreamTimeout", err)
	}
	if errors.Is(err, context.Canceled) {
		t.Errorf("timeout error = %v, must not be reported as caller cancellation", err)
	}
	if elapsed > 2*time.Second {
		t.Errorf("Resolve took %v, want a bounded timeout", elapsed)
	}
}

func TestResolveRequestCancellation(t *testing.T) {
	started := make(chan struct{})
	var once sync.Once
	srv := newReleaseServer(t, func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(started) })
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	})
	resolver := testResolver(t, srv.URL, func(opts *ResolverOptions) {
		opts.Timeout = 5 * time.Second
	})

	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() {
		_, err := resolver.Resolve(ctx, ResolveRequest{Arch: ArchAMD64})
		result <- err
	}()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("upstream request was never started")
	}
	cancel()

	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Resolve error = %v, want context.Canceled", err)
		}
		if errors.Is(err, ErrUpstreamTimeout) {
			t.Errorf("canceled error = %v, must not be ErrUpstreamTimeout", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Resolve did not return after the context was canceled")
	}
}

func TestResolvePreCanceledContextDoesNotReachUpstream(t *testing.T) {
	var hits atomic.Int32
	srv := newReleaseServer(t, func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		writeRelease(w, http.StatusOK, []byte(`{}`))
	})
	resolver := testResolver(t, srv.URL, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := resolver.Resolve(ctx, ResolveRequest{Arch: ArchAMD64}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Resolve error = %v, want context.Canceled", err)
	}
	if got := hits.Load(); got != 0 {
		t.Errorf("upstream requests = %d, want 0", got)
	}
}

func TestResolveRejectsUntrustedRedirects(t *testing.T) {
	body := releaseBody(t, testVersion, false, false, standardAssets(testVersion))
	var targetHits atomic.Int32
	target := newReleaseServer(t, func(w http.ResponseWriter, _ *http.Request) {
		targetHits.Add(1)
		writeRelease(w, http.StatusOK, body)
	})
	cases := []struct {
		name     string
		location string
	}{
		{name: "different origin", location: target.URL + "/repos/MetaCubeX/mihomo/releases/latest"},
		{name: "untrusted external host", location: "https://evil.example.invalid/repos/MetaCubeX/mihomo/releases/latest"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := newReleaseServer(t, func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, tc.location, http.StatusFound)
			})
			resolver := testResolver(t, srv.URL, nil)
			_, err := resolver.Resolve(context.Background(), ResolveRequest{Arch: ArchAMD64})
			if !errors.Is(err, ErrUpstream) {
				t.Fatalf("Resolve error = %v, want ErrUpstream", err)
			}
		})
	}
	if got := targetHits.Load(); got != 0 {
		t.Errorf("untrusted redirect target was contacted %d times, want 0", got)
	}
}

func TestResolveFollowsTrustedSameOriginRedirect(t *testing.T) {
	body := releaseBody(t, testVersion, false, false, standardAssets(testVersion))
	var redirects atomic.Int32
	srv := newReleaseServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/MetaCubeX/mihomo/releases/latest":
			redirects.Add(1)
			http.Redirect(w, r, "/redirected/latest", http.StatusFound)
		case "/redirected/latest":
			writeRelease(w, http.StatusOK, body)
		default:
			http.NotFound(w, r)
		}
	})
	resolver := testResolver(t, srv.URL, nil)
	release, err := resolver.Resolve(context.Background(), ResolveRequest{Arch: ArchAMD64})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if got := redirects.Load(); got != 1 {
		t.Errorf("same-origin redirects = %d, want 1", got)
	}
	if release.Version != testVersion {
		t.Errorf("Version = %q, want %q", release.Version, testVersion)
	}
}

func TestResolveCachesReleaseMetadata(t *testing.T) {
	var hits atomic.Int32
	body := releaseBody(t, testVersion, false, false, standardAssets(testVersion))
	srv := newReleaseServer(t, func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		writeRelease(w, http.StatusOK, body)
	})

	var mu sync.Mutex
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	resolver, err := NewResolver(ResolverOptions{
		BaseURL:  srv.URL,
		CacheTTL: time.Minute,
		Now: func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		},
	})
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}
	ctx := context.Background()

	if _, err := resolver.Resolve(ctx, ResolveRequest{Arch: ArchAMD64}); err != nil {
		t.Fatalf("latest amd64: %v", err)
	}
	if _, err := resolver.Resolve(ctx, ResolveRequest{Arch: ArchARM64}); err != nil {
		t.Fatalf("latest arm64: %v", err)
	}
	// The latest release is also cached under its tag.
	if _, err := resolver.Resolve(ctx, ResolveRequest{Arch: ArchAMD64, Version: testVersion}); err != nil {
		t.Fatalf("versioned amd64: %v", err)
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("upstream requests = %d, want 1 while the cache entry is fresh", got)
	}

	mu.Lock()
	now = now.Add(2 * time.Minute)
	mu.Unlock()
	if _, err := resolver.Resolve(ctx, ResolveRequest{Arch: ArchAMD64}); err != nil {
		t.Fatalf("latest amd64 after expiry: %v", err)
	}
	if got := hits.Load(); got != 2 {
		t.Fatalf("upstream requests = %d, want 2 after the cache entry expired", got)
	}
}

func TestResolveTokenIsSentButNotLeaked(t *testing.T) {
	const token = "ghp_exampleTokenValueDoNotLeak"
	var mu sync.Mutex
	var authorization string
	srv := newReleaseServer(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		authorization = r.Header.Get("Authorization")
		mu.Unlock()
		writeRelease(w, http.StatusInternalServerError, []byte(`{"message":"boom"}`))
	})
	resolver := testResolver(t, srv.URL, func(opts *ResolverOptions) {
		opts.Token = token
	})
	_, err := resolver.Resolve(context.Background(), ResolveRequest{Arch: ArchAMD64})
	if !errors.Is(err, ErrUpstream) {
		t.Fatalf("Resolve error = %v, want ErrUpstream", err)
	}
	mu.Lock()
	gotAuth := authorization
	mu.Unlock()
	if gotAuth != "Bearer "+token {
		t.Errorf("Authorization header was not sent to the trusted source")
	}
	if strings.Contains(err.Error(), token) {
		t.Errorf("returned error leaks the token: %v", err)
	}
}

func TestNewResolverRejectsInvalidBaseURL(t *testing.T) {
	for _, base := range []string{
		"ftp://api.github.com",
		"/relative/path",
		"not a url",
		"https://",
		"https://user:pass@api.github.com",
		"https://api.github.com?x=1",
		"https://api.github.com#fragment",
	} {
		if _, err := NewResolver(ResolverOptions{BaseURL: base}); err == nil {
			t.Errorf("NewResolver(BaseURL=%q) succeeded, want an error", base)
		}
	}
}
