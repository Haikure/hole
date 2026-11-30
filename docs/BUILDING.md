# 构建、签名与验证

根目录 `build.sh` 是 Release 构建入口。Worker 单独部署；设备安装由使用者执行。

| 目标 | 命令 | 产物目录 |
| --- | --- | --- |
| CLI | `./build.sh cli` | `dist/cli/` |
| stdio 核心宿主 | `./build.sh core` | `dist/core/` |
| Kotlin 桌面 | `./build.sh desktop` | `dist/desktop/` |
| 旧 Rust 桌面 | `./build.sh desktop-rust` | `dist/desktop-rust/` |
| Minecraft Forge 1.20.1 | `./build.sh minecraft` | `dist/minecraft/` |
| Android 手机 | `./build.sh android` | `dist/android/` |
| Wear OS | `./build.sh wear` | `dist/wear/` |
| CLI + 手机 + 手表 | `./build.sh all` | 各自目录 |

PenMods 使用 [插件构建入口](../penmods/README.md#构建)。

## 工具链

普通构建使用已有工具链，首次在线运行会下载 Go / Cargo / Maven 依赖及 Gradle Wrapper。

| 目标 | 要求 |
| --- | --- |
| CLI / `core` | Bash、Python 3、Go 1.27.4 |
| Kotlin 桌面 | Go 1.27.4、完整 JDK 21+、本机 C 编译器；Kotlin 2.4.0 / Compose 1.12.2 |
| Linux 桌面 | 系统 GCC、appimagetool、本架构 type2-runtime |
| Windows 桌面 | Git Bash、MinGW-w64 GCC、WiX 3 |
| 旧 Rust 桌面 | Rust 1.95+ / Cargo；Linux 需 ALSA 开发库和 pkg-config |
| Minecraft | Linux x64 构建机、Go 1.27.4、JDK 17、Gradle 8、下表 SDK / NDK |

### 桌面

Kotlin 桌面只在目标系统和架构上构建，字节码目标为 JVM 21。JDK 须包含 JNI 头文件和 `jmods`，支持完整 JDK 25。

JDK 选择顺序：

1. `HOLE_DESKTOP_JAVA_HOME`。
2. 合格的 `JAVA_HOME`、`JDK25_HOME` / `JDK21_HOME`。
3. PATH 和系统常见安装目录。

桌面构建不加载 Android JDK 17。开发任务用 `bash desktop/scripts/gradle.sh <任务>`。
Linux 可显式准备 AppImage 工具，也可提供 `HOLE_APPIMAGETOOL` / `HOLE_APPIMAGE_RUNTIME`：

```bash
bash desktop/scripts/setup-appimage.sh
./build.sh desktop
```

工具下载到项目 `.cache/`。旧 Rust 交叉构建需预装目标 Rust target、linker / sysroot 和目标 ALSA 库。

### Android

| 组件 | 版本 |
| --- | --- |
| Go | 1.27.4 |
| JDK | 构建 17；JVM 测试宿主 21+ |
| x/mobile | `v0.0.0-20261011034528-197770444867` |
| Gradle Wrapper / AGP | 9.4.1 / 9.2.1 |
| Kotlin / Compose compiler | 2.4.0 |
| SDK Platform | `platforms;android-37.0` |
| Build Tools | 36.0.0 |
| NDK | 28.2.13676358（r28c） |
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
| `cli/core/desktop/desktop-rust/minecraft/android/wear/all` | 可组合；`phone` 是 `android` 的别名 |
| `-t NAME` / `--target NAME` | 等价目标选项，可重复 |
| `--os GOOS` / `--arch GOARCH` | 优先于环境变量，其次取宿主值 |
| `-o DIR` / `--output DIR` | 交付根目录，默认 `dist/` |
| `--signing-config FILE` | 签名文件，默认 `signing.env` |
| `--offline` | 只使用缓存依赖，缺项时报错 |
| `-h` / `--help` | 显示帮助；无参数时同样显示 |

CLI、`core` 和旧 Rust 可交叉构建；Kotlin 桌面必须匹配宿主。
Minecraft 一次打包 Windows x64、Linux x64 / ARM64 和 FCL Android ARM64，不接受 `--os` / `--arch`。

显式输出目录和配置文件相对调用目录解析，密钥库相对仓库根目录解析。
桌面 / CLI 的交叉编译变量不传入 Android；不同目标的产物分别保存。

## GitHub Actions 构建与发布

| 触发方式 | 行为 |
| --- | --- |
| 手动运行 `.github/workflows/build.yaml` | 构建所选目标，上传 Artifact |
| 推送 tag | 完整矩阵成功后创建同名 Release，正文取自 `CHANGELOG.md` |

`CHANGELOG.md` 只保留本次 tag 相对上一个 tag 的变更，准备新版本时整体替换。
Release 保留 APK / JAR 原名，不上传校验文件；资产 SHA-256 可在 Release 页面查看。

工作流 `type=all` 包含以下目标，范围大于本地 `./build.sh all`：

| 目标 | 平台 / 架构 |
| --- | --- |
| Android | 手机 ARM64 |
| Wear | 一个 ARM32 + ARM64 APK |
| Kotlin 桌面 | Linux AMD64 / ARM64、Windows AMD64 |
| Minecraft | 一个包含全部支持平台核心的 JAR |
| CLI / `core` | Linux / Windows AMD64 / ARM64 |

手动 `type` 可选 `all/android/wear/desktop/minecraft/core/cli`，`arch` / `os` 只筛选 CLI、`core` 和桌面矩阵。
Windows ARM64 Kotlin 桌面需本机工具链，尚无 CI runner。PenMods 独立构建。

每个任务单独上传 Artifact，压缩级别为 0；Minecraft Artifact 只含一个 JAR，手机和手表各只含对应 APK。
模组任务使用 Gradle 8.14.3，执行 `build.sh minecraft`，其中 Gradle `build` 包含 JVM 测试。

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
| `frontends.desktop_gui` | Kotlin 与旧 Rust 桌面 |
| `frontends.minecraft` | Minecraft 模组 |
| `frontends.penmods` | PenMods 插件 |
| `worker.version` | Worker 软件版本 |

修改后运行 `python3 scripts/sync_versions.py`，同步 Rust 和 PenMods 元数据；
`--check` 只检查同步状态。Android、Kotlin 桌面、Minecraft 和 Worker 直接读取版本清单。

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
| `.cache/cargo-home/`、`.cache/cargo-target/` | Rust 依赖与构建 |
| `.cache/gradle/`、`.cache/gradle-project/` | Gradle 依赖与项目状态 |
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
  desktop/windows-<goarch>/Hole-<version>.exe
  desktop/linux-<goarch>/Hole-<version>-<appimage-arch>.AppImage
  desktop-rust/<goos>-<goarch>/hole-desktop[.exe]
  minecraft/hole-forge-1.20.1-<version>.jar
  android/hole-<version>-release.apk
  wear/hole-<version>-wear-release.apk
```

CLI、核心宿主、旧 Rust 和模组另有校验文件。Android / Wear 目录还包含 R8 mapping、`build-manifest.json` 和 `SHA256SUMS`。
构建不会覆盖根目录旧二进制或删除 `android/dist/` 留存包。

### 优化与自动检查

| 目标 | Release 处理 |
| --- | --- |
| CLI / stdio 宿主 | `CGO_ENABLED=0`、`-trimpath`、`-s -w` |
| Kotlin 桌面 | ProGuard、裁剪 Java 运行时、stripped JNI 库；Windows exe / Linux AppImage |
| 旧 Rust | Cargo Release，压缩嵌入同架构 Go 宿主 |
| Android / Wear | Go strip、R8、资源收缩、native strip、16 KiB 对齐 |

Android 构建自动检查签名、版本、ABI、设备声明、对齐、核心摘要和 Release 优化，结果记录在构建清单。
普通构建不运行单元测试或完整 lint；Minecraft 的 Gradle `build` 包含测试。

`desktop/` 和 `cmd/hole-core/` 不属于共享 AAR 的源码摘要输入。
运行与桥接细节见 [Kotlin 桌面](../desktop/compose/README.md) 和 [stdio 宿主](../desktop/README.md)。

## 回归测试

按具体风险选择已有用例，下面是入口示例，不是必跑清单。
先在仓库根目录执行 `source scripts/build-env.sh`，再将示例中的测试名、完整类名或相关文件替换为实际筛选条件。

| 范围 | 定向入口 |
| --- | --- |
| 仅文档 | `git diff --check` |
| Go 核心 | `go test ./core -run '测试名'` |
| Worker | `node --test --test-name-pattern='用例名' worker/worker_ice.test.mjs` |
| 构建脚本 | `python3 -m unittest discover -s scripts -p 'test_build.py'` |
| 发布工作流 | `python3 -m unittest discover -s scripts -p 'test_release_workflow.py'` |
| APK 验证脚本 | `python3 -m unittest discover -s android/scripts -p 'verify_apk_test.py'` |
| Kotlin 桌面 | `bash desktop/scripts/gradle.sh test --tests '完整类名'` |
| Minecraft | `bash minecraft/scripts/gradle.sh test --tests '完整类名'` |

Go 保留测试缓存。只有具体并发风险才追加 `-race`；`go vet`、禁用缓存和扩大测试范围也须有对应疑点。
仅涉及依赖、导出接口或平台绑定兼容性时，额外检查 Android 独立依赖图，例如在 `android/corebridge/gobuild` 中运行 `go test hole/core -run '测试名'`。
Minecraft 的真实核心进程用例需先完成核心资源构建。

### PenMods

桥接测试需 C++ 编译器、Qt 5 Core / Test；QML 测试还需 QtQuick、Layouts、QtTest 和 `qmltestrunner`。

```bash
source scripts/build-env.sh
node --test --test-name-pattern='用例名' penmods/tests/相关文件.test.mjs
bash penmods/tests/run-bridge-tests.sh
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
