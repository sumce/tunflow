# ADR-0002：Go + React 技术栈与单二进制交付

- 状态：Accepted
- 日期：2026-12-17
- 相关：[架构设计](../architecture.md)

## 背景

TunFlow 需要原生运行在 OpenWrt 上，不依赖 OpenClash、Docker、Node.js 运行环境或外部数据库服务。管理面既要提供现代 WebUI，又要执行 TUN、策略路由、nftables 和进程管理，最终以 OpenWrt 原生软件包交付。

## 决策

前端：

- 使用 React + TypeScript + Vite。
- 样式使用 Tailwind CSS，基础交互组件使用 Radix UI，图标使用 Lucide。
- 网络编排使用 React Flow（`@xyflow/react`），图表使用 ECharts，客户端状态使用 Zustand。
- 开发时由 Vite dev server 提供页面并代理 `/api`；构建产物为纯静态资源。
- 界面支持深浅色和简体中文/英文；后续国际化实现可在不改变部署方式的前提下替换。

后端：

- 使用 Go + `net/http` + Chi，日志使用标准库结构化日志。
- 提供带版本的 REST API（`/api/v1`），以 OpenAPI 作为契约；实时通信使用 WebSocket/SSE。
- 数据持久化使用 SQLite，初始骨架采用可 `CGO_ENABLED=0` 构建的 `modernc.org/sqlite`。最终驱动的二进制大小和 OpenWrt 目标架构表现需要在首个打包里程碑复核。
- 配置保存、事务应用和回滚由 Controller 负责；SQLite 保存最小状态与历史，不使用外部数据库服务。
- 运行时依赖内核能力（Netlink、policy routing、nftables/firewall4），通过 UCI、ubus、netifd 与系统集成；服务由 procd 托管。

交付：

- WebUI 通过 Go `embed` 编入 `tunflow` 可执行文件，实现单二进制部署。嵌入通过 `embedweb` 构建标签开启，默认构建不需要 `web/dist` 存在。
- 开发模式可通过 `-web-dir` 从磁盘提供 WebUI，生产单二进制不依赖该目录。
- 运行时不在路由器上部署 Node.js，不需要 Docker，不需要外部数据库。
- 以 OpenWrt SDK 为目标打包链路，最终同时产出对应系统支持的 `.ipk` 或 `.apk`；打包细节见 `openwrt/README.md`。
- 模块路径为 `github.com/sumce/tunflow`，与正式仓库 <https://github.com/sumce/tunflow> 一致。

## 影响

### 正面

- 后端单二进制、静态链接友好，部署和升级路径简单。
- 前端技术选择适合拓扑编排和监控可视化。
- 单一 SQLite 文件和本地目录便于备份、回滚与离线部署。
- 路由与防火墙逻辑完全在 Go 中实现，可测试、可审计，不依赖 shell 脚本拼接。

### 负面与成本

- 嵌入 WebUI 与纯 Go SQLite 会增加二进制体积，需要在 OpenWrt 闪存/内存约束下实测。
- 前端构建需要 Node.js 工具链，因此 CI 必须先构建 WebUI，再以 `embedweb` 构建 Go 二进制。
- Shared Engine 的配置重载和 Dedicated Engine 的进程管理仍需要自行实现，Mihomo 的 API 只覆盖其中一部分。
- 以 OpenWrt SDK 构建时如何处理 WebUI 构建产物、Go 交叉编译与包格式，需要在打包里程碑中验证。

## 被否决或暂缓的方案

- **以 LuCI 作为主要前端**：不满足独立、现代化 WebUI 的目标；LuCI 只作为 OpenWrt 系统集成参考。
- **Node.js 后端**：会在路由器上引入额外运行时，部署和资源成本不符合约束。
- **Docker 部署**：不原生、资源开销大，也不适合 OpenWrt 测试与生产环境。
- **外部数据库**：违背单机、轻量和易备份目标。
- **所有业务配置直接放入 UCI**：复杂拓扑、规则引用和事务版本难以在 UCI 中安全建模。UCI 保留给服务级系统配置。

## 后续工作

- 在 OpenWrt SDK 中验证嵌入 WebUI 的构建流程和包格式。
- 评估纯 Go SQLite 驱动的体积、启动时间和并发表现；必要时复审驱动选择。
