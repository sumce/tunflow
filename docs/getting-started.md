# 在 OpenWrt 上试用单设备代理

> **v0.0.1 公开体验版 · OpenWrt 25.12.6 x86_64 / aarch64_generic**
>
> 只让一台指定测试设备经过 OpenWrt，其他设备保持原网络路径。

**本页以单来源兼容模式为例。** 「测试设备」填写客户端 IPv4，用来限制本次试用的作用范围。使用原生逻辑接口请在安装后转到[画布编排](canvas.md)，由 OpenWrt 选择入口。兼容模式可从「虚拟接口」中选择「添加单来源兼容接口」。

以下步骤覆盖安装、导入节点、启动与验证、切换、恢复和卸载。示例地址需按本地环境替换。

## 0. 先了解当前范围

单来源兼容模式的试用范围如下。

- **单个虚拟接口**（不能同时创建多个）。
- **一个来源 IPv4 地址的 TCP 流量**进入所选出口（订阅/手动节点，或手动 SOCKS5）。
- Mihomo 使用 TUN 模式，保持 `auto-route: false`。TunFlow 为本次试用维护自有策略路由、nftables 标记和最小 firewall4 放行规则。
- DNS 沿用原路径；UDP 与 IPv6 不接管。因此浏览器使用 QUIC/UDP、或站点走 IPv6 时，流量可能不经过代理；这是当前已知边界。
- 多接口、代理组、链式代理、集合和协议选项见[原生画布](canvas.md)。
- OpenWrt 包默认启用登录。在路由器 SSH 终端读取 `/srv/tunflow/access.json` 中的 admin 或 viewer 密码。管理地址只监听回环。

## 1. 安装或升级 OpenWrt APK

**安装前请先检查版本。** 公开版本从 `0.0.1` 开始编号。如果已安装 `0.1.0_alpha2-r13` 等开发包，切换到此版本属于降级。建议保留原包，先查看[备份与回退说明](operations.md#安装包升级与回退)。

首次安装时，在路由器上运行 `cat /etc/apk/arch`。从 [v0.0.1 下载页](https://github.com/sumce/tunflow/releases/tag/v0.0.1) 下载对应架构的 APK 和 `SHA256SUMS`。以下以 x86_64 为例，ARM64 设备将源文件名中的 `x86_64` 替换为 `aarch64_generic`。在管理电脑上将 `router.example.invalid` 替换为实际管理地址，上传包并登录路由器。

```sh
scp -O tunflow-0.0.1-r1-x86_64.apk root@router.example.invalid:/tmp/tunflow-0.0.1-r1.apk
ssh root@router.example.invalid
```

在路由器上计算包的 SHA-256，与 `SHA256SUMS` 中对应架构的摘要核对。

```sh
sha256sum /tmp/tunflow-0.0.1-r1.apk
```

仅在确认构建来源可信且摘要相同后安装。`--allow-untrusted` 允许安装此体验包，摘要检查不能代替来源验证。

```sh
apk update
apk add --allow-untrusted /tmp/tunflow-0.0.1-r1.apk
```

软件包从 OpenWrt 软件源解析 `kmod-tun`、`ip-full`、`firewall4` 和 `ca-bundle`。Mihomo 内核由 TunFlow 在 WebUI 中下载和校验。

安装完成后检查服务和健康接口：

```sh
pgrep -a tunflow
curl -u viewer http://127.0.0.1:8080/api/v1/health
logread -e tunflow | tail -n 20
```

`health` 应返回 `"status":"ok"`。常用服务操作：

```sh
/etc/init.d/tunflow start
/etc/init.d/tunflow stop
/etc/init.d/tunflow restart
/etc/init.d/tunflow enable
/etc/init.d/tunflow disable
```

### 安装或升级后核对版本

安装新 APK 后，procd 会依据可执行文件变化重新加载服务。升级涉及控制器重启，期间可能暂时恢复原路，请暂停需要代理的业务。SQLite 数据库会自动执行追加迁移，默认数据目录 `/srv/tunflow` 中的订阅、节点、接口配置和已校验的内核压缩包会保留。不要手工删除 `/srv/tunflow`。

服务恢复后，确认进程和磁盘上程序的 SHA-256 一致。在「设置」核对版本、包修订号和提交号。如果进程仍指向旧程序，执行 `/etc/init.d/tunflow restart` 后重新检查。

```sh
sha256sum /proc/$(pidof tunflow)/exe /usr/bin/tunflow
curl -u viewer http://127.0.0.1:8080/api/v1/system/info
curl -u viewer http://127.0.0.1:8080/api/v1/core/runtime
```

本次发布的 `system/info` 应返回 `version=0.0.1`、`webUIVersion=0.0.1` 和 `packageRevision=r1`。`core/runtime` 会返回已准备内核和真实运行状态（`ready`、`version`、`running`、`runningInterfaces`）。

## 2. 打开 WebUI

Controller 只监听路由器回环地址。在管理电脑上建立 SSH 本地端口转发：

```sh
ssh -N -L 127.0.0.1:8080:127.0.0.1:8080 root@router.example.invalid
```

然后在浏览器打开 <http://127.0.0.1:8080>。如果本机 8080 已被占用，改成 `-L 127.0.0.1:18080:127.0.0.1:8080` 并访问 `http://127.0.0.1:18080`。

首次进入概览页会看到真实的第一使用引导：**准备内核 → 导入订阅 → 选择节点 → 创建虚拟接口 → 启动代理 → 验证连接**。每一步的状态都来自 Controller，不展示模拟数据。

> 通过 SSH 隧道访问。请勿把 8080 暴露到 LAN 或 WAN。

## 3. 准备 Mihomo 内核

在 **内核管理** 页面：

1. 选择目标架构（x86_64 设备选 `amd64`）。
2. 点击“检查版本”，选择最新稳定版或填写指定版本。
3. 点击“下载”；Controller 会下载并校验大小、SHA-256 和 gzip 完整性。
4. 下载完成后，在“当前运行时”面板点击 **准备运行时**。Controller 会在私有运行目录解压，并执行 `mihomo -v` 验证可执行性。
5. 面板会显示“已校验可执行：v...（amd64）”。当虚拟接口启动后，这里会显示内核正在运行及接口数量。

如果页面显示“没有可用压缩包”，先下载并校验一个匹配当前架构的内核。首次启动接口前必须完成这一步；无需 SSH 手工安装 Mihomo。

## 4. 导入订阅和确认节点

### 4.1 添加订阅

在 **订阅** 页面：

- 远程订阅：填写名称和 HTTPS URL。
- 本地 YAML：粘贴 Clash/Mihomo YAML，或选择本地文件上传。

TunFlow 只解析顶层 `proxies`，不会导入 `rules`、`dns`、`tun`、`proxy-groups` 等系统级配置。无效条目、协议不支持条目和 `dialer-proxy` 会被跳过并计入“跳过条目”；订阅 URL、本地 YAML 正文和节点凭据不会在 API 或日志中返回。

订阅请求使用 Clash/Meta 兼容 User-Agent，以便机场按客户端类型返回 Clash/Mihomo YAML；仍只解析顶层 `proxies`。如果机场只提供 base64 链接，请改用机场的 Clash/Mihomo 订阅链接。

保存后可以点击“重新导入”。刷新失败时，旧节点会保留，失败状态和原因会显示在订阅卡片上；刷新成功会更新时间、节点数和跳过数。

### 4.2 检查节点和延迟

在 **节点** 页面可以：

- 按名称或服务器搜索；按协议和订阅来源筛选。
- 查看节点来源；已被接口使用但来源已移除的节点会标记“来源已移除”。
- 点击“延迟测试”。Controller 会启动一个短时 Mihomo 探测进程，通过该节点访问 `https://www.gstatic.com/generate_204`，返回真实延迟。
- 延迟测试需要已准备内核，且路由器能经该节点访问测试目标。超时会显示“延迟测试超时”，节点不可用会显示“节点代理不可用”；这些结果仅用于当前这一次判断，不会伪造为可用。

手动添加节点也在此页面完成；手动节点可以删除，订阅节点由订阅管理，不能直接删除。

## 5. 创建并启动虚拟接口

在 **虚拟接口** 页面填写：

1. **接口名称**：小写字母、数字和连字符，例如 `lan-test`。
2. **测试设备（来源 IPv4）**：填写后面那台测试电脑在 LAN 中的 IPv4 地址。只有这个来源会被匹配。
3. **出口方式**：选择“节点”，再选择订阅或手动节点；也可以继续使用“SOCKS5 代理”。
4. 保存创建，然后点击“启动”。Controller 会启动 Mihomo、创建 TUN 设备、安装 nftables 标记、策略路由和 firewall4 放行规则，并验证它们后才会把接口标记为 `running`。

启动后点击接口卡片里的 **检测连接**。检测结果把以下层次分开显示，而不会仅凭“进程存在”就宣称代理可用：

- 内核进程、TUN 设备、策略路由规则、策略路由表、nftables 标记、firewall4 放行；
- 出口节点连通性；
- 经所选出口发起的一次 HTTP 出网请求。

“服务端检查通过”表示 Controller 端的层次检查都通过；最终还要从测试设备确认实际访问及未选中设备不受影响。

如果保存运行中的接口失败，旧配置会尝试恢复并继续运行；如果恢复也失败，页面会明确显示错误，接口不会继续显示为运行中。刷新失败、节点不可用或策略失败时，先查看错误信息，再回到内核/节点/订阅页面处理。运行中的接口可以 **停止、重启、编辑（含切换节点）和删除**；编辑运行中的接口时点击“保存并应用”会执行切换，失败时尝试恢复旧配置。

## 6. 让指定测试设备实际走 OpenWrt

本步骤只修改**一台非管理测试设备**的网络设置，不要修改主路由、整个 LAN 的 DHCP 默认网关或其他设备。

1. 选择一台**非管理设备**（不要用当前 SSH/WebUI 管理电脑），记下它的 LAN 地址，例如 `192.0.2.50`。把它填写到接口的“测试设备（来源 IPv4）”。
2. 让这台测试设备使用 OpenWrt 作为 IPv4 网关：
   - 在测试设备的网络适配器 IPv4 属性里，把**默认网关**改为 OpenWrt 的 LAN 地址；
   - 或者只在这台设备上添加一条通过 OpenWrt LAN 地址的默认路由/目标路由。
   不要修改主路由的局域网 DHCP 或其他设备的网关。
3. DNS 保持原来的解析路径即可（可以继续使用原 DNS，或指向 OpenWrt 的 DNS）。不要在 PC 上把 DNS 指向代理端口；当前 TunFlow 不接管 DNS。
4. 为排除 IPv6 和 UDP 的干扰，先用 IPv4 TCP 验证：
   - Windows 可用 `curl.exe -4`；浏览器测试时优先关闭 QUIC/HTTP3。
   - 在启动 TunFlow 接口**之前**，从测试设备访问同一个出口查询地址并记录 IPv4 出口地址，例如：

     ```powershell
     curl.exe -4 -s https://www.cloudflare.com/cdn-cgi/trace
     ```

     或在 Linux/macOS 上：

     ```sh
     curl -4 -s https://www.cloudflare.com/cdn-cgi/trace
     ```

     记录结果中的 `ip=`。
   - 启动 TunFlow 接口后，在测试设备上重新访问同一地址。`ip=` 应变为所选节点的出口地址；否则查看“检测连接”的失败项。
5. 流量计数：将 `tf01234567` 换成接口页面显示的实际 TUN 名称。在接口已启动的情况下，分别记录客户端发起请求前后的计数。

   ```sh
   ip -s link show dev tf01234567
   ```

   通过测试设备访问后，RX/TX 计数应增加。也可以查看 Controller 的实际状态和路由/防火墙证据：

   ```sh
   nft list table inet tunflow
   ip -4 rule show
   ip -4 route show table 2001
   ```

6. 对照设备：另取一台未填写为来源 IPv4 的设备，确认它仍使用原来的出口和默认网关。TunFlow 不应改动它。

> 仅对 IPv4 TCP 生效；如果测试设备或目标站点使用 IPv6/UDP，结果可能不经过代理。当前范围不支持 UDP 与 IPv6。

## 7. 切换节点、停止和重启

- **切换节点**：在接口卡片点击“编辑”，选择另一个节点，点击“保存并应用”。运行中更换出口会先用候选节点访问 `https://www.gstatic.com/generate_204`，失败后尝试 `https://www.cloudflare.com/cdn-cgi/trace`。两者都失败时保持原配置，页面提示新出口未通过检测。成功切换后请确认测试设备的新连接使用新出口。
- **切换或接口重启期间**，原本应代理的 IPv4 TCP 连接可能短暂中断。重启或回滚失败时，保护规则会继续阻断这部分流量。排除故障后点击“启动”，或点击“停止”明确恢复原路。此保护不覆盖整机重启的开机阶段。
- **停止接口**：点击“停止”。Controller 会停止 Mihomo，并清理该接口的 TUN、策略路由、nftables 和 firewall4 放行规则。测试设备的新连接应回到 OpenWrt 正常网络路径；可再次用出口查询地址确认。
- **重启接口**：点击“重启”，以当前保存的配置重新构建引擎和网络规则。重启后再次先看“检测连接”。
- **重启路由器**：`/etc/init.d/tunflow` 应已启用；开机后服务会自动恢复运行中的接口。重启后从 SSH 检查：

  ```sh
  pgrep -a tunflow
  curl -u viewer http://127.0.0.1:8080/api/v1/core/runtime
  ```

  然后重新打开接口页，确认状态为运行中并再次检测连接。

## 8. 卸载与清理

```sh
apk del tunflow
```

卸载前会先停止服务，并清理 TunFlow 自有的 TUN、策略路由、nftables/firewall4 标记规则和临时运行目录。以下内容**会保留**：

- `/srv/tunflow` 下的 SQLite 数据库、订阅/节点/接口配置和已校验内核压缩包；
- `/etc/config/tunflow`（conffile）；
- 系统其他 UCI 配置、路由、nft 表和无关规则。

确认不再需要数据后，可手动删除 `/srv/tunflow`。不要为了“清理干净”删除整个 `/tmp` 或系统网络配置。

## 9. 常见问题

| 现象 | 优先检查 |
| --- | --- |
| WebUI 打不开或 401/403 | 确认 SSHD 隧道仍在、使用 `127.0.0.1` 访问、Controller 在运行；不要直接访问 LAN/WAN 的 8080。 |
| 内核管理没有可准备的内核 | 先检查版本、下载并校验压缩包；确认架构是 `amd64`。 |
| 订阅刷新失败但之前节点还在 | 查看订阅卡片的“上次错误”；旧节点会保留。检查 HTTPS、DNS、网络和 YAML 顶层 `proxies`。 |
| 节点延迟超时/不可用 | 检查节点服务器、端口、协议参数和路由器能否访问测试目标；延迟测试需要已准备内核。 |
| 接口启动失败 | 查看接口“上次运行错误”；确认内核已准备、节点未被删除、没有冲突的 TUN/策略规则。 |
| 检测连接显示运行层失败或出口失败 | 逐项看 TUN、策略路由、nftables、firewall4 和代理出网结果；先修复失败项再测试设备。 |
| 测试设备没有走代理 | 确认来源 IPv4 填写正确；确认该设备的 IPv4 默认网关/路由确实指向 OpenWrt；确认没有使用 IPv6/QUIC/UDP；检查出口节点是否可用。 |
| 切换节点后老连接仍走旧节点 | 已建立的 TCP 连接通常保持原节点；用新连接验证。 |
| 停止后测试设备无法上网 | 停止只恢复 OpenWrt 正常转发，不会恢复测试设备原来的主路由网关；测试结束后记得把测试设备的网关改回原配置。 |

## 10. 验收清单

- [ ] APK 安装成功，服务已启动，WebUI 可通过 SSH 隧道访问。
- [ ] 内核版本查询、下载、SHA-256/gzip 校验、准备运行时和可执行性验证成功。
- [ ] 订阅导入成功，节点数/跳过数/错误可见；订阅刷新失败保留旧节点。
- [ ] 节点延迟测试成功；超时或不可用时能看到原因。
- [ ] 虚拟接口创建并启动成功；TUN、策略路由、nftables、firewall4 与代理出网检测通过。
- [ ] 指定测试设备 IPv4 出口地址与启动前不同，且 TUN 计数增加。
- [ ] 切换节点后新连接使用新出口；停止接口后恢复原有路径。
- [ ] 未选中的设备不受影响。
- [ ] 重启 OpenWrt 后服务和运行状态恢复。

这份清单中的“服务器端检查通过”不能替代“从指定测试设备实际访问成功”。如果本轮没有真实设备或真实订阅，只能记录已完成的自动化检查与不可验证项，不能代替真机结论。
