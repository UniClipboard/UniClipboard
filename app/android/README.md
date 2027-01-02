# 原生 Android 开发与验收

独立的 Kotlin、Compose 和 Go 应用。Gradle、图标、宿主源码及 AIDL 均在本目录。运行和构建不需要 Node、Expo、Metro、React Native 或 Hermes。[iOS](../../docs/architecture/overview.md#mobile-clients-and-in-process-engine) 继续使用 Expo。Android 独立维护 [Kotlin 宿主](host/src/main/java/app/uniclipboard/engine)，遵守 [Engine 契约](../../docs/contracts/engine-contract.md)。

开发与实验构建使用开发包名 `app.uniclipboard.android.dev` 和开发签名，均不能发布。只在全新独占的测试模拟器安装，勿覆盖个人设备或有用户资料的应用。

| 构建 | 用途 |
|---|---|
| 默认 Dev | 版本名和构建号取自 release/products.toml，包名和签名保持独立。使用 AAR 中提供的 ABI。读取宿主已有偏好，新配置默认关闭自动读写。支持扫码、配对码、显式批准普通跨网连接、取消配对、后台同步配置、系统分享接收和云账号登录。不打包样本提供器。 |
| `-PunicLab=true` | 仅 Android x86_64 模拟器的对照实验。检查实验标记并关闭自动读取与应用，配对仅提供说明。保留 200 条本地样本和下方复测入口。 |
| `-PunicChannel=direct` | 每个 ABI 单独运行 `sh gradlew assembleRelease -PunicChannel=direct -PunicAbiFilters=arm64-v8a`。 |
| `-PunicChannel=play` | `sh gradlew bundleRelease -PunicChannel=play -PunicAbiFilters=arm64-v8a,x86_64`。 |
| `-PunicChannel=fdroid` | 在仓库根目录运行 `bash app/android/build-fdroid.sh`，从源码构建 arm64 绑定和 APK。 |

发行构建先用 `UNIC_MOBILE_VARIANT=production UNIC_MOBILE_RELEASE_PLATFORM=android` 和目标 ABI 构建 Go 绑定。Gradle 通过 Python 3.11+ 读取 [产品元数据](../../release/products.toml)。APK 与 AAB 均未签名。[发布工作流](../../.github/workflows/release-android.yml)沿用已有上传密钥，直装 APK 复用[公开的签名轮换证明](../../release/android-signing-lineage.b64)。构建无需旧私钥或 Expo 模板。不要把密钥存入源码。

### 首次使用引导

完成引导后，可以从「设置 → 开发者选项 → 重新体验首次引导」再次进入。打开入口不会清除完成标记或已有配对。重新选择是否分享会更新隐私设置。跨网络同步页只显示配对方式和待批准的请求，已配对设备在「设备」中管理。

首次正常打开时，左右滑动三页介绍，或跳过介绍。除 F-Droid 外，先选择是否分享使用数据。随后默认查找附近设备，点击底部跨网络同步可扫码、输入配对码或显示本机配对码。核对指纹后才批准。可以暂不配对，通知和电池优化也可跳过。完成页点击开始使用后，下次直接进入历史。外部分享启动不写入完成标记，Lab 不展示引导。

在专用空白模拟器上用系统浅色、深色和不同动态配色分别核对介绍、隐私、附近和完成页。半途反向拖动应还原图形。选择暂不分享、切换跨网、暂不配对、跳过权限后，确认汇总与系统状态一致，冷启动进入历史。配对与权限必须使用明确授权的目标。独立组件测试为 `FirstRunUiTest`，不需要真实设备或授权。

### 直装 APK 覆盖升级

正式包名为 `app.uniclipboard.android`，首次原生发版的构建号必须高于 273 和渠道中所有已发构建号。通过正常发版流程生成新构建号。签名时保留 v3 和 `--rotation-min-sdk-version 28`。公开证明取自已经验签的 [272](https://github.com/UniClipboard/UniClipboard/releases/tag/android/v3.9.0-build.272) 和 [273](https://github.com/UniClipboard/UniClipboard/releases/tag/android/v3.10.0-build.273) APK。使用 Android Build Tools 36.0.0 的 `apksig`，调用 `SigningCertificateLineage.readFromApkFile(apk).writeToFile(output)` 后做 Base64 编码。工作流固定解码后文件的 SHA-256，并逐一对比每个签名 APK 的证书和授权标记。签名失败时禁止换证书或提示用户卸载重装。

运行 Android release，保持 `publish` 和 `publish_play` 关闭可以验证已准备好的发版候选包。签名通过后，独立的 `upgrade` 任务从 GitHub 拉取固定哈希的历史 APK。每个样本使用单独的 Android 15 x86_64 英文模拟器，禁用宿主剪贴板共享。仅在未安装正式包的专用模拟器 `unic-upgrade` 上重放，每次使用新的结果文件。

```sh
python3 -B e2e/mobile/android_upgrade.py "$SERIAL" "$PREVIOUS_APK" "$SIGNED_CANDIDATE_APK" "$RECEIPT" --pages 4096
```

- 新旧 APK 均使用 `adb install --no-incremental` 完整安装，覆盖时追加 `-r`。直装用户只下载 APK。CI 产物排除本地签名产生的 `.idsig`，避免 ADB 自动选择增量安装。增量安装在 16 KiB 模拟器中曾导致系统加载原生库时触发 `SIGBUS`。
- 4 KiB 分别安装 272 和 273，在旧版保存合成文本和设备名。覆盖后首次正常启动时完成引导并读回历史，再次冷启动必须直接读回历史，首次启动时还要在设置页核对设备名。
- 16 KiB 将参数改为 `--pages 16384`，从已安装的 273 直接覆盖。旧版 x86_64 的 `libgojni.so` 在该系统上无法正常加载，此项在覆盖安装后先通过外部分享写入，确认首次正常启动仍出现引导，完成后和再次冷启动都要读回历史。旧数据留存由 4 KiB 两项验证。
- 三项均核对实际安装的 APK 哈希、版本号递增、应用 UID 和首次安装时间。任一失败就停止发布。模拟器测试不覆盖真机配对、所有历史类型或 Play 商店更新。

## 应用内更新与外部访问验收

1. 在隔离的 Android 15 模拟器执行下方原生回归测试。`AccessUpdateTest` 覆盖全网监听和轮换确认、端口范围、更新确认与取消、架构及哈希校验。用同一份 Dev Release 包复测 4 KiB 和 16 KiB。
2. 进入「设置 → 关于」。Dev 只能手动检查，不安装正式包。直装版默认每天按 UTC 自动检查一次，第一次读取 272、273 的检查偏好。选择测试版时，取消应保留原渠道，确认后立即检查。切回稳定版不会降级。Play 和 F-Droid 交给商店更新。
3. 有新版时核对版本号、更新说明和设备架构。分别选择官方直连或 GitHub，隐藏进度后可在「关于」重开或确认取消。文件通过 SHA-256 校验后才可交给系统安装器。缺少安装权限时，由用户决定是否授权，返回后需再次点更新。不得无人值守批准安装或发布。
4. 进入「设置 → 外部访问」，只在专用模拟器使用回环地址。验证端口范围 1–65535、读写开关、监听状态和绑定失败重试。选择所有接口会提示明文传输风险，测试时取消。用合成资料检查显示、隐藏、取消轮换和确认轮换。通过 ADB 转发验证 `/ext/v1/health` 时，Host 必须匹配模拟器监听端口。检查无令牌及旧令牌返回 401、新令牌返回 200。切后台应停止监听，返回后不再显示令牌，最后关闭服务。勿输出或截图保存令牌。

## 界面入口

| 功能 | 原生实现 |
|---|---|
| 双列网格、卡片、列表 | [HistoryCollection.kt](src/main/java/HistoryCollection.kt)、[HistoryCards.kt](src/main/java/HistoryCards.kt) |
| 工具栏、搜索、悬浮导航、添加菜单 | [HomeHeader.kt](src/main/java/HomeHeader.kt)、[Chrome.kt](src/main/java/Chrome.kt)、[NavigationBar.kt](src/main/java/NavigationBar.kt) |
| 详情、长按 | [HomeOverlays.kt](src/main/java/HomeOverlays.kt)、[Detail.kt](src/main/java/Detail.kt) |
| 标签编辑、操作菜单、系统分享 | [ItemActions.kt](src/main/java/ItemActions.kt)、[Media.kt](src/main/java/Media.kt) |
| 选择文本、分词逻辑 | [WordPicker.kt](src/main/java/WordPicker.kt)、[TokenFlow.kt](src/main/java/TokenFlow.kt)、[SelectionText.kt](src/main/java/SelectionText.kt) |
| 首页状态 的本地查询子集 | [HomeViewModel.kt](src/main/java/HomeViewModel.kt)、[HistoryRepository.kt](src/main/java/HistoryRepository.kt)、[HistoryPager.kt](src/main/java/HistoryPager.kt) |
| 添加与上传、文件类型 | [AddActions.kt](src/main/java/AddActions.kt)、[Documents.kt](src/main/java/Documents.kt) |
| 发送面板、目标规则、设备头像 | [SendSheet.kt](src/main/java/SendSheet.kt)、[SendAvatar.kt](src/main/java/SendAvatar.kt)、[SendCoordinator.kt](src/main/java/SendCoordinator.kt)、[Transfers.kt](src/main/java/Transfers.kt)、[PeerCat.kt](src/main/java/PeerCat.kt) |
| 设备页 | [DevicesPage.kt](src/main/java/DevicesPage.kt)、[SectionRepository.kt](src/main/java/SectionRepository.kt) |
| 设置首页、设置二级页 | [SettingsPage.kt](src/main/java/SettingsPage.kt)、[SettingsDetail.kt](src/main/java/SettingsDetail.kt)、[SectionController.kt](src/main/java/SectionController.kt) |

图标来自 `@expo/vector-icons` 15.1.1 的 Ionicons 与 Material Icons，字体和索引在本工程固定版本，保留[许可证](src/main/assets/licenses/vector_icons_license.txt)。更新字体时一并检查字体授权、索引及实际显示。

搜索动效验收：从已滚动的首页打开搜索，确认输入框自动获得焦点。输入关键词后切换类型，分别清除筛选条件和输入文字，确认两者互不误删。检查快捷项按压、菜单箭头、选中颜色、结果和空状态过渡。连续输入不应重复播放进页动画，返回后应保留首页滚动位置。

在搜索快捷项中选择「其他设备」，输入关键词后清除筛选，再从「来源」菜单重新选择「其他设备」。关键词应保留。两次选择都应包含其他设备和外部来源的记录，包括解除配对后留在本机的历史。单选「外部来源」时只包含外部记录。用 `HomeUiTest.otherDevicesKeepsBothOriginsAcrossKeywordAndMenuChanges` 检查两个入口，用 `go test ./internal/store -run TestSearchRemoteOriginsMatchListAfterRevocation` 检查同词的本机记录不会混入。

在长按预览里点图钉可直接置顶或取消置顶，预览保持打开。写入成功后图钉切换，背后的首页网格按记录 ID 移动到新位置。关闭预览后检查文件缩略图和卡片顺序，取消置顶时按历史顺序恢复。

发送完成后，首页在面板关闭且选择、编辑和加载结束时合并历史通知。刷新期间保留已加载的卡片和滚动位置。未筛选列表版本相同时复用已加载页，否则按原页数重新读取后一次替换。失败时保留卡片，列表末尾可重试。手动下拉刷新仍回到顶部。

## 首页结构

[开发规范与目录图](AGENTS.md#首页职责边界)列出各层职责。[HomeActivity](src/main/java/HomeActivity.kt) 把生命周期转给 ViewModel。[HomeRoute](src/main/java/HomeRoute.kt) 读取首页与发送状态，处理系统启动请求，把 `HomeUiState` 和 `onAction` 传给 [HomeContent](src/main/java/HomeContent.kt)。组件只读状态并发出 [HomeAction](src/main/java/HomeAction.kt)。主列表和搜索分别保留页面与滚动位置，多选按显示顺序执行。预览只在可见组件订阅时加载。

## 构建

最低支持 Android 10（API 29），编译和目标版本保持 API 36。应用 minSdk 与 Go 绑定的 -androidapi 必须一致。切换版本后重新构建 AAR，检查每个 ABI 的 ELF 对齐和最终 APK 的最低版本。

用同一套 Dev 和测试 APK 在全新独占的 Android 10、11 和 Android 15（4 KiB、16 KiB）模拟器运行下方原生回归测试。用系统分享写入合成文本，冷启动后确认可读。在设备页打开扫码，检查预览方向、取消和返回。使用已获授权的 Shizuku 测试环境复核合成 HEIF 原图和拒绝读取两个分支，分别覆盖 Android 10、11、12 以上三种 Provider 签名。拒绝时不能新增历史或残留暂存。Android 15 另做下方两种页大小验收。

使用 JDK 17、Android SDK 36、build-tools 35/36、NDK 27.1.12297006、Gradle 9.3.1。以下命令从仓库根目录执行。示例仅生成 x86_64，开发包可将目标改为 `android/arm64,android/arm,android/amd64`。Gradle 按 AAR 内实际提供的 `libgojni.so` 筛选 ABI，避免仅凭图形库误判支持的平台。不指定签名参数时使用本机 Android 调试密钥。同签名的开发测试可传 `-PdevStore=/path/to/debug.keystore`。

```sh
export UNIC_MOBILE_VARIANT=test UNIC_MOBILE_RELEASE_PLATFORM=android
export UNIC_ANDROID_ABI_TARGETS=android/amd64
export ANDROID_NDK_HOME="$ANDROID_HOME/ndk/27.1.12297006"
bash bindings/scripts/build-mobile.sh
root="$PWD"
gradle="$root/app/android/gradlew"
sh "$gradle" -p app/android assembleRelease testReleaseUnitTest lintRelease
# 实验版复用同一输出目录，需要时先留存上一份 APK
sh "$gradle" -p app/android -PunicLab=true assembleRelease lintRelease
```

Android 绑定构建需要 Python 3。Windows 原生 PowerShell 可在 `bindings` 目录中执行下列等效测试构建。直接调用 `gomobile bind` 会绕过 Go 页大小探测修复和 ELF 对齐检查。调用 Gradle 时使用 `gradlew.bat`，把带点号的整个 `-P` 参数加引号。工程自动加载的 Windows 脚本只移除 AIDL 自动生成的 Java 文件中含路径的命令行注释，避免 javac 把反斜杠和 u 解析为 Unicode 转义。

```powershell
$env:ANDROID_NDK_HOME = "$env:ANDROID_HOME/ndk/27.1.12297006"
$env:GOWORK = "off"
$env:GOBIN = (New-Item -ItemType Directory -Force .bin).FullName
$env:PATH = "$env:GOBIN;$(go env GOROOT)/bin;$env:PATH"
$env:GOTOOLCHAIN = "local"
go install golang.org/x/mobile/cmd/gomobile golang.org/x/mobile/cmd/gobind
if ($LASTEXITCODE) { throw "Failed to install gomobile tools" }
$aar = "../app/android/host/libs/unic-engine.aar"
New-Item -ItemType Directory -Force (Split-Path $aar) | Out-Null
python -B scripts/bind-android.py android/amd64 $aar
if ($LASTEXITCODE) { throw "Android AAR build failed" }
python -B scripts/check-android-elf.py $aar
if ($LASTEXITCODE) { throw "Android ELF check failed" }
```

回到仓库根目录，使用 Windows 自带的 PowerShell 运行独立构建。Dev 和 Lab 输出到相同目录，先保存需要保留的 APK。

```powershell
./app/android/gradlew.bat -p app/android testReleaseUnitTest lintDebug lintRelease assembleRelease assembleDebug assembleDebugAndroidTest
./app/android/gradlew.bat -p app/android -PunicLab=true assembleRelease
```

## 体验与复测

1. 在独占模拟器上确认开发包未安装，关闭宿主剪贴板共享。以下命令的 `$SERIAL` 必须指向该模拟器。先安装 Lab 包，长按空白首页中间的剪贴板图标生成 200 条测试记录。首次生成需要几秒钟。这个测试入口只在空历史可用，不额外占用首页空间，数据通过 Engine 的本地提交写入。生成过程中不要退出。若被中断，换用新的空白模拟器。
2. 轻点卡片查看详情，双击复制，长按预览。点右上角菜单切换网格、列表和紧凑列表。检查首屏文本、图片、详情、搜索 `Meeting` 和不存在的词、清空搜索、图片过滤及翻页。按 Home 再打开，应重新连接同一历史。复制操作会改变模拟器剪贴板，安排在性能测量完成后。
3. 停止应用，再用 `adb -s "$SERIAL" install -r` 轮换Lab 与 Dev 测试包，保留数据。若签名不同，停止比较。两个包必须显示相同的首批记录。详情见[实验记录](../../docs/exec/0082-android-home.md)。

```sh
adb -s "$SERIAL" install app/android/build/outputs/apk/release/unic-android-release.apk
adb -s "$SERIAL" shell cmd locale set-app-locales app.uniclipboard.android.dev --locales zh-CN
adb -s "$SERIAL" shell am start -W -n app.uniclipboard.android.dev/app.uniclipboard.engine.HomeActivity
# 样本就绪后切换到 Dev，保留历史
sh "$gradle" -p app/android assembleRelease
adb -s "$SERIAL" shell am force-stop app.uniclipboard.android.dev
adb -s "$SERIAL" install -r app/android/build/outputs/apk/release/unic-android-release.apk
adb -s "$SERIAL" shell am start -W -n app.uniclipboard.android.dev/app.uniclipboard.engine.HomeActivity
```

### 4 KiB 和 16 KiB 验收

升级 Go、NDK 或绑定构建脚本后，先用同一份不可调试的原生 Release APK 完成下面的单端复测。Debug 进程可能读到 `/proc/self/auxv`，会跳过需要验证的 Go 页大小探测路径。

1. 分别新建 Android 15 x86_64 的 `default` 和 `google_apis_playstore_ps16k` 模拟器。逐台确认 `adb -s "$SERIAL" shell getconf PAGE_SIZE` 输出为 4096 和 16384。关闭宿主剪贴板共享，确认没有安装开发包。等待系统首次启动与初始化完成。若发生系统重启或低内存回收，用系统崩溃日志和退出原因区分系统故障与应用崩溃。
2. 只执行上方原生包的安装和启动步骤。长按空首页图标写入 200 条样本，搜索 `Meeting` 应有 20 条结果。清空搜索，打开文本和图片详情，连续翻页到末条（编号 199）。
3. 分别强停并冷启动 5 次，每次确认历史可读。系统刚重启时，先确认系统主题已稳定。区分首帧和历史可读时刻，保留首次检查结果，若历史未显示，记录同一进程内等待内容的时间。按 Home 再返回，检查历史和 `adb -s "$SERIAL" shell pidof app.uniclipboard.android.dev:sync`。除主动强停外，同一轮操作中进程号应保持不变。若出现崩溃、历史加载失败或进程意外重启，保留首次失败的脱敏堆栈并停止该轮测试。

### 后台内存回归

在上述两种页大小的独占模拟器上，分别从相同的合成历史启动只读副本。固定为 1080 × 2400、420 dpi，关闭后台同步。每版使用相同签名、架构和构建类型。核对已安装 APK 的 SHA-256。先预热一次并确认历史可读。

1. 每版做三轮。每轮强停后用 `am start -W` 冷启动首页，5 秒后采样。向上滑动六次（从 540,1870 到 540,610，每次 260 ms，间隔 550 ms），等 2 秒再采样。
2. 按 Home，分别在第 2、15 秒采样，第三轮额外等到第 60 秒。重新打开，记录启动耗时并在 2 秒后采样，滚回顶部确认历史可读。每轮内核对 UI 和 `:sync` 的 PID 不变。
3. 分别对两个 PID 执行 `adb -s "$SERIAL" shell dumpsys meminfo "$PID"`。记录 TOTAL PSS、Private Dirty、SwapPss、Native Heap 和 .so mmap。每轮先将两个进程的 PSS 相加，再取各轮中位数，除以 1024 得到 MiB。单次长等待单列。不要把动态库的干净文件页都计入 Go 堆，也不要用强停模拟后台回收。

Android 绑定通过 `bind-android.py` 让 Go 回收器使用 `madvdontneed=1`，避免空闲页持续计入常驻内存。此默认值仅用于 Android，保留已有的页大小探测和对齐检查。升级 Go 时检查 `runtime.godebugDefault` 及该参数仍生效，并重跑两种页大小下的前后台、恢复耗时和图片同步测试。

连续切换测试在预热后只冷启一次，后续六轮保留同一对进程。每轮向上滑六次，间隔约 380 ms，在第 2、4、6 次滑动后采样，记录当轮最高值，停下 2 秒后再测。交替按 Home 等 1 秒和 15 秒，最后一轮额外测 60 秒。返回后等待 900 ms，向下滑七次回顶部，核对合成记录。每次都要验证两个 PID 未变。分别比较六轮峰值的中位数和三次后台 15 秒读数，不要将连续切换数据与每轮都强停的数据混用。

为单独观察切换开销，另做一组不滚动的 20 次切换对照。每版从相同的合成历史预热、冷启，再反复按 Home 停留 1 秒、回到应用停留 1.4 秒。在第 2、5、10、15、20 次分别采集后台和前台读数，第 20 次额外记录后台第 15 秒。确认两个进程没有重启，最后在首页读回合成记录。分别报告 UI 和同步进程，避免把两者的增长混在一起。

### 单独测量首页滚动

在关闭剪贴板共享的专用模拟器上保留同一份 200 条合成历史，包含 40 张 480 × 350 的 PNG。固定 1080 × 2400、420 dpi 与网格模式。每版安装缩减后的 Release，启动一次确认能看到样本，再强停、冷启、等待 5 秒。两种页大小分别测试，避免同时编译或并行运行两台测试机。

1. 每轮先用 `adb -s "$serial" shell dumpsys gfxinfo "$pkg" reset` 重置统计。每轮同向滑动六次，第一轮从 (540, 1870) 到 (540, 610)，下一轮交换起终点，之后逐轮交替。
2. 前八轮每次滑动 260 ms，间隔 380 ms。后四轮每次滑动 165 ms，间隔 240 ms。每轮最后一次间隔后再等 1.2 秒，用 `adb -s "$serial" shell dumpsys gfxinfo "$pkg" framestats` 读取该轮统计。滑动中不采内存。
3. 去掉前两轮预热，按速度分别计算各轮 P95 的中位数与卡顿帧总数占总渲染帧的比例。保留每轮原始值。停止滚动、退后台 15 秒和恢复后分别测两个进程的 PSS，核对 PID 未变及首页能读回样本。
4. 若快速滚动的两个指标方向相反，在同一次模拟器启动中按旧、新、新、旧的顺序复测。每次重新安装并冷启，只做八轮快速滑动，前两轮预热。复测单列，保留首次结果。系统分享验收会新增记录，应安排在滚动测试之后。

首页预览缓存合计上限为 2 MiB，文本及文件名占 128 KiB，含位图的预览占 1920 KiB。键包含记录、版本和展示模式。命中时直接返回，未命中时在后台读取和解码。图片导出后和解码后都检查取消状态，缩略图在后台调用 `prepareToDraw()`。网格缩略图长边最多 384 像素，列表按 52 dp 裁取中间区域，紧凑模式不解码图片。查看详情和发送仍使用原预览。停止时清空缓存、取消加载、释放缩略图。打开面板已加载的全文保留到最后一个订阅退出，避免分词选择丢失。重新连接后只补载仍由页面订阅的缺失结果。

Grid cards can render a cached preview on the first frame. A mounted grid
thumbnail stays with its subscribers. Only the last unsubscribe returns it to
the cache. Clearing previews, deleting the record or ending the foreground
session prevents later disposal from restoring the old thumbnail.
Grid images keep their original aspect ratio. The checkerboard remains visible
through transparency and around fitted images. Opaque images that fill the
card skip the checkerboard.

引擎成功挂起后延迟 3 秒检查空闲状态，正在同步、操作未结束或状态未知时跳过。回到前台或关闭引擎会取消等待，回收间隔至少 25 秒。真机常驻通知、跨设备传输期间退后台及恢复须另外在授权环境复测。

### 后台运行

在「设置 → 后台运行」确认开启后台同步。首次开启同时启用后台接收、发送和常驻通知，实际收发还取决于「收到自动复制」和「复制自动发送」。临时停止后恢复会保留之前的配置。关闭常驻通知后，系统可能中止进程。移动数据、电池优化、最近任务隐藏和短信验证码分别设置。授权短信后还需再次打开开关。

点击「后台读取方式」比较方案，选中后点按底部按钮确认切换。定时轮询需要悬浮窗，可能打断输入。ADB 事件需要悬浮窗与一次性电脑授权，点按「查看步骤」可复制当前包的命令。Shizuku 需要先启动服务再授权，遇到 MIUI 限制时在确认后处理。返回本页检查授权和连接状态。仅在专用测试设备上验证真实后台收发。

### 导航和配对

点击底部导航或拖动后松手切换主页，取消拖动应保留原页。设备卡片展示同步状态和在线数量。点击「添加设备」选择附近设备、扫码、显示或输入配对码。卡片上的扫码按钮可直接打开相机。输入框自动获取焦点。点击推荐设备后须确认才会请求配对，推荐名称不能用于授信。

Android 14 起可在同一网络的两台设备上同时打开「附近设备」。Android 17 起需要本地网络权限。选择对方屏幕上的标识，核对指纹后明确选择仅局域网或允许两种连接。只有 Engine 返回已连接才表示成功。退后台、关闭或刷新应结束旧窗口。低版本可继续使用配对码和扫码。

### 图片文件预览

用「选择文件」导入一张 PNG 或 JPEG。网格、列表、长按、详情和发送面板均展示图片，详情保留文件名和「保存文件」。设备支持解码时也可预览 HEIC、HEIF、WebP、GIF、BMP 和 AVIF。后四种格式通过临时文件交给系统解码，只显示静态预览。精简布局不解码图片。非图片、不可读文件和多文件记录保留文件展示。

### 状态与事件回归

在同一原生测试包上完成以下操作，使用合成历史。先完成冷启动和性能记录，再做会更改样本的操作。

1. 搜索 `Meeting` 并确认输入法已提交文本，旋转后结果不变。退出搜索，长按首条进入选择，再选一条，旋转后应仍选中两条。退出多选后打开文本详情，进入发送面板，确认未配对时显示空设备状态。
2. 返回详情，选择文本并全选，进入发送草稿。输入唯一测试词，旋转后核对草稿，打开系统文件选择器再取消。确认没有提交附件且草稿仍在。保存后返回首页，检查新记录只出现一次。
   Repeat with four leading spaces and a final newline. Copy the saved text and compare it character by character with the original draft.
3. 对新建的合成记录添加标签，置顶后核对菜单已切换为取消置顶。取消置顶，复制该条，确认应用反馈。只删除刚才新建的记录，核对原有历史仍在。

## 设备和设置回放

使用同一个独占模拟器，只用合成数据。三个底栏入口分别打开剪贴板、设备和设置。按剪贴板 → 设备 → 设置 → 剪贴板 → 设置 → 设备 → 剪贴板回放，六次切换的选中背景都应连续滑动。二级页返回上一级，根页面返回剪贴板。先滚动历史再切换，检查滚动位置保留。在设备和设置根页分别连续点击当前栏目五次，再拖动回当前栏目松开。标题栏不应出现加载指示器，页面控件和滚动位置保持不变。点击右上角刷新仍应重新读取。冷启动首次打开设备后，在同步就绪状态连续刷新两次，添加设备和扫码按钮应保持原色并可用。真实连接变化仍应更新卡片。首次从设备进入设置时，检查收到自动复制和复制自动发送直接显示实际值。刷新时两行保持原色，读取完成前不能写入。

1. 打开设备，空配置应显示本机名称、配对说明和刷新按钮。Lab 的配对说明不会打开摄像头或提交请求。Dev 的扫码入口需相机权限，扫描后仍须主动提交，再核对指纹并明确批准。不要采集含有配对凭据的截图或日志。已有连接按待确认与已信任分组。只有已信任设备可改备注，只有已授权的连接可调整同步。真实双端操作遵守下方配对限制。
2. 打开设置，逐项进入账号、同步、历史记录、后台运行、剪贴板访问、存储、外部访问、网络、诊断、隐私、关于和开发者页面。切换主题与语言，检查重建后保留选项和返回位置。Dev 账号页提供浏览器登录及退出确认，隐私页分别显示诊断上传偏好和实际状态。Lab 保留只读状态。Dev 可独立选择自动读写。系统未允许通知时，开启后台同步先跳转系统设置，返回后需要再次开启。Dev 在系统重启和覆盖更新时复用宿主的恢复检查。后台关闭、主动暂停或停止、常驻通知关闭、未授权通知时均不得自动启动服务。Lab 不注册恢复接收器。
3. 在历史记录中切换清理时排除置顶，强制停止后重开核对并恢复原值。开启自定义网络策略时不能关闭最后一条通道。检查存储用量，取消清除预览确认应保留数据。诊断中核对进程页大小。若更新冲突，刷新后以 Engine 返回值为准。

## 系统分享与授权验收

在确认序列号的独占模拟器上用 Dev 回放 [live-history](../mobile/e2e/README.md) 的合成分享。下面的包名解析同时验证系统能发现原生入口。

```sh
pkg=app.uniclipboard.android.dev
adb -s "$SERIAL" shell am force-stop "$pkg"
adb -s "$SERIAL" shell am start -W -a android.intent.action.SEND -t text/plain --es android.intent.extra.TEXT ShareColdA -p "$pkg"
adb -s "$SERIAL" shell am start -W -a android.intent.action.SEND -t text/plain --es android.intent.extra.TEXT ShareWarmB -p "$pkg"
```

1. 每次等待发送面板出现再执行下一步。确认第二项替换第一项、空设备时不可发送，关闭面板后两项仍在历史。后台切回和旋转不得重新导入。用 [PNG 夹具](../mobile/e2e/fixtures/history-delete.png) 及 MediaStore 临时只读 URI 重复验证图片预览。多项分享依次关闭面板，核对后续项。显式选定目标之前只保存到本机。
2. 剪贴板访问权限页选择悬浮窗轮询、事件监听、Shizuku，检查缺少权限时的具体提示。选项本身不代表已授权。系统拒绝短信权限后开关必须保持关闭。授权成功仍需再次主动开启，验证码可能进入历史及同步路径。只在明确授权的专用设备验证正向路径。
3. 账号页的 Dev 回调限定为 `uniclipboard-ui-shell://auth/callback`。只用合成回调验证状态值、过期、取消及重复提交。真实登录会在当前中转地址为空时启用云中转，需专用授权账号。不要记录授权请求、回调地址参数或令牌。隐私页只回读配置与实际状态，不要为验证而开启远端上传。

### Diagnostic sharing acceptance

On an isolated Dev emulator with synthetic data, open **Settings → Diagnostic logs**.

1. Select **Share diagnostic ZIP**. Check that the system chooser shows a ZIP and return without choosing a recipient.
2. Select **Share report**. Check the 24-hour summary, redaction details and retention period. Swipe down, tap outside or press Back to dismiss the sheet and stay on Diagnostic logs. Reopening the sheet or backgrounding the app must never trigger an upload. With saved reports, open **Previous reports** from the sheet.
3. `SectionUiTest` uses synthetic receipts to check explicit upload and deletion confirmation. Run `go -C bindings test -race ./mobile -run TestSupportReport` to verify cancellation and recovery from lost responses with a simulated network. Never upload to production during unattended tests.

## 原生回归测试

[CI](../../.github/workflows/mobile-native.yml) 归档 `unic-debug.apk`、`unic-tests.apk`、`unic-native.apk` 和 `android-native-source.json`。解压后从仓库根目录执行 `bash e2e/mobile/android-native.sh emulator-5554 解压目录 .artifacts/android-replay-1`，按实际序列号替换。仅限独占测试模拟器，关闭宿主剪贴板共享。每次使用新输出目录，保留首轮现场。

沿用上方构建环境，确认 `$SERIAL` 是本实验的独占模拟器。以下命令会用同签名的调试版替换实验包。做性能对比前，需重新安装 release 包。

```bash
sh "$gradle" -p app/android lintDebug lintRelease testReleaseUnitTest assembleDebug assembleDebugAndroidTest
apk=app/android/build/outputs/apk
adb -s "$SERIAL" install -r -t "$apk/debug/unic-android-debug.apk"
adb -s "$SERIAL" install -r -t "$apk/androidTest/debug/unic-android-debug-androidTest.apk"
adb -s "$SERIAL" shell am instrument -w app.uniclipboard.android.dev.test/androidx.test.runner.AndroidJUnitRunner
```

[Compose 组件测试](src/androidTest/java/HomeUiTest.kt)覆盖搜索焦点与 Tab、选中语义、来源与压缩包查询、多选发送限制、短窗口和长文本分块。双端收发需要单独验证。人工复测时，将模拟器调到 320 dp 宽、1.35 倍字号和俄语，打开分词草稿后横屏调起键盘，检查输入框和主操作。切换至平板宽度和巴西葡萄牙语后，核对草稿仍在。

### Background clipboard recovery

Use an exclusive disposable emulator with the Dev and test APKs installed, Wi-Fi connected and mobile data available. The test changes app preferences and repeatedly toggles Wi-Fi. Regular runs skip it unless `disposableWifi` is set to `true`.

```bash
adb -s "${SERIAL:?}" shell am instrument -w -e disposableWifi true -e cycles 10 \
  -e class app.uniclipboard.engine.ClipboardResumeTest \
  app.uniclipboard.android.dev.test/androidx.test.runner.AndroidJUnitRunner
```

Check that mobile data keeps sync active, then verify suspension and recovery in Wi-Fi-only mode. Synthetic text and PNG snapshots exercise history, stale callbacks, temporary file cleanup and Engine write authorization. After a lost observation position or acknowledgement, the next copy must work. Use the [two-device replay](../../e2e/mobile-to-desktop/README.md#android-wi-fi-resume) for Shizuku reads, automatic remote writes and system paste.

## 实验限制

- 服务通过私有 Binder 运行在 `:sync`，首页不加载 Go。Dev 监听历史和设备事件，按用户设置处理前台剪贴板，Lab 仅前台操作。局域网邀请审批、完整首次设置和旧数据导入仍需专项验收。禁止导入个人配对资料。
- 界面支持简体中文、英文、俄文和巴西葡萄牙文，其他语言回退到英文。只在前台读取，返回时刷新。旋转时保留查询、已加载的历史页、选择和发送草稿。进程退出后不恢复草稿。搜索与列表每页 50 条，只验证单日记录。链接卡片按域名离线取色，仅在主动点按打开链接或网页搜索后交给浏览器。
- 拍照、相册和文件选择一次导入一项。拍照文件暂存于应用缓存，选择完成或取消后清理。选择的图片按文件保存，可用时显示图片预览。手动上传通过宿主的显式剪贴板读取接口完成。Lab 强制关闭自动读写。
- 「发送到」用两列卡片列出 Engine 已信任的设备。头像常驻圆角矩形轨道，发送进度从顶边中点顺时针推进。右下角显示设备类型，完成后区分收到、中转暂存和失败。点设备、群发或多选确认会提交给指定目标。历史重发可逐台取消，草稿发送按整批取消。多选时禁用剪贴板读取，目标清空后需重新选择或主动退出多选。未显式选设备时，添加菜单及草稿保存遵循 Engine 默认同步策略。可能实际传输内容，务必只用合成数据。需要成对测试时，只在获准的专用目标上发起配对，核对指纹后由用户在两端明确批准。没有获准的目标时只测无设备状态。
- 「分享」会启动真实的 Android 系统分享面板。文字按列表顺序用空行拼接，图片使用 Engine 临时导出副本，通过 FileProvider 授予临时只读权限。保存到相册会写入模拟器的 Pictures/UniClipboard。测试使用合成内容，到系统面板即返回。
- AAR 独立于 Gradle 构建。绑定或 Go 源码变化后先重建 AAR，再重新生成两个 APK。

## 交互验收

同一模拟器轮换 APK 时，先完成性能测量再测复制和删除。删除会通过 Go Engine **实际删除本地实验记录**，仅在可丢弃的副本上验证。不得使用个人历史记录。

1. 滚动首页，确认底栏收为当前标签图标，再向上返回或轻点图标展开。打开搜索后返回，原有滚动位置应保留。回到顶部下拉刷新。
2. 连续开关添加菜单，点遮罩和按返回键都应关闭菜单，不能穿透到卡片。切换列表和网格，检查日期和首条记录。
3. 长按卡片，短距离慢拉预览后释放应回弹。下拉超过 72 dp 应关闭。展开全部操作、按删除再返回，依次退出确认、全部操作和预览。等待三秒也会取消删除确认，记录仍在。无障碍超时设置可延长等待时间。
4. 长按后点「选择」，单击第二项计数立即变为 2，不触发详情。全选仅作用于已加载记录，再次点击清空。多选复制按列表顺序只复制第一条，随后退出多选。多选时横滑不能复制或删除。
5. 列表横滑先短扫再松手，应回到原位。向右拖过阈值后松手，复制反馈替换时间。向左拖过阈值后松手直接删除。多选底栏删除同样直接生效。长按菜单删除需要二次确认。
6. 进入详情，系统侧滑返回中途撤销应留在详情，完成手势返回原处。关闭系统动画后重做开关、返回和复制，操作不依赖动画回调。
7. 长按第三条记录置顶，检查它移到首位且只出现一次。重启后长按，置顶图标应高亮。点标签或通过「全部操作」编辑，连续添加两个标签。再次打开并移除一个，另一个和置顶状态应保留。搜索剩余标签，移除后结果应更新。最后取消置顶，确认恢复时间排序。
8. 从详情、长按菜单和单选「更多」进入「选择文本」。检查横扫涂选、长按跨行拖动、调节两端手柄、全选与清空。切换逐字后检查原选区。在不连续选区中展开预览，切换原文、空格、逐行，编辑后复制。返回先收起编辑，再回到来源页面。选择范围限制在前 5000 个 UTF-16 代码单元，遇到代理对向前取整。
9. 分别从详情、分词预览和多选底栏发起分享。在系统面板核对文字、图片、图文及多图，按返回取消。图片详情可另测保存。链接详情检查完整地址和浏览器按钮，无需访问外站。
10. 点加号，依次拍照、选取相册中的合成图片、从下载目录选择测试文档。每次先取消再确认。取消后首项不变，确认后应看到图片或带扩展名的文件卡片。查看文件详情，核对名称、大小和本地状态。
11. 在搜索框输入一个唯一测试词，用系统复制菜单复制，然后退出搜索，点「上传剪贴板」。检查新首项。长按记录或从详情打开「发送到」，空设备列表应显示「暂无设备」。分词后点纸飞机，检查可编辑的草稿和文件选择取消后草稿保留。无设备时保存后返回首页，检查新增文本。
12. 在获准的双端实验配置中，用一次性样本分别验证点按直发、长按多选、取消和一键群发。提交前撤销的目标不得收到内容。关闭面板后从首页右下角恢复进行中的传输。对照接收端历史与发送端回执，仅 remote_received 表示远端已接收。检查接收前的排队、等待确认和中转暂存不会提前标为已发送。

## UI smoothness in developer options

1. Visit the clipboard, search, devices and settings screens. Open **Settings → Developer options**. Below **Transport policy**, check the refresh rate, frame budget, total frames, hitch time per second, janky frame percentage, P95/P99 and frozen frames. Only sampled screens appear. All device details share one entry.
2. Tap **Reset stats**. Check that “No samples yet” appears, the screen list disappears and the transport policy stays unchanged. Wait and tap **Refresh stats** to see samples for Developer options. Return to Settings and reopen Developer options. The two screen counts should add up to the total.
3. Background the app and return. Check that the pause does not count as a frozen frame. Sampling includes idle foreground callbacks on the main thread. In-memory totals survive configuration changes and disappear when the process ends.

`SectionUiTest.developerStatsRefreshAndResetWithoutChangingTransport` covers snapshots, passive updates and reset. `SmoothnessMonitorTest` covers frame budgets, pauses and percentile windows.

## Android pixel gate

Background settings use a status card and bottom sheets for directions,
network, SMS, system options and clipboard access. In `SectionUiTest`, check
that a tentative method selection does not write a preference, the current
method survives cancellation, and the ADB setup sheet follows the host status.
On a disposable emulator, inspect the picker with a narrow viewport and
long translated labels. Keep the action visible while scrolling the choices.

Use the [Android gate skill](../../.agents/skills/unic-android-ui-gate/SKILL.md) for the eight invariants and how to add a scene.
The [mobile release gate](../../.github/workflows/release-gate.yml) requires successful
[mobile acceptance](../../.github/workflows/check-mobile.yml) for the selected source.
The Android emulator runs the pixel checks during that acceptance, including package-only runs.
Ordinary PR checks skip the emulator. Batch, scheduled and manual mobile runs retain it.
Run from the repository root on a fresh disposable x86_64 emulator with clipboard sharing disabled and animator duration scale 1. Use the dev debug APK and its matching test APK. Lab skips host checks.

```bash
export UNIC_MOBILE_RELEASE_PLATFORM=android UNIC_ANDROID_ABI_TARGETS=android/amd64
./bindings/scripts/build-mobile.sh
(cd app/android && sh gradlew -PunicAbiFilters=x86_64 assembleDebug assembleDebugAndroidTest)
serial=emulator-5554
out=.artifacts/android-designspec/$(date +%s)
mkdir -p "$out"
adb -s "$serial" install app/android/build/outputs/apk/debug/unic-android-debug.apk
adb -s "$serial" install app/android/build/outputs/apk/androidTest/debug/unic-android-debug-androidTest.apk
adb -s "$serial" shell am instrument -w -r app.uniclipboard.android.dev.test/androidx.test.runner.AndroidJUnitRunner > "$out/instrumentation.txt"
python3 -B e2e/mobile/android_ui_gate.py "$out/instrumentation.txt"
```

Each root, settings route and device detail receives two equivalent revisions in light and dark mode.
Compare the first three Compose frames of each revision and the settled output. Verify node identity,
bounds and toggle state alongside pixels. Motion and action cases use separate windows and regions.
[PixelGate](src/androidTest/java/PixelGate.kt) saves before, after and magenta pixel differences
for failed frame comparisons under the debug app's files/ui-gate. CI collects them in ui-gate.tar.
These comparisons detect changes within the sampled sequence. A consistently incorrect static
layout, an unregistered overlay or a frame outside the sample window still needs targeted coverage.
