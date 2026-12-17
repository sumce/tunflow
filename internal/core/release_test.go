package core

import (
	"errors"
	"strings"
	"testing"
)

func TestIsValidVersion(t *testing.T) {
	valid := []string{"v0.0.0", "v1.19.35", "v10.200.3000"}
	for _, version := range valid {
		if !IsValidVersion(version) {
			t.Errorf("IsValidVersion(%q) = false, want true", version)
		}
	}
	invalid := []string{
		"",
		"latest",
		"1.19.35",
		"v1",
		"v1.19",
		"v1.19.35.1",
		"V1.19.35",
		"v01.19.35",
		"v1.019.35",
		"v1.19.035",
		"v1.19.35-beta.1",
		"v1.19.35+build",
		"v1.19.35 ",
		" v1.19.35",
		"v-1.0.0",
		"v1..2",
		"v1.19.35/../v2.0.0",
		"v1.19.35\n",
	}
	for _, version := range invalid {
		if IsValidVersion(version) {
			t.Errorf("IsValidVersion(%q) = true, want false", version)
		}
	}
}

func TestIsSupportedArch(t *testing.T) {
	for _, arch := range []string{ArchAMD64, ArchARM64} {
		if !IsSupportedArch(arch) {
			t.Errorf("IsSupportedArch(%q) = false, want true", arch)
		}
	}
	for _, arch := range []string{"", "386", "AMD64", "arm", "armv7", "linux/amd64", "amd64 "} {
		if IsSupportedArch(arch) {
			t.Errorf("IsSupportedArch(%q) = true, want false", arch)
		}
	}
}

func TestResolveRequestValidate(t *testing.T) {
	valid := []ResolveRequest{
		{Arch: ArchAMD64},
		{Arch: ArchAMD64, Version: "v1.19.35"},
		{Arch: ArchARM64, Version: "v0.0.0"},
	}
	for _, req := range valid {
		if err := req.Validate(); err != nil {
			t.Errorf("Validate(%+v) = %v, want nil", req, err)
		}
	}
	invalid := []ResolveRequest{
		{},
		{Arch: "386"},
		{Arch: "ARM64"},
		{Arch: ArchAMD64, Version: "1.19.35"},
		{Arch: ArchARM64, Version: "v1.19.35-beta.1"},
	}
	for _, req := range invalid {
		if err := req.Validate(); !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("Validate(%+v) error = %v, want ErrInvalidRequest", req, err)
		}
	}
}

func TestCandidateAssetNames(t *testing.T) {
	amd64, err := candidateAssetNames(ArchAMD64, "v1.19.35")
	if err != nil {
		t.Fatalf("candidateAssetNames(amd64): %v", err)
	}
	wantAMD64 := []string{
		"mihomo-linux-amd64-compatible-v1.19.35.gz",
		"mihomo-linux-amd64-v1.19.35.gz",
	}
	if len(amd64) != len(wantAMD64) {
		t.Fatalf("amd64 candidates = %v, want %v", amd64, wantAMD64)
	}
	for i := range wantAMD64 {
		if amd64[i] != wantAMD64[i] {
			t.Errorf("amd64 candidate %d = %q, want %q", i, amd64[i], wantAMD64[i])
		}
	}

	arm64, err := candidateAssetNames(ArchARM64, "v1.19.35")
	if err != nil {
		t.Fatalf("candidateAssetNames(arm64): %v", err)
	}
	if len(arm64) != 1 || arm64[0] != "mihomo-linux-arm64-v1.19.35.gz" {
		t.Errorf("arm64 candidates = %v, want only mihomo-linux-arm64-v1.19.35.gz", arm64)
	}

	if _, err := candidateAssetNames("386", "v1.19.35"); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("candidateAssetNames(386) error = %v, want ErrInvalidRequest", err)
	}
}

func TestParseSHA256Digest(t *testing.T) {
	valid := []struct {
		raw  string
		want string
	}{
		{"sha256:" + strings.Repeat("a", 64), strings.Repeat("a", 64)},
		{"sha256:" + strings.Repeat("AB", 32), strings.Repeat("ab", 32)},
	}
	for _, tc := range valid {
		got, err := parseSHA256Digest(tc.raw)
		if err != nil {
			t.Errorf("parseSHA256Digest(%q) error = %v, want nil", tc.raw, err)
			continue
		}
		if got != tc.want {
			t.Errorf("parseSHA256Digest(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
	invalid := []string{
		"",
		strings.Repeat("a", 64),
		"sha512:" + strings.Repeat("a", 128),
		"sha256:" + strings.Repeat("a", 63),
		"sha256:" + strings.Repeat("a", 65),
		"sha256:" + strings.Repeat("z", 64),
		"SHA256:" + strings.Repeat("a", 64),
		"sha256:" + strings.Repeat("a", 64) + " ",
	}
	for _, raw := range invalid {
		if _, err := parseSHA256Digest(raw); !errors.Is(err, ErrInvalidMetadata) {
			t.Errorf("parseSHA256Digest(%q) error = %v, want ErrInvalidMetadata", raw, err)
		}
	}
}

func TestValidateAssetURL(t *testing.T) {
	const (
		version = "v1.19.35"
		asset   = "mihomo-linux-amd64-compatible-v1.19.35.gz"
		good    = OfficialDownloadBaseURL + "/" + version + "/" + asset
	)
	if err := validateAssetURL(good, version, asset); err != nil {
		t.Fatalf("validateAssetURL(%q) = %v, want nil", good, err)
	}
	invalid := []string{
		"",
		"http://github.com/MetaCubeX/mihomo/releases/download/" + version + "/" + asset,
		"https://github.com.evil.invalid/MetaCubeX/mihomo/releases/download/" + version + "/" + asset,
		"https://github.com/Other/mihomo/releases/download/" + version + "/" + asset,
		"https://github.com/MetaCubeX/mihomo/releases/download/" + version + "/other.gz",
		good + "?download=1",
		good + "#fragment",
		"https://user@github.com/MetaCubeX/mihomo/releases/download/" + version + "/" + asset,
		"https://github.com:443/MetaCubeX/mihomo/releases/download/" + version + "/" + asset,
		"https://github.com/MetaCubeX/mihomo/releases/download/" + version,
	}
	for _, raw := range invalid {
		if err := validateAssetURL(raw, version, asset); !errors.Is(err, ErrInvalidMetadata) {
			t.Errorf("validateAssetURL(%q) error = %v, want ErrInvalidMetadata", raw, err)
		}
	}
}

func TestBuildReleaseSelectsPreferredAsset(t *testing.T) {
	const version = "v1.19.35"
	compatName := "mihomo-linux-amd64-compatible-" + version + ".gz"
	plainName := "mihomo-linux-amd64-" + version + ".gz"
	md := releaseMetadata{TagName: version, Assets: []releaseAsset{
		{
			Name:               plainName,
			Size:               10,
			Digest:             "sha256:" + strings.Repeat("b", 64),
			BrowserDownloadURL: OfficialDownloadBaseURL + "/" + version + "/" + plainName,
		},
		{
			Name:               compatName,
			Size:               20,
			Digest:             "sha256:" + strings.Repeat("a", 64),
			BrowserDownloadURL: OfficialDownloadBaseURL + "/" + version + "/" + compatName,
		},
	}}
	got, err := buildRelease(md, ResolveRequest{Arch: ArchAMD64})
	if err != nil {
		t.Fatalf("buildRelease: %v", err)
	}
	if got.AssetName != compatName {
		t.Errorf("AssetName = %q, want preferred compatible asset %q", got.AssetName, compatName)
	}
	if got.SHA256 != strings.Repeat("a", 64) {
		t.Errorf("SHA256 = %q, want digest of the compatible asset", got.SHA256)
	}
	if got.OS != TargetOS || got.Arch != ArchAMD64 || got.Version != version {
		t.Errorf("Release = %+v, want linux/amd64/%s", got, version)
	}
}

func TestBuildReleaseRejectsUntrustedSelectedAsset(t *testing.T) {
	const version = "v1.19.35"
	compatName := "mihomo-linux-amd64-compatible-" + version + ".gz"
	plainName := "mihomo-linux-amd64-" + version + ".gz"
	// The preferred asset exists but its digest is missing. The resolver must
	// fail instead of silently falling back to the plain amd64 build.
	md := releaseMetadata{TagName: version, Assets: []releaseAsset{
		{
			Name:               compatName,
			Size:               20,
			Digest:             "",
			BrowserDownloadURL: OfficialDownloadBaseURL + "/" + version + "/" + compatName,
		},
		{
			Name:               plainName,
			Size:               10,
			Digest:             "sha256:" + strings.Repeat("b", 64),
			BrowserDownloadURL: OfficialDownloadBaseURL + "/" + version + "/" + plainName,
		},
	}}
	if _, err := buildRelease(md, ResolveRequest{Arch: ArchAMD64}); !errors.Is(err, ErrInvalidMetadata) {
		t.Fatalf("buildRelease error = %v, want ErrInvalidMetadata", err)
	}
}

func TestBuildReleaseRejectsDuplicateAssets(t *testing.T) {
	const version = "v1.19.35"
	name := "mihomo-linux-amd64-compatible-" + version + ".gz"
	asset := releaseAsset{
		Name:               name,
		Size:               10,
		Digest:             "sha256:" + strings.Repeat("a", 64),
		BrowserDownloadURL: OfficialDownloadBaseURL + "/" + version + "/" + name,
	}
	md := releaseMetadata{TagName: version, Assets: []releaseAsset{asset, asset}}
	if _, err := buildRelease(md, ResolveRequest{Arch: ArchAMD64}); !errors.Is(err, ErrInvalidMetadata) {
		t.Fatalf("buildRelease error = %v, want ErrInvalidMetadata", err)
	}
}
