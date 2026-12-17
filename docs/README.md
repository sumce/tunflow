# TunFlow 文档索引

| 文档 | 内容 |
| --- | --- |
| [架构设计](architecture.md) | 领域模型、Runtime Engine、组件职责、配置事务、安全模型与 OpenWrt 集成 |
| [领域模型](domain-model.md) | 虚拟接口、Engine、订阅、节点、链路、策略与拓扑的实体关系和校验规则 |
| [ADR-0001：Runtime Engine](adr/0001-runtime-engine.md) | Shared Engine 与 Dedicated Engine 的划分，以及接口级 DNS 的处理 |
| [ADR-0002：技术栈与单二进制交付](adr/0002-stack-and-delivery.md) | Go + React 技术栈、SQLite、WebUI 嵌入与交付方式 |
| [ADR-0003：内核自动更新](adr/0003-core-updates.md) | TunFlow 内置的 Mihomo 下载、校验、激活、回滚与存储策略 |
| [ADR-0004：单接口切换操作保护](adr/0004-interface-switch-transactions.md) | 节点 guard、请求解耦的失败恢复、候选先验证再提交与接口诊断边界 |
| [Spike 001：单实例多 TUN](spikes/001-tun-runtime.md) | OpenWrt 测试机上的运行时验证结果与限制 |
| [Spike 002：M0 基线验证](spikes/002-m0-baseline-smoke.md) | 本地、CI 与 OpenWrt 上的控制器/内嵌 WebUI/单二进制冒烟结果 |
| [Spike 003：Core 下载与校验](spikes/003-core-download-smoke.md) | M1.1-A/B 离线测试、宿主真实下载、取消/重启恢复与性能测量记录 |
| [开发指南](development.md) | 环境搭建、本地运行、构建、测试和贡献流程 |
| [快速开始](getting-started.md) | 从 OpenWrt APK 安装到指定设备实际通过代理上网的完整操作步骤 |
| [路线图](roadmap.md) | 从开发准备到打包加固的阶段计划 |
| [OpenAPI 契约](../api/openapi.yaml) | Controller REST API 契约 |
| [OpenWrt 打包说明](../openwrt/README.md) | procd/UCI 约定与 SDK 打包的当前状态 |
| [协作者与 AI Agent 指南](../AGENTS.md) | 架构约束、已验证事实、常用命令与跨代理协作流程 |

贡献前请阅读 [CONTRIBUTING](../CONTRIBUTING.md)。
