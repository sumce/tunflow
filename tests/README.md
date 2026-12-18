# TunFlow 测试指南与集成测试计划

> 状态：0.1.0-alpha.2；M1.1-B（内核下载/校验/工件）已集成，离线自动化测试与宿主 Windows 真实下载联调通过（2026-12-17）；接口运行中切换的节点保护/独立回滚、接口诊断与重启、内核运行状态和节点延迟错误分类已补充自动化回归。OpenWrt 真实设备上的完整出网验收仍未完成，本地 `-race` 未执行（依赖 CI）。
> 更新日期：2026-12-18

本目录用于存放**跨包/端到端集成测试**与测试计划。开发基线阶段已经落地的自动化测试位于各 Go 包内（`*_test.go`），本文件说明现有覆盖范围、运行方式、测试约定，以及后续集成测试的规划。

## 1. 当前自动化测试（已落地）

所有测试都是离线、确定性、无外网依赖的单元/组件测试；只使用 `t.TempDir()` 和 `127.0.0.1` 临时端口，不访问 OpenWrt 测试机，不读取真实凭据，也不写入仓库内的 `data/`。

| 包 | 覆盖内容 |
| --- | --- |
| `internal/core` | 发布解析（最新/指定版本、amd64 compatible 优先与 v1 回退、arm64、可信元数据与资产 URL、重定向/超时/限流、Token 不泄漏）；HTTP 下载器（可信重定向与跳数、大小/SHA-256、gzip 校验与解压上限、超时/取消、ENOSPC 映射、符号链接防护）；下载管理器（状态机、进度仅内存、复用、409 busy、取消等待/幂等、关闭与重启恢复、错误码映射、列表上限） |
| `internal/api` | `GET /api/v1/health` 的精确字段集合、默认/自定义版本、UTC RFC3339 时间；`GET /api/v1/system/info` 的运行时字段与 WebUI 信息；未匹配 `/api/*` 的 JSON 404；错误方法的 JSON 405 与 `Allow` 头；`IsAPIPath` 边界；core downloads/artifacts 端点契约、严格 JSON（未知/重复字段、尾随、超大）、写保护（回环 Host/RemoteAddr、同源/本机 Vite 源、JSON Content-Type、无通配 CORS）、错误映射 |
| `internal/webui` | 嵌入资源与磁盘目录两种来源；`index.html` 直出与 SPA fallback；带扩展名的缺失资源返回 404 而不回退；`/api` 路径不被吞掉；无 WebUI 时的安装提示页；磁盘优先于嵌入资源；目录/文件校验；`/` 路径穿越防护；MIME 类型、Range、HEAD |
| `internal/server` | API + WebUI 组合路由；`/api` 不被 SPA fallback 吞掉（含编码斜杠、点段等无法被 chi 直接匹配的原始路径仍返回 JSON 404）；磁盘 WebUI 与无 WebUI 模式；请求日志（JSON、request id、状态码）；请求中间件；WebUI 配置错误向启动方传播；core 下载/取消通过 server 组合的流程 |
| `internal/storage` | 数据目录自动创建与 `tunflow.db` 生成；迁移执行、重复迁移幂等；`schema_migrations` 记录与 UTC 时间；`settings` 读写与跨重开持久化；拒绝更新版本的数据库；空路径/目录路径等非法输入；关闭后操作报错；v1→v2、v3→v5 等追加迁移与数据保留；`node_guards` 及删除保护触发器；core 任务/工件 CRUD 与历史上限、`MarkInterruptedTasks`；暂存/原子提交/不覆盖有效工件/孤儿清理/恢复（严格归属规则）；空间检查与 ENOSPC 注入；路径与符号链接防护；并发访问；工件保留上限（16）；跨进程数据目录锁 |
| `internal/interface` | 单接口生命周期、TUN/策略所有权与冲突、策略增量修复、节点/SOCKS5 出口、运行中切换的节点 guard、请求取消后的独立回滚、候选数据库写入失败恢复、回滚失败分类、重启、分层诊断、内核运行状态与节点延迟错误分类 |
| `internal/subscription` | HTTPS/本地 YAML 解析、仅顶层 `proxies`、失败保留旧节点、跨订阅去重与来源、手动节点、延迟结果、节点守卫下的删除/刷新保留 |
| `cmd/tunflow` | `-listen` / `-web-dir` / `-data-dir` 与环境变量默认值及命令行覆盖优先级；健康接口与默认版本号；磁盘 WebUI 与 SPA fallback；API 404；SQLite 落盘；JSON 结构化日志；取消 context 后的优雅关闭；非法参数与 `-h`；`envOrDefault` 行为；数据目录互斥与启动失败释放；真实下载过程中重复启动被拒绝且原下载成功/摘要正确；强制终止后新实例接管、恢复中断任务并重试成功；下载管理器启动恢复与关闭接线。测试同时兼容默认构建与 `-tags embedweb` 构建 |
| `web` | `npm.cmd test`（`web/tests`，62 项）：版本查询、下载/工件、接口/订阅/节点 API 客户端严格校验与错误分类、接口诊断/重启/运行时状态、下载任务轮询控制器 |
| `tests/integration` | 10 个顶层集成测试（含 47 个子测试）：真实 resolver + HTTPDownloader + CoreStore + DownloadManager + api/server 的完整下载链路、重启恢复、复用的忙/取消/失败重试、取消与提交边界竞态、真实 SQLite 写竞争下取消恢复、清理归属范围、v1 数据库升级、HTTP 写保护与契约；详见 [tests/integration/README.md](integration/README.md) |

验证命令（在仓库根目录执行，使用项目指定的 Go 工具链）：

```powershell
go test ./...
go vet ./...
go build ./cmd/tunflow
```

2026-12-17 第二轮实际执行结果（工作树基于 `00eeaab` + 未提交 M1.1-B 改动）：`gofmt -l cmd internal tests web` 无输出；`go test -count=1 ./...` 全部通过（`cmd/tunflow`、`internal/api`、`internal/core`、`internal/server`、`internal/storage`、`internal/webui`）；`go vet ./...`、`go vet -tags integration ./tests/integration/...` 无输出；`CGO_ENABLED=0 go build -o bin/tunflow-test.exe ./cmd/tunflow` 退出码 0，产物已删除；`go test -tags integration -count=1 ./tests/integration/...` 通过；`-race` 因本机无 C 编译器（`gcc` 不在 PATH）未执行。Web：`npm.cmd test` 32 项通过、`npm.cmd run lint` 0 errors/warnings、`npm.cmd run typecheck` 与 `npm.cmd run build` 通过。宿主 Windows 真实下载联调结果与 OpenWrt 未执行原因见 [M1.1-B 验收清单](M1.1-B-acceptance.md) 第 3 节与 [Spike 003](../docs/spikes/003-core-download-smoke.md)。

2026-12-17 第三轮（问题 1 修复后）复跑结果：`gofmt -l cmd internal tests web` 无输出；`go test -count=1 ./...` 通过；`go test -tags integration -count=1 ./tests/integration/...` 通过（8 顶层/47 子测试）；`go vet ./...` 无输出；`go test -count=1 -run TestDownloadManagerListSnapshotDoesNotSplitCompletion -v ./internal/core` 通过（0.10 s）。CI Go job 现配置 `go test -tags integration ./tests/integration/...`、`CGO_ENABLED=1 go test -race ./internal/core ./internal/storage ./internal/api ./internal/server` 与 `CGO_ENABLED=1 go test -race -tags integration ./tests/integration/...`；CI 已在本 PR 的 Actions 通过。本地仍无 C 编译器，未执行 `-race`，不能声称竞态检查已在本地通过。

补充验证（建议在提交前执行）：

```powershell
# CGO-free 构建（modernc.org/sqlite）
$env:CGO_ENABLED = "0"; go build -o bin/tunflow ./cmd/tunflow; Remove-Item Env:CGO_ENABLED

# 嵌入 WebUI 的单二进制构建（需要先构建 web/dist）
cd web; npm ci; npm run build; cd ..
go build -tags embedweb -o bin/tunflow ./cmd/tunflow
go test -tags embedweb ./...
```

> 注意：直接执行 `go build ./cmd/tunflow` 会在仓库根目录生成 `tunflow`/`tunflow.exe`。这些产物已被 `.gitignore` 忽略，但建议始终使用 `-o bin/...` 输出到专用构建目录，避免误提交。

## 2. 测试约定

- **离线**：默认 `go test ./...` 不得访问外网、代理节点、订阅 URL、OpenWrt 测试机或公共下载源。需要模拟下载时使用本机 `httptest` 服务。
- **隔离**：数据库与文件测试只用 `t.TempDir()`；HTTP 测试用 `httptest`，`cmd/tunflow` 的启动测试通过 `127.0.0.1:0` 绑定临时端口。
- **可注入**：时间（`api.Config.Now`）、版本、WebUI 资源（`fs.FS` / 磁盘目录）、监听器（`cmd/tunflow` 测试钩子）均可注入，避免依赖真实环境。
- **不写仓库运行数据**：默认 `-data-dir ./data` 仅用于真实运行；测试不得在仓库内创建或覆盖 `data/`。
- **凭据与隐私**：任何测试、fixture、日志、截图中都不得出现真实测试机地址、SSH/Web 密码、Token、订阅 URL、节点凭据或私钥。需要样例时使用明显的占位值（如 `example.invalid`、`REDACTED`）。
- **失败可诊断**：日志统一为 JSON 结构化输出；记录测试失败时只保留脱敏后的日志片段。
- **不伪造运行状态**：测试中的 WebUI/API 数据必须来自真实 handler 或显式 fixture，不把占位数据当作真实拓扑/订阅/流量结果断言。

## 3. 后续集成测试计划

集成测试按阶段推进；默认 CI（`.github/workflows/ci.yml`）只跑离线单元/组件测试与构建，涉及真实内核、TUN、防火墙的测试在专用 OpenWrt 环境手动或定时执行。

### 3.1 API 契约与功能测试（M1 起）

- 以 `api/` 下的 OpenAPI 契约为准，补充契约一致性测试：路径、方法、JSON 字段、错误模型、状态码。
- 覆盖虚拟接口 CRUD 与 start/stop/restart、订阅导入/刷新、节点/代理组校验与应用、Revision 查询与回滚、内核版本查询等新端点。
- 校验请求体大小限制、字段校验错误、未知字段策略、`Content-Type` 处理以及 404/405/409/422 等错误语义。
- 为后续 SSE/WebSocket 通道增加契约与断线重连测试（`httptest.Server` + 本地连接）。
- 入口：每个业务端点合入前；出口：OpenAPI 与实现无漂移，错误码与文档一致。

### 3.2 存储、迁移与持久化

- 为每个已发布 schema 版本准备迁移升级测试：旧库 → 当前版本，数据保留且版本记录正确。
- 验证迁移失败时的事务回滚、重复启动幂等、并发打开/写入（`busy_timeout`、WAL）行为。
- 校验数据目录权限（期望 `0700`）、数据库文件权限、异常退出后的恢复与 WAL 清理。
- 评估 SQLite 写入频率与闪存磨损；流量时序数据按架构约束不直接落盘。
- 入口：新增任意 migration 时；出口：升级/回滚/并发场景通过，且旧数据无损。

### 3.3 配置事务与回滚

- 使用 fake Engine / fake Network 适配器测试“校验 → 暂存 → 应用 → 健康探测 → 提交/回滚”的完整状态机。
- 注入故障：Engine 启动失败、健康探测超时、路由安装失败、TUN 设备被重建；断言回滚后保留上一 Revision。
- 断言 TUN 重建后策略路由会被重新安装并验证（不能假设路由仍然存在）。
- 入口：M1 纵向切片实现后；出口：故障注入下无半应用状态、可自动回滚。

### 3.4 嵌入 WebUI 与单二进制冒烟

- 在 CI 或本地先构建 `web/dist`，再以 `-tags embedweb` 构建；校验 `/`、`/assets/*`、SPA 深链、`/api/*` 不被吞掉，且 `/api/v1/system/info` 的 `webUIEmbedded=true`。
- 校验 `-web-dir` 覆盖嵌入资源、`-data-dir` 指向临时目录、默认版本号与 ldflags 版本注入（`-X main.version=...`）。
- 对真实子进程发送 SIGTERM/SIGINT，校验优雅关闭日志、退出码 0、SQLite 正常关闭。
- 入口：前端构建产物可用的每次发布前；出口：单二进制在干净环境无需 Node.js 即可提供 API 与 WebUI。

### 3.5 OpenWrt 测试机验证（手动 / 定时，不进入默认 CI）

目标环境：OpenWrt 25.12.6 x86_64 + Mihomo v1.19.35（已知验证基线）；后续覆盖 ARM64。

- TUN Listener 创建/销毁、设备命名、地址与 MTU；`auto-route: false` 下策略路由与 `ip rule` 优先级。
- nftables 规则与 firewall4（fw4）共存，`fwmark` 防回环；清理与幂等。
- 单实例多 TUN Listener 共存与热重载；重建 Listener 后策略路由恢复。
- 单实例 DNS 全局性限制的回归测试；Dedicated Engine 的独立 DNS 隔离。
- LAN 入口绑定（接口/设备/MAC）、IPv6、PPP/PPPoE、多 WAN 交互。
- 高并发/长时间运行、ARM64 内存与启动时间、procd respawn 行为。
- 所有测试机地址、登录信息只保存在测试者本地，不进入仓库、CI 变量说明或提交历史；失败日志需脱敏。
- 入口：M1/M2 网络相关实现合入后；出口：清单逐项通过并记录环境版本，不声称未测项目已可用。

### 3.6 内核自动下载与更新

- 用本机 `httptest` 服务模拟发布元数据与资产：渠道/版本选择、镜像回退、SHA-256 校验、签名校验、解压与可执行性检查。
- 验证版本化安装目录、原子激活、保留回滚版本、激活后健康检查失败自动回滚、审计事件记录。
- 注入中断下载、损坏归档、权限不足、磁盘空间不足等失败场景；测试不得访问真实公网发布源。
- 入口：M1 内核管理实现后；出口：更新与回滚在本地模拟源下可重复通过。

### 3.7 安全与加固

- 默认仅监听回环地址；非回环绑定需显式配置并给出告警。
- 路径穿越（静态资源、WebUI 目录、内核安装路径）、请求大小限制、危险方法拒绝。
- 反向代理认证态、CSRF、CORS、WebSocket 来源校验；API/日志密钥脱敏（订阅 URL、节点凭据、Token）。
- 禁止 shell 拼接执行外部命令的代码审查与静态检查。
- 入口：M1 起持续；出口：发布前复核清单无高危项。

## 4. M1.1-B 测试计划与已落地状态（内核下载/工件）

本节覆盖 M1.1-B「发布解析 → 下载 → 校验 → 工件落盘/查询」切片，对应 `internal/core` 契约、`internal/storage` 任务与工件存储、`internal/api` 下载/工件端点和 `internal/server` 写保护中间件。逐项验收矩阵、真实环境联调与性能测量口径见 [M1.1-B 独立验收清单](M1.1-B-acceptance.md)；集成后的代码复查路径、问题与命令见 [M1.1-B 独立复查清单](M1.1-B-review-checklist.md)；跨包集成测试文件与结果见 [tests/integration/README.md](integration/README.md)。

> 状态口径：本节记录测试是否存在、是否已运行的事实。2026-12-17 第二轮已集成并执行默认离线测试、集成测试、静态检查、构建与前端检查；真实网络与真实设备验证只记录在验收清单的手动部分。OpenWrt 未执行，竞态检测本地未执行。验收清单中的逐项状态与证据以该文件为准。

### 4.1 离线测试约定（M1.1-B 追加）

- 发布元数据与发布资产用本机 `httptest.Server` 模拟：GitHub Releases API JSON 与 gzip 资产在测试内生成；默认测试中不得访问 `api.github.com`、`github.com`、真实镜像或任何公开下载源。
- 下载器/管理器的并发、取消、失败与磁盘不足场景通过注入的 `Downloader`、`CoreStore`、HTTP `Client`/`Transport`、超时与时钟复现，不依赖真实网络、真实写满磁盘或真实 Mihomo 二进制。
- 存储测试只使用 `t.TempDir()`，验证迁移、恢复与文件生命周期；不得写入仓库内 `data/`。
- 真实 GitHub 重定向主机、真实 OpenWrt 行为等外部事实不得写成离线测试断言，只在验收清单第 3 节手动记录。
- 跨包集成测试放在 `tests/integration/` 并使用 `//go:build integration` 构建标签，默认 `go test ./...` 不编译、不执行。

### 4.2 测试分层

| 层 | 位置 | 关注点 | 当前状态 |
| --- | --- | --- | --- |
| core（发布解析器） | `internal/core/release_test.go`、`internal/core/resolver_test.go` | 最新/指定版本解析、amd64 compatible 优先与 v1 回退、arm64、可信元数据与资产 URL 校验、重定向/超时/限流、Token 不泄漏 | 已存在，`go test ./...` 通过 |
| core（下载器/管理器） | `internal/core/downloader.go`、`manager.go` 及 `downloader_test.go`（31 项）、`manager_test.go`（22 项，含 `List` 快照、取消/失败/成功终态写失败恢复、后台持续重试与关机落盘） | 状态机 resolving/downloading/verifying、进度与 `bytesTotal=null`、复用、409 busy、取消等待与幂等、请求结束不取消、重启 `interrupted`、错误码映射、gzip/大小/摘要/磁盘不足、路径安全、`List` 快照一致性、终态持久化错误路径 | 已集成，`go test ./...` 通过；问题 1 与 PR #3 P1-2 已修复并回归；`-race` 本地未执行（无 C 编译器），CI 已配置 |
| storage | `internal/storage/core_store.go`、`core_tasks.go`、`core_artifacts.go`、`datadir_lock*.go` 及 `core_*_test.go`、`storage_test.go` | v1 数据保留、任务/工件 CRUD 与上限、`MarkInterruptedTasks`、`Recover` 严格归属清理、暂存/原子提交/孤儿清理、路径与符号链接校验、权限、空间检查、跨进程数据目录锁 | 已集成，`go test ./...` 通过；PR #3 P1-1/P1-3 已修复并回归；`-race` 本地未执行，CI 已配置 |
| api/server | `internal/api/downloads.go`、`downloads_test.go`、`internal/server/downloads_test.go` 等 | 下载/工件 HTTP 契约、状态码与 `Location`、400/403/404/409/500、取消响应必须为终态、Origin/Content-Type/Host/Vite 源写保护、严格 JSON、请求结束不取消、响应不含 URL/Token/路径 | 已集成，`go test ./...` 通过 |
| integration | `tests/integration`（`//go:build integration`） | manager + storage + downloader + API 与本地 `httptest` 源的完整下载、重启恢复、迁移保留、复用/忙/取消/竞态、v1 升级、HTTP 写保护、真实 SQLite 写竞争、清理归属范围 | 已补充 9 个 Go 文件、10 个顶层测试（含 47 个子测试），`go test -tags integration ./tests/integration/...` 通过；默认 `go test ./...` 不编译/执行；CI 已配置普通集成测试与 `-race -tags integration`（本地 `-race` 未执行） |

> 集成后说明（2026-12-17）：共享工作区仍处于未提交状态（`git log -1` 为 `00eeaab`，M1.1-B 改动未提交）。D 第二轮已按实际文件复核并执行；逐项通过/证据见验收清单，发现的问题与未执行项见复查清单“问题”与验收清单 §7。

### 4.3 运行命令

```powershell
# 默认离线全量（含上表各包）
go test ./...

# 分包定向
go test ./internal/core/... ./internal/storage/... ./internal/api/... ./internal/server/...
go test ./cmd/tunflow/...

# 静态检查
go vet ./...
gofmt -l cmd internal tests web

# 竞态检测需要可用的 CGO 工具链（Windows 无 gcc 时在 Linux/CI 或 WSL 执行）
go test -race ./internal/core/... ./internal/storage/... ./internal/api/... ./internal/server/...
go test -race -tags integration ./tests/integration/...

# 集成测试只在显式加标签时编译/执行；默认套件不编译它们
go test -tags integration ./tests/integration/...

# 集成测试静态检查
go vet -tags integration ./tests/integration/...
```

CI Go job 现执行 `go test ./...`、`go test -tags integration ./tests/integration/...`，以及 `CGO_ENABLED=1 go test -race ./internal/core ./internal/storage ./internal/api ./internal/server` 与 `CGO_ENABLED=1 go test -race -tags integration ./tests/integration/...`（CI 已在本 PR 的 Actions 通过）；M1.1-B 的测试不得破坏默认离线约定。

### 4.4 集成后勾选（2026-12-17 第三轮更新）

- [x] 默认离线测试通过，且不访问外网、真实 GitHub 或真实内核（`go test -count=1 ./...` 通过；测试使用 `httptest`/临时目录）
- [x] core 下载器/管理器测试通过（状态机、复用、busy、取消、错误码）——`go test ./...` 通过；取消提交边界竞态由集成测试覆盖
- [x] `List` 瞬时快照问题已修复并回归——`internal/core/manager.go` 持锁读取存储；`TestDownloadManagerListSnapshotDoesNotSplitCompletion` 第三轮专项通过
- [x] storage 迁移/恢复/暂存/路径安全测试通过——`go test ./...` 通过；v1→当前迁移另由集成测试覆盖
- [x] api/server 契约与写保护测试通过——`go test ./...` 通过
- [x] `tests/integration` 跨包测试由 D 补充并通过（显式 `-tags integration`）——10 个顶层测试/47 个子测试通过
- [x] PR #3 审查三项 P1 修复并有回归：数据目录跨进程互斥（storage/cmd）、取消终态写入失败与真实 SQLite 写竞争（core/api/integration）、清理文件归属范围（storage/integration）；前端取消终态校验与重新同步（41 项测试）；逐项证据见 [PR #3 审查整改记录](M1.1-B-PR3-review-fixes.md)
- [ ] 真实环境联调按 [M1.1-B 验收清单](M1.1-B-acceptance.md) 第 3 节记录；网络受限项明确标为未验证——宿主 Windows 真实下载联调已通过（D 复跑核心步骤 + Spike 003）；**OpenWrt 未执行**（原因见验收清单 §3.4），此项保持未勾选
- [x] 性能数据只在真实环境按口径记录并注明环境，不写成结论性承诺——宿主 Windows 单次记录见 Spike 003 §3.4 与验收清单 §4；OpenWrt/ARM64 未记录

剩余未勾选项仅为 OpenWrt 真实设备联调；不得以宿主 Windows 结果替代。问题 1 已修复；本地仅 `-race` 未执行（CI 已配置并已在本 PR 的 Actions 通过）。

## 5. 后续目录规划

- `tests/integration/`：带 `//go:build integration` 构建标签的跨包集成测试（默认 `go test ./...` 不执行，需显式 `-tags integration`）。
- `tests/testdata/`：脱敏后的配置/订阅/内核元数据 fixture。
- `tests/openwrt/`：测试机验证清单与可复制的检查脚本（不包含主机地址与凭据）。
- `tests/integration/` 已落地离线集成测试（见 [tests/integration/README.md](integration/README.md)）；`tests/testdata/` 与 `tests/openwrt/` 尚未启用。新增时保持本文件的约定与隐私要求。

## 6. 当前未验证项（如实记录）

- 真实 OpenWrt 测试机上的 TUN、策略路由、nftables/fw4 共存与热重载：属后续里程碑，本基线未执行。
- `-tags embedweb` 构建依赖 `web/dist`（该目录不入库）。已在本地用真实 `web/dist` 验证 `go build -tags embedweb`、`-tags embedweb` 下的 `go test`/`go vet`、嵌入二进制的 `/`、`/assets/*`、SPA 深链、API 404 与 `-web-dir` 覆盖，并用隔离副本验证了不同嵌入资源内容下的行为；CI 需先构建前端 artifact 才能重复该构建。未在 OpenWrt 目标设备上验证嵌入二进制。
- 单实例多进程同时迁移同一 SQLite 文件不做支持承诺（架构假设由 procd 管理单实例）；并发迁移的幂等逻辑已实现，但未做多进程压力测试。
- SSE/WebSocket、认证、业务端点与真实内核更新均尚未实现，暂无可执行的集成测试。
- M1.1-B（下载/校验/工件）离线测试已在 2026-12-17 第二/三/四轮通过；问题 1（`List` 瞬时快照）与 PR #3 的 P1-1/P1-2/P1-3 已修复并有回归测试；宿主 Windows 真实下载联调通过（D 复跑核心步骤与 [Spike 003](../docs/spikes/003-core-download-smoke.md)）。**OpenWrt 真实设备未执行**（无 Go 工具链、下载带宽受限，按约 4.8 KB/s 估算 22.78 MB 需约 79 分钟，超过默认 15 分钟下载时限，详见 Spike 003 §5），ARM64 真实运行未执行；本地 `-race` 因无 C 编译器未执行；CI 已配置 integration 与 `-race`（core/storage/api/server 与 integration）步骤，结果以 PR #3 最新 Actions 为准；真实磁盘写满未执行（仅注入测试）；`ListArtifacts` 每次重算 SHA-256 的低风险性能观察见验收清单 §7.2 与审查整改记录 §5。
