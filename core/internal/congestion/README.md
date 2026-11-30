# QUIC BBR 来源与接入

本目录保存共享 QUIC 使用的标准 BBR 实现和接入适配。

## 实现来源

| 项目 | 固定来源 |
| --- | --- |
| `bbr/`、`common/pacer.go` | [Hysteria](https://github.com/apernet/hysteria/tree/fb25dc852ebbc70658e67889f411887a82b7c281/core/internal/congestion) |
| 上游提交 | `fb25dc852ebbc70658e67889f411887a82b7c281` |
| 许可证 | 保留上游测试与 MIT [LICENSE.md](LICENSE.md) |
| QUIC | `github.com/apernet/quic-go v0.63.1-0.20261004180939-a10df75c260c`，提供 `SetCongestionControl` |

本地调整内部包导入路径，并以标准库 `cmp.Ordered` 和等价数值约束替换 `x/exp/constraints`，避免引入额外工具链依赖。

## 核心接入

`useBBR` 在 TLS 握手后、业务 mux 前安装控制器，无需修改系统 TCP 参数。

| 项目 | 行为 |
| --- | --- |
| 路径 | ICE、预测打洞、固定入口和设备中继共用入口 |
| 状态 | 每条连接独立维护带宽、RTT、pacing 和窗口 |
| 初始 MTU | 取 QUIC 配置与地址估计的较小值 |

## 升级约束

- 依赖 Hysteria 的 v0.63 维护分支，未包含上游 v0.64/v0.65 的全部修复。
- 升级时核对维护分支与 API 变化，选择受影响用例；有绑定兼容性风险时再检查 Android 独立依赖图。
- 根模块与 `android/corebridge/gobuild` 必须保持同一 QUIC 版本。

接入架构见 [共享核心](../../README.md)，验证入口见 [构建指南](../../../docs/BUILDING.md)。
