<p align="center">
  <img src="desktop/assets/app-icon.png" width="88" height="88" alt="Hole 图标">
</p>

<h1 align="center">Hole</h1>

<p align="center"><strong>Hole 是一个不使用 VPN 的具有中继能力的点对点端口映射工具。</strong></p>

<p align="center">TCP / UDP 端口映射 · 对称型 NAT 打洞 · QUIC 加密传输 · 多端共用核心</p>

<p align="center">
  <a href="#快速开始">快速开始</a> ·
  <a href="#客户端与构建">选择客户端</a> ·
  <a href="#连接路径">连接原理</a> ·
  <a href="#文档">文档索引</a>
</p>

两台设备加入同一房间后，可通过本地端口访问对方的 SSH、开发服务或其他 TCP / UDP 应用。

## 能做什么

| 能力 | 说明 |
| --- | --- |
| 双向端口映射 | 每台设备可同时提供和访问多项服务 |
| 加密传输 | 业务数据通过 QUIC 传送 |
| 直连与中继 | 自动选择可用路径，中继连接可继续尝试升级到直连 |
| TCP 会话恢复 | 同一进程内切网或重连时，恢复仍存活的应用连接 |
| 房间语音 | 最多 8 台启用语音的设备参与 |
| 网络诊断 | 查看连接路径、NAT 类型和打洞记录 |

## 客户端与构建

从 [Releases](https://github.com/Haikure/hole/releases) 下载客户端。源码构建入口如下：

| 客户端 | 说明 | 构建命令 |
| --- | --- | --- |
| [CLI](#快速开始) | 命令行，也可运行固定入口和 Hole 中继 | `./build.sh cli` |
| [Android](android/README.md) | Android 8.0+，ARM64 | `./build.sh android` |
| [Wear OS](android/wear/README.md) | 独立手表应用，双 ARM ABI | `./build.sh wear` |
| [桌面](desktop/mygo/README.md) | MyGo 原生 GUI；Windows 免安装 exe / Linux AppImage | `./build.sh desktop` |
| [PenMods](penmods/README.md) | 词典笔插件 | [插件构建](penmods/README.md#构建) |
| [Minecraft Forge](minecraft/README.md) | 实验版 1.20.1 联机模组 | `./build.sh minecraft` |

产物位于 `dist/`。`./build.sh all` 只构建 CLI、手机和手表。工具链与签名配置见 [构建指南](docs/BUILDING.md)。

## 快速开始

下面以“设备 A 提供 SSH，设备 B 通过本地 `2222` 端口访问”为例。两端都需要 CLI 和一个可用的 [Worker 信令服务](docs/WORKER.md)。

### 1. 准备配置

将 [config.example.yaml](config.example.yaml) 保存为两端各自的 `config.yaml`。

<details>
<summary>从源码构建 CLI</summary>

在仓库根目录执行：

```bash
./build.sh cli
cp -n config.example.yaml config.yaml
```

</details>

### 2. 加入同一房间

两端的服务器、房间和密码保持一致，设备名各不相同：

```yaml
server:
  url: wss://HOST/ws
  password: SIGNAL_PASSWORD  # Worker 信令密码
room:
  name: my-room
  password: ROOM_PASSWORD   # 客户端之间的 PAKE 密码，不上传 Worker
device_name: device-a      # 设备 B 填 device-b
```

两端与 Worker 均需支持 PAKE。旧版升级须换新房间名和新密码，见 [升级与兼容](docs/WORKER.md#升级与兼容)。

配置中的文字长度按 UTF-8 字节计算，中文通常每字占 3 字节。客户端校验配置时会检查以下限制：

| 字段 | 限制 |
| --- | --- |
| `room.name` | 非空，最多 128 字节 |
| `device_name` | 1–128 字节，只接受英文字母、数字、点、下划线和连字符 |
| `provide.id` / `consume.id` | 1–64 字节，不含空白、控制字符或 BOM；同一设备不能重复，也不能同时提供和访问同一个 ID |
| `provide.service` 的主机名或地址 | 非空，最多 255 字节；端口为 1–65535 |

### 3. 配对服务

删除各端不需要的示例映射。提供端与访问端使用相同的服务 `id`。

设备 A 的 SSH 服务监听本机 `22` 端口：

```yaml
provide:
  - id: ssh
    service: tcp://127.0.0.1:22
consume: []
```

设备 B 在本机 `2222` 端口提供访问入口：

```yaml
provide: []
consume:
  - id: ssh
    expose: 127.0.0.1:2222
```

### 4. 启动并访问

两端启动 CLI。以下为 Linux amd64 的源码构建路径，使用发行版时换成下载的程序路径：

```bash
./dist/cli/hole-linux-amd64 -config config.yaml
```

在设备 B 上执行，把 `USER` 换成设备 A 的 SSH 用户名：

```bash
ssh -p 2222 USER@127.0.0.1
```

UDP 映射及其他字段见 [配置示例](config.example.yaml)。

### CLI 日志

| 状态 | 含义 |
| --- | --- |
| 已监听 | 本地端口已绑定 |
| 映射已就绪 | 设备间通道已建立 |
| 目标服务已连通 | 实际应用连接已成功访问目标 |
| 信令委托 | 通过同组设备接收 Worker 通知 |

日志写入 stdout。用 `-debug` 查看底层诊断，用 `-log-format json` 输出逐行 JSON。
日志可能包含服务器和网络地址；凭据处理规则见 [核心日志说明](core/README.md#日志与事件)。

| 参数 | 作用 |
| --- | --- |
| `-config FILE` | 配置文件，默认 `config.yaml` |
| `-debug` | 开启网络诊断日志 |
| `-log-format text\|json` | 日志格式，默认 `text` |
| `-version` | 显示共享核心版本 |

### 配置热重载

CLI 保存配置后自动校验并应用；无效或暂时不可读的文件不会替换原配置。

| 修改内容 | 影响 |
| --- | --- |
| 相同配置或注释 | 不重连 |
| 服务目标、协议或监听地址 | 只更新对应映射和会话 |
| STUN、探测预算 | 用于后续连接尝试 |
| Hole 中继设备 | 保留已建立的直连，更新后备中继选择 |
| 中继策略、网卡限制、固定入口 | 按需更新路径 |
| 服务器、房间、凭据、设备名 | 重新认证并结束原会话 |

旧 Worker 不支持在线更新时，会重新加入房间。

## 连接路径

```mermaid
flowchart LR
    app["设备 B 的应用"] <--> local["Hole B<br/>本地端口 :2222"]
    local <-->|"加密 QUIC · 直连 / 中继"| remote["Hole A"]
    remote <--> service["设备 A 的 SSH<br/>:22"]
    worker["Worker · 房间信令"] -.-> local
    worker -.-> remote
```

Hole 按端口转发，不创建 VPN。Worker 负责房间与建连协调，业务数据走设备间通道。
本机信令断开但同组仍有在线入口时，可通过其他设备接收通知，已有健康数据连接继续运行。

| 顺序 | 路径 |
| --- | --- |
| 0 | 命中成功配对缓存时，先复用原本地端口和实际对端地址重连 |
| 1 | 普通 ICE 直连，尝试 IPv4 / IPv6 UDP |
| 2 | 按 NAT 证据尝试预测打洞 |
| 3 | Peer Relay：复用同房间节点到双方的已有直连 |
| 4 | Hole / TURN：按 `relay.order` 尝试中继 |

[成功配对缓存](docs/PROTOCOL.md#成功配对缓存) 的重连窗口为连接结束或分组失去全部信令后的 180 秒。就绪等待与连接握手分别计时，失败后继续后续路径。

双方与 Worker 支持并发启动，且首选中继为 Hole 时，缓存尝试结束后直连与 Hole 中继同时建立。先使用可用路径，双方确认直连就绪后再切换。

“重选路径”会保留旧连接，重新尝试建连；探测失败时保留健康旧路径，已有直连不会降级到中继。
`ice.relay_only: true` 跳过直连和 Peer Relay，只使用 Hole / TURN。

Worker 自带只读 [房间面板](docs/WORKER.md#房间面板)，默认入口为 `https://HOST/panel`。
协商、兼容性和路径切换细节见 [协议说明](docs/PROTOCOL.md)。

## NAT 探测与 UDP 端口映射

NAT 是路由器或运营商对地址、端口的转换。Hole 用 STUN 观测这种转换，为打洞选择策略；观测结果不保证直连成功。

| 配置 | 默认值 | 作用 |
| --- | --- | --- |
| `ice.port_mapping` | `auto` | 通过 UPnP IGD / NAT-PMP 申请隧道 UDP 映射；`off` 禁用 |
| `ice.nat_stun_urls` | `null` | NAT 分类服务；非空列表使用自定义服务，最多 16 条 |

分类列表省略、`null` 或 `[]` 时，复用普通 STUN 并补充内置服务。路由器映射只针对隧道端口；申请失败仍可尝试其他路径。

图形客户端提供 NAT 检测入口，也可运行独立工具：

```bash
source scripts/build-env.sh
go run ./tools/natprobe
```

观察关闭 UDP 套接字后、间隔重绑同一本机端口时的映射变化，可运行 `go run ./tools/natlifetime`。
结果含义见 [NAT 工具说明](tools/README.md)。

## 固定入口与设备中继

<details>
<summary>固定入口：已有公网 UDP 地址或路由器端口转发</summary>

```yaml
transport:
  fixed_endpoint:
    listen: 0.0.0.0:40000
    advertise: relay.example.com:50000
```

本例将公网 UDP `50000` 转发到本机 UDP `40000`。对端从 Worker 获取地址，无需配置入口。

固定入口失败只重试固定路径，不能与仅中继模式组合。监听由 CLI 配置，各客户端可连接。
防火墙与路由器须允许对应 UDP 端口。详见 [固定入口协议](docs/PROTOCOL.md#固定入口直连)。

</details>

<details>
<summary>Hole 中继：让同房间 CLI 设备转发数据</summary>

中继设备：

```yaml
device_name: relay-node
transport:
  fixed_endpoint:
    listen: 0.0.0.0:40000
    advertise: relay.example.com:40000
relay:
  serve:
    enabled: true
```

使用中继的客户端：

```yaml
relay:
  device: relay-node
  order: [hole, udp, tcp, tls]
```

中继与客户端须在同一房间。中继共用固定入口的 UDP 端口，转发端到端加密数据。
容量、限速和授权规则见 [Hole 中继协议](docs/PROTOCOL.md#hole-设备中继)。

</details>

## 文档

| 主题 | 文档 |
| --- | --- |
| 完整 YAML 配置 | [配置示例](config.example.yaml) |
| 部署信令服务、配置 TURN | [Worker 部署](docs/WORKER.md) |
| 工具链、签名、构建与检查 | [构建指南](docs/BUILDING.md) |
| 协商、传输、统计与会话恢复 | [协议说明](docs/PROTOCOL.md) |
| NAT 分类与诊断 | [NAT 工具](tools/README.md) |

许可证：[GPL-3.0-only](LICENSE)
