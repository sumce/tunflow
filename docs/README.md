# TunFlow 文档

## 使用 TunFlow

- [运行管理与恢复](operations.md)说明登录、更新计划、诊断、升级和回退。[隔离验证记录](spikes/009-operations.md)列出已执行的测试。

- [试用指南](getting-started.md)从下载 APK 开始，带你用一台非管理设备验证 alpha.2 的单来源代理、切换出口和恢复原路径。
- [安装包与服务管理](../openwrt/README.md)说明 OpenWrt 依赖、procd、UCI、升级和卸载保留的数据。

## 理解下一次交付

| 想了解的问题 | 从这里开始 |
| --- | --- |
| 同一接口中怎样让不同设备走不同节点？ | [画布编排与最小验收](canvas.md) |
| 右键删除会影响哪些连接？端口如何吸附？子图怎样复用？ | [画布交互设计与验收用例](canvas-interactions.md) |
| 为什么创建接口不应要求测试设备，谁选择 LAN 出口？ | [ADR-0005 画布与 OpenWrt 分工](adr/0005-canvas-and-openwrt.md) |
| 编辑器的布局、主题和移动端如何处理？ | [界面设计规范](../DESIGN.md) |
| 先交付什么，哪些能力还在规划？ | [路线图](roadmap.md) |

## 开发与维护

- [架构设计](architecture.md) · [领域模型](domain-model.md) · [OpenAPI 契约](../api/openapi.yaml)
- [开发指南](development.md) · [WebUI](../web/README.md) · [测试说明](../tests/README.md)
- [贡献流程](../CONTRIBUTING.md) · [协作与 AI Agent 指南](../AGENTS.md)

## 架构决策

| 决策 | 覆盖范围 |
| --- | --- |
| [ADR-0001 运行引擎](adr/0001-runtime-engine.md) | 共享与独立实例、DNS 隔离。路由归属按 ADR-0005 更新 |
| [ADR-0002 技术栈与交付](adr/0002-stack-and-delivery.md) | Go、React、SQLite 和单二进制交付 |
| [ADR-0003 内核更新](adr/0003-core-updates.md) | 下载、校验、激活、回滚与存储设计 |
| [ADR-0004 接口切换事务](adr/0004-interface-switch-transactions.md) | 节点引用保护、候选预检、失败恢复与诊断 |
| [ADR-0005 画布与 OpenWrt 分工](adr/0005-canvas-and-openwrt.md) | 入口选择、接口内策略、设备重建与旧版兼容 |

## 实验记录

每份记录仅覆盖其列出的构建、环境和测试范围。

| 记录 | 验证内容 |
| --- | --- |
| [Spike 001](spikes/001-tun-runtime.md) | Mihomo 多 TUN Listener、独立子规则与共享 DNS 的限制 |
| [Spike 002](spikes/002-m0-baseline-smoke.md) | Controller、内嵌 WebUI 和单二进制启动 |
| [Spike 003](spikes/003-core-download-smoke.md) | 内核下载、校验、取消和中断恢复 |
| [Spike 004](spikes/004-interface-switch.md) | OpenWrt 虚拟机中切换出口、重启与流量保护 |
| [Spike 005](spikes/005-canvas.md) | 画布改接、原生多接口转发与失败回滚 |
| [Spike 006](spikes/006-canvas-paths.md) | 代理组、链式出口、域名分流与拖动稳定性 |
| [Spike 011](spikes/011-r13-dashboard-quality.md) | R13 仪表盘真实数据、节点延迟/下载测速任务、版本注入与 r12→r13 更新 |
