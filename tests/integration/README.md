# M1.1-B 跨包集成测试（tests/integration）

> 状态：第二轮已补充并执行，PR #3 审查整改后新增真实 SQLite 写竞争与清理归属范围测试，**离线集成测试全部通过**（2026-12-17；`go test -tags integration -count=1 ./tests/integration/...`）。
> 更新日期：2026-12-17
> 负责人：D 测试负责人
> 关联：[测试指南](../README.md)、[M1.1-B 验收清单](../M1.1-B-acceptance.md)、[独立复查清单](../M1.1-B-review-checklist.md)、[Spike 003](../../docs/spikes/003-core-download-smoke.md)

本目录存放跨包的 M1.1-B 集成测试：真实组合 `internal/core` 的发布解析器、HTTP 下载器与下载管理器、`internal/storage` 的 SQLite 与文件存储、`internal/api` / `internal/server` 的 HTTP 层。所有测试离线运行：上游 GitHub Releases API 与压缩包由本机 `httptest`/自定义 `RoundTripper` 提供，数据目录使用 `t.TempDir()`。测试不访问真实 GitHub、真实 Mihomo 二进制、OpenWrt 或固定端口。

## 1. 文件与覆盖（2026-12-17 实际落地）

所有 Go 文件第一行为 `//go:build integration`，默认 `go test ./...` 不编译、不执行（本轮已实跑确认）。不依赖未导出的生产测试钩子；下载器只通过导出的 `DownloaderOptions.HTTPClient` 注入本地 `Transport`，其中官方 `github.com` URL 与可信 `release-assets.githubusercontent.com` 跳转均由生产重定向策略校验。

| 文件 | 顶层测试 | 覆盖 |
| --- | --- | --- |
| `m11b_helpers_test.go` | （无） | 合成 gzip/元数据 fixture、Release metadata `httptest`、可阻塞 gate、离线下载 Transport（302 到可信 CDN 或直接 200）、真实 stack（storage + manager + server）搭建、HTTP/任务辅助、artifact 文件查找 |
| `m11b_core_test.go` | `TestFullDownloadFlowWithRealResolverDownloaderStorageAndAPI`、`TestReuseBusyCancelAndRetry` | 真实 resolver + 真实 HTTPDownloader + 真实 CoreStore + 真实 DownloadManager + 真实 api/server：202/`Location`、resolving/downloading/verifying 三阶段、`bytesTotal=null`、`succeeded`、工件文件字节与 SHA-256、artifact API 字段、无路径/URL/签名泄漏；复用（200）、同版本不同架构 409 busy、取消等待终态、取消幂等、成功任务取消保持 succeeded、失败后重试 |
| `m11b_control_test.go` | （无） | 固定 resolver 与可控脚本 Downloader（阻塞/成功/失败）；取消等待“取消完成后才显示已取消”的同步点 |
| `m11b_restart_test.go` | `TestRestartRecoveryKeepsValidArtifactAndRetriesInterruptedTask` | 同一数据目录重启：有效工件保留、损坏/缺失文件工件被剔除、活动任务变 `failed(interrupted)`、终态任务不变、孤儿/暂存清理、重试生成新任务并成功、有效工件复用且无新下载 |
| `m11b_upgrade_test.go` | `TestCoreDatabaseV1UpgradeKeepsSettings` | 直接构造 v1 数据库（`schema_migrations` v1 + settings 行），升级后 v1 设置值与时间戳保留、新表可用、重复打开幂等 |
| `m11b_http_test.go` | `TestCoreDownloadHTTPGuards`、`TestCoreDownloadHTTPBodyValidation`、`TestCoreDownloadHTTPMethodsNotFoundAndEmptyLists` | 真实组合 handler 的写保护（回环 Host/RemoteAddr、同源/本机 Vite 源、跨站/null Origin、Sec-Fetch-Site、非 JSON Content-Type、无通配 CORS）、严格 JSON（未知/重复/尾随/超大/类型/路径穿越）、405+Allow、404 `download_not_found`、空列表形状、取消端点写保护 |
| `m11b_race_test.go` | `TestCancelAtCommitBoundary` | 通过包装真实 CoreStore 的 `CommitArtifact` 注入取消：提交前取消→`canceled` 且无工件；提交完成后取消→保持 `succeeded` 且工件有效 |
| `m11b_terminal_persist_test.go` | `TestCancelWithRealSQLiteWriteContention` | 第二个 SQLite 连接执行 `BEGIN IMMEDIATE` 持写锁期间经 HTTP 取消：取消接口不得以 200 返回旧活动记录（预期 500 `internal_error`）；锁未释放时详情/列表一致显示 canceled；释放锁后重复取消恢复为 200 canceled、SQLite 记录一致，再次取消幂等 |
| `m11b_cleanup_scope_test.go` | `TestRecoverLeavesUnownedFilesAlone` | 真实 `CoreStore.Recover` 连续两次：只清理本模块生成格式暂存文件与符合严格布局/资产名/完整 gzip 的未登记孤儿；`notes.txt`、备份、`hashes.json`、`unrelated.zip`、非 gzip 资产名文件逐字节保留 |

测试函数共 10 个顶层 `Test`，另有 47 个子测试（`TestCoreDownloadHTTPGuards` 21 + `TestCoreDownloadHTTPBodyValidation` 20 + `TestCoreDownloadHTTPMethodsNotFoundAndEmptyLists` 4 + `TestCancelAtCommitBoundary` 2）。

## 2. 运行命令与结果

```powershell
# 默认离线套件：不编译/不执行本目录（2026-12-17 实测通过，输出中不出现 tests/integration）
go test ./...

# 集成测试（离线；2026-12-17 实测通过）
go test -tags integration -count=1 ./tests/integration/...

# 集成测试编译检查
go vet -tags integration ./tests/integration/...

# 竞态检测（需要可用的 CGO 工具链；本轮宿主 Windows 无 gcc，未执行）
go test -race -tags integration ./tests/integration/...
```

本轮实际结果：`go test -tags integration -count=1 ./tests/integration/...` 输出 `ok github.com/sumce/tunflow/tests/integration`（约 3 s）；`go vet -tags integration ./tests/integration/...` 无输出。`-race` 因本机无 C 编译器未执行，不能声称本地竞态检查通过；CI Go job 已配置 `go test -tags integration ./tests/integration/...` 与 `CGO_ENABLED=1 go test -race -tags integration ./tests/integration/...`，结果以 PR #3 最新 Actions 为准。

## 3. 约定与限制

- **构建标签**：所有 Go 测试文件第一行为 `//go:build integration`。本轮 Go 1.27.5 下 `go test ./...` 会自动忽略只有被排除 Go 文件的目录，无需 `doc.go`；若未来工具链报 `build constraints exclude all Go files`，可在此目录添加不带 tag 的 `doc.go`（仅 `package integration` 声明）让默认构建识别包。
- **离线与确定性**：只使用本机 `httptest.Server`、`t.TempDir()`、`127.0.0.1:0` 临时端口；不访问外网、真实 GitHub、镜像、测试机或真实 Mihomo 二进制；异步等待使用带超时的轮询/通道，不依赖固定 `time.Sleep` 结果（少数“断言尚未返回”的负向检查使用短等待以证明取消在等待工作停止，逻辑上由通道控制保证）。
- **真实依赖**：除上游 HTTP 边界与可控 Downloader（仅控制流测试使用）外，使用生产实现（真实 resolver、HTTPDownloader、CoreStore、DownloadManager、api/server handler）；不以 stub 冒充被测逻辑。
- **隔离**：所有数据写入 `t.TempDir()`，不写入仓库内 `data/`；测试结束时先关闭 HTTP server，再 Shutdown manager、关闭 store。
- **凭据与隐私**：只使用明显的哨兵占位值；测试断言签名 URL、下载 URL、数据目录路径不出现在 API 响应与控制器日志中。
- **未覆盖/限制**：本目录不测试真实 GitHub 网络、浏览器交互、TUN/Engine/OpenWrt；真实主机联调与 OpenWrt 未执行项见验收清单第 3 节与 Spike 003。本地 Windows 未做 `-race` 运行（由 CI Linux 执行）；真实磁盘写满仍未执行（使用空间探测失败注入与代码审查）。
