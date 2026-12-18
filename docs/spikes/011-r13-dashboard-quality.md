# Spike 011 · R13 仪表盘、节点质量与版本可追溯性

> **后续更正：** 初次实现曾把代理组做成可折叠/展开的节点容器；该模型不对。代理组本身就是一个组件，没有展开态，成员只是组件属性，通过 Inspector/TargetPicker 编辑，不应绘制成员卡或组成员虚线。下文保留原始实验记录仅作历史，相关展开/折叠交互与 33 卡视图已被移除，以更正后的组件语义和回归结果为准。

2026-12-18 · 0.1.0-alpha.2-r13。验证分两层：先在 Windows 开发机运行真实 R13 二进制、离线测试包和真实 Edge 浏览器；随后在隔离 OpenWrt 测试路由器执行 r12 → r13 安装回归。本文只记录实际观察，不把本地测试当作物理路由器或真实客户端验收。

## 自动化结果（Windows 开发机）

- Go 1.27.5；`gofmt -l cmd internal tests web` 无输出；`go vet ./...` 通过。
- `go test ./...` 通过（含 `internal/monitor`、`internal/quality`、新旧 API、`internal/server` 的 Windows 权限回归）。
- `go test -tags integration ./tests/integration/...` 通过。
- Node 26.14.0：`npm test` 77 项通过；`npm run lint` 0 warning/0 error；`npm run typecheck` 通过；`npm run build` 通过。
- 构建注入示例：`go build -tags embedweb -ldflags "-X main.version=0.1.0-alpha.2-r13 -X main.webuiVersion=0.1.0-alpha.2-r13 -X main.packageRevision=r13 -X main.commit=... -X main.buildTime=..."`。`-h` 输出完整版本，`/api/v1/health`、`/api/v1/system/info` 返回相同版本、修订号与构建元数据。

## 本地真实浏览器与 API 冒烟

使用含 3 个 fixture 节点、1 个停止且未应用的接口的临时数据目录，在 `127.0.0.1:18088` 启动 R13 二进制；通过无头 Microsoft Edge 实际操作页面并监听 console/pageerror/HTTP≥400。

- 仪表盘桌面深色、桌面浅色、390×844 移动端均渲染成功：8 项网络摘要、时间范围和接口筛选、空曲线说明、系统状态、接口卡片、事件区、首屏引导（仅无接口时）。本机为 Windows 没有 procfs，CPU/内存/主机运行时长和 netifd 显示不可用而不是 0；节点未检测时显示 0 可用、0 异常、3 未检测。
- 对本地节点发起 `POST /api/v1/nodes/{id}/speedtest` 返回 `202`/`queued`；因 Windows 无真实内核可准备，任务迅速变为 `failed`/`core_not_prepared`，历史可查。随后仪表盘真实汇总变为可用 0、异常 1、未检测 2，并生成 `node_probe_failed` 事件。这验证了失败路径与 UI 数据来源，不代表真实节点测速失败。
- 节点、设置、编排页可达；点击「自动排列」按钮成功执行且无浏览器错误。节点页的「添加手动节点」按钮/收起表单、筛选排序、选择与批量按钮渲染正常。
- 对本地三成员手选组：默认仅渲染接口、默认出口、组摘要 3 张卡，不再显示成员节点或成员虚线；点击「展开成员」后变为 6 张可交互卡片，三个成员重新出现；点击「自动排列」后成员仍排列为可读列。全程无 console/page error。
- 折叠摘要上点击「自动排列」时，fit-to-view 只使用可见卡片：本地三成员组从 82% 的已保存视图变为最大的 110%，而不是把隐藏成员计入包围盒；展开后的 30 成员真实路由器组显示为 33 张卡（接口+规则+组+30 成员），再次折叠回到 3 张卡。
- 真实 R13 路由器页面（升级后）也经浏览器读取：仪表盘暗/亮/移动、节点、设置、拓扑。发现并修复了三处真实问题：Windows 无法验证 POSIX 模式、Mihomo `connections:null` 被误判不可用、构建 commit 未注入/组出口分隔符编码错误；修复后的最终包另列于下文。
- 浏览器结果：无 `pageerror`、无失败网络请求；页面标题、语言和深/浅主题持久化正常。

## OpenWrt r12 → r13 安装与复测

环境：隔离的 OpenWrt 25.12.6 x86_64 QEMU 测试虚拟机、4 逻辑核心 / 8 GiB RAM、Mihomo v1.19.35。只对现有测试虚拟机操作；未使用物理设备，未做路由器重启验收。

### 官方 SDK 构建产物

GitHub Actions 运行 [50330356479](https://github.com/sumce/tunflow/actions/runs/50330356479)（提交 `93f5a845c3f8500c7a9d9f795a21b456bee502cb`）的 `OpenWrt APK` push workflow 两个矩阵任务均成功；原始 artifact 均为 `tunflow-0.1.0_alpha2-r13.apk` 与随附 `sha256sums`，下载后再次计算并核对一致。

| 架构 | 字节数 | SHA-256 |
| --- | ---: | --- |
| x86_64 | 6,454,484 | `b5ab1815b35e96463589ace7098fd8073759d957a28e119366fafd789fb77b28` |
| aarch64_generic | 5,897,293 | `f8ede3da53982d7522cc4ce817a76498e0a8943b61210e4c81e2d78ba88b55b9` |

### 安装与持久化

- 升级前 `apk list --installed tunflow` 为 `tunflow-0.1.0_alpha2-r12`，服务运行中。经 scp 上传最终 x86_64 APK、远端核对 SHA-256 后执行 `apk add --allow-untrusted /tmp/tunflow-0.1.0_alpha2-r13.apk`：输出 `Upgrading tunflow (0.1.0_alpha2-r12 -> 0.1.0_alpha2-r13)`，post-upgrade 执行成功，`/etc/init.d/tunflow status` running。
- 开发周期内最终包再次构建后，使用 OpenWrt `apk add --allow-untrusted --force-reinstall` 重装同版本；最终 `/api/v1/system/info` 返回 `version=0.1.0-alpha.2-r13`、`packageRevision=r13`、`webUIVersion=0.1.0-alpha.2-r13`、`commit=93f5a845c3f8500c7a9d9f795a21b456bee502cb`、`buildTime=2026-12-18T15:51:31Z`、`arch=amd64`。中间包实测发现 `commit=unknown` 后，改为 workflow 显式传入 `TUNFLOW_COMMIT`，最终包已含真实提交。
- 升级后原有两个接口均 `running`：旧单来源 `lan-a`（`if_4b65cdc9fa42d8e1`，节点模式）和原生 `TEST1`（`if_73ed7ab6f471d3d2`，policy，运行修订 v2，`198.18.0.5/30`）。它们的 `createdAt` 仍为升级前值，未被重建为新 ID；两个工作进程（Controller 与 Mihomo）健康，`ubus call network get_proto_handlers` 含 `tunflow`，`system/status.netifd={probed:true,loaded:true,compatibilityMode:false}`。

### 真实仪表盘

- 登录后 `GET /api/v1/dashboard?range=1m&interface=all` 返回 200：活跃接口 2/2、两接口 `running`、当前出口分别解析到节点与其手动选择组当前成员，CPU（capture 时 2.1%，4 核）、内存（约 3.5%，275.88 MiB / 7.78 GiB）、高 uptime、Mihomo v1.19.35、netifd/TunFlow 已加载均来自实际 `/proc`、进程与策略状态。
- 空载真实采样显示 0 B/s 与 `points` 时间序列；约 2 秒采样的高频数据在重启后重新积累，页面明确显示 partial 说明。此次验证没有在 TUN 入口制造业务流量，因此**未证实非零实时速率、分钟/24 小时聚合曲线或今日/累计数值在真实流量下的变化**；只有空载真实样本。
- `connections:null` 的真实响应曾暴露在旧单来源接口上：其 legacy Mihomo 配置不启 external-controller，所以 `lan-a` 的连接快照不可用。修复后的共享引擎策略接口 `TEST1` 正确返回 `connections={open:0,tcp:0,udp:0,rules:{}}`；由于有一路未知，仪表盘总连接数保持 null 而不是把未知算成 0。此边界需要在后续给 legacy engine 加只读 controller 才能补齐。

### 真实节点质量任务

通过 `POST /api/v1/node-tests` 与 `POST /api/v1/nodes/{id}/speedtest` 对当前出口使用的一个真实节点各显式执行一次，未做自动周期测速；仅下载一次、上限 4 MiB。

- 延迟任务 `qt_5c057d12eaffa010c2892d1d`：`queued -> running -> succeeded`，`latencyMs=205`，`elapsedMs=323`。
- 下载任务 `qt_742cc984d45d0c38bd11c447`：`queued -> running -> succeeded`，`progressBytes=4194304`，`elapsedMs=1501`，`ttfbMs=252`，`downloadBytesPerSecond=2793378`（界面 2.66 MiB/s）；请求经该节点临时 Mihomo 回环认证代理，未改运行接口。真实订阅只用于这一条显式的小流量质量探测，不用于整链吞吐/带宽聚合/长稳测试。
- 完成后 `dashboard.summary` 由 `availableNodes=0, abnormalNodes=0, untestedNodes=102` 变为 `availableNodes=1, abnormalNodes=0, untestedNodes=101`；`/node-tests` 历史同时含两条 succeeded，最终重装同版本后仍能读取，证明持久化有效。

### 最终浏览器复测

安装最终 `93f5a84` 包后，经 SSH 回环隧道用无头 Edge 重新打开：真实仪表盘（1600×1500 深色与浅色、390×1100 移动端）、节点、设置、编排。浏览器 `pageerror`/console error/HTTP≥400 均为 0；设置显示最终完整 commit `93f5a845…`，Mihomo 版本仅一个 `v` 前缀，真实出口组分隔符正确。

拓扑使用真实 `TEST1`：初始折叠可见卡 3 张（接口、默认出口、30 成员组摘要），点击「自动排列」后缩放至 110% 且三卡居中可读；点击「展开成员」后可见 33 张并按 4 个分栏排列；点击「收起成员」回到 3 张。未保存布局或应用策略，只产生本地未保存布局视图；无失败请求。质量截图中的节点服务器/端口在浏览器 DOM 中脱敏，其他数值与实际 API 响应一致。

## 明确未覆盖

- `aarch64_generic` 仅由 CI 官方 SDK 构建与 ELF/版本检查，不在 ARM64 真机运行。
- 未重新执行物理 LAN 双客户端全场景/故障转移/长稳测试；沿用 r12 已有 Spike 009/010 的验证口径，不能把本页的本地浏览器或单节点探测当作这些结论。
- 下载测速仅验证单节点经真实节点代理的受限 HTTPS body；不代表整条代理链吞吐或带宽聚合。未在真机验证进行中任务取消、超时/失败 UI、批量多选排队或完整 200 条历史容量；这些由离线 service/API 单测覆盖。手动节点编辑、分享链接导入和标签管理未在本轮交付。
- 真实 TUN 非零流量仪表盘、策略组/链整链测速、物理设备、ARM64 运行与重启后恢复仍是未覆盖项，不应由本轮离线/测试虚拟机结果推断。

## 代理组组件语义更正

后续产品复核明确指出：代理组本身就是一个组件，没有展开态。上文的折叠/展开成员与 33 卡分组网格只是错误模型的历史记录，已从实现和现行文档移除。更正后本地真实浏览器回归（三成员手选组 fixture）：画布只有接口、默认出口、代理组 3 个可见组件，成员手柄 0 个，连线只有两条策略路径（无成员虚线），不存在「展开成员/收起成员」按钮或 `aria-expanded` 成员状态；点击代理组打开 Inspector，成员列表仍显示 3 个可勾选成员（全部 checked），取消/恢复勾选可修改成员数。自动排列仅按实际可见组件计算位置。
