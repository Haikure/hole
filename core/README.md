# 共享 Go 核心

`hole/core` 实现信令、直连、中继、TCP / UDP 映射和语音，供 CLI、Android、桌面与插件共用。

| 宿主负责 | 核心负责 |
| --- | --- |
| 配置文件、界面和进程生命周期 | 配置校验、身份、资源限额 |
| 平台网络、DNS 与 socket 绑定 | 建连、重连和应用会话恢复 |
| 音频设备采集和播放 | Opus、混音、媒体传输和统计 |

核心不读取配置文件、不处理命令行或进程信号，也不会退出宿主进程。

## 宿主接入

```go
func run(ctx context.Context, data []byte) error {
    cfg, err := core.ParseConfig(data)
    if err != nil {
        return err
    }
    serverURL := cfg.ServerURL // 从 server.url 读取
    cfg.ServerURL = "" // 服务器地址只放在运行请求外层

    engine := core.NewEngine(core.Options{})
    defer engine.Close()
    if err := engine.Start(core.Request{
        ServerURL: serverURL,
        Config:    cfg,
    }); err != nil {
        return err
    }
    return engine.Wait(ctx)
}
```

示例使用 `context` 和 `hole/core`。界面宿主通过 `Events()` 接收通知，通过 `Snapshot()` 读取完整状态。

| API | 行为 |
| --- | --- |
| `ParseConfig` / `ParseRuntimeConfig` / `Config.Validate` / `Request.Validate` | 严格解析嵌套 CLI 配置或版本化运行配置，不联网 |
| `NewEngine` | 创建独立实例，不联网 |
| `Start` | 接受请求后异步连接 |
| `ApplyConfig` | 停止态暂存；运行态按配置差异应用 |
| `NetworkChanged` | 重建网络路径，保留符合恢复条件的会话 |
| `RenominateTransports` | 重选设备关系的路径，保留可用旧连接 |
| `StartNATProbe` / `CancelNATProbe` | 开始或取消无需房间的 NAT 检测 |
| `NATPunchProcess` | 按设备传输 ID 和事件序号读取过程记录 |
| `Snapshot` | 只读取状态，不启动设备认证或连接 |
| `RequestServiceDiscovery` | 浏览服务目录时显式请求验证发布者；结果进入后续快照 |
| `Stop` | 等待网络资源清理，实例可再次启动 |
| `Close` | 最终关闭实例与事件通道 |

### 配置与状态

相同配置重复应用不会重连。映射变更只处理对应通道；身份变化会结束旧运行范围。
具体影响见 [配置热重载](../README.md#配置热重载)，协议规则见 [在线配置](../docs/PROTOCOL.md#在线配置与兼容)。

| 通知 | 含义 |
| --- | --- |
| `config:applying` | 已接受期望配置 |
| `config:applied` | 本地配置与服务声明已同步 |
| `engine:running` | 引擎已进入运行态 |

配置应用完成不表示设备或映射已连通。快照复制内部对象且不含配置凭据；事件队列有界，宿主应以快照核对最新状态。

### 本地监听

`kind=listener` 事件和 `MappingSnapshot.listener` 独立表示本地端口状态：

| 状态 | 含义 |
| --- | --- |
| `ready` | 已绑定或从接收错误恢复 |
| `error` | 创建或接收失败，附带原因 |
| `closed` | 监听已关闭 |

事件包含本地地址和 TCP / UDP 协议；快照保存实际绑定地址，包括系统分配的端口。
设备路径中断时保留监听。监听成功、映射就绪、目标服务接受连接是三个独立状态。

## 日志与事件

快照、事件和命令返回的错误 JSON 使用同一组字段：

| 字段 | 用途 |
| --- | --- |
| `code` | 稳定的错误分类，用于诊断与兼容处理 |
| `message` | 脱敏后的原始原因，保留地址、HTTP 状态等排障信息 |
| `title`、`hint` | 中文原因与处理建议，由共享核心生成 |
| `severity` | 提示级别：`error`、`warning` 或 `info` |
| `action` | 建议入口：`settings`、`network`、`services`、`diagnostics` 或 `logs` |

提示级别不决定是否重试，重试与连接状态以快照为准。旧宿主可忽略新增字段；未知错误仍保留代码和原始原因。

DNS、连接超时、拒绝连接、网络不可达与证书错误分别分类，信令 HTTP 失败保留状态码，不展示响应正文。

尚未建立设备通道的认证失败和超时也会进入快照；认证完成或待处理连接撤销、过期后清除。

底层 ICE / TURN 诊断使用 `kind=log`，附带设备、阶段和传输代次：

| 字段 / 限额 | 说明 |
| --- | --- |
| `state=warning/error`、`message` | 底层日志 |
| `state=failed`、`error` | 最终失败原因 |
| 每次尝试 64 条 | 超出后给出省略提示；最终失败原因另行保留 |

核心处理配置、TURN 和 ICE 中的已知凭据后发布诊断；不启用报文级 info/debug/trace 日志。
CLI 错误行保留代码和原始原因，并附带处理建议；额外底层日志只在 `-debug` 下展示。输出选项见 [CLI 日志](../README.md#cli-日志)。

## 网络与诊断

| 主题 | 接入约定 | 详细说明 |
| --- | --- | --- |
| 路径选择 | 所有宿主复用同一套策略 | [传输协议](../docs/PROTOCOL.md#传输选择) |
| 手动 NAT 检测 | 结果在 `Snapshot.NATDiagnostic`，不覆盖自动打洞证据 | [检测状态与预算](../docs/PROTOCOL.md#图形客户端手动-nat-检测) |
| 打洞记录 | `NATPunchProcess(transportID, afterSequence)` 增量读取，序号单调递增 | [记录与预算](../docs/PROTOCOL.md#打洞预算) |
| 本机 / 对端 NAT | `Network.NAT`、`PeerTransports.local_nat/peer_nat` | [NAT 状态](../docs/PROTOCOL.md#nat-状态上报) |
| 房间信令 | `joined` 为直接连接，`delegated` 为经组内设备接收通知 | [房间控制](../docs/PROTOCOL.md#房间控制与按需信令) |
| 固定入口与中继 | 状态来自 `PeerTransports`；服务端统计在 `Snapshot.Relay` | [固定入口](../docs/PROTOCOL.md#固定入口直连) · [中继](../docs/PROTOCOL.md#hole-设备中继) |

Hole 中继服务仅由根 CLI 通过 `Options.AllowRelayServe` 开放。

## 语音接入

音频输入为 48 kHz、单声道、PCM16，每帧 20 ms / 960 个采样。
`PCMSource` / `PCMSink` 连接宿主音频设备；gomobile 使用 `PushVoicePCM` / `PullVoicePCM` 批量传递，最多 4 帧。

| 配置 | 行为 |
| --- | --- |
| `voice.enabled` | 默认关闭；开启普通房间语音 |
| `voice.group` / `voice.server` | 世界分组与指定服务器转发，供 Minecraft 模组使用 |
| `voice.forward_only` | 服务器只转发，不打开本机编解码 |

语音状态与媒体统计来自 `Snapshot.voice`；传输就绪不表示已采集或播放音频。
格式、缓冲与反馈见 [语音协议](../docs/PROTOCOL.md#房间语音)。

## 平台与恢复

默认 `Platform` 使用 Go 网络 API。Android 注入系统 Network、DNS 和 socket 绑定；`Options.RetryNetwork=true` 可等待初始网络恢复。

宿主应用类型由 `Options.DevicePlatform` 设置，默认 `DevicePlatformCLI`。本机和对端类型进入快照，供设备图标使用；字段与取值见 [设备平台标识](../docs/PROTOCOL.md#设备平台标识)。

网络重建保留未改变的监听器、应用 socket、重放窗口和进程证书。
删除映射、修改目标或身份、停止及进程退出会结束对应会话。资源上限见 [会话恢复](../docs/PROTOCOL.md#可恢复应用会话)。

## 构建与依赖

CLI 使用 `./build.sh cli`；工具链与检查入口见 [构建指南](../docs/BUILDING.md)。

根 `go.mod` 与 `android/corebridge/gobuild/go.mod` 分别锁定 CLI 和绑定依赖，共用本包源码及 [anet 兼容模块](compat/anet/README.md)。
`CoreVersion` 来自根 `versions.json`；`CoreBuildID` 由提交与核心源码 / 依赖摘要生成，用于识别具体构建。
