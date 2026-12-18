# TunFlow 架构设计

> **架构目标与 alpha.2 实现基线 · 2026-12-18**
>
> [产品入口](../README.md) · [画布编排](canvas.md) · [领域模型](domain-model.md) · [路由分工](adr/0005-canvas-and-openwrt.md) · [路线图](roadmap.md)

## 1. 目标与约束

TunFlow 为 OpenWrt 提供可单独管理的虚拟出口。用户在画布上决定每个接口内部的流量去向，OpenWrt 管理哪些流量进入该接口。管理面使用 Go 单二进制、SQLite 和内嵌 WebUI。数据面采用 TUN Only，默认内核为 Mihomo，独立于 OpenClash。内核由 TunFlow 下载和校验，路由器无需 Node.js、Docker 或外部数据库。

原生接口通过共享引擎、具名 TUN 与 netifd 提供可编排出口，验证见 [Spike 005](spikes/005-canvas.md)。旧单来源接口保留独立兼容路径，切换事务见第 5.1 节。

## 2. 核心概念

| 概念 | 说明 |
| --- | --- |
| 虚拟接口（Virtual Interface） | 有稳定标识、名称、运行状态、接口内有序规则和一个默认出口。 |
| Runtime Engine | 一个 Mihomo 进程及其专属配置目录、控制端口和 DNS 监听端口。一个 Engine 可以承载一个或多个虚拟接口。 |
| TUN Listener | Mihomo 配置中的具名 TUN 入站，例如 `listeners[].type: tun`。一个 Listener 对应一个内核 TUN 设备。 |
| TUN Device | Linux 网络栈中的实际设备，例如 `tunflow0`。由 TunFlow 分配并持久化，不交给多个接口共用。 |
| Core | TunFlow 安装和管理的 Mihomo 可执行文件版本。 |
| Subscription | 代理订阅源及其解析得到的节点集合。 |
| Proxy Group / Chain | 节点选择、自动优选、故障转移、负载均衡、链式代理等出口编排单元。 |
| Desired State | 通过校验并已提交的期望配置。画布草稿单独保存。 |
| Observed State | TunFlow 从内核、网络栈、Mihomo API 和探针采集到的实际状态。 |
| Revision | 一次已经提交的期望状态版本。应用与回滚都以 Revision 为单位。 |

后续设计中 Go 代码里的 `iface` 表示虚拟接口，避免与 Go 关键字 `interface` 冲突；仓库目录仍按规划使用 `internal/interface`。

## 3. 运行时架构

### 3.1 两种 Engine 形态

Runtime Engine 表示一个 Mihomo 进程。目标调度方式由接口的隔离需求决定。

| 形态 | 实现 | 用途 |
| --- | --- | --- |
| Shared Engine（默认） | 一个 Mihomo 进程 + 多个具名 TUN Listener | 节省内存，适合共享 DNS 策略和故障域的接口 |
| Dedicated Engine（隔离） | 一个虚拟接口独享一个 Mihomo 进程 | 接口需要独立 DNS、独立故障域、独立内核版本或强隔离 |

验证结论支持这个设计：

- 单 Mihomo 实例可以同时创建多个 TUN Listener，并可分别为每个 Listener 设置 `proxy` 或用 `rule` 引用 `sub-rules`。
- Mihomo 单实例中的 DNS 解析器是全局的。TUN Listener 配置没有接口级上游 DNS 字段，**单实例无法提供接口级独立 DNS**。
- 多实例可以为每个虚拟接口配置独立 DNS；代价是可观的额外内存占用。

因此默认调度 Shared Engine；当接口声明了接口级独立 DNS、明确要求 Dedicated Engine，或出现无法与共享 Engine 兼容的配置时，调度器为其分配 Dedicated Engine。调度规则会在后续实现阶段固化为代码和测试，详见 [ADR-0001](adr/0001-runtime-engine.md)。

### 3.2 两种转发路径

| 环节 | alpha.2 兼容模式 | P0 原生接口模式 |
| --- | --- | --- |
| 选择流量 | TunFlow 匹配一个来源 IPv4，使用自有 nftables 标记、ip rule 和策略路由 | 用户在 OpenWrt 中配置到逻辑接口的路由与转发条件。默认不引入任何 LAN 流量 |
| 接口呈现 | Linux 具名 TUN 设备 | netifd 中可引用的逻辑接口，关联稳定的 TUN 设备 |
| 决定出口 | Listener 的 `proxy` 指向一个选择组 | Listener 的 `rule` 引用接口专属的 `sub-rules`，按序首条命中，末尾有唯一默认目标 |
| 重建后恢复 | 恢复并验证当前实现拥有的标记、路由和最小 fw4 放行 | 恢复自有资源和逻辑接口状态，通知 OpenWrt 处理外部依赖，分别报告各层结果 |

所有 TUN Listener 保持 `auto-route: false`。[Spike 001](spikes/001-tun-runtime.md) 发现重建 TUN 可能使关联路由消失。仅有监听日志无法证明流量路径已恢复。原生模式中不接管外部策略，迁移规则见 [ADR-0005](adr/0005-canvas-and-openwrt.md)。

### 3.3 画布如何影响转发

```mermaid
flowchart TD
    UI["画布与属性栏"] -->|保存| Draft["接口草稿"]
    Draft -->|应用| Compiler["引用校验与规则编译"]
    Compiler -->|候选配置| Runtime["Mihomo 与 TUN"]
    Runtime -->|验证成功| Revision["记录生效版本"]
    Runtime -->|验证失败| Recovery["恢复上一版本"]
    Recovery -->|报告恢复结果| Status["接口运行状态"]
    Revision --> Status
```

画布使用稳定 ID 引用节点。后端从受保护的存储读取节点参数，生成确定性的内部名称和规则。移动图块或改变视口只更新布局。配置摘要未变时跳过引擎重载。停止状态下可以提交配置，启动后再报告运行结果。

## 4. 逻辑组件

### WebUI

React、TypeScript 和 Vite 构建 WebUI，使用 Tailwind CSS、Radix UI、Lucide、Zustand 和 React Flow。Go 在发布构建中嵌入静态资源。开发时使用 Vite 代理本地 API。界面遵循[设计规范](../DESIGN.md)。

### API

[OpenAPI 契约](../api/openapi.yaml) 描述现有的健康检查、系统信息、内核、接口、订阅和节点 API。后续增加画布草稿、校验、应用和版本状态时，同步维护契约及错误语义。监控和实时通道属于后续工作。

### Engine 协调器

协调器负责把期望状态落实到一个或多个 Engine。

- 决定接口落在 Shared Engine 还是 Dedicated Engine。
- 分配端口、设备、地址和必要的自有资源，检查全局冲突。
- 生成确定性的 Mihomo 配置并做静态校验。
- 启动、重载、重启、停止 Engine，并处理进程退出和故障恢复。
- 在重载后核对设备、恢复自有状态并做探测。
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

> **2026-12-18，r10**　下载服务在官方稳定版元数据与 SHA-256 校验后保留压缩归档。激活会校验本机架构并对所有运行中的原生引擎做静态检查，再逐一重启、核对 TUN 和 netifd，最后事务提交选择与上一版本。失败按逆序恢复。见[运维说明](operations.md)。

### 网络适配

管理 TUN 设备与 OpenWrt 逻辑接口的映射，通过 ubus 复核 netifd 状态。只对自有资源执行幂等创建、修复和清理，冲突时返回错误。alpha.2 的单来源路由与 fw4 放行保留在兼容路径。选择来源 IP 作为接口内部的规则时，必须能在 TUN 上看到未经源地址转换的客户端地址。

### 存储

SQLite 使用 `modernc.org/sqlite` 驱动。已存储的订阅和节点信息由后端管理。目标模型增加草稿、已提交策略版本和布局数据。运行目录与密钥限制访问权限。高频流量统计优先保留在内存，限制闪存写入。

### 监控与诊断

- 从 Mihomo API 获取连接、流量和代理状态。
- 采集每个虚拟接口的流量和错误计数。
- 提供连通性、DNS、路由、规则命中的诊断入口。
- 日志流与事件总线供 WebUI 实时展示。

> **2026-12-18，r13**　`internal/monitor` 已实现真实观测聚合：读取每接口 TUN 采样并保留 6 分钟 2 秒级明细与 24 小时分钟桶（仅内存），今日/累计字节低频持久化到既有 settings；`/api/v1/system/status` 在 Linux 读取 `/proc` 的 CPU、内存、负载和 uptime，并只读探测 ubus 的 tunflow handler 加载状态。缺失观测以 `null`/不可用呈现，`available:false` 不伪造 0。`internal/quality` 提供单 worker 串行延迟/测速任务、进度与取消、最近 200 条持久化终态历史；下载测速经隔离 Mihomo 节点代理最多读取 4 MiB / 15 秒，不改运行接口或策略。版本元数据由 `openwrt/Makefile` 与 CI 的 ldflags 注入 `main.version/packageRevision/webuiVersion/commit/buildTime`，`/api/v1/system/info` 与设置页共用。

## 5. 配置事务与协调

1. 读取草稿及基准版本，检查规则顺序、目标引用、冲突和作用范围。
2. 决定 Engine 归属，比较策略摘要，识别受影响的接口、Listener 和外部引用。
3. 在私有暂存目录生成候选配置并静态校验。保护当前与候选节点引用，阻止并发变更破坏回滚。
4. 对正在运行的接口受控加载候选配置，检查 Engine、TUN、所属网络资源和出口。仅恢复自有资源。共享实例的加载会影响整个进程，需要复核未修改的接口。
5. 成功后提交版本。若验证或持久化失败，恢复上一份配置并报告结果，保留草稿。重启后按最后成功提交的版本恢复。

协调器串行处理同一 Engine 的应用操作，禁止多个接口同时改写配置。保持未变动的 Listener 及外部引用稳定。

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
- OpenWrt procd 以 -auth 启动，admin 可写，viewer 只读。仅允许回环监听，通过 SSH 转发使用。写请求仍检查来源。
- 运行 TUN 和防火墙需要 root 权限，因此 API 不得默认暴露给 LAN 或 WAN。
- 密钥只出现在受保护的文件/存储中，日志和 API 响应必须脱敏。
- 禁止通过 shell 拼接执行外部命令；运行内核和探测程序都直接传参。
- 网络规则、配置文件和安装路径都必须做路径校验，防止目录穿越。

## 7. OpenWrt 集成

- 当前 x86_64 APK 使用 procd 管理服务，`/etc/config/tunflow` 保存服务配置，SQLite 保存业务配置。打包与卸载约定见 [OpenWrt 说明](../openwrt/README.md)。
- 原生模式需接入 netifd 和 ubus。即使逻辑接口可见，具体 LAN 的流量仍要由用户在 OpenWrt 上明确引入。不得改写无关网络配置或已有防火墙规则。
- 兼容模式仅接管指定来源的 IPv4 TCP。原生接口可选 UDP、IPv6 和独立 DNS，外部引流归 OpenWrt 管理。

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
- 原生逻辑接口与外部策略路由、firewall4、接口重建及多 LAN 引流的协同。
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
