# 内核升级与验收说明

## 1. 本次变更

- 2026-12-28：tsubasa 升级到上游发布 `v313.05`（Go module `v1.313.6-0.20261227080004-14fe23b6c97e`，发布提交 `14fe23b`），移除旧 fork `replace`，改为直接依赖 `github.com/AFK-in-RL/tsubasa`。适配 `transport=auto → faketcp-auto` 订阅映射、`look` 订阅附 `hello=browser`、`quic` 与 `faketcp` 互斥校验；服务端 relay/Users/ListenWire API 保持兼容。上游现行许可为 PolyForm Noncommercial 1.0.0，按项目方已取得的原作者授权使用并保留 LICENSE/NOTICE。本变更随 `v0.1.0-core-upgrade.31` 发布。
- 2026-12-28：取消 tsubasa 64 用户限制。V2bX 移除 `AddUsers` 上限检查，`go.mod` 通过 `replace` 指向 `github.com/shmily2-1/tsubasa v0.0.0-20261228072310-f1f8af933d99`（`unlimited-31333`），同时移除 tsubasa relay `validatePeers` 和 `tsubasa-tun` peers 文件的固定人数上限；新增 128 用户回归。实际可承载用户数取决于 VPS CPU、内存、文件描述符和网络资源。本变更随 `v0.1.0-core-upgrade.32` 发布。
- 2026-12-26：Xboard 新增 `tsubasa` 节点类型与 `tsubasa://` 订阅输出（UA `yamabiko`），配套客户端 yamabiko fork 的 `socks-listen` 模式支持订阅 `nodes`。
- 2026-12-26：新增 `tsubasa` 节点内核（build tag `tsubasa`）：`core/tsubasa` 适配 `relay.Server{Streams:true}` 与 `StreamsOnly` 用户，`UUID → DerivePSK`、`Users.Reload` 热更新/吊销、`UserStat` 线上字节差分计量；单节点上限 64 用户。Xboard 新增节点类型与 `tsubasa://` 订阅输出（UA `yamabiko`），配套客户端 yamabiko fork 的 `socks-listen` 模式已支持订阅 `nodes`。
- 2026-12-26：`.30` 初版曾使用 `shmily2-1/tsubasa ca04979d` 的 MIT 重许可提交；上游当前 README 明确声明仅以 PolyForm Noncommercial 1.0.0 发布，因此本次 313.05 适配已移除该 replace，按已取得授权直接使用上游发布。
- 2026-12-26：Xray 升级到官方正式版 `v26.12.22`（module `v1.260327.1-0.20261222153708-cb0b20ee851d`）。适配 v26.12 的实例装配 API（`core.Instance` 直接暴露 Inbound/Outbound/Dispatcher）、`transport/internet/raw` 合并、freedom `firewall` 字段与 VLESS/Trojan 平铺出站格式；dispatcher 分支保留用户计数、审计、限速与吊销。
- 2026-12-26：Hysteria core/extras 升级到 `v2.14.1`，ACL 引擎迁移到 `acl.TranslateText + outbounds.NewACLEngine`，旧文本 ACL 语义保持。修复端口跳跃连接关闭资源泄漏、认证失败资源泄漏、伪装 CONNECT 误报开放代理、UDP 分片崩溃。
- 2026-12-26：sing-box 保持 `v1.15.0-alpha.13` 内嵌快照。已评估 `v1.15.0-beta.6`：其实例/生命周期 API 重写（455 个提交），WireGuard 换用 sing-wireguard 新栈且无 UAPI 统计接口，动态用户/端口跳跃补丁需整体重做，本次不升级，待官方 1.15 稳定版再评估。
- 基于 wyx2685/V2bX `dev_new`，保留原历史，模块改为 `github.com/shmily2-1/V2bX-2`。
- Xray 改为官方预发布 `v1.260327.1-0.20261109052709-676eaf66f8f0`（对应 `v26.11.9`），保留本项目 dispatcher 的用户计数、审计和限速。
- 修复空 NetworkSettings 时 Xray StreamSetting 为空导致的 panic，TCP 默认配置无需再传空对象占位。
- Hysteria core/extras 同步更新到 `v2.13.0`，迁移新版混淆与 QUIC API。
- sing-box 更新为官方预发布 `v1.15.0-alpha.13` 源码快照，在 `third_party/sing-box` 保留可审核的动态用户补丁。模块 checksum/官方 commit/每个补丁文件哈希均记录在 manifest，CI 检查漂移。
- sing-box 新增证书 provider registry 和 RoutedFlow 接口适配；移除 fork 的 GetCtx，使用已注入 service registry 的官方 context。
- gVisor 对齐 sing-box 1.14.1 所需的 `v0.0.0-20260727.0-sing-box-mod.1`，修复旧版本残留导致 macOS `header.IsExtensionHeader` 缺失的构建错误。
- 用户删除关闭连接时采用 `io.Closer`，避免把 UDP PacketConn 强转 net.Conn 的 panic；VLESS/Trojan/AnyTLS 的连接跟踪放在认证后，确保记录真实用户。
- 更新命令不再运行旧上游脚本；卸载时用户未输入 y 立即返回，修复“取消后继续卸载”的问题。

## 2. 必须注意的兼容变化

REALITY：内嵌 sing-box 客户端保留完整的 X25519MLKEM768 group/share，并清理不完整配对，以兼容新版 Xray 的 ClientHello 检查。该修复作用于本程序的出站，不能替外部手机/路由器客户端更新内核；HY2 不使用该握手。证据、边界和回归测试见 [REALITY 握手排查](REALITY-HANDSHAKE.md)。

新增：Hysteria2 端口跳跃同时覆盖独立和 sing 内核。仅明确下发 `ports` 才创建 Linux NAT 规则；正常删除/重载/退出清理。Xboard 配套补丁、固定监听端口与公网范围的区别、权限和故障处理见 `HYSTERIA2-PORT-HOPPING.md`。该功能未修改任何线上服务器。

1. **Reality Xver**：sing-box 官方没有旧 fork 的该字段；非零值明确报错，需改用 `xray`，不静默丢弃。
2. **Xray IVCheck 与旧 mKCP 伪装头**：官方已经移除相应接口；`DisableIVCheck` 不再控制新版内核。不要假定旧传输配置仍完全兼容。
3. **外部 sing-box 原生配置**：`OriginalPath` 中 DNS、路由、TLS 等字段需符合 1.14.1。解析不通过时应人工迁移，不能盲目覆盖旧配置。
4. **Hysteria2 独立内核与 sing 实现不同**：二者各自升级，不能把 sing 的版本号当作官方 Hysteria core 的版本。新版其他可选功能不保证已暴露到面板字段；独立内核此轮仍支持 plain/Salamander 混淆。
5. **TUN**：RoutedFlow 是新增接口占位；V2bX 面板管理的是代理 inbound，不为外部原生 TUN fast-path 流量提供面板用户计费。
6. **在线变更限制**：保留上游动态用户管理方式，不承诺所有既有多路复用/QUIC 会话均能立即撤销，也未完成高并发用户热更新 race/长期稳定性验收。
7. **架构范围**：本轮发布矩阵为 Linux amd64/arm64、Windows amd64、macOS arm64；上游其它小众架构不列入已经验证的发行范围。

## 3. 安全升级步骤

1. 保存 `systemctl cat V2bX` 输出及旧二进制 SHA256；备份 `/etc/V2bX`（含证书）和实际 ExecStart 指向的程序。
2. 在备用节点或独立端口启动新版本。不要两个程序绑定同一端口，不修改现网 ApiHost、NodeID、token。
3. 验证客户端实际连接、TLS/REALITY、TCP/UDP、多节点用户隔离、订阅协议参数；通过面板核对用户增删、流量方向、计费、在线 IP、限速与审计。
4. 用户 API 返回空列表属于面板数据/分配问题，不是内核升级能自动修复；不要伪造用户绕过。
5. 验证后由维护者切换服务；观察资源占用和日志。失败立即恢复旧二进制和旧配置。

## 4. 后续如何更新所有内核

不要对整个依赖图无差别运行 `go get -u ./...` 后直接发布。

1. 查询官方 Releases，区分 stable/prerelease；记下准确 tag 与 commit。
2. Xray 更新其 Go module 版本；Hysteria 同步更新 core 和 extras，确认两者版本一致。
3. sing-box **不能只改 go.mod**：下载新的官方源码，对 `third_party/sing-box-patches.json` 列出的补丁逐个重放/迁移，并审查 protocol 库、用户标识和已有连接处理。保持许可证与来源。
4. 更新 `scripts/check-sing-patches.py` 的目标版本，人工审查补丁后运行 `--write` 生成新 manifest；然后正常模式检查。
5. `go mod tidy`、`go mod verify`、全内核测试、各核心构建、Linux 双架构交叉构建；再进行真实客户端与面板验收。
6. 提交源码和 go.sum，再推送 prerelease 标签；仅在验收后由维护者将 release 标记为稳定。

## 5. 已有测试的边界

`core/upgrade_test.go`：三核心启动、13 个核心/协议组合的节点增删和用户增删/重新加入。全部监听 loopback，不申请公网证书。

`core/dataplane_test.go`：使用真实 VLESS 和 Hysteria 2 客户端连到真实本地内核，再转发到本地 TCP echo 服务。断言 payload 一致、UID 对应双向流量、删除用户后新的认证被拒绝。

未将这些测试描述为公网节点、真实面板计费、全协议跨客户端互通或长期稳定性证明。
- 2026-12-28：tsubasa 升级到上游 `v313.33`（`github.com/AFK-in-RL/tsubasa v1.313.33`），`replace` 指向 `github.com/shmily2-1/tsubasa v0.0.0-20261228072310-f1f8af933d99`（`unlimited-31333`）；保留取消 64 用户上限补丁。适配 `look=quic/tls` 省略 SNI 自动选点，并同步 yamabiko 313.33 的站点切换和连接处理；V2bX Go 全量回归与 tsubasa relay 测试通过。
- 2026-12-28：tsubasa 升级到上游 `v313.43`（`github.com/AFK-in-RL/tsubasa v1.313.43`，发布提交 `52da88e`），`replace` 指向 `github.com/shmily2-1/tsubasa v0.0.0-20261228145655-bbe54ac6896a`（`unlimited-31343`），保留取消 64 用户上限补丁；yamabiko fork 同步 313.43。新增上游流模式按域名提前连接和小流量优化，V2bX `cfg.Dial` 兼容。本变更随 `v0.1.0-core-upgrade.33` 发布。
- 2026-12-29：tsubasa 用户 PSK 增加磁盘缓存（`TrafficStateDir/tsubasa-psk-cache.json`）；重启节点直接恢复已派生密钥，避免数千用户重复 Argon2id 派生导致长达数十分钟的认证失败。缓存采用版本校验、原子写入与 `0600` 权限，损坏项自动回退派生。本变更随 `v0.1.0-core-upgrade.34` 发布。
- 2026-12-29：一键配置向导补全 `tsubasa` 核心选项，按面板 `transport` 校验 UDP/TCP 监听并生成无证书配置；随 `v0.1.0-core-upgrade.35` 发布，二进制内核不变。
- 2026-12-29：tsubasa 接入原生端口范围（最多 64 个连续端口）：Xboard 下发 `ports`，V2bX 直接绑定 `HOST:FIRST-LAST` 并支持 UDP/fake-TCP/auto；随 `v0.1.0-core-upgrade.36` 发布。使用端口范围需在 UFW/云安全组放行对应端口。
- 2026-12-30：tsubasa 升级到上游 `v313.71`（`v1.313.71`，发布提交 `d835a17`），`replace` 指向 `shmily2-1/tsubasa` 的 `unlimited-31371` 提交 `a96aa21`；包含 313.70/313.71 服务端安全修复（单包/流量报告导致服务端退出）、内存/流/FEC/QUIC 伪装优化；yamabiko fork 同步 313.71 提交 `802cee6`。随 `v0.1.0-core-upgrade.37` 发布。
- 2026-12-31：tsubasa 升级到上游 `v314.03`（`v1.314.3`，发布提交 `9d26211`），`replace` 指向 `shmily2-1/tsubasa` 的 `unlimited-31403` 提交 `606ea02`；包含 313.90/313.91/314.03 服务端安全修复（持密码客户端会话/内存耗尽、内网元数据访问限制、mesh 权限边界）、fake-TCP 上传性能提升、多端口客户端路由切换与流/FEC 修复；yamabiko fork 同步 314.03 提交 `95e7b7f`。随 `v0.1.0-core-upgrade.38` 发布。
