# NAT 探测工具

`natprobe` 使用 UDP STUN 查看 NAT 映射、过滤行为、公网地址和端口变化趋势，与客户端共用探测实现。
`natlifetime` 关闭 UDP 套接字后，间隔重绑相同本机 IP:端口，观察向固定 STUN 目标发送时的公网映射变化。

[快速运行](#快速运行) · [参数与输出](#参数与输出) · [结果含义](#结果含义) · [Termux 构建](#termux-构建) · [映射空闲时长](#映射空闲时长探测) · [项目首页](../README.md)

## 快速运行

```bash
source scripts/build-env.sh
go run ./tools/natprobe
```

默认探测 IPv4，包含 DNS 和采样的总时限为 20 秒。域名优先使用系统 DNS，失败时尝试内置备用 DNS `223.5.5.5:53`；
也可通过 `-stun` 指定可达的 IPv4 地址。

## 参数与输出

| 参数 | 默认 / 约束 |
| --- | --- |
| `-stun` | 10 个默认 STUN 端点；首次指定替换默认列表，可重复或逗号分隔，最多 16 个 |
| `-timeout` | 默认 `20s`，包含 DNS 与探测 |
| `-json` | 输出 JSON；省略时输出文本 |

```bash
go run ./tools/natprobe \
  -stun stun:stun.example.net:3478 \
  -stun stun:stun2.example.net:3478 \
  -timeout 20s \
  -json
```

省略 `stun:` 前缀时会自动补上。过滤分类需要支持 RFC 5780 的可达 STUN 服务。

JSON 顶层包含 `local_socket`、`stun_servers`、`mapped_addresses` 和 `nat`；以下分类字段位于 `nat`：

| `nat` 字段 | 含义 |
| --- | --- |
| `status` / `type` | 探测状态和 NAT 类型 |
| `mapping_behavior` / `filtering_behavior` | 映射与过滤行为 |
| `port_preservation` / `no_pat` | 是否保持本地端口、是否符合疑似 No-PAT 特征 |
| `predictability` / `reason` | 端口变化趋势及证据说明 |
| `ip_evidence` | 多公网 IP 的分组证据 |
| `port_step` / `public_ip` / `last_mapping_port` / `allocation_scope` | 证据成立时提供的预测模型 |

## 结果含义

映射、过滤、端口保持和可预测性分别判断，缺少证据时保留未知。
比较工具与图形客户端的结果时，应核对网络、STUN 列表和探测时间；核心快照最多缓存 5 分钟，切网后重新探测。

### NAT 类型与地址池

映射稳定时结合过滤结果区分全锥型、地址受限型和端口受限型；过滤未知时显示端点无关映射。
确认端口随目标变化时归为对称型。

多个公网 IP 按 IP 分组判断，某组证据充分时可报告对应类型；各组均不足时显示“地址池”。
`complete` 表示此次观测完成，不能据此认定已区分锥形与对称型。

### 端口保持与 No-PAT

| 字段 | 值 |
| --- | --- |
| `port_preservation` | `preserved` 全部保持本地端口；`translated` 全部转换；`mixed` 两者均有；`unknown` 证据不足 |
| `no_pat` | `suspected` 疑似只转换 IP；`not_detected` 观察到端口转换；`not_applicable` 未检测到地址转换；`unknown` 证据不足 |

端口保持与跨目标端口稳定是两件事。例如本地端口 12345、全部公网端口为 40000，属于稳定但未保持。
保留端口的 PAT 也可能产生类似 No-PAT 的样本，因此只能报告疑似。

### 可预测性

“可能递增 / 递减”与经过跨 socket 验证的“可预测”分别显示。
多公网 IP 的趋势逐组记录，某个出口的规律不代表整个地址池。所有结论基于有限样本，不能保证后续端口或直连成功。

分类条件、采样上限和预测模型详见 [协议说明](../docs/PROTOCOL.md#分类与预测证据)。

## Termux 构建

在仓库根目录交叉编译 ARM64 静态工具：

```bash
source scripts/build-env.sh
mkdir -p dist/tools
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -mod=readonly -trimpath \
  -ldflags='-s -w' -o dist/tools/natprobe-linux-arm64 ./tools/natprobe
```

复制到 Termux 私有目录后，执行 `chmod +x ~/natprobe` 和 `~/natprobe -json`。
本机编译可省略 `GOOS` / `GOARCH`，保留 `CGO_ENABLED=0`。
将构建命令中的工具名和包路径换为 `natlifetime`，可构建空闲时长探测器。

## 映射空闲时长探测

`natlifetime` 用于观察对称型 CGNAT 等网络中，关闭本机 UDP 套接字、间隔重绑相同 IPv4:端口后，向同一个 STUN IP:端口发送请求时的映射变化。
每轮创建一个套接字，首发及本轮补发复用该套接字；收到有效响应或所有尝试均失败后立即关闭，等待期间保持端口关闭。
下一轮创建新套接字，重新绑定首次选定的本机 IP 和端口。
启动时只解析一次 STUN 域名并固定其中一个 IPv4 地址，后续采样和补发均保持该目标不变。本机端口被其他程序占用、无法重绑时退出，不改用其他端口。

### 运行与参数

在仓库根目录运行一次递增间隔采样：

```bash
source scripts/build-env.sh
go run ./tools/natlifetime -stun stun.cloudflare.com:3478 -count 10
```

初始请求用于建立映射，随后依次静默 `5s,10s,20s,30s,45s,1m,90s,2m,3m,5m` 并采样。
每次请求都会建立或刷新映射，各个间隔分别计时，不会累加为同一条映射的年龄。
省略 `-count` 时持续循环，按 Ctrl+C 停止并输出汇总。

| 参数 | 默认 / 约束 |
| --- | --- |
| `-stun` | `stun.cloudflare.com:3478`；只接受一个 UDP STUN 目标，可省略 `stun:` 前缀，省略端口时使用 3478 |
| `-bind` | `0.0.0.0:0`；本机 IPv4:端口，0 表示首次自动选择；后续每次重绑首次选定的 IP 和端口 |
| `-intervals` | 上述间隔序列；逗号分隔的正时长，按给定顺序循环 |
| `-random` | 随机间隔范围，例如 `10s:3m`；每次在范围内均匀选择，与显式 `-intervals` 互斥 |
| `-count` | 0 表示持续探测；正数表示初始映射之后的采样次数，区间细分和超时也计入次数 |
| `-retries` | `2`；首发超时后最多补发两次以恢复基准；`0` 禁用补发 |
| `-timeout` | `3s`；DNS、每次套接字创建和每次发送的 STUN 响应超时 |
| `-json` | 逐行输出 JSON 事件，适合保存长期记录 |

观察到变化后，可缩小间隔范围并重复采样：

```bash
go run ./tools/natlifetime -bind 0.0.0.0:12345 \
  -intervals 30s,40s,50s,1m -count 12

go run ./tools/natlifetime -random 10s:3m -count 20 -json
```

每段静默之后先发送一条 Binding Request，只有这次发送对应的成功响应用于判断空闲后的映射变化。
首发超时后，默认在本轮同一套接字上最多补发两次，每次使用新的事务 ID；补发之间不关闭或重绑套接字。
补发成功只恢复基准，原空闲结果仍为未知，不计入端口变化或映射稳定的证据。
使用 `-retries 0` 可保持严格单发；增加 `-timeout` 只延长等待响应的时间，不能补救丢失的请求或响应。
等待期间没有套接字，无法接收或检测迟到的响应；空闲时长从最近一次观察到的收发计时。
首次采样及补发均失败时退出；后续采样全部失败时继续，清除比较基准，下一次成功只建立新基准。

### 自动细分变化区间

首次观察到同公网 IP 下的端口变化后，自动在未变时长与变化时长之间取中点采样，最多细分 3 次，逐次输出疑似映射失效区间。
起点使用此前连续有效观测中的最长未变时长；尚无未变样本时从 0 开始。细分替代原计划中的后续采样，并计入 `-count`；结束后恢复配置的间隔计划。本次运行只细分首次变化区间。

只有首发成功且公网 IP 未变的响应，才按实际空闲时长更新区间。超时、补发成功和重建基准均消耗一次细分机会，不缩小区间。
公网 IP 变化，或较长空闲未变、较短空闲反而变化等相互矛盾的观测，会终止细分并报告无法估计。`-count` 或 Ctrl+C 提前结束时，汇总保留尚未完成的区间。

### 输出与判读

时间戳使用系统本地时区，格式为 `YYYY-MM-DD HH:mm:ss`，精确到秒；内部计时保留原始精度。
文本逐次显示公网映射、实际空闲时长、计划时长、两次发送的间隔和 RTT。
补发过程保持静默，成功后显示映射和比较基准；只有所有尝试均失败时才提示超时或错误。
实际空闲时长可能因调度或超时而长于计划，判读时以实际值为准。
JSON 的 `event` 分为 `start`、`wait`、`sample`、`estimate` 和 `summary`；`start` 记录实际本机套接字与固定的 STUN 地址。
`sample` 的 `idle` 从本机最近一次观察到的收发计时，`send_gap` 从上一次发送计时。
`attempts` 记录该次采样的发送次数；补发成功时，`mapped_address` 记录恢复后的映射，`recovery_rtt` 记录成功补发的 RTT。
细分期间，`wait` 和 `sample` 的 `refinement_step` 为 1–3。`estimate` 及汇总中的 `expiry_estimate` 记录公网 IP、区间、已细分次数与状态：`refining` 表示进行中，`complete` 表示细分结束，`inconclusive` 表示观测矛盾或公网 IP 改变，后者不提供区间。

| `sample.status` | 含义 |
| --- | --- |
| `baseline` / `baseline_reset` | 初始映射 / 失败后重新建立基准，不判断是否过期 |
| `recovered` | 首发超时、补发成功；恢复比较基准，原空闲结果未知 |
| `same_mapping` | 公网 IP 和端口均未变化 |
| `port_changed` | 同公网 IP 下端口变化，可能发生映射过期或重建 |
| `ip_changed` / `ip_and_port_changed` | 公网 IP 变化 / IP 与端口均变化，不能单独归因于端口过期 |
| `timeout` / `error` | 没有获得有效映射，无法判断是否过期 |

汇总提供映射未变的最长观测空闲时长，以及同公网 IP 下端口变化的最短观测空闲时长，供下一轮选择间隔。
`timeouts` 只统计所有尝试均失败后的最终超时；JSON 的 `recovered` 单独记录恢复基准的次数。
这些数值和自动细分的区间都不是严格的寿命上下界：NAT 可能过期后复用相同端口，切网或 NAT 重分配也可能改变映射。
UDP 没有主动关闭通知，关闭本机套接字不等于 NAT 立即删除映射；本工具测量的是关闭后重新绑定的场景，无法确认等待期间是否有入站数据刷新 NAT 状态。
对称型 NAT 的结果只对应这个 STUN 目标，不代表向其他对端发送时的映射寿命；精确确认存活需要可控公网服务端在客户端静默期间主动回探旧映射。
