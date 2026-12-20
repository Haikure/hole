# Worker 部署

Worker 提供房间发现、建连协调、状态面板和短期 TURN 凭据。业务数据由客户端通过直连或中继传输。

## 准备

- 已登录 Cloudflare 账户的 Wrangler CLI。
- 支持项目所需 Durable Objects 的账户配置。
- 使用 Cloudflare TURN 时，准备 TURN Key ID 和对应 API Token。

从 [wrangler.example.toml](../worker/wrangler.example.toml) 复制 `worker/wrangler.toml`，设置名称和路由。
使用 `workers.dev` 时可移除自定义域名路由，保留绑定和迁移历史：

| 绑定 | 类 | 迁移 |
| --- | --- | --- |
| `ROOMS` | `Room` | `v1` |
| `TURN_BROKER` | `TurnBroker` | `v2-ice` |

部署时需完整 `worker/` 源码和根目录 `versions.json`。
证书解析使用 `node:crypto`，需启用 [Node.js 兼容模式](https://developers.cloudflare.com/workers/runtime-apis/nodejs/crypto/)。模板已显式配置；`compatibility_date` 为 `2026-08-04` 或更新日期时，运行时默认启用。

## 配置与发布

```bash
cd worker
wrangler secret put PASSWORD

# 使用 Cloudflare TURN 时配置
wrangler secret put TURN_KEY_ID
wrangler secret put TURN_KEY_API_TOKEN

wrangler deploy
```

| 设置 | 作用 |
| --- | --- |
| 客户端 `server.url` | `wss://HOST/ws` |
| Worker secret `PASSWORD` | 对应客户端 `server.password` |
| 客户端 `room.password` | 客户端之间的 PAKE 密码，不上传 Worker |
| Worker 变量 `PANEL_PATH` | 面板入口，默认 `/panel`；`off` 关闭 |
| Worker 变量 `NAT_CACHE_TTL_SECONDS` | 成功直连模型有效秒数，默认 1800，最大 21600（6 小时）。设为 0 或填入无效值时关闭 |
| `TURN_KEY_ID` / `TURN_KEY_API_TOKEN` | 仅保存在 Worker，客户端获取短期凭据 |

客户端构建不会部署 Worker。

[成功直连模型缓存](PROTOCOL.md#成功直连模型缓存) 使用现有 SQLite Room 的同步存储和清理闹钟，无需增加绑定。Worker 和双方核心均需达到 `1.1.2`。有效期从采样时刻计算，缩短设置会限制已有条目，调长设置不会为已有条目续期。普通 ICE 成功时不读取模型。

[成功配对缓存](PROTOCOL.md#成功配对缓存) 也使用现有 Room 存储。配对索引、结束时间等元数据与双方各自加密的端点副本分开保存，每设备最多 32 对，每房间最多 128 对。有效期固定为 `end_at` 后 180 秒，独立于 `NAT_CACHE_TTL_SECONDS`；设为 0 仍可使用配对缓存。分组最后一条 WSS 关闭时补记结束时间，过期清理合并到现有 Room alarm。

## 房间面板

访问 `https://HOST/panel`，先输入信令密码，验证通过后输入房间名。知道信令密码和房间名的人均可查看该房间的连接图，包括旧版房间。房间须先由客户端创建。面板只读，不占设备名额。

面板显示成员、信令入口和连接图，支持拖动、缩放、筛选和点按详情。设备图标根据客户端上报的 [平台标识](PROTOCOL.md#设备平台标识) 显示。
活动路径与候选路径分别展示；显式发布的 Minecraft 世界带 `MC` 标识。

| 操作 / 状态 | 行为 |
| --- | --- |
| 刷新或重新打开 | 有效会话自动恢复上次选择的房间 |
| 默认登录 | 浏览器会话 Cookie，服务器期限最多 12 小时 |
| 保持登录 | 固定 7 天，访问不续期 |
| 切换房间 | 保留登录状态，输入另一个房间名 |
| 退出 | 撤销会话并关闭该会话的面板连接；失败时可重试 |
| 断线 | 保留并淡化最后拓扑，重连后更新 |

面板展示 Worker 最近收到的状态，不能代表实时延迟或流量。
公共设备用完须退出，浏览器恢复会话可能保留 Cookie。

### 自定义入口

在 Wrangler 配置的 `[vars]` 中设置：

```toml
PANEL_PATH = "/your/path"
```

路径可由字母、数字、下划线、连字符及斜杠组成，不能是 `/ws`；无效值关闭面板。
面板要求 HTTPS 同源访问，浏览器只保留随机会话 Cookie，密码不写入 URL 或浏览器存储。

更换域名、面板路径或信令密码后，旧会话不能恢复。
每房间最多 32 个面板连接，全局最多 1024 个浏览器会话。`$hole-panel-sessions` 是保留名称，不能用作房间号。
认证和会话接口见 [面板协议](PROTOCOL.md#认证限额与状态镜像)。

## 升级与兼容

PAKE 客户端需要同步更新 Worker 和其他客户端，不自动回退到上传房间密码。Worker 可以继续服务旧版房间，但同一房间不混用两种认证方式。
迁移时使用新的房间名和新密码：旧版房间密码已交给 Worker，不能作为防范该 Worker 的秘密继续使用。认证流程与限制见 [协议说明](PROTOCOL.md#信令与认证)。

1. 先部署完整 Worker 源码，沿用已有绑定和迁移历史。
2. 再升级参与连接的客户端核心。
3. 从旧配置中删除已移除的字段：

| 旧入口 | 当前用法 |
| --- | --- |
| `transport.preferred` / CLI `-transport` | 普通连接统一使用 ICE |
| `transport.allow_legacy` | IPv6 参加普通 ICE |
| `candidate_addresses` | 固定公网入口使用 `transport.fixed_endpoint` |

共享核心 1.1.0 起统一使用 ALPN `hole`，参与连接的核心需同步升级。
其他功能按 Worker 和客户端能力协商，详见 [协议说明](PROTOCOL.md)。
固定入口需开放对应 UDP 端口；Hole 中继由同房间 CLI 运行，见 [配置示例](../README.md#固定入口与设备中继)。

## TURN broker

全局 Durable Object 缓存短期凭据并合并在途请求。缓存命中不计入签发并发名额。

| 项目 | 限额 |
| --- | --- |
| TTL | 默认 6 小时，范围 600–21600 秒 |
| 刷新时间 | 约在期限的 80% |
| 全局签发 | 最多 8 并发、60 次 / 分钟 |
| 每房间 | 30 次 / 分钟 |
| 每设备 | 3 次 / 5 分钟 |

刷新遇到网络故障、上游 429 / 5xx 或签发限流时，若旧凭据剩余有效期超过 60 秒，则暂时复用。
复用保留原到期时间，下次刷新最多延后 60 秒，且不晚于到期前 60 秒；此期间重复请求不会再次签发。
上游认证失败或检测到签发期间密钥、API Token、策略变化时不回退。

未配置 TURN 时仍可尝试直连、Peer Relay 和已配置的 Hole 中继。
开发检查入口见 [构建指南](BUILDING.md#回归测试)。
