// Package core manages the Mihomo core binaries that TunFlow owns.
//
// The first implemented capability is release metadata resolution: the
// resolver queries the fixed, trusted official MetaCubeX/mihomo GitHub
// Releases source for a stable release, selects the release asset that
// matches the target architecture and returns trusted metadata (version,
// asset name, size and SHA-256 digest) for a later download stage.
//
// Downloading assets, verifying file contents, installing versions side by
// side, activating a version atomically and rolling back are not implemented
// yet; see docs/adr/0003-core-updates.md ("Core Manager") for the intended
// design.
package core
