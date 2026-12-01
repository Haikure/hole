# Rust 桌面客户端与 stdio 桥接

当前桌面入口为 [MyGo 原生 GUI](mygo/README.md)。本文描述的 Rust 前端作为旧版保留；Rust / PenMods 继续使用下方 Go stdio 宿主。

```mermaid
flowchart LR
    gui["Rust / PenMods 界面"] <-->|"stdin / stdout"| bridge["Go stdio 宿主"]
    bridge <--> engine["core.Engine"]
```

一个宿主持有一个 Engine。IPC 传递配置、控制、状态和可选音频，映射业务数据直接由核心转发。
宿主不读取配置文件或自动联网，也不监听控制端口。

## 构建与启动

```bash
./build.sh desktop-rust
./build.sh desktop-rust --os linux --arch arm64
./build.sh core --os windows --arch amd64
```

| 目标 | 产物 |
| --- | --- |
| desktop-rust | `dist/desktop-rust/<goos>-<goarch>/hole-desktop[.exe]`，内嵌同平台核心 |
| core | `dist/core/hole-core-<goos>-<goarch>[.exe]`，独立 stdio 宿主 |

GUI 需 Rust / Cargo，交叉构建需对应 target、linker / sysroot；缓存统一位于根 `.cache/`。
工具版本与平台依赖见 [构建指南](../docs/BUILDING.md)。

宿主默认上报 `desktop`，嵌入应用可通过 `--platform` 指定 [平台标识](../docs/PROTOCOL.md#设备平台标识)；Minecraft 使用 `--platform Minecraft`。版本通过 hello 查询。仅查询状态的示例：

```bash
printf '%s\n' \
  '{"jsonrpc":"2.0","id":"1","method":"hello"}' \
  '{"jsonrpc":"2.0","id":"2","method":"snapshot"}' \
  '{"jsonrpc":"2.0","id":"3","method":"shutdown"}' \
  | ./dist/core/hole-core-linux-amd64
```

GUI 通过绝对路径启动宿主，配置经 stdin 传入。stdout / stderr 分别持续读取。

### 内嵌核心的加载与回收

构建先校验核心架构、大小与 SHA-256，再压缩嵌入 GUI：

| 平台 | 加载与清理 |
| --- | --- |
| Linux | 解压到可执行 memfd，校验并封印，通过 /proc/self/fd 启动；需要系统允许该方式 |
| Windows | 解压到私有 runtime 目录，校验并持有占用锁；退出后删除，下次启动回收符合命名和文件规则的无锁残留 |

Linux 禁止可执行 memfd 时显示错误。Windows 清理不跟随链接或递归删除其他内容。
GUI 退出等待核心清理；强制结束后核心沿 stdin EOF 退出。

开发时用绝对路径 HOLE_CORE 覆盖宿主；直接启用 embedded-core feature 时用 HOLE_EMBED_CORE 提供核心文件。

## 桌面界面与操作

侧栏提供首页、服务、连接、语音和设置，窄窗口收起为图标导航。
服务支持搜索、启用、编辑、排序、删除和撤销；外观支持亮暗主题、强调色与减少动画。

| 操作 | 行为 |
| --- | --- |
| Ctrl+1～5 | 切换页面 |
| Tab / Shift+Tab | 遍历控件 |
| Enter / Space | 激活焦点操作 |
| Esc | 关闭详情或弹窗、确认放弃编辑，或返回首页 |
| 关闭窗口 | 确认后停止核心并退出 |

“打开应用时恢复连接”需手动启用，手动停止清除恢复意图。无系统托盘或登录自启。

### NAT 检测与连接记录

连接页显示路径、地址、NAT、中继和流量，并提供重选路径。
NAT 检测无需房间；打洞过程支持切换尝试、筛选、分页、暂停、回放和复制记录。
暂停只冻结展示。统计含义见 [连接统计](../docs/PROTOCOL.md#连接统计)。

### 房间语音

同房间设备开启语音并启动连接后自动通话，无需映射。
静音只停止发送，停止连接、关闭语音或退出会释放音频设备。

Rust 用 CPAL 接入系统默认设备，Linux 为 ALSA，Windows 为 WASAPI；必要时转换为 48 kHz 单声道 PCM16。
设备错误可重试，默认设备变化后可重新打开。静音选择在当前进程中保留，不导出到配置。
应用内无回声消除或降噪。

## 协议 v1

桥接使用 JSON-RPC 2.0 单请求子集，以 UTF-8 NDJSON 分帧：

| 约束 | 规则 |
| --- | --- |
| 文本边界 | 一行一个紧凑 JSON，以 LF 结束，接收也支持 CRLF |
| 分块读取 | 累积到 LF 再解析；EOF 前完整 JSON 无 LF 也可处理 |
| 请求 id | 1–64 字节字符串，只用字母、数字、点、下划线、冒号、连字符 |
| 在途请求 | id 唯一；重复发送会再次执行，进程间不保留记录 |
| 无 id / 批处理 | 不执行，返回 -32600、id: null |
| 严格解析 | 拒绝未知字段、重复键、非法 UTF-8、多个值及超过 64 层嵌套 |
| 输出 | stdout 仅协议，stderr 为诊断和帮助 |

成功响应只有 result，失败只有 error。合法请求沿用 id，非法信封为 null。
含凭据的配置转换响应由前端直接处理，不记录原文。

### 能力查询

```json
{"jsonrpc":"2.0","id":"hello-1","method":"hello"}
```

| result 字段 | 含义 |
| --- | --- |
| bridge_version / api_version | 桥接 / 核心 API 版本，均为 1 |
| core_version | 共享核心软件版本 |
| methods | 支持的方法 |
| limits | 大小、队列和写入期限 |

前端应先核对能力再发送配置，宿主无启动横幅，也不强制 hello 为首条请求。

### 完整运行请求

validate、start、apply_config 使用同一完整请求：

```json
{
  "jsonrpc": "2.0",
  "id": "start-1",
  "method": "start",
  "params": {
    "api_version": 1,
    "server_url": "wss://HOST/ws",
    "config": {
      "room": "ROOM",
      "password": "SIGNAL_PASSWORD",
      "token": "ROOM_TOKEN",
      "device_name": "desktop",
      "session_timeout": "10m",
      "provide": [{"id": "ssh", "service": "tcp://127.0.0.1:22"}],
      "consume": []
    }
  }
}
```

实际发送压成一行。server_url 只放在 params，停用条目、窗口状态等宿主字段不传入 config。
config_revision 兼容接收但忽略。序号、代次和核心 64 位计数使用十进制字符串。

### 方法

表中“运行请求”指上节 params；无参方法只接受省略或空对象。

| 方法 | params | 行为 |
| --- | --- | --- |
| hello | 无 | 能力查询，不联网 |
| validate | 运行请求 | 校验，不保存或联网 |
| start | 运行请求 | 异步启动 |
| apply_config | 运行请求 | 停止态暂存，运行态应用 |
| stop | 无 | 等待清理，宿主保留 |
| snapshot | 无 | 完整快照和事件丢弃计数 |
| network_changed | 无 | 重建平台网络路径 |
| renominate_transports | 无 | 手动重选设备路径 |
| start_nat_probe | 可选 STUN 和网卡字段 | 无需房间，异步检测 |
| cancel_nat_probe | 无 | 取消检测 |
| nat_punch_process | 设备与分页参数 | 只读过程记录 |
| export_nat_punch_process | transport_id、绝对 directory | 写新 JSON 文件，返回 path |
| set_voice_audio | enabled | 开启 PCM 扩展，返回新 stream_id；关闭返回 "0" |
| set_voice_muted | muted | 设置发送静音 |
| decode_cli_config | text | YAML / JSON 转便携配置 |
| encode_cli_config | config、可选 include_secrets | 转 CLI YAML，默认脱敏 |
| shutdown | 无 | 清理后退出 |

start / apply_config 返回 accepted 只表示接受请求；实际状态来自事件与快照。
重复 stop 可用，停止态配置不会自动启动。

nat_punch_process 接受 transport_id，以及可选 after_sequence、generation、stream、limit。
stream 为 connection / discovery，每页最多 256 条事件。

完整导出包含所有保留尝试和 NAT 采样，不受页面筛选影响。
文件使用 format: hole-nat-punch-process、version: 1，记录导出时间、核心版本、构建标识和原始 nat_punch_process；
写入新文件后返回路径，无记录或写入失败时报错。

### 可选二进制 PCM 扩展

通过 hello.methods 确认 set_voice_audio / set_voice_muted。开启音频后，JSON 行之间可出现固定 1937 字节二进制包：

| 偏移 | 内容 |
| --- | --- |
| 0 | NUL 标记 |
| 1–8 | stream_id，u64 小端 |
| 9–16 | 采集序号，u64 小端；播放方向为 0 |
| 17–1936 | 960 个 PCM16 小端采样，48 kHz 单声道 |

在消息边界遇 NUL 读满包长，否则读一行 JSON；包内 LF / NUL 原样保留。
序号从 0 递增，丢帧留下间隔，时间戳为序号 × 960；重复、回退、溢出及旧流帧丢弃。

start / apply_config / stop / shutdown 使旧流失效。前端重配时释放旧设备，再开启新流。
输入和播放队列各最多 4 帧，控制响应优先；PCM 不进入 JSON、事件或日志。

### 配置交换

decode_cli_config / encode_cli_config 复用核心解析器，交换字段与 Android 一致：

| 行为 | 说明 |
| --- | --- |
| 草稿导入 | 可缺服务器或凭据，运行前仍须 validate |
| 导出凭据 | include_secrets 默认 false，显式 true 才保留 |
| 配置结构 | CLI 文档使用 `server.url` / `server.password` 与 `room.name` / `room.password`；转运行请求仍按上节协议拆分信令地址 |
| 转换副作用 | 不读写配置文件、不应用或启动 Engine |
| 导入确认 | 前端停止当前连接后替换本机配置，保持停止 |
| 文档大小 | 导入文本、导出对象和 YAML 各最多 128 KiB |

NAT、中继、固定入口等字段原样保留；relay.serve.enabled 明确拒绝为“仅 CLI 支持”。
主题、停用项、凭据加密和自动恢复由前端配置仓库管理。

### 快照与事件

```json
{"snapshot":{"api_version":1,"engine_state":"stopped"},"bridge_events_dropped":"0"}
```

snapshot 是完整 core.Snapshot，包含核心版本、构建标识、映射、网络和传输状态，不返回配置密码。

```json
{"jsonrpc":"2.0","method":"event","params":{"kind":"engine","sequence":"1","generation":"1","state":"starting"}}
```

事件可与响应交错，按 id 关联响应，按序号和代次过滤通知；收到状态事件后合并刷新快照。
桥接过滤原始 kind: log，造成的序号间隔不计入丢弃数。

### 错误

| JSON-RPC code | 场景 |
| --- | --- |
| -32700 | 非法 JSON / UTF-8 |
| -32600 | 信封、id、重复键、批处理、大小或深度无效 |
| -32601 | 方法不支持 |
| -32602 | 参数、API 版本或配置校验错误 |
| -32603 | 响应超限 |
| -32000 | 核心操作错误，data 携带 Fault |

普通无效请求不结束宿主，解析错误不回显配置。Fault 保留脱敏后的 code / message。

## 限额、背压与生命周期

| 资源 / 终止 | 行为 |
| --- | --- |
| 输入 / 输出消息 | 最多 1 MiB / 2 MiB，不含换行 |
| 运行 params / 配置文档 | 各最多 128 KiB |
| 输入 / 响应 / 事件队列 | 1 / 4 / 64 条 |
| 事件拥塞 | 丢事件，累计 bridge_events_dropped；核心计数另在 snapshot.events_dropped |
| 输出连续 5 秒未完成 | 清理并退出；空闲输入无心跳超时 |
| 输入超长 | 返回 request_too_large 后结束，不执行后续行 |
| shutdown / EOF | 关闭 Engine 后排空响应，剩余事件不保证交付 |

响应不因事件拥塞丢弃。I/O 失败、上下文取消和进程信号走同一清理路径。
前端须持有独占管道并在退出时关闭 stdin；重启宿主创建新会话，不自动重放 start。

退出码：正常 EOF、shutdown 或取消为 0，I/O 错误、超时或输入超限为 1，用法错误为 2。
