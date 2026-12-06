# MyGo 桌面客户端

Hole 桌面端以 MyGo 原生 UI 全新实现，并直接调用 `mobile.Engine` 与 Android、CLI 共用的 Go 核心。界面按 [bowel](https://github.com/21stware/bowel) 的顶部胶囊切换和网格工作台重排：没有侧边导航；主状态与路径图占上方，下方并列显示传输、语音、设备、流量、服务和事件。界面使用纸色背景、石墨文字和低饱和紫色强调，无组件描边。图标以统一尺寸的 SVG 绘制。

点击工作台面板会原地展开，其他面板平滑收缩；小窗口改用可滚动的两列布局，展开面板时使用完整内容区。左上角以设备名为主标题，房间名为次级信息，收缩后仍保留两者；点击卡片展开连接与网络详情，点击“连接配置”进入设置的连接页。页面和按钮状态有过渡动画。设置里可以选择配色方案、切换深色外观或减少动效。

路径图默认最多显示 6 台设备，超出时提示“剩余 N 台”，点击板块展开后可滚动查看全部设备。设备颜色不随列表顺序变化。双轨分别显示发送与接收，新粒子的密度和速度随各线路实时流量变化；流量停止后不再发出新粒子，已经出发的粒子继续走完路径。TURN 路径显示服务器节点，peer relay 路径按核心上报的设备名经过对应设备节点，目标旁显示中继设备和端到端 RTT；中继设备不在可见节点中时显示独立的具名转接点。连接建立时线路逐步展开，协商中显示移动虚线，空闲时保留轻微呼吸。悬停和选中会突出对应路径。路径图展示设备关系，不推测设备地理位置。实时速率按核心传输计数采样，最近事件来自共享核心。

主页大数值默认显示本机实时上下行合计带宽。点击路径图中的设备节点后切换为该线路 RTT，点击本机节点恢复带宽；旁边的小柱图随选择显示带宽或该线路的 RTT 历史。RTT ≤100 ms 为绿色、101–199 ms 为黄色、≥200 ms 为红色，未测得时显示中性色；连接或重连期间，状态点与延迟图会播放动画。

实时流量面板分别显示上下行速率，单位使用辅助文字色。柱图展示最近 90 秒，概览按固定 3 秒分桶，展开后按固定 1 秒分桶；已完成的柱随时间左移，数值不重新组合。纵轴按档位扩大，不因峰值移出窗口而自动缩小。带宽旁的小柱图用 10 根固定 9 秒柱展示同一时间窗口。未采样时段留空，已经采样的零流量显示在基线上。

展开流量面板可查看上下行的当前、平均、采样峰值和窗口传输量，悬停柱图查看时间与速率。点击设备行或使用筛选框，可切换到该设备的历史流量；已断开的设备在历史保留期间仍可查看。下方显示设备路径、RTT、通道数和当前连接累计流量，以及全局 TCP / UDP 会话数。历史保存在内存中，累计按当前传输连接统计，重建传输连接后重新计数。

路径图按核心上报的 [平台标识](../../docs/PROTOCOL.md#设备平台标识) 显示设备图标。未上报平台的旧设备使用通用设备图标。

## 功能

| 区域 | 能力 |
| --- | --- |
| 连接工作台 | 启停连接、房间状态、设备路径图、服务映射、TCP / UDP 会话与实时流量 |
| 服务 | 添加、编辑、启停和删除本机提供或访问的 TCP / UDP 服务；搜索、角色筛选、复制地址和撤销删除 |
| 日志 | 查看和搜索最近 200 条结构化事件，导出事件记录 |
| 设备面板 | 查看房间设备、直连或中继路径、RTT、候选地址与流量，重新协商传输路径 |
| 网络面板 | 查看连接问题解释、原始错误与对应操作入口；使用共享核心的结论颜色、图标概览和分组说明展示 NAT 结果，检测时显示进度动效并可取消 |
| 语音面板 | 查看房间语音成员，选择麦克风和扬声器 / 耳机，控制静音并刷新设备列表 |
| 打洞过程 | 实时查看打洞阶段、候选地址与收发方向动画，查看建连事件并导出单设备过程记录 |
| 设置 | 通过表单配置连接、网络和语音，保留高级 YAML / JSON 编辑；校验、载入、保存和导出；导入 Android 完整备份或导出 Android 兼容备份 |

连接、协议、ICE、STUN / TURN、中继路径、候选网络、TCP / UDP 映射及语音均由共享核心处理。此桌面端不提供固定入口直连配置、中继服务器模式或 Minecraft 发布配置；导入包含这些桌面端排除项的配置时，校验会明确报错。

## 启动与操作

先在右上角“设置”填写信令服务器、密码、房间和设备名称，保存后点击顶部“开始连接”。顶部启停按钮在展开面板或切换页面后仍然可见。顶部“服务”管理本机提供或访问的端口；顶部“日志”查看连接变化。点击工作台面板展开详情，使用右上角关闭按钮或 `Esc` 收起。

常用网络选项在设置的“网络”中填写，完整配置可在“高级配置”编辑 YAML / JSON，结构以根目录 `config.example.yaml` 和共享核心校验为准。表单与高级编辑器共用草稿，切换页面保留修改，主页继续显示核心已接受的配置。修改后可“保存并应用”或“撤销修改”；表单修改保留未展示的高级选项。保存时将配置提交到共享核心，实际连接结果以运行状态为准。若核心已接受配置但文件写入失败，会明确提示重试保存。

服务停用会关闭该服务的通道并保留配置。停用或删除存在活动会话的服务前需要确认；删除后可在服务页撤销，其他配置变更后撤销入口失效。存在未保存的设置草稿时，需要先保存或撤销，再修改服务或启停语音。

载入按钮接受 CLI YAML/JSON、Android 备份或旧桌面备份，载入后先进入草稿。桌面配置在服务条目中用 `enabled: false` 保存停用状态；此字段不传给共享核心。导出的 CLI YAML 仅包含启用服务，可直接用于 CLI；Android 兼容备份保留停用条目，并可选择包含凭据。

连接异常时，主页提供原因与建议入口。网络面板使用共享核心的错误说明，区分信令与对端认证、DNS、超时、证书、端口占用和协议问题，并保留原始错误。等待对端与自动重连显示为提示；无法确定原因的错误引导查看日志。命令失败时直接显示原因和建议，保留错误代码与详情。

在设备详情点击“打洞过程”，顶部展示最新一次尝试的阶段、耗时、两端地址及地址来源。记录到报文时，发包从本机流向目标，收包反向移动；每条新活动只播放一次，结束或开启“减少动态效果”后静止。候选选中、握手等阶段按核心记录更新，尚无收发时显示等待状态；下方保留历史事件，记录按最新在前排列。

关闭窗口会将程序收进系统托盘；托盘显示房间与连接状态，可重新打开窗口、启停连接、静音麦克风或退出。托盘创建失败时，关闭窗口会询问是否停止连接并退出。可在设置中选择下次启动时恢复连接。`Ctrl+Shift+Space`（macOS 为 `Cmd+Shift+Space`）重新打开窗口；`Ctrl+Q` / `Cmd+Q` 仅在应用窗口内退出，有未保存配置时先确认。

在语音面板分别选择麦克风和扬声器 / 耳机，或使用“跟随系统默认”。选择会自动保存，通话中切换会重新打开音频并保留静音状态。连接或断开音频设备后可点击“刷新设备”；刷新后，已断开的设备保留选择并显示未连接，可重新选择或切回系统默认。

语音以 48 kHz 单声道 PCM 接入共享核心。音频设备无法启动时，页面显示错误并可重新打开设备；此版本不提供回声消除或降噪。

配置默认保存到系统用户配置目录下的 `hole-desktop/config.yaml`，凭据文件权限限制为当前用户。设置 `HOLE_DESKTOP_CONFIG_DIR` 可指定目录。配色方案、深色外观、减少动效和本机音频设备的选择保存在同目录的 `preferences.json`。

## 外观配色

在“设置 → 外观与行为”选择配色，即时生效并自动保存；“深色外观”独立控制所选方案的明暗版本。旧偏好文件未指定配色或配色名称无法识别时使用原有纸色方案。

| 配色 | 视觉特点与参考 |
| --- | --- |
| 纸色雾紫 | 原有暖纸色、石墨灰与低饱和紫色 |
| Nord 冰川 | 蓝灰底色与冰蓝强调，参考 [Nord 官方调色板](https://www.nordtheme.com/docs/colors-and-palettes/) |
| Everforest 森林 | 米白、灰绿与草木色，参考 [Everforest 官方调色板](https://github.com/sainnhe/everforest/blob/master/palette.md) |
| Catppuccin 柔紫 | 采用 Latte / Mocha 的背景与文字层级，参考 [Catppuccin 官方调色板](https://catppuccin.com/palette/) |

预设针对本应用调整了部分强调色、辅助文字和状态色，以保证背景及面板上的文字可读性。背景、文字、按钮、路径和流量图表随配色一起切换；成功、警告、失败始终分别使用绿、黄、红色。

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
go run . -screenshot /tmp/hole-device.png -screenshot-page hero
go run . -screenshot /tmp/hole-traffic.png -screenshot-page traffic
go run . -screenshot /tmp/hole-services.png -screenshot-page services
go run . -screenshot /tmp/hole-motion.gif
go run . -screenshot /tmp/hole-paths.gif -screenshot-page map
go run . -screenshot /tmp/hole-punch.gif -screenshot-page punch
go run . -screenshot /tmp/hole-colors.png -screenshot-page appearance
go run . -screenshot /tmp/hole-nord-dark.png -screenshot-theme nord -screenshot-dark
go run . -screenshot /tmp/hole-peer-relay.png -screenshot-page map -screenshot-peer-relay
go run . -screenshot /tmp/hole-many-devices.png -screenshot-page map -screenshot-peers 9
go run . -screenshot /tmp/hole-small.png -screenshot-width 900 -screenshot-height 620
```

界面预览明确标注示例数据，不启动真实连接或音频，也不保存本机偏好和配置。GIF 预览通过同一组件树执行点击并逐帧渲染，展示路径流动、面板展开和页面切换。
