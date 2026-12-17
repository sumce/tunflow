# TunFlow

> **Define your network. Control your flow.**

TunFlow 是面向 **OpenWrt** 的多虚拟接口代理管理与网络编排平台。它以**逻辑虚拟接口**而不是一份全局代理配置作为管理单位，采用 **TUN Only** 模式、默认使用 **Mihomo** 内核，不依赖 OpenClash，也不在路由器上引入 Docker、Node.js 运行时或外部数据库。

> **English overview:** TunFlow is a multi-interface proxy management and network orchestration platform for OpenWrt. It treats logical virtual interfaces as first-class management units, runs TUN-only with Mihomo as the default core, and ships as a single Go binary with an embedded WebUI — no Docker, no Node.js runtime, no external database, and no OpenClash dependency. By design, Mihomo cores are downloaded, verified, installed, switched and rolled back by TunFlow itself.  
> **Status:** M0 development baseline complete. M1.1-A/B are implemented: the Controller resolves stable Mihomo release metadata and downloads/verifies compressed linux amd64/arm64 archives (no installation, activation or execution yet). TUN lifecycle, core installation/activation, subscriptions, topology orchestration and monitoring are planned. See [当前状态](#当前状态).

## 项目定位

一个路由器上往往同时存在“所有设备走代理”“某些设备直连”“不同设备走不同出口和 DNS”等需求。传统做法围绕一份全局代理配置做开关和规则覆盖，难以表达多个相互独立、可分别启停和回滚的流量域。

TunFlow 的目标是：

- **以虚拟接口为管理单位**：每个虚拟接口拥有名称、启用状态、流量入口、DNS、路由规则、出口策略与生命周期，可独立配置、启停与回滚。
- **TUN Only，路由由 TunFlow 接管**：Mihomo 只作为 TUN 数据面内核运行（`auto-route: false`）；TUN 设备、策略路由、nftables/firewall4 集成由 TunFlow 统一分配和管理。
- **一个 Engine 承载一个或多个接口**：默认使用 Shared Engine（单 Mihomo 实例 + 多个具名 TUN Listener）节省内存；需要接口级独立 DNS、独立故障域或强隔离时使用 Dedicated Engine（每接口一个 Mihomo 实例）。
- **内核自管理**：Mihomo 内核由 TunFlow 自行下载、校验、安装、切换与回滚，不依赖 OpenWrt 软件源提供 `mihomo` 包。
- **单二进制交付**：Go Controller 内嵌 WebUI 静态资源；路由器上不需要 Node.js、Docker 或外部数据库。
- **事务化变更**：任何配置变更都经过校验、应用、健康检查与失败回滚，不以“正在运行的内核被直接改写”为代价。

## 核心功能与当前状态

| 能力 | 目标 | 当前状态 |
| --- | --- | --- |
| Controller 骨架 | 健康检查、系统信息、SQLite 初始化、静态 WebUI 托管、优雅关闭 | ✅ M0 基线已实现 |
| WebUI 骨架 | 概览、虚拟接口、订阅、节点与策略、网络编排、监控诊断、设置路由；中英文与主题切换 | ✅ M0 基线已实现（功能页为规划中占位） |
| 概览健康状态 | 实时请求 `/api/v1/health`，如实展示 Controller 在线/离线 | ✅ M0 基线已实现 |
| 虚拟接口管理 | 逻辑接口 CRUD、启动、停止、重启 | 🧭 规划中（M1） |
| Mihomo 内核管理 | 发布元数据解析、压缩包下载、SHA-256 与 gzip 校验、任务进度/取消/重启恢复、工件清单 | 🚧 M1.1-A/B 已实现（部分）；安装、激活、切换、回滚、审计规划中 |
| 内核管理 WebUI | `/cores` 版本查询、下载任务与已校验工件 | 🚧 M1.1-A/B 已实现（不执行下载的文件） |
| 网络与 Engine 协调 | TUN 生命周期、策略路由、nftables/fw4 共存、重载后路由恢复 | 🧭 规划中（M1–M2） |
| 多接口与 Engine 调度 | Shared/Dedicated Engine 调度、资源分配与隔离 | 🧭 规划中（M2） |
| 订阅 / 节点 / 链路 | 订阅导入刷新、节点模型、代理组与代理链 | 🧭 规划中（M3） |
| 拓扑编排与监控诊断 | 真实拓扑编辑、Revision 回滚、流量监控、日志与诊断 | 🧭 规划中（M4） |
| OpenWrt 打包与加固 | `.ipk`/`.apk`、procd/UCI、认证反代、最小权限 | 🧭 打包骨架为 draft（M5 规划中） |

> **请不要把规划中的能力当作已可用功能。** 当前版本不会创建 TUN、不会安装/激活/执行 Mihomo 内核、不会解析订阅或展示真实流量；内核管理只做到发布元数据查询、压缩包下载与完整性校验。接口/订阅/节点/拓扑/诊断等页面明确标注“规划中”，不会展示虚构数据。完整阶段目标与验收口径见 [路线图](docs/roadmap.md)。

## 架构概览

```text
WebUI (React) ──REST / SSE / WebSocket──► Controller (Go + Chi)
                                            ├─► Engine 协调器
                                            │     └─► Mihomo Engine (Shared / Dedicated)
                                            │           └─► TUN Device ──► Linux 网络栈
                                            │                 └─► Listener 规则 / 代理组 / 全局 DNS ──► Outbound
                                            ├─► Network Manager ──► 策略路由 / nftables / firewall4 共存
                                            ├─► Core Manager ──► 下载·校验·激活·回滚 Mihomo 内核
                                            └─► SQLite ──► 期望状态 / Revision / 设置 / 事件索引
```

要点：

- **Runtime Engine** 是运行时抽象：Shared Engine 用一个 Mihomo 进程承载多个虚拟接口（每个接口对应一个具名 TUN Listener）；Dedicated Engine 让一个接口独占一个 Mihomo 进程。
- TunFlow 是策略路由与防火墙的唯一所有者，Mihomo 不接管系统默认路由；每次 Engine 重载或重启后，TunFlow 都会重新安装并验证策略路由。
- 配置变更以 **Revision** 为单位进行校验、应用、健康检查与回滚。
- WebUI 由 Go `embed` 编入单二进制；开发阶段由 Vite 提供前端并通过代理访问 Go API。

更完整的领域模型、组件职责、配置事务、安全模型与 OpenWrt 集成方案见 [架构设计](docs/architecture.md) 与 [领域模型](docs/domain-model.md)；关键取舍见 [ADR-0001 运行时 Engine](docs/adr/0001-runtime-engine.md)、[ADR-0002 技术栈与单二进制交付](docs/adr/0002-stack-and-delivery.md)、[ADR-0003 内核自动更新](docs/adr/0003-core-updates.md)。

### 已由实验验证的运行时结论

以下结论来自 OpenWrt 25.12.6 x86_64 + Mihomo v1.19.35 测试环境（详见 [Spike 001](docs/spikes/001-tun-runtime.md)），用于指导架构，**不代表这些能力已在 TunFlow 中实现**：

- 单个 Mihomo 实例可同时创建多个具名 TUN Listener，并可为每个 Listener 分别设置 `proxy` 或 `rule` 子规则。
- 可通过完整配置热重载移除/恢复 Listener，无需重启 Mihomo 进程；未被修改的 Listener 设备可保留，测试中的在途连接未中断。
- **单实例中的 DNS 解析器是全局的**：单实例无法为不同 Listener 提供不同的上游 DNS；多实例（Dedicated Engine）可以实现接口级独立 DNS，但每个进程会带来数万 KiB 级的固定内存开销。
- **TUN Listener 被重建时，指向该设备的策略路由会消失**：TunFlow 必须在每次重载或进程重启后重新安装并校验策略路由，且不能仅凭 Mihomo 日志判断数据路径已恢复。

因此默认调度 Shared Engine；接口声明独立 DNS、要求强隔离、需要独立内核版本或存在不兼容配置时，调度到 Dedicated Engine。待验证事项（fake-ip、UDP/QUIC、真实节点下的 DNS、nftables/fw4 共存、IPv6/多 WAN、ARM64 资源等）见架构文档与路线图。

## 技术栈

| 层次 | 选型 |
| --- | --- |
| 后端 | Go 1.27+、`net/http`、[Chi](https://github.com/go-chi/chi)、SQLite（`modernc.org/sqlite`，`CGO_ENABLED=0` 可构建）、标准库 `log/slog` |
| 前端 | React 19、TypeScript、Vite、Tailwind CSS v4、Radix UI、Lucide、Zustand、React Router、React Flow（`@xyflow/react`，当前仅用于拓扑页静态示意图）、ECharts（已安装，供后续监控模块接入） |
| 交付 | 单 Go 二进制 + `embed` 内嵌 WebUI；开发期 Vite 独立运行 |
| OpenWrt 集成 | procd 服务、UCI 服务级配置、nftables 与 firewall4 共存、Netlink 策略路由；`.ipk`/`.apk` 打包（M5） |
| CI | GitHub Actions：Web lint/build、Go test/vet/build、嵌入 WebUI 的单二进制构建 |

## 仓库结构

```text
.
├── api/openapi.yaml         OpenAPI 契约（health、system info、core releases/downloads/artifacts）
├── cmd/tunflow/             Controller 入口（HTTP 服务、静态资源、优雅关闭）
├── internal/
│   ├── api/                 HTTP 路由与处理器
│   ├── server/              组合 API、请求日志、中间件与 WebUI
│   ├── webui/               静态资源托管、SPA 回退与未构建提示页
│   ├── storage/             SQLite 打开、迁移、基础设置与 core 下载任务/工件存储
│   ├── core/                Mihomo 发布解析、下载/校验与下载任务管理（安装/激活/回滚规划中）
│   ├── interface/           虚拟接口模型与生命周期（规划占位，包名 iface）
│   ├── network/             TUN、策略路由、nftables/fw4（规划占位）
│   ├── orchestration/       Engine 调度与配置事务（规划占位）
│   ├── routing/             路由与规则（规划占位）
│   ├── subscription/        订阅与节点解析（规划占位）
│   └── monitor/             监控与诊断（规划占位）
├── web/                     React WebUI（Vite 工程；embed*.go 负责嵌入）
├── tests/                   集成测试计划、验收清单与离线集成测试
├── openwrt/                 OpenWrt 打包骨架（draft，未在 SDK 中验证）
├── docs/                    架构、领域模型、ADR、Spike、开发指南、路线图
├── .github/workflows/       CI 工作流
├── go.mod / go.sum          Go 模块与依赖锁定
└── README.md / CONTRIBUTING.md / LICENSE
```

当前后端中 `internal/core` 已实现发布解析、下载校验与任务管理，`internal/storage` 已包含 core 下载任务/工件迁移与暂存/原子提交；其余规划模块仅有 `doc.go` 说明边界。WebUI 的接口、订阅、节点与监控诊断页为规划中占位，拓扑页为静态示意图，`/cores` 已接入真实发布查询、下载任务与工件清单。详细说明见 [开发指南](docs/development.md)。

## 快速开始

仓库：<https://github.com/sumce/tunflow>

### 环境要求

- **Go 1.27+**（后端与单二进制构建）
- **Node.js 24+ 与 npm**（仅开发/构建 WebUI 时需要；路由器运行时不依赖 Node.js）
- 可选：OpenWrt 25.12.x x86_64 测试设备/虚拟机（M0 阶段不需要；后续网络能力验收使用）

### 1. 启动 Controller

```sh
go run ./cmd/tunflow
```

默认监听 `127.0.0.1:8080`，数据库位于 `./data/tunflow.db`。验证健康检查：

```sh
curl http://127.0.0.1:8080/api/v1/health
```

```json
{"status":"ok","name":"tunflow","version":"0.1.0-dev","time":"2026-12-17T12:00:00Z"}
```

常用参数与环境变量（命令行参数优先于环境变量）：

| 参数 | 环境变量 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `-listen` | `TUNFLOW_LISTEN` | `127.0.0.1:8080` | Controller 监听地址 |
| `-web-dir` | `TUNFLOW_WEB_DIR` | 空 | 从磁盘目录提供 WebUI（例如 `web/dist`） |
| `-data-dir` | `TUNFLOW_DATA_DIR` | `./data` | 数据目录，SQLite 数据库为其中的 `tunflow.db` |

> 当前 Controller 尚未实现认证与授权，默认只监听回环地址。请勿直接绑定到 LAN/WAN；远程访问请使用 SSH 隧道等方式。

### 2. 启动 WebUI 开发服务器

```sh
cd web
npm install
npm run dev
```

打开 <http://localhost:5173>。Vite 开发服务器默认端口为 `5173`，并将 `/api` 代理到 `http://127.0.0.1:8080`，因此请先启动 Controller。概览页会显示 Controller 在线/离线状态；后端未启动时显示离线，这是预期行为。

> Windows PowerShell 如果禁止执行 `.ps1` 脚本，请改用 `npm.cmd`（如 `npm.cmd run dev`）。

### 3. 构建单二进制

先构建 WebUI，再以 `embedweb` 构建标签把 `web/dist` 编入 Go 二进制：

```sh
cd web && npm run build && cd ..
go build -tags embedweb -o bin/tunflow ./cmd/tunflow
./bin/tunflow
```

启动后访问 <http://127.0.0.1:8080> 即可使用内嵌 WebUI，无需 Vite 或 `-web-dir`。`bin/` 已被 `.gitignore` 忽略。

- 不加 `-tags embedweb` 时不会嵌入 WebUI；可用 `go run ./cmd/tunflow -web-dir web/dist` 从磁盘提供构建产物，或使用 Vite 开发服务器。
- `web/dist` 不存在时，`-tags embedweb` 构建会失败，请先执行 `npm run build`。
- `-web-dir` 指定的目录必须存在且包含 `index.html`，否则 Controller 会在启动时报错退出；它不会回退到内嵌资源或其他目录。
- 在 Windows 上如需直接运行，可输出为 `bin/tunflow.exe` 并运行 `.\bin\tunflow.exe`。

### 4. 运行测试与检查

```sh
go test ./...
go vet ./...
cd web && npm run lint && npm run build
```

当前测试不依赖远程 OpenWrt 测试机或外网。完整命令、CI 说明与 OpenWrt 测试环境注意事项见 [开发指南](docs/development.md)。

## 当前状态

**阶段：M0 开发基线（已完成）；M1.1-A/B 内核发布解析与下载校验已实现**。本仓库提供的是可运行、可测试、可协作的工程起点，而不是可用的代理产品。

当前可以做到：

- 启动 Go Controller：健康检查、系统信息（含 `webUIEmbedded` 与 `webUISource: disk|embedded|none`）、core 发布解析/下载/工件 API、未知 `/api/*` 的 JSON 404（已知端点的非法方法为 JSON 405）、SPA 静态资源托管与回退、SQLite 初始化与迁移（含 core 下载任务/工件表）、JSON 结构化日志与优雅关闭（关闭时限时停止活动下载）。
- 启动 WebUI：中英文与浅色/深色/跟随系统切换（偏好持久化到浏览器 `localStorage`）、桌面侧边栏与移动端抽屉导航、7 个页面路由与 404 页；概览页真实请求 `/api/v1/health` 并展示 Controller 连接状态；`/cores` 支持 Mihomo 发布查询、下载任务进度/取消/重试与工件 SHA-256 查看；虚拟接口、订阅、节点与策略、监控诊断页明确标注规划中，网络编排页仅为带标注的静态示意图。
- 内核下载与校验（M1.1-A/B）：通过固定官方 GitHub Releases 解析稳定版，按架构精确选择 `amd64` 的 compatible（GOAMD64=v1，其次 v1）或 `arm64` 压缩包；下载写入私有暂存文件并强制配对元数据大小与 SHA-256，随后流式校验 gzip CRC/长度（丢弃解压数据，不执行文件）；支持任务状态、进度、取消、重启恢复、SQLite 迁移与已校验工件清单。离线测试覆盖本地 `httptest` 故障注入；宿主 Windows 上以隔离数据目录完成真实官方稳定版下载、独立 SHA-256/大小核对、重启恢复、取消/重试与中断恢复。**本轮未在 OpenWrt 目标设备上执行下载校验，也未实现安装/激活/回滚或运行 `mihomo -v`**；详见 [Spike 003](docs/spikes/003-core-download-smoke.md) 与 [测试说明](tests/README.md)。
- 以 `embedweb` 构建单二进制，在无 Node.js 的情况下提供 WebUI；已使用真实 `web/dist` 在本地验证嵌入构建、`/` 与 SPA 深链、`/api` 不被 SPA 回退吞掉，以及 `webUISource=embedded`；并已在 OpenWrt 25.12.6 x86_64 测试机上以 `/tmp` 临时运行该 linux/amd64 二进制，验证 health/system info、内嵌首页、SPA 深链与 API 404（未做软件包安装或 procd 托管）。详见 [Spike 002](docs/spikes/002-m0-baseline-smoke.md)。
- 运行 Go 单元测试、前端测试、lint 与生产构建；CI 工作流（[.github/workflows/ci.yml](.github/workflows/ci.yml)）会执行 `npm test`、前端 lint/build、Go test/vet/build（含 core/storage/api/server 的 race 检查）并构建嵌入 WebUI 的单二进制；M0 首次 `main` 推送已通过全部三个 job（2026-12-17，[run 50045193953](https://github.com/sumce/tunflow/actions/runs/50045193953)），后续变更以最新 Actions 结果为准。
- 使用 OpenWrt 打包骨架（procd/UCI 与 draft 包定义）作为后续工作的起点；该骨架**当前不可直接构建**（源码与预构建 WebUI 归档等 TODO 未填写），**尚未在 OpenWrt SDK 中验证，也未发布任何安装包**。

当前**尚未实现**（请勿依赖）：

- TUN 设备、策略路由、nftables/firewall4 管理，以及 Mihomo 进程/Engine 生命周期。
- Mihomo 内核的安装、激活、切换与回滚，以及执行 `mihomo -v` 验证（压缩包下载与校验已实现，但本轮不执行下载的文件）。
- 虚拟接口、订阅、节点、代理组/代理链、拓扑编排、真实流量监控、日志与诊断。
- 认证/授权、反向代理登录态与权限、完整 CORS/预检策略、WebSocket 来源校验、用户管理、审计事件与审计界面；写端点目前只接受本机回环且同源（或本机 Vite 开发源）的 JSON 请求，不能替代认证，**仍不要将当前 Controller 暴露到不可信网络**。
- 可用的 OpenWrt 软件包、发布工作流与自动签名。

已知的运行时限制来自 [Spike 001](docs/spikes/001-tun-runtime.md)：单实例 DNS 是全局的，接口级独立 DNS 需要 Dedicated Engine；TUN 被重建后必须重新安装策略路由。这些约束已写入架构与路线图，后续实现必须遵守。

## 文档

| 文档 | 内容 |
| --- | --- |
| [文档索引](docs/README.md) | 全部文档的入口 |
| [协作者与 AI Agent 指南](AGENTS.md) | 架构约束、已验证事实、常用命令与协作流程 |
| [架构设计](docs/architecture.md) | 领域模型、Runtime Engine、组件职责、配置事务、安全模型与 OpenWrt 集成 |
| [领域模型](docs/domain-model.md) | 虚拟接口、Engine、订阅、节点、链路、策略与拓扑的实体关系、不变量与校验流程 |
| [ADR-0001：Runtime Engine](docs/adr/0001-runtime-engine.md) | Shared/Dedicated Engine 划分与接口级 DNS 设计 |
| [ADR-0002：技术栈与单二进制交付](docs/adr/0002-stack-and-delivery.md) | Go + React 技术栈、SQLite、WebUI 嵌入与交付 |
| [ADR-0003：内核自动更新](docs/adr/0003-core-updates.md) | Mihomo 下载、校验、激活、回滚与压缩存储策略 |
| [Spike 001：单实例多 TUN 验证](docs/spikes/001-tun-runtime.md) | 实测结论、证据与待验证项 |
| [Spike 002：M0 基线验证](docs/spikes/002-m0-baseline-smoke.md) | 本地、GitHub Actions 与 OpenWrt 的控制器/内嵌 WebUI 验证记录 |
| [Spike 003：Core 下载与校验](docs/spikes/003-core-download-smoke.md) | M1.1-A/B 的离线测试、宿主真实下载、恢复/取消联调与性能测量记录 |
| [路线图](docs/roadmap.md) | M0–M5 阶段目标与验收口径 |
| [开发指南](docs/development.md) | 环境、启动、构建、测试、CI 与 OpenWrt 调试安全 |
| [贡献指南](CONTRIBUTING.md) | 开发流程、代码风格、测试要求、安全与凭据规范 |
| [OpenAPI 契约](api/openapi.yaml) | Controller REST API 契约 |
| [WebUI 说明](web/README.md) | 前端结构、脚本与开发说明 |
| [OpenWrt 打包说明](openwrt/README.md) | procd/UCI 约定、依赖与 SDK 打包现状 |
| [测试说明](tests/README.md) | 集成测试计划 |

## 贡献

欢迎参与。开始之前请阅读 [CONTRIBUTING.md](CONTRIBUTING.md)、[开发指南](docs/development.md) 与 [AGENTS.md](AGENTS.md)。特别提醒：**不要提交任何 OpenWrt 测试机地址、账号、密码、SSH 密钥、订阅链接、节点凭据或真实网络配置**；实验信息请保存在未跟踪的本地文件中。安全问题请通过维护者提供的私密渠道报告。

## 许可证

[MIT License](LICENSE) © 2026 TunFlow contributors
