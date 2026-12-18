<p align="center">
  <img src="docs/assets/TunFlow.svg" alt="TunFlow" width="112" height="112">
</p>

<h1 align="center">TunFlow</h1>

<p align="center">
  为 OpenWrt 创建虚拟出口，在画布上编排每个接口的流量策略。<br>
  A visual policy editor for TUN interfaces on OpenWrt, powered by Mihomo.
</p>

<p align="center">
  <a href="docs/getting-started.md">试用指南</a> ·
  <a href="docs/canvas.md">画布编排</a> ·
  <a href="docs/canvas-interactions.md">画布交互设计</a> ·
  <a href="docs/roadmap.md">路线图</a> ·
  <a href="docs/README.md">全部文档</a> ·
  <a href="LICENSE">MIT</a>
</p>

> **[v0.0.1 首个公开体验版](https://github.com/sumce/tunflow/releases/tag/v0.0.1)**　支持多接口画布、代理组与多跳代理链、流量仪表盘和节点质量检测。接口卡片内可调整规则优先级，代理链卡片内可插入中继。此前在 OpenWrt QEMU 上验证了[多接口转发](docs/spikes/005-canvas.md)和[策略回滚与入口分流](docs/spikes/006-canvas-paths.md)。
>
> **已安装开发包的用户请注意**　公开版本从 `0.0.1` 开始编号。APK 将 `0.0.1-r1` 排在 `0.1.0_alpha2-r13` 之前。现有测试环境建议保留原包，切换前请阅读[备份与回退说明](docs/operations.md#安装包升级与回退)。

> **试用前请阅读[入口离线保护](docs/operations.md#原生接口离线时阻断)。** 核心切换会重建 TUN。入口若缺少明确阻断，外部路由可能继续查找主表。已完成[双架构安装和升级回退测试](docs/spikes/009-operations.md#r11-安装包验收)。高频短连接仍观察到[快速重连超时](docs/spikes/009-operations.md#同一源端口快速重连)。

## 设计目标 · 一个 LAN，多个出口

假设你想让办公室的电脑走香港节点，电视走美国节点，其他设备沿用办公室的默认出口。访客网络继续使用原来的路由。

在 **TunFlow 画布** 上创建虚拟接口 `office`，把规则连到各自的出口节点。准备好以后，在 **OpenWrt** 中选择哪些流量送入 `office`。下图按流量经过的顺序展示这份配置，地址仅用于举例。

```mermaid
flowchart TD
    R["OpenWrt 转发策略"] -->|办公室| I["虚拟接口 office"]
    R -->|访客网络| V["原有网络路径"]
    I --> P["按顺序匹配接口规则"]
    P -->|来源 192.0.2.10| H["香港节点"]
    P -->|来源 192.0.2.20| U["美国节点"]
    P -->|其余进入 office 的流量| D["默认节点"]
```

以后只想让电脑改走美国节点，重连电脑这条规则的出口并点击「应用」即可。电视和默认出口保持原配置，OpenWrt 也无需重新选择接口。**接口决定策略的作用范围，连线决定匹配后的去向。**

按这个设计，新接口无需绑定测试设备。只接一个默认出口，就能让送入接口的流量共用一个节点。需要分流时再逐条添加例外。多个接口也能复用同一节点。详见[画布交互与验收场景](docs/canvas.md)。

## 今天能用什么

| 能力 | 当前开发分支 |
| --- | --- |
| 虚拟接口 | 多个具名 TUN，共享 Mihomo，按序匹配来源或目的 IPv4/CIDR、域名和目的 GeoIP，每个接口有一个默认目标 |
| 画布 | 右键与触屏菜单、直角连线、撤销、子图、模板、集合、属性编辑、优先级、草稿、校验、应用与失败恢复 |
| 流量范围 | 原生接口只处理 OpenWrt 送入的流量。旧单来源 IPv4 TCP 与手动 SOCKS5 保持原范围 |
| 订阅与节点 | 多个 HTTPS 订阅或本地 YAML，仅读取顶层 `proxies`。支持手动或按来源定时刷新、失败退避和保留旧节点、跨订阅去重、来源筛选和 Mihomo 延迟检测 |
| 仪表盘与质量 | 真实上传/下载速率、今日/累计流量（低频持久化）、连接数、接口卡片、CPU/内存/uptime、Mihomo/netifd 状态和可操作事件；后台串行节点延迟/下载测速，支持进度、取消、失败原因、历史与排序。下载测速需显式触发，单节点上限 4 MiB、15 秒 |
| 内核与诊断 | 校验、激活、回退、可选自动更新，出口 IP 与地区探测，接口收发曲线、连接和当前命中统计。见[运维指南](docs/operations.md) |
| 出口 | 节点、手选或自动调度组、多跳代理链、直连、阻断。沿用原路需要[在 OpenWrt 入口排除](docs/canvas.md#沿用-openwrt-原路) |
| 依赖 | 目的 GeoIP 需要管理员提供地区网段文件。共享引擎共用 DNS，独立 DNS 使用独立引擎，LAN 引流由 OpenWrt 管理 |

原生接口通过 netifd 的 `tunflow` 协议向 LuCI [上报实际 TUN 地址](docs/spikes/010-native-addresses.md)。首次安装时，若 netifd 还没有加载协议，则保留兼容模式，待路由器重启、接口启动后自动迁移。名称与设备映射固定，停止保留映射，删除接口时清理自有配置。请先处理未提交的网络配置，避免 UCI 冲突。参见 [ADR-0005](docs/adr/0005-canvas-and-openwrt.md)。

## 在 OpenWrt 试用

1. 使用 OpenWrt 25.12.6 测试环境。运行 `cat /etc/apk/arch`，从 [v0.0.1 下载页](https://github.com/sumce/tunflow/releases/tag/v0.0.1) 选择 `x86_64` 或 `aarch64_generic` 的 APK 和 `SHA256SUMS`，按[安装指南](openwrt/README.md#安装)核对校验值并安装。
2. OpenWrt 服务默认要求登录，在路由器的私密 SSH 终端读取 `/srv/tunflow/access.json`，使用 `admin` 管理或 `viewer` 只读。保持 Controller 监听 `127.0.0.1:8080`，在管理电脑上用 SSH 端口转发访问。将示例主机名替换为路由器的管理地址。

   ```sh
   ssh -N -L 127.0.0.1:8080:127.0.0.1:8080 root@router.example.invalid
   ```

3. 打开 <http://127.0.0.1:8080>，在「内核管理」下载并准备 Mihomo。导入订阅或添加节点，检查延迟。
4. 打开「网络编排」，新建接口并设置默认出口。按需添加规则，校验并应用，随后启动。选中接口可查看逻辑名和 TUN 设备名。
5. 在 OpenWrt 中为测试来源选择该出口并允许必要转发。先只选 IPv4 TCP，排除管理流量、DNS、本地网络和代理自身连接。按来源匹配时保留原始客户端 IP，避免在进入 TUN 前做 SNAT。验证客户端实际出口和未选中设备的路径，停止前先撤销外部引流。

服务端「检测连接」通过只能说明路由器侧的检查结果。实际出口以客户端请求为准。升级、卸载与故障排查见[完整试用指南](docs/getting-started.md)。

## 本地运行

Go Controller 使用 SQLite 保存配置，发布构建把 React WebUI 嵌入同一个二进制。TunFlow 采用 TUN Only 模式，独立下载和校验 Mihomo，运行时无需 OpenClash、Node.js、Docker 或外部数据库。

准备 Go 1.27.5 或更高版本、Node.js 24+ 和 npm。在所需分支的仓库根目录启动后端。

```sh
go run ./cmd/tunflow
```

另开终端启动前端。

```sh
cd web
npm ci
npm run dev
```

访问 <http://localhost:5173>。Vite 把 `/api` 转发给本机 Controller。普通开发机可调试页面和 API，真实转发需要支持 TUN 和相关网络组件的隔离测试环境。

## 参与开发

- [近期交付和验收标准](docs/roadmap.md) · [画布编排](docs/canvas.md) · [界面设计规范](DESIGN.md)
- [架构设计](docs/architecture.md) · [领域模型](docs/domain-model.md) · [OpenAPI](api/openapi.yaml)
- [开发指南](docs/development.md) · [OpenWrt 打包](openwrt/README.md) · [贡献指南](CONTRIBUTING.md)

TunFlow 使用 [MIT 许可证](LICENSE)。
