# 更新日志

## v1.1.1 — 2026-12-08

### 升级提醒

- **先更新 Worker，再更新客户端和中继。** 新版使用房间密码验证对端身份，密码不再上传 Worker。请换用新房间名和新密码，同一房间不要混用新旧客户端。见[升级指引](docs/WORKER.md#升级与兼容)。
- CLI 配置改用 `server`、`room` 分组，仍可读取旧格式。见[配置示例](config.example.yaml)。

### 客户端

- **桌面换为 MyGo 原生界面**：Windows 免安装 exe，Linux AppImage 包含 GTK、托盘和音频运行库，无需 Java。
- 桌面新增托盘、配色主题和音频设备选择，改进连接图、流量历史与页面切换。
- **新增 Minecraft Forge 1.20.1 模组**：支持世界发现、一键加入和世界语音；FCL Android ARM64 支持仍为实验功能。
- Android / Wear 在存在 TCP / UDP 会话时保持 CPU 唤醒，包括空闲连接，改善息屏后的转发连续性。
- PenMods 可导出完整 NAT 打洞记录。

### 连接与面板

- 支持直连与 Hole 中继并行建立；中继连接会在后台尝试更优路径。
- 改进 NAT 打洞启动协调，减少两端启动时序不一致的问题。
- 改善语音播放，减少网络抖动和音频时钟偏差造成的断续。
- 连接失败时给出更明确的原因和操作建议。
- Worker 面板支持保持登录、恢复上次房间，并完善中继路径和设备图标。
- 修复 TCP 监听恢复、房间通知重试及 TURN 凭据刷新问题。

### 版本

| 组件 | 版本 |
| --- | --- |
| 核心 / Worker / Android / Wear | 1.1.1（Android versionCode 22） |
| MyGo 桌面 | 0.1.8 |
| Minecraft 模组 | 0.1.1 |
| PenMods | 0.1.9 |

完整变更：[v1.1.0...v1.1.1](https://github.com/Haikure/hole/compare/v1.1.0...v1.1.1)
