# MyGo 桌面客户端

Hole 桌面端以 MyGo 原生 UI 全新实现，并直接调用 `mobile.Engine` 与 Android、CLI 共用的 Go 核心。界面按 [bowel](https://github.com/21stware/bowel) 的顶部胶囊切换和网格工作台重排：没有侧边导航；主状态与路径图占上方，下方并列显示传输、语音、设备、流量、服务和事件。界面使用纸色背景、石墨文字和低饱和紫色强调，无组件描边。图标以统一尺寸的 SVG 绘制。

点击工作台面板会原地展开，其他面板平滑收缩；页面和按钮状态有过渡动画。路径图用双轨分别显示发送与接收，拖尾的密度和速度随各线路实时流量变化；TURN 路径显示服务器节点，peer relay 路径按核心上报的设备名经过对应设备节点，目标旁显示中继设备和端到端 RTT；中继设备不在可见节点中时显示独立的具名转接点。连接建立时线路逐步展开，协商中显示移动虚线，空闲时保留轻微呼吸。悬停和选中会突出对应路径。路径图展示设备关系，不推测设备地理位置。实时速率按核心传输计数采样，最近事件来自共享核心。设置里可以切换暗色主题或减少动效。

主页大数值默认显示本机实时上下行合计带宽。点击路径图中的设备节点后切换为该线路 RTT，点击本机节点恢复带宽；旁边的小柱图随选择显示带宽或该线路的 RTT 历史。RTT ≤100 ms 为绿色、101–199 ms 为黄色、≥200 ms 为红色，未测得时显示中性色；连接或重连期间，状态点与延迟图会播放动画。

路径图按核心上报的 [平台标识](../../docs/PROTOCOL.md#设备平台标识) 显示设备图标。未上报平台的旧设备使用通用设备图标。

## 功能

| 区域 | 能力 |
| --- | --- |
| 连接工作台 | 启停连接、房间状态、设备路径图、服务映射、TCP / UDP 会话与实时流量 |
| 服务 | 查看、添加、编辑和删除本机提供或访问的 TCP / UDP 服务 |
| 日志 | 查看和搜索最近 200 条结构化事件，导出事件记录 |
| 设备面板 | 查看房间设备、直连或中继路径、RTT、候选地址与流量，重新协商传输路径 |
| 网络面板 | 查看网络接口和 NAT 状态，启动或取消 NAT 检测 |
| 语音面板 | 查看房间语音成员，选择麦克风和扬声器 / 耳机，控制静音并刷新设备列表 |
| 打洞过程 | 查看 ICE 建连事件，导出单设备过程记录或运行快照 |
| 设置 | 通过表单配置连接、网络和语音，保留高级 YAML / JSON 编辑；校验、载入、保存和导出；导入 Android 完整备份或导出 Android 兼容备份 |

连接、协议、ICE、STUN / TURN、中继路径、候选网络、TCP / UDP 映射及语音均由共享核心处理。此桌面端不提供固定入口直连配置、中继服务器模式或 Minecraft 发布配置；导入包含这些桌面端排除项的配置时，校验会明确报错。

## 启动与操作

先在右上角“设置”填写信令服务器、密码、房间和设备名称，保存后点击顶部“开始连接”。顶部启停按钮在展开面板或切换页面后仍然可见。顶部“服务”管理本机提供或访问的端口；顶部“日志”查看连接变化。点击工作台面板展开详情，使用右上角关闭按钮或 `Esc` 收起。

常用网络选项在设置的“网络”中填写，完整配置可在“高级配置”编辑 YAML / JSON，结构以根目录 `config.example.yaml` 和共享核心校验为准。表单修改保留未展示的高级选项。载入按钮接受 CLI YAML/JSON、Android 备份或旧桌面备份；“备份”页导出 Android 备份时可选择包含凭据。保存配置会同步应用到正在运行的核心。

关闭窗口会将程序收进系统托盘；托盘可重新打开窗口、启停连接或退出。可在设置中选择下次启动时恢复连接。`Ctrl+Shift+Space`（macOS 为 `Cmd+Shift+Space`）重新打开窗口，`Ctrl+Q` / `Cmd+Q` 退出。

在语音面板分别选择麦克风和扬声器 / 耳机，或使用“跟随系统默认”。选择会自动保存，通话中切换会重新打开音频并保留静音状态。连接或断开音频设备后可点击“刷新设备”；刷新后，已断开的设备保留选择并显示未连接，可重新选择或切回系统默认。

语音以 48 kHz 单声道 PCM 接入共享核心。音频设备无法启动时，页面显示错误并可重新打开设备；此版本不提供回声消除或降噪。

配置默认保存到系统用户配置目录下的 `hole-desktop/config.yaml`，凭据文件权限限制为当前用户。设置 `HOLE_DESKTOP_CONFIG_DIR` 可指定目录。明暗主题、减少动效和本机音频设备的选择保存在同目录的 `preferences.json`。

## 构建

构建使用 Go 1.27.4、cgo 与目标机器的本机工具链。Linux 需要 GTK 3 开发文件、ALSA 和 AppIndicator 运行库、GCC、AppImage 工具和对应架构的 AppImage runtime；Windows 需要 MinGW-w64 GCC。工具链细节见[构建指南](../../docs/BUILDING.md#mygo-桌面)。

```bash
# Linux 首次构建时准备 AppImage 工具
bash desktop/scripts/setup-appimage.sh
./build.sh desktop
```

构建应在目标系统和架构上执行。产物写入 `dist/desktop/<goos>-<goarch>/`，每个平台只交付一个可运行文件（Windows 免安装 exe 或 Linux AppImage），另附 SHA-256 校验文件。Linux 包含 GTK、托盘和音频运行库，仍使用宿主 glibc 和图形驱动。缓存使用根目录 `.cache/`。

开发运行和界面截图预览：

```bash
source scripts/build-env.sh
cd desktop/mygo
go run . -preview
go run . -screenshot /tmp/hole-preview.png
go run . -screenshot /tmp/hole-services.png -screenshot-page services
go run . -screenshot /tmp/hole-motion.gif
go run . -screenshot /tmp/hole-paths.gif -screenshot-page map
go run . -screenshot /tmp/hole-peer-relay.png -screenshot-page map -screenshot-peer-relay
go run . -screenshot /tmp/hole-small.png -screenshot-width 900 -screenshot-height 620
```

界面预览明确标注示例数据，不启动真实连接或音频，也不保存本机偏好和配置。GIF 预览通过同一组件树执行点击并逐帧渲染，展示路径流动、面板展开和页面切换。
