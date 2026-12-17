package core

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

const (
	// TargetOS is the only operating system supported by the resolver.
	TargetOS = "linux"

	// ArchAMD64 and ArchARM64 are the supported target architectures.
	ArchAMD64 = "amd64"
	ArchARM64 = "arm64"

	// OfficialRepository is the fixed repository that supplies release
	// metadata. It must never be derived from request input.
	OfficialRepository = "MetaCubeX/mihomo"

	// OfficialDownloadBaseURL is the trusted prefix of release asset
	// browser_download_url values.
	OfficialDownloadBaseURL = "https://github.com/MetaCubeX/mihomo/releases/download"
)

// Errors returned by the resolver. Callers match them with errors.Is. Errors
// returned by this package never include response bodies, credentials or
// request headers.
var (
	// ErrInvalidRequest reports an unsupported architecture or a malformed
	// version in the resolve request.
	ErrInvalidRequest = errors.New("core: invalid resolve request")

	// ErrReleaseNotFound reports that the release source has no stable release
	// for the requested version (or for the latest channel).
	ErrReleaseNotFound = errors.New("core: release not found")

	// ErrAssetNotFound reports that a release exists but has no asset for the
	// requested architecture.
	ErrAssetNotFound = errors.New("core: release asset not found")

	// ErrRateLimited reports that the release source refused the request due
	// to rate limiting.
	ErrRateLimited = errors.New("core: release source rate limited")

	// ErrUpstream reports an upstream failure such as a network error or an
	// unexpected HTTP status.
	ErrUpstream = errors.New("core: release source request failed")

	// ErrInvalidMetadata reports that upstream metadata failed integrity
	// validation (malformed JSON, missing or malformed digest, untrusted
	// download URL, invalid asset size, ...).
	ErrInvalidMetadata = errors.New("core: invalid release metadata")

	// ErrUpstreamTimeout reports that the release source did not answer before
	// the configured timeout.
	ErrUpstreamTimeout = errors.New("core: release source request timed out")
)

// versionPattern accepts stable versions of the form vMAJOR.MINOR.PATCH.
// Leading zeros, prerelease and build suffixes are rejected.
var versionPattern = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

// IsSupportedArch reports whether arch is a supported target architecture.
func IsSupportedArch(arch string) bool {
	return arch == ArchAMD64 || arch == ArchARM64
}

// IsValidVersion reports whether version is a stable version of the form
// vMAJOR.MINOR.PATCH.
func IsValidVersion(version string) bool {
	return versionPattern.MatchString(version)
}

// ResolveRequest asks for trustworthy metadata of a stable Mihomo release
// asset. An empty Version selects the latest stable release.
type ResolveRequest struct {
	Arch    string
	Version string
}

// Validate reports whether the request is well formed. It never performs
// network I/O.
func (r ResolveRequest) Validate() error {
	if !IsSupportedArch(r.Arch) {
		return fmt.Errorf("%w: architecture must be amd64 or arm64", ErrInvalidRequest)
	}
	if r.Version != "" && !IsValidVersion(r.Version) {
		return fmt.Errorf("%w: version must be a stable version in the form vMAJOR.MINOR.PATCH", ErrInvalidRequest)
	}
	return nil
}

// Release is the trusted metadata of one Mihomo release asset.
//
// DownloadURL is kept for the download stage and is never serialized into API
// responses; the HTTP layer maps Release onto its own response type.
type Release struct {
	Version     string `json:"version"`
	OS          string `json:"os"`
	Arch        string `json:"arch"`
	AssetName   string `json:"assetName"`
	SizeBytes   int64  `json:"sizeBytes"`
	SHA256      string `json:"sha256"`
	DownloadURL string `json:"-"`
}

// releaseAsset is the subset of a GitHub Release asset used by the resolver.
type releaseAsset struct {
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	Digest             string `json:"digest"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

// releaseMetadata is a validated stable release as returned by the release
// source. It is cached and reused across architectures.
type releaseMetadata struct {
	TagName string
	Assets  []releaseAsset
}

// releasePayload mirrors the GitHub Releases API fields used for validation.
type releasePayload struct {
	TagName    string         `json:"tag_name"`
	Draft      bool           `json:"draft"`
	Prerelease bool           `json:"prerelease"`
	Assets     []releaseAsset `json:"assets"`
}

// candidateAssetNames returns the exact asset names accepted for arch, most
// preferred first. Matching is by exact name so assets for other architectures
// or unauthorised instruction-set variants can never be selected.
//
// Mihomo builds map "amd64-compatible" and "amd64-v1" to GOAMD64=v1, while the
// plain "amd64" asset is GOAMD64=v3 and is not a safe fallback for an unknown
// CPU. Only the two GOAMD64=v1 assets are accepted for amd64; an unknown CPU
// therefore never receives v2/v3 code, and a portable but slower v1 build is
// preferred when available.
func candidateAssetNames(arch, version string) ([]string, error) {
	switch arch {
	case ArchAMD64:
		// The compatible build is preferred because it runs on the widest range
		// of amd64 CPUs. The explicit v1 build is the only accepted fallback.
		// Plain amd64 (GOAMD64=v3), v2 and v3 builds are never selected here.
		return []string{
			"mihomo-linux-amd64-compatible-" + version + ".gz",
			"mihomo-linux-amd64-v1-" + version + ".gz",
		}, nil
	case ArchARM64:
		return []string{
			"mihomo-linux-arm64-" + version + ".gz",
		}, nil
	default:
		return nil, fmt.Errorf("%w: architecture must be amd64 or arm64", ErrInvalidRequest)
	}
}

// IsSupportedAssetName reports whether name is one of the official compressed
// asset names the resolver accepts for arch and version. It is used by the
// storage cleanup path to distinguish this module's own release artifacts from
// unrelated files placed in the same directory.
func IsSupportedAssetName(arch, version, name string) bool {
	names, err := candidateAssetNames(arch, version)
	if err != nil {
		return false
	}
	for _, candidate := range names {
		if name == candidate {
			return true
		}
	}
	return false
}

// buildRelease selects the asset for req.Arch and validates its trusted
// metadata. The first matching candidate wins: when the preferred asset exists
// but its metadata is untrusted the resolver fails instead of silently falling
// back to a different asset.
func buildRelease(md releaseMetadata, req ResolveRequest) (Release, error) {
	names, err := candidateAssetNames(req.Arch, md.TagName)
	if err != nil {
		return Release{}, err
	}
	for _, name := range names {
		var matches []releaseAsset
		for _, asset := range md.Assets {
			if asset.Name == name {
				matches = append(matches, asset)
			}
		}
		if len(matches) == 0 {
			continue
		}
		if len(matches) > 1 {
			return Release{}, fmt.Errorf("%w: release contains duplicate asset entries", ErrInvalidMetadata)
		}
		asset := matches[0]
		digest, err := parseSHA256Digest(asset.Digest)
		if err != nil {
			return Release{}, err
		}
		if asset.Size <= 0 {
			return Release{}, fmt.Errorf("%w: asset size must be positive", ErrInvalidMetadata)
		}
		if err := validateAssetURL(asset.BrowserDownloadURL, md.TagName, asset.Name); err != nil {
			return Release{}, err
		}
		return Release{
			Version:     md.TagName,
			OS:          TargetOS,
			Arch:        req.Arch,
			AssetName:   asset.Name,
			SizeBytes:   asset.Size,
			SHA256:      digest,
			DownloadURL: asset.BrowserDownloadURL,
		}, nil
	}
	return Release{}, fmt.Errorf("%w: release has no asset for the requested architecture", ErrAssetNotFound)
}

// parseSHA256Digest validates a GitHub asset digest of the form
// "sha256:<64 hex characters>" and returns the lowercase hex string the API
// contract exposes. Hex digits may be uppercase upstream; the result is always
// lowercase and never keeps the "sha256:" prefix.
func parseSHA256Digest(raw string) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("%w: asset digest is missing", ErrInvalidMetadata)
	}
	const prefix = "sha256:"
	if !strings.HasPrefix(raw, prefix) {
		return "", fmt.Errorf("%w: asset digest is not a SHA-256 digest", ErrInvalidMetadata)
	}
	sum := raw[len(prefix):]
	if len(sum) != 64 {
		return "", fmt.Errorf("%w: asset SHA-256 digest must be 64 hex characters", ErrInvalidMetadata)
	}
	for i := 0; i < len(sum); i++ {
		c := sum[i]
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f', c >= 'A' && c <= 'F':
		default:
			return "", fmt.Errorf("%w: asset SHA-256 digest contains non-hex characters", ErrInvalidMetadata)
		}
	}
	return strings.ToLower(sum), nil
}

// validateAssetURL enforces the trusted download source: HTTPS on github.com
// with the exact path of the official release asset and no query or fragment.
// The URL is never returned to API clients.
func validateAssetURL(raw, version, assetName string) error {
	if raw == "" {
		return fmt.Errorf("%w: asset download URL is missing", ErrInvalidMetadata)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%w: asset download URL is malformed", ErrInvalidMetadata)
	}
	if u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("%w: asset download URL is not from the trusted release source", ErrInvalidMetadata)
	}
	if !strings.EqualFold(u.Host, "github.com") {
		return fmt.Errorf("%w: asset download URL is not from the trusted release source", ErrInvalidMetadata)
	}
	wantPath := "/" + OfficialRepository + "/releases/download/" + version + "/" + assetName
	if u.EscapedPath() != wantPath {
		return fmt.Errorf("%w: asset download URL does not match the official release asset", ErrInvalidMetadata)
	}
	return nil
}
