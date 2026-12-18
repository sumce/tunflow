# TunFlow OpenWrt 安装包（v0.0.1，r1）

本目录提供 **OpenWrt 25.12.6 x86_64 和 aarch64_generic** 的体验版包定义。安装包包含内嵌 WebUI 的 `tunflow`、procd 服务、UCI 配置、netifd 协议、LuCI 协议模块和卸载清理脚本。Mihomo 由 TunFlow 在运行时下载、校验和运行。

> 首个公开体验版从 `0.0.1` 开始编号。已安装 `0.1.0_alpha2-r13` 等开发包的设备切换到此版本属于降级。建议保留现有测试环境，先在独立环境试用。切换前参阅[备份与回退说明](../docs/operations.md#安装包升级与回退)。

## 安装

在路由器上运行 `cat /etc/apk/arch`，从 [v0.0.1 下载页](https://github.com/sumce/tunflow/releases/tag/v0.0.1) 下载对应的安装包和 `SHA256SUMS`。其他架构请勿安装。

| 架构 | 下载文件 |
| --- | --- |
| `x86_64` | `tunflow-0.0.1-r1-x86_64.apk` |
| `aarch64_generic` | `tunflow-0.0.1-r1-aarch64_generic.apk` |

以下演示首次安装。把示例主机名换成路由器管理地址，ARM64 设备把文件名中的 `x86_64` 改为 `aarch64_generic`。在管理电脑上传文件，使用包内原名作为目标文件名。

```sh
scp -O tunflow-0.0.1-r1-x86_64.apk root@router.example.invalid:/tmp/tunflow-0.0.1-r1.apk
ssh root@router.example.invalid
sha256sum /tmp/tunflow-0.0.1-r1.apk
```

核对输出与 `SHA256SUMS` 中对应架构的一行。只有确认来源、架构和摘要都正确后，才在路由器上安装本地体验包。

```sh
apk update
apk add --allow-untrusted /tmp/tunflow-0.0.1-r1.apk
```

包依赖会由软件源解析：`kmod-tun`、`ip-full`、`firewall4`、`ca-bundle`。安装完成后服务默认启用并启动，监听 `127.0.0.1:8080`。若需要手动管理：

```sh
/etc/init.d/tunflow start
/etc/init.d/tunflow stop
/etc/init.d/tunflow restart
/etc/init.d/tunflow enable
/etc/init.d/tunflow disable
```

### 在 LuCI 查看接口地址

安装包包含 `/lib/netifd/proto/tunflow.sh` 和 LuCI 协议显示模块。OpenWrt 25.12 在 netifd 启动时扫描协议脚本。**首次安装或从 r11 升级，建议在维护窗口重启一次路由器**，再启动原生接口。仅重启 TunFlow 或重载网络配置不会让已运行的 netifd 发现新脚本。安装过程不会主动重启整机网络。在此之前可在 TunFlow 读取 TUN 实际地址，旧接口仍可转发。

在 LuCI「网络 → 接口」找到对应的逻辑名。协议应显示 TunFlow。停止后保留映射，实时地址消失。详见[地址上报验证](../docs/spikes/010-native-addresses.md)。

## 配置与访问

UCI 配置在 `/etc/config/tunflow`：

- `tunflow.main.enabled`：是否随开机启动，默认 `1`
- `tunflow.main.listen`：Controller 监听地址，默认 `127.0.0.1:8080`
- `tunflow.main.data_dir`：SQLite、已校验压缩包和用户数据库，默认 `/srv/tunflow`
- `tunflow.main.runtime_dir`：解压后的 Mihomo 与运行时配置，默认 `/tmp/tunflow-runtime`

在私密的路由器 SSH 终端运行 `cat /srv/tunflow/access.json` 读取随机生成的本机口令。浏览器登录时使用 admin 或 viewer。自定义目录以 data_dir 为准。详见[计划、认证、升级与恢复](../docs/operations.md)。通过 SSH 本地端口转发访问 WebUI。

```sh
ssh -N -L 127.0.0.1:8080:127.0.0.1:8080 root@router.example.invalid
```

然后在本机浏览器打开 <http://127.0.0.1:8080>。概览页会显示真实的第一使用引导：在“内核管理”准备 Mihomo，在“订阅”导入 Clash/Mihomo YAML（HTTPS URL 或本地文件），在“节点”筛选并测试延迟，再在“虚拟接口”填写测试设备 IPv4、选择节点并启动。启动后在接口卡片点击“检测连接”，分别检查内核、TUN、策略路由、nftables、firewall4、出口连通性和代理出网。此旧版单来源模式不接管 UDP、IPv6 或 DNS。新建原生接口可在画布单独开启。完整操作步骤见 [快速开始](../docs/getting-started.md)。

## 数据保留与卸载

- 用户 SQLite 数据库和已校验内核归档位于 `data_dir`（默认 `/srv/tunflow`），升级或卸载不会删除。
- `/etc/config/tunflow` 标记为 conffile；卸载脚本还会在卸载过程中保护并恢复该配置，避免包管理器清理配置。
- 卸载前会先停止服务，并仅清理 TunFlow 自有网络资源：带 `comment "tunflow"` 的 fw4 规则、带标记的 `inet tunflow` 表、精确匹配的 fwmark/ip rule、带 `tunflow:` 所有权 alias 的 TUN 设备及其默认路由。无关路由、nft 表和 UCI 配置不会被删除。
- 卸载还会清理 `runtime_dir` 中 TunFlow 自有的临时子目录（`cores/`、`interfaces/`、`node-delay/`），但不会删除持久 `data_dir` 中的 SQLite 数据库、UCI 配置或已下载内核归档。`runtime_dir` 与 `data_dir` 重叠、为符号链接或系统级目录时会跳过该清理。

```sh
apk del tunflow
```

卸载后如不再需要数据，可手动删除 `data_dir` 下的数据库和压缩包。

## 构建

`.github/workflows/openwrt-apk.yml` 在 GitHub Actions Linux 环境中自动：

1. 从当前 checkout 构建 WebUI（`web/dist`）；
2. 下载官方 OpenWrt **25.12.6 x86/64 和 armsr/armv8 SDK**；
3. 使用 `actions/setup-go` 提供 Go 1.27.5（SDK packages feed 的 Go 1.27.1 低于本项目 `go.mod` 要求），复制 `openwrt/` 为 SDK 包定义；
4. 通过 OpenWrt 的 `USE_SOURCE_DIR` 指向当前 checkout，在 SDK 中执行 `make package/tunflow/compile USE_SOURCE_DIR="$GITHUB_WORKSPACE"`；
5. 将生成的 `.apk` 与 `sha256sums` 上传为 Artifact。

前后端都来自同一个当前 checkout，不再下载固定提交的快照。本地构建时需先在同一 checkout 中执行 `cd web && npm ci && npm run build`，再在 OpenWrt SDK 中传入 `USE_SOURCE_DIR=/path/to/tunflow`。SDK 会通过符号链接把 `USE_SOURCE_DIR` 作为 `PKG_BUILD_DIR`；构建产物 `tunflow` 会写回该 checkout 根目录（已被 `.gitignore` 忽略）。

## 已知限制

- 当前构建 x86_64 和 aarch64_generic。新接口通过 netifd 注册，管理界面独立于 LuCI。停止接口保留映射；卸载时，若无待提交网络改动，清理脚本会仅把有归属证据的已停止自有接口恢复为 `none`。
- 订阅只解析 YAML 顶层的 `proxies`，不接管 `rules`、`dns`、`tun` 等系统配置；刷新失败保留上一份节点，删除被接口引用的节点或订阅会被拒绝。
- 订阅请求使用 Clash/Meta 兼容 User-Agent，以便按客户端格式返回配置的机场提供 Clash/Mihomo YAML；只解析顶层 `proxies`，不支持 base64/HTML 或其他订阅格式。
- 运行中引入新出口时，Mihomo 先经候选节点访问下述延迟检测目标，失败后改试 `https://www.cloudflare.com/cdn-cgi/trace`。两者均失败时保留当前出口。兼容模式切换和重启时，原代理流量会短暂阻断。若重启或回滚失败，重新启动接口可恢复代理，点击“停止”可恢复正常路由。
- 节点延迟检测使用 Mihomo 代理延迟接口，测试目标为 `https://www.gstatic.com/generate_204`，需要路由器能经所选节点访问该地址，并且本机已有已校验的 Mihomo 内核归档。
- 接口“检测连接”是服务端分层检查；它不能证明指定 LAN 测试设备确实经过了 TUN。实际出网、出口地址变化、TUN 计数和未选中设备隔离必须在真实设备上确认。
- 管理端保持回环监听，SSH 端口转发是当前推荐访问方式。
- 本包是公开体验构建。物理设备的在线升级与实际出口仍需验证。

### 构建架构

CI 分别使用 x86/64 与 armsr/armv8 SDK，校验 SDK 摘要和生成的 ELF 架构。ARM64 产物为 aarch64_generic，以 `cat /etc/apk/arch` 和 `/etc/openwrt_release` 中的 DISTRIB_ARCH 为准。实测 armsr/armv8 上 `apk --print-arch` 只显示 aarch64，不能据此区分不同 ARM64 软件包。其他 ARM64 优化目标需要对应 SDK。安装前先查校验值和包架构，不能只凭处理器名称判断。
