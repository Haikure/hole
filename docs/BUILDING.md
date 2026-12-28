# 构建、签名与验证

根目录 `build.sh` 是 Release 构建入口。Worker 单独部署；设备安装由使用者执行。

| 目标 | 命令 | 产物目录 |
| --- | --- | --- |
| CLI | `./build.sh cli` | `dist/cli/` |
| stdio 核心宿主 | `./build.sh core` | `dist/core/` |
| MyGo 桌面 | `./build.sh desktop` | `dist/desktop/<goos>-<goarch>/` |
| Minecraft Forge 1.20.1 | `./build.sh minecraft` | `dist/minecraft/` |
| Android 手机 | `./build.sh android` | `dist/android/` |
| Wear OS | `./build.sh wear` | `dist/wear/` |
| CLI + 手机 + 手表 | `./build.sh all` | 各自目录 |

PenMods 使用 [插件构建入口](../penmods/README.md#构建)。

## 工具链

普通构建使用已有工具链，首次在线运行会下载 Go、MyGo CLI、Maven 依赖及 Gradle Wrapper。

| 目标 | 要求 |
| --- | --- |
| CLI / `core` | Bash、Python 3、Go 1.27.4 |
| MyGo 桌面 | Go 1.27.4、本机 cgo 编译器；Linux 需 GTK 3 开发文件、ALSA、AppIndicator、AppImage 工具与本架构 runtime；Windows 需 MinGW-w64 GCC |
| Minecraft | Linux x64 构建机、Go 1.27.4、JDK 17、Gradle 8、SDK 37.0 / NDK 28.2.13676358 |

### MyGo 桌面

桌面 GUI 使用 MyGo 原生 UI 和共享 Go 核心。桌面构建启用 cgo，只支持在目标系统和架构上构建。
Linux 需要 GCC、`pkg-config`、GTK 3 开发文件、ALSA 与 AppIndicator 运行库、`appimagetool` 和对应架构的 type2 runtime。Ubuntu 可安装 `gcc pkg-config libgtk-3-dev libasound2-dev libayatana-appindicator3-1 desktop-file-utils`；首次准备 AppImage 工具：

```bash
bash desktop/scripts/setup-appimage.sh
./build.sh desktop
```

工具存放在根 `.cache/`。Windows 使用 MinGW-w64 GCC，静态链接编译器运行库，生成免安装 exe；构建跳过安装程序，不需要 NSIS。
MyGo CLI 位于独立的 `desktop/mygo/tools` 模块，避免把打包工具依赖加入应用依赖图。

Windows 与 Linux 均只交付一个可运行文件，另附 SHA-256 校验文件。文件名和应用元数据使用 `frontends.desktop_gui.version`，嵌入的核心使用 `core.version`。Linux AppImage 打包 GTK、托盘、ALSA 及其依赖和模块，保留宿主 glibc、显示服务与图形驱动；最低 glibc 版本由构建机决定，Actions 使用 Ubuntu 24.04。

可用 `HOLE_APPIMAGETOOL` / `HOLE_APPIMAGE_RUNTIME` 指定已有工具。

### Android

| 组件 | 版本 |
| --- | --- |
| Go | 1.27.4 |
| JDK | 构建 17；JVM 测试宿主 21+ |
| x/mobile | `v0.0.0-20261202152028-1141fba19917` |
| Gradle Wrapper / AGP | 9.9.3 / 9.5.3 |
| Kotlin / Compose compiler | 2.5.0 |
| SDK Platform | `platforms;android-37.2` |
| Command-line Tools | 24.0 |
| Build Tools | 37.0.0 |
| NDK | 30.0.16248370（r30） |
| minSdk / targetSdk | 26 / 36 |

在 Linux x86_64 上已有 Go 1.27.4 和 JDK 17 后，可主动安装其余 Android 工具：

```bash
bash android/scripts/setup-toolchain.sh
```

默认安装目录为 `~/.local/share/hole-android/`。构建读取其中的 `env.sh`；
可用 `HOLE_TOOLCHAIN_ENV` 指定其他文件，或提供 `PATH`、`JAVA_HOME`、`ANDROID_HOME`。`JDK17_HOME` 可指定绑定用 JDK。

只构建 CLI、`core` 或桌面时无需 Android 环境和 APK 签名。
Minecraft 用 `HOLE_MINECRAFT_JAVA_HOME` / `HOLE_MINECRAFT_GRADLE` 指定已有工具，Android 路径沿用 `HOLE_TOOLCHAIN_ENV`。

## 命令与参数

```bash
./build.sh cli --os linux --arch arm64
./build.sh core --os windows --arch amd64
./build.sh android wear
./build.sh all desktop
./build.sh -t cli -t wear --offline
```

| 参数 | 含义 |
| --- | --- |
| `cli/core/desktop/minecraft/android/wear/all` | 可组合；`phone` 是 `android` 的别名 |
| `-t NAME` / `--target NAME` | 等价目标选项，可重复 |
| `--os GOOS` / `--arch GOARCH` | 优先于环境变量，其次取宿主值 |
| `-o DIR` / `--output DIR` | 交付根目录，默认 `dist/` |
| `--signing-config FILE` | 签名文件，默认 `signing.env` |
| `--offline` | 只使用缓存依赖，缺项时报错 |
| `-h` / `--help` | 显示帮助；无参数时同样显示 |

CLI 和 `core` 可交叉构建；MyGo 桌面必须匹配宿主。
Minecraft 一次打包 Windows x64、Linux x64 / ARM64 和 FCL Android ARM64，不接受 `--os` / `--arch`。

显式输出目录和配置文件相对调用目录解析，密钥库相对仓库根目录解析。
桌面 / CLI 的交叉编译变量不传入 Android；不同目标的产物分别保存。

## GitHub Actions 构建与发布

| 触发方式 | 行为 |
| --- | --- |
| 手动运行 `.github/workflows/build.yaml` | 构建所选目标，上传 Artifact |
| 推送 tag | 完整矩阵成功后创建同名 Release，正文取自 `CHANGELOG.md` |

`CHANGELOG.md` 只保留本次 tag 相对上一个 tag 的变更，准备新版本时整体替换。
Release 中的 CLI 文件名为 `hole-cli-<goos>-<goarch>[.exe]`，桌面文件名为 `hole-desktop-<version>-<goos>-<goarch>` 加 `.exe` 或 `.AppImage`。
PenMods 插件包为 `hole-penmods-<version>-linux-arm64.zip`，解压后为完整的 `hole_plugin/` 目录。
核心宿主、APK 和 JAR 保留原名。Release 不单独上传校验文件，可在发布页面查看 SHA-256。

工作流 `type=all` 包含以下目标，范围大于本地 `./build.sh all`：

| 目标 | 平台 / 架构 |
| --- | --- |
| Android | 手机 ARM64 |
| Wear | 一个 ARM32 + ARM64 APK |
| MyGo 桌面 | Linux AMD64 / ARM64、Windows AMD64 |
| Minecraft | 一个包含全部支持平台核心的 JAR |
| PenMods | 一个包含 ARM64 核心、插件库和 QML 资源的 ZIP |
| CLI / `core` | Linux / Windows AMD64 / ARM64 |

手动 `type` 可选 `all/android/wear/desktop/minecraft/penmods/core/cli`，`arch` / `os` 只筛选 CLI、`core` 和桌面矩阵。
Windows ARM64 桌面需本机工具链，尚无 CI runner。

每个任务单独上传 Artifact，压缩级别为 0；Minecraft Artifact 只含一个 JAR，PenMods 只含一个 ZIP，手机和手表各只含对应 APK。
模组任务使用 Gradle 8.14.3，执行 `build.sh minecraft`，其中 Gradle `build` 包含 JVM 测试。
PenMods 任务使用 Qt 5.15.2 ARM64 SDK、xmake 3.0.9 和 Zig 0.15.2，执行 `penmods/build.sh`；上传前检查 ARM64 架构、插件入口和包内资源。Qt SDK 校验固定 SHA-256，构建缓存位于根 `.cache/`。

Android 与 Wear 共用以下 Actions secrets：

- `HOLE_SIGNING_KEYSTORE_BASE64`：已有 keystore 的 Base64 内容。
- `HOLE_SIGNING_STORE_PASSWORD`、`HOLE_SIGNING_KEY_ALIAS`、`HOLE_SIGNING_KEY_PASSWORD`。

密钥库只在运行器临时目录解码。独立 Minecraft 构建无需 APK 签名。

## 版本号

版本统一记录在根目录 `versions.json`：

| 字段 | 使用者 |
| --- | --- |
| `core.version` | CLI、stdio 宿主、Android AAR |
| `frontends.android` | 手机与 Wear 的版本名 / 版本码 |
| `frontends.desktop_gui` | MyGo 桌面 |
| `frontends.minecraft` | Minecraft 模组 |
| `frontends.penmods` | PenMods 插件 |
| `worker.version` | Worker 软件版本 |

修改后运行 `python3 scripts/sync_versions.py`，同步 MyGo 和 PenMods 元数据；
`--check` 只检查同步状态。Android、Minecraft 和 Worker 直接读取版本清单。

核心构建标识由提交及核心源码 / 依赖摘要自动生成，与软件版本分别记录。

## 签名

Android 手机和 Wear 使用已有密钥库。首次配置：

```bash
cp -n signing.env.example signing.env
chmod 600 signing.env
```

编辑文件，采用 Bash 赋值语法：

```bash
HOLE_SIGNING_STORE_FILE="$HOME/.android/release.keystore"
HOLE_SIGNING_STORE_PASSWORD='STORE_PASSWORD'
HOLE_SIGNING_KEY_ALIAS='KEY_ALIAS'
HOLE_SIGNING_KEY_PASSWORD='KEY_PASSWORD'
```

四项必填，非空环境变量优先于文件。构建先检查密钥库和别名，再核对 APK 证书。
密码通过环境变量传递，不写入命令参数或交付清单。

覆盖升级须沿用原签名。本地签名文件和密钥不进入 Git，脚本不生成或替换密钥。

## 缓存与产物

### 项目缓存

直接执行开发工具前先 `source scripts/build-env.sh`。Android 再调用 `hole_load_android_toolchain`，该函数会重新强制使用项目缓存。

| 路径 | 用途 |
| --- | --- |
| `.cache/go-build/` | Go 编译缓存 |
| `.cache/go/`、`.cache/go/pkg/mod/` | GOPATH、模块及 gomobile 工作数据 |
| `.cache/gradle/`、`.cache/gradle-project/` | Gradle 依赖与项目状态 |
| `.cache/desktop-tools/appimage/` | Linux AppImage 工具与运行时 |
| `.cache/kotlin/` | Kotlin 状态 |
| `.cache/tmp/` | 临时文件 |
| `.cache/python/`、`.cache/xdg/` | Python / XDG 缓存 |

SDK、NDK、JDK、工具可执行文件和密钥保留在安装位置。
模块 `build/` 与 `android/corebridge/libs/` 是被 Git 忽略的生成物，正常增量构建无需清缓存。

### 交付结构

```text
dist/
  cli/hole-<goos>-<goarch>[.exe]
  core/hole-core-<goos>-<goarch>[.exe]
  desktop/windows-<goarch>/Hole-<version>-windows-<goarch>.exe
  desktop/linux-<goarch>/Hole-<version>-<appimage-arch>.AppImage
  minecraft/hole-forge-1.20.1-<version>.jar
  android/hole-<version>-release.apk
  wear/hole-<version>-wear-release.apk
```

CLI、核心宿主、MyGo 桌面和模组另有校验文件。Android / Wear 目录还包含 R8 mapping、`build-manifest.json` 和 `SHA256SUMS`。
构建不会覆盖根目录旧二进制或删除 `android/dist/` 留存包。

### 优化与自动检查

| 目标 | Release 处理 |
| --- | --- |
| CLI / stdio 宿主 | `CGO_ENABLED=0`、`-trimpath`、`-s -w` |
| MyGo 桌面 | `-trimpath`、`-s -w`；Windows 免安装单文件 exe / Linux AppImage；Actions 校验产物与原生窗口启动 |
| Android / Wear | Go strip、R8、资源收缩、native strip、16 KiB 对齐 |

Android 构建自动检查签名、版本、ABI、设备声明、对齐、核心摘要和 Release 优化，结果记录在构建清单。
普通构建不运行单元测试或完整 lint；Minecraft 的 Gradle `build` 包含测试。

`desktop/` 和 `cmd/hole-core/` 不属于共享 AAR 的源码摘要输入。
运行与桥接细节见 [MyGo 桌面](../desktop/mygo/README.md) 和 [stdio 宿主](../desktop/README.md)。

## 回归测试

按具体风险选择已有用例，下面是入口示例，不是必跑清单。
先在仓库根目录执行 `source scripts/build-env.sh`，再将示例中的测试名、完整类名或相关文件替换为实际筛选条件。

| 范围 | 定向入口 |
| --- | --- |
| 仅文档 | `git diff --check` |
| Go 核心 | `go test ./core -run '测试名'` |
| 成功配对缓存 | `go test ./core -run '^TestPairCache'`；`node --test --test-name-pattern='pair cache' worker/worker_ice.test.mjs` |
| NAT 空闲时长工具 | `go test ./tools/natlifetime -run 'Test(Session|Exchange|IdleRefinement)'` |
| Worker | `node --test --test-name-pattern='用例名' worker/worker_ice.test.mjs` |
| 构建脚本 | `python3 -m unittest discover -s scripts -p 'test_build.py'` |
| 发布工作流 | `python3 -m unittest discover -s scripts -p 'test_release_workflow.py'` |
| APK 验证脚本 | `python3 -m unittest discover -s android/scripts -p 'verify_apk_test.py'` |
| MyGo 桌面 | `(cd desktop/mygo && go test .)`；Linux 产物检查：`xvfb-run -a python3 desktop/mygo/packaging/smoke.py dist/desktop/linux-amd64`（需要 `xvfb xauth x11-utils`） |
| Minecraft | `bash minecraft/scripts/gradle.sh test --tests '完整类名'` |

Go 保留测试缓存。只有具体并发风险才追加 `-race`；`go vet`、禁用缓存和扩大测试范围也须有对应疑点。
仅涉及依赖、导出接口或平台绑定兼容性时，额外检查 Android 独立依赖图，例如在 `android/corebridge/gobuild` 中运行 `go test hole/core -run '测试名'`。
Minecraft 的真实核心进程用例需先完成核心资源构建。

### PenMods

桥接测试需 C++ 编译器和 Qt 5 Core / Network / Test。`backgroundCoreLifecycle` 用例会编译本机 Go 核心，需要 Linux 抽象 Unix 套接字。QML 测试还需 QtQuick、Layouts、QtTest 和 `qmltestrunner`。

```bash
source scripts/build-env.sh
node --test --test-name-pattern='用例名' penmods/tests/相关文件.test.mjs
bash penmods/tests/run-bridge-tests.sh 用例名
QT_QPA_PLATFORM=offscreen QT_QUICK_BACKEND=software qmltestrunner -input penmods/tests
```

按改动选择其中相关入口。

### Android JVM、lint 与 APK

JVM 测试使用已有 JDK 21+，先设置 `JDK_TEST_HOME`。按需选择模块和用例：

```bash
source scripts/build-env.sh
hole_load_android_toolchain
cd android
./gradlew --no-daemon \
  --project-cache-dir "$HOLE_CACHE_ROOT/gradle-project" \
  "-Pkotlin.project.persistent.dir=$HOLE_CACHE_ROOT/kotlin" \
  "-Djava.io.tmpdir=$TMPDIR" \
  -Dorg.gradle.java.home="$JDK_TEST_HOME" \
  :app:testDebugUnitTest --tests '完整类名'
```

其他模块用 `:wear:testDebugUnitTest` / `:corebridge:testDebugUnitTest`；
UI 静态检查按需选择 `:app:lintRelease` / `:wear:lintRelease`。

已执行相关测试或 lint 后，可在根目录核对 APK 与报告：

```bash
python3 android/scripts/verify-apk.py android/app/build/outputs/apk/release/app-release.apk \
  --module app --variant release --check-reports
```

Wear 使用对应 APK 路径和 `--module wear`。
`--previous OLD_APK` 核对同签名、同包名和版本码递增。报告只证明所执行的静态检查，设备行为需实测。
