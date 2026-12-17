# TunFlow 测试指南与集成测试计划

> 状态：开发基线 v0.1  
> 更新日期：2026-12-17

本目录用于存放**跨包/端到端集成测试**与测试计划。开发基线阶段已经落地的自动化测试位于各 Go 包内（`*_test.go`），本文件说明现有覆盖范围、运行方式、测试约定，以及后续集成测试的规划。

## 1. 当前自动化测试（已落地）

所有测试都是离线、确定性、无外网依赖的单元/组件测试；只使用 `t.TempDir()` 和 `127.0.0.1` 临时端口，不访问 OpenWrt 测试机，不读取真实凭据，也不写入仓库内的 `data/`。

| 包 | 覆盖内容 |
| --- | --- |
| `internal/api` | `GET /api/v1/health` 的精确字段集合、默认/自定义版本、UTC RFC3339 时间；`GET /api/v1/system/info` 的运行时字段与 WebUI 信息；未匹配 `/api/*` 的 JSON 404；错误方法的 JSON 405 与 `Allow` 头；`IsAPIPath` 边界 |
| `internal/webui` | 嵌入资源与磁盘目录两种来源；`index.html` 直出与 SPA fallback；带扩展名的缺失资源返回 404 而不回退；`/api` 路径不被吞掉；无 WebUI 时的安装提示页；磁盘优先于嵌入资源；目录/文件校验；`/` 路径穿越防护；MIME 类型、Range、HEAD |
| `internal/server` | API + WebUI 组合路由；`/api` 不被 SPA fallback 吞掉（含编码斜杠、点段等无法被 chi 直接匹配的原始路径仍返回 JSON 404）；磁盘 WebUI 与无 WebUI 模式；请求日志（JSON、request id、状态码）；请求中间件；WebUI 配置错误向启动方传播 |
| `internal/storage` | 数据目录自动创建与 `tunflow.db` 生成；迁移执行、重复迁移幂等；`schema_migrations` 记录与 UTC 时间；`settings` 读写与跨重开持久化；拒绝更新版本的数据库；空路径/目录路径等非法输入；关闭后操作报错 |
| `cmd/tunflow` | `-listen` / `-web-dir` / `-data-dir` 与环境变量默认值及命令行覆盖优先级；健康接口与默认版本号；磁盘 WebUI 与 SPA fallback；API 404；SQLite 落盘；JSON 结构化日志；取消 context 后的优雅关闭；非法参数与 `-h`；`envOrDefault` 行为。测试同时兼容默认构建与 `-tags embedweb` 构建 |

验证命令（在仓库根目录执行，使用项目指定的 Go 工具链）：

```powershell
go test ./...
go vet ./...
go build ./cmd/tunflow
```

补充验证（建议在提交前执行）：

```powershell
# CGO-free 构建（modernc.org/sqlite）
$env:CGO_ENABLED = "0"; go build -o bin/tunflow ./cmd/tunflow; Remove-Item Env:CGO_ENABLED

# 嵌入 WebUI 的单二进制构建（需要先构建 web/dist）
cd web; npm ci; npm run build; cd ..
go build -tags embedweb -o bin/tunflow ./cmd/tunflow
go test -tags embedweb ./...
```

> 注意：直接执行 `go build ./cmd/tunflow` 会在仓库根目录生成 `tunflow`/`tunflow.exe`。这些产物已被 `.gitignore` 忽略，但建议始终使用 `-o bin/...` 输出到专用构建目录，避免误提交。

## 2. 测试约定

- **离线**：默认 `go test ./...` 不得访问外网、代理节点、订阅 URL、OpenWrt 测试机或公共下载源。需要模拟下载时使用本机 `httptest` 服务。
- **隔离**：数据库与文件测试只用 `t.TempDir()`；HTTP 测试用 `httptest`，`cmd/tunflow` 的启动测试通过 `127.0.0.1:0` 绑定临时端口。
- **可注入**：时间（`api.Config.Now`）、版本、WebUI 资源（`fs.FS` / 磁盘目录）、监听器（`cmd/tunflow` 测试钩子）均可注入，避免依赖真实环境。
- **不写仓库运行数据**：默认 `-data-dir ./data` 仅用于真实运行；测试不得在仓库内创建或覆盖 `data/`。
- **凭据与隐私**：任何测试、fixture、日志、截图中都不得出现真实测试机地址、SSH/Web 密码、Token、订阅 URL、节点凭据或私钥。需要样例时使用明显的占位值（如 `example.invalid`、`REDACTED`）。
- **失败可诊断**：日志统一为 JSON 结构化输出；记录测试失败时只保留脱敏后的日志片段。
- **不伪造运行状态**：测试中的 WebUI/API 数据必须来自真实 handler 或显式 fixture，不把占位数据当作真实拓扑/订阅/流量结果断言。

## 3. 后续集成测试计划

集成测试按阶段推进；默认 CI（`.github/workflows/ci.yml`）只跑离线单元/组件测试与构建，涉及真实内核、TUN、防火墙的测试在专用 OpenWrt 环境手动或定时执行。

### 3.1 API 契约与功能测试（M1 起）

- 以 `api/` 下的 OpenAPI 契约为准，补充契约一致性测试：路径、方法、JSON 字段、错误模型、状态码。
- 覆盖虚拟接口 CRUD 与 start/stop/restart、订阅导入/刷新、节点/代理组校验与应用、Revision 查询与回滚、内核版本查询等新端点。
- 校验请求体大小限制、字段校验错误、未知字段策略、`Content-Type` 处理以及 404/405/409/422 等错误语义。
- 为后续 SSE/WebSocket 通道增加契约与断线重连测试（`httptest.Server` + 本地连接）。
- 入口：每个业务端点合入前；出口：OpenAPI 与实现无漂移，错误码与文档一致。

### 3.2 存储、迁移与持久化

- 为每个已发布 schema 版本准备迁移升级测试：旧库 → 当前版本，数据保留且版本记录正确。
- 验证迁移失败时的事务回滚、重复启动幂等、并发打开/写入（`busy_timeout`、WAL）行为。
- 校验数据目录权限（期望 `0700`）、数据库文件权限、异常退出后的恢复与 WAL 清理。
- 评估 SQLite 写入频率与闪存磨损；流量时序数据按架构约束不直接落盘。
- 入口：新增任意 migration 时；出口：升级/回滚/并发场景通过，且旧数据无损。

### 3.3 配置事务与回滚

- 使用 fake Engine / fake Network 适配器测试“校验 → 暂存 → 应用 → 健康探测 → 提交/回滚”的完整状态机。
- 注入故障：Engine 启动失败、健康探测超时、路由安装失败、TUN 设备被重建；断言回滚后保留上一 Revision。
- 断言 TUN 重建后策略路由会被重新安装并验证（不能假设路由仍然存在）。
- 入口：M1 纵向切片实现后；出口：故障注入下无半应用状态、可自动回滚。

### 3.4 嵌入 WebUI 与单二进制冒烟

- 在 CI 或本地先构建 `web/dist`，再以 `-tags embedweb` 构建；校验 `/`、`/assets/*`、SPA 深链、`/api/*` 不被吞掉，且 `/api/v1/system/info` 的 `webUIEmbedded=true`。
- 校验 `-web-dir` 覆盖嵌入资源、`-data-dir` 指向临时目录、默认版本号与 ldflags 版本注入（`-X main.version=...`）。
- 对真实子进程发送 SIGTERM/SIGINT，校验优雅关闭日志、退出码 0、SQLite 正常关闭。
- 入口：前端构建产物可用的每次发布前；出口：单二进制在干净环境无需 Node.js 即可提供 API 与 WebUI。

### 3.5 OpenWrt 测试机验证（手动 / 定时，不进入默认 CI）

目标环境：OpenWrt 25.12.6 x86_64 + Mihomo v1.19.35（已知验证基线）；后续覆盖 ARM64。

- TUN Listener 创建/销毁、设备命名、地址与 MTU；`auto-route: false` 下策略路由与 `ip rule` 优先级。
- nftables 规则与 firewall4（fw4）共存，`fwmark` 防回环；清理与幂等。
- 单实例多 TUN Listener 共存与热重载；重建 Listener 后策略路由恢复。
- 单实例 DNS 全局性限制的回归测试；Dedicated Engine 的独立 DNS 隔离。
- LAN 入口绑定（接口/设备/MAC）、IPv6、PPP/PPPoE、多 WAN 交互。
- 高并发/长时间运行、ARM64 内存与启动时间、procd respawn 行为。
- 所有测试机地址、登录信息只保存在测试者本地，不进入仓库、CI 变量说明或提交历史；失败日志需脱敏。
- 入口：M1/M2 网络相关实现合入后；出口：清单逐项通过并记录环境版本，不声称未测项目已可用。

### 3.6 内核自动下载与更新

- 用本机 `httptest` 服务模拟发布元数据与资产：渠道/版本选择、镜像回退、SHA-256 校验、签名校验、解压与可执行性检查。
- 验证版本化安装目录、原子激活、保留回滚版本、激活后健康检查失败自动回滚、审计事件记录。
- 注入中断下载、损坏归档、权限不足、磁盘空间不足等失败场景；测试不得访问真实公网发布源。
- 入口：M1 内核管理实现后；出口：更新与回滚在本地模拟源下可重复通过。

### 3.7 安全与加固

- 默认仅监听回环地址；非回环绑定需显式配置并给出告警。
- 路径穿越（静态资源、WebUI 目录、内核安装路径）、请求大小限制、危险方法拒绝。
- 反向代理认证态、CSRF、CORS、WebSocket 来源校验；API/日志密钥脱敏（订阅 URL、节点凭据、Token）。
- 禁止 shell 拼接执行外部命令的代码审查与静态检查。
- 入口：M1 起持续；出口：发布前复核清单无高危项。

## 4. 后续目录规划

- `tests/integration/`：带 `//go:build integration` 构建标签的跨包集成测试（默认 `go test ./...` 不执行，需显式 `-tags integration`）。
- `tests/testdata/`：脱敏后的配置/订阅/内核元数据 fixture。
- `tests/openwrt/`：测试机验证清单与可复制的检查脚本（不包含主机地址与凭据）。
- 当前基线尚未启用上述目录；新增时保持本文件的约定与隐私要求。

## 5. 当前未验证项（如实记录）

- 真实 OpenWrt 测试机上的 TUN、策略路由、nftables/fw4 共存与热重载：属后续里程碑，本基线未执行。
- `-tags embedweb` 构建依赖 `web/dist`（该目录不入库）。已在本地用真实 `web/dist` 验证 `go build -tags embedweb`、`-tags embedweb` 下的 `go test`/`go vet`、嵌入二进制的 `/`、`/assets/*`、SPA 深链、API 404 与 `-web-dir` 覆盖，并用隔离副本验证了不同嵌入资源内容下的行为；CI 需先构建前端 artifact 才能重复该构建。未在 OpenWrt 目标设备上验证嵌入二进制。
- 单实例多进程同时迁移同一 SQLite 文件不做支持承诺（架构假设由 procd 管理单实例）；并发迁移的幂等逻辑已实现，但未做多进程压力测试。
- SSE/WebSocket、认证、业务端点与真实内核更新均尚未实现，暂无可执行的集成测试。
