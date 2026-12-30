# tsubasa 接入方案：V2bX 节点内核 + Xboard 正常订阅

状态：M1–M3 已实施并通过真实链路验证（2026-12-26）；M4 发布见文末。
依据：已核实的上游源码（AFK-in-RL/tsubasa v314.03 发布提交 9d26211、AFK-in-RL/yamabiko v314.03）与本仓库现有 hysteria2 接入路径。
定位：tsubasa 作为「高丢包线路专用」节点类型，与现有协议并存；不替换任何现有节点。

## 1. 目标与验收总纲

用户在 Xboard 复制现有订阅链接 → 粘贴进 yamabiko 客户端 → 节点可用；
面板增删用户、到期封禁、流量上报与现有协议走同一套 UniProxy 闭环；
Shadowrocket/Clash 等现有客户端拉同一订阅链接时，tsubasa 节点自动被过滤，不产生坏链接。

零数据库迁移：`v2_server.type` 是字符串列，`protocol_settings` 是 JSON，新增类型不动表结构。

## 2. 架构

```
yamabiko(桌面/ iOS试验)                 V2bX 节点                    Xboard 面板
  subscribe.Fetch(UA=yamabiko) ──GET /s/{token}──▶ Tsubasa.php
  tsubasa://uuid@host:port?...  ◀──base64 URI 列表──┘
  relay.Client(PSK=DerivePSK(uuid))
    OpenStream/OpenUDP ══tsubasa wire══▶ core/tsubasa 适配器
                                          relay.Server{Streams:true}
                                          Users.Reload(peers)  ◀── AddUsers/DelUsers
                                          Users.Users() 差分   ──▶ UniProxy push 计量
```

- 服务端不需要 TUN/root 网卡：用户以 `Peer{StreamsOnly:true}` 接入，无内网地址，服务端代开 TCP/UDP。
- 无证书体系：伪装走 `look=quic`（UDP，`sni` 可留空）或 `look=tls`（faketcp，`sni` 可留空），不申请 TLS 证书。
- 密码即面板用户 uuid，`crypto.DerivePSK(uuid)` 派生 32 字节 PSK，与 HY2 的 uuid 用法一致。

## 3. 节点模型（protocol_settings.tsubasa 字段清单）

| 字段 | 类型 | 默认 | 校验 | 说明 |
|---|---|---|---|---|
| transport | string | `udp` | udp/faketcp/auto | 线路形态 |
| masquerade | string | `quic` | quic/tls/obfs-tls/none | 伪装模式，映射见下 |
| sni | string | 空 | 可空 | look 握手域名；313.33 起为空时客户端自动选择站点 |
| look_target | string | 空 | host:port，可空 | 非本客户端握手转发的真实站点 |
| fec | bool | true | — | 前向纠错 |
| fec_target | float | 0.001 | [0,1) | 残余丢包预算 |
| streams | bool | true | 必须 true | 代理模式前提，表单只读展示 |

masquerade → relay.Config 映射（上游 config.go 校验约束已核实）：
- `quic` → Look="quic", Obfs=false（QUIC look 与 obfs 互斥）
- `tls` → Look="tls", Obfs=false，且 transport 必须 faketcp
- `quic` 只搭配 `udp`/`auto`；`faketcp` 必须使用 `tls`（或 obfs-tls/none），避免生成上游无法解析的链接
- `obfs-tls` → Look="", Obfs=true, ObfsPrefix="tls"
- `none` → Look="", Obfs=false

监听端口：一期单端口（`server_port`）。tsubasa 原生支持 `HOST:FIRST-LAST` 范围监听（≤64 口、客户端自动择优、无需 NAT），二期启用，复用面板现有 ports 字段但**不走** HY2 的 porthop NAT。

不支持项（面板对 tsubasa 节点显式拒绝，不静默忽略）：
- 节点级 speed_limit / 设备数限制：tsubasa 无现成钩子，一期不做。
- TLS 证书字段 / ECH：协议无此概念，表单不出现。

## 4. 接口契约

### 4.1 UniProxy config（面板 → 节点，新增 type=tsubasa 分支）
```json
{
  "type": "tsubasa",
  "listen_ip": "0.0.0.0",
  "server_port": 15300,
  "transport": "udp",
  "masquerade": "quic",
  "sni": "www.example.com",
  "look_target": "",
  "fec": true,
  "fec_target": 0.001,
  "streams": true
}
```
user 列表与 push 计量复用现有 `/api/v1/server/UniProxy/user`、`/push`，字段不变（id/uuid、upload/download）。

### 4.2 订阅输出（Tsubasa.php，UA=yamabiko/tsubasa）
base64( 每行一个 URI )，URI 由 tsubasa `subscribe.Node.URI()` 同构拼装：
```
tsubasa://{uuid}@{host}:{port}?look=quic[&sni={sni}]&hello=browser#{节点名}
```
- `transport=auto` 在服务端保持 auto，在客户端订阅中映射为 `faketcp-auto`（上游 `subscribe.ParseURI` 不接受 auto）
- `look=quic/tls` 附带 `hello=browser`，启用 313.05+ 的一轮握手探测提示；客户端仍会按服务端能力自学习
- `sni` 为空时不输出该参数；313.33 客户端自动从 16 个站点中选择，并在被阻断时切换站点与端口
- masquerade=obfs-tls → `obfs=tls`；transport≠udp → `transport=udp/faketcp/faketcp-auto`
- 不带 `ip=`（StreamsOnly 无内网地址，yamabiko 走本地 SOCKS/流模式）
- 密码含非字母数字时按 URI 规则百分号编码（uuid 无此问题）

### 4.3 UA 分流（现有机制，零改动）
`ClientController.php:150` 按 UA 子串匹配 `protocols.flags`；各协议类 `$allowedProtocols` 白名单过滤节点。
新增 `Tsubasa.php` 的 `$flags=['yamabiko','tsubasa']`、`$allowedProtocols=[Server::TYPE_TSUBASA]`；
其余协议类不加 TYPE_TSUBASA → 现有客户端订阅自动不含 tsubasa 节点。

## 5. V2bX 适配器（core/tsubasa）

新增文件（套用 core/hy2 结构，build tag `tsubasa`）：
| 文件 | 职责 |
|---|---|
| core/tsubasa/tsubasa.go | Core 实现：Start/Close/Type/Protocols，注册 `vCore.RegisterCore("tsubasa", New)` |
| core/tsubasa/node.go | AddNode/DelNode：relay.Config 组装 + Server.Run(ctx)，节点级 cancel |
| core/tsubasa/user.go | AddUsers/DelUsers → Users.Reload；GetUserTrafficSlice → UserStat 差分 |
| core/tsubasa/config.go | panel.NodeInfo → relay.Config 映射与校验（§3 表） |
| core/imports/tsubasa.go | `//go:build tsubasa` 空导入 |
| conf（现有文件内追加） | TsubasaOptions 结构 + LoadFromPath 解析 |
| core/capabilities.go | ValidateNode 增加 tsubasa 分支（拒绝 speed_limit 等） |
| cmd/version.go | deps 展示行加 `github.com/AFK-in-RL/tsubasa` |

关键实现点（上游 API 已核实）：
- `relay.NewUsers()` + `Config{Users: u, Streams: true, Peers: …}`；`Server.Run(ctx)` 后台 goroutine。
- 用户映射：`Peer{Name: format.UserTag(tag, uuid), PSK: crypto.DerivePSK(uuid), StreamsOnly: true}`。
- 热更新：全量 `Users.Reload(peers)`——改密码保留计数、删用户断会话，返回 Removed 的 Final 计数并入末次上报，避免丢流量。
- 计量：`Users.Users()` 的 FromClient/ToClient 为累计线上字节（含 FEC 冗余），按上次快照差分，`reset` 语义与其他核一致；**计费口径=线上字节**，套餐页注明 FEC 放大（约 1.1–2× 视丢包）。
- 用户数上限：V2bX 适配器和 tsubasa relay 的 `MaxClients=64` 校验均已移除；节点不再拒绝第 65 个及以上用户，实际并发受服务器内存、CPU、会话和连接资源限制。
- PSK 持久化：`TrafficStateDir/tsubasa-psk-cache.json` 保存当前活跃 UUID 的派生密钥（版本号 + base64，原子替换，权限 `0600`）；启动时直接加载，缺失/损坏项再按 UUID 派生，避免 7000+ 用户重启时重复执行 Argon2id 导致长时间认证失败。
- 多端口范围：Xboard 在节点 `port` 配置连续范围（最多 64 个，例如 `20000-20063`），`TsubasaConfig::build` 校验范围并把 `ports` 下发；V2bX `listenAddr` 将 `ListenIP + server_port` 转为 `HOST:FIRST-LAST`，直接调用 `relay.ListenWire` 原生多端口监听（UDP/fake-TCP/auto）。端口池由 tsubasa 握手自动告知 yamabiko，客户端自动测速/切换；不引入 `hop_interval` 或 `common/porthop` UDP-only NAT 依赖。
- go.mod：`require github.com/AFK-in-RL/tsubasa v1.314.3`（对应上游 `v314.03` 发布提交 `9d26211`），`replace` 到 `github.com/shmily2-1/tsubasa v0.0.0-20261230175653-606ea0270764`（`unlimited-31403`，移除 `relay.MaxClients` 与 `validatePeers` 人数检查）。上游现行 LICENSE 为 PolyForm Noncommercial 1.0.0；本次适配按项目方已取得的原作者授权使用。发布包随 `third_party/tsubasa-LICENSE` 与 `third_party/tsubasa-NOTICE` 分发上游许可文本和 Required Notice。

## 6. Xboard 改动清单

| 文件 | 改动 |
|---|---|
| app/Models/Server.php | `TYPE_TSUBASA='tsubasa'` + protocol_settings schema |
| app/Http/Requests/Admin/ServerSave.php | §3 校验；拒绝 speed_limit/设备限制/证书字段 |
| 管理端节点表单（HY2 表单同源路径） | tsubasa 类型分支：transport/masquerade/sni/fec 字段 |
| app/Services/ServerService.php + app/Services/V2bX/NodeConfig.php | UniProxy config 下发 §4.1 |
| app/Protocols/Tsubasa.php（新增） | §4.2 订阅输出，$flags/$allowedProtocols |
| scripts/test-tsubasa-config.php（新增） | 离线回归：真实协议类输出 → 断言 URI 字段 |
| docs/V2BX-ADAPTATION.md | tsubasa 节点说明 + 客户端引导 |

订阅页对 tsubasa 节点标注「需 yamabiko 客户端」，附下载引导（Windows/Linux 桌面；iOS 试验版；Android 暂无）。

## 7. 测试与验收（全部真实依赖，无 mock）

| # | 验收断言 | 手段 |
|---|---|---|
| T1 | 给定 uuid 用户，真实 relay.Client 经 V2bX tsubasa 节点 OpenStream 到本地 echo，字节往返一致 | Go 集成测试，loopback 真端口 |
| T2 | DelUsers 后该密码握手无应答/会话关闭；改密码用户计数延续 | 同上，Reload 返回 Removed/Changed 断言 |
| T3 | GetUserTrafficSlice 差分>0 且 reset 后归零 | 同上 |
| T4 | 加入 128 个用户成功，不再受旧 64 用户上限限制 | 同上，真实 `AddUsers`/`Users.Reload` 校验 |
| T5 | Tsubasa.php 输出经真实 subscribe.ParseSubscription 解析成功且字段逐项相等 | PHP 离线测试 + Go 解析对拍 |
| T6 | Shadowrocket UA 拉订阅不含 tsubasa 节点；yamabiko UA 只含 tsubasa 节点 | PHP 离线测试双 UA |
| T7 | 端到端：测试 VPS 部署节点 → 面板建 tsubasa 节点 → 本机 yamabiko CLI（socks-listen 模式，无需 TUN）导入面板订阅 URL → curl 走本地 SOCKS 经节点访问外部目标返回 204 | 真实公网链路 |
| T8 | 现有 HY2/VLESS 节点回归不受影响 | 现有全量测试 + CI |

CI：release.yml 的 BUILD_TAGS 增加 `tsubasa`；installer 作业加 core/tsubasa 测试。

## 8. 里程碑

- M1 进行中：`core/tsubasa` 已实现，T1（真实 relay.Client OpenStream 回环往返 + 计量）、T2（吊销后握手认证失败）、T3（计量差分）、T4（当时验证 64 上限报错，该限制已于 2026-12-28 取消）、配置映射校验均已在 Windows 本机真端口通过。
- M1 完成（2026-12-26）：`core/tsubasa` 已实现并通过全量 `go test -tags "sing xray hysteria2 tsubasa with_quic with_grpc with_utls with_wireguard with_acme with_gvisor" ./...`。
- M2 完成：Xboard `Server::TYPE_TSUBASA`、`TsubasaConfig`、`ServerService`/`NodeConfig` 下发、`app/Protocols/Tsubasa.php`、后台表单与原生管理端重建；`scripts/test-tsubasa-config.php` 69 项断言通过；`check-native-build.py` 可复现。
- M3 完成：`scripts/test-tsubasa-runtime.py` 用真实 V2bX 二进制 + 回环面板 + 真实 yamabiko CLI（`-init` 导入订阅 URL → `socks-listen` 代理 → SOCKS5 回显 → `/push` 计量 → 吊销）全部通过。**实测发现 yamabiko 原版 socks 模式不支持 `nodes` 订阅**，已在 `shmily2-1/yamabiko` 提交 `e49336b` 支持；Windows 上 `-init` 需要与可执行文件同目录的 `wintun.dll`。
- M4：随 `v0.1.0-core-upgrade.30` 发布；一键脚本/Xboard 安装命令同步到 `.30`。
- 2026-12-28：上游 `v313.05` 适配完成，V2bX 直接依赖 `v1.313.6-0.20261227080004-14fe23b6c97e`（发布提交 `14fe23b`）；补齐 `faketcp-auto` 订阅映射、`hello=browser`、quic/faketcp 组合校验，并重新跑回环/真实客户端验收。后续已随 `v0.1.0-core-upgrade.31` 发布，一键脚本与 Xboard 安装命令同步到 `.31`。
- 2026-12-28：取消 tsubasa 64 用户限制；V2bX 移除 `AddUsers` 拒绝逻辑，依赖切到 `shmily2-1/tsubasa` 的 `unlimited-31333`（提交 `f1f8af9`），`relay.validatePeers` 与 tsubasa-tun peers 文件检查同时移除固定上限；新增 128 用户回归。
- 2026-12-28：上游 `v313.33` 适配完成，依赖升级到 `v1.313.33` 并迁到 `unlimited-31333` 提交 `f1f8af9`；放开 `look=quic/tls` 的空 SNI，Xboard 订阅可省略 `sni`，同步 yamabiko 313.33 的自动站点选择/被阻断切换能力。随 `v0.1.0-core-upgrade.32` 发布，一键脚本与 Xboard 安装命令同步到 `.32`。
- 2026-12-28：上游 `v313.43` 适配完成，V2bX 升级到 `v1.313.43` 并迁到 `unlimited-31343` 提交 `bbe54ac`；同步 yamabiko 313.43，保留 `socks-listen` 订阅 `nodes` 补丁；服务端 `cfg.Dial` 与 relay API 兼容。随 `v0.1.0-core-upgrade.33` 发布，一键脚本与 Xboard 安装命令同步到 `.33`。
- 2026-12-29：新增 tsubasa PSK 磁盘缓存并随 `v0.1.0-core-upgrade.34` 发布；7060 用户节点实测重启加载从约 24 分钟缩短至 6 秒，一键脚本与 Xboard 安装命令同步到 `.34`。
- 2026-12-29：一键配置向导（`configure.py` / `provision.py`）补全 `tsubasa` 核心选项与 `transport=udp/faketcp/auto` 监听预检，随 `v0.1.0-core-upgrade.35` 发布。
- 2026-12-29：按方案 A 接入 tsubasa 原生端口范围（最多 64 个连续端口）：Xboard 节点 `port` 范围校验/API `ports`/订阅首端口，V2bX 原生 `HOST:FIRST-LAST` 监听与逐端口预检，随 `v0.1.0-core-upgrade.36` 发布。
- 2026-12-30：适配上游 `v313.71`（发布提交 `d835a17`，服务端安全修复与性能优化），fork 分支 `unlimited-31371` 提交 `a96aa21`，yamabiko fork 同步 313.71 提交 `802cee6`；随 `v0.1.0-core-upgrade.37` 发布。
- 2026-12-31：适配上游 `v314.03`（发布提交 `9d26211`，服务端安全修复与性能优化），fork 分支 `unlimited-31403` 提交 `606ea02`，yamabiko fork 同步 314.03 提交 `95e7b7f`；随 `v0.1.0-core-upgrade.38` 发布。

- M1：V2bX core/tsubasa + T1–T4 本地真实回环通过
- M2：Xboard 类型/表单/订阅 + T5–T6 离线回归通过
- M3：测试 VPS 端到端 T7（yamabiko Windows CLI 真订阅真代理）
- M4：全量 CI 绿 → 发布 `.30`（一键脚本/菜单/Xboard 安装命令同步钉版）→ 生产节点按需启用

每阶段结束仓库可构建、已交付部分端到端可跑；M3 前不动任何生产节点。

## 9. 风险与回滚

| 风险 | 处置 |
|---|---|
| 上游握手加密未外部审计 | 定位增值线路，不承载主力流量；钉 tag 不追 main |
| Android 无客户端 | 订阅页明示；不影响现有协议用户 |
| 大量用户资源消耗 | 不设硬上限；用户密钥、会话和连接占用随用户数增长，监控服务器 CPU/内存并按资源扩容 |
| FEC 计费放大 | 口径=线上字节，套餐说明标注 |
| 订阅刷新后需重启 yamabiko 生效新节点 | 引导文案注明；换密码场景 Reload 服务端即时断旧会话 |
| 回滚 | 面板停用/删除 tsubasa 节点即断流；V2bX 二进制按现有备份原子回退；零迁移无需回滚数据库 |

## 10. 明确不做（本期）

- 节点级限速/设备数限制（上游无钩子）
- 端口范围监听与多路径 also 下发（二期）
- Android 客户端、iOS 上架
