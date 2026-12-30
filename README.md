# V2bX-2

基于 [wyx2685/V2bX](https://github.com/wyx2685/V2bX) 的独立维护版本。上游基线：`dev_new` / `71277de69efbbc86c23ad8ae02b68efd174e5756`。

本仓库：**https://github.com/shmily2-1/V2bX-2**。保留 `V2bX` 可执行文件名称和原配置结构，升级四套核心：Xray、sing-box、Hysteria 2 与 tsubasa，并同步相关协议库。

> 当前为升级验收版，不代表所有生产配置均已验证。先在测试节点验证客户端、流量上报、限速、证书和断线行为，再切换生产节点。不要使用旧仓库的一键脚本更新本项目，否则可能覆盖回上游版本。

## 锁定内核版本（2026-12-28）

| 内核 | 上游项目原版本 | 本仓库版本 | 维护方式 |
|---|---|---|---|
| Xray | 25.12.2 + 作者 fork | **26.12.22** / Go module `v1.260327.1-0.20261222153708-cb0b20ee851d` | 官方正式版本 |
| sing-box | 1.13.0-alpha.5 定制快照 | **1.15.0-alpha.13 + 兼容补丁** | 官方预发布源码内嵌，保留动态用户管理 |
| Hysteria 2 core/extras | 2.6.4 | **2.14.1** | 官方模块，修复端口跳跃资源泄漏与伪装 CONNECT 探测 |
| tsubasa （relay 流模式 + 配套客户端 yamabiko） | AFK-in-RL v312.25（PolyForm 非商业） | **v314.03 + 取消 64 用户上限补丁**（module `v1.314.3`，replace 到 `shmily2-1/tsubasa` `v0.0.0-20261230175653-606ea0270764`） | 流模式代理节点，订阅 `tsubasa://`；310/312/313/314 线路互通，新能力需两端升级 |
| Go | 1.25.0 | **go 指令 1.27.5** | CI 按 go.mod 选择；本地 Go 1.27.4 由 GOTOOLCHAIN 自动拉取 1.27.5 |

依赖版本以 `go.mod` / `go.sum` 和内嵌源码为准。内核版本以 `V2bX version` 实际输出为准。

### tsubasa 节点（上游 314.03）

- tsubasa 走 relay 流模式：使用用户 UUID 作为密码并由节点派生 PSK，不需要 TLS 证书，也不需要 TUN。`.33` Release 与 `main` 均已移除固定用户数上限，实际并发受服务器 CPU、内存和连接资源限制；节点级限速/设备数限制仍不支持，配置后会被拒绝启动。
- 用户 PSK 会按节点持久化到 `TrafficStateDir/tsubasa-psk-cache.json`（仅保留当前活跃用户，原子写入 `0600`）；自 `.34` 起重启后直接加载缓存，避免大量用户再次执行 Argon2id 派生造成长时间认证失败。
- Xboard 节点 API 的 `transport=auto` 在订阅中输出为 yamabiko 可解析的 `faketcp-auto`；`look=quic/tls` 自动附带 `hello=browser`，两端均为 313+ 时启用浏览器形态的一轮握手提示。313.33 起 `sni` 可以留空，由客户端自动选择站点并在站点名被网络阻断时切换站点/端口；313.71 修复服务端单包/流量报告崩溃漏洞，并同步内存、流传输、FEC、QUIC 伪装及自动回退优化；314.03 包含服务端安全修复（持密码客户端的异常报文/会话耗尽防护、内网元数据地址限制、网络权限边界）、fake-TCP 无 look 上传与流/FEC 修复、多端口客户端路由切换，并同步内存与 CPU 优化，`sni` 现支持逗号分隔多个域名。
- 面板校验拒绝 `quic + faketcp` 与 `tls + udp/auto` 等无效组合，后台表单会自动联动修正传输方式和伪装模式；SNI 留空不再视为错误。
- 端口范围：Xboard 节点的“订阅端口”可填写连续范围（例如 `20000-20063`，最多 64 个端口、不支持逗号列表），“后端端口”填写范围首端口；V2bX 直接以 `HOST:FIRST-LAST` 监听，UDP、fake-TCP 和 `auto` 均支持。完整端口池由服务端握手自动告知 yamabiko，客户端自动测速切换，无需 `hop_interval`；需在 UFW/云安全组放行对应端口范围。
- 客户端使用 yamabiko：Windows/Linux 可用，iOS 为试验版，Android 暂无。免管理员权限的 `socks-listen` 代理模式支持导入订阅 `nodes`；Windows `-init` 需要同目录的 `wintun.dll`。
- 完整字段、订阅格式、实现与验收记录见 [tsubasa 接入方案](docs/TSUBASA-INTEGRATION.md)。

## 协议与核心选择

| 核心 Type | 协议 |
|---|---|
| `xray` | VMess、VLESS（含 XDRIVE 传输）、Trojan、Shadowsocks、MASQUE |
| `sing` | VMess、VLESS、Trojan、Shadowsocks、TUIC、AnyTLS、Hysteria 1、Hysteria 2、HTTP、Mixed |
| `hysteria2` | 独立官方 Hysteria 2 |
| `tsubasa` | tsubasa relay 流模式（需 yamabiko 客户端，订阅 `tsubasa://`） |

Hysteria 1、TUIC、AnyTLS、VMess/VLESS、Shadowsocks 不全是独立可执行“内核”，它们随所选主内核及协议库更新。面板仍使用上游 V2board/Xboard 兼容 API；本次没有修改线上面板或替任何节点生成用户。

当前版本不再启用 Tunnel、TUN、WireGuard、AmneziaWG、MTProto 本地服务运行时；历史配置文件保留但不会被服务器进程加载。代理节点协议和 Xboard 节点适配继续可用。

## 构建

### Hysteria2 端口跳跃 / cedar2025 Xboard

`hysteria2` 和 `sing` 两套内核支持 Linux UDP 端口范围转发，并识别 Xboard 的 `hysteria + version=2`。范围由节点 API 的 `ports` 下发；需要 root/NET_ADMIN 及 nftables 或 iptables。

**Xboard 必须应用配套后端补丁**，不能只改节点二进制。设置、补丁、示例和安全边界见 [Hysteria2 端口跳跃对接说明](docs/HYSTERIA2-PORT-HOPPING.md)。不影响未配置范围的单端口节点；非 Linux 不会静默忽略范围。

### 源码构建

```bash
git clone https://github.com/shmily2-1/V2bX-2.git
cd V2bX-2
export GOEXPERIMENT=jsonv2
export CGO_ENABLED=0
TAGS='sing xray hysteria2 tsubasa with_quic with_grpc with_utls with_wireguard with_acme with_gvisor'
go build -trimpath -tags "$TAGS" -ldflags '-s -w' -o V2bX .
./V2bX version
```

可通过 `xray`、`sing`、`hysteria2`、`tsubasa` 构建标签选择核心。使用 `sing` 的 QUIC 协议必须保留 `with_quic`。源码内已包含 sing-box 兼容层，不需要另拉子模块，也不需要作者 fork 在线可用。

## 安装 / 更新

### Linux 一键安装（兼容原 V2bX 命令）

支持 **amd64 / arm64**，目标是常见 Debian / Ubuntu / RHEL 系 **systemd** 服务器；一键入口不会在 OpenRC、SysVinit、runit 或未运行 systemd 的容器中继续安装。先备份现有配置并阅读 [升级说明](docs/UPGRADE.md)。当前固定安装 `v0.1.0-core-upgrade.38` **验收版 / prerelease**，包含 tsubasa 314.03 适配、取消 64 用户上限、PSK 重启缓存优化、Xboard 自动选点订阅修复及配套安装器。内嵌 sing-box 的 REALITY 出站兼容修复、XDRIVE 本地共享存储验证及外部客户端限制见 [握手排查说明](docs/REALITY-HANDSHAKE.md)。

与原项目命令格式一致：

```bash
wget -N https://raw.githubusercontent.com/shmily2-1/V2bX-2/main/install.sh && bash install.sh
```

这里只兼容原项目“一条 `wget` + `bash`”的调用形状；脚本地址、版本解析、下载源和更新逻辑全部属于本仓库实现，不会回调或覆盖回 `wyx2685/V2bX-script`。

生产环境建议固定已验收标签，避免 `main` 变化：

```bash
wget -N https://raw.githubusercontent.com/shmily2-1/V2bX-2/v0.1.0-core-upgrade.38/install.sh && bash install.sh
```

- 从本仓库 Release 下载对应架构，校验 SHA256，原子替换程序并备份旧文件。下载/校验失败不会安装。
- 兼容菜单的一键新装默认程序路径为 `/usr/local/V2bX/V2bX`；更新优先使用现有 `V2bX.service` 的实际程序路径，并兼容已有 `/usr/local/bin/V2bX` 和符号链接。路径冲突会停止，不会假装更新成功。
- 安装器会先执行适配后的 `scripts/install.sh`，仅在缺少工具时安装必要系统包，不做整机升级；**不安装/启用防火墙服务，不改端口规则**。
- 首次安装会把兼容原项目的 `V2bX` 管理命令装到 `/usr/bin/V2bX`，并创建 `v2bx` 别名，提供 `start|stop|restart|status|enable|disable|log|update|generate|config|version|x25519|uninstall|ports` 等菜单/命令。**不会覆盖配置/证书，不自动启动、重启或设置开机启动。**

每个节点填写 **核心、面板地址、面板密钥（不回显）、节点ID**，之后可用 Y/N 决定是否继续添加。最后统一识别协议、读取域名与端口、复用/申请HTTP证书、备份并写入配置、启动和设置自启；不再询问HTTP确认、协议、证书方式、邮箱或DEPLOY。缺少必要域名或部署失败时返回真实错误，保留回滚；REALITY/无TLS不申请公共证书。

菜单1 / `v2bx install` 安装后进入节点自动配置指引；菜单15 / `v2bx generate` 也使用该流程。每个节点填写核心、面板地址、密钥和节点ID后，可按 Y 继续添加；按 N 后统一校验并部署，保留原配置中的其他节点和调优参数。菜单18 / `v2bx node-add` 单独新增节点，菜单19 / `v2bx node-manage` 查看或修改节点，菜单20 / `v2bx node-remove` 移除节点并重新部署剩余节点。需要手动协议、DNS证书时使用 `v2bx generate --advanced`。菜单2只更新组件。菜单3直接彻底删除本项目数据；保留数据用 `v2bx uninstall --keep-config`。

HTTP-01需要TCP80且被占用时，自动停止并恢复可识别的托管服务；独立进程使用pidfd执行TERM/KILL，无法自动恢复的独立进程会有服务中断风险。`--check-only`不释放端口。同一节点复用原证书及ACME配置；自动续签仍需满足所选证书方式的网络条件。

只要离线生成配置：`v2bx generate --offline`。`--root`始终离线，禁止宿主服务操作。菜单编号与原项目一致，8日志、9自启、10取消自启、11BBR、16全端口放行。菜单操作直接执行；BBR只使用发行版软件源且不自动重启，全开放保留NAT并提供手动撤回状态。详见[在线配置及系统维护](docs/ONLINE-PROVISION.md)。

菜单14只更新管理脚本（`v2bx update-script`），不替换程序或重启节点；菜单17禁用IPv6（`v2bx disable-ipv6`），菜单99退出。新增、管理和移除节点仍为18、19、20。IPv6原设置会先备份，禁用配置保存到独立的sysctl文件。

OpenRC、SysVinit、runit 或未运行 systemd 的容器不在一键入口支持范围内；脚本会在下载前拒绝继续，不会自动改造成其它 init 系统。需要二进制-only 部署时请先审查 Release 包并手动托管，不要执行依赖 `systemctl` 的管理命令。指定版本、升级/回滚步骤、服务和配置说明见 [安装指南](docs/INSTALL.md)。**Hysteria2 跳跃仍须配套 Xboard 补丁及 UDP 放行，安装脚本不会代改面板。**

## 验证与维护

P0/P1 的基础修复、TLS/ECH、REALITY 与传输配置补全，以及实际兼容性限制见 [适配说明](docs/PROTOCOL-ADAPTATION-P0-P1.md)。

HTTP/Mixed、XDRIVE、MASQUE 及 Xray/sing-box 节点配置见 [P2–P5 说明](docs/PROTOCOL-ADAPTATION-P2-P5.md)。

配套 Xboard 已将节点适配接回原节点表单。用户界面保持原订阅流程；机器服务同步已停用。

下面的命令针对源码仓库 checkout；Release ZIP 只包含运行所需的资料和管理 bundle，不保证包含完整测试脚本目录。

```bash
GOEXPERIMENT=jsonv2 go test -tags "$TAGS" -count=1 -timeout 180s ./...
python3 scripts/check-sing-patches.py
```

- 本地回环生命周期覆盖 Xray、sing-box、Hysteria 2；tsubasa 使用真实 `relay.Client` 流模式回环验证认证、TCP echo、双向流量计数、吊销，以及超过原 64 上限的 128 用户加入。
- 真实回环数据面覆盖 Xray/VLESS、sing/VLESS、sing/Hysteria2、独立 Hysteria2：认证、TCP echo、双向流量计数、删除用户后的新连接拒绝。
- 这些不等同于生产面板接入、所有协议/客户端互通、REALITY、UDP 转发、限速精度及长时间并发压测。
- 上游需要真实面板或 ACME/DNS 的旧测试已隔离在 `integration` 标签，普通测试不联系生产服务。
- 推送 main/PR 后自动测试并构建 Linux amd64/arm64、Windows amd64、macOS arm64。推送 `v*` 标签后仅在测试和全部构建通过时发布 **prerelease**。
- Docker 镜像发布只允许人工触发，目标为 `ghcr.io/shmily2-1/v2bx-2`。

单独验证 tsubasa 核心：

```bash
go test -tags "tsubasa" -count=1 -timeout 180s ./core/tsubasa/...
```

后续升级方法、行为变化及验证边界见 [升级说明](docs/UPGRADE.md)。sing-box 原始校验值和补丁清单见 `third_party/sing-box-patches.json`。

本次本地验证的具体结果和未覆盖范围见 [验收记录](docs/VALIDATION.md)。

## 来源与许可证

保留上游提交历史与根目录 `LICENSE`；内嵌 sing-box 保留其 `LICENSE` 和源码，动态用户兼容代码源自 wyx2685/sing-box_mod 并作适配。tsubasa 上游现行许可证为 **PolyForm Noncommercial 1.0.0**；本仓库已移除旧 fork 的 MIT `replace`，按项目方已取得的授权使用上游 `v314.03`，并通过 `shmily2-1/tsubasa` 的 `unlimited-31403` 补丁提交移除 64 用户限制；`third_party/tsubasa-LICENSE`、`third_party/tsubasa-NOTICE` 保留许可证与 Required Notice，发布包会复制到 `dist/licenses/`。构建/分发请同时保留各组成部分的许可证及源码义务。感谢 V2bX、Xray、sing-box、Hysteria、tsubasa 及相关上游贡献者。
