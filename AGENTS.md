# TunFlow 协作与 AI Agent 指南

本文件面向所有协作者，包括人类开发者和通过 ChatGPT 等工具接入的 AI 编程代理。开始修改前，请先阅读：

1. [README](README.md)
2. [架构设计](docs/architecture.md) 与 [领域模型](docs/domain-model.md)
3. [ADR-0001 Runtime Engine](docs/adr/0001-runtime-engine.md)、[ADR-0002 技术栈与交付](docs/adr/0002-stack-and-delivery.md)、[ADR-0003 内核更新](docs/adr/0003-core-updates.md)、[ADR-0004 接口切换事务](docs/adr/0004-interface-switch-transactions.md)
4. [Spike 001：单实例多 TUN 验证](docs/spikes/001-tun-runtime.md)
5. [画布编排](docs/canvas.md)、[ADR-0005 画布与 OpenWrt 分工](docs/adr/0005-canvas-and-openwrt.md) 和 [界面设计规范](DESIGN.md)
6. 与改动相关的模块文档（如 [前端说明](web/README.md)、[OpenWrt 打包说明](openwrt/README.md)）

文档中的“已验证/未验证”“规划中/已实现”是重要的协作契约，不要为了让文档看起来完整而改动这些结论，除非有新的可复现验证记录。

## 当前状态

- 仓库：<https://github.com/sumce/tunflow>
- Go 模块：`github.com/sumce/tunflow`
- 当前阶段为 **0.1.0-alpha.2 r13**，在 r12 原生多接口、画布 P1–P3、共享或独立引擎、策略组、代理链、可选 DNS 与协议、定时订阅和内核切换之上，新增真实仪表盘（短期内存曲线 + 低频持久化累计/今日用量）、后台节点延迟/下载测速任务（单 worker、历史持久化、进度/取消）、节点质量 UI、完整构建版本信息和显式自动布局。运行边界见 [运维说明](docs/operations.md)。
- 订阅/节点：支持多个 HTTPS URL 或本地 YAML 订阅、手动刷新、失败保留上次有效节点、跨订阅自动去重并保留来源；提供手动节点、搜索/筛选、单节点真实 Mihomo 延迟检测；订阅原始 URL、凭据和节点协议配置不会通过 API/日志返回。
- 旧版单来源接口支持 `socks5` 与 `node` 两种出口模式；运行中切换会先验证候选引擎和策略，再提交数据库，并用 `node_guards` 保护新旧节点不被并发订阅刷新删除。切换与回滚运行在独立于 HTTP 请求的 context 中；回滚失败会明确返回 `rollback_failed`。TUN、策略路由与 fw4 边界保持不变，仍只处理一个 IPv4 TCP 来源。
- 接口诊断将内核进程、TUN、策略路由规则/表、nftables、firewall4、出口连通性和经出口的 HTTP 请求分开呈现；服务端检查通过不等于指定设备已完成真实验收。
- OpenWrt 0.1.0-alpha.1 APK 已由负责人完成实际安装验收；alpha.2 包由 CI 从当前 checkout 的前后端源码构建，安装/升级/卸载回归仍以负责人设备验证为准。不要提前声称 alpha.2 已在真机通过。
- OpenWrt 服务默认使用本机 Basic 认证和独立管理员、只读账号。命令行可选 -auth。保持回环与同源写保护，接口变更同步更新 api/openapi.yaml。
- 画布已接入真实策略模型。修改前请核对 [交互规范](docs/canvas-interactions.md)、[引擎隔离](docs/adr/0006-ports-and-isolation.md)、[运维验证](docs/spikes/009-operations.md) 和 [接口地址上报](docs/spikes/010-native-addresses.md)。
- R13 的测速默认只测单节点经真实代理的 HTTPS 下载，限制 4 MiB/15 秒且串行执行；不得把它描述成带宽聚合、整链吞吐或周期性自动大流量测速。仪表盘缺失的 CPU/内存/host 观测必须在 UI 显示不可用，不能以 0 代替。构建版本由 `openwrt/Makefile` 和 CI 的 ldflags 统一注入（`main.version/packageRevision/webuiVersion/commit/buildTime`）。

## 不可违背的约束

- 用户在画布上编辑每个虚拟接口的有序规则和唯一默认目标。表单与画布共用领域模型，连线直接编辑引用。保存草稿和调整布局不能改变运行策略。
- TUN Only，默认内核 Mihomo；不依赖 OpenClash。
- 路由器运行时不依赖 Node.js、Docker 或外部数据库；前端只在开发和构建时使用 Node.js。
- Mihomo 内核由 TunFlow 内部下载、校验、安装、开关和回滚，不依赖 OpenWrt 软件源的 `mihomo` 包；TunFlow 自身的升级仍走 OpenWrt 包管理。
- 默认 Shared Engine（一个 Mihomo 进程承载多个具名 TUN Listener）；需要接口级独立 DNS、强隔离或不兼容配置时使用 Dedicated Engine。
- 单 Mihomo 实例的 DNS 是全局的；不得在 UI、API 或文档中暗示 Shared Engine 支持接口级独立 DNS。
- 所有 TUN Listener 使用 `auto-route: false`。原生模式向 OpenWrt 提供稳定的 netifd 逻辑接口，用户在 OpenWrt 上选择引流。新接口无需测试设备，不改系统默认路由、DHCP 或外部防火墙策略。
- alpha.2 的旧单来源接口保留原范围和切换保护。显式迁移前保持兼容。策略应用按接口保护所有相关节点，错误不得静默改走直连。
- 重载后检查 TUN 和逻辑接口状态，恢复并验证自有资源，通知 OpenWrt 处理外部依赖。区分引擎运行、接口就绪、外部引流和客户端实际出口。
- 配置变更以 Revision 为单位：校验 → 应用 → 健康检查 → 失败回滚。
- 敏感信息（测试机地址、账号、密码、SSH 密钥、订阅 URL、节点凭据、Token）绝不提交到仓库、日志、测试夹具、截图或 Issue/PR。测试示例使用 `example.invalid`、RFC 5737 地址等占位值。
- 外部命令直接传参，禁止通过 shell 字符串拼接；路径必须校验，日志与 API 响应必须脱敏。

## 已验证的运行时事实

来自 OpenWrt 25.12.6 x86_64 + Mihomo v1.19.35 的 Spike 001：

- 单实例可以同时创建多个具名 TUN Listener，并分别设置 `proxy` 或 `rule` 子规则。
- 可通过完整配置热重载增删 Listener，无需重启进程；未变化的 Listener 设备保留，测试中的在途连接未中断。
- Mihomo REST API 没有单 Listener 启停端点，重载是全局的。
- 单实例 DNS 是全局的；多实例可以实现接口级独立 DNS，但固定内存开销更大。
- 实验中更改过的 TUN Listener 会被重建，其外部策略路由消失。恢复责任按 [ADR-0005](docs/adr/0005-canvas-and-openwrt.md) 区分自有和外部配置。

重新验证这些结论或提出相反设计时，应在 `docs/spikes/` 新增可复现证据，并更新 ADR；不要只改实现和文档结论。

## 仓库职责

```text
cmd/tunflow/              Controller 入口（参数/env、SQLite、HTTP、优雅关闭）
internal/api/             版本化 REST 路由（system、core、interfaces、subscriptions、nodes）
internal/server/          API + WebUI 组装、中间件、请求日志、恢复
internal/webui/           静态资源、SPA fallback、404 与安全规则
internal/storage/         SQLite 打开、迁移、settings、core 下载任务/工件与文件暂存/恢复
internal/core/            Mihomo 发布解析、下载/校验、下载任务管理（安装/激活/回滚规划中）
internal/interface/       单接口 TUN/SOCKS5 或节点出口、策略路由、节点保护、切换回滚、诊断与节点延迟探针（package iface）
internal/network/         [规划] TUN、策略路由、nftables/fw4
internal/orchestration/   [规划] 画布策略编排、Engine 调度和配置事务
internal/routing/         [规划] 接口内规则校验与编译
internal/subscription/    订阅解析/刷新、节点去重、来源与手动节点存储
internal/monitor/         仪表盘真实观测：内存流量聚合、低频用量持久化、host/系统状态与事件环
internal/quality/         节点延迟/下载测速后台任务、串行 worker、进度/取消与有界持久化历史
web/                      React + TypeScript + Vite WebUI；embed*.go 负责嵌入
api/openapi.yaml          OpenAPI 契约；新增或修改 API 必须同步
openwrt/                  OpenWrt x86_64 APK 包定义、procd/UCI 与卸载清理
docs/                     架构、ADR、验证报告、开发、路线图、领域模型
tests/                    集成测试计划、验收清单与离线集成测试；单测在各包内
```

## 常用命令

```sh
# Go 检查
gofmt -l cmd internal tests web
go vet ./...
go test ./...
# 竞态检测（需要 CGO 工具链，在 Linux/CI/WSL 运行）
go test -race ./internal/core ./internal/storage ./internal/api ./internal/server ./internal/subscription ./internal/interface ./internal/operations ./internal/routing ./internal/monitor ./internal/quality
CGO_ENABLED=0 go build ./cmd/tunflow

# WebUI
cd web
npm ci
npm test
npm run lint
npm run typecheck
npm run build
cd ..

# 嵌入 WebUI 的单二进制（需先构建 web/dist）
go build -tags embedweb -o bin/tunflow ./cmd/tunflow

# 交叉编译（OpenWrt 目标）
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -tags embedweb -o bin/tunflow-linux-amd64 ./cmd/tunflow
```

- Windows PowerShell 禁止 `.ps1` 时使用 `npm.cmd`。
- `npm run lint` 当前使用 oxlint，不是 ESLint。
- 单元测试不得依赖外网、测试机或固定端口。
- 当前 `-tags embedweb` 需要 `web/dist/index.html` 存在；未构建前端时默认构建不嵌入 WebUI。

## 修改流程

1. 先确认改动属于哪个里程碑和模块，阅读对应 ADR/文档。
2. 新增或修改 API 时，同步更新 `api/openapi.yaml` 与测试。
3. 涉及架构取舍时写/改 ADR；涉及实测结论时写/改 `docs/spikes/`；阶段范围变化同步路线图。
4. 保持配置生成确定性；避免无意义重载和无关 TUN Listener 重建。
5. 运行上面相关命令，并在提交/PR 中说明已验证与未验证项。
6. 与另一个协作者并行工作时，尽量保持改动范围集中；遇到共享文件冲突先沟通，不要用强制推送覆盖远端历史。

## 当前禁止事项

- 不要把规划中的功能写成已实现，或把 mock 数据放入运行界面。
- 不要在未验证的情况下宣称 OpenWrt SDK 构建、GitHub Actions 或真机安装已通过。
- 不要在路由器上引入 Node.js、Docker、外部数据库，或把 `mihomo` 加为软件包依赖。
- 不要绕过引擎调度与事务流程，直接改写运行中的 Mihomo 配置/路由。
- 不要提交测试环境地址、凭据、密钥、真实订阅或流量抓包。
