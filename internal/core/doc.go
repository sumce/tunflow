// Package core manages the Mihomo core binaries that TunFlow owns.
//
// Implemented capabilities:
//   - Release metadata resolution: the resolver queries the fixed, trusted
//     official MetaCubeX/mihomo GitHub Releases source for a stable release,
//     selects the release asset that matches the target architecture and
//     returns trusted metadata (version, asset name, size and SHA-256 digest).
//   - Archive download and verification: the downloader streams a release
//     archive to a private staging file while enforcing the trusted size and
//     SHA-256, restricts redirects to the official release hosts, then streams
//     the archive through gzip verification (CRC and length) without retaining
//     decompressed data. The download manager runs at most one task at a time,
//     exposes progress/cancel/recovery and persists only state transitions.
//
// Downloaded archives are never executed. Running `mihomo -v`, installing
// versions side by side, activating a version atomically, rolling back and
// automatic update policies are not implemented yet; see
// docs/adr/0003-core-updates.md ("Core Manager") for the intended design.
package core
