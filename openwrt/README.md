# TunFlow OpenWrt 打包骨架（draft）

> **状态：draft / 未验证，当前不可构建。**
>
> - 尚未在任何 OpenWrt SDK 中执行过 `make package/tunflow/compile`，也没有产出过 `.apk` / `.ipk` 安装包。
> - 尚未在真实 OpenWrt 设备上安装或运行过这里的 procd 服务。
> - 没有已发布的源码归档、固定提交或预构建 WebUI 归档；Makefile 中的 `TODO_*` 占位符未填写前，包无法下载和编译。
> - 本目录只是 M5（OpenWrt 打包与加固）的起点，**不要**把它当作可用的发布包。真实构建结果和阻塞点必须以下文“后续 SDK 验证步骤”的实测为准。

## 1. 目标与范围

- 交付形态：由目标 OpenWrt SDK **自动产出**该版本对应的包格式——OpenWrt 25.12 起默认使用 `apk`（`.apk`），较早的 opkg 版本产出 `.ipk`。本目录不手工打 `.ipk`/`.apk`，也不包含签名配置。
- 目标平台：优先 OpenWrt 25.12.x x86_64，随后 ARM64（见 [路线图 M5](../docs/roadmap.md)）。
- 当前范围：单二进制 `tunflow` + procd init 脚本 + 默认 UCI 配置的打包骨架。WebUI 嵌在二进制中，路由器上不需要 Node.js。
- 明确不做：发布工作流、自动签名、密钥/凭据、将 Mihomo 作为软件包依赖（内核由 TunFlow 在运行时自行下载、校验、安装和回滚）、LuCI 应用、软件源提交。

## 2. 目录结构

```text
openwrt/
├── Makefile              # OpenWrt 包定义（draft，含 TODO）
├── files/
│   ├── tunflow.init      # procd init 脚本：读取 UCI、启动 /usr/bin/tunflow
│   └── tunflow.config    # /etc/config/tunflow 默认值（UCI）
└── README.md             # 本文档
```

在 SDK 中验证时，把整个 `openwrt/` 复制为 `<SDK>/package/tunflow/`，使 `Makefile` 位于 `<SDK>/package/tunflow/Makefile`，`files/` 位于其同级目录。详见第 7 节。

## 3. 包内容与依赖

### 3.1 安装内容

| 路径 | 来源 | 说明 |
| --- | --- | --- |
| `/usr/bin/tunflow` | Go 构建产物 | 单个二进制，内嵌 WebUI（`-tags embedweb`） |
| `/etc/init.d/tunflow` | `files/tunflow.init` | procd 服务脚本 |
| `/etc/config/tunflow` | `files/tunflow.config` | UCI 服务级配置，标记为 conffile |
| `/srv/tunflow/` | 运行时由 init 脚本创建（`0700`） | SQLite 数据库 `tunflow.db`；M1+ 起还用于存放下载的 Mihomo 内核。不随包安装 |

### 3.2 运行时依赖

| 依赖 | 作用 |
| --- | --- |
| `kmod-tun` | 提供 `/dev/net/tun` 与 TUN 设备支持 |
| `ip-full` | 策略路由、独立路由表、`ip rule`/`ip route` 操作（BusyBox `ip` 功能不完整） |
| `firewall4` | 系统 nftables 基线；TunFlow 使用独立表/链与之共存，不替换 fw4 |
| `ca-bundle` | 下载与更新 Mihomo 内核、访问 HTTPS 订阅/镜像时校验服务端证书 |
| `$(GO_ARCH_DEPENDS)` | 目标架构需为 Go 支持的架构 |

说明：

- **不依赖 `mihomo` 包**：内核由 TunFlow 自行下载、校验、切换、回滚；“内核更新”失败不应影响 TunFlow 自身包升级（见架构文档与 ADR-0003）。
- 不依赖 `nodejs`、`docker`、外部数据库、`curl`/`wget`（M1+ 的内核/订阅下载由 Go 的 HTTP 客户端完成）。
- 构建期需要 OpenWrt packages feed 中的 `golang1.27/host`（`go.mod` 要求 Go 1.27.5）。OpenWrt 25.12 的 packages feed 同时提供 `golang1.26`（默认）和 `golang1.27`，因此 Makefile 显式请求 `golang1.27/host`；若 SDK 的 packages feed 未提供该项，需要先更新/安装 feed，或调整该行。
- 当前的 Go 包构建宏默认 `CGO_ENABLED=1`。TunFlow 依赖（如 `modernc.org/sqlite`）是纯 Go 的，预期不引入 cgo 外部库，但产物最终是静态还是动态链接 musl、以及二进制体积，**尚未在 SDK 中检查**；架构上更希望做到 `CGO_ENABLED=0`，是否需要覆写构建参数留待 SDK 验证时决定。

## 4. procd / UCI 约定

### 4.1 UCI 配置（`/etc/config/tunflow`）

UCI 只保存**服务级**配置；虚拟接口、订阅、节点、路由、Revision 等业务模型保存在 TunFlow 的 SQLite 中，通过 API/WebUI 管理，不写入 UCI。

```uci
config tunflow 'main'
	option enabled '1'
	option listen '127.0.0.1:8080'
	option data_dir '/srv/tunflow'
```

| 选项 | 默认值 | 说明 |
| --- | --- | --- |
| `enabled` | `1` | `0` 时 init 脚本不启动实例；`stop` 仍可执行 |
| `listen` | `127.0.0.1:8080` | Controller 监听地址，传给 `-listen`。当前没有认证，**不要**直接绑定 LAN/WAN |
| `data_dir` | `/srv/tunflow` | SQLite 与下载内核所在目录，传给 `-data-dir`；init 脚本以 `0700` 创建 |

`tunflow.config` 中还以注释形式预留了 `core_mirror`、`update_channel` 等服务级选项；当前 Controller 没有对应参数/环境变量，init 脚本也**不会**传递它们，等后端实现后再启用。

`data_dir` 选择 `/srv/tunflow` 的原因：OpenWrt 上 `/var`、`/tmp` 位于内存（`tmpfs`），重启或断电会丢失 SQLite 数据；`/srv` 适合作为持久化数据/外置存储挂载点。不确定 `/srv` 是否位于持久化 overlay 或容量是否足够时，请把 `data_dir` 指到 extroot/USB 等持久挂载点。若 `/srv` 不存在，init 脚本会在可写 overlay 上 `mkdir -p` 创建。

### 4.2 init 脚本行为

- `USE_PROCD=1`，服务名 `tunflow`；`START=95`（网络与防火墙就绪后启动），`STOP=10`。
- 读取 UCI：`enabled`（`config_get_bool`，默认 `1`）、`listen`、`data_dir`。`enabled=0` 时不创建 procd 实例。
- 校验 `listen`/`data_dir` 非空；`mkdir -p "$data_dir"` 并 `chmod 0700`；日志通过 `logger -t tunflow` 写入 syslog。
- 启动命令：`/usr/bin/tunflow -listen <listen> -data-dir <data_dir>`。不传 `-web-dir`，因为 WebUI 已嵌入二进制。
- `procd_set_param respawn`：使用 procd 默认策略（阈值 3600s、超时 5s、重试 5 次）。
- `procd_set_param term_timeout 10`：给 Controller 足够时间优雅退出并关闭 SQLite。
- `procd_set_param limits nofile="4096 4096"`、`stdout 1`、`stderr 1`（日志进 syslog）。
- `procd_set_param file /etc/config/tunflow` 记录配置文件；`service_triggers` 中 `procd_add_reload_trigger tunflow` 使 `uci commit tunflow` 触发 `/etc/init.d/tunflow reload`。
- `reload_service()` 目前执行 `stop` + `start`。TunFlow 尚无 SIGHUP 热重载；`listen`/`data_dir` 变更需要重启，运行状态保存在 SQLite 中。

安装/卸载时的包管理行为：OpenWrt 的 `default_postinst()` 会在安装时自动 enable 并（全新安装时）启动包内 init 脚本，`default_prerm()` 会在卸载时停止并 disable 它（不同版本/升级场景行为略有差异）。由于默认 `enabled '1'`，安装完成后服务可能已自动监听 `127.0.0.1:8080`；若需要手动控制，请先把 `enabled` 设为 `0` 并 `/etc/init.d/tunflow stop`。该行为尚未在 25.12 设备上实测。

常用运维命令（在设备上）：

```sh
/etc/init.d/tunflow enable        # 开机自启（安装后通常已自动 enable）
/etc/init.d/tunflow start
/etc/init.d/tunflow reload        # uci commit 后也可自动触发
/etc/init.d/tunflow stop
uci show tunflow
logread -e tunflow
```

### 4.3 权限与安全

- 服务以 **root** 运行：TUN 设备、策略路由、nftables 均需要 root；当前没有降权或 jail。
- Controller 默认只监听 `127.0.0.1:8080`；**当前版本没有认证/授权**，不得直接暴露到 LAN/WAN。生产环境需要由 uhttpd/rpcd 或等价反向代理提供认证入口（M5 规划）。
- 数据目录权限由 init 脚本收紧到 `0700`；密钥、订阅 URL、节点凭据不得写入仓库文件或日志。
- 本目录不包含任何密钥、测试机地址或真实网络配置；也不配置包签名。

## 5. 构建设计

### 5.1 OpenWrt Go 构建宏

当前 OpenWrt（21.02–25.12 的 openwrt 主仓库均**没有** `include/golang.mk`）；Go 包的构建宏位于 packages feed 的 `lang/golang/golang-package.mk`（即过去 `golang.mk` 的现行形态，变量如 `GO_PKG`、`GO_PKG_BUILD_PKG`、`GO_PKG_TAGS`、`GO_PKG_LDFLAGS_X` 均由它提供）。因此 `openwrt/Makefile`：

```makefile
GO_PACKAGE_MK:=$(TOPDIR)/feeds/packages/lang/golang/golang-package.mk
...
include $(INCLUDE_DIR)/package.mk
include $(GO_PACKAGE_MK)
```

若 SDK 中找不到该文件，Makefile 会以明确错误提示先执行 `./scripts/feeds update packages && ./scripts/feeds install -a -p packages`。

主要变量：

| 变量 | 值 | 说明 |
| --- | --- | --- |
| `PKG_BUILD_DEPENDS` | `golang1.27/host` | 与 `go.mod` 的 `go 1.27.5` 匹配；25.12 的默认 `golang` 是 1.26 |
| `GO_PKG` | `github.com/sumce/tunflow` | 模块路径（与正式仓库一致） |
| `GO_PKG_BUILD_PKG` | `github.com/sumce/tunflow/cmd/tunflow` | 只构建 Controller 入口 |
| `GO_PKG_TAGS` | `embedweb` | 启用 `web/embed.go` 的 `//go:embed all:dist` |
| `GO_PKG_LDFLAGS_X` | `main.version=$(PKG_VERSION)` | 注入 `cmd/tunflow/main.go` 的版本变量（符号已与后端确认） |
| `PKG_BUILD_PARALLEL` | `1` | 并行构建 |
| `PKG_BUILD_FLAGS` | `no-mips16` | 避免 MIPS16 对 Go 产物的影响 |

安装阶段使用 `$(GO_PKG_BUILD_BIN_DIR)/tunflow`，与 OpenWrt 其他 Go 包（如 tailscale、sing-box、AdGuardHome）一致。

### 5.2 源码与 `web/dist` 的构建问题

**问题**：`-tags embedweb` 在编译时要求 `web/dist` 存在（`web/embed.go`: `//go:embed all:dist`），而 `web/dist` 被 `.gitignore` 忽略、不随 git 源码存在；OpenWrt SDK 构建环境也不提供 Node.js。因此不能只靠 `PKG_SOURCE_PROTO:=git` 的裸源码完成构建。

**本 draft 的选择**（沿用 OpenWrt packages feed 中 AdGuardHome 的做法）：

1. 主源码用 `PKG_SOURCE_PROTO:=git` + `PKG_SOURCE_VERSION` 固定到完整 commit SHA。
2. 额外下载预构建的前端归档 `tunflow-web-dist-<PKG_VERSION>.tar.gz`（`Download/tunflow-web-dist`），在 `Build/Prepare` 中解包到 `$(PKG_BUILD_DIR)`。
3. 归档布局约定：**顶层为 `web/dist/...`**，解包后得到 `$(PKG_BUILD_DIR)/web/dist/index.html`；`Build/Prepare` 会检查该文件，不满足时报错。
4. 前端归档必须与 `PKG_SOURCE_VERSION` 指向同一 commit（同一个发布版本）；当前没有发布工作流，因此由后续 M5 发布步骤负责构建并上传（`web/` 下 `npm ci && npm run build`，再把 `web/dist` 打成上述布局的 tar.gz）。

**备选方案**（未采用，记录以便后续决策）：

- 发布“源码归档”时把 `web/dist` 一并打入同一个 tarball，Makefile 改为普通 `PKG_SOURCE` + `PKG_HASH`。优点是只有一个下载、版本一致性天然保证；缺点是源码归档混入生成物，且需要发布流程先构建前端。
- 在 OpenWrt 构建中调用 Node.js 现场构建前端。需要 SDK/宿主机提供 Node 工具链，增加构建依赖与时间，也不是 OpenWrt SDK 的标准做法，暂不采用。

**CI 与本目录的关系**：`.github/workflows/ci.yml` 的 `web` job 产出 `web-dist` artifact 仅供同一次 workflow 的 `embedded-binary` job 验证单二进制构建；GitHub Actions artifact 会过期、需要登录下载，**不能**直接作为 OpenWrt 包的 `WEB_DIST_URL`。`ci.yml` 不构建 OpenWrt 包，也不做发布/签名。

### 5.3 CI 工作流摘要（`.github/workflows/ci.yml`）

- 触发：`push` 与 `pull_request`；顶层 `permissions: contents: read`；`concurrency` 按 workflow + ref 分组，PR 上取消旧运行。
- `web`：Node 24（`actions/setup-node@v7`，npm 缓存指向 `web/package-lock.json`），在 `web/` 执行 `npm ci`、`npm run lint`、`npm run build`，上传 `web/dist` 为 artifact `web-dist`。
- `go`：Go 版本来自 `go.mod`（`actions/setup-go@v7` 的 `go-version-file`），`CGO_ENABLED=0`，执行 `go test ./...`、`go vet ./...`、`go build ./cmd/tunflow`。
- `embedded-binary`：`needs: [web, go]`；下载 `web-dist` 到 `web/dist`，校验 `web/dist/index.html`，执行 `CGO_ENABLED=0 go build -tags embedweb -o bin/tunflow ./cmd/tunflow`，上传 `tunflow-linux-amd64` artifact。
- 不包含密钥、签名或发布步骤。action 主版本为 `actions/checkout@v7`、`actions/setup-go@v7`、`actions/setup-node@v7`、`actions/upload-artifact@v7`、`actions/download-artifact@v8`（2026-12 时上游最新稳定主版本）。

## 6. 当前阻塞点与 TODO

| # | 阻塞点 / TODO | 位置 | 解除条件 |
| --- | --- | --- | --- |
| 1 | 仓库地址已确定为 `sumce/tunflow`，但尚未创建对应版本的源码 pin 与发布归档 | `PKG_SOURCE_VERSION`、`PKG_MIRROR_HASH`、`WEB_DIST_*` | 首次发布时固定完整 commit SHA，并发布源码与 WebUI 归档 |
| 2 | 没有已发布源码归档或固定提交 | `PKG_SOURCE_VERSION:=TODO_REPLACE_WITH_FULL_COMMIT_SHA` | 填 40 位 commit SHA |
| 3 | 下载完整性未固定 | `PKG_MIRROR_HASH:=skip` | 首次下载后填真实 sha256（如 `make package/tunflow/check FIXUP=1`） |
| 4 | 没有预构建 WebUI 归档 | `WEB_DIST_URL`、`WEB_DIST_HASH` | 发布 `tunflow-web-dist-<ver>.tar.gz`（顶层 `web/dist/`），填目录 URL（以 `/` 结尾）与 sha256；与源码 pin 同 commit |
| 5 | 版本号未定稿 | `PKG_VERSION:=0.1.0`；`cmd/tunflow/main.go` 默认 `"0.1.0-dev"` | 首次发布时统一版本号、tag 与 ldflags |
| 6 | 维护者信息为占位 | `PKG_MAINTAINER` | 提交 feed 前填真实维护者与联系方式 |
| 7 | Go 1.27 构建工具链可用性未验证 | `PKG_BUILD_DEPENDS:=golang1.27/host` | 在目标 SDK 的 packages feed 中存在 `golang1.27`（25.12 已提供）；否则更新 feed 或调整 |
| 8 | 未验证包格式、架构与构建 | 整个 Makefile | 在 25.12 x86_64 SDK 成功产出 `.apk`（或 opkg SDK 的 `.ipk`），再扩展 ARM64 |
| 9 | cgo/链接方式与产物体积未检查 | `golang-package.mk` 默认 `CGO_ENABLED=1` | SDK 构建后检查 `file`/`ldd`/体积；决定是否需强制 `CGO_ENABLED=0` |
| 10 | init 脚本未在 BusyBox ash / procd 下执行 | `files/tunflow.init` | 在 OpenWrt 设备上验证 start/stop/reload/enable/重启自启/日志 |
| 11 | UCI 约定未在设备上验证 | `files/tunflow.config` | 用 `uci show tunflow`、`uci commit`、`/etc/init.d/tunflow reload` 实测 `config.change` 触发 |
| 12 | 数据目录策略未实测 | `/srv/tunflow` | 验证 overlay 持久化、空间、升级/卸载后数据保留策略；必要时改默认值或文档 |
| 13 | 运行时功能依赖尚未实现 | 本包 | TUN 生命周期、策略路由、nftables/fw4 共存、内核下载均在 M1+ 实现；当前包只能运行 M0 Controller 骨架（健康检查/WebUI） |
| 14 | `firewall4`/`ip-full` 依赖在目标镜像中的实际组合未验证 | `DEPENDS` | 在干净 25.12 镜像上安装并确认无冲突、fw4 仍正常 |
| 15 | 本地构建验证缺失 | 全部 | Windows 工作机不能运行 OpenWrt SDK；需要 Linux 环境按第 7 节执行 |

## 7. 后续 SDK 验证步骤

以下步骤是**待执行**计划，不是已经通过的验证。建议在 Linux 构建机/容器中进行；先 x86_64，再 ARM64。不要把测试机地址、账号、订阅凭据写进仓库或日志。

### 7.1 准备 SDK 与 packages feed

1. 下载并解压对应目标（如 OpenWrt 25.12.x x86_64）的 SDK。
2. 安装 packages feed（`golang-package.mk` 与 `golang1.27/host` 都来自这里）：

   ```sh
   ./scripts/feeds update packages
   ./scripts/feeds install -a -p packages
   ls feeds/packages/lang/golang/   # 应包含 golang-package.mk 与 golang1.27/
   ```

### 7.2 放入包定义并填写 TODO

1. 复制本目录：

   ```sh
   cp -a /path/to/tunflow/openwrt <SDK>/package/tunflow
   ```

2. 填写 `package/tunflow/Makefile` 的 TODO：`PKG_SOURCE_VERSION`（完整 SHA）、`PKG_SOURCE_URL`、`WEB_DIST_URL`（发布目录 URL，以 `/` 结尾；文件名由 `tunflow-web-dist-$(PKG_VERSION).tar.gz` 决定）、`WEB_DIST_HASH`；并确认源码与前端归档来自同一 commit。
3. 准备前端归档（未来发布步骤，当前手工验证可这样做）：在源码仓库执行 `cd web && npm ci && npm run build`，把 `web/dist` 以顶层 `web/dist/` 布局打成 `tunflow-web-dist-0.1.0.tar.gz`，放到可下载位置并填入 URL/哈希。
4. 下载并校验源码与前端归档：

   ```sh
   make package/tunflow/download V=s
   make package/tunflow/check V=s          # 检查哈希；必要时加 FIXUP=1 修正 Makefile 哈希
   ```

   发布前必须把 `PKG_MIRROR_HASH` 从 `skip` 换成真实 sha256。

### 7.3 构建

```sh
make menuconfig     # 选择目标平台；Network → tunflow；保存
make defconfig
make package/tunflow/compile V=s -j"$(nproc)"
```

检查：

- 是否成功下载/构建 `golang1.27/host`，并因 `GO_PKG_TAGS=embedweb` 编译通过（无 `pattern all:dist: no matching files` 之类错误）。
- 产物位置：通常在 `bin/packages/<arch>/base/` 下，扩展名由 SDK 决定（25.12 为 `.apk`，旧版为 `.ipk`）；以实际输出为准。
- 记录 `file`、`ldd`（如可用）、`ls -lh` 的二进制信息，确认链接方式与体积是否符合预期。
- 失败时保留完整错误日志，并回填到本文档“阻塞点”或 `docs/spikes/` 的验证记录，不要声称“已在 SDK 中构建成功”。

### 7.4 在测试设备上安装与验证

仅在测试环境执行，不记录设备地址/凭据。以 25.12（apk）为例：

```sh
# 将本地构建的包复制到测试设备后（文件名以实际为准）
apk add --allow-untrusted ./tunflow-*.apk

uci show tunflow
/etc/init.d/tunflow enable
/etc/init.d/tunflow start
logread -e tunflow
wget -qO- http://127.0.0.1:8080/api/v1/health
wget -qO- http://127.0.0.1:8080/ | head        # 应返回内嵌 WebUI
```

待验证项：

- `start_service` 能在 BusyBox ash + procd 下创建 `/srv/tunflow`（`0700`）并启动进程；`ubus call service list` 可见 `tunflow` 实例。
- `uci set tunflow.main.listen=...` + `uci commit tunflow` 能触发 reload；`/etc/init.d/tunflow reload` 生效。
- `enabled=0` 时 start 不启动实例；`stop`、`disable`、重启自启、卸载后进程清理正常。
- `/etc/config/tunflow` 作为 conffile 在升级时保留；`/srv/tunflow` 数据保留策略符合预期。
- 若为 opkg SDK，改用 `opkg install ./tunflow_*.ipk` 验证 `.ipk` 路径。
- 仅当 M1+ 运行时能力实现后，才在实验室验证 TUN、策略路由、nftables/fw4 共存与内核下载；当前 M0 骨架不提供这些功能，不能据此宣称 M5 验收通过。

### 7.5 记录与收尾

- 将 SDK 版本、目标架构、包格式、构建日志摘要、设备验证结果写入 `docs/spikes/` 或 M5 验收记录，并把本 README 的状态从 draft 更新为实测状态。
- 在真实结果出现前，保持“未在 SDK 中验证”的表述。

## 8. 安全与发布边界

- 本目录不包含发布工作流、自动签名或任何密钥；本地构建出的包未签名，安装时需要包管理器的允许未信任选项。不要把它当作官方签名发布物。
- 不得在 Makefile、README、测试脚本或提交中写入测试机地址、账号、密码、SSH 密钥、订阅 URL 或节点凭据。
- 当前 Controller 无认证；即使包可安装，也只能在受控测试网络或通过认证反向代理访问。
- 修改 nftables/firewall4、路由或 TUN 的验证必须在实验环境进行；不要在生产路由器上首次尝试。

## 9. 已验证与未验证项

**本机已做的静态检查（不构成 OpenWrt 构建验证）**：

- `openwrt/files/tunflow.init`：在 Windows 的 Git Bash 下通过 `sh -n` 与 `bash -n` 语法检查；未在 BusyBox ash 或 procd 环境中运行。
- `openwrt/files/tunflow.init`：用临时 shell 桩（stub `config_*`、`procd_*`、`logger`、`stop`/`start`）在 Git Bash 中执行了 16 条逻辑断言：`enabled=1` 时读取 UCI 并以 `-listen`/`-data-dir` 启动、`enabled=0` 不创建实例、空 `listen` 报错、缺省值回退到 `127.0.0.1:8080`、`reload` 先 stop 再 start、注册 `tunflow` reload 触发器，全部通过。桩测试只验证脚本自身逻辑，不等于真实 procd/UCI 行为。
- `.github/workflows/ci.yml`：使用 `actionlint v1.7.12` 本地静态检查通过；首次 `main` 推送已在 GitHub Actions 上通过 WebUI、Go 与 embedded-binary 三个 job（[run 50045193953](https://github.com/sumce/tunflow/actions/runs/50045193953)）。该 CI 不构建 OpenWrt 包，因此不代表任何 SDK 验证结果。
- CI 中的 Go 命令已在本机用 Go 1.27.5 + `CGO_ENABLED=0` 实际执行：`go test ./...`、`go vet ./...`、`go build ./cmd/tunflow` 均通过；`CGO_ENABLED=0 go build -tags embedweb -o bin/tunflow ./cmd/tunflow` 在一个临时副本（使用占位 `web/dist`，未改动仓库）中构建成功，启动后 `/api/v1/health`、内嵌首页、静态资源与 SPA 回退均正常；`-ldflags "-X main.version=0.1.0"` 也验证可覆盖版本号（`TunFlow controller 0.1.0`）。这验证了 CI 的 Go/嵌入构建命令与 Makefile 的 `main.version` 注入方式，但**不等于**真实 WebUI 产物或 GitHub Actions 已跑通。
- `openwrt/Makefile`：仅人工对照 OpenWrt 25.12 的 `golang-package.mk`、`download.mk`、`procd.sh` 与官方包（AdGuardHome、tailscale、sing-box）编写；**未在 SDK 中解析或构建**。
- 未运行 `make`、未下载源码/前端归档、未产出 `.ipk`/`.apk`、未在 OpenWrt 设备上安装。

**参考实现（上游）**：

- [OpenWrt packages: golang-package.mk（openwrt-25.12）](https://github.com/openwrt/packages/blob/openwrt-25.12/lang/golang/golang-package.mk)
- [OpenWrt packages: AdGuardHome Makefile（预构建前端 + Download/Build/Prepare 模式）](https://github.com/openwrt/packages/blob/openwrt-25.12/net/adguardhome/Makefile)
- [OpenWrt packages: tailscale Makefile（golang1.27/host、GO_PKG_LDFLAGS_X、install）](https://github.com/openwrt/packages/blob/openwrt-25.12/net/tailscale/Makefile)
- [OpenWrt: include/download.mk（Download 框架与 PKG_MIRROR_HASH）](https://github.com/openwrt/openwrt/blob/openwrt-25.12/include/download.mk)
- [OpenWrt: procd.sh（procd_set_param / procd_add_reload_trigger）](https://github.com/openwrt/openwrt/blob/openwrt-25.12/package/system/procd/files/procd.sh)
- [OpenWrt Wiki: procd init scripts](https://openwrt.org/docs/guide-developer/procd-init-scripts)
- [OpenWrt Wiki: apk package manager（25.12 起）](https://openwrt.org/docs/guide-user/additional-software/apk)
