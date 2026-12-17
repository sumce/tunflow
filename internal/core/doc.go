// Package core will manage the Mihomo core binaries that TunFlow owns:
// checking release channels, downloading and verifying assets, installing
// versions side by side, activating a version atomically and rolling back.
//
// It is a planning placeholder for the v0.1 development baseline. No core
// download, verification or update logic is implemented yet; see
// docs/architecture.md ("Core Manager") for the intended design.
package core
