# TunFlow WebUI

TunFlow 的 Web 管理界面：面向 OpenWrt 的多虚拟接口代理管理与网络编排平台的控制台。本目录是独立的 Vite 前端工程，构建产物位于 `web/dist`，由 Go Controller 通过 `embed` 嵌入为单二进制静态资源。

> 当前阶段：**0.1.0-alpha.2 前端**。WebUI 支持主题和语言偏好、Controller 健康检查、首次使用引导、虚拟接口（SOCKS5 或节点出口、重启、连接检测与切换失败提示）、多订阅导入/刷新/编辑、节点聚合/筛选/手动添加/延迟检测（含超时与不可用区分），以及内核版本查询、下载/校验、工件查看和真实运行状态。监控诊断仍为明确标注的“规划中”页面；网络编排页只包含明确标注的静态架构示意图。界面**不展示任何模拟的接口、订阅、节点或流量数据**。

## 下一次交付

按[界面设计规范](../DESIGN.md)和[画布交互与验收](../docs/canvas.md)实现 `/topology`。复用 React Flow，读取真实接口与节点，支持改接、保存草稿和应用。画布与属性栏编辑同一份策略。后文静态示意图的描述仅记录 alpha.2 现状。

## 技术栈

| 领域 | 选型 |
| --- | --- |
| 框架 | React 19 + TypeScript 7（`strict`） |
| 构建 | Vite 8（`@vitejs/plugin-react`） |
| 样式 | Tailwind CSS v4（`@tailwindcss/vite`，CSS-first 配置） |
| 组件原语 | Radix UI（Dialog、Dropdown Menu、Tooltip） |
| 图标 | Lucide（`lucide-react`） |
| 状态 | Zustand（偏好持久化到 `localStorage`） |
| 路由 | React Router 7（`BrowserRouter`） |
| 关系图 | `@xyflow/react`（React Flow） |
| 图表 | ECharts（已安装，供后续监控诊断模块使用，当前未引入运行时） |
| 工具 | `clsx` + `tailwind-merge`、`oxlint` |

## 环境要求

- Node.js 24+（本地验证使用 Node `v26.14.0`、npm `11.21.3`；Vite 8 要求 Node 20.19+ / 22.12+，建议按仓库根 README 使用 Node 24+）
- npm（前端依赖由 `web/package-lock.json` 锁定）
- Windows PowerShell 禁止执行 `.ps1` 脚本时，请使用 `npm.cmd` 代替 `npm`（例如 `npm.cmd run dev`）

## 快速开始

```sh
cd web
npm.cmd install
npm.cmd run dev
```

打开 <http://localhost:5173>。开发服务器把 `/api` 代理到 `http://127.0.0.1:8080`（Go Controller 默认监听地址）。请先启动 Controller（根目录 `go run ./cmd/tunflow`）；Controller 未启动时概览页会如实显示“Controller 离线”及错误原因，这是预期行为。

常用脚本：

| 命令 | 说明 |
| --- | --- |
| `npm.cmd run dev` | 启动 Vite 开发服务器（5173，`/api` 代理到 `127.0.0.1:8080`，已开启 WS 代理） |
| `npm.cmd run build` | `tsc -b && vite build`，类型检查并输出 `web/dist` |
| `npm.cmd run lint` | 使用 `oxlint` 检查（等价 ESLint 的轻量 lint 配置，见 `.oxlintrc.json`） |
| `npm.cmd test` | 使用 Node.js 内置测试运行器离线验证版本查询、内核下载/工件、接口/订阅/节点客户端（含诊断/重启/错误码）、下载任务轮询控制器和文件大小格式化 |
| `npm.cmd run typecheck` | 仅执行 `tsc -b` 类型检查 |
| `npm.cmd run preview` | 预览 `web/dist`（4173，同样代理 `/api`，支持 SPA 路由回退） |

## 路由与页面

| 路由 | 页面 | 当前状态 |
| --- | --- | --- |
| `/` | 概览 | **可用**：Controller 健康检查（真实 `/api/v1/health` 响应）、首次使用引导（真实内核/订阅/节点/接口状态）、模块入口 |
| `/interfaces` | 虚拟接口 | **可用**：单接口生命周期、SOCKS5 或真实节点出口、启动/停止/重启/删除、运行中切换失败提示、分层连接与代理出网检测 |
| `/subscriptions` | 订阅 | **可用**：HTTPS/本地 YAML 导入、刷新、编辑、删除、脱敏来源与更新状态 |
| `/nodes` | 节点 | **可用**：节点搜索/协议/来源筛选、手动节点、真实 Mihomo 延迟检测；代理组/策略仍规划中 |
| `/topology` | 网络编排 | **示意预览**：明确标注的 React Flow 静态架构示意图（非真实拓扑） |
| `/diagnostics` | 监控诊断 | 规划中：同上 |
| `/cores` | 内核管理 | **可用**：查询 Linux 发布版本与 SHA-256；点击“下载”后由 Controller 下载并校验压缩包，展示实时进度、取消/重试与已校验工件；准备运行时并显示内核真实运行状态 |
| `/settings` | 设置 | **可用**：主题（浅色/深色/跟随系统）、语言（简体中文/English）、版本与项目信息 |
| `*` | 404 | 未匹配路径提示，可返回概览 |

导航分组：工作台（概览）、网络（虚拟接口、订阅、节点与策略、网络编排）、运维（监控诊断、内核管理、设置）。桌面端为固定侧边栏，移动端为 Radix Dialog 抽屉（焦点陷阱、Esc 关闭、点击链接后自动关闭）。

## 目录结构

```text
web/
├── embed.go / embed_stub.go     # Go 嵌入入口（非本任务范围，请勿在前端改动中修改）
├── index.html                   # 入口 HTML；含避免主题闪烁的首屏内联脚本
├── public/favicon.svg           # 站点图标
├── src/
│   ├── main.tsx                 # 挂载 React、应用首屏主题、引入样式
│   ├── App.tsx                  # Tooltip Provider、路由表、健康检查轮询、懒加载 Topology
│   ├── index.css                # Tailwind v4 主题变量、浅/深色 token、动画、React Flow 覆盖样式
│   ├── i18n/                    # 轻量词典（zh-CN 默认 / en-US），键类型由 zh-CN 约束
│   ├── lib/                     # api、内核下载/工件客户端、下载轮询控制器、主题、导航、格式化、健康状态映射等纯逻辑
│   ├── store/                   # Zustand：preferences（持久化）、health（运行时）
│   ├── hooks/                   # 主题、健康轮询、页面标题、媒体查询、内核版本查询与下载任务状态
│   ├── components/
│   │   ├── layout/              # AppShell、Sidebar、MobileNav、Topbar、菜单、BrandMark
│   │   ├── ui/                  # Button、Badge、IconTile、Panel、PageHeader
│   │   ├── cores/               # 发布信息、下载任务/工件展示、运行时准备与 SHA-256 复制
│   │   ├── interfaces/          # 接口诊断检查面板
│   │   ├── overview/            # 首次使用引导
│   │   ├── health/              # ControllerHealthCard、ControllerStatusBadge
│   │   ├── topology/            # SchematicFlow（React Flow 自定义节点与静态边）
│   │   └── pages/               # PlannedModulePage（规划中模块的诚实占位模板）
│   └── pages/                   # 各路由页面
├── .oxlintrc.json               # oxlint 配置（react / typescript / oxc 插件）
├── vite.config.ts               # React + Tailwind 插件、`__WEBUI_VERSION__`、dev/preview 代理
├── tsconfig*.json               # 严格模式 TypeScript 项目引用
└── package.json / package-lock.json
```

## 关键实现

### 主题与语言偏好

- 状态集中在 `src/store/preferences.ts`，通过 Zustand `persist` 写入 `localStorage` 键 `tunflow.web.preferences`（`{ state: { theme, locale }, version: 1 }`）。
- 默认值：`theme = "dark"`（深色优先）、`locale = "zh-CN"`。
- 主题解析：`light` / `dark` 直接生效；`system` 跟随 `prefers-color-scheme`，并监听系统外观变化。`src/lib/theme.ts` 同时在 `<html>` 上设置 `.dark` / `.light`、`data-theme` 与 `color-scheme`，兼顾 Tailwind token、原生控件与 React Flow 的 `light-dark()`。
- `index.html` 中的内联脚本在首屏绘制前读取同一 `localStorage` 键，避免深浅色闪烁；`main.tsx` 在首次渲染前再同步一次真实状态。
- 所有可见文案均来自 `src/i18n/messages/zh-CN.ts` 与 `en-US.ts` 两份词典；`en-US` 受 `Record<MessageKey, string>` 约束，漏翻或多余键会在 `tsc` 阶段报错。`<html lang>` 与页面 `title` 随语言和路由更新。

### Controller 健康检查

- 请求：`GET /api/v1/health`，5 秒超时，`cache: "no-store"`。
- 预期响应：`{ "status": "ok", "name": "tunflow", "version": "...", "time": "..." }`。
- 状态语义：仅当 HTTP 成功、响应结构合法、`name === "tunflow"` 且 `status === "ok"` 时显示**在线**；`status` 为其他值显示离线并提示“非健康状态”；HTTP 错误、超时、网络错误、响应非法分别显示对应的本地化错误说明；首次请求完成前显示**连接中**。字段缺失时元数据展示 `—`，不会编造版本或时间。
- 轮询：进入页面时立即检查，之后每 15 秒检查一次（仅在页面可见时），页面重新可见或网络恢复（`online` 事件）时也会刷新；概览卡片提供“重新检查”。
- 状态保存在 `src/store/health.ts`，由顶栏状态胶囊、概览健康卡片和设置页共享；请求竞态通过递增序号与 `AbortController` 处理。

### 内核管理

#### 版本查询

- 选择查询目标（默认 `amd64`，可切换到 `arm64`），不会自动检测设备架构。只有提交表单才会请求 `GET /api/v1/core/releases/resolve`。最新稳定版只传 `arch`，指定版本额外传 `version`（如 `v1.2.3`）。
- 客户端设置 15 秒超时。修改条件或离开页面会取消请求，旧响应无法覆盖新结果。该请求与 Controller 健康轮询相互独立。
- 展示通过结构和查询条件校验的发布信息。SHA-256 来自发布元数据，可复制或手动选择。查询接口本身只提供发布元数据，不判断本地安装版本及运行状态。
- 旧版 Controller 的 `404 not_found` 会显示“接口尚未就绪”。`404 release_not_found` 代表未找到对应版本。页面仅显示本地化错误提示。

#### 下载与校验

- `ReleaseDetails` 的发布成功区域提供“下载”按钮，仅在用户点击后调用 `POST /api/v1/core/downloads`。请求体只包含页面显示的 `arch` 与确切稳定版 `version`，不传 URL、路径、文件名或摘要；请求使用同源相对路径、`Accept: application/json`、`Content-Type: application/json` 与 `cache: "no-store"`。
- 客户端严格校验任务、列表和工件响应（状态枚举、`bytesTotal`/`errorCode` 可为 `null`、时间字符串、数组上限、`assetName` 等）；取消接口的 200 响应必须同时是终态（`succeeded`/`failed`/`canceled`）且任务 id 一致，否则按 `invalid_response` 拒绝，不会用仍处活动状态的任务冒充取消成功。区分网络错误、超时（读取 15 秒，创建/取消 30 秒）、非法 JSON、非法响应和 Controller 错误码。界面只显示本地化文案，不展示上游 `message`。
- 进入 `/cores` 时并行请求 `GET /api/v1/core/downloads` 与 `GET /api/v1/core/artifacts` 恢复任务和工件，不会自动发起下载；页面不可见时不发起请求。
- 仅当存在活动任务（`resolving`/`downloading`/`verifying`）且页面可见时，约每 1 秒轮询 `GET /api/v1/core/downloads/{id}`；前一次请求完成后才发下一次，任务进入终态立即停止。页面隐藏时暂停，重新可见时立即刷新任务与工件；离开页面时中止所有请求。递增序号与 `AbortController` 防止旧响应覆盖新状态；轮询失败只提示错误并保留最后一次已知进度。
- 任务区独立于版本查询区域，切换架构、查询方式或重置版本查询不会丢失当前活动任务的展示。
- “取消”按钮调用 `POST /api/v1/core/downloads/{id}/cancel`（不带请求体，但仍发送 `Content-Type: application/json`）；取消请求进行期间暂停任务轮询并防止重复提交。Controller 返回终态后按终态更新界面（`canceled` 显示已取消、`failed` 显示失败原因、`succeeded` 保留并刷新已验证工件），随后停止轮询。若取消失败（HTTP 错误、网络错误、超时、非法响应）或 200 响应仍为活动状态（客户端按 `invalid_response` 拒绝），界面显示本地化错误并立即重新请求 `GET /api/v1/core/downloads`，以服务端 active/recent 覆盖本地任务状态：列表仍返回活动任务则恢复轮询，任务已进入终态则停止轮询并展示最终状态；若重新同步也失败，则保留错误与最后一次已知状态（不乐观显示已取消或已成功），且不恢复对可能已停止任务的轮询，等待手动刷新或页面重新可见时再同步。失败或已取消的任务提供“重试”，以同一 `version`/`arch` 重新 POST。
- 任务列表、单任务轮询与取消响应返回的终态都会立即收敛本地状态并停止轮询；任务进入终态后，取消期间暂停的轮询不会恢复。
- 遇到 `409 download_busy` 时显示本地化提示并刷新任务列表，以展示当前活动任务。
- 任务成功后显示“已下载并校验”；工件清单显示版本、平台（os/arch）、大小、SHA-256（可复制）与下载时间。工件来自 Controller 的 artifacts 接口，文件缺失或校验不匹配的工件不会被接口返回。
- 失败任务的 `errorCode`（含 `interrupted`、`checksum_mismatch`、`disk_full` 等）映射为中英文文案，未知码使用兜底文案，不直接显示原始代码。进度按 `bytesDownloaded`/`bytesTotal` 格式化展示；`bytesTotal` 为 `null` 时显示不确定进度与已下载字节，不伪造百分比。`aria-live` 区域只播报任务阶段变化。
- 安装、激活、切换与回滚不在本阶段范围。

### 网络编排（示意图）

- `/topology` 使用 `@xyflow/react` 渲染固定的架构关系：`LAN 设备 → nftables 分类 → 策略路由 → TUN 设备 → Mihomo TUN Listener → 出口策略 → 上游节点 / DIRECT`。
- 页面顶部、画布标题与徽标均明确标注“示意图 / 静态示意图 / 非实时拓扑”，并说明节点与连线不代表 Controller 的实际接口、路由或节点状态；页面底部列出真实拓扑的接入计划。
- 节点位置固定、不可拖拽/连接/选择；支持缩放与平移（滚轮不劫持页面滚动）。桌面端为两行蛇形布局，窄屏（`< 640px`）自动切换为纵向排列以保持可读。
- Topology 页面及其 React Flow 依赖通过 `React.lazy` 懒加载，不进入首屏主包。

### ECharts

`echarts` 已按需求安装并保留在 `dependencies` 中，供后续监控诊断模块接入；当前没有页面导入它，因此不会进入构建产物。

### 样式与可访问性

- Tailwind v4 CSS-first 配置；语义化 token（`--background`、`--surface`、`--border`、`--foreground`、`--accent`、`--indigo` 等）定义在 `src/index.css` 的 `:root` 与 `.dark` 中，通过 `@theme inline` 暴露为工具类；强调色为青色（cyan）+ 靛蓝（indigo），背景为轻量网格 + 柔和径向渐变。
- 不使用外部字体/CDN，字体栈为系统字体 + 中文回退，适合路由器离线环境。
- 可访问性：跳转到主要内容链接、语义化标题层级、`aria-label`/`aria-live` 状态播报、可见焦点环、原生单选控件承载主题/语言选项、Radix Dialog 的焦点管理与关闭语义、图表的屏幕阅读器说明。

## 构建与嵌入

```sh
cd web
npm.cmd run build          # 产物：web/dist/index.html、web/dist/assets/*
cd ..
go build -tags embedweb -o bin/tunflow ./cmd/tunflow
```

- `web/embed.go`（`-tags embedweb`）通过 `//go:embed all:dist` 嵌入构建产物；`web/dist` 已在根 `.gitignore` 中忽略，因此源码仓库不提交构建产物。
- 资源使用站点根路径（`base: "/"`），由 Controller 在 `/` 提供；API 与健康检查使用同源相对路径 `/api/...`。
- **History 路由注意点**：WebUI 使用 `BrowserRouter`，`/interfaces`、`/topology` 等是真实路径。Go 侧静态资源服务必须把未知的非 `/api` 路径回退到 `index.html`（SPA fallback），否则刷新或直接访问深链会 404。`vite preview` 已内置该回退，本地预览可直接验证。

## 验证记录

以下为 M0 基线搭建时在 `web/` 下执行并通过的验证：

| 命令 / 检查 | 结果 |
| --- | --- |
| `npm.cmd run lint` | 通过：48 个文件，0 errors / 0 warnings（oxlint，116 条规则） |
| `npm.cmd run typecheck` | 通过：`tsc -b` 无错误（`strict`、`noUnusedLocals`、`erasableSyntaxOnly` 等） |
| `npm.cmd run build` | 通过：`web/dist` 生成；主包约 467 kB（gzip 148 kB）、Topology 懒加载块约 256 kB（gzip 87 kB）、CSS 约 56 kB（gzip 10 kB）；退出码 0 |
| `npm.cmd run dev` + mock `/api/v1/health` | `/api` 代理到 `127.0.0.1:8080` 返回 200，SPA 路由返回 HTML；开发模式无 Vite 错误覆盖层、无控制台错误 |
| `npm.cmd run preview` + mock health | `/`、`/interfaces`（SPA fallback）与 `/api/v1/health` 均返回 200 |
| 无头 Edge（CDP）交互巡检 | 深浅色/跟随系统切换、简体中文/English 切换、偏好跨刷新持久化、移动端抽屉开关与路由跳转、Controller 在线/离线状态、重新检查、Tooltip、React Flow 7 节点/6 连线渲染均正常；无 JS 异常或应用级控制台错误 |

> 构建时 Vite/rolldown 会输出一条来自依赖 `react-compiler-runtime` 的 `"use no memo"` 模块级指令警告（`@xyflow/react` 的传递依赖），不影响构建结果与运行时；`npm run build` 退出码为 0。

### M1.1-B 前端验证记录（2026-12-17）

以下为内核下载/校验任务前端在本轮 `web/` 下实际执行并通过的验证：

| 命令 / 检查 | 结果 |
| --- | --- |
| `npm.cmd test` | 通过：3 个测试文件共 32 项测试全部通过（新增下载/工件 API 客户端与下载轮询控制器测试，原有 `core-release` 测试继续通过） |
| `npm.cmd run lint` | 通过：61 个文件，0 errors / 0 warnings（oxlint，116 条规则） |
| `npm.cmd run typecheck` | 通过：`tsc -b` 无错误 |
| `npm.cmd run build` | 通过：退出码 0；主包约 515.81 kB（gzip 160.17 kB）、Topology 懒加载块约 255.54 kB（gzip 87.24 kB）、CSS 约 60.10 kB（gzip 10.95 kB）；Vite 输出主包超过 500 kB 的体积提示 |
| 真实 Controller + 浏览器联调 | **未执行**：本轮仅完成离线单测、静态检查与构建；下载/取消/重试的真实网络链路与页面交互需在集成阶段连接真实 Controller 验证 |
| OpenWrt 设备实测 | **未执行** |

### 取消与异常同步整改（2026-12-17）

本轮针对后端“取消 200 必须为终态、异常时返回 `500 internal_error`”的契约调整前端校验与状态同步，实际执行并通过：

| 命令 / 检查 | 结果 |
| --- | --- |
| `npm.cmd test` | 通过：3 个测试文件共 41 项测试全部通过（原有 32 项 + 新增 9 项：取消非终态 200 拒绝、终态接受与错误映射 2 项；控制器取消失败后同步仍活动/同步得终态/非终态响应/同步失败/终态 `failed`/旧轮询不复活/迟到轮询不重启轮询 7 项） |
| `npm.cmd run lint` | 通过：61 个文件，0 errors / 0 warnings（oxlint，116 条规则） |
| `npm.cmd run typecheck` | 通过：`tsc -b` 无错误 |
| `npm.cmd run build` | 通过：退出码 0；主包约 516.32 kB（gzip 160.32 kB）、Topology 懒加载块约 255.54 kB（gzip 87.24 kB）、CSS 约 60.13 kB（gzip 10.95 kB）；Vite 输出主包超过 500 kB 的体积提示 |
| 真实 Controller + 浏览器联调 | **未执行**：本轮仅完成离线单测、静态检查与构建 |
| OpenWrt 设备实测 | **未执行** |

### 0.1.0-alpha.2 前端验证记录（2026-12-18）

| 命令 / 检查 | 结果 |
| --- | --- |
| `npm.cmd test` | 通过：7 个测试文件共 60 项测试（新增接口、订阅、节点 API 客户端契约测试） |
| `npm.cmd run lint` | 通过：69 个文件，0 errors / 0 warnings |
| `npm.cmd run typecheck` | 通过：`tsc -b` 无错误 |
| `npm.cmd run build` | 通过：生成 `web/dist`；仅有既有的主包体积与 `react-compiler-runtime` 模块指令警告 |
| 真实 Controller + 浏览器联调 | **未执行**：本轮完成离线契约测试、静态检查与构建；真实订阅/节点交互由负责人在 OpenWrt 设备验收 |
| OpenWrt 设备实测 | **未执行** |

### 日常试用补强验证记录（2026-12-18）

| 命令 / 检查 | 结果 |
| --- | --- |
| `npm.cmd test` | 通过：7 个测试文件共 62 项（新增接口诊断/重启/运行时状态和节点延迟错误映射） |
| `npm.cmd run lint` | 通过：71 个文件，0 errors / 0 warnings |
| `npm.cmd run typecheck` | 通过：`tsc -b` 无错误 |
| `npm.cmd run build` | 通过：退出码 0，仅有既有主包体积与依赖指令警告 |
| 真实 Windows Controller + 无头 Edge | 通过：概览首用引导、订阅表单导入本地 YAML、节点列表、无内核时点击延迟测试显示准确错误、从官方源查询并下载校验 Mihomo v1.19.35、下载完成后“准备运行时”在无需刷新页面时立即可用；无页面 JS 异常，预期 409 之外无控制台错误 |
| 本地 API 夹具 + 无头 Edge | 通过：接口诊断、停止/启动/重启、切换节点、切换失败回滚提示、英文浅色主题、390px 移动端布局；所有页面无 JS 异常；接口请求失败只有预期 409 |
| OpenWrt 设备实测 | **未执行**：当前环境无法访问指定 OpenWrt 测试机；真实 TUN/策略路由/fw4 出网与设备验收仍需真机确认 |

> 接口运行态截图来自本地 API 夹具（使用真实 WebUI/Controller API/状态机，但运行时后端为测试替身），仅用于前端交互验证，不作为 OpenWrt 真机验收结果。

## 已知事项与后续

- 认证、CSRF 与 LAN 暴露防护由 Controller/反向代理负责（见 `docs/architecture.md` 安全模型）；WebUI 当前不包含登录态。
- 内核管理已支持查询发布版本、按需下载并校验压缩包、查看本地工件、准备运行时并显示真实运行状态；下载完成后“准备运行时”会立即使用刚更新的工件列表，无需刷新页面。**自动更新、版本切换与回滚尚未开放**。下载进度由 Controller 保存在内存中，刷新页面可恢复当前活动任务；Controller 重启后未完成任务会按接口标记为失败并可在页面重试，已校验工件仍由 artifacts 接口返回。
- 订阅/节点页只展示 Controller 返回的真实订阅来源、节点和状态；原始订阅 URL、本地 YAML、节点凭据不会返回给前端。节点延迟检测依赖 Controller 中已校验的 Mihomo 归档，首次检测可能自动准备运行时。
- 接口页的“检测连接”调用 `/api/v1/interfaces/{id}/diagnostics`，把运行层、节点连通性和代理出网分开呈现；它不会替代指定测试设备上的实际访问验收。运行中切换失败会显示已恢复或回滚失败，不会把已停止的接口继续显示为运行中。
- 下载任务界面依赖 M1.1-B 新增的 Controller 接口；旧版 Controller 返回 `404 not_found` 时会显示“当前 Controller 尚未提供内核下载接口”。
- 下载任务创建/取消请求的客户端超时为 30 秒，读取任务与工件为 15 秒；取消请求超时或失败后界面提示错误并重新读取任务列表，以服务端状态为准（任务可能已在 Controller 中完成）。
- 可执行画布优先交付。监控指标与 ECharts 图表另行排期，详见[路线图](../docs/roadmap.md)。
- 主题/语言偏好仅保存在当前浏览器 `localStorage`，不会同步到 Controller（M0 范围）。
- 依赖版本以 `web/package-lock.json` 为准；升级主版本（尤其是 TypeScript、Vite、Tailwind、React Flow）时请重新执行 `npm.cmd run lint`、`npm.cmd run typecheck`、`npm.cmd run build` 并回归交互巡检。
