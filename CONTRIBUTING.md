# 参与 TunFlow 开发

TunFlow 是面向 OpenWrt 的虚拟接口与画布编排工具。转发变更可能影响局域网连接，提交时请说明如何验证和恢复。

在开始之前，请先阅读：

- [README](README.md)：项目定位、当前状态与快速开始。
- [架构设计](docs/architecture.md) 与 [ADR](docs/adr/)：运行时 Engine、技术栈与内核更新等关键决策。
- [开发指南](docs/development.md)：环境要求、启动方式、测试与 OpenWrt 调试安全注意事项。
- [路线图](docs/roadmap.md)、[画布编排](docs/canvas.md)与[设计规范](DESIGN.md)说明下一次交付的范围、交互和验收方式。

## 1. 开发流程

1. **先讨论或认领**：较大的功能、架构调整或跨模块改动，先通过 issue 或团队任务说明目标、范围与验收方式，再开始实现。涉及架构决策的变更需要新增或修订 `docs/adr/` 中的 ADR。
2. 默认从 `main` 建立工作分支。依赖尚未合并的功能时，基于包含该功能的分支开发并将 PR 指向对应基线，避免夹带无关变更。分支名可用 `feat/<topic>`、`fix/<topic>`、`docs/<topic>`。
3. **小步提交、保持可构建**：每个提交尽量聚焦一个逻辑变更；不要提交无法构建或测试失败的中间状态。
4. **同步文档与代码**：改变行为、参数、环境变量、API 或构建方式时，同步更新 [README](README.md)、[docs/development.md](docs/development.md)、[api/openapi.yaml](api/openapi.yaml) 等相关文档。
5. **提交 Pull Request**：说明改了什么、为什么改、如何验证、风险与回滚方式。等待评审通过后再合并；不要绕过 CI 或评审。

> alpha.2 已实现单来源 TUN、订阅和节点管理。可执行画布与 OpenWrt 原生逻辑接口属于 P0 目标。涉及路由归属时请遵循 [ADR-0005](docs/adr/0005-canvas-and-openwrt.md)。

## 2. 代码风格

仓库使用 [.editorconfig](.editorconfig) 统一基础格式：UTF-8、LF、文件末尾换行、去除行尾空白（Markdown 除外）；Go 使用 tab 缩进，前端与配置文件使用 2 空格缩进。

### Go

- 代码必须通过 `gofmt`；提交前运行 `gofmt -l cmd internal tests web`，输出应为空。
- 必须通过 `go vet ./...`；优先使用标准库与已有依赖，不引入不必要的框架。
- 模块路径为 `github.com/sumce/tunflow`。内部包按职责放在 `internal/` 下；`internal/interface` 目录中的 Go 包名为 `iface`，避免与 Go 关键字冲突。
- 错误使用 `%w` 包装并保留上下文；在合适的层级处理或返回，不静默吞错。对用户可见的错误不得泄漏凭据、订阅地址或密钥。
- 日志使用标准库 `log/slog` 的结构化输出；同一事件保持字段稳定，敏感字段必须脱敏。
- 需要调用外部程序（如 Mihomo、探测工具）时直接传参，**禁止**通过 shell 字符串拼接执行命令。
- 配置生成应保持确定性：固定字段顺序与排序，避免因无意义差异触发 Engine 重载。
- 文件写入使用 staging + 原子重命名；SQLite 迁移只追加、不修改已发布迁移；新增迁移需覆盖升级路径测试。
- 保持 `CGO_ENABLED=0` 可构建（当前 SQLite 驱动为 `modernc.org/sqlite`）；如确需引入 CGO 依赖，必须先在 ADR 或 issue 中说明理由并评估 OpenWrt 交叉编译影响。
- 资源操作（进程、连接、文件、锁、计时器）必须可释放、可清理；网络与进程相关逻辑不能假设“路由会一直存在”，重载/重启后要重新安装并验证（见 [Spike 001](docs/spikes/001-tun-runtime.md)）。
- 未完成的模块用 `doc.go` 说明规划边界，不伪造运行逻辑或返回假数据。

### 前端（TypeScript / React）

- 使用 TypeScript 严格模式，遵循现有 lint 配置（`oxlint`）；`cd web && npm run lint` 必须通过。
- 组件保持职责单一；可复用逻辑提取为 hooks 或工具函数；API 调用集中在 API 客户端层，不散落在展示组件中。
- 样式使用 Tailwind CSS 工具类，交互组件优先使用 Radix UI 原语以获得可访问性；图标使用 Lucide；拓扑使用 `@xyflow/react`；ECharts 已安装，供后续监控图表使用。
- 全局客户端状态使用 Zustand；仅将偏好（主题、语言等）持久化到 `localStorage`，不要在浏览器持久化凭据或密钥。
- 所有用户可见文案必须同时提供简体中文与英文；默认中文。技术术语可保留英文。
- 界面必须诚实：没有真实数据时显示空态或“规划中”说明；**禁止**用硬编码的假接口、假订阅、假流量或未标注的假拓扑填充页面。
- 保持响应式：桌面侧边栏与移动端抽屉导航均需可用；交互元素需要键盘可达与合理的 `aria` 语义。
- 构建产物必须为纯静态资源；不要在路由器运行时依赖 Node.js 或远程字体/脚本。

### 文档

- 文档以中文为主，技术术语、命令与标识符保留英文。
- 状态、日期与结论要明确；区分“已验证”与“待验证”，并链接证据（`docs/spikes/` 或验收记录）。
- 使用相对链接引用仓库内文件；不要把机器相关的绝对路径、私有地址或凭据写入文档。
- 不要把规划中的能力描述为已实现；未完成或未验证的内容明确标注“规划中”“draft”或“待验证”。

## 3. 提交前检查

在本地完成以下检查后再提交 PR（命令细节见 [docs/development.md](docs/development.md)）：

### 后端 / 全仓库

```sh
gofmt -l cmd internal tests web
go vet ./...
go test ./...
CGO_ENABLED=0 go build ./cmd/tunflow
```

### 前端（`web/`）

```sh
npm run lint
npm run build
```

### 单二进制（改动 WebUI、嵌入逻辑或发布相关代码时）

```sh
# 先完成前端构建，再以 embedweb 标签构建并验证静态资源可访问
go build -tags embedweb -o bin/tunflow ./cmd/tunflow
```

Windows PowerShell 若禁止执行 `.ps1` 脚本，请使用 `npm.cmd` 代替 `npm`。提交前另外确认：

- 没有把 `.cache/`、`.tools/`、`/data/`、`/bin/`、`web/dist/`、`web/node_modules/` 等本地产物加入提交。
- 没有提交任何测试环境地址、账号、密码、SSH 密钥、Token、订阅 URL、节点凭据或真实网络抓包。
- 没有通过删除/跳过测试、放宽 lint 或关闭安全检查来“让检查通过”。

## 4. 测试要求

- **新功能**：为行为添加对应测试；无法自动化的部分（例如真实 OpenWrt 上的 TUN/路由行为）必须提供可重复的人工验收步骤，并在 PR 中记录环境、步骤与结果。
- **缺陷修复**：先补一个能复现问题的回归测试，再修复。
- **单元测试必须自包含**：使用 `t.TempDir()`、`httptest`、内存或临时 SQLite；不依赖远程测试机、真实路由器、外网或真实订阅；不读取开发者本机的 `~/.ssh`、浏览器数据或真实配置。
- **集成测试**：`tests/` 用于后续集成测试；默认 `go test ./...` 不应触发需要实验网络的用例。需要实验环境的测试必须显式跳过并说明前提。
- **网络/进程/路由逻辑**：优先把配置生成、调度、资源分配、校验与回滚逻辑设计为可注入、可单测的纯函数或接口；实际 Netlink/nftables/TUN 操作在实验环境做集成验证。
- **前端**：至少保证 lint 与生产构建通过；涉及数据展示的改动需验证空态、加载态、错误态与服务离线态，不出现伪造数据。
- **安全相关改动**：补充脱敏、路径校验、参数校验、回滚或权限相关测试，并在 PR 中说明威胁模型与剩余风险。
- **提交前基线**：当前基线要求 `go test ./...`、`go vet ./...`、`CGO_ENABLED=0 go build ./cmd/tunflow`、`cd web && npm run lint` 与 `npm run build` 均通过；CI 会执行 Go test/vet/build 与前端 lint/build（见 [.github/workflows/ci.yml](.github/workflows/ci.yml)）。

## 5. 安全与凭据

TunFlow 运行在路由器上，拥有 TUN、路由与防火墙权限；测试环境也可能连接真实网络。请严格遵守：

- **绝不提交**：OpenWrt 测试机的 IP/域名、SSH 密码或私钥、登录 Cookie、API Token、代理订阅 URL、节点密码、订阅内容、真实 `/etc/config/*` 备份、包含真实流量的抓包、截图中的账号信息。
- **不要写入文档、示例、测试夹具、issue、PR 描述或截图**：需要示例时使用明显虚构的值（如 `192.0.2.0/24`、`example.invalid`、`REPLACE_ME`）。
- **本地保存**：实验环境信息放在未跟踪的本地文件或环境变量中；仓库 `.gitignore` 已忽略 `.env`、`.env.*`、`*.pem`、`*.key` 等，但忽略规则不是安全边界，仍需自行确认。
- **日志与响应脱敏**：新增日志、事件、错误信息与 API 字段时检查是否可能带出密钥、订阅地址或节点凭据；默认脱敏。
- **操作真实网络前**：只在专用测试路由器/虚拟机上调试，不操作生产路由器；提前备份并记录可回滚点；结束测试后恢复 TUN、路由、nftables 与 UCI 状态。具体检查项见 [docs/development.md](docs/development.md) 的“OpenWrt 测试环境调试安全注意事项”。
- **发现泄漏**：若凭据或敏感信息已进入提交历史、日志或公开 issue，请立即轮换相关凭据，并联系维护者处理；不要在公开 issue 中粘贴完整密钥。
- **漏洞报告**：安全问题请不要先公开可复现的利用细节，通过仓库维护者提供的私密渠道报告，并说明影响范围与复现条件。

## 6. Issue 与 PR 建议

### Issue

- **缺陷**：写清 TunFlow 版本/提交、操作系统与架构（例如 OpenWrt 25.12.6 x86_64）、Mihomo 版本（如适用）、复现步骤、期望与实际结果、已脱敏的日志或错误信息，以及是否可稳定复现。
- **功能建议**：说明使用场景、期望行为、与现有路线图里程碑的关系、可能的替代方案与权衡；涉及网络/内核/安全的能力请说明失败时的回滚预期。
- **不要**在 issue 中粘贴真实 IP、账号、密钥、订阅链接或未脱敏的配置；附件先脱敏。

### Pull Request

- 保持 PR 聚焦、可评审；大改动拆分或说明依赖关系。
- 描述包含：背景与目标、改动内容、验证命令与结果、未验证项/风险、回滚方式、影响的文档。
- 界面改动附截图（真实或明确标注的演示数据）；涉及真实网络行为改动附实验环境、步骤与结果摘要。
- 提交信息建议采用 Conventional Commits 风格，例如 `feat(api): add health endpoint`、`fix(web): handle offline controller`、`docs: update development guide`；主题使用祈使语气，说明“做了什么”而不是“修改了文件”。
- 评审意见以可验证的代码/测试/文档为准；讨论结论如涉及架构取舍，应沉淀到 ADR 或文档中。

## 7. 许可证

TunFlow 使用 [MIT License](LICENSE)；提交贡献即表示同意以相同许可证发布。引入新依赖前请确认许可证兼容，并在 PR 中说明其用途与许可证。
