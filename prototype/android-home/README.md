# 原生 Android 首页实验

此目录只用于 **全新、可丢弃的 Android 15 x86_64 模拟器**。和 Expo 测试包共用 `app.uniclipboard.android.dev`，不能并排安装。不要在个人设备或有数据的模拟器上执行。不要把测试包签名用于发布。未改变 [Expo 产品工程](../../app/expo/README.md) 和 [Engine 契约](../../docs/contracts/engine-contract.md)。

## 界面基准

以 [Expo Android 首页](../../app/expo/src/screens/HomeView.android.tsx) 为准，不引入新视觉设计。首页的 Compose 实现分别对应以下组件。

| 原有界面 | P0 实现 |
|---|---|
| [双列网格](../../app/expo/src/screens/HomeCompactView.tsx)、[卡片](../../app/expo/src/components/ClipboardCard.android.tsx)、[列表](../../app/expo/src/components/android/HistoryListRow.tsx) | [HistoryCards.kt](src/main/java/HistoryCards.kt) |
| [工具栏](../../app/expo/src/components/HomeTopBar.android.tsx)、[搜索](../../app/expo/src/screens/android/HomeSearchShortcuts.tsx)、[悬浮导航](../../app/expo/src/components/android/FloatingNavigationBar.tsx)、[添加菜单](../../app/expo/src/components/AddActionsFab.android.tsx) | [Chrome.kt](src/main/java/Chrome.kt) |
| [详情](../../app/expo/src/components/android/ClipboardDetailPage.tsx)、[长按](../../app/expo/src/components/CardContextOverlay.android.tsx) | [Detail.kt](src/main/java/Detail.kt) |
| [标签编辑](../../app/expo/src/screens/HistoryTagEditor.tsx)、[操作菜单](../../app/expo/src/utils/actionMenuItems.ts)、[系统分享](../../app/expo/src/engine/historyActions.ts) | [ItemActions.kt](src/main/java/ItemActions.kt)、[Media.kt](src/main/java/Media.kt) |
| [选择文本](../../app/expo/src/components/WordPickerOverlay.android.tsx)、[分词逻辑](../../app/expo/src/utils/wordSegmentation.ts) | [WordPicker.kt](src/main/java/WordPicker.kt)、[TokenFlow.kt](src/main/java/TokenFlow.kt)、[SelectionText.kt](src/main/java/SelectionText.kt) |
| [首页状态](../../app/expo/src/engine/store.ts) 的本地查询子集 | [HomeActivity.kt](src/main/java/HomeActivity.kt)、[History.kt](src/main/java/History.kt) |

复用 Expo 锁定版本的 Ionicons 与 Material Icons 字体和索引。构建时需要 `app/expo/node_modules/@expo/vector-icons`。字体版权说明见该依赖及 [Expo 工程许可证](../../app/expo/LICENSE)。运行时不需要 Metro、React Native 或 Hermes。

## 构建

使用 JDK 17、Android SDK 36、build-tools 35/36、NDK 27.1.12297006、Gradle 9.3.1、Node 22.23.4。以下命令从仓库根目录执行。必须使用测试配置，确保两边使用完全相同的 AAR。Windows 需把 Git 的 `usr/bin` 加入 PATH 以便 npm 执行 patch，建议在短路径检出。

```sh
export UNIC_MOBILE_VARIANT=test UNIC_MOBILE_RELEASE_PLATFORM=android
export UNIC_ANDROID_ABI_TARGETS=android/amd64
export ANDROID_NDK_HOME="$ANDROID_HOME/ndk/27.1.12297006"
bash bindings/scripts/build-mobile.sh
(cd app/expo && npm ci && npx expo prebuild --platform android --no-install)
root="$PWD"
gradle="$root/app/expo/android/gradlew"
init="$root/prototype/android-home/windows-aidl.gradle"
"$gradle" -I "$init" -p prototype/android-home assembleRelease testReleaseUnitTest \
  -PexpoDebugStore="$root/app/expo/android/app/debug.keystore"
"$gradle" -I "$init" -p app/expo/android assembleRelease \
  -PreactNativeArchitectures=x86_64 -Pexpo.useLegacyPackaging=true
```

Windows 原生 PowerShell 可在 `bindings` 中把 GOBIN 设为本目录下的 `.bin` 绝对路径并加到 PATH，使用 `go install golang.org/x/mobile/cmd/gomobile golang.org/x/mobile/cmd/gobind`。在 `app/expo/modules/unic-engine/android/libs` 目录已创建的前提下执行下列等效测试构建。调用 Gradle 时使用 `gradlew.bat`，把带点号的整个 `-P` 参数加引号。Windows 初始化脚本只移除 AIDL 自动生成的 Java 文件中含路径的命令行注释，避免 javac 把反斜杠和 u 解析为 Unicode 转义。

```powershell
gomobile bind -target=android/amd64 -androidapi=30 -tags=sqlite_fts5 -trimpath '-ldflags=-s -w -extldflags=-Wl,--pack-dyn-relocs=android+relr' -o ../app/expo/modules/unic-engine/android/libs/unic-engine.aar github.com/uniclipboard/unic/bindings/mobile
```

## 体验与复测

1. 在独占模拟器上确认开发包未安装，关闭宿主剪贴板共享。以下命令的 `$SERIAL` 必须指向该模拟器。先安装原型，长按空白首页中间的剪贴板图标生成 200 条测试记录。首次生成需要几秒钟。这个测试入口只在空历史可用，不额外占用首页空间，数据通过 Engine 的本地提交写入。生成过程中不要退出。若被中断，换用新的空白模拟器。
2. 轻点卡片查看详情，双击复制，长按预览。点右上角菜单切换网格、列表和紧凑列表。检查首屏文本、图片、详情、搜索 `Meeting` 和不存在的词、清空搜索、图片过滤及翻页。按 Home 再打开，应重新连接同一历史。复制操作会改变模拟器剪贴板，安排在性能测量完成后。
3. 停止应用，再用 `adb -s "$SERIAL" install -r` 轮换两个测试包，保留数据。若签名不同，停止比较。两个包必须显示相同的首批记录。详情见[实验记录](../../docs/exec/0082-android-home.md)。

```sh
adb -s "$SERIAL" install prototype/android-home/build/outputs/apk/release/unic-android-home-release.apk
adb -s "$SERIAL" shell cmd locale set-app-locales app.uniclipboard.android.dev --locales zh-CN
adb -s "$SERIAL" shell am start -W -n app.uniclipboard.android.dev/app.uniclipboard.engine.HomeActivity
# 样本就绪后才切换到 Expo
adb -s "$SERIAL" shell am force-stop app.uniclipboard.android.dev
adb -s "$SERIAL" install -r app/expo/android/app/build/outputs/apk/release/app-release.apk
adb -s "$SERIAL" shell am start -W -n app.uniclipboard.android.dev/.MainActivity
```

## 实验限制

- Gradle 从现有宿主选取源码，排除 React、扫码、启动屏和迁移选择器。服务通过私有 Binder 运行在 `:sync`，首页不加载 Go。仅限本地测试，原型不提供配对、后台常驻、自动同步或设置页。绝不能使用已配对的配置目录。
- 原型界面为简体中文，图片使用有界的合成 PNG。只在前台读取，返回时刷新。没有订阅远端历史变化。搜索与列表每页 50 条。复制使用宿主的显式历史应用接口。链接卡片按域名离线取色，仅在主动点按打开链接或网页搜索后交给浏览器。
- 「发送到」指跨设备传输，仍未接入。设备、设置、拍照、导入相册或文件和上传入口保留原型提示。只验证单日记录，没有跨日期分组。
- 「分享」会启动真实的 Android 系统分享面板。文字按列表顺序用空行拼接，图片使用 Engine 临时导出副本，通过 FileProvider 授予临时只读权限。保存到相册会写入模拟器的 Pictures/UniClipboard。测试使用合成内容，到系统面板即返回。
- AAR 独立于 Gradle 构建。绑定或 Go 源码变化后先重建 AAR，再重新生成两个 APK。

## 交互验收

同一模拟器轮换 APK 时，先完成性能测量再测复制和删除。删除会通过 Go Engine **实际删除本地实验记录**，仅在可丢弃的副本上验证。不得使用个人历史记录。

1. 滚动首页，确认底栏收为当前标签图标，再向上返回或轻点图标展开。打开搜索后返回，原有滚动位置应保留。回到顶部下拉刷新。
2. 连续开关添加菜单，点遮罩和按返回键都应关闭菜单，不能穿透到卡片。切换列表和网格，检查日期和首条记录。
3. 长按卡片，短距离慢拉预览后释放应回弹。下拉超过 72 dp 应关闭。展开全部操作、按删除再返回，依次退出确认、全部操作和预览。等待三秒也会取消删除确认，记录仍在。无障碍超时设置可延长等待时间。
4. 长按后点「选择」，单击第二项计数立即变为 2，不触发详情。全选仅作用于已加载记录，再次点击清空。多选复制按 Expo 的列表顺序只复制第一条，随后退出多选。多选时横滑不能复制或删除。
5. 列表横滑先短扫再松手，应回到原位。向右拖过阈值后松手，复制反馈替换时间。向左拖过阈值后松手直接删除。多选底栏删除同样直接生效。长按菜单删除需要二次确认。
6. 进入详情，系统侧滑返回中途撤销应留在详情，完成手势返回原处。关闭系统动画后重做开关、返回和复制，操作不依赖动画回调。
7. 长按第三条记录置顶，检查它移到首位且只出现一次。重启后长按，置顶图标应高亮。点标签或通过「全部操作」编辑，连续添加两个标签。再次打开并移除一个，另一个和置顶状态应保留。搜索剩余标签，移除后结果应更新。最后取消置顶，确认恢复时间排序。
8. 从详情、长按菜单和单选「更多」进入「选择文本」。检查横扫涂选、长按跨行拖动、调节两端手柄、全选与清空。切换逐字后检查原选区。在不连续选区中展开预览，切换原文、空格、逐行，编辑后复制。返回先收起编辑，再回到来源页面。选择范围限制在前 5000 个 UTF-16 代码单元，遇到代理对向前取整。
9. 分别从详情、分词预览和多选底栏发起分享。在系统面板核对文字、图片、图文及多图，按返回取消。图片详情可另测保存。链接详情检查完整地址和浏览器按钮，无需访问外站。
