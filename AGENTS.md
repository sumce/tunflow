# TunFlow 协作与 AI Agent 指南

本文件面向所有协作者，包括人类开发者和通过 ChatGPT 等工具接入的 AI 编程代理。开始修改前，请先阅读：

1. [README](README.md)
2. [架构设计](docs/architecture.md) 与 [领域模型](docs/domain-model.md)
3. [ADR-0001 Runtime Engine](docs/adr/0001-runtime-engine.md)、[ADR-0002 技术栈与交付](docs/adr/0002-stack-and-delivery.md)、[ADR-0003 内核更新](docs/adr/0003-core-updates.md)
4. [Spike 001：单实例多 TUN 验证](docs/spikes/001-tun-runtime.md)
5. 与改动相关的模块文档（如 [前端说明](web/README.md)、[OpenWrt 打包说明](openwrt/README.md)）

文档中的“已验证/未验证”“规划中/已实现”是重要的协作契约，不要为了让文档看起来完整而改动这些结论，除非有新的可复现验证记录。

## 当前状态

- 仓库：<https://github.com/sumce/tunflow>
- Go 模块：`github.com/sumce/tunflow`
- 阶段：**M0 开发基线（已完成）；M1.1-A（发布解析与 `/cores` 版本查询）与 M1.1-B（下载、压缩包校验、任务/工件与 `/cores` 下载交互）已实现**。Go Controller 骨架、SQLite 初始化与 core 表迁移、WebUI、单二进制嵌入、CI 工作流和 OpenWrt 打包骨架已就绪；本地与宿主 Windows 真实下载验证已完成，详见 [Spike 003](docs/spikes/003-core-download-smoke.md)。
- GitHub Actions 的 WebUI/Go/embedded-binary 三个 job 已在 M0 `main` 上通过（[run 50045193953](https://github.com/sumce/tunflow/actions/runs/50045193953)）；M1.1-B 的 CI（含 `npm test`、integration 与 `go test -race`）已在 PR #3 中通过；后续变更以最新 Actions 结果为准。OpenWrt SDK 打包和设备上的 procd 安装仍待验证，不能提前声称通过。
- 当前 API 包括 `GET /api/v1/health`、`GET /api/v1/system/info`、`GET /api/v1/core/releases/resolve`、`/api/v1/core/downloads`（创建/列表/单任务/取消）、`GET /api/v1/core/artifacts`。没有认证；写端点只接受本机回环且同源（或本机 Vite 开发源）的 JSON 请求；Controller 默认只监听 `127.0.0.1:8080`。
- 当前没有任何 TUN、策略路由、nftables 或 Mihomo 进程管理实现；内核只做到发布元数据解析、压缩包下载与 SHA-256/gzip 校验，**不执行下载的文件**，安装/激活/切换/回滚/自动更新与 Engine 生命周期仍未实现。
- 下一阶段是 **M1 其余部分**：单接口配置到流量、内核安装/激活/回滚、Engine 协调、策略路由与配置事务。详见 [路线图](docs/roadmap.md)。

## 不可违背的约束

- 管理单位是逻辑虚拟接口，不是全局代理配置。
- TUN Only，默认内核 Mihomo；不依赖 OpenClash。
- 路由器运行时不依赖 Node.js、Docker 或外部数据库；前端只在开发和构建时使用 Node.js。
- Mihomo 内核由 TunFlow 内部下载、校验、安装、开关和回滚，不依赖 OpenWrt 软件源的 `mihomo` 包；TunFlow 自身的升级仍走 OpenWrt 包管理。
- 默认 Shared Engine（一个 Mihomo 进程承载多个具名 TUN Listener）；需要接口级独立 DNS、强隔离或不兼容配置时使用 Dedicated Engine。
- 单 Mihomo 实例的 DNS 是全局的；不得在 UI、API 或文档中暗示 Shared Engine 支持接口级独立 DNS。
- 所有由 TunFlow 管理的 TUN Listener 使用 `auto-route: false`。TunFlow 是策略路由、路由表、规则优先级和防火墙的唯一所有者。
- TUN 设备被重建后外部策略路由会消失；每次重载/重启后必须重新安装并验证路由，不得只看 Mihomo 的 listening 日志。
- 配置变更以 Revision 为单位：校验 → 应用 → 健康检查 → 失败回滚。
- 敏感信息（测试机地址、账号、密码、SSH 密钥、订阅 URL、节点凭据、Token）绝不提交到仓库、日志、测试夹具、截图或 Issue/PR。测试示例使用 `example.invalid`、RFC 5737 地址等占位值。
- 外部命令直接传参，禁止通过 shell 字符串拼接；路径必须校验，日志与 API 响应必须脱敏。

## 已验证的运行时事实

来自 OpenWrt 25.12.6 x86_64 + Mihomo v1.19.35 的 Spike 001：

- 单实例可以同时创建多个具名 TUN Listener，并分别设置 `proxy` 或 `rule` 子规则。
- 可通过完整配置热重载增删 Listener，无需重启进程；未变化的 Listener 设备保留，测试中的在途连接未中断。
- Mihomo REST API 没有单 Listener 启停端点，重载是全局的。
- 单实例 DNS 是全局的；多实例可以实现接口级独立 DNS，但固定内存开销更大。
- 更改过的 TUN Listener 会被重建，其外部策略路由消失，必须由 TunFlow 重新安装。

重新验证这些结论或提出相反设计时，应在 `docs/spikes/` 新增可复现证据，并更新 ADR；不要只改实现和文档结论。

## 仓库职责

```text
cmd/tunflow/              Controller 入口（参数/env、SQLite、HTTP、优雅关闭）
internal/api/             版本化 REST 路由（health、system info、core releases/downloads/artifacts）
internal/server/          API + WebUI 组装、中间件、请求日志、恢复
internal/webui/           静态资源、SPA fallback、404 与安全规则
internal/storage/         SQLite 打开、迁移、settings、core 下载任务/工件与文件暂存/恢复
internal/core/            Mihomo 发布解析、下载/校验、下载任务管理（安装/激活/回滚规划中）
internal/interface/       [规划] 虚拟接口（package iface）
internal/network/         [规划] TUN、策略路由、nftables/fw4
internal/orchestration/   [规划] Engine 调度、配置事务
internal/routing/         [规划] 路由与规则
internal/subscription/    [规划] 订阅与节点
internal/monitor/         [规划] 监控与诊断
web/                      React + TypeScript + Vite WebUI；embed*.go 负责嵌入
api/openapi.yaml          OpenAPI 契约；新增或修改 API 必须同步
openwrt/                  打包草稿（未在 SDK 验证）；不要声称可直接构建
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
go test -race ./internal/core ./internal/storage ./internal/api ./internal/server
CGO_ENABLED=0 go build ./cmd/tunflow

# WebUI
cd web
npm ci
npm test
npm run lint
npm run typecheck
npm run build

# 嵌入 WebUI 的单二进制（需先构建 web/dist）
cd web && npm run build && cd ..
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
