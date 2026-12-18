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
  <a href="docs/roadmap.md">路线图</a> ·
  <a href="docs/README.md">全部文档</a> ·
  <a href="LICENSE">MIT</a>
</p>

> **当前为 0.1.0-alpha.2 开发版。** 可以在 OpenWrt x86_64 上试用单设备代理、订阅和节点管理。当前 `/topology` 只展示静态示意图，拖线配置真实出口是接下来优先交付的功能。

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

| 能力 | alpha.2 现状 |
| --- | --- |
| 虚拟接口 | 单个接口，指定一个来源 IPv4，选择一个订阅节点、手动节点或手动 SOCKS5 出口。支持启停、重启、切换和失败恢复 |
| 流量范围 | 匹配指定来源的 IPv4 TCP，排除管理、本地网络和 TCP 53 等流量。UDP、IPv6 和 DNS 沿用原路径 |
| 订阅与节点 | 多个 HTTPS 订阅或本地 YAML，仅读取顶层 `proxies`。支持手动刷新、失败保留旧节点、跨订阅去重、来源筛选和 Mihomo 延迟检测 |
| 内核与诊断 | 下载并校验 Mihomo，准备运行时，分层检查进程、TUN、转发规则和出口连通性 |
| 尚未实现 | 可执行画布、OpenWrt 原生逻辑接口、同一接口多条分流规则、多接口并行、代理组和链式代理 |

**为什么现在还要填「测试设备」？** alpha.2 通过这个 IP 限定试用范围。当前创建的是 Linux TUN 设备，所以你能在 `ip addr` 和 LuCI「设备」中看到它。要在 LuCI「接口」中使用稳定的逻辑出口，还需接入 OpenWrt 的网络管理服务 netifd。两种模式的分工见 [ADR-0005](docs/adr/0005-canvas-and-openwrt.md)。

## 在 OpenWrt 试用

1. 使用 OpenWrt 25.12.x x86_64 测试环境。前往 [OpenWrt APK 构建记录](https://github.com/sumce/tunflow/actions/workflows/openwrt-apk.yml)，选择对应代码版本的成功构建，下载 `tunflow-openwrt-x86_64-apk`。按[安装指南](docs/getting-started.md)核对校验值并安装。
2. 管理 API **尚无认证**。保持 Controller 监听 `127.0.0.1:8080`，在管理电脑上用 SSH 端口转发访问。将示例主机名替换为路由器的管理地址。

   ```sh
   ssh -N -L 127.0.0.1:8080:127.0.0.1:8080 root@router.example.invalid
   ```

3. 打开 <http://127.0.0.1:8080>，在「内核管理」下载并准备 Mihomo。导入订阅或添加节点，检查延迟。
4. 选择一台非管理设备，在「虚拟接口」填写它的 IPv4 和出口并启动。按指南让该设备的流量经过这台 OpenWrt，提前记下原网关以便恢复。
5. 用该设备新建 IPv4 TCP 连接，核对出口地址与 TUN 计数。用第二台设备确认原路径未变。试用结束后停止接口，恢复测试设备的原网络设置。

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
