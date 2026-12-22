# 传输、会话与兼容性

本文件供核心与 Worker 开发者查阅。使用方法见 [项目首页](../README.md)，部署方法见 [Worker 指南](WORKER.md)。

| 主题 | 入口 |
| --- | --- |
| 建连 | [认证](#信令与认证) · [传输选择](#传输选择) · [ICE 与打洞](#ice-直连nat-状态与端口映射) |
| 中继 | [固定入口](#固定入口直连) · [Peer Relay](#peer-relay-节点中继) · [Hole](#hole-设备中继) · [TURN](#ice-与-turn) |
| 数据 | [QUIC 通道](#共享-quic-与通道) · [统计](#连接统计) · [语音](#房间语音) · [会话恢复](#可恢复应用会话) |
| 房间与平台 | [房间控制](#房间控制与按需信令) · [Android](#android-网络边界) · [手动 NAT 检测](#图形客户端手动-nat-检测) |

## 信令与认证

客户端通过 WSS 连接 Worker，`server.password` 只控制信令准入。`room.password` 仅供客户端之间认证，既不上传原值，也不上传可离线验证它的哈希。

PAKE 入房先接收 `join_challenge`，再用设备私钥签署 `join_proof`。证明绑定当前 WebSocket 的随机 256 位挑战和本次声明 ID，不能跨连接重放。相同证书可凭此证明恢复信令；其他证书不能替换仍经直接或代理信令在线的同名设备，应改用不同设备名。

`auth_mode: pake-cpace-v1` 使用 CPace draft-21 的 Ristretto255 / SHA-512 实现和显式密钥确认。房间密码的 UTF-8 字节直接作为 CPace 的 PRS 输入。密钥交换复用 `github.com/mendsec/cpace v0.1.0`，不自行实现曲线运算；该依赖及本项目的协议组合尚未经过独立安全审计。

认证按需在打洞前经 Worker 转发 `peer_auth` 完成。映射、语音或中继需要对端时才发起认证；收到房间成员目录、读取普通快照不会验证空闲设备。浏览服务目录的显式请求见 [服务发现](#服务发现)。`data` 使用标准 Base64，解码后最多 1024 字节。

等待建立传输的设备在快照 `peer_transports` 中以 `authenticating` 显示“验证中”。认证通过后由实际连接状态接替，失败或超时显示错误，撤销连接请求后移除。已有健康通道继续显示原连接；空闲设备和仅浏览世界触发的认证不增加连接项。

上下文绑定认证版本、房间名、按设备名排序的双方设备名、runtime 和证书指纹；每端的本机信息来自本地，session 为本次随机 128 位标识。双方完成库提供的密钥确认后，响应端再返回独立派生密钥生成的 ACK。未确认的设备不得启动对端拨号、打洞或 TURN 分配。

客户端用设备私钥签署 `declaration`，绑定映射 ID、服务与暴露地址的 SHA-256 摘要、固定入口、中继选择、网络代次和声明修订号。摘要按提供 / 消费用途分离，避免重复携带完整配置及 Minecraft 元数据。Worker 保存并转发原始签名；客户端先用 PAKE 确认证书，再验证声明及映射摘要，拒绝旧修订及 Worker 替换的内容。同一运行身份重新认证时保留已接受的声明及发现修订号。房间目录只携带单独签署的发现声明，服务信息仍限制为 32 项、2 KiB，不包含本地监听地址。本机服务从本地配置按相同限制恢复。Hole 中继设备也须与端点完成认证，端点核验中继签署的入口。

PAKE 输出经 HKDF-SHA256 派生会话密钥，再按用途和发送方分离信令、ACK、QUIC 确认密钥。ICE 描述、候选和端点打洞消息携带 `peer_proof`，认证原始 JSON、session、方向及序号；客户端使用认证后的内层内容。`body`、`mac` 使用标准 Base64，解码后分别最多 32 KiB、固定 32 字节，不能只用编码后的字符串长度判断。外层仍受普通消息 64 KiB 限制。Worker 只缓存并重放校验过的协议字段，保持认证正文不变；客户端拒绝重复序号及超出 512 条窗口的旧消息。Worker 的 start_echo / GO 仅作为时间提示，仍核验本轮 nonce 与等待上限，不能携带新的目标地址或授予身份。

所有 QUIC 路径核对已认证的指纹，HMX hello 还须用 PAKE 派生密钥确认 TLS 1.3 `tls-exporter`、认证 session 及传输代次，成功后开放业务。不支持 PAKE 的 Worker 或对端不能降级接入。设备更换网络路径时可复用同一运行身份的认证结果。

每客户端同时最多 8 个待认证交换，每分钟最多发起 32 次，20 秒超时；限额不依赖对方自报的设备名。超时后保留待连接请求并按同一窗口重试，过期请求通过重新同步恢复。认证完成后同步处理待连接通知，再请求重放提前到达的 ICE。重新认证会更新传输绑定并请求新传输代次，丢弃旧 ICE 缓存及 Hole 路由。最多缓存 32 个身份，优先回收同设备及其他未被活动连接或中继路由引用的历史身份。PAKE 防止离线猜测和不持有密码的公共信令冒充，但无法阻止在线猜测、消息丢弃或同密码成员冒充。服务和拓扑等上报元数据仍对 Worker 可见。

| 标识 | 作用 |
| --- | --- |
| `device_name` | 房间内的设备名 |
| `runtime_id` | 本次运行实例 |
| transport ID / generation | 设备关系 / 连接尝试代次 |
| `core_version` / `worker_version` | 实际软件版本，用于能力判断 |
| `platform` | 宿主应用类型，用于设备图标 |

运行实例、认证 session、请求及房间帧 ID 均使用非零的 32 位小写十六进制字符串。修订号和代次使用十进制 `uint64` 字符串，不含前导零，最大值为 `18446744073709551615`；修订号及认证消息序号必须大于零。

同一进程的证书与应用会话独立于网络路径。服务器、房间、凭据或设备名变化会结束旧运行范围；对端更换证书会清理旧身份的上游会话。

### 设备平台标识

宿主通过 `Options.DevicePlatform` 在创建核心时设置应用类型，配置文件不包含此字段。平台标识独立于操作系统，仅用于展示。

| 宿主 | `platform` | 设备图标 |
| --- | --- | --- |
| CLI | `cli` | 服务器 |
| 桌面 GUI / 独立 stdio 核心 | `desktop` | 电脑 |
| Minecraft 模组，包括 Android 原生核心 | `Minecraft` | Minecraft 方块 |
| Android 手机应用 | `phone` | 手机 |
| Wear OS 应用 | `wear` | 手表 |

`join` 和 `member_update` 携带 `platform`。Worker 保存该字段，并写入签名 `room_state.members[].platform`、`panel_snapshot.members[].platform` 和 `transport_ready.peer_platform`；休眠恢复后保留。

核心通过 `Snapshot.platform` 和 `peer_transports[].platform` 提供本机与对端类型。旧客户端可省略字段；面板和桌面连接图对缺失或不支持的类型使用通用设备图标，不按设备名或提供的服务推断平台。

本地 WS 测试须显式开启 `transport.allow_insecure_signal` 或 CLI `-allow-insecure-signal`。
凭据不进入快照，日志规则见 [核心说明](../core/README.md#日志与事件)。

设备 QUIC 在 TLS 成功后安装独立 BBR 控制器，保留 pacing 和路径 MTU 约束。
依赖与许可证见 [BBR 实现来源](../core/internal/congestion/README.md)。

## 传输选择

| 配置 | 网络 profile | ALPN |
| --- | --- | --- |
| 未公布固定入口 | `ice-quic-mux-v1` | `hole` |
| 任一端公布固定入口 | `fixed-quic-mux-v1` | `hole` |

普通连接使用 ICE，IPv4 / IPv6 均参加候选探测。已移除的配置与升级顺序见 [Worker 兼容说明](WORKER.md#升级与兼容)。

ALPN 只标识应用协议；核心与 Worker 按数值语义版本判断功能，前端版本不参与。
`hole_version` 等字段标识消息格式。运行实例、代次和证书仍独立校验。

默认 STUN 为 `stun:stun.cloudflare.com:3478`，显式空 `ice.stun_urls` 只收集本地候选。
TURN 默认由 Worker 签发短期凭据，也可手工配置或关闭。

## ICE 直连、NAT 状态与端口映射

### 协商与阶段切换

双方声明 `punch_version: nat-punch-v1` 和 `direct_order: ice-first-v1` 后，Worker 通过 `transport_ready.direct_stage` 协调：

1. `ice`：先执行普通 ICE，不等待 NAT 分类、不交换打洞 offer。
2. ICE 失败：以 `transport_restart.reason: ice_failed` 切换新 generation。
3. `punch`：交换 NAT 证据并选择算法；这次切换不消耗预测轮次。

固定入口和仅中继跳过此流程。未共同支持新顺序时只执行普通 ICE，失败后进入中继。
支持并发启动且首选 Hole 时，两条支路独立建立，见 [后台升级](#中继后的后台升级)。

支持缓存的 Worker 上，客户端按需分类。普通 ICE 直连成功后可以后台补采诊断信息。
进入 `punch` 时，未命中的一端在本机预约下采样并在发 offer 前释放预约。每次分类最多尝试 3 次，每次用新 socket，预算 20 秒。
IPv4 不适用时仍执行普通 ICE，失败后跳过预测打洞。

### 成功直连模型缓存

Worker 和双方核心均达到 `1.1.2`，并协商设备调度、同步校准、模型复用和 Worker 协调起跑时启用。旧版仍按原流程连接。PAKE、信令委托、Hole 中继和本次运行的证书生命周期保持不变。

1. 客户端按信令地址和房间从本机随机种子派生独立的 Ed25519 认领密钥和 AES-GCM 加密密钥。设备名不参与派生。入房时 `nat_cache_claim` 签署本次挑战、房间、设备名、运行 ID、证书指纹和声明 ID。签名仅用于绑定当前信令连接的缓存身份，同名在线冲突仍按入房规则处理。
2. Worker 仅在进入 `punch` 时向本机下发 `nat_cache`。每房间每个缓存公钥保留一个成功模型，最多 128 个公钥。复制配置或使用相同设备名无法认领，使用同一份种子的实例可以共享该槽位。Worker 可关联同一房间内的认领公钥，常规打洞信令仍包含双方交换的模型。
3. 客户端用网络类型、接口、本地 IPv4、可取得的网关及接口与分类配置作为密文的附加认证数据。连续运行且网络代次未变时可直接复用。重启或切网后还要求本次普通 ICE 的 IPv4 STUN 反射地址与已知出口有交集。缺少证据、解密失败或已过期时重新采样。路由器端口映射生成的候选不参与匹配。
4. 两端独立决定是否命中。命中跳过完整分类，保留预约、每轮必要的 STUN 校准和双方计划验证。旧端口不跨连接复用。模型不适用于当前配对或校准失配时，双方协调刷新。过程记录中的 `cache_hit` 和 `cache_miss` 表示本端结果。
5. 双方在同一代次、轮次和校准序号上完成预测直连、验证并启用业务通道后，分别随 `transport_established` 报告 `punch_success`。Worker 核对双方校准、GO 和安装结果后按槽位版本更新密文。普通 ICE、失败轮次、中继及单边报告均不写入。并发旧版本报告丢弃。

模型过期时间从原始采样时刻计算。命中及补充 IP 都不续期。Worker 的 [有效期设置](WORKER.md#配置与发布) 同时约束客户端。网络特征和出口重合只能提供复用依据，无法保证运营商未更换映射策略。

本机仅保存种子或系统密钥，持久存储不可用时使用当前引擎的临时种子。清除种子后原槽位随有效期回收。

| 平台 | 本机保存位置 |
| --- | --- |
| Android 手机、Wear、Minecraft FCL | 各自应用的 Android Keystore，使用不可导出的 HMAC-SHA256 密钥 |
| Windows | `%LOCALAPPDATA%\<应用目录>\nat-cache.key`，使用当前用户的 DPAPI 保护 |
| Linux | `$XDG_STATE_HOME/<应用目录>/nat-cache.key`，默认从 `~/.local/state` 开始，目录限本人访问，文件权限 `0600` |
| PenMods | `/userdisk/PenMods/plugins/hole_plugin/.state/nat-cache.key`，沿用 Linux 权限限制 |

CLI、桌面和 Minecraft 的应用目录依次为 `hole`、`hole-desktop`、`hole-minecraft`。非 Android 宿主可用绝对路径 `HOLE_NAT_CACHE_DIR` 指定私有目录。

### 成功配对缓存

Worker 与双方显式协商 `pair_cache_version: pair-cache-v1` 后，预测打洞成功或缓存重连成功的设备对会保留实际端点。每端保存自己的本地绑定 IP / 端口、实际对端地址、对端认证上报的本端地址和网络特征。共享核心在 Engine 内保留一份，Worker 在现有 SQLite Room 中持久保存密文。

缓存身份沿用本机种子和入房 `nat_cache_claim`。配对加密密钥使用独立的 `pair-cache-v1/seal` 派生用途。每个无序公钥对只有一条最新配对元数据，双方各自上传用自身密钥加密的端点副本；下发时只发送接收方自己的副本。附加认证数据绑定协议版本、双方公钥和连接版本，两个设备的种子无需相同。

| 字段 / 消息 | 作用 |
| --- | --- |
| `pair_cache` | `transport_ready` 中的本端公钥、对端公钥、`server_now`，命中时附连接 `revision`、`end_at` 和本端密文 `sealed` |
| `pair_success` | 双方随 `transport_established` 上报密文和对端公钥；预测成功还需匹配轮次、校准序号和 GO |
| `pair_cache_end` / 节点 `pair_ends` | 上报连接版本和 `end_at`；节点报告由已有分组信令转交 Worker |
| `pair_cache` 就绪消息 | 用 PAKE 认证的本次随机数、缓存版本和设备公钥，确认双方已经重绑旧端口 |

`end_at` 是连接结束或该设备所在分组失去全部 WSS 时的毫秒时间戳。连接结束由客户端报告；分组最后一条 WSS 关闭时，Worker 为相关配对补记时间。晚到的更早时间可以前移期限，查询、重复成功报告、重试和 WSS 恢复均不续期。未知结束时间的旧记录不用于重连。

重连先使用当前证书、运行 ID 和指纹完成 PAKE，再重绑原本地端口，只探测缓存中的实际对端地址，并建立新的 QUIC 和业务通道。

缓存尝试先于普通 ICE 和并发中继。缓存校验、端口重绑和就绪交换最多 3 秒；双方就绪后，UDP 探测、QUIC 握手和业务通道协商另有 2 秒。两个阶段均不超过 `end_at` 后 180 秒的剩余窗口。解密失败、网络变化、端口占用、对端变化或超时会让双方进入普通 ICE、预测和中继流程，保留已有 NAT 模型缓存。

客户端根据 `end_at`、Worker 的 `server_now` 和本机收到消息后的经过时间计算剩余窗口。每设备最多 32 个配对，每房间最多 128 个，优先回收已结束条目。过期及失败版本在访问、更新或现有 Room alarm 中删除，元数据、双方密文与索引一并清理；没有逐配对倒计时。新的实际成功连接替换该设备对的旧版本，旧版本报告不能影响新连接。

### NAT 证据与算法

| 双端证据 | 方式 |
| --- | --- |
| 双端端点无关映射 | ICE 交换候选；initiator 先发 Binding，再发 `ice_start` |
| 锥形 + 有递增 / 递减证据的对称型 | 锥形保留 STUN socket，扫描 20 个预测端口；对称端用 10 个新 socket；锥形端验证 ACK 后拨 QUIC |
| 双对称均有跨 socket 递增证据 | 预绑定 32 个 socket 后独立校准 P，目标 P + step × 16；重试为 64 个 socket、偏移 32 |
| 双对称仅有同 socket 递增证据 | 在校准 socket 上尝试对方 P + step |
| 地址池有趋势或样本不足，另一端证据适用 | 双方支持 `pool_prediction` 时有限扫描 |
| 不可预测或证据不适用 | 进入中继 |

**解析与校准规则：**

- 预测只使用 IPv4，DNS 与 socket 使用同一平台网络。
- 分类 STUN 最多 16 项，并发解析，每项最多 4 秒；去重后按配置顺序采样，总预算 20 秒。
- 预测校准将去重目标随机排序，优先选择与上次不同的服务器 IP，再选其他端口。
- 单次 Binding 最多 3 秒，每轮最多 3 次；失败后换服务器和校准 socket，不重复使用本轮失败端点。

`pool` 模式按本轮校准 IP 的组内证据选方向：递增 / 递减用观测步长，步长未知取 1；稳定组试当前端口，样本不足默认向上扫描。
不规则组要求刷新。窗口裁剪到 1–65535，不回绕；socket 数 × 目标端口数最多 256。

锥形端保留校准 socket，其他端预绑定业务 socket 后独立校准。校准后的业务映射仍可能使用其他公网 IP。

**锥形地址池额外阶段：**

双方声明 `punch_cone_pool: retained-v1` 且支持同步校准时，可在普通三轮后继续尝试：

| 条件 / 步骤 | 约束 |
| --- | --- |
| 锥形端 | `no_pat: suspected`、`port_preservation: preserved`；至少两个出口各只有一个端口，趋势为 stable / unknown |
| 对端 | 已分类为对称型，双方模式为 single / pool |
| 进入条件 | 三轮都完成发包，无认证 ACK、未启动 QUIC，双方交换 `failed.result: unreachable` |
| 保留资源 | 第三轮锥形 socket 与端口；映射端口须等于本地端口 |
| 备用 IP | 从已观测 IP 中随机选，排除第三轮实际 IP，最多 3 个，各试一次 |
| 轮次 4–6 | 锥形发 `pool_select`，只替换计划 IP；对称端重新预绑定和校准 |
| 结束 | ACK、校准失败、模型过期或预算耗尽；额外阶段不刷新模型 |

额外阶段保留 generation 和设备预约。校准重试只更换对称端 socket；锥形端不再访问 STUN。
备用 IP 尚未确认可达，源端点仍须匹配计划并通过挑战认证。

启用模型缓存时，本次 ICE 观察和历史出口按 IP 去重，最多保留 24 个。前三轮锥形端成功校准的新 IP 也能用于本次额外阶段，双方和 Worker 按记录核对。对称端按 IP 保留已有趋势，新出口从未知趋势开始。只有再次成功直连才回写更新后的地址池。

### 打洞预算

以下预算可提前成功或取消，不含预约排队、模型更新和轮末收尾：

| 项目 | 默认上限 |
| --- | --- |
| 锥形 ICE | 最多 3 次 |
| 普通预测 | 最多 3 轮；双对称 socket 数依次 32、64、64 |
| 未协商同步校准 | 每轮 `timeout`，默认 10 秒 |
| 同步校准 | 每轮 `timeout + 5s`，默认 15 秒 |
| Worker 统一启动 | 校准 `timeout + 5s`，启动 15 秒，UDP / QUIC `round_timeout`；默认每轮 36 秒、三轮 108 秒 |
| 锥形地址池 | 最多额外 3 轮，各轮采用同样预算 |
| UDP / QUIC | 默认 6 秒 |
| 轮末收尾 | `timeout + 10s`；统一启动另加 `15s + round_timeout` |

未使用统一启动时，UDP / QUIC 包含在单轮执行预算内。
失败轮次须先交换双方结果，再进入下一轮。`direct_exhausted` 表示分类或预测已耗尽，不额外重试三组。

| 记录 | 内容与保留量 |
| --- | --- |
| `punch_diagnostics` | 最近 6 个预测轮次，包含校准次数、端口计划、发送 / 接收 / 丢弃计数和最终原因 |
| `NATPunchProcess` | 最近 6 次连接尝试、4096 条近期事件、512 条步骤事件 |
| 原始事件 | ICE、预测、中继、STUN 事务、socket、轮次模型与计划 |
| `pool_ip` / `retained_socket` | 备用候选 IP / 是否保留锥形 socket |

`socket_observed` 为真才表示已覆盖本轮所有 socket 的底层读取，计数含 QUIC 包。
本地发送成功不证明对端收到；零接收也不能单独定位防火墙原因。记录不含载荷、密钥、挑战值或凭据。

### 设备级调度与模型更新

| 能力 | 作用 |
| --- | --- |
| `punch_schedule: ordered-v1` | 统一设备预约顺序 |
| `punch_model_reuse: true` / offer `model_reuse: true` | 复用首次交换的有效模型 |
| `punch_calibration: barrier-v1` | 同轮同 trial 的校准屏障 |

设备名较小的 initiator 先取得本机预约并发 `reserve`；另一端收到后取得预约并发 `reserved`。
预约持有到预测结束，排队受本代次 context 限制；健康连接的业务与保活不排队。

模型过期，或校准的 IP、方向、余数失配时，发送 `failed.result: refresh`。
双方完成轮末确认后，在剩余普通轮次中重新采样并交换 `model`：采样最多 20 秒，整个更新阶段最多 25 秒。
新证据仍不适用时结束；额外地址池阶段不更新。未协商模型复用时每轮交换模型。

同步校准要求 ordered-v1 和 ice-first-v1，流程如下：

1. 准备 DNS、业务 socket 和校准 socket，发送 `calibrate(round, trial)`，trial 为 1–3。
2. 收到对端同轮同 trial 后执行 Binding。
3. 发送 `calibrated`：ok 携带映射计划；retry 表示换 socket 重试；refresh 表示更新模型；exhausted 结束本轮。
4. 任一端 retry 时，双方丢弃结果并重新校准；尚未发包的业务 socket 保留。
5. 双方均 ok 且计划有效时启动；未协商统一启动时由 initiator 发 `go`。

未协商同步校准时使用 READY / GO。屏障不要求设备时钟同步，也无法控制其他进程或同 NAT 设备的端口分配。

### Worker 统一启动与半 RTT 补偿

双方显式声明 `punch_start: worker-rtt-v1` 且支持同步校准后，由 Worker 发 GO：

1. 双方完成计划验证、业务 socket、QUIC listener 和接收准备。
2. 各端经实际 WSS 发 `start_probe`，Worker 回 `start_echo`；用本机单调时钟测量 RTT。
3. 各端发 `start_ready`，携带启动 nonce 和 `rtt_ms`。
4. Worker 收齐同轮同 trial 的有效准备记录后，持久化启动决定并向两端发 GO。
5. 每端等待 `ceil((max(RTT_A, RTT_B) - RTT_本端) / 2)` 后主动探测。

| 约束 | 值 |
| --- | --- |
| RTT | 1–10000 ms |
| 补偿等待 | 最多 5000 ms |
| 准备记录有效期 | 15 秒 |
| GO | 回显各端 nonce，只实时发送一次；测量与 GO 不回放 |

客户端发出的 GO 在此模式下无效。旧 generation、trial、nonce 不能用于新启动。
半 RTT 补偿是估计，持续探测用于容忍不对称与排队抖动；过程记录保存 RTT 和等待时长，不保存 nonce。

### 打洞消息与认证

`nat_punch.punch` 按阶段携带以下消息：

| 消息 | 用途 |
| --- | --- |
| `offer` | NAT 快照、nonce、资源参数和可选能力 |
| `reserve` / `reserved` / `model` | 预约与模型交换 |
| `ready` / `ice_start` | 兼容校准准备 / ICE 检查 |
| `calibrate` / `calibrated` | 同步准备与校准结果 |
| `start_probe` / `start_echo` / `start_ready` | 统一启动的 RTT 测量与准备 |
| `go` / `failed` / `abort` | 启动、失败、取消 |
| `pool_select` | 额外阶段的备用 IP |

Worker 校验设备对、运行实例、网络代次、授权及消息限额。预约角色和阶段必须匹配：
模型有效、双方同次校准成功后才可启动；下一轮须先收齐上一轮失败结果，refresh 还须收齐新模型。
`pool` 要求双方 offer 均声明 `pool_prediction: true`。

| 协商能力 | 每端每代次信令缓存 |
| --- | --- |
| 基础 | 12 条 |
| 设备调度 | 20 条 |
| 同步校准 | 40 条 |
| 锥形地址池 | 80 条 |
| 统一启动 | 112 条 |

缓存可在 Worker 休眠恢复后回放，启动测量和 GO 除外；消息按阶段、轮次和 trial 过滤。

**UDP 认证与发包：**

- PAKE 会话密钥结合双方 nonce、transport ID、generation 派生独立的 HMAC 密钥，认证轮次、socket ID、序号和挑战；ACK 回显挑战。公开信令中的 nonce 不能用于计算探测密钥。
- 源端点限于本轮计划。每端 PROBE + ACK 最多 200 包 / 秒，每 socket 间隔至少 200 ms。
- 在 UDP / QUIC 预算内持续发送，ACK 优先；拨号端回复 ACK 后保留主动 PROBE 机会。
- 首个有效 ACK 触发 QUIC 拨号后停止主动 PROBE，握手期间继续回复；接收端探测至建连或本轮结束。
- 非零 32 位序号配合 64 包窗口去重，ACK 回显探测序号；`probe_limit` 为 0 / 省略表示无次数上限。

完整持续探测需要双方更新，旧端仅接受序号 1–8。
QUIC 双向指纹、DATAGRAM 和 mux hello 均验证后才发布 active，并沿用命中的原 socket。

### 打洞配置

字段位于 `ice.punch`，双方取较小的预算与扫描宽度：

| 字段 | 默认 | 范围 |
| --- | --- | --- |
| `sockets` | 10 | 1–64 |
| `scan_width` | 20 | 1–256 |
| `dual_sockets` / `dual_retry_sockets` | 32 / 64 | 1–64 |
| `timeout` | 10s | 1–30 秒，基础预算 |
| `round_timeout` | 6s | 至少 500 ms，不超过完整预算 |

### 自动端口映射

`ice.port_mapping: auto` 为默认路由接口的 ICE UDP 端口申请映射，先 IGD，再 NAT-PMP。
外部端点作为 srflx 候选发布，仍由 ICE 验证可达性。

租约续租失败或地址变化时标为不可用，实际连接失效后重连。路径结束时尝试删除映射。
申请失败继续普通 ICE；固定入口和仅中继不申请。

### NAT 状态上报

`nat_status` 更新展示快照，直连或回退中继后均可发送。信令委托期间报告排队，不单独唤醒 WSS。

| 约束 | 行为 |
| --- | --- |
| 消息体 | `nat.snapshot`；兼容字段 `nat.addresses` 为空 |
| 大小 / 频率 | 最多 4096 字节；每端每代次间隔至少 30 秒 |
| 校验 | 传输、目标、运行实例、网络代次；旧授权另查租约 |
| 持久化 | Worker 保存，休眠后回放 |

### 分类与预测证据

映射类型、过滤、端口保持和可预测性分别判断。服务器不支持 CHANGE-REQUEST 或来源无效时，保留信息不足；超时不能证明过滤类型。

| 字段 / 结论 | 证据 |
| --- | --- |
| `endpoint_independent` | 映射稳定，过滤未知 |
| `firewall` | 无地址转换，存在受限过滤 |
| `predictable_incremental/decremental` | 原 socket 至少 3 个不同目标的首次端口依次 ±1，新 socket 同 IP 延续；总跨度不超过 1024 |
| `incremental/decremental` | 跨 socket 延续趋势，但未满足严格连续条件 |
| `unknown` | 缺少有效验证；已确认的映射与稳定性仍保留 |

预测模型包含 `port_step`、`public_ip`、`last_mapping_port`、`allocation_scope`。
同 socket 模型需至少三个映射、多个目标 IP、稳定重传和递增顺序；跨 socket 模型另用三个 socket 验证余数与复用。
仅同 socket 证据不启用固定目标多 socket。所有趋势均为有限样本。

**多公网 IP：**

按 IP 分组分类，对称型证据优先；均不足时显示 address_pool，complete 只表示采样结束。

| 分组字段 / 规则 | 说明 |
| --- | --- |
| `ip_evidence` | 按 IP 排序，最多 24 组；每组最多 16 个目标、48 个端口 |
| `ip/targets/ports/trend/step` | IP、不同目标数、不同端口数、趋势、可选步长 |
| 趋势 | 至少三个目标、三个端口、同向且跨度 ≤1024；无需跨 socket 验证，但只报告“可能” |
| 步长 | 最小非零差值，端口余数一致时记录 |
| 不稳定 / 少样本 / 相同端口 | irregular / unknown / stable |

重复响应不增加目标数。各 IP 的方向独立，不填充全局递增模型；样本少的组不覆盖其他组的充分证据。

诊断快照按网络代次隔离，5 分钟过期。未启用缓存的 Worker 上，客户端未建连时每 5 分钟刷新，建连后上报并停止周期探测。诊断过期不影响[成功直连模型缓存](#成功直连模型缓存)。
对端未上报与信息不足分别展示，路由器映射地址不改变 NAT 分类。

## 固定入口直连

### 能力与协商

设备通过 `transport_profiles` 声明 `fixed-quic-mux-v1`；配置入口的一端只公布 `advertise`，不公布本机 `listen`。

| 情况 | 行为 |
| --- | --- |
| 仅一端有入口 | 另一端拨号 |
| 两端均有入口 | 先以设备名较小端监听，失败后交替方向 |
| 任一端不支持 | `protocol_mismatch` |
| 任一端要求仅中继 | `fixed_relay_conflict` |
| 连接失败 | 只重试固定入口，不进入 ICE / TURN |

`transport_ready` 使用 `phase: fixed`，携带入口、listener_id、dialer_id；initiator_id 等于 dialer_id。
Worker 持久化身份、指纹、方向和代次，以 expected_generation 合并双方同次失败。

退避为 1、2、4、8、15 秒，之后最多 15 秒，成功后清零。网络、入口或身份变化重新协商。

### 监听与身份校验

每个运行实例共用一个固定 UDP 监听和 QUIC Transport。拨号使用平台网络与 DNS，每次重新解析，单次拨号、TLS 和控制认证总预算 10 秒。

首个 HMX/1 hello 定位设备关系，再核对证书、profile、transport ID、双方 runtime、generation 和版本。
认证后才允许 OPEN_MAPPING / MAPPING_ACK 和应用通道；连接关闭不释放整个共享监听。

### 重连与状态展示

固定路径不收集 ICE 候选、不申请 TURN。变更本机入口立即停止旧路径并重建；身份和映射未变的应用会话可恢复。

| 快照字段 | 含义 |
| --- | --- |
| `profile/phase/path_type: fixed` | 固定入口路径 |
| 入口、监听方、拨号方 | 协商信息 |
| `local_address/remote_address` | 实际端点，缺失时省略 |
| `state/error` | 当前连接状态与失败原因 |

客户端显示“固定入口直连”，隐藏不适用的 ICE / TURN 字段。监听由 CLI 配置，其他客户端可拨号。
通用 QUIC 统计见下节。

## 连接统计

### 丢包与速率

`rtt_ms` 是 QUIC ACK 采样的平滑往返时间。丢包按当前连接累计，换路后重置，与前端刷新频率无关。

| 对象 | 方向 / 口径 |
| --- | --- |
| `send_loss` | 本机 → 对端；丢失数 / 已 ACK 或判丢样本数 |
| `receive_loss` | 对端 → 本机，来自对端反馈 |
| `quic_loss` | 双向丢失总数 / 双向样本总数 |
| `bandwidth.send/receive/total` | 上行、下行、合计的峰值和平均速率 |

丢包对象的 scope 为 connection，samples / lost_packets 是字符串整数，rate_percent 为数值或 null。
无样本时为 null，无活动连接或旧核心不支持时省略对象。纯 ACK、在途未判定包、ECN 和 MTU 探测失败不计入判丢。

双方 hello 协商 `quic_stats: true` 后，通过已有控制流立即并每 2 秒发送 QUIC_STATS。
接收端校验计数并重算比例；6 秒无有效反馈时省略 receive_loss / quic_loss。
这是 [QUIC 判丢估计](https://www.rfc-editor.org/rfc/rfc9002.html#section-6.1)，乱序可能造成误判，也不能显示外层 TCP / TLS 已恢复的链路丢包。

速率从 mux 握手后每秒采样累计 QUIC 字节，单位为十进制 bit/s：

| 字段 | 计算 |
| --- | --- |
| `peak_bps` | 各区间字节增量 × 8 / 实际秒数的最大值 |
| `average_bps` | 累计字节 × 8 / 有流量区间总时长 |
| `sample_seconds` / `elapsed_seconds` | 目标周期 1 秒 / 最近采样的连接时长 |

上、下行平均各按本方向有流量区间计时，合计按两者区间并集；合计峰值取同一区间之和。
采样间隔内的短突发与空闲无法进一步区分。数值含 QUIC 重传、ACK 和控制开销，不含 UDP/IP 或中继外层封装，表示实际使用量。

### 实际地址与流量

预测打洞通过认证 hello 的 `observed_address` 回传对端所见端点：
local_address 优先用该值并标 prflx，remote_address 为实际目标。
缺失时退回命中 socket 的具体本地地址；通配监听可查询出口路由，无法确定则省略。

普通 ICE 同样保留有效、地址族一致的观察值；与候选不同则标 prflx。
本机 TURN 保留分配地址和类型，远端地址取选中候选。观察值只用于展示，不参与选路或 NAT 分类。

线路快照 `observed_local_address` 单独提供活动连接经认证对端确认的端点，不回退到候选、网卡或监听地址。普通 ICE、预测打洞与固定入口均从当前已建立连接读取；固定入口的 `local_address` 也优先使用该值。无有效反馈、断开或暂停时省略；拒绝通配、回环、链路本地、多播和地址族不符的反馈。该字段为可选快照字段，QUIC hello 格式不变。

本机使用 TURN 时，对端确认的是中继分配地址，界面须标明“中继出口”。Hole 从中继返回的认证 ACK 获取本机地址，不采用内层 QUIC 看见的中继服务器地址。节点中继不发布虚拟端点，其实际地址可从承载它的活动直连线路读取。

| 字段 | 含义 |
| --- | --- |
| 映射 `protocol` | 实际应用协议，按此选择 TCP / UDP 会话计数 |
| `read_bytes` / `written_bytes` | 本地读入并发送 / 从对端接收并写入本地的应用字节 |
| `tcp_read_bytes/tcp_written_bytes` | TCP 重放兼容统计 |
| 线路 `bytes_sent/bytes_received` | 包含协议开销的线路累计字节 |
| `retry_count/dropped_datagrams` | 重试 / 本机丢弃，独立于网络丢包 |

映射字节按当前运行累计，TCP 会话结束不归零；映射与线路流量口径不同。

## Peer Relay 节点中继

A 与 B 无法直连时，Peer Relay 复用 A↔R、R↔B 两条已认证直连。
外层可来自普通 ICE、预测打洞或固定入口，不创建辅助连接、不建立中继链。

三端 join 和 mux hello 声明 `peer_relay_version: peer-relay-v1`。
Worker 只选双方都确认 direct / fixed、身份和网络代次仍有效的边，按设备名选首个未满额节点。

| 协调 / 数据 | 规则 |
| --- | --- |
| 授权 | Worker 发 peer_relay_grant，向端点发 phase: peer_relay |
| 绑定 | 随机 128 位 route、三端 runtime、两条直连及端到端 transport ID / generation |
| 外层 | QUIC DATAGRAM，`HPR\x01` 前缀加 UDP 分片，每帧最多 1100 字节 |
| 内层 | 端到端 QUIC 最多 1200 字节，终端重组，R 只转发 |
| 队列 / 容量 | 每外层连接 64 帧；每节点 8 条授权，每端 8 条路径 |
| 握手 | 最多 8 秒 |
| 回收 | 任一端 2 分钟无认证流量；每 10 秒检查 |

三端再次核对当前直连与身份。1.1.0+ 的本地授权使用 lease_until: "0"，旧组合遵循协商租约；已回收授权不能被旧代次复活。

初次身份或协议失败停止该设备对并保留错误。无节点、握手失败或外层失效时，推进代次并进入暂存的首个 Hole / TURN 轮次。
快照用 path_type: peer_relay 和 relay_device 标识路径，RTT 来自内层 QUIC。

### 中继后的后台升级

双方声明 path_upgrade，Worker 支持且使用本地授权时，按“直连 > Peer Relay > Hole / TURN”升级。
仅中继、固定入口和纯房间控制关系不自动探测。

| 触发 | 行为 |
| --- | --- |
| 首选 Hole 且双方声明 parallel_start | 初始或失联重建时同时启动 Hole 与直连 |
| Hole 先就绪 | 先承载业务，直连继续 |
| 直连先就绪 | 双端确认后启用，随后撤销中继 |
| 新 Peer Relay 可用 | 立即验证候选；节点失败冷却 30 秒 |
| 中继已建且无并发探测 | 15 秒后由 initiator 请求 auto_upgrade |
| 整次升级失败 | 30 秒起倍增退避，最多 5 分钟 |

每设备对最多两条路径，各自保留代次、授权和重试。不能按两支路 generation 大小选择业务路径。
并发中继失败独立回退，不取消直连；迟到结果不能重新绑定已替换的路径。

启动时 Hole 已失败且尚无一端报告连接成功时，预测打洞失败后会重新尝试一次 Hole，失败后继续 TURN。正在进行的 Hole 握手继续完成；任一端已报告连接成功时保留当前通道。这次额外的 Hole 重试每次启动只执行一次，Worker 休眠、迟到或重复失败消息不会增加次数。

**切换流程：**

1. Worker 下发 upgrade_probe 候选，保留旧活动路径。
2. 双方完成 QUIC / mux 认证，上报 transport_upgrade_prepared。
3. Worker 收齐预期路径后持久化 upgrade_commit，通知切换。
4. 已切换端保留旧连接，直到双方上报新路径 transport_established。
5. Worker 撤销旧授权，通知关闭旧连接；提交重放可补齐丢失确认。

失败用 upgrade_failed / upgrade_idle 清理候选，真实活动路径失效用 upgrade_path_lost 恢复普通建连。
TCP 使用会话恢复，切换可能短暂停顿，UDP / 语音可能丢包；界面以活动路径和 pending_phase 分别展示。

并发 TURN 可能实际选中直连。双方确认后保留该 QUIC / mux，取消尚未提交的另一候选；一端已报告直连时，不提交 Peer Relay 降级。

TURN 刷新保留健康旧连接。设备预约只覆盖新 socket 和新端点首次发包，不覆盖远端握手；
业务和保活不等待预约，首次写入等待遵守可更新的写入截止时间。

## Hole 设备中继

### 配置与路径计划

根 CLI 通过 Options.AllowRelayServe 开放服务，监听与公布地址复用固定入口。
relay.device 指定同房间节点，relay.order 接受不重复的 hole / udp / tcp / tls。

| 顺序设置 | 行为 |
| --- | --- |
| 显式空数组 | 默认 Hole → UDP → TCP → TLS |
| 省略 | 沿用 turn.order，指定设备时前置 Hole |
| 本端未指定节点 | 可使用对端提出的 Hole 路径 |
| TURN 关闭 | Hole 仍可使用 |

两端按 all-pairs-v1 配对，Hole 只生成一次共享尝试，同一节点去重。
固定入口关系仍只用固定路径；普通连接先直连，协商并发启动时可同时建立首选 Hole。

### 三方授权与 UDP 封装

Worker 下发双方身份、runtime、网络代次、中继入口、传输代次及同一路由。PAKE 房间的 `hole.auth_mode` 为 `pake-cpace-v1`，Worker 不提供密钥。每个端点与中继使用各自的 PAKE 会话派生独立 MAC 密钥，绑定房间、传输与路由、双方端点的 runtime / 网络代次、端点和中继身份、侧编号及认证 session。端点只持有自己的密钥；中继验证发送侧报文后，以接收侧密钥重新签署外层，保留发送侧编号、序号及 QUIC 密文。旧共享口令房间仍由 Worker 下发两方向密钥。

| 项目 | 格式 / 行为 |
| --- | --- |
| 地址确认 | register → challenge → confirm → ack |
| UDP 封装 | 46 字节，含版本、类型、方向、route、序号和 16 字节 HMAC-SHA256 |
| 防重放 | 64 包滑动窗口 |
| 业务 | 端到端 QUIC；保守 MTU，关闭路径 MTU 探测 |
| 地址变化 | 重新确认，普通业务包不能修改目的地址 |

新客户端在 register 负载中发送单字节 `0x01` 请求地址反馈。支持该请求的中继在通过 challenge / confirm 后，将其实际收到的来源 `IP:port` 写入 ACK 负载并一并认证；后续注册保活会更新该值。旧客户端不带请求，ACK 仍为空负载；新客户端也接受旧中继的空 ACK。反馈仅用于快照展示，不参与转发选路。

中继重启、入口或服务配置变化会撤销路由并推进代次，单纯 WSS 替换保留健康路由。
1.1.0+ 使用本地管理与零中央租期；旧组合按期限续租。撤销后的同代次不能换路由、密钥或身份复活。

| 保活 / 回收 | 时间 |
| --- | --- |
| 端点注册保活 | 每 10 秒 |
| 缺少认证响应 | 超过 10 秒后每秒重试 |
| 路径失效 | 15 秒无认证响应或有效业务来包 |
| 中继回收 | 任一端 2 分钟无认证流量 |
| QUIC 空闲保活 | 5 秒 |

### 转发、限额与统计

一个接收者分流固定 QUIC 和 Hole，按设备对轮转有界队列，共用令牌桶，每批立即发送。

| 项目 | 限额 / 实现 |
| --- | --- |
| 每对队列 | 16 包 |
| max_pairs | 默认 64，范围 1–128 |
| 总带宽 | 双向十进制 Mbps，0 不限 |
| Linux | recvmmsg / sendmmsg，保留固定 QUIC 的 pktinfo、ECN、GSO |
| 其他平台 | 普通数据报后端，均无需 CGo |

快照包含节点、入口、实际接入地址、转发字节、队列 / 限速丢包和后端名称。
中继转发端到端加密数据，不连接业务服务；RTT 与丢包按内部 QUIC 统计。

## ICE 与 TURN

### TURN 顺序与配对

turn.order 只接受不重复的 udp / tcp / tls，留空为 UDP → TCP → TLS。
Cloudflare TURN 在同类型内先标准端口，再备用端口：

```text
UDP 3478 → TCP 3478 → TCP 80 → TLS 5349 → TLS 443
```

双方与 Worker 支持 relay_pairing: all-pairs-v1 时，按偏好深度覆盖两端有效阶段组合，TURN 最多 25 组。
每层先同序位，再交叉配对，方向按设备名固定；失败推进，遍历后退避重试。
tcp_80 / tls_443 只用于线上的阶段协调，配置仍用三种类型。

### 仅中继策略

ice.relay_only 在任一端开启时，Worker 以 relay-only-v1 返回 relay_required。
首次连接、失败回环、切网和重连都跳过直连与 Peer Relay，由 Hole / TURN 满足策略。

开启后立即撤销不合规直连。仅中继端只发布 relay 候选，普通端可与之形成单跳中继。
无可用中继时等待或报错，Worker 不支持策略时报 worker_upgrade_required。

### 手动 TURN URL

| URL | 支持的接入 |
| --- | --- |
| `turn:HOST:PORT` | UDP / TCP，按白名单选择 |
| `turn:HOST:PORT?transport=udp` | 仅 UDP |
| `turn:HOST:PORT?transport=tcp` | 仅 TCP |
| `turns:HOST:PORT` | 仅 TLS |

端口必须显式给出，URL 与白名单无交集时报配置错误。旧 tcp_80 / tls_443 别名迁移为 TCP / TLS。
TCP / TLS 表示客户端接入 TURN 的方式，内部仍传输 QUIC。

### 缺少服务器与旧端兼容

| 情况 | 行为 |
| --- | --- |
| 普通端本轮无 TURN 服务 | 收集 host / srflx，等待对端 relay |
| 双方收集完成但均无 relay | 提前跳过本轮 |
| 仅中继端无本轮服务 | 跳过本轮 |
| turn.mode: off | 不申请本机 TURN，仍可使用对端 relay 或 Hole |
| 双方 TURN 关闭且无 Hole | 只保留直连重试 |
| 未共同支持完整配对 | 按原同序位 / 命名阶段兼容，显示回退状态 |

中继轮使用候选收集与连通检查预算，默认合计 16 秒。
仅配置可用类型可减少无效尝试。

### 候选检查与提名

end_of_candidates 只表示收集结束，候选 Failed 不代表迟到响应不可达。
检查以阶段预算为准，常规间隔 200 ms；候选持续为空或已确定不满足中继要求时可提前结束。

中继阶段收集 host、srflx、relay。提名选择已连通且满足类型等待时间的最高优先级候选对。
含 relay 的候选对最早在 3.5 秒后提名，为单跳中继连通留出时间。

candidate_pairs 保存类型、状态、中继跳数和 RTT；提名后只保活选中候选对。

### 凭据与手动重选

TURN 凭据进入中继阶段才申请，在途请求合并，失败退避。
健康直连不因 TURN 缓存刷新重建，实际使用本机 relay 的路径才刷新。

RenominateTransports 发送 transport_restart(reason=manual_renomination)，保留旧活动路径并取消旧候选：

1. 普通关系从直连 ice 阶段重新尝试，再按证据进入打洞和中继。
2. 仅中继从首个有效中继轮开始，固定入口只重试固定路径。
3. 新路径认证后替换；已有直连不因探测失败降级。
4. 在途请求或信令离线时不重复发送，手动探测不重建平台网络绑定。

Worker 用 manual_probe 延续本次探测。失败上报绑定触发时的传输 ID / generation，旧尝试不能推动新代次。
预测成功后不保留普通 ICE agent，也不周期性重新提名。

### 接入协议展示

local_relay_protocol 来自选中候选的真实 RelayProtocol，remote_relay_protocol 来自认证 mux hello。
relay_side: remote 表示使用对端 relay，不表示本机申请了 TURN。
缺失时显示“接入协议未上报”，不从阶段或端口推断。

## 房间语音

### 语音能力与房间状态

双方声明 voice 且在房间的 8 个音频名额内时，Worker 可建立无映射的语音传输。
room_state、transport_ready 和媒体统计分别表示成员、路径与音频活动。

| 配置 / 声明 | 授权规则 |
| --- | --- |
| voice.enabled / voice | 开启语音，默认关闭 |
| voice.group / voice_group | 可选的 64 个小写十六进制字符；只授权同组 |
| voice.server / voice_server | 指定世界服务器，要求非空组；只授权客户端与该服务器 |
| voice.forward_only / voice_forward_only | 服务器仅转发，不分配本机编解码器，也不占音频名额 |

普通空组使用两两连接，指定服务器后使用世界转发拓扑。组和服务器变化更新 voice_revision。
带组语音要求在线配置能力，旧 Worker / 对端不能回退为普通房间语音。
组标识不进入服务目录或面板；Minecraft 在游戏登录后下发组与服务器，退出世界撤销语音。

### 媒体与反馈

| 格式 | 内容 |
| --- | --- |
| 普通语音 v2 | QUIC DATAGRAM：magic、版本、kind、32 位序号、64 位采样时间戳、codec、长度与 Opus |
| 世界转发 v3 | 保留 HVC2 magic 和 v2 前 21 字节，负载前增加 8 字节大端来源标识 |
| 大小 | 单数据报最多 1200 字节 |
| 输入 PCM | 48 kHz、单声道、PCM16，每帧 20 ms / 960 采样，桥接最多 4 帧 |

客户端上行来源为 0，服务器为认证连接分配非零来源，转发给其他参与者。
服务器不重编码，房主本机音频每帧只编码一次；各接收端独立解码、缓冲和混音。
接收端最多保留 16 路来源，停流 2 秒回收，连接替换重新分配来源。

媒体不重传，反馈按来源返回发送端；转发队列有界，拥塞丢旧包。
发送码率按各接收者最近有效区间的最差情况调整，反馈计数重置时重建基线。

### 播放与统计

采样时间戳安排播放，包序号统计丢包；静音与采集间隔只影响采样时间。
各设备时钟独立，接收端统一以 20 ms 节拍取帧并混音。

| 项目 | 规则 |
| --- | --- |
| 播放缓冲 | 初始 3 帧，耗尽后逐步增加，最多 7 帧 |
| 缓冲耗尽 | 补偿一帧后重新缓冲；短音频在有界等待后播放 |
| 时钟漂移 | 按缓冲水位在 ±0.5% 内调整消费速率 |
| 乱序窗口 | 最多 8 个序号 / 160 ms，补齐不计丢包 |
| 迟到包 | 计 late_frames，独立于网络丢包 |

反馈 HighestSequence 不跨越仍在等待的空洞，累计丢包不回退；未收到媒体时不发送接收反馈。
传输 active 不等于媒体活跃，快照字段见 [mobile API](../mobile/README.md#语音)。

## 共享 QUIC 与通道

稳定态每对设备共用一条 QUIC，双向承载多项服务、语音和房间控制。
切换时允许活动与候选两条路径，应用会话独立保留。

| 消息 / 格式 | 用途 |
| --- | --- |
| HMX/1 hello | 校验 transport ID、generation、双方 runtime 和版本 |
| OPEN_MAPPING / MAPPING_ACK | 注册奇偶分配的 channel ID |
| 应用流 | HMX/1 类型与通道前缀，再进入 v2 会话握手 |
| UDP DATAGRAM | 外层 channel_id:u32，内层 HUD/2 |

每对端共用一个 UDP 接收 / 重组分发器。UDP 完成会话握手并安装通道后才报告 active；
关闭一条映射不关闭其他通道。

### 在线配置与兼容

Worker 声明 joined.live_config 后，客户端在原 WSS 提交完整 member_update：

| 字段 / 确认 | 约束 |
| --- | --- |
| request_id | 随机 128 位十六进制标识 |
| member_revision | 递增十进制字符串，从 1 开始，每次 WSS 加入重置 |
| member_updated | 回显匹配请求与修订，持久化后再广播 |
| 在途更新 | 最多一项，连续编辑合并；旧修订拒绝、同请求幂等 |
| 身份 | 禁止更换设备名、认证模式、runtime、证书或回退网络代次 |

确认超时则重新加入并提交最新配置。旧 Worker 不支持时同样重新加入。
本地删除、目标变更及时撤销对应会话；成员声明更新须等待 Worker 确认。

双方 join / hello 均声明 live_config 后，映射消息携带 mapping_token：
对 peerMappingRecord 按以下 Go JSON 字段顺序编码后取 SHA-256 小写摘要：

```text
map_key, mapping_id, provider_id, consumer_id, service, expose
```

迟到 ACK 不能恢复已关闭通道，其他映射继续传输。对端尚未收到授权时可拒绝，后续同步重试。

语音控制使用 VOICE_STATE 和 voice_revision，只有本地配置、Worker 授权、对端修订一致才启用。
语音包外加 HVE/1 四字节标识及大端 voice_revision:u64；旧修订或未授权包丢弃。
旧端使用原格式，语音授权变化时重建该设备关系。

| 配置变化 | 核心处理 |
| --- | --- |
| 映射 | 原 QUIC 控制流增删通道 |
| session_timeout | 本地更新回收策略 |
| STUN、探测预算、ice.punch | 后续尝试读取 |
| relay.device | 不推进网络代次；Worker 保留双方已确认的直连及传输代次，更新后备中继计划；未完成建连或使用中继的关系重新选路 |
| 网卡限制、固定入口、中继策略 | 按需更新传输代次 |
| 仅中继 | 立即撤销不合规直连 |
| 身份 | 重建运行范围 |

委托信令时，本地策略更新可直接完成；声明变化需恢复 WSS 并等待确认。
最后一个映射和语音关系撤销后关闭设备连接；仅在仍承载其他设备的 Peer Relay 流量时保留。
连接关闭后，失去委托入口的设备恢复自己的 WSS。

## 可恢复应用会话

session_id 为随机 128 位标识。提供端按映射、客户端证书和 session ID 查找会话，恢复时继续验证身份。
本地监听与应用 socket 独立于短期传输。

### TCP

恢复握手交换已接收偏移与 FIN 状态。DATA 使用绝对偏移，ACK 只确认已写入目标 TCP socket 的数据；
未确认后缀重放，重复前缀跳过，FIN 支持半关闭。

| 项目 | 上限 / 行为 |
| --- | --- |
| 单方向未确认缓存 | 16 MiB，满时向应用施加背压 |
| 运行共享重放容量 | 128 MiB，按分块容量计，含空闲复用缓存 |
| QUIC 接收窗口 | 单流最多 16 MiB，单连接 32 MiB |
| 脱离传输的会话 | 按 session_timeout 保留，默认 10 分钟 |
| 正常附着的空闲 TCP | 不按恢复期限回收 |
| 过期恢复请求 | 不创建新的上游连接 |

重放容量不代表核心总内存。应用拒绝、超时或会话限额错误结束对应连接。

非 EOF 应用错误通过 stream reset `0x485302` 结束会话；代码 0 的传输取消仍允许恢复。
旧端将未知 reset 当作可恢复中断，及时终止要求双方支持；DATA / ACK / FIN 保持 session protocol 2。

### UDP

消费端按本地源地址分配 session ID，提供端为每个 ID 持有独立 UDP socket。
新传输可接管仍存活的关联，回包按会话分流。

UDP 握手失败返回具体错误码、原始原因及目标地址。双方在握手中确认 `udp_diagnostics: true` 后，
控制流可传递带 session ID、阶段、目标与错误的有界 JSON 通知，沿用 4 字节长度前缀和 4096 字节上限。
未协商时控制流仍只表示连接存活，不向旧端发送通知；session protocol 2 与 UDP 数据报格式保持兼容。
提供端的 socket 创建、服务读写及会话限额错误会记录到双方诊断，同类持续错误每秒最多报告一次；
实际收到服务回包后清除错误。诊断通知使用独立有界队列，不为应用数据报增加重传。

| 项目 | 上限 / 行为 |
| --- | --- |
| 单报文 | 65535 字节 |
| 分片初始帧长 | 1100 字节，按路径 MTU 调整 |
| 直连 MTU | 启用 RFC 8899 探测 |
| 中继 MTU | 保持 1200 字节初始报文，不探测 |
| 重组 | 5 秒，每传输 128 个未完成报文 / 4 MiB |
| 去重记录 | 最多 2048 条 |

完整报文队列另有共享内存限制。缺片、超限和发送失败只丢弃对应报文，不增加可靠重传；
空闲关联按双向活动时间回收。

### 资源与恢复边界

TCP / UDP 各有 256 个会话限额，消费侧执行设备总量限制，提供侧执行全局限制。
共享传输最多 64 个在途握手，完成后释放槽位，长连接不占握手槽位。

停止、进程退出、应用关闭、身份或对应映射变化、恢复期限届满会结束会话。
切网期间业务可能暂停；进程重启后重新建立应用连接。

## 房间控制与按需信令

### 服务发现

普通 provide 只注册配对服务。TCP 服务显式设置 discovery: minecraft 后，才发布到签名 room_state.members[].services。

| 目录字段 | 约束 |
| --- | --- |
| id / protocol / kind | 服务 ID、TCP、minecraft 标识 |
| minecraft.description | 最多 192 UTF-8 字节，无控制字符 |
| minecraft.version | 非空，最多 32 字节，无控制字符 |
| minecraft.online / max | 0–1000000 的整数 |
| 每成员目录 | 按 ID 排序，最多 32 项、2048 UTF-8 字节 |

目录不含本地目标地址、玩家名单或凭据，限额不影响实际注册和转发数量。
世界信息变化通过 member_update 更新，不重建传输；撤下 discovery 不停止原映射。

快照 room.services 包含本机发布的服务和已通过 PAKE 验证的远端服务，room.members 是可达图成员；room.discovery_supported 表示 Worker 支持目录。离线、撤回和运行实例变化更新列表。

浏览世界时，宿主显式请求服务发现，只对具有有效签名 Minecraft 发布声明的房主发起 PAKE。验证完成后世界进入列表，发现过程不建立数据通道；普通快照只读取已有认证结果。

Minecraft 使用显式 kind 标识，不依靠服务 ID 前缀。模组在大厅可见时请求服务发现，离开大厅后停止请求。Worker 面板展示其收到的发布目录，无人连接时也可显示世界信息。

### 连接图与分组

核心与 Worker 至少 1.1.0 时，已有认证 QUIC 的连通分量构成房间组。
每组保留至少一个 Worker WSS 入口，允许多个；不会仅为合并两组而新建控制连接。

房间控制复用 HMX/1 `kind=3, channel_id=0`，不单独延长无业务、无中继用途连接的生命周期。
新边交换完整目录，后续按来源、runtime 和修订号传播变化；多跳边须双向邻接一致。

### 信令、唤醒与恢复

| 状态 / 触发 | 行为 |
| --- | --- |
| joined | 直接连接 Worker |
| delegated | 经可达组员接收 Worker 通知 |
| 新成员或需要协商 | Worker 发 room_wake，相关端点恢复 WSS 并 transport_sync |
| 对端离线 | 旧映射重试不单独恢复 WSS，等待图与目录确认 |
| 最后入口失败 | 先自行恢复，失败一次发 recover，其他成员共同尝试 |
| 多入口恢复成功 | 均可保持在线，不做排他选举 |

核心不主动通过 room_pause 关闭已同步的 WSS。入口崩溃且无替代可达路径时，剩余成员自行恢复。

NAT、建连结果、Peer Relay 回收报告只排队，等待下次 WSS，不单独触发重连。
手动重选、配置变更、身份或协议错误按需恢复信令。

固定入口变更前，经旧控制边发签名 wake，最多等 2 秒 wake_ack。
请求绑定双方 runtime 与 transport ID / generation，至替代连接建立或 10 秒预算结束前保持协商需求。

### 认证、限额与状态镜像

每帧携带随机 ID、房间、来源与目标 runtime、类型、正文和签名。
设备用本次运行的 ECDSA P-256 证书签名，来源指纹须匹配认证目录；去重并过滤旧身份 / 修订，跳数最多 16。Worker 对入房证明、成员声明、发现声明和节点帧采用同一套字段类型、UTF-8 字节长度、ID、Base64 和跳数校验；这些公开成员帧不能带定向目标，转发或保存时只保留协议字段。

Worker 在入房和成员更新时完整解析 DER 格式的 X.509 证书，核对指纹和 P-256 公钥。客户端遇到无效成员证书时隔离该成员，继续接收其余目录更新。持久化成员按存储格式版本迁移，恢复时复用入房字段校验；版本变化时重新验证证书与声明签名，无效记录被清除并要求对应连接重新入房，合法成员保留配置修订和传输代次。

Worker 公钥只通过直接认证 WSS 的 joined.room_public_key 接收，用于识别 Worker 通知来源，不授予设备身份或业务权限。设备身份另由 PAKE 验证。
定向通知用临时 ECDH P-256、HKDF-SHA256、AES-256-GCM 加密，绑定消息 ID；公开目录由 Worker 签名。
拓扑帧早于来源设备认证到达时，只暂存该设备最新的有效签名节点状态，认证完成后再接纳和转发；目录中的身份变化会清理暂存状态。

| 资源 | 上限 |
| --- | --- |
| 房间帧 | 512 KiB，覆盖带声明的定向通知及其加密 / Base64 开销 |
| 设备控制发送队列 | 64 条 / 512 KiB |
| 待认证节点状态 | 最多 32 台，每台暂存一帧，Base64 正文最多 32 KiB |
| Worker 定向通知队列 | 512 条 / 512 KiB，仅存内存 |
| 普通协调消息 | 64 KiB，按原始 JSON 的 UTF-8 字节数计，包含空白 |
| PAKE join / member_update | 128 KiB，签名权限声明最多 32 KiB，发现声明最多 5 KiB |
| 房间图上报 | 256 KiB，按原始 JSON 的 UTF-8 字节数计，包含空白 |
| 每端每代次 ICE 候选 | 64 个，文本累计 16 KiB |
| 每端每代次认证封装缓存 | 512 KiB，载荷与证明同时接纳；NAT 状态只保留最新证明 |
| 在线设备 | 16 台 |
| 普通信令连接 | 每房间最多 32 条，其中待入房最多 16 条；面板另计 |
| 入房期限 | WebSocket 接受后 10 秒，超时关闭 |
| 未入房消息 | 每连接每 10 秒固定窗口最多 8 条，超限关闭 |
| PAKE 转发 | 每个已入房连接每 10 秒最多 64 条，独立于 ICE 消息计数 |
| 登记身份 / 传输记录 | 各 128 项 |
| 离线传输保留 | 24 小时 |

通知发送失败留队重试，身份变化或超限时丢弃；不保证休眠后继续投递。
离线且无传输引用的成员释放登记名额，委托成员保留；到期回收传输及无引用声明，房间认证方式和 Worker 签名密钥继续保留。只有旧版房间保存共享口令。

PAKE 房间的并发启动通知可省略 `parallel_relay` 中重复的映射和对端声明。客户端从父通知恢复这两个字段后验证支路。共享口令房间的两条支路均携带完整映射。WSS 接收上限为 1 MiB，客户端和 Worker 分别执行各类消息及声明的上限。

Worker 按来源签名的 room_graph、实际 WSS 和双向连接维护 room_mirror。
room_revision / state_revision 防止旧镜像覆盖；快照提供 Worker 版本、分组、入口和边。

**面板会话：**

| 接口 | 约束 |
| --- | --- |
| /auth | HTTPS 同源 POST，验证信令密码。每分钟每个来源 IP 最多 10 次，整个 Worker 最多 120 次 |
| /room | HTTPS 同源 POST，已登录会话按名称选择已有房间。每分钟每个来源 IP 最多查找 20 次，整个 Worker 最多 300 次，未找到也计数 |
| /session、/logout | HTTPS 同源 POST，恢复或撤销登录 |
| /live | 同源 WebSocket 升级，使用会话已选择的房间 |

会话用随机 ID 和 Secure / HttpOnly / SameSite=Strict 的 __Host- Cookie。
服务端保存摘要、认证绑定与所选房间。默认最多 12 小时，可选 7 天，不续期。
登录与查房分别按固定分钟窗口计数。超限返回 HTTP 429 和 `Retry-After` 等待秒数。

切换房间清除旧授权，退出撤销会话并关闭连接；关闭通知失败由 alarm 重试。
过期或撤销中的会话不能恢复、新建连接或继续接收状态。部署与操作见 [房间面板](WORKER.md#房间面板)。

### 授权与传输代次

Worker 持久化 transport ID / generation，协调重试与同步。
WSS 替换、分组或时间流逝不推进健康路径代次，网络、身份和实际传输约束变化重新协商。

1.1.0+ 的普通直连、固定入口和中继使用零中央租期，不周期发送 transport_renew。
本地服务删除、身份替换、撤销和路径失效仍使授权失效。中继本地回收资源，第三方 TURN 保留自身期限。
旧组合按已协商授权期限运行，已移除的 IPv6 profile 拒绝。

## Android 网络边界

外部 ICE / STUN / TURN、信令和 DNS 使用同一选定 Network，候选来自 LinkProperties。
回环监听与回环上游不绑定外部网络；Network 失效返回错误，由 supervisor 恢复。

UI 刷新与协议保活独立，调整采样频率不改变会话语义。
接口见 [mobile API](../mobile/README.md#networkbinding)，兼容层见 [anet](../core/compat/anet/README.md)。

## 图形客户端手动 NAT 检测

### 调用与预算

桥接 start_nat_probe / cancel_nat_probe，gomobile StartNATProbe / CancelNATProbe，均无需房间或转发运行。

| 参数 / 资源 | 约束 |
| --- | --- |
| stun_urls | 最多 8 条 |
| nat_stun_urls | 最多 16 条，仅 UDP STUN |
| 分类列表省略 / null / 空数组 | 复用普通 STUN 并补充内置服务 |
| 非空分类列表 | 只使用自定义服务 |
| interface_allowlist | 指定网卡范围 |
| 并发 | 每实例一项，重复开始合并 |
| 排队与执行 | 总计最多 60 秒，采样最多 20 秒 |

检测共用核心 NAT 分配预约，结果不覆盖自动打洞证据或改变策略。

### 快照与展示

nat_diagnostic 事件通知宿主，完整结果读取 snapshot.nat_diagnostic：

| 字段 | 内容 |
| --- | --- |
| state / started_at / finished_at | 状态与起止时间 |
| result / network / servers | 原始分类、网络和服务 |
| mappings | 原 socket 去重映射 |
| targets | 每服务的 URL、解析端点、基础样本、映射与失败原因 |
| title / summary / sections | 共享中文说明与字段分组 |
| tone / badge / highlights | 色调、标签和摘要 |

原始时间为带时区 RFC 3339，展示端按本机时区转换为 yyyy-MM-dd HH:mm:ss。

| 结果 | tone |
| --- | --- |
| 全锥型 / 开放网络 | green |
| 受限锥型 / 端口受限锥型 / 防火墙 | blue |
| 有趋势的对称型 | yellow，区分可能与已验证 |
| 无规律对称型 | red |
| 地址池 / 待验证 / 未知或无效状态 | neutral |

### 状态与失效

状态为 idle、queued、probing、complete、insufficient、failed、cancelled、not_applicable、network_changed、expired。

Stop / Close 等待取消，切网使旧结果失效，完成结果 5 分钟后过期。
桌面和 PenMods 使用系统路由，Android 使用所选 Network。IPv6 只展示网络信息，不判断可达性。

### 目标解析与采样

只选 IPv4 STUN 目标，单项解析最多 4 秒且受总时限约束；失败、重复端点、未采样和中止原因逐项保留。
每有效端点最多 3 个基础样本，新 socket 验证不计入原 socket 样本与映射。

目标数、样本数、不同映射数分别统计。complete 不表示预测模型成立，分类条件见 [预测证据](#分类与预测证据)。
