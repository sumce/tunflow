# TunFlow 开发指南

> 状态：0.1.0-alpha.2
> 更新日期：2026-12-18
> 相关文档：[README](../README.md)、[架构设计](architecture.md)、[路线图](roadmap.md)、[快速开始](getting-started.md)、[接口切换事务 ADR](adr/0004-interface-switch-transactions.md)、[贡献指南](../CONTRIBUTING.md)、[OpenAPI 契约](../api/openapi.yaml)

本文档说明如何在本地开发、构建和测试 TunFlow，以及连接 OpenWrt 测试环境调试时必须遵守的安全注意事项。当前 alpha.2 已包含单接口 TUN/SOCKS5/节点运行时、订阅/节点管理、接口切换保护/诊断、首次使用引导和真实 WebUI 页面；多接口、代理组与完整内核更新策略仍在后续里程碑中，请以实际代码和 CI 为准并同步更新本文档。

接手画布任务先读[画布编排](canvas.md)、[界面设计规范](../DESIGN.md)和 [ADR-0005](adr/0005-canvas-and-openwrt.md)。后文涉及静态示意图和单来源的说明仅适用于 alpha.2 基线。

## 1. 环境要求

| 工具 | 版本 | 用途 |
| --- | --- | --- |
| Go | 1.27+（`go.mod` 当前为 `go 1.27.5`） | 后端、测试与单二进制构建 |
| Node.js | 24+ | 仅开发与构建 WebUI；CI 使用 Node 24 |
| npm | 随 Node.js 提供（当前开发机为 npm 11） | 前端依赖、lint 与构建 |
| Git | 任意较新版本 | 版本管理 |
| OpenWrt 测试环境 | 25.12.x x86_64（可选，设备验收需要） | TUN/路由/内核/订阅与节点能力的实验室验收 |

说明：

- **路由器运行时不安装 Node.js、Docker 或外部数据库**。Node.js 仅在开发机构建 WebUI 时使用；WebUI 构建产物由 Go `embed` 编入二进制。
- **无需预先安装 Mihomo**：内核由 TunFlow 自行下载、校验，并从已验证归档提取运行，不依赖 OpenWrt 软件源的 `mihomo` 包；自动更新/版本切换/回滚仍未实现。
- 当前无 CGO 依赖：SQLite 使用 `modernc.org/sqlite`，可用 `CGO_ENABLED=0` 构建。不要引入需要 CGO 的依赖，除非先在 issue/ADR 中评估 OpenWrt 交叉编译影响。
- Windows 开发提示：
  - 若 PowerShell 因执行策略禁止运行 `.ps1` 脚本，请使用 `npm.cmd` 代替 `npm`（例如 `npm.cmd run lint`）。
  - PowerShell 中 `curl` 默认是 `Invoke-WebRequest` 的别名，验证 JSON 接口建议使用 `curl.exe` 或 `Invoke-RestMethod`。
  - 命令示例默认使用 POSIX shell 写法；PowerShell 下设置环境变量的方式见[参数与环境变量](#4-参数与环境变量)。

## 2. 获取代码与依赖

```sh
git clone https://github.com/sumce/tunflow.git tunflow
cd tunflow

# 如任务依赖尚未合并的功能，先切换到对应基线分支。
# Go 依赖（首次运行或 go.mod 变化后）
go mod download

# WebUI 依赖（首次开发或 package-lock.json 变化后）
cd web
npm install        # CI 使用 npm ci，按锁文件可复现安装
cd ..
```

仓库不提交 `web/node_modules/`、`web/dist/`、`bin/`、`data/` 等本地产物，详见 [.gitignore](../.gitignore)。

## 3. 本地启动

开发时后端与前端分别运行：

### 3.1 启动 Controller（终端 A）

```sh
go run ./cmd/tunflow
```

默认行为：

- 监听 `127.0.0.1:8080`（仅回环地址）。
- 数据目录为 `./data`，启动时自动创建 SQLite 数据库 `./data/tunflow.db` 并执行迁移。
- 以标准库 `log/slog` 输出 JSON 结构化日志（写到 stderr），包含启动参数、监听地址、WebUI 来源与请求日志；收到中断/终止信号时优雅关闭（默认最多等待 10 秒排空请求）。

验证健康检查（另开终端）：

```sh
curl http://127.0.0.1:8080/api/v1/health
```

```json
{"status":"ok","name":"tunflow","version":"0.1.0-dev","time":"2026-12-17T12:00:00Z"}
```

`time` 为 UTC 的 RFC3339 时间。`GET /api/v1/system/info` 返回 `name`、`version`、`goVersion`、`os`、`arch`、`webUIEmbedded`（WebUI 是否编入二进制）与 `webUISource`（`disk` / `embedded` / `none`，当前 WebUI 的来源）；未知的 `/api/*` 路径返回 JSON 404，已知端点使用不支持的方法返回 JSON 405。完整字段定义见 [api/openapi.yaml](../api/openapi.yaml)。

> 当前 Controller **没有认证与授权**，默认只绑定回环地址。不要通过 `-listen 0.0.0.0:8080` 或防火墙端口转发把它暴露到 LAN/WAN。需要从其他机器访问时，请使用 SSH 本地端口转发（见[第 9 节](#9-openwrt-测试环境调试安全注意事项)）。

### 3.2 启动 WebUI 开发服务器（终端 B）

```sh
cd web
npm run dev
```

- Vite 开发服务器默认监听 `5173` 端口（端口被占用时 Vite 可能自动选择下一个可用端口，以终端输出为准）。
- 开发服务器将 `/api` 代理到 `http://127.0.0.1:8080`。**请先启动 Controller**，否则概览页会显示 Controller 离线（这是如实反映状态，不是错误）。
- 打开 <http://localhost:5173>：概览页请求 `/api/v1/health` 并显示连接状态和首次使用进度；接口、订阅、节点、内核管理页读取真实 Controller 数据，拓扑与监控诊断页明确标记为示意/规划中。
- 如果修改了后端监听端口，需要同步调整 `web/vite.config.ts` 中的代理目标（`API_PROXY_TARGET`，默认 `http://127.0.0.1:8080`）；否则 `/api` 请求会发往错误端口。
- 可用 `npm run preview` 在 `4173` 端口预览构建产物（同样将 `/api` 代理到 `http://127.0.0.1:8080`，并支持 SPA 路由回退）。
- WebUI 使用 `BrowserRouter` history 路由；直接访问或刷新 `/interfaces`、`/topology` 等深链需要 SPA 回退。Vite dev/preview 已支持该回退，Controller 托管时也会把未知的非 `/api` 路径回退到 `index.html`。

### 3.3 不使用 Vite 开发服务器时

如果只想验证构建后的前端与 Controller 集成：

```sh
cd web
npm run build
cd ..

# 方式 A：从磁盘目录提供 WebUI（不需要 embedweb 标签）
go run ./cmd/tunflow -web-dir web/dist

# 方式 B：构建内嵌 WebUI 的单二进制（见第 5 节）
```

`-web-dir` 非空时优先从该目录提供静态资源，且启动时要求该目录存在并包含 `index.html`；配置错误会在启动阶段直接报错，不会静默回退到其他资源。若既未设置 `-web-dir`、也未以 `embedweb` 构建，Controller 仍可启动，根路径会显示“WebUI 尚未构建”的构建指引，其他非 API 路径返回 404。

## 4. 参数与环境变量

Controller 支持命令行参数与环境变量；**命令行参数优先于环境变量**，环境变量优先于默认值。

| 参数 | 环境变量 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `-listen` | `TUNFLOW_LISTEN` | `127.0.0.1:8080` | HTTP 监听地址 |
| `-web-dir` | `TUNFLOW_WEB_DIR` | 空 | 从指定目录提供 WebUI，优先于内嵌资源；空则使用内嵌资源（若未以 `embedweb` 构建则无可用 WebUI） |
| `-data-dir` | `TUNFLOW_DATA_DIR` | `./data` | 数据目录；SQLite 数据库为该目录下的 `tunflow.db` |

示例：

```sh
# 使用参数
go run ./cmd/tunflow -listen 127.0.0.1:9090 -data-dir ./data-dev

# 使用环境变量（POSIX shell）
TUNFLOW_LISTEN=127.0.0.1:9090 TUNFLOW_DATA_DIR=./data-dev go run ./cmd/tunflow
```

```powershell
# PowerShell 环境变量（仅当前会话）
$env:TUNFLOW_LISTEN = '127.0.0.1:9090'
$env:TUNFLOW_DATA_DIR = './data-dev'
go run ./cmd/tunflow
```

说明：

- 当前 Controller **不会自动加载 `.env` 文件**；请通过 shell 环境变量或命令行参数传入。
- 空字符串环境变量视为未设置（例如 `TUNFLOW_WEB_DIR=` 不会覆盖默认值）；`-listen` 与 `-data-dir` 不允许为空；不接受多余的位置参数；`-h`/`--help` 打印用法并以 0 退出。
- 数据目录只保存本机开发/运行数据（当前为 SQLite 数据库）；不要把它提交到仓库（`/data/` 已忽略）。
- 使用 `-web-dir` 或内嵌资源时，缺失的带扩展名静态资源返回 404，不会回退到 `index.html`；SPA 路由回退不会吞掉 `/api` 路径。
- 版本号默认 `0.1.0-dev`，可在构建时通过 ldflags 覆盖，例如 `go build -ldflags "-X main.version=0.1.0" -o bin/tunflow ./cmd/tunflow`；健康检查与系统信息返回的 `version` 即构建时注入的值（`cmd/tunflow/main.go` 中的 `main.version`）。

健康检查与系统信息示例：

```sh
curl http://127.0.0.1:8080/api/v1/health
curl http://127.0.0.1:8080/api/v1/system/info
```

当前新增的接口相关端点：

| 方法 | 路径 | 用途 |
| --- | --- | --- |
| `GET` | `/api/v1/core/runtime` | 已准备内核、架构和真实运行状态（`running`/`runningInterfaces`/`runningVersion`） |
| `POST` | `/api/v1/interfaces/{id}/restart` | 以当前配置重启接口 |
| `GET` | `/api/v1/interfaces/{id}/diagnostics` | 分层检查内核、TUN、策略路由、nftables、firewall4、出口连通性和代理出网 |
| `POST` | `/api/v1/nodes/{id}/delay` | 节点延迟检测；超时与不可用分别返回 `delay_timeout`/`delay_unavailable` |

运行中切换节点或 SOCKS5 配置时，候选配置会先启动并验证，再提交接口行；旧/新节点由 `node_guards` 保护，切换和回滚不依赖 HTTP 请求的取消。具体设计与失败语义见 [ADR-0004](adr/0004-interface-switch-transactions.md)。

## 5. 构建

### 5.1 构建 WebUI

```sh
cd web
npm run build
```

该脚本先执行 `tsc -b` 做 TypeScript 类型检查，再执行 `vite build`；产物输出到 `web/dist/`（纯静态资源，不依赖运行时 Node.js）。也可单独运行 `npm run typecheck` 只做类型检查；`npm run lint` 使用 oxlint。

### 5.2 构建内嵌 WebUI 的单二进制

```sh
cd web && npm run build && cd ..
go build -tags embedweb -o bin/tunflow ./cmd/tunflow
./bin/tunflow
```

- `-tags embedweb` 启用 `web/embed.go`，将 `web/dist` 通过 `//go:embed` 编入二进制；不加该标签时使用 `web/embed_stub.go`，二进制不包含 WebUI。
- `web/dist` 必须存在，否则 `embedweb` 构建会失败。
- 运行时不需要 Vite、Node.js 或 `-web-dir`；访问 <http://127.0.0.1:8080> 即可。
- Windows 上如需直接运行，可输出为 `bin/tunflow.exe`（`go build -tags embedweb -o bin/tunflow.exe ./cmd/tunflow`）后运行 `.\bin\tunflow.exe`。
- `bin/`、`web/dist/` 均已忽略，不提交构建产物。
- 本地验证记录（2026-12-17，Windows）：以最终 `web/dist` 构建的嵌入二进制可正常提供 `/`、`/assets/*` 与 `/topology` 深链，`/api/v1/system/info` 返回 `webUIEmbedded=true`、`webUISource=embedded`；该验证不等同于 OpenWrt 设备验证。

### 5.3 交叉编译（为 OpenWrt 测试环境准备）

纯 Go 构建使交叉编译可行：

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -tags embedweb -o bin/tunflow-linux-amd64 ./cmd/tunflow
```

```powershell
$env:CGO_ENABLED = '0'
$env:GOOS = 'linux'
$env:GOARCH = 'amd64'
go build -tags embedweb -o bin/tunflow-linux-amd64 ./cmd/tunflow
```

上述 `linux/amd64` 嵌入构建已在开发机（Windows）上验证可产出 ELF 二进制（`CGO_ENABLED=0`，含内嵌 WebUI）。0.1.0-alpha.1 的 OpenWrt x86_64 APK 已由负责人实际安装验收；alpha.2 设备回归仍需按 PR 与验收记录确认。ARM64 目标在后续阶段验证；交叉编译到 `linux/arm64` 需自行确认 Go 工具链支持。Mihomo 内核不随二进制打包，由 TunFlow 自行下载。

## 6. 测试与检查

### 6.1 提交前必跑

```sh
# Go 格式、静态检查、测试与纯 Go 构建
gofmt -l cmd internal tests web
go vet ./...
go test ./...
CGO_ENABLED=0 go build ./cmd/tunflow

# 竞态检测（需要 CGO 工具链；Linux/CI/WSL 执行）
go test -race ./internal/core ./internal/storage ./internal/api ./internal/server ./internal/subscription ./internal/interface

# WebUI
cd web
npm test
npm run lint
npm run build
cd ..
```

`gofmt -l ...` 输出应为空。Windows PowerShell 下可按需使用 `npm.cmd`；`CGO_ENABLED=0` 在 PowerShell 中写作 `$env:CGO_ENABLED='0'; go build ./cmd/tunflow`。

### 6.2 测试范围与约定

- `go test ./...` 运行单元测试；测试必须自包含（临时目录、`httptest`、临时 SQLite），**不依赖远程 OpenWrt 测试机、真实路由器、外网或真实订阅**。
- `tests/` 存放集成测试计划、验收清单与离线集成测试（`//go:build integration`）；当前 `tests/README.md` 记录覆盖与运行方式。需要实验环境的用例必须显式跳过，不能默认执行。
- 手工验证健康接口与静态资源：启动 Controller 后检查 `/api/v1/health`、`/api/v1/system/info`、未知 `/api/*` 返回 JSON 404、已知端点使用不支持的方法返回 JSON 405、根路径 SPA 回退、缺失静态资源 404。
- 内嵌二进制验证：完成 `npm run build` 与 `go build -tags embedweb` 后，在未启动 Vite 的情况下访问首页与概览页，确认 WebUI 可用且健康状态真实。
- 修改前端文案时同时检查简体中文与英文；修改数据展示时检查加载态、空态、错误态与离线态，不出现假数据。
- 涉及真实 OpenWrt 网络行为的验收按 [路线图](roadmap.md) 的验收口径执行，并在 PR 中记录环境、步骤与结果摘要（脱敏）。

### 6.3 CI

CI 定义在 [.github/workflows/ci.yml](../.github/workflows/ci.yml)，在 `push` 与 `pull_request` 时触发，包含三个 job：

- **web**：`ubuntu-latest`、Node 24，在 `web/` 下执行 `npm ci`、`npm test`、`npm run lint`、`npm run build`，并上传 `web/dist` 为 `web-dist` artifact。
- **go**：Go 版本由 `go.mod` 决定（`go-version-file: go.mod`），在 `CGO_ENABLED=0` 下执行 `go test ./...`、`go test -tags integration ./tests/integration/...`、`go vet ./...`、`go build ./cmd/tunflow`；另以 `CGO_ENABLED=1 go test -race ./internal/core ./internal/storage ./internal/api ./internal/server ./internal/subscription ./internal/interface` 与 `go test -race -tags integration ./tests/integration/...` 运行竞态检测（仅该步骤启用 CGO，不改变无 CGO 的控制器构建）。
- **embedded-binary**：依赖 `web` 与 `go` 两个 job；下载 `web-dist` artifact 到 `web/dist`，校验 `web/dist/index.html` 存在，以 `CGO_ENABLED=0 go build -tags embedweb -o bin/tunflow ./cmd/tunflow` 构建单二进制并上传为 `tunflow-linux-amd64` artifact。

工作流只申请最小权限（`contents: read`），不发布 release、不签名、不使用密钥。OpenWrt SDK 打包由独立的 [openwrt-apk.yml](../.github/workflows/openwrt-apk.yml) 从当前 checkout 的前后端源码构建并上传 Artifact，不发布 Release。并发组为 `ci-<workflow>-<ref>`，只有 `pull_request` 事件会取消进行中的旧运行，`push` 运行允许完成。CI 与本地检查应保持一致；本地通过后再推送。后续变更以 Actions 的实际结果为准。

### 6.4 手工验收清单（M0）

1. `go run ./cmd/tunflow` 启动成功，日志无错误，`./data/tunflow.db` 被创建。
2. `curl http://127.0.0.1:8080/api/v1/health` 返回 `status=ok`；`/api/v1/system/info` 字段完整。
3. `cd web && npm run dev` 启动后，概览页显示 Controller 在线；停止 Controller 后刷新或等待状态变为离线，页面不编造数据。
4. 访问 `/interfaces`、`/subscriptions`、`/nodes`、`/topology`、`/diagnostics`、`/settings`：页面可加载；接口/订阅/节点读写真实 Controller 数据，规划中的功能页明确标注“规划中”，网络编排页明确标注“示意图 / 非真实拓扑”。
5. 切换中英文与浅色/深色/跟随系统，刷新后偏好保留。
6. 移动端宽度下导航可用（抽屉导航）。
7. 构建内嵌二进制并停掉 Vite 后，直接访问 `http://127.0.0.1:8080` 仍可使用 WebUI。
8. 请求不存在的 `/api/v1/does-not-exist` 返回 JSON 404；请求不存在的静态资源（如 `/assets/missing.js`）返回 404。

### 6.5 M1.1-B 内核下载验收

- 离线自动化：`go test -count=1 ./...`（含 core/config、storage、api、server 与 cmd）；`go test -tags integration ./tests/integration/...` 运行跨包集成测试（若已补充）；前端 `cd web && npm test`。
- 手工/真实网络：按 [tests/M1.1-B-acceptance.md](../tests/M1.1-B-acceptance.md) 的 §3 在隔离数据目录完成版本解析、下载、独立字节数/SHA-256 核对、刷新、重启、取消/重试与错误提示，并记录环境与脱敏结果；本轮宿主 Windows 记录见 [Spike 003](spikes/003-core-download-smoke.md)。OpenWrt 设备运行本轮未执行，不得在缺少记录时宣称已通过。

### 6.6 单接口切换与诊断回归

- `go test -count=1 ./internal/interface` 覆盖运行中切换的并发节点保护、请求取消后回滚、候选数据库写入失败后的回滚、回滚失败分类、重启和诊断分层。
- `go test -count=1 ./internal/api` 覆盖接口诊断/重启端点、`apply_failed_restored`/`rollback_failed` 和节点延迟错误码。
- `go test -count=1 ./internal/storage` 覆盖 v5 `node_guards` 迁移、删除保护，以及既有数据库升级。
- 这些测试只使用本地 `httptest`/临时 SQLite/模拟后端，不依赖真实设备、真实订阅或外网。真实 OpenWrt 上的 TUN、策略路由、fw4、实际设备出网和重启恢复仍必须按 [快速开始](getting-started.md) 与 OpenWrt 验收清单执行。

## 7. 仓库结构

```text
.
├── api/openapi.yaml           REST API 契约（health、system info、core releases/downloads/artifacts）
├── cmd/tunflow/main.go        Controller 入口：参数/环境变量、HTTP 服务、SQLite、优雅关闭
├── internal/
│   ├── api/                   版本化 API：健康、系统信息、JSON 404/405 与统一响应
│   ├── server/                组合路由、请求日志、中间件、panic 恢复与 WebUI 挂载
│   ├── webui/                 静态资源、SPA 回退、MIME 处理与“WebUI 尚未构建”页面
│   ├── storage/               SQLite 打开、迁移、设置、core 下载任务/工件与暂存/恢复
│   ├── core/                  Mihomo 发布解析、下载/校验、下载任务管理（安装/激活/回滚规划中）
│   ├── interface/             [规划] 虚拟接口模型与生命周期（包名 iface）
│   ├── network/               [规划] TUN、策略路由、nftables/fw4
│   ├── orchestration/         [规划] Engine 调度与配置事务
│   ├── routing/               [规划] 路由与规则
│   ├── subscription/          订阅解析/刷新、节点去重与来源、手动节点
│   └── monitor/               [规划] 监控与诊断
├── web/                       React + TypeScript + Vite WebUI
│   ├── src/                   页面、组件、状态、国际化与 API 客户端
│   ├── embed.go               `embedweb` 构建标签：嵌入 web/dist
│   ├── embed_stub.go          默认构建：不嵌入 WebUI
│   └── README.md              前端开发说明
├── tests/                     集成测试计划、验收清单与离线集成测试
├── openwrt/                   OpenWrt x86_64 APK 构建、procd/UCI 与卸载清理
├── docs/
│   ├── architecture.md        架构设计
│   ├── domain-model.md        领域模型与不变量
│   ├── adr/                   架构决策记录
│   ├── spikes/                实验验证报告
│   ├── roadmap.md             路线图
│   └── development.md         本文档
├── .github/workflows/ci.yml   CI 工作流
├── go.mod / go.sum           Go 模块与依赖锁定（模块路径 github.com/sumce/tunflow）
├── .editorconfig / .gitattributes / .gitignore
├── CONTRIBUTING.md
├── LICENSE                    MIT
└── README.md
```

`internal/` 下的 `network`、`orchestration`、`routing`、`monitor` 仍是规划占位，不应视为已实现能力；接口相关 Go 代码使用 `iface` 作为包名，避免与 Go 关键字 `interface` 冲突；仓库目录仍为 `internal/interface`。

## 8. 数据、配置与本地凭据

- **数据目录**：本地开发默认 `./data`（可用 `-data-dir`/`TUNFLOW_DATA_DIR` 修改），保存 SQLite 数据库 `tunflow.db`（接口、订阅、节点与来源、设置和内核任务/工件元数据）及已校验的内核归档。运行时提取的内核、接口配置与节点探针目录位于 `runtime_dir`。OpenWrt 通过 UCI `/etc/config/tunflow` 配置 `listen`、`data_dir`（默认 `/srv/tunflow`，init 脚本以 `0700` 创建）、`runtime_dir`（默认 `/tmp/tunflow-runtime`）与 `enabled`，不传 `-web-dir`；详见 [openwrt/README.md](../openwrt/README.md)。
- **重置本地状态**：停止 Controller 后删除本地数据目录即可（不要删除共享环境的数据目录）。
- **本地实验信息**：OpenWrt 测试机地址、SSH 配置、测试凭据等只能保存在仓库外或未跟踪的本地文件中；仓库 `.gitignore` 已忽略 `.env`、`.env.*`、`*.pem`、`*.key` 等，但忽略规则不是安全边界，提交前仍需用 `git status`/`git diff --cached` 确认。
- **不要**把真实路由器配置（`/etc/config/network`、`/etc/config/firewall` 等）、真实订阅内容、抓包或带凭据的日志复制进仓库、issue、PR 或文档。
- 测试中如需示例地址，使用 RFC 5737 文档地址（如 `192.0.2.0/24`）、`example.invalid` 等明显虚构值。
- 新增日志、API 字段或错误信息时，检查是否会输出密钥、订阅地址、节点凭据；默认脱敏。

## 9. OpenWrt 测试环境调试安全注意事项

后续 M1+ 的 TUN、策略路由、nftables、Mihomo 与内核更新必须在真实 OpenWrt 测试环境验证。实验环境参考 [Spike 001](spikes/001-tun-runtime.md)（OpenWrt 25.12.6 x86_64 虚拟机，4 vCPU / 8 GiB，overlay 约 86 MiB，Mihomo v1.19.35），但请以你当前使用的测试环境为准。

安装、升级到首次代理上网的用户步骤见 [快速开始](getting-started.md)；本文档只记录开发和调试注意事项。不要把测试环境地址、订阅或节点凭据写入该文档或仓库。

### 9.1 环境与访问

- **只用专用测试路由器/虚拟机**，不要在生产路由器、家庭主路由或他人共用的设备上做破坏性实验。优先使用可快照/可回滚的虚拟机。
- **保留带外访问**：路由和防火墙实验可能导致 SSH 断连。开始前确认有 VM 控制台或串口/物理控制台可用；必要时准备超时自动重启/回滚脚本（例如在确认安全的前提下安排定时恢复），避免把自己锁在设备外。
- **SSH 凭据不落仓库**：使用 SSH 密钥（放在 `~/.ssh` 或 ssh-agent），不要把密码写进命令、脚本、文档或提交历史；不要在脚本里使用明文密码或 `sshpass`。将测试机别名放在仓库外的 `~/.ssh/config`。
- **保持 Controller 绑定回环地址**。当前 Controller 没有认证。需要从开发机访问测试机上的 Controller 时，优先使用 SSH 本地端口转发，例如：

  ```sh
  ssh -N -L 8080:127.0.0.1:8080 root@<lab-router>
  ```

  然后在本机访问 `http://127.0.0.1:8080`。不要为方便测试把 `-listen` 改为 `0.0.0.0:8080` 或在 WAN/LAN 上开放 8080 端口；如果确实需要临时改动，测试后立即恢复，并确保不暴露到不可信网络。

### 9.2 操作前

- **先备份并记录基线**：若环境是虚拟机，先做快照；同时记录当前网络状态，便于比对和恢复，例如：

  ```sh
  ip rule show
  ip route show table all
  nft list ruleset
  uci show network
  uci show firewall
  sha256sum /etc/config/network /etc/config/firewall
  ```

  这些输出可能包含地址等敏感信息：只保存在本地未跟踪位置（或测试机 `/tmp`），**不要提交**；需要贴到 issue/PR 时先脱敏。
- **确认可用空间**：测试机 overlay 可能很小（Spike 环境约 86 MiB）。Mihomo 压缩包约 22.8 MiB、解压后约 62 MiB（见 [ADR-0003](adr/0003-core-updates.md)）；下载/解压前检查 `df -h /` 与 `/tmp` 空间，优先使用 `/tmp`（tmpfs）并在测试后删除。
- **确认依赖**：TUN/路由实验需要 `kmod-tun`、`ip-full`、`firewall4`、`ca-bundle` 等；按测试环境说明安装。不要依赖或安装 OpenWrt 软件源的 `mihomo` 包作为产品路径。
- **明确影响范围**：改 `ip rule`/`ip route`/`nft` 前评估是否会切断 SSH 与现有流量；避免影响 `/etc/config/network` 与 `/etc/config/firewall` 中与测试无关的配置。TunFlow 管理的 TUN Listener 一律 `auto-route: false`，不要用 `auto-route` 做临时实验。

### 9.3 操作中

- **只做可回滚的变更**：优先通过 TunFlow 的事务/回滚路径变更；手工实验时记录每条临时命令并在结束时完整撤销。
- **不要把测试凭据写进代码或配置示例**：代理节点、订阅 URL、测试账号只存在于实验环境的临时配置中；日志与截图中出现时需脱敏。
- **不要抓取或提交真实业务流量**：验证连通性/分流时使用受控目标与测试配置；如必须抓包，仅保留在测试机 `/tmp`，测试后删除，不提交。
- **不要覆盖系统二进制**：测试 Mihomo 时放在 `/tmp` 或指定测试目录，验证后清理；不要用测试版本覆盖系统路径下的其他程序。
- **多人共享测试环境时先协调**：避免在他人测试期间执行 `fw4 reload`、重启网络或清空路由/防火墙规则。
- **记录证据**：保存脱敏后的命令输出、Mihomo 日志片段与验证结论，用于 Spike 报告或验收记录。

### 9.4 操作后（清理与恢复）

- 停止所有测试进程（Mihomo、临时 DNS 等），删除测试创建的 TUN 设备、策略规则、路由表、nftables 表/链、地址别名与 `/tmp` 临时目录。
- 核对 `ip rule show`、`ip route show table all`、`nft list ruleset`、`/etc/config/network` 与 `/etc/config/firewall` 是否恢复到基线（可对比操作前的校验值）。
- 如做过网络/防火墙改动且影响 SSH，使用带外控制台确认可正常登录后再离开。
- 测试环境信息（IP、账号、密码、密钥、拓扑）**绝不进入**提交、文档、issue、PR 描述或截图；如不慎泄漏，立即轮换凭据并通知维护者。

## 10. 常见问题

| 现象 | 原因与处理 |
| --- | --- |
| `go build -tags embedweb` 报 `pattern all:dist: no matching files found` | 未先生成 `web/dist`。先在 `web/` 执行 `npm run build`。 |
| 浏览器打开 `http://127.0.0.1:8080` 显示没有可用 WebUI 的提示 | 未以 `embedweb` 构建且未设置 `-web-dir`。使用 `-web-dir web/dist`、以 `-tags embedweb` 重新构建，或改用 Vite 开发服务器（5173）。 |
| 启动时报告 `webui: web directory ...` 或 `missing index.html` | `-web-dir` 指向的目录不存在、不是目录或缺少 `index.html`。这是有意的启动失败：修正路径或先执行 `npm run build`，不会静默回退到内嵌资源。 |
| 概览页显示 Controller 离线 | Controller 未启动、端口不一致或 Vite 代理目标不是 `http://127.0.0.1:8080`。先确认 `/api/v1/health` 可访问；修改后端端口时同步修改 `web/vite.config.ts` 的代理配置。 |
| `npm run ...` 在 PowerShell 中报“禁止运行脚本” | 执行策略限制了 `.ps1`。改用 `npm.cmd run ...`。 |
| PowerShell 中 `curl` 输出不是 JSON | `curl` 是 `Invoke-WebRequest` 别名。使用 `curl.exe`，或 `Invoke-RestMethod http://127.0.0.1:8080/api/v1/health`。 |
| 端口 8080/5173 被占用 | 更换 `-listen` 端口（并同步 Vite 代理），或让 Vite 使用其他端口；确认没有残留的旧进程。 |
| 找不到 `go` 命令 | 安装 Go 1.27+ 并加入 `PATH`；确认 `go version` 至少为 `go1.27.5`（或与 `go.mod` 一致的版本）。 |
| `CGO_ENABLED=0` 相关报错 | 本仓库设计为纯 Go 构建；确认没有引入需要 CGO 的依赖，并检查 `go env CGO_ENABLED`。 |
| 修改前端后内嵌二进制仍是旧页面 | `web/dist` 未重新构建或旧二进制未重新编译。重新执行 `npm run build` 与 `go build -tags embedweb ...`。 |

## 11. 文档维护

- 命令、参数、环境变量、目录结构、CI 或测试要求变化时，同步更新本文档与 [README](../README.md)。
- 涉及架构取舍的变化需更新 [docs/architecture.md](architecture.md) 或新增 ADR；阶段范围变化需更新 [docs/roadmap.md](roadmap.md)。
- 新的已验证运行时结论应写入 `docs/spikes/` 并链接证据；未验证项继续保留在“待验证”清单中。
