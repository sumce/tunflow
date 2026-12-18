# ADR-0001：以 Runtime Engine 抽象支持共享与隔离两种形态

> 本文保留 2026-12-17 的决策记录。引擎与 DNS 决策继续有效。第 3、5 项及下文相关的路由归属由 [ADR-0005](0005-canvas-and-openwrt.md) 更新。原生模式下外部引流由 OpenWrt 管理，TunFlow 只恢复自有资源。

- 日期：2026-12-17
- 相关：[Spike 001](../spikes/001-tun-runtime.md)、[架构设计](../architecture.md)

## 背景

TunFlow 需要让每个接口拥有独立策略，同时能在必要时隔离 DNS。为了降低常驻资源占用，需要评估一个 Mihomo 进程承载多个 TUN 和每个接口各用一个进程的适用范围。

在 OpenWrt 25.12.6 x86_64 + Mihomo v1.19.35 上的实际验证发现：

- 单实例可以同时创建多个具名 TUN Listener，并分别配置 `proxy` 或 `rule` 子规则。
- 单实例可通过完整配置重载移除/恢复 Listener，不需要重启进程；未变化的 Listener 设备可以保留。
- Mihomo 的代理组、规则和 DNS 在单实例内是全局对象。TUN Listener 没有独立的上游 DNS 配置，因此单实例不能为不同接口提供不同 DNS。
- 多实例可以实现独立 DNS，但每个进程会产生固定的内存开销，测试中两个最小实例合计 RSS 约为单实例配置的两倍。
- TUN Listener 被重建时，外部手工维护的策略路由会消失，必须重新安装。

## 决策

1. TunFlow 的内部模型使用 **Runtime Engine** 表示一个 Mihomo 进程及其专属控制器、DNS 监听、配置目录和进程状态。虚拟接口不等于进程，也不等于 TUN 设备。
2. 支持两种 Engine 形态：
   - **Shared Engine（默认）**：一个 Engine 承载多个虚拟接口，每个接口对应一个具名 TUN Listener。适用于共享 DNS 策略、没有 hard isolation 要求的接口。
   - **Dedicated Engine**：一个 Engine 只承载一个虚拟接口。触发条件包括接口声明独立 DNS、显式选择隔离模式、需要与共享 Engine 不兼容的配置，或后续增加的其他隔离要求。
3. 所有由 TunFlow 管理的 TUN Listener 必须使用 `auto-route: false`。原决策将策略路由与防火墙集成集中在 TunFlow。原生模式按 [ADR-0005](0005-canvas-and-openwrt.md) 分工。
4. Shared Engine 中每个接口可继续使用 Listener 级 `proxy` 或 `rule` 子规则；规则内容仍由 TunFlow 生成在全局配置中。接口调度器不得把必须拥有不同 DNS 的接口放进同一个 Shared Engine。
5. 重载或重启后，协调器需要检查各接口的设备和转发状态。原决策要求统一重装路由，原生模式仅重装自有资源。监听日志无法证明数据路径已就绪。
6. Core Manager 的安装、激活、回滚以 Engine 为影响单位；Engine 重启由协调器编排，并在激活失败时回滚内核版本和路由配置。

## 影响

### 正面

- 默认路径资源效率高，并已被实际测试证明可行。
- 需要独立 DNS 或故障隔离时无需改变上层虚拟接口模型。
- 关闭 Mihomo 的自动路由可以避免多个接口争抢默认路由。
- 后续扩展多内核或外部 DNS 前端时，Engine 边界仍然适用。

### 负面与成本

- 调度器必须维护 Engine 归属、端口、设备、地址、路由表和 DNS 策略的分组关系。
- Shared Engine 每次热重载都可能重新加载全局代理组、规则和 DNS，存在连带影响；资源分配和变更影响评估比单接口进程更复杂。
- Dedicated Engine 的内存随接口数增长，需要在资源受限设备上设置明确预算和提示。
- 需要为每个 Engine 单独处理启动、健康检查、日志归集、崩溃恢复、控制端口和密钥。
- 当前没有 Mihomo 单 Listener 启停 API，接口启停需要通过 Engine 配置重载实现；实现层必须处理全局副作用和路由重装。

## 备选方案

### 只支持单实例

内存最优，但不能满足接口级独立 DNS 的要求。可以作为受限模式保留，但不能是完整产品唯一的运行时方案。

### 所有接口都使用独立实例

隔离模型简单、故障域清晰，但验证显示每接口固定内存成本较高，与默认降低开销的目标冲突，也失去共享 Engine 的优化路径。

### 由 TunFlow 自己实现每接口 DNS 前端

可以为单实例提供不同上游 DNS，但需要自行处理 fake-ip、规则与解析结果的关联、UDP/TCP DNS 代理和故障恢复，也会重复 Mihomo DNS 模块的能力。不在首期采用；未来若实现，可重新评估是否让更多接口进入 Shared Engine。

### 让每个 TUN Listener 使用 `auto-route`

多个 Listener 同时安装默认路由会造成路由归属冲突，TunFlow 也无法可靠地回滚单个接口。不采用。

## 后续工作

- 在 Shared Engine 中实现 Engine 级 DNS 策略分组，并在 API 中暴露接口的实际 Engine 归属。
- 为 Dedicated Engine 设置资源预算、调度阈值和用户可见提示。
- 验证真实 LAN 转发、nftables/fw4、fwmark 防回环、IPv6 和多 WAN 场景。
- 持续观察 Mihomo 后续版本是否提供 Listener 级 DNS 或更细粒度生命周期管理；若具备，可复审本 ADR。

## 证据

- [Spike 001：单实例多 TUN 运行时验证](../spikes/001-tun-runtime.md)
- Mihomo Listener 类型：<https://raw.githubusercontent.com/MetaCubeX/meta-docs/main/docs/config/inbound/index.en.md>
- TUN Listener 字段定义：<https://raw.githubusercontent.com/MetaCubeX/mihomo/Meta/listener/inbound/tun.go>
- DNS 与监听器加载流程：<https://raw.githubusercontent.com/MetaCubeX/mihomo/Meta/hub/executor/executor.go>
