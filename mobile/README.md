# Android Go 桥接 API

`hole/mobile` 是共享核心的 gomobile 接口，API 版本为 `1`，生成的 Java 包为 `dev.hole.core.mobile`。
网络协议与转发逻辑由 [core](../core/README.md) 实现。

## 接口

```java
Mobile.version();
Engine engine = Mobile.newEngineWithNetworkBinding(sink, binding);
engine.start(requestJSON);
engine.applyConfig(requestJSON);
engine.snapshotJSON();
engine.natPunchProcessJSON(transportId, afterSequence);
engine.networkChanged(eventJSON);
engine.renominateTransports();
engine.startNATProbe(optionsJSON);
engine.cancelNATProbe();
engine.stop();
engine.close();
```

创建实例不联网。`stop` 可重复调用并等待清理，`close` 最终关闭实例。
Android 使用带 `NetworkBinding` 的构造方法；原有构造入口保留兼容。

`snapshotJSON()` 只读取状态。浏览服务目录时先调用 `requestServiceDiscovery()`，已验证的发布者服务会进入后续快照；规则见 [服务发现](../docs/PROTOCOL.md#服务发现)。

| 构造方法 | 平台标识 | 网络接入 |
| --- | --- | --- |
| `NewEngine` | `desktop` | Go 网络 API |
| `NewEngineWithNetworkProvider` / `NewEngineWithNetworkBinding` | `phone` | Android 系统网络 |
| `NewEngineWithPlatform` | 显式指定 | Go 网络 API |
| `NewEngineWithNetworkBindingAndPlatform` | 显式指定 | Android 系统网络绑定 |
| `NewEngineWithCacheKeys` | 显式指定 | Android 系统网络绑定和应用密钥派生 |

手机、Wear 和 FCL 通过 `CacheKeyProvider.Derive(scope)` 返回 32 字节 HMAC-SHA256 结果。主密钥保留在 Android Keystore 内。未提供回调或派生失败时，[成功直连模型缓存](../docs/PROTOCOL.md#成功直连模型缓存) 只在本次引擎生命周期内可认领。

显式平台构造方法返回实例或错误。Minecraft 使用 `Minecraft`，包括 Android 原生核心；Wear 使用带网络绑定的显式平台构造方法，并传入 `wear`。平台在实例生命周期内固定；可用值及快照字段见 [设备平台标识](../docs/PROTOCOL.md#设备平台标识)。

### 运行请求

```json
{
  "api_version": 1,
  "server_url": "wss://HOST/ws",
  "config": {
    "room": "ROOM",
    "password": "SIGNAL_PASSWORD",
    "token": "ROOM_TOKEN",
    "device_name": "android-device",
    "session_timeout": "10m",
    "provide": [{"id": "ssh", "service": "tcp://127.0.0.1:22"}],
    "consume": []
  }
}
```

| 约束 | 说明 |
| --- | --- |
| 请求大小 | 最多 128 KiB；拒绝未知字段和多个 JSON 对象 |
| `server_url` | 运行请求只放在外层；CLI 配置文件使用 `server.url` 和 `server.password` |
| 配置 | 完整核心配置；应用的 `enabled` / `entry_id` 等字段不传入 |
| `config_revision` | 兼容接收但忽略，无需发送 |
| 代次、序号、64 位计数 | 使用十进制字符串 |

请求被接受与连接就绪是独立状态，宿主通过事件和快照判断实际结果。

### 手动 NAT 检测

`startNATProbe` 接受最多 16 KiB 的 JSON 对象，可选字段为 `stun_urls`、`nat_stun_urls` 和 `interface_allowlist`。
无需房间配置，结果来自 `snapshot.nat_diagnostic`。

`nat_diagnostic` 事件在转发停止时也可通知宿主。`stop` 取消检测，之后可重新开始；切网使旧结果失效。
服务默认值、排队预算和状态定义见 [手动检测协议](../docs/PROTOCOL.md#图形客户端手动-nat-检测)。

### 打洞过程

`natPunchProcessJSON(transportId, afterSequence)` 增量读取设备对的连接记录：

1. 首次将 `afterSequence` 设为 `"0"`。
2. 页面可见时轮询，用返回的 `sequence` 合并新事件。
3. 发现起始时间或序号重置时，从 `"0"` 重新读取。

结果包括连接尝试、模型、端口计划、socket 和 NAT 采样。回放使用事件中的 `round_snapshot`。
序号、代次、毫秒时间和记录丢弃计数使用字符串，其他报文计数使用 JSON 数值。读取不会启动连接。

### 语音

`voice.enabled` 默认关闭。PCM 不经过 JSON：`PushVoicePCM` / `PullVoicePCM` 每次最多传递 4 帧，`SetVoiceMuted` 只控制本机发送。
Android corebridge 以单个 20 ms 帧接入 `AudioRecord` / `AudioTrack`。

| 快照字段 | 含义 |
| --- | --- |
| `local` / `transport_state: local` | 本机成员 |
| `capture_state` / `captured_frames` | 核心收到的本机音频 |
| `mixed_frames` | 核心输出桥写入的帧数，不能据此判断设备已播放 |
| `state` / `media_state` | 传输状态 / 最近 2 秒的媒体活动 |
| `sent_frames` / `received_frames` / `decoded_frames` | 成功发送、收到、解码的帧数 |
| `concealed_frames` / `late_frames` | 补帧 / 错过播放位置的包数 |

64 位计数使用字符串。旧快照缺少媒体字段时保留未知。格式与丢包口径见 [语音协议](../docs/PROTOCOL.md#房间语音)。

### 事件与错误

错误 JSON 保留 `code`、`message`，并提供中文原因、处理建议及提示级别；字段见 [核心错误约定](../core/README.md#日志与事件)。快照和事件不含配置凭据。
`core_version` 表示软件版本，`core_build_id` 表示具体构建。

`EventSink.onEvent` 在 Go 后台线程执行，须及时返回；生命周期命令调度到其他线程。
桥接过滤原始日志，`stop` 返回后不再交付旧回调。

手动重选路径用 `renominateTransports()`；系统网络变化用 `networkChanged()`。

## NetworkBinding

外部 socket、DNS 和端口映射使用同一选定 Network：

| 方法 | 职责 |
| --- | --- |
| `networkJSON()` | 提供 Network handle、可用性、接口、地址和默认 IPv4 网关 |
| `interfacesJSON()` | 提供兼容 API 1 的接口快照 |
| `bindSocket(fd, handle)` | 在 connect / listen 前绑定 socket |
| `lookupIP(host, handle)` | 在同一 Network 上解析 DNS |

fd 只在同步回调期间借用，所有权属于 Go。Network 失效须返回错误；回环监听和回环上游不绑定外部网络，引擎不持有 Activity。

网络变更事件使用单调递增序号，重复或迟到事件忽略：

```json
{"sequence":"1","network_handle":"4294967397"}
```

## 配置交换与构建

`Mobile.decodeCLIConfig` / `Mobile.encodeCLIConfig` 复用核心解析器。CLI 文档将信令配置放在 `server`，房间名和房间口令放在 `room`；运行请求仍使用上面的独立信令地址字段。
NAT、中继和高级打洞字段保留；`relay.serve.enabled: true` 明确返回“仅 CLI 支持”。

完整应用备份由 Kotlin 管理，包含停用条目和界面设置，不复制 Android Keystore 密文。

`android/corebridge/gobuild` 独立锁定绑定依赖，通过 `replace hole` 引用共享源码。
AAR 包含 ARM32 / ARM64，使用 API 26、Go strip 和 16 KiB ELF 对齐。
构建入口为 `./build.sh android` / `./build.sh wear`，工具链与检查入口见 [构建指南](../docs/BUILDING.md)。
