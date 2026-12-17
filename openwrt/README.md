# TunFlow OpenWrt 安装包（0.1.0-alpha.2）

本目录提供 **OpenWrt 25.12.6 x86_64** 可安装的 TunFlow 体验版：一个 `tunflow` 二进制（内嵌 WebUI）+ procd 服务 + UCI 配置 + 卸载清理辅助脚本。Mihomo 内核仍由 TunFlow 在运行时下载、校验和运行，**不是**本软件包的依赖。0.1.0-alpha.2 包含多订阅管理、节点聚合与筛选、手动节点、真实 Mihomo 节点延迟检测，以及虚拟接口的节点模式。

> 这是 alpha 体验包，不是正式 Release。当前仅构建 x86_64；管理端只监听回环地址，没有认证，必须通过 SSH 端口转发或受控本机环境访问，不能暴露到 LAN/WAN。

## 安装

从 PR 的 GitHub Actions Artifact 下载 `tunflow-openwrt-x86_64-apk`（压缩包内包含 `.apk` 与 `sha256sums`），在路由器上安装：

```sh
scp tunflow-0.1.0_alpha2-r1.apk root@<router>:/tmp/
ssh root@<router>
apk update
apk add --allow-untrusted /tmp/tunflow-*.apk
```

包依赖会由软件源解析：`kmod-tun`、`ip-full`、`firewall4`、`ca-bundle`。安装完成后服务默认启用并启动，监听 `127.0.0.1:8080`。若需要手动管理：

```sh
/etc/init.d/tunflow start
/etc/init.d/tunflow stop
/etc/init.d/tunflow restart
/etc/init.d/tunflow enable
/etc/init.d/tunflow disable
```

## 配置与访问

UCI 配置在 `/etc/config/tunflow`：

- `tunflow.main.enabled`：是否随开机启动，默认 `1`
- `tunflow.main.listen`：Controller 监听地址，默认 `127.0.0.1:8080`
- `tunflow.main.data_dir`：SQLite、已校验压缩包和用户数据库，默认 `/srv/tunflow`
- `tunflow.main.runtime_dir`：解压后的 Mihomo 与运行时配置，默认 `/tmp/tunflow-runtime`

访问 WebUI 推荐使用 SSH 本地端口转发：

```sh
ssh -N -L 8080:127.0.0.1:8080 root@<router>
```

然后在本机浏览器打开 <http://127.0.0.1:8080>。首次使用先在“内核管理”下载并校验 Mihomo，再在“订阅”导入 Clash/Mihomo YAML（HTTPS URL 或本地文件），在“节点”搜索、筛选和测试节点延迟，最后到“虚拟接口”创建来源设备并选择“订阅节点”或仍使用手动 SOCKS5 出口。DNS 沿用原路径，不接管 UDP/IPv6。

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
2. 下载官方 OpenWrt **25.12.6 x86_64 SDK**；
3. 使用 `actions/setup-go` 提供 Go 1.27.5（SDK packages feed 的 Go 1.27.1 低于本项目 `go.mod` 要求），复制 `openwrt/` 为 SDK 包定义；
4. 通过 OpenWrt 的 `USE_SOURCE_DIR` 指向当前 checkout，在 SDK 中执行 `make package/tunflow/compile USE_SOURCE_DIR="$GITHUB_WORKSPACE"`；
5. 将生成的 `.apk` 与 `sha256sums` 上传为 Artifact。

前后端都来自同一个当前 checkout，不再下载固定提交的快照。本地构建时需先在同一 checkout 中执行 `cd web && npm ci && npm run build`，再在 OpenWrt SDK 中传入 `USE_SOURCE_DIR=/path/to/tunflow`。SDK 会通过符号链接把 `USE_SOURCE_DIR` 作为 `PKG_BUILD_DIR`；构建产物 `tunflow` 会写回该 checkout 根目录（已被 `.gitignore` 忽略）。

## 已知限制

- 仅 x86_64；仅单接口；无多接口、代理组、链式代理、复杂调度、LuCI、认证系统。
- 订阅只解析 YAML 顶层的 `proxies`，不接管 `rules`、`dns`、`tun` 等系统配置；刷新失败保留上一份节点，删除被接口引用的节点或订阅会被拒绝。
- 节点延迟检测使用 Mihomo 代理延迟接口，测试目标为 `https://www.gstatic.com/generate_204`，需要路由器能经所选节点访问该地址，并且本机已有已校验的 Mihomo 内核归档。
- 管理端保持回环监听，SSH 端口转发是当前推荐访问方式。
- 本包是 alpha 体验构建，不发布正式 Release。0.1.0-alpha.1 已由负责人完成实际安装验收；0.1.0-alpha.2 的安装、升级与卸载清理仍需以负责人设备验证为准。
