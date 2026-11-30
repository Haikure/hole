# 仓库维护约定

## 项目边界

- 根目录是 Go CLI，`core/` 是 CLI / Android 共用实现，`mobile/` 是 gomobile 窄接口。
- `android/app` 为手机，`android/wear` 复用手机源码，`android/corebridge` 管理 AAR 和平台网络适配。
- `desktop/compose` 为 Kotlin JVM 桌面端，直接编译共用的 Android UI / 配置 / 快照源码；`desktop/native` 是带 `desktopjni` 构建标记的薄 JNI / C ABI，复用 `mobile/`；桌面交付为 Windows exe 安装包和 Linux AppImage。旧 Rust 前端保留在 `desktop/gui`。
- Worker 实现在 `worker/worker.js` / `worker/worker_ice.mjs`，部署配置参考 `worker/wrangler.example.toml`。
- 发布入口是根目录 `build.sh`。技术说明集中于 `docs/` 和各模块 README，不新增会话流水式 Markdown。

## 修改原则

1. 先查看 `git status`，保留现有未提交工作；只修改任务涉及的内容。
2. 根 `go.mod` 与 `android/corebridge/gobuild/go.mod` 是独立依赖图，两者共用核心源码。
3. 传输、TCP / UDP 会话、身份和资源限额逻辑只在共享核心实现，不在 Android 再造一份。
4. 修改协议、配置、CLI 参数、版本或构建入口时，按需更新对应 README / docs 的现有内容；仅在行为变化或缺陷修复需要覆盖时补充最小回归测试，纯版本号或文案调整不新增测试。
5. 发布文档使用简体中文，描述当前行为；不要把本地构建、静态检查写成真实设备验收。

## 文档维护

- 使用文档写用途、操作、配置和必要限制；技术细节集中在 `docs/` 或对应模块 README，同一行为只保留一处完整说明。
- 按主题改写现有内容；只有使用方法、配置或兼容性发生变化时才更新说明，不为每次小修复追加段落。
- 一段只讲一件事，优先短句；操作用步骤，参数和状态用表格，避免堆砌实现术语。
- 修复经过、测试结果和验收记录写在 PR / 提交说明中；测试命令集中在 `docs/BUILDING.md`，发布变更写入 `CHANGELOG.md`。

## 构建与缓存

- 使用 `./build.sh cli|android|wear|all`；客户端交付均为 Release，保留 Go `-s -w`、R8、资源收缩和 native strip。
- Kotlin 桌面使用 `./build.sh desktop`，必须在目标系统和架构上构建；自动选择用户已安装的完整 JDK 21+（支持 JDK 25），可用 `HOLE_DESKTOP_JAVA_HOME` 指定，不加载 Android JDK 17；Linux 本机使用系统 GCC。旧 Rust 使用 `./build.sh desktop-rust`，产物进入 `dist/desktop-rust/`。
- 所有构建缓存进入根 `.cache/`；直接执行工具前 `source scripts/build-env.sh`。
- Android 环境由 `hole_load_android_toolchain` 加载，再强制采用项目缓存，避免旧 `env.sh` 重定向缓存。
- SDK / NDK / JDK 不随普通构建自动安装；工具链版本见 `docs/BUILDING.md`。
- CLI 交叉编译变量不传入 Android；保持共享 AAR 的 ARM32 / ARM64 与手机的 ARM64 策略。
- 核心摘要统一使用 `scripts/build_meta.py`，输入变化应使 `:corebridge:bindGoCore` 失效并重建。
- 新交付放在 `dist/`；不覆盖根目录旧二进制，也不删除原 `android/dist/` 留存包。

## 签名与版本管理

- 签名只从本地 `signing.env` / 显式配置文件或 `HOLE_SIGNING_*` 环境变量读取，环境变量优先。
- 不生成、替换或提交已有签名密钥，不记录密码；保留 JNI 绑定类与方法。
- `.cache/`、`dist/`、模块生成物、本地配置和密钥不进入 Git。
- Go、Kotlin、Python、Worker 测试源码纳入 Git，不恢复 `*test*` 一类泛化忽略规则。
- 不自动提交、推送、部署 Worker 或安装到设备。

## 发布说明

- `CHANGELOG.md` 是 `.github/workflows/build.yaml` 创建 GitHub Release 时使用的正文来源（`body_path`）。
- 文件只保留本次发布 tag 相对上一个 tag 的变更内容；准备新版本时整体替换旧说明，不累积历史版本章节。
- 发布说明使用简体中文，基于两个 tag 之间的实际变更撰写，不写仓库介绍或未发布内容。

## 验证

始终尽可能减少测试数量、执行范围与重复次数，适用于开发、review、提交和发布。默认先静态审查 diff、调用链和已有测试；只为尚未排除的具体风险执行最小必要验证。下面的命令均为按需参考，不是固定清单，不因改动涉及某模块就自动运行该模块全套测试。

- review 默认以静态审查为主；仅在需要确认具体疑点时运行相关测试，可以不运行测试。
- 优先复用已有测试，按测试名或用例筛选，其次才是包或模块级测试。只为关键行为变化或缺陷补充必要回归测试，不为低风险改动新增重复实现细节的测试。
- 修改完成后集中执行一次选定的最小验证。当前会话中已通过且相关源码、依赖和环境未变化的检查不重跑，不为提交重复测试；仅在新增改动、失败或仍有具体疑点时补充验证。
- 默认不运行全量测试、race、全仓 vet / lint、完整构建或多个平台的重复验证；只有定向检查无法覆盖的明确风险或用户要求时才扩大范围，并说明原因，无需仅为例行验证另行请求确认。
- Go 测试保留缓存，不无条件添加 `-count=1`。测试失败先定位原因，不反复重跑全套碰运气。
- 最终说明实际执行和未执行的检查，不把有限验证描述成全面验收。

按改动选择最小检查：

- 仅文档 / Markdown：`git diff --check`。
- Worker：优先用 `node --test --test-name-pattern='相关用例'` 筛选对应测试文件；仅在公共协调逻辑等影响广泛时扩大到相关文件全量测试。
- Go：优先用 `go test ./受影响包 -run '相关测试'`；只有具体并发或生命周期风险需要动态验证时，才对相关测试追加 `-race`。
- Android UI / 业务逻辑：按需选择相关 JVM 用例或对应 lint 检查；只有构建、桥接、签名或交付风险需要验证时才执行 Release 构建。
- 跨模块改动、Go 依赖升级或发布：按实际影响选择必要模块及检查，不自动执行以下全部命令，也不补跑未受影响模块。

全量验证命令参考，按改动范围选取：

```bash
source scripts/build-env.sh
bash -n build.sh scripts/build-env.sh android/scripts/build-core.sh android/scripts/setup-toolchain.sh
python3 -m unittest discover -s scripts -p 'test_build.py'
python3 -m unittest discover -s android/scripts -p 'verify_apk_test.py'
go test ./...
go vet ./...
node --test worker/worker_ice.test.mjs worker/worker_fixture.test.mjs
git diff --check
```

仅当改动涉及 Go 依赖、导出接口、平台差异或有明确的绑定兼容性风险时，才额外验证 Android 绑定模块的独立依赖图；普通共享核心逻辑改动不自动重复执行同一组测试。优先筛选受影响用例，以下为需要扩大范围时的参考，保留缓存且默认不启用 race：

```bash
(cd android/corebridge/gobuild && go test hole/core hole/mobile)
```

`-race`、`go vet` 和禁用测试缓存均需对应具体风险，不因发布或泛泛的“提高把握”默认追加。Android JVM 测试需已有 JDK 21+。
命令及 APK 验证入口见 `docs/BUILDING.md`。不要仅凭已有 AAR、APK 或旧测试报告判定当前源码通过。
