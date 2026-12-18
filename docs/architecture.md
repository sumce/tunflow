# TunFlow 架构设计

> 状态：0.1.0-alpha.2 实现基线
> 更新日期：2026-12-18
> 相关文档：[领域模型](domain-model.md)、[运行时架构 ADR](adr/0001-runtime-engine.md)、[接口切换事务 ADR](adr/0004-interface-switch-transactions.md)、[单实例多 TUN 验证报告](spikes/001-tun-runtime.md)、[路线图](roadmap.md)

## 1. 目标与约束

TunFlow 是面向 OpenWrt 的多虚拟接口代理管理与网络编排平台。它的管理单位是**逻辑虚拟接口**，而不是一份全局代理配置。

约束：

- 原生支持 OpenWrt，优先适配 x86_64，随后支持 ARM64。
- 默认代理内核为 Mihomo，接入模式为 TUN Only。
- 完全独立于 OpenClash。
- 路由器上不运行 Node.js、Docker 或外部数据库服务。
- 管理面是 Go 单二进制，WebUI 作为静态资源嵌入其中；开发时使用 Vite 独立运行 WebUI。
- 任何配置变更都应经过校验、应用、健康检查和失败回滚，不直接把未校验的配置写入运行中的内核。
- TunFlow 自己负责 TUN 接口生命周期、策略路由、防火墙和内核更新，不依赖 OpenWrt 软件源提供 `mihomo` 包。

## 2. 核心概念

| 概念 | 说明 |
| --- | --- |
| 虚拟接口（Virtual Interface） | 用户可见的逻辑管理单位。拥有名称、启用状态、流量入口绑定、DNS、路由规则、出口策略和生命周期。 |
| Runtime Engine | 一个 Mihomo 进程及其专属配置目录、控制端口和 DNS 监听端口。一个 Engine 可以承载一个或多个虚拟接口。 |
| TUN Listener | Mihomo 配置中的具名 TUN 入站，例如 `listeners[].type: tun`。一个 Listener 对应一个内核 TUN 设备。 |
| TUN Device | Linux 网络栈中的实际设备，例如 `tunflow0`。由 TunFlow 分配并持久化，不交给多个接口共用。 |
| Core | TunFlow 安装和管理的 Mihomo 可执行文件版本。 |
| Subscription | 代理订阅源及其解析得到的节点集合。 |
| Proxy Group / Chain | 节点选择、自动优选、故障转移、负载均衡、链式代理等出口编排单元。 |
| Desired State | 用户在 WebUI 表达的完整期望配置。 |
| Observed State | TunFlow 从内核、网络栈、Mihomo API 和探针采集到的实际状态。 |
| Revision | 一次已经提交的期望状态版本。应用与回滚都以 Revision 为单位。 |

后续设计中 Go 代码里的 `iface` 表示虚拟接口，避免与 Go 关键字 `interface` 冲突；仓库目录仍按规划使用 `internal/interface`。

## 3. 运行时架构

### 3.1 两种 Engine 形态

TunFlow 的运行时抽象是 Runtime Engine，而不是“全局只有一个 Mihomo 进程”。具体形态由接口策略决定：

| 形态 | 实现 | 用途 |
| --- | --- | --- |
| Shared Engine（默认） | 一个 Mihomo 进程 + 多个具名 TUN Listener | 节省内存，适合共享 DNS 策略和故障域的接口 |
| Dedicated Engine（隔离） | 一个虚拟接口独享一个 Mihomo 进程 | 接口需要独立 DNS、独立故障域、独立内核版本或强隔离 |

验证结论支持这个设计：

- 单 Mihomo 实例可以同时创建多个 TUN Listener，并可分别为每个 Listener 设置 `proxy` 或 `sub-rules`。
- Mihomo 单实例中的 DNS 解析器是全局的。TUN Listener 配置没有接口级上游 DNS 字段，**单实例无法提供接口级独立 DNS**。
- 多实例可以为每个虚拟接口配置独立 DNS；代价是可观的额外内存占用。

因此默认调度 Shared Engine；当接口声明了接口级独立 DNS、明确要求 Dedicated Engine，或出现无法与共享 Engine 兼容的配置时，调度器为其分配 Dedicated Engine。调度规则会在后续实现阶段固化为代码和测试，详见 [ADR-0001](adr/0001-runtime-engine.md)。

### 3.2 由 TunFlow 接管路由

所有由 TunFlow 管理的 Mihomo TUN Listener 都必须以 `auto-route: false` 运行。TunFlow 是唯一的路由和防火墙所有者：

- 分配并维护策略路由表与规则优先级。
- 生成可回滚的 nftables 规则，并与 firewall4（fw4）共存。
- TUN 设备、路由表、规则优先级、fwmark、控制器端口、DNS 监听端口全部由资源分配器统一分配，避免接口间冲突。

这样做可以避免 `auto-route` 让多个接口争抢系统默认路由，也避免 Mihomo 进程重启后破坏 TunFlow 管理的网络状态。

已验证的注意点：**TUN Listener 被重新创建时，指向该设备的路由会消失。** 因此每次 Engine 配置重载或进程重启后，协调器都必须重新安装并验证策略路由，不能假设路由仍然存在。

### 3.3 数据路径

```text
LAN 设备 / 本机流量
        │
        ▼
  TunFlow nftables 规则（按来源、入接口、MAC、标记等分类）
        │
        ▼
  Linux policy routing（独立 table + ip rule）
        │
        ▼
  TUN Device（tunflowN）
        │
        ▼
  Mihomo TUN Listener（tf-name）
        │
        ▼
  Listener 专属规则 / 代理组 / DNS 模块
        │
        ▼
  Mihomo Outbound ──► 上游节点、代理链或 DIRECT
```

返回流量由内核路由回原始客户端；Mihomo 的 outbound 默认使用主路由表回落，避免再次进入同一 TUN 形成环路。具体防止回环的 fwmark 和规则需要在网络实现阶段细化。

## 4. 逻辑组件

```mermaid
flowchart LR
  UI["WebUI<br/>React + TypeScript"] -->|REST / WebSocket / SSE| API["API<br/>Go + Chi"]
  API --> IFACE["接口管理"]
  API --> SUBS["订阅管理"]
  API --> ORCH["网络编排"]
  API --> CORE["内核管理"]
  API --> MON["监控与诊断"]
  IFACE --> ENGINE["Runtime Engine 协调器"]
  SUBS --> CORE
  ORCH --> ENGINE
  ENGINE --> MIHOMO["Mihomo 进程"]
  ENGINE --> NET["Network Manager<br/>Netlink / nftables / policy routing"]
  ENGINE --> STORE["SQLite"]
  NET --> KERNEL["OpenWrt / Linux 网络栈"]
  MIHOMO --> KERNEL
  CORE -->|下载、校验、激活| MIHOMO
```

### WebUI

React + TypeScript + Vite，使用 Tailwind CSS、Radix UI、Lucide、React Flow、ECharts 和 Zustand。支持深浅色和中英文。资源通过 REST 与 WebSocket/SSE 和 Controller 通信。

构建产物由 Go 的 `embed` 嵌入。开发阶段 Vite 独立提供前端，通过代理访问 Go API；路由器上不部署 Node.js。

### API

以 OpenAPI 契约为准。初版只暴露健康检查等基础端点，后续逐步加入：

- 虚拟接口 CRUD 与启动、停止、重启。
- 订阅导入、刷新、筛选。
- 节点、代理组、链路和拓扑的校验与应用。
- 内核版本、更新、切换、回滚。
- 系统状态、流量统计、日志、诊断。
- Revision 查询与回滚。

实时通道使用 WebSocket 或 SSE 推送运行状态、流量与事件；以单向广播为主的部分优先考虑 SSE，交互式日志和控制流使用 WebSocket。

### Engine 协调器

负责把期望状态转换为具体 Engine：

- 决定接口落在 Shared Engine 还是 Dedicated Engine。
- 为每个 Engine 分配端口、设备、地址、路由表和策略规则。
- 生成确定性的 Mihomo 配置并做静态校验。
- 启动、重载、重启、停止 Engine，并处理进程退出和故障恢复。
- 在重载后恢复策略路由并做探测。
- 记录实际 Revision，支持回滚。

### Core Manager（内核自动下载与更新）

这是 TunFlow 内部能力，不依赖 OpenWrt 软件源中的 Mihomo 包。设计目标：

- 检查稳定版/测试版渠道，支持自定义镜像和版本固定。
- 针对目标平台选择发布资产，下载到临时目录。
- 校验 SHA-256（来自可信发布元数据），必要时支持签名校验。
- 解压、设置可执行权限，执行 `mihomo -v` 验证可运行。
- 持久化目录保存经校验的压缩产物，运行时按需解压到临时或专用运行目录；通过原子切换激活，保留一个可回滚版本。下载、解压、激活前检查可用空间。
- 激活前检查配置兼容性；激活后重启/重载受影响的 Engine 并做健康检查，失败自动回滚。
- 记录版本、来源、校验值、安装时间、激活状态和更新历史。
- 支持手动触发、定时检查和更新策略；所有操作有审计事件。

详细设计见 [ADR-0003](adr/0003-core-updates.md)。TunFlow 自身的发行包升级不在该子系统范围内，仍由 OpenWrt 包管理或人工升级完成。

> **实现状态（2026-12-18，alpha.2）**：已实现固定官方源的稳定版发布解析、按架构选择资产、压缩包下载到私有暂存目录、大小与 SHA-256 校验、gzip CRC/长度流式校验、下载任务进度/取消/重启恢复与已校验工件清单（SQLite 追加迁移保存任务/工件元数据，压缩包不存数据库）。单接口运行时会把已验证归档提取到私有运行目录、执行 `mihomo -v` 验证并启动 Mihomo；**未实现**自动更新策略、版本激活/切换/回滚与对应的 Engine 更新事务。详见 [Spike 003](spikes/003-core-download-smoke.md) 与 [测试说明](../tests/README.md)。

### Network Manager

通过 Linux Netlink 和 nftables 原生能力操作网络：

- 管理 TUN 设备关联的地址、状态与策略路由。
- 管理独立的策略路由表和规则，规则优先级由 TunFlow 分配。
- 维护与 firewall4 共存的 nftables 表/链和 fwmark。
- 通过 UCI、ubus、netifd 获取 LAN/WAN、网络接口和地址信息。
- 所有变更具备幂等性、清理能力和失败回滚。

### 存储

使用 SQLite 保存期望状态、Revision、内核版本、系统设置和事件索引。运行数据和密钥目录需要限制权限。SQLite 驱动应优先选择可在 `CGO_ENABLED=0` 下交叉编译的方案，最终选型以二进制大小和 OpenWrt 实测为准。流量时序数据不直接写入闪存；近期统计可保留在内存，长期统计按用户配置写入磁盘或有上限的环形存储。

### 监控与诊断

- 从 Mihomo API 获取连接、流量和代理状态。
- 采集每个虚拟接口的流量和错误计数。
- 提供连通性、DNS、路由、规则命中的诊断入口。
- 日志流与事件总线供 WebUI 实时展示。

## 5. 配置事务与协调

一次变更的推荐流程：

1. 校验请求、拓扑和引用完整性。
2. 判断需要的 Engine 形态并计算资源分配。
3. 生成 Engine 配置、网络规则，写入 staging 目录。
4. 进行静态检查；必要时用临时 Engine 做配置解析验证。
5. 保存待应用 Revision，锁定受影响接口。
6. 启动新 Engine 或对已有 Engine 做受控热重载。
7. 安装策略路由、nftables 规则并验证设备状态。
8. 执行健康探测；成功则提交 Revision，失败则回滚到上一 Revision 并恢复路由。

实现要求：

- 配置必须确定性生成，避免无意义的重载。
- 仅修改某个虚拟接口时，尽量不重建其他 TUN Listener。
- 重载后检查 TUN 设备是否存在；若设备被重建，必须重新应用策略路由。
- 共享 Engine 的重载具有全局影响，必须评估接口隔离策略和爆炸半径。
- 进程退出和 Engine 重载由协调器统一处理，不允许各接口直接操作同一份 Mihomo 配置。

### 5.1 单接口实现中的切换事务（alpha.2）

当前单接口 MVP 已把上述事务原则落到以下具体顺序，详见 [ADR-0004](adr/0004-interface-switch-transactions.md)：

1. 运行中切换先以 SQLite immediate 事务登记旧节点和候选节点的 `node_guards`；订阅刷新、订阅删除和手动节点删除必须尊重这些 guard，不能删除仍被切换引用的节点。
2. 更换出口时，通过候选节点预检 HTTPS 连通性，失败时保留旧引擎。切换与接口重启均在停止旧引擎前安装独立的临时 nftables 保护表。在**不修改 `interfaces` 行**的前提下启动并验证候选引擎、TUN、策略路由和 firewall4。这样数据库在整个候选验证窗口仍指向旧配置，崩溃后也能按旧配置恢复。
3. 候选通过验证后才提交接口行，提交失败则停止候选并重建旧配置。验证并提交成功后解除保护，重启或回滚失败则保持阻断直到成功启动或用户显式停止、删除。
4. 一旦运行操作开始，停止、启动、持久化和回滚都不再依赖原 HTTP 请求的生命周期；回滚使用独立于主操作超时的 context。
5. 回滚成功返回明确的 `apply_failed_restored`；回滚失败返回 `rollback_failed` 并确保接口不处于 running。

接口诊断是另一条只读路径：它分别检查引擎进程、TUN、策略路由规则/表、nftables、firewall4 和出口连通性，并通过所选出口发起 HTTP 请求确认代理出网。服务端诊断无法替代指定测试设备的实际验收。

## 6. 安全模型

- Controller API 默认只绑定本机回环地址。
- 生产环境通过 OpenWrt 的 uhttpd/rpcd 或等价反向代理提供认证后的入口；认证态、CSRF、跨域和 WebSocket 来源要在实现时一并处理。
- 运行 TUN 和防火墙需要 root 权限，因此 API 不得默认暴露给 LAN 或 WAN。
- 密钥只出现在受保护的文件/存储中，日志和 API 响应必须脱敏。
- 禁止通过 shell 拼接执行外部命令；运行内核和探测程序都直接传参。
- 网络规则、配置文件和安装路径都必须做路径校验，防止目录穿越。

## 7. OpenWrt 集成

- procd 管理 `tunflow` 服务生命周期。
- UCI 只保存服务级配置（监听地址、数据目录、更新镜像等），业务模型由 TunFlow SQLite 存储并暴露 API。
- 与 netifd/ubus 交换网络事件；不直接重写 `/etc/config/network` 中无关配置。
- firewall4 使用 nftables 管理基础规则；TunFlow 使用独立表和链，不破坏 fw4 的规则集。
- 软件包需依赖 `kmod-tun`、`ip-full` 等必要包；Mihomo 内核由 TunFlow 自行下载和更新。
- 打包同时面向 `.ipk` 和 `.apk` 的 OpenWrt 版本，具体格式由目标 SDK 决定。

## 8. 已验证与待验证

已在 OpenWrt 25.12.6 x86_64 + Mihomo v1.19.35 的测试环境验证：

- 单实例多 TUN Listener 共存。
- 策略路由到不同 TUN 设备。
- Listener 级代理组和子规则隔离。
- 热重载移除/新增 Listener，其他 Listener 存活且传输连接未中断。
- 单实例 DNS 全局性，以及多实例独立 DNS。
- TUN 重建会导致手动管理的路由失效。

仍需验证：

- fake-ip、UDP、QUIC、DNS TCP/UDP 在真实代理节点下的表现。
- 高并发和长时间运行下的资源消耗与重载影响。
- nftables/firewall4 共存、LAN 接口/设备和 MAC 入口绑定。
- 策略路由与 IPv6、PPP/PPPoE、多 WAN 的交互。
- 资源受限的 ARM64 设备上的内存、启动时间和内核更新行为。
- selector 状态在共享 Engine 重载中的保持策略。
- 指定 LAN 测试设备经 TunFlow TUN 的实际 IPv4 TCP 出网、出口地址切换、停止后的路径恢复，以及未选中设备不受影响；这些仍属于真机验收，不能用服务端诊断代替。

## 9. 参考

- Mihomo 入站配置：<https://raw.githubusercontent.com/MetaCubeX/meta-docs/main/docs/config/inbound/index.en.md>
- TUN Listener 文档：<https://raw.githubusercontent.com/MetaCubeX/meta-docs/main/docs/config/inbound/listeners/tun.en.md>
- TUN Listener 选项定义：<https://raw.githubusercontent.com/MetaCubeX/mihomo/Meta/listener/inbound/tun.go>
- Mihomo 配置加载流程：<https://raw.githubusercontent.com/MetaCubeX/mihomo/Meta/hub/executor/executor.go>
- Mihomo 配置 API：<https://raw.githubusercontent.com/MetaCubeX/mihomo/Meta/hub/route/configs.go>
