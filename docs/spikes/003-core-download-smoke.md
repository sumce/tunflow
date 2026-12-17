# Spike 003：M1.1-B Core 下载、校验与工件恢复验证

- 日期：2026-12-17
- 分支：`feat/core-download-manager`
- 范围：M1.1-A 发布解析（已有）与 M1.1-B 压缩包下载/完整性校验/任务与工件持久化
- 相关：[ADR-0003](../adr/0003-core-updates.md)、[路线图](../roadmap.md)、[测试说明](../../tests/README.md)、[验收清单](../../tests/M1.1-B-acceptance.md)

> 本记录只证明 **Controller 对 Mihomo 发布元数据的解析、压缩包下载与完整性校验**，以及任务状态/取消/重启恢复和工件清单。
> **未**执行 `mihomo -v`、安装、激活、切换、回滚、Engine 启动、TUN、策略路由或防火墙操作；下载的文件从未被执行。
> 本轮 **未在 OpenWrt 目标设备上运行下载校验**，原因见 §5；不得据此宣称 OpenWrt 实测通过或性能优于 OpenClash。

## 1. 实现摘要

- 固定官方源：`https://api.github.com/repos/MetaCubeX/mihomo/releases`，稳定版元数据解析与资产校验沿用 M1.1-A 的 Resolver。
- 资产选择：linux/amd64 依次精确匹配 `mihomo-linux-amd64-compatible-v{...}.gz`、`mihomo-linux-amd64-v1-v{...}.gz`；linux/arm64 精确匹配 `mihomo-linux-arm64-v{...}.gz`；不匹配普通 amd64（GOAMD64=v3）、v2/v3 或 go120/go123 变体。
- 下载：HTTPS，仅允许官方发布主机/路径及白名单跳转（`github.com`、`objects.githubusercontent.com`、`release-assets.githubusercontent.com`、`github-releases.githubusercontent.com`、`objects-origin.githubusercontent.com`），限制跳数，逐跳清除认证头，不记录签名 query；流式写入私有暂存文件并同步计算 SHA-256，强制元数据 `sizeBytes`/`sha256`。
- 压缩包校验：流式 gzip 读到 EOF，校验 CRC/ISIZE，拒绝截断与尾随垃圾，限制解压后大小（默认 256 MiB），不保留解压数据。
- 任务与持久化：最多一个活动下载；状态 `resolving → downloading → verifying → succeeded | failed | canceled`；进度仅在内存更新，状态变化写入 SQLite；取消等待任务到达终态后才返回；终态写入在 manager 锁外按单次短超时重试，失败后进入 pending 并以后台封顶退避持续写回、关机前再尝试落盘；无法确认时不回退旧活动记录（取消接口返回 `500 internal_error`），短暂写失败解除后无需重启即可收敛；关闭/重启将非终态任务标为 `failed(interrupted)`；工件按版本/平台/架构隔离，暂存 + 原子提交，工件清单只返回仍有效的文件；SQLite 追加 v2 迁移，旧 v1 `settings` 数据保留。
- 数据目录互斥：Controller 在 SQLite 迁移、启动恢复/清理和任务改写之前取得跨进程数据目录独占锁（Unix `flock` / Windows `LockFileEx`），持有到任务停止与数据库关闭之后；重复启动不会再清理运行中实例的暂存文件或改写其活动任务。
- API：`GET /api/v1/core/releases/resolve`（已有）、`POST/GET /api/v1/core/downloads`、`GET /api/v1/core/downloads/{id}`、`POST /api/v1/core/downloads/{id}/cancel`、`GET /api/v1/core/artifacts`。写端点只接受本机回环且同源（或本机 Vite 开发源）的 JSON 请求，不发送通配 CORS 头。
- WebUI：`/cores` 在既有版本查询基础上提供下载按钮、任务进度、取消/重试、已下载并校验与工件清单；仅在存在活动任务时轮询。

## 2. 离线自动化验证

以下测试全部离线、使用 `httptest`/临时目录/临时 SQLite，不依赖真实 GitHub、OpenWrt 设备或固定端口：

- `internal/core`：发布解析（已有）+ 下载器/重定向/大小/摘要/gzip/解压上限/超时/取消/磁盘不足映射 + 任务管理器（并发、取消、关闭、重启恢复、错误码、进度仅内存）+ 31 个下载器测试与管理器测试。
- `internal/storage`：v1→v2 迁移保留旧数据、任务/工件 CRUD 与上限、空间检查与 `ErrDiskFull` 注入、暂存/原子提交/不覆盖有效工件、路径与符号链接防护、`Recover` 严格归属清理（仅真实生成格式暂存与严格布局/资产名/完整 gzip 的未登记孤儿）、并发访问、跨进程数据目录锁；Linux/Windows/ARM64 交叉编译通过。
- `internal/api`/`internal/server`：新端点状态码/字段/错误映射、严格 JSON（未知/重复字段、尾随、超大）、跨站/非本机 Host/非 JSON 写保护、405+Allow、SPA 不吞 API。
- `cmd/tunflow`：启动/关闭接线与既有基线回归。
- 前端：`cd web && npm test`（PR #3 审查整改后 41 项通过，其中新增取消终态校验与列表重新同步 9 项）、`npm run lint`（0 errors/warnings）、`npm run typecheck`、`npm run build` 通过。
- `tests/integration`：PR #3 审查整改后 10 个顶层测试（含真实 SQLite 写竞争下取消与真实 `Recover` 清理归属范围），离线通过；详细记录见 [PR #3 审查整改记录](../../tests/M1.1-B-PR3-review-fixes.md)。

完整命令、测试分层与覆盖矩阵见 [tests/README.md](../../tests/README.md) 与 [M1.1-B 验收清单](../../tests/M1.1-B-acceptance.md)。

## 3. 宿主 Windows 真实下载联调

### 3.1 环境

| 项目 | 值 |
| --- | --- |
| 主机 / 系统 | Windows 11 专业版，Version 10.0.26300，Build 26300 |
| CPU / 内存 | 12th Gen Intel Core i7-12700H（14C/20T），16 GiB 内存 |
| Go | go1.27.5 windows/amd64 |
| Node / npm | v26.14.0 / 11.21.3 |
| 浏览器 | Microsoft Edge 159.0.4402.55（`--headless=new --dump-dom` 渲染检查） |
| Controller | 本分支构建的 `bin/tunflow.exe`（`-tags embedweb`，含 `web/dist`）；`CGO_ENABLED=0` |
| 数据目录 | 隔离的临时目录（`.tmp/m1.1b-host`，不提交、不属于仓库 `data/`） |
| 网络 | 宿主可访问 GitHub Releases；下载未经过代理 |

### 3.2 真实下载与核对

通过 `GET /api/v1/core/releases/resolve?arch=amd64` 得到官方最新稳定版 `v1.19.35`，再调用
`POST /api/v1/core/downloads`（JSON 仅含 `arch` 与 `version`），轮询任务到终态：

| 项目 | 结果 |
| --- | --- |
| 解析结果 | `v1.19.35`，`assetName=mihomo-linux-amd64-compatible-v1.19.35.gz`，`sizeBytes=22782316`，`sha256=798912cbd19709af3851cfa774870c60750f6475d78dbf3379b56c68cd81ed6f` |
| 任务状态 | `downloading → verifying → succeeded`（`bytesDownloaded=bytesTotal=22782316`，`errorCode=null`） |
| 一次运行耗时（POST→终态） | 12.752 s |
| 工件文件字节数 | 22,782,316（与元数据一致） |
| 独立 `Get-FileHash -Algorithm SHA256` | `798912cbd19709af3851cfa774870c60750f6475d78dbf3379b56c68cd81ed6f`（一致） |
| 工件 API | 返回同一版本/平台/架构/字节数/SHA-256；不包含路径或下载 URL |
| 重复 POST 同一目标 | HTTP 200（`created=false`），复用同一 succeeded 任务；耗时 26 ms，无二次下载 |
| 未匹配/非法请求 | 非法版本 POST 返回 HTTP 400 `invalid_request`；未知任务 GET 返回 HTTP 404 `download_not_found` |

### 3.3 取消、重试、中断与重启恢复

| 场景 | 实际结果 |
| --- | --- |
| 取消（任务处于 `resolving` 时） | 立即返回 `canceled`（约 6 ms），`errorCode=null`；重复取消仍为 `canceled`；取消后工件清单未增加，暂存无残留 |
| 重试同一 arm64 目标 | 新任务 ID，最终 `succeeded`；耗时 9.650 s；工件为 `mihomo-linux-arm64-v1.19.35.gz`，`size=20698645`，`sha256=c905e5b269be631c0b0335ea23e26693d168f01ffc6bedcd818f6e7fa86fcf94`（与官方元数据一致）；amd64 工件保持有效，两架构共存 |
| 强制中断（`v1.19.34` amd64 下载中终止 Controller） | 终止时状态为 `downloading`，暂存有 1 个半成品文件；重启同一数据目录后任务为 `failed`、`errorCode=interrupted`，暂存文件被清理；中断任务不再复用 |
| 中断后重试 `v1.19.34` | 新任务 ID，最终 `succeeded`（耗时 24.595 s），工件清单为 3 个有效工件 |
| 正常重启（已完成后） | 重启后 `GET /api/v1/core/downloads` 仍有 succeeded 历史，`GET /api/v1/core/artifacts` 仍返回有效工件；暂存目录为空；重复 POST 仍复用成功结果 |

### 3.4 内存、磁盘与耗时测量

测量口径：Windows 进程 `WorkingSet64`/`PrivateMemorySize64` 采样（下载期间约每 100 ms 采样一次，取最大值）；暂存/工件目录按文件字节求和；耗时从 POST 发出到任务终态。单次运行，未做多次统计；Windows 工作集与 Linux RSS 口径不同，不可直接与 OpenWrt 数据混用。

| 指标 | 空闲（启动后） | 下载/校验峰值 | 成功/清理后 |
| --- | --- | --- | --- |
| Controller 工作集 | 13,885,440 B（13.24 MiB） | 27,226,112 B（25.96 MiB） | 27,037,696 B（25.78 MiB） |
| Controller 私有提交 | 51,101,696 B（48.73 MiB） | 59,846,656 B（57.07 MiB） | — |
| 暂存目录占用峰值 | — | 22,782,316 B | 0 |
| 最终工件目录 | — | — | 22,782,316 B |
| 数据目录根下文件（SQLite 等） | — | — | 36,896 B |

该数据说明在本机 Windows 上一次成功下载 22.78 MB 压缩包、同时计算摘要并做 gzip 校验时，进程工作集峰值约 26 MiB；未据此得出任何 OpenWrt 或性能对比结论。

### 3.5 内嵌页面与 Vite 代理实测

- 内嵌二进制以 `-listen 127.0.0.1:8080 -data-dir <临时目录>` 启动，`GET /` 返回内嵌 `index.html`；无头 Edge 渲染 `http://127.0.0.1:8080/cores` 的 DOM 同时出现“内核管理”、`v1.19.35` 与“已下载并校验”，说明页面能加载内嵌资源并通过同源 API 恢复工件状态。
- Vite 开发服务器（`npm.cmd run dev -- --host 127.0.0.1`，`/api` 代理到 127.0.0.1:8080）：`GET /api/v1/core/downloads` 经代理返回任务；带 `Origin: http://localhost:5173` 的 POST 成功复用（HTTP 200）；带 `Origin: https://evil.example` 返回 HTTP 403；`Content-Type: text/plain` 返回 HTTP 400。无头 Edge 渲染 `http://127.0.0.1:5173/cores` 也能显示版本与“已下载并校验”。直接访问 Controller 的响应不包含 `Access-Control-Allow-Origin`（Vite 开发服务器自身的开发源回显不属于 Controller 行为）。

## 4. 构建产物

- `web/dist` 由 `npm.cmd run build` 生成（不提交）。
- `go build -tags embedweb -o bin/tunflow.exe ./cmd/tunflow`（宿主 Windows）：20,141,568 字节。
- `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -tags embedweb -o bin/tunflow-linux-amd64 ./cmd/tunflow`：20,024,267 字节。
- `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -tags embedweb -o bin/tunflow-linux-arm64 ./cmd/tunflow`：18,920,944 字节。
- 上述产物均不提交；Linux 二进制本轮未在 OpenWrt 上运行（见 §5）。

## 5. 未验证项与原因

- **OpenWrt 设备运行本轮下载校验：未执行。** 可用测试机为 OpenWrt 25.12.6 x86_64（8 GiB 内存，`/tmp` 为 tmpfs 约 3.9 GiB），没有 Go 工具链；从测试机实测 GitHub Release 资产下载速度约 4.8 KB/s（`curl` 30 秒仅取得约 0.14 MB），从开发机向测试机传输约 19 MB 的内嵌二进制同样受链路带宽限制，无法在合理时间内完成本轮真实下载或二进制部署。**按该速度，22,782,316 字节的压缩包约需 79 分钟，超过下载器当前默认 15 分钟总时限；**后续需评估可配置的总时限与无进展超时并保留合理上限，本轮未扩大修复范围。该环境未做任何配置修改，临时目录已清理；不以离线或 Windows 宿主结果替代 OpenWrt 结论。
- **ARM64 真实运行：未执行**（仅交叉编译与 amd64 主机下载 arm64 压缩包验证，未在 ARM64 CPU 上运行 Controller 或内核）。
- **安装、激活、切换、回滚、`mihomo -v` 执行、自动更新策略、Engine/TUN/路由/防火墙：未实现、未验证**（属于后续阶段）。
- **竞态检测：** 本机 Windows 无 C 编译器（`CGO_ENABLED=0`、无 gcc），无法在本地运行 `go test -race`；CI 的 Go job 已加入 `CGO_ENABLED=1 go test -race ./internal/core ./internal/storage ./internal/api ./internal/server` 与 `CGO_ENABLED=1 go test -race -tags integration ./tests/integration/...` 步骤，结果以 PR #3 最新 Actions 为准。
- 未做与 OpenClash 的性能对比（本轮不测 TUN/代理吞吐，也不作对比结论）。
