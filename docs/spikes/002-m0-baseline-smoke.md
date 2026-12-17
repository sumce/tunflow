# Spike 002：M0 开发基线验证（本地 / CI / OpenWrt）

> 状态：完成  
> 日期：2026-12-17  
> 范围：Go Controller 骨架、SQLite、内嵌 WebUI、CI 与 OpenWrt 上的临时二进制运行；不包含 TUN、Mihomo 或内核更新。

## 1. 验证目标

确认 M0 基线的实际可运行性，而不是只看代码是否编译：

- 本地 Go 检查、前端 lint/typecheck/build 是否通过。
- 单二进制是否确实内嵌真实 WebUI，并正确处理嵌套路由和缺失资源。
- OpenWrt 目标上能否直接运行该二进制。
- CI 工作流是否能在 GitHub 上首次跑通。

## 2. 本地验证

环境：Windows 开发机，Go 1.27.5，Node v26.14.0 / npm 11.21.3。

通过的检查：

- `CGO_ENABLED=0 go test ./...`
- `go vet ./...`
- `gofmt -l cmd internal tests web`（无输出）
- `npm run lint`（oxlint，0 warnings / 0 errors）
- `npm run typecheck`
- `npm run build`（真实 Vite 产物约 467 KB 主 JS + 256 KB 懒加载拓扑 JS + 56 KB CSS）
- `CGO_ENABLED=0 go build -tags embedweb ./cmd/tunflow`
- 同一份源码交叉编译 `linux/amd64` 与 `linux/arm64` 的 `embedweb` 二进制均成功（约 18 MB）。

Windows 嵌入式二进制冒烟：

- `GET /api/v1/health` → `{"status":"ok","name":"tunflow","version":"0.1.0-dev","time":"..."}`
- `GET /api/v1/system/info` → `webUIEmbedded=true, webUISource=embedded`
- `/` 与 SPA 路径 `/interfaces` 返回内嵌 `index.html`；`/assets/missing.js` 为 404；`/api/v1/nope` 为 JSON 404。
- 启动时创建 SQLite 数据库并写入迁移。
- 使用无头 Edge 截取概览页验证主题、布局和 Controller 在线状态的实际渲染（截图保存在本地未跟踪文件，不随仓库发布）。

已知非阻断项：Vite 构建时报告来自 `@xyflow/react` 传递依赖 `react-compiler-runtime` 的 `"use no memo"` 模块级指令提示；构建成功，不影响运行。

## 3. GitHub Actions

仓库首次 `main` 推送触发 CI 并全部通过（[run 50045193953](https://github.com/sumce/tunflow/actions/runs/50045193953)）：

- WebUI (Node 24)：`npm ci`、lint、build、上传 `web-dist`。
- Go：`go test ./...`、`go vet ./...`、`go build ./cmd/tunflow`，`CGO_ENABLED=0`。
- Embedded binary：下载与本次构建一致的 `web/dist`，`go build -tags embedweb` 成功并上传二进制 artifact。

CI 不构建 OpenWrt 软件包，因此此次通过不构成 SDK 打包或真机安装验证。

## 4. OpenWrt 临时运行

环境与 [Spike 001](001-tun-runtime.md) 相同：OpenWrt 25.12.6 x86_64，Linux 6.12.112，Mihomo 验证已清理。

使用的二进制：

- `linux/amd64`，`CGO_ENABLED=0`，`-tags embedweb`，约 18.8 MB。
- SHA-256：`00689053ca621285d0e10245ec9f95c327df7881d730106a588177b9cfa5fdca`。

在测试机上仅使用 `/tmp/tunflow-m0-smoke` 运行，没有安装为软件包或 procd 服务，没有修改 `/etc/config/network`、`/etc/config/firewall` 或持久化目录：

```sh
/tmp/tunflow-m0-smoke/tunflow \
  -listen 127.0.0.1:18081 \
  -data-dir /tmp/tunflow-m0-smoke/data
```

结果：

```text
GET /api/v1/health        -> {"status":"ok","name":"tunflow","version":"0.1.0-dev","time":"2026-12-17T11:49:17Z"}
GET /api/v1/system/info   -> {"name":"tunflow","version":"0.1.0-dev","goVersion":"go1.27.5","os":"linux","arch":"amd64","webUIEmbedded":true,"webUISource":"embedded"}
GET /                        -> 200，1798 bytes，内嵌 index.html
GET /interfaces              -> 200，SPA fallback
GET /api/v1/nope             -> 404
数据目录                      -> 自动创建，生成 tunflow.db
```

测试后进程已停止，`/tmp/tunflow-m0-smoke` 已删除。

## 5. 结论与边界

- M0 控制器、SQLite、内嵌 WebUI 和单二进制交付路径在本地、GitHub Actions 与 OpenWrt x86_64 上均验证可运行。
- OpenWrt SDK 打包、apk/ipk 产物、procd/UCI 安装和开机自启仍未验证；相关状态保持“draft/未验证”。
- 认证、TUN、策略路由、nftables、Mihomo 进程与内核自动更新尚未实现，不能由本次基线验证推断这些能力可用。
- 下一步进入 M1 单接口纵向切片，实现内核下载/校验/激活与单接口运行时。

## 6. 证据

- [Spike 001：单实例多 TUN 验证](001-tun-runtime.md)
- [GitHub Actions CI run](https://github.com/sumce/tunflow/actions/runs/50045193953)
