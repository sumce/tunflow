# Spike 001：单 Mihomo 实例多 TUN 运行时验证

> 状态：完成  
> 日期：2026-12-17  
> 结论摘要：共享 Engine（单实例 + 多 TUN Listener）与 Dedicated Engine（每接口独立实例）两条路径均可行；共享 Engine 无法提供接口级独立 DNS。

## 1. 验证目标

回答「多个 TUN 虚拟接口使用单个 Mihomo 实例还是多个实例」这个架构问题，重点观察：

- 单实例能否同时创建、运行多个 TUN Listener。
- 每个 Listener 能否有独立代理出口和规则。
- 能否在不重启进程的情况下单独移除/恢复 Listener。
- 在途流量在重载时的表现。
- 单实例和多实例下接口级 DNS 隔离能力。
- 对 TunFlow 路由/防火墙管理的影响。

本轮只验证运行时机制，不涉及真实订阅、代理节点性能、nftables/firewall4 生产集成和 ARM64。

## 2. 测试环境

| 项目 | 值 |
| --- | --- |
| 系统 | OpenWrt 25.12.6 x86_64 |
| 内核 | Linux 6.12.112 |
| 硬件 | VMware 虚拟机，4 vCPU，8 GiB RAM |
| 根文件系统 | overlay 约 86 MiB |
| 代理内核 | Mihomo Meta v1.19.35 linux amd64，with_gvisor |
| 内核来源 | 官方 GitHub Release `mihomo-linux-amd64-compatible-v1.19.35.gz` |
| 测试文件位置 | `/tmp`（tmpfs），测试后删除 |

为测试临时安装的 OpenWrt 包：`kmod-tun`、`ip-full`、`curl`、`tcpdump-mini`、`bind-dig`。Mihomo 二进制放在 `/tmp` 下运行，未安装为 procd 服务。测试没有修改 `/etc/config/network` 或 `/etc/config/firewall`。

> 本轮使用在本机绑定不同源地址的 curl/dig 模拟不同接口的来源，没有验证真实 LAN 转发客户端和 nftables/fw4 入口分类，后者纳入后续集成测试。

## 3. 单实例多 TUN 配置

核心配置如下（测试用 `REJECT`/`DIRECT` 区分两个 Listener 的出口）：

```yaml
listeners:
  - name: tf-a
    type: tun
    device: tfa0
    stack: mips
    auto-route: false
    auto-detect-interface: false
    inet4-address:
      - 198.18.0.1/30
    mtu: 1500
    proxy: TF-A
  - name: tf-b
    type: tun
    device: tfb0
    stack: mips
    auto-route: false
    auto-detect-interface: false
    inet4-address:
      - 198.18.1.1/30
    mtu: 1500
    proxy: TF-B

proxy-groups:
  - name: TF-A
    type: select
    proxies: [REJECT]
  - name: TF-B
    type: select
    proxies: [DIRECT]
```

策略路由由测试脚本手工安装，TunFlow 正式实现中将由 Network Manager 统一管理：

- 源 A → 路由表 2001 → `default dev tfa0`
- 源 B → 路由表 2002 → `default dev tfb0`

## 4. 结果

### 4.1 多 TUN Listener 共存

Mihomo 启动日志同时出现：

```text
Tun[tf-a] proxy listening at: tfa0([198.18.0.1/30],[]), mtu: 1500, auto route: false, auto redir: false, ip stack: Mips, dns mode:
Tun[tf-b] proxy listening at: tfb0([198.18.1.1/30],[]), mtu: 1500, auto route: false, auto redir: false, ip stack: Mips, dns mode:
```

`ip -br link` 显示 `tfa0`、`tfb0` 均为 `UP,LOWER_UP`，且各自带有地址。结论：**一个 Mihomo 进程可以承载多个具名 TUN Listener**。

### 4.2 每个 Listener 独立的出口策略

源 A 的流量进入 `tfa0`，源 B 进入 `tfb0`：

| 流量 | Listener | 结果 |
| --- | --- | --- |
| 源 A 访问 HTTPS 目标 | `tf-a` → `TF-A[REJECT]` | 连接失败 |
| 源 B 访问相同目标 | `tf-b` → `TF-B[DIRECT]` | HTTP 200 |

Mihomo 日志确认了不同 Listener 的出口选择：

```text
[TCP] <sourceA> --> 104.237.62.213:443 using TF-A[REJECT]
[TCP] <sourceB> --> 104.237.62.213:443 using TF-B[DIRECT]
```

两个 TUN 接口的 RX/TX 计数都在测试后增长，说明流量确实经过对应设备。结论：**Listener 级独立出口可用**。

### 4.3 Listener 级子规则

把 Listener 的 `proxy` 改为 `rule`，并在全局 `sub-rules` 中定义不同的规则集：

```yaml
sub-rules:
  tf-a-rules:
    - IP-CIDR,104.237.62.213/32,DIRECT,no-resolve
    - MATCH,REJECT
  tf-b-rules:
    - MATCH,DIRECT
```

验证结果：

- `tf-a-rules`：允许的目标返回 200，其他目标被拒绝。
- `tf-b-rules`：两个目标都返回 200。

关键日志：

```text
[TCP] <sourceA> --> api64.ipify.org:443 match IPCIDR(104.237.62.213/32) using DIRECT
[TCP] <sourceA> --> 36.152.44.93:443 match Match using REJECT
[TCP] <sourceB> --> api64.ipify.org:443 match Match using DIRECT
[TCP] <sourceB> --> 36.152.44.93:443 match Match using DIRECT
```

结论：**同一实例内，每个 Listener 可以通过 `rule` 使用独立子规则；规则仍定义在全局配置中。**

### 4.4 热重载移除一个 Listener

通过 `PUT /configs` 提交只包含 `tf-b` 的新配置：

- 返回 HTTP 204。
- `tfa0` 被删除，`tfb0` 保持存在，设备 ifindex 不变。
- 通过 `tfb0` 的一个限速下载在重载前后持续运行，并在 20 秒超时限制下传输了 496,892 字节，退出码 28 属于测试的预期超时。
- 重新加载双 Listener 配置后 `tfa0` 恢复，`tfb0` ifindex 仍未变化。

日志中没有出现进程重启，只是执行了完整配置重载。结论：

- **不需要重启 Mihomo 进程即可移除/恢复某个 Listener。**
- 但 Mihomo REST API 没有单 Listener 启停端点，必须通过整体配置重载完成。
- 未被修改的 Listener 会保留设备，且在途连接可通过一次配置重载继续。

### 4.5 重载会重建更改过的 TUN，并使其路由丢失

当把两个 Listener 都改为带 `dns-hijack` 和 Listener 级 `rule` 的配置后，两个 TUN 设备的 ifindex 都发生变化，说明被重建。重新检查发现：

```text
ip rule:     保留源 A/源 B 两条规则
table 2001:  空
table 2002:  空
route get:   源 A/源 B 都回落到 br-lan 主路由
```

TunFlow 手工添加的 `default dev tfa0/tfb0` 路由随设备删除而消失；重新安装后流量才恢复走 TUN。结论：

- **TunFlow 必须在每次 Engine 配置重载或进程重启后重新安装、校验策略路由。**
- 只检查 Mihomo 日志中的 “listening at” 不足以判断数据路径已恢复。
- 路由缺失时流量会走主路由直接出去，存在静默绕过的风险；健康检查需要验证“流量确实进入目标 TUN”。

### 4.6 DNS：单实例是全局解析器

单实例配置中只存在一份全局 `dns` 配置。为两个 TUN Listener 加上：

```yaml
dns-hijack:
  - any:53
  - tcp://any:53
```

并通过源 A、源 B 发送 DNS 查询（先修复并确认策略路由）：

- 源 A 经 `tfa0` 的 UDP/TCP 查询与源 B 经 `tfb0` 的 UDP 查询都能返回解析结果。
- 两个 Listener 得到相同的解析结果。
- Mihomo 的 Listener 配置字段只有 `dns-mode` 和 `dns-hijack`，没有单 Listener 的上游 DNS 列表；配置加载代码也只构造一个全局 DNS 解析器。

证据来源：

- TUN Listener 选项定义：<https://raw.githubusercontent.com/MetaCubeX/mihomo/Meta/listener/inbound/tun.go>
- 全局 DNS 配置加载：<https://raw.githubusercontent.com/MetaCubeX/mihomo/Meta/hub/executor/executor.go>

结论：**单实例可以按 Listener 劫持 DNS，但不能为不同 Listener 配置不同的 DNS 解析上游；单实例内 DNS 策略是共享的。**

### 4.7 DNS：多实例可以独立解析

同时启动两个 Mihomo 进程，每个进程一个 TUN Listener：

- 实例 A：设备 `tfa0`，控制器 `127.0.0.1:19091`，DNS 监听 `127.0.0.1:15351`，上游为本地测试 DNS（对 `tf.test` 返回 `198.51.100.11`）。
- 实例 B：设备 `tfb0`，控制器 `127.0.0.1:19092`，DNS 监听 `127.0.0.1:15352`，上游为另一个本地测试 DNS（对同一域名返回 `198.51.100.22`）。

结果：

| 查询路径 | 解析结果 |
| --- | --- |
| 实例 A 的 DNS 端口 | `198.51.100.11` |
| 实例 B 的 DNS 端口 | `198.51.100.22` |
| 源 A → `tfa0`（劫持后使用实例 A DNS） | `198.51.100.11` |
| 源 B → `tfb0`（劫持后使用实例 B DNS） | `198.51.100.22` |

结论：**Dedicated Engine（每接口独立 Mihomo 实例）可以实现接口级独立 DNS。**

### 4.8 内存占用观察

| 形态 | 配置 | VmRSS |
| --- | --- | --- |
| 单实例 + 2 个 TUN Listener | 含代理组、子规则、全局 DNS | 45,944 KiB |
| 实例 A + 实例 B（各 1 个 TUN） | 更简单的双进程配置 | 42,520 + 43,012 = 85,532 KiB |

两个实例的配置与单实例并不完全相同，因此这不是严格基准测试，只能说明：**每增加一个独立 Mihomo 进程会带来数万 KiB 级别的固定内存开销，按接口隔离的成本随接口数线性增长。** 资源受限设备上需要按接口数和功能脚本继续压力测试。

## 5. 结论

1. 单 Mihomo 实例 + 多具名 TUN Listener 在 Linux/OpenWrt 上可以工作，支持每个 Listener 的出口和子规则隔离。
2. 单实例可通过配置热重载增加/移除 Listener，无需重启进程；未被修改的 Listener 设备可以保留，在途连接在本次测试中未中断。
3. 单实例的规则、代理组和 DNS 是全局对象；重载可能重建改动过的 TUN 并清除外部策略路由。
4. 单实例不能提供接口级独立 DNS；多实例可以，且内存占用近似随实例数增长。
5. TunFlow 应采用 **Engine 抽象**：默认使用 Shared Engine，需要独立 DNS 或强隔离的接口使用 Dedicated Engine。TunFlow 必须始终拥有并重新验证策略路由，Mihomo 的 `auto-route` 不参与。

这些结论对应 [ADR-0001：运行时 Engine 架构](../adr/0001-runtime-engine.md)。

## 6. 后续验证

- 真实 LAN 客户端经 firewall4 分类后进入不同 TUN 的完整链路。
- nftables 与 fw4 共存、fwmark 防回环、UDP/QUIC/ICMP、IPv6。
- fake-ip 模式和多代理节点、订阅、代理链下的稳定性。
- 多次重载和长时间运行时的 selector 状态保持、文件描述符、内存和连接泄漏。
- 在资源受限的 ARM64 设备上的多实例预算与调度阈值。
- 内核自动更新后的 Engine 重启、路由恢复和回滚流程。

## 7. 清理

验证结束后已停止所有 Mihomo 与临时 dnsmasq 进程，删除创建的 TUN、策略规则、路由表、测试地址别名和 `/tmp/tunflow-spike` 目录；`/etc/config/network` 和 `/etc/config/firewall` 校验值保持不变。为测试安装的 OpenWrt 依赖保留在测试机上，Mihomo 二进制未做持久化安装。
