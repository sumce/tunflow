# Changelog

## [0.0.1](https://github.com/sumce/tunflow/releases/tag/v0.0.1) — 2026-12-19

First public preview for OpenWrt 25.12.6 on `x86_64` and `aarch64_generic`. The Controller and embedded WebUI report `0.0.1`. OpenWrt tracks the package revision separately as `r1`.

- Configure multiple TUN interfaces, ordered rules, proxy groups and multi-hop chains on the canvas. Each interface card now groups its rule outputs and default target. Chain cards show individual hops and insertion points.
- Manage subscriptions, test individual nodes and inspect interface traffic on the dashboard. Mihomo is downloaded and verified separately by TunFlow.
- **Version reset.** APK considers `0.0.1-r1` older than the internal `0.1.0_alpha2-r13` builds. Keep existing test installations in place or review the [backup and rollback instructions](docs/operations.md#安装包升级与回退) before switching. This release does not change the database schema.
- See the [installation guide](openwrt/README.md) and [known limits](docs/operations.md#短连接超时). The earlier development milestones and validation records below retain their original version numbers.

## 0.1.0-alpha.2-r13 — 2026-12-18

### Added

- Real-time network dashboard backed by TUN sampling and live Mihomo connection snapshots: upload/download rates, today and lifetime byte totals, active interfaces, connection count, node health counts, dual-series traffic chart for 1m/5m/1h/24h with interface filtering and hover/keyboard detail, interface cards with lifecycle actions, system CPU/memory/uptime, Mihomo and netifd status, and actionable error events.
- New read APIs: `GET /api/v1/dashboard` and `GET /api/v1/system/status`. Missing observations are returned as `null`/unavailable and partial traffic coverage is explicit.
- Asynchronous real node quality tasks (`internal/quality`): serialized delay and HTTPS download speed probes via isolated temporary Mihomo instances, progress, cancellation, idempotent starts, stable redacted error codes, and bounded persistent history (latest 200 terminal tasks).
- Node page controls for single/multi/all selection, delay or download tests with confirmation and estimated traffic (max 4 MiB per node, 15 s), progress, cancel, latest health/latency/speed, recent test time, per-node history, and sorting by latency/speed/name.
- Unified build metadata: full `0.1.0-alpha.2-r13` version, package revision, WebUI/Controller versions, Git commit, build time and architecture, shown in Settings; OpenWrt/Mihomo/netifd details come from live status.
- Explicit canvas Auto layout that arranges all rendered objects deterministically, enters undo history and never overwrites saved manual positions without a click.
- A proxy group is **one canvas component**, not an expandable container. Its members are edited only in the Inspector member list / TargetPicker (and remain regular library nodes for direct rule, default, or chain references). The canvas never draws group-member cards or dashed membership wires, and there is no collapsed/expanded state. Auto layout, fit-to-view, and hit-testing operate on the actual visible components.
- HTTPS proxy option in manual node form mapped to Mihomo `http` with forced `tls: true`.

### Changed

- Overview page replaced static module cards with the data-driven dashboard; first-run guidance remains as a fallback only when no virtual interface exists.
- Node creation form is behind a clear “Add manual node” action; filter bar gains sorting and selection controls. Existing create/delete/delay behavior preserved.
- The controller exposes monitor/quality services through existing main wiring and shuts background tasks down before closing SQLite.

### Fixed

- Windows development hosts no longer fail `InitAccess` solely because NTFS does not expose POSIX group/other mode bits; Unix builds retain the strict `0600` check.
- Empty Mihomo connection snapshots (`connections: null`) are now correctly represented as zero open connections by the dashboard instead of "unavailable".
- The dashboard's selected-group label uses the intended separator instead of a corrupted character, and the settings page no longer shows a duplicated `v` in the Mihomo version.
- HTTP method allowlist now covers dashboard, metrics, operations, core activate, node exit/speedtest and node-test routes.
- Previous overview module status no longer labels implemented diagnostics as planned.

### Verification and limits

See [docs/spikes/011-r13-dashboard-quality.md](docs/spikes/011-r13-dashboard-quality.md). Real speed tests remain explicit and bounded; they are not bandwidth aggregation and do not measure complete chain throughput. Manual-node edit, share-link import and general tag management remain future work.
