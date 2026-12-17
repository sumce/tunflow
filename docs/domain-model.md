# TunFlow 领域模型

> 状态：设计基线 v0.1  
> 关联：[架构设计](architecture.md)、[ADR-0001](adr/0001-runtime-engine.md)

本文档定义 TunFlow 的核心领域对象及其关系，用于指导存储模型、API、拓扑编辑器、配置生成器和测试。它不是最终的 Go 类型定义；实现时可以调整命名，但需要保持这里的不变量。

## 1. 聚合关系

```mermaid
erDiagram
  INTERFACE ||--o{ TRAFFIC_SELECTOR : binds
  INTERFACE }o--|| DNS_POLICY : uses
  INTERFACE }o--|| POLICY : uses
  INTERFACE }o--|| OUTBOUND : entry
  OUTBOUND ||--o{ PROXY_GROUP : contains
  OUTBOUND ||--o{ CHAIN : contains
  OUTBOUND }o--o{ NODE : references
  SUBSCRIPTION ||--o{ NODE : provides
  ENGINE ||--o{ INTERFACE : hosts
  ENGINE }o--|| CORE_VERSION : runs
  POLICY ||--o{ RULE : orders
  RULE }o--|| OUTBOUND : targets
```

`OUTBOUND` 是 Proxy Group、Chain 或单个 Node 的统称；`POLICY` 是接口内的有序规则集。

## 2. 主要实体

### Interface（虚拟接口）

用户管理的逻辑单位，拥有稳定 ID、名称、描述、启用状态和 Revision 归属。关键字段：

- `source selectors`：哪些流量属于该接口。
- `entry outbound`：默认出口（代理组、链路或节点）。
- `policy`：接口内的有序路由规则。
- `dns policy`：接口使用的 DNS 策略。
- `runtime preference`：Shared/Dedicated 偏好、隔离级别要求。
- `state`：期望状态与实际状态分离，实际状态包含 Engine 归属、TUN 设备和错误。

接口不是 Linux 设备；设备由调度器分配并记录在运行状态中。

### Traffic Selector（流量入口绑定）

描述如何把流量归属到某个接口。可组合的条件包括 LAN zone、入接口、来源 IP/CIDR、来源 MAC、本机 UID/进程（能力受平台限制）等。编译器将 selector 编译为 nftables 分类规则、mark 和策略路由规则。

约束：

- 同一个流量在分类层必须只能有一个确定的接口归属。
- selector 的优先级和重叠行为必须显式定义；不能依赖 nftables 插入顺序的偶然结果。
- 未匹配流量默认直连，不进入任何代理接口，除非用户显式启用捕获默认流量。

### Runtime Engine

一次 Mihomo 进程运行实例，包含运行目录、控制器端口与密钥、DNS 监听、所属核心版本和当前承载的接口。Engine 由协调器创建，用户通常不直接编辑；高级用户可以查看其归属和资源分配。

Engine 分配以 DNS 策略与隔离要求为核心约束：

- 同一 Shared Engine 中的接口必须共享 Engine 级 DNS 策略。
- 接口要求 Dedicated Engine 时单独分配。
- Engine 变更（接口迁移）必须作为配置事务处理，并重建旧/新 Engine 的路由。

### Core Version

由 Core Manager 下载并校验的 Mihomo 版本。记录版本、渠道、平台、大小、校验值、存储路径、激活状态和健康状态。Engine 引用一个已激活的 Core Version。内核更新不是普通接口配置变更，而是受控的 Engine 重启事务。

### Subscription（订阅）

代理订阅源，包含名称、URL、刷新策略、最近刷新结果、节点过滤器和解析状态。订阅地址、凭据等敏感信息属于机密，不得出现在普通日志或事件中。

### Node（节点）

一个代理节点的规范化定义，归属某个订阅，但通过稳定身份可以在更新后保持引用。节点名称是展示标签，不应单独作为跨订阅的全局身份。节点可被多个代理组或链路引用；删除仍被引用的节点必须失败或先生成迁移计划。

### Proxy Group（代理组）

一组出口的有序集合和选择策略，例如手动选择、URL 延迟测试、故障转移、负载均衡。代理组可以嵌套，但引用图必须无环。健康检查参数属于组或节点配置的一部分。

### Chain（链路）

链式代理的有序阶段集合。一个阶段可以引用节点、代理组或嵌套链路，但必须维持无环和清晰的入口/出口语义：

- 多级链路：多个阶段依次连接。
- 并行链路：多个独立链路被负载均衡或选择组引用。
- 多入口、统一出口：多个虚拟接口共享同一个出口链路或节点，通过引用共享而不是复制配置。

注意：Mihomo 的 relay 组、`dialer-proxy` 等具体编译方式必须在实现前做兼容性验证。领域模型允许的表达不应超过内核实际能稳定实现的能力。

### Rule / Policy（规则与策略）

接口内的有序匹配列表，每条规则包含匹配条件、目标 outbound 以及可选参数。匹配条件可以覆盖域名、IP/CIDR、端口、网络、进程和嗅探结果等内核支持的能力。策略必须至少有一条明确的兜底规则，避免隐式走错出口。

### DNS Policy

包含解析模式（如 fake-ip/redir-host）、上游解析器、fake-ip 过滤、hosts、解析器策略和缓存设置。**同一 Engine 只有一个 DNS Policy 实例**，这是 Shared/Dedicated 调度的基础约束。

### Revision（配置版本）

一次提交的期望状态快照。包含变更摘要、创建者、时间、关联配置和状态（已应用、失败、回滚等）。运行中的实际状态必须能关联到当前/上次成功 Revision。

### Topology（拓扑）

拓扑不是独立于领域对象的第二份配置源。它是接口、订阅节点、代理组、链路和规则引用关系的可视化投影。拓扑编辑器的操作最终修改领域对象和引用关系；后端必须做完整校验并以事务方式应用。

## 3. 不变量

1. 接口 ID、核心版本和 Revision 使用稳定 ID；显示名称可变。
2. 任何 outbound 引用必须存在，否则拒绝提交。
3. Proxy Group 与 Chain 的引用图必须是有向无环图。
4. 同一 Engine 内所有接口共享该 Engine 的 DNS 策略；不同 DNS 策略的接口不得进入同一 Shared Engine。
5. TUN 设备名、控制器地址/端口、DNS 监听地址/端口、路由表、规则优先级、fwmark 在每个 Engine 内及全局冲突域内唯一。
6. 所有接口策略必须有兜底规则和明确的未匹配流量行为。
7. 删除仍被引用的对象必须被阻止，或在一个事务里完成引用迁移。
8. 运行状态（实际 Engine、TUN 设备、进程状态、错误）不可由用户直接写入；它们只能由协调器根据观察结果更新。
9. 流量选择器必须互斥；重叠必须有显式优先级，且不能出现同一流量落入两个接口。
10. 运行中接口切换在提交新配置前必须保护旧节点和候选节点；并发订阅刷新或节点删除不得破坏失败回滚。

## 4. 校验与编译流程

1. **请求校验**：字段、引用、唯一性、无环、敏感信息合法性。
2. **策略分组**：确定每个接口的 DNS Policy 与 Engine 归属（Shared/Dedicated）。
3. **资源分配**：为 Engine 和接口分配 TUN 设备、表、规则、mark、端口和密钥；复用未变化的分配。
4. **编译**：生成 Mihomo Engine 配置、nftables 规则、策略路由和 DNS 监听配置。
5. **差异分析**：标注重启/重载范围、受影响 Engine、路由重装点和潜在流量中断。
6. **应用**：写入 staging，修改 Engine/网络，验证设备和路由，执行健康检查。
7. **提交/回滚**：成功写入 Revision 与实际状态；失败恢复到上一 Revision 及其运行时状态。

Engine 分配是编译流程中唯一可能需要反向影响调度的步骤；必要时应在应用前先做一次只读 plan 并展示给用户。

## 5. 待验证问题

- Mihomo 对链路阶段、嵌套组和 `dialer-proxy` 的精确组合限制，以及多入口共享出口时的编译方式。
- 能否在共享 Engine 内为不同接口提供不同 DNS（当前证据是不支持；若未来支持需复审实体约束和 ADR-0001）。
- 目标设备上按 UID/进程匹配流量的可用性和语义。
- 拓扑图变更如何稳定生成差异、避免无关 Listener 被重建。
- 订阅节点更新时，如何保持引用稳定并提供节点删除/替换的迁移预览。
