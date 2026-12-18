# Spike 011 · R13 仪表盘、节点质量与版本可追溯性

2026-12-18 · 0.1.0-alpha.2-r13。验证分两层：先在 Windows 开发机运行真实 R13 二进制、离线测试包和真实 Edge 浏览器；随后在隔离 OpenWrt 测试路由器执行 r12 → r13 安装回归。本文只记录实际观察，不把本地测试当作物理路由器或真实客户端验收。

## 自动化结果（Windows 开发机）

- Go 1.27.5；`gofmt -l cmd internal tests web` 无输出；`go vet ./...` 通过。
- `go test ./...` 通过（含 `internal/monitor`、`internal/quality`、新旧 API、`internal/server` 的 Windows 权限回归）。
- `go test -tags integration ./tests/integration/...` 通过。
- Node 26.14.0：`npm test` 77 项通过；`npm run lint` 0 warning/0 error；`npm run typecheck` 通过；`npm run build` 通过。
- 构建注入示例：`go build -tags embedweb -ldflags "-X main.version=0.1.0-alpha.2-r13 -X main.webuiVersion=0.1.0-alpha.2-r13 -X main.packageRevision=r13 -X main.commit=... -X main.buildTime=..."`。`-h` 输出完整版本，`/api/v1/health`、`/api/v1/system/info` 返回相同版本、修订号与构建元数据。

## 本地真实浏览器与 API 冒烟

使用含 3 个 fixture 节点、1 个停止的停止态/未应用原生接口的临时数据目录，在 `127.0.0.1:18088` 启动 R13 二进制；通过无头 Microsoft Edge 实际操作页面并监听 console/pageerror/HTTP≥400。

- 仪表盘桌面深色、桌面浅色、390×844 移动端均渲染成功：8 项网络摘要、时间范围和接口筛选、空曲线说明、系统状态、接口卡片、事件区、首屏引导（仅无接口时）。本机为 Windows 没有 procfs，CPU/内存/主机运行时长和 netifd 显示不可用而不是 0；节点未检测时显示 0 可用、0 异常、3 未检测。
- 对本地节点发起 `POST /api/v1/nodes/{id}/speedtest` 返回 `202`/`queued`；因 Windows 无真实内核可准备，任务迅速变为 `failed`/`core_not_prepared`，历史可查。随后仪表盘真实汇总变为可用 0、异常 1、未检测 2，并生成 `node_probe_failed` 事件。这验证了失败路径与 UI 数据来源，不代表真实节点测速失败。
- 节点、设置、编排页可达；点击「自动排列」按钮成功执行且无浏览器错误。节点页的「添加手动节点」按钮/收起表单、筛选排序、选择与批量按钮渲染正常。
- 对本地三成员手选组：默认仅渲染接口、默认出口、组摘要 3 张卡，不再显示成员节点或成员虚线；点击「展开成员」后变为 6 张可交互卡片，三个成员重新出现；点击「自动排列」后成员仍排列为可读列。全程无 console/page error。
- 折叠摘要上点击「自动排列」时，fit-to-view 只使用可见卡片：本地三成员组从 82% 的已保存视图变为最大的 110%，而不是把隐藏成员计入包围盒；展开后的 30 成员真实路由器组显示为 33 张卡（接口+规则+组+30 成员），再次折叠回到 3 张卡。
- 真实 R13 路由器页面（升级后）也经浏览器读取：仪表盘暗/亮/移动、节点、设置、拓扑。发现并修复了三处真实问题：Windows 无法验证 POSIX 模式、Mihomo `connections:null` 被误判不可用、构建 commit 未注入/组出口分隔符编码错误；修复后的最终包另列于下文。
- 浏览器结果：无 `pageerror`、无失败网络请求；页面标题、语言和深/浅主题持久化正常。

## OpenWrt r12 → r13 安装与复测

待最新 PR 的官方 SDK 构建产物完成后追加。记录范围：x86_64 APK SHA-256、r12→r13 安装后的完整版本、数据库/接口/策略保留、服务健康、netifd、真实仪表盘截图、节点延迟与受控下载测速。不会使用真实订阅进行大流量或周期测速。

## 明确未覆盖

- `aarch64_generic` 仅由 CI 官方 SDK 构建与 ELF/版本检查，不在 ARM64 真机运行。
- 未重新执行物理 LAN 双客户端全场景/故障转移/长稳测试；沿用 r12 已有 Spike 009/010 的验证口径，不能把本页的本地浏览器或单节点探测当作这些结论。
- 下载测速仅验证单节点经真实节点代理的受限 HTTPS body；不代表整条代理链吞吐或带宽聚合。手动节点编辑、分享链接导入和标签管理未在本轮交付。
