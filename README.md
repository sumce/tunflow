# TunFlow

> **Define your network. Control your flow.**

TunFlow 是面向 **OpenWrt** 的多虚拟接口代理管理与网络编排平台。它以**逻辑虚拟接口**而不是一份全局代理配置作为管理单位，采用 **TUN Only** 模式、默认使用 **Mihomo** 内核，不依赖 OpenClash，也不在路由器上引入 Docker、Node.js 运行时或外部数据库。

> **English overview:** TunFlow is a multi-interface proxy management and network orchestration platform for OpenWrt. It treats logical virtual interfaces as first-class management units, runs TUN-only with Mihomo as the default core, and ships as a single Go binary with an embedded WebUI — no Docker, no Node.js runtime, no external database, and no OpenClash dependency. By design, Mihomo cores are downloaded, verified, installed, switched and rolled back by TunFlow itself.  
> **Status:** 0.1.0-alpha.2. The single-interface TUN/SOCKS5/node runtime, subscription import/refresh, deduplicated node catalog, guarded running switches, layered interface diagnostics and a first-use guide are implemented. Multi-interface scheduling, proxy groups/chains, authentication and the full core activation/rollback policy are still planned. See [当前状态](#当前状态).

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
| WebUI 骨架 | 概览、虚拟接口、订阅、节点、网络编排、监控诊断、设置路由；中英文与主题切换 | ✅ 基础已实现；概览含首次使用引导；虚拟接口、订阅、节点、内核管理为真实功能页 |
| 概览健康状态 | 实时请求 `/api/v1/health`，如实展示 Controller 在线/离线 | ✅ M0 基线已实现 |
| 虚拟接口管理 | 单个逻辑接口 CRUD、启动、停止、重启、SOCKS5 或节点出口、运行中切换/回滚、分层诊断 | ✅ M1 MVP 已实现；多接口规划中 |
| Mihomo 内核管理 | 发布元数据解析、压缩包下载、SHA-256 与 gzip 校验、任务进度/取消/重启恢复、工件清单、运行时提取、`mihomo -v` 验证及真实运行状态 | 🚧 M1.1-A/B 与运行时准备已实现；自动更新、版本切换/回滚规划中 |
| 内核管理 WebUI | `/cores` 版本查询、下载任务与已校验工件 | 🚧 M1.1-A/B 已实现；由虚拟接口运行时提取并执行已验证内核 |
| 网络与 Engine 协调 | TUN 生命周期、策略路由、nftables/fw4 共存、重载后路由恢复 | ✅ 单接口 MVP 已实现；多接口调度规划中 |
| 多接口与 Engine 调度 | Shared/Dedicated Engine 调度、资源分配与隔离 | 🧭 规划中（M2） |
| 订阅 / 节点 / 链路 | 订阅导入刷新、节点去重与来源、手动节点、延迟检测；代理组与代理链 | 🚧 alpha.2 已实现订阅/节点；代理组与代理链未实现 |
| 拓扑编排与监控诊断 | 真实拓扑编辑、Revision 回滚、流量监控、日志与诊断 | 🧭 规划中（M4） |
| OpenWrt 打包与加固 | `.apk`、procd/UCI、认证反代、最小权限 | 🚧 当前 checkout 构建的 x86_64 alpha APK 与卸载清理已实现；认证/加固与真机回归待完成 |

> **请不要把规划中的能力当作已可用功能。** 当前版本可在单个虚拟接口上启动 TUN 并选择手动 SOCKS5 或订阅/手动节点，支持真实订阅刷新与 Mihomo 节点延迟检测；尚不支持多接口、代理组、链式代理、认证或真实拓扑/流量监控。界面不展示虚构的运行数据。完整阶段目标与验收口径见 [路线图](docs/roadmap.md)。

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
├── api/openapi.yaml         OpenAPI 契约（system、core、interfaces、subscriptions、nodes）
├── cmd/tunflow/             Controller 入口（HTTP 服务、静态资源、优雅关闭）
├── internal/
│   ├── api/                 HTTP 路由与处理器
│   ├── server/              组合 API、请求日志、中间件与 WebUI
│   ├── webui/               静态资源托管、SPA 回退与未构建提示页
│   ├── storage/             SQLite 打开、迁移、基础设置与 core 下载任务/工件存储
│   ├── core/                Mihomo 发布解析、下载/校验与下载任务管理（自动更新/切换/回滚规划中）
│   ├── interface/           单接口 TUN/SOCKS5 或节点出口、策略路由与延迟探针（包名 iface）
│   ├── network/             TUN、策略路由、nftables/fw4（规划占位）
│   ├── orchestration/       Engine 调度与配置事务（规划占位）
│   ├── routing/             路由与规则（规划占位）
│   ├── subscription/        订阅导入/刷新、节点去重与来源、手动节点
│   └── monitor/             监控与诊断（规划占位）
├── web/                     React WebUI（Vite 工程；embed*.go 负责嵌入）
├── tests/                   集成测试计划、验收清单与离线集成测试
├── openwrt/                 OpenWrt x86_64 APK 构建、procd/UCI 与卸载清理
├── docs/                    架构、领域模型、ADR、Spike、开发指南、路线图
├── .github/workflows/       CI 工作流
├── go.mod / go.sum          Go 模块与依赖锁定
└── README.md / CONTRIBUTING.md / LICENSE
```

当前后端已实现发布解析、下载校验与任务管理、单接口 TUN/SOCKS5/节点运行时、订阅刷新与节点去重；`internal/network`、`internal/orchestration`、`internal/routing`、`internal/monitor` 仍为规划占位。WebUI 的接口、订阅、节点、内核管理页已接入真实 Controller 数据；拓扑页仍为明确标注的静态示意图，监控诊断页仍为规划中。详细说明见 [开发指南](docs/development.md)。

## 快速开始

仓库：<https://github.com/sumce/tunflow>

如果已经准备好在 OpenWrt 25.12.x x86_64 上试用，直接按 [快速开始](docs/getting-started.md) 安装 APK、打开 WebUI 并让指定测试设备通过代理上网；下面的启动步骤面向本地开发和构建。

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

**阶段：0.1.0-alpha.2**。当前版本可在单个虚拟接口上启动 TUN 并选择手动 SOCKS5 或订阅/手动节点，支持真实订阅刷新、节点筛选和延迟检测。它仍是 alpha 体验构建，不是完整的多接口编排产品。

当前可以做到：

- Go Controller：健康检查、系统信息、内核发布解析/下载/工件/运行时准备、单接口生命周期、订阅刷新与节点 API、SQLite 迁移、JSON 日志与优雅关闭。
- WebUI：中英文、浅深色、移动端导航；概览页显示首次使用引导，虚拟接口、订阅、节点与内核管理使用真实 Controller 数据，接口页提供重启、切换与分层连接检测，不展示模拟数据；拓扑页仍是明确标注的静态示意图，监控诊断仍是规划中页面。
- 内核与单接口：从已验证压缩包提取 Mihomo、执行 `mihomo -v`、以 `auto-route: false` 创建单个 TUN Listener，并安装独立的 nftables/fwmark/策略路由；运行时只处理选定的单个 IPv4 TCP 来源。运行中切换配置时，候选引擎先验证再提交，切换期间保护新旧节点引用，失败时以独立超时恢复上一配置；诊断接口分别检查内核进程、TUN、策略路由、nftables、firewall4、节点连通性和代理出网。
- 订阅与节点：支持 HTTPS URL 和本地 YAML 导入、手动刷新、失败保留上次有效节点、跨订阅去重与来源保留、手动节点、搜索/协议/来源筛选和通过 Mihomo 的节点延迟检测。订阅 URL、凭据与节点协议配置不会出现在 API/日志中。
- OpenWrt：x86_64 APK 由官方 25.12.6 SDK 从当前 checkout 的前后端源码构建，产物作为 Actions Artifact 提供；0.1.0-alpha.1 已由负责人完成实际安装验收。alpha.2 的设备安装、升级与卸载回归仍待负责人验证。

当前**尚未实现**（请勿依赖）：

- 多虚拟接口、代理组、链式代理、复杂调度与共享/独占 Engine 完整调度。
- Mihomo 内核自动更新策略、版本切换与回滚；当前运行时从已校验归档提取，但不会自动升级。
- 真实拓扑数据、长期流量监控、日志流与监控诊断页；接口级实时诊断已通过接口卡片提供。
- 认证/授权、反向代理登录态与权限、完整 CORS/预检策略、WebSocket 来源校验、用户管理、审计事件与审计界面；写端点目前只接受本机回环且同源（或本机 Vite 开发源）的 JSON 请求，不能替代认证，**仍不要将当前 Controller 暴露到不可信网络**。
- 正式 Release、自动签名与 ARM64 设备验证。
- 指定测试设备经过 TunFlow TUN 的完整实际代理验收；服务端诊断和自动化测试不能替代真实设备上的 IPv4 TCP 出网验证。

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
| [ADR-0004：接口切换事务](docs/adr/0004-interface-switch-transactions.md) | 节点 guard、候选先验证再提交、请求解耦回滚与接口诊断边界 |
| [Spike 001：单实例多 TUN 验证](docs/spikes/001-tun-runtime.md) | 实测结论、证据与待验证项 |
| [Spike 002：M0 基线验证](docs/spikes/002-m0-baseline-smoke.md) | 本地、GitHub Actions 与 OpenWrt 的控制器/内嵌 WebUI 验证记录 |
| [Spike 003：Core 下载与校验](docs/spikes/003-core-download-smoke.md) | M1.1-A/B 的离线测试、宿主真实下载、恢复/取消联调与性能测量记录 |
| [路线图](docs/roadmap.md) | M0–M5 阶段目标与验收口径 |
| [开发指南](docs/development.md) | 环境、启动、构建、测试、CI 与 OpenWrt 调试安全 |
| [快速开始](docs/getting-started.md) | 从 OpenWrt APK 安装、WebUI 首次配置到指定测试设备通过代理上网的完整步骤 |
| [贡献指南](CONTRIBUTING.md) | 开发流程、代码风格、测试要求、安全与凭据规范 |
| [OpenAPI 契约](api/openapi.yaml) | Controller REST API 契约 |
| [WebUI 说明](web/README.md) | 前端结构、脚本与开发说明 |
| [OpenWrt 打包说明](openwrt/README.md) | procd/UCI 约定、依赖与 SDK 打包现状 |
| [测试说明](tests/README.md) | 集成测试计划 |

## 贡献

欢迎参与。开始之前请阅读 [CONTRIBUTING.md](CONTRIBUTING.md)、[开发指南](docs/development.md) 与 [AGENTS.md](AGENTS.md)。特别提醒：**不要提交任何 OpenWrt 测试机地址、账号、密码、SSH 密钥、订阅链接、节点凭据或真实网络配置**；实验信息请保存在未跟踪的本地文件中。安全问题请通过维护者提供的私密渠道报告。

## 许可证

[MIT License](LICENSE) © 2026 TunFlow contributors
