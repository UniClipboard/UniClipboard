# 原生 Android 首页 P0 实验

2026-12-30，基线 `517b4e850c29989c997b96d0e45f59061773d92b`，候选为该基线加本工作区的 [Compose 原型](../../prototype/android-home/README.md)。仅隔离实验，不改变产品行为。架构见[移动端总览](../architecture/overview.md#expo-mobile-client-and-in-process-engine)。

## 首页视觉对照

基准是当前 Expo Android 的手机端首页。第一版把搜索框和类型筛选放到常驻首页，未满足复刻要求，已撤掉该设计。最终原型复用原有字号、卡片比例、取色、图标和布局。首屏仍由 Compose 根据真实 Engine 查询渲染，未使用底图或截图贴片。

同一模拟器、同一批数据、同一分钟相对时间的浅色网格截图，左列首卡区域 x=42…523、y=333…814，两边一致。加号色块均在 x=891…1037、y=2075…2221。卡片底色均为 `#F4F3FA`，主背景均为 `#FAF8FF`。首条中文、第二行英文和网址的换行一致。底部选中胶囊右缘仍差 2 px，字形抗锯齿、阴影、渐变和部分图标位置也有差异。

在 1080 × 2400 的原始截图中排除系统状态栏和导航栏，保留 y=128…2273。逐像素对比 RGB，三通道均完全相同的像素占 84.68%，每通道绝对差不超过 8 的占 97.43%，平均通道绝对差 1.72/255。这只描述一对首屏静态截图，不能代表动效或所有页面。原图为 `.artifacts/p0/parity/expo-current.png` 和 `native-home.png`，同目录下的 `check_pixels.py` 计算结果。

## 结果

| 指标 | Expo | 原型 | 原型降幅 |
|---|---:|---:|---:|
| 单 ABI APK | 38.89 MiB | 21.33 MiB | 45.2% |
| 冷启动首帧中位数 | 1,644 ms | 561 ms | 65.9% |
| 首组图文匹配中位数（独立采样） | 3,319.5 ms | 2,574 ms | 22.5% |
| 前台总 PSS 中位数 | 215.40 MiB | 90.45 MiB | 58.0% |
| 其中 UI 进程 | 154.70 MiB | 33.16 MiB | 78.6% |
| 其中同步进程 | 61.08 MiB | 57.15 MiB | 6.4% |
| 12 次滑动 × 2 轮，合并卡顿率 | 2.77% | 2.58% | 6.8% |

两个进程的中位数分别计算，不能直接相加得到总量中位数。原型只实现首页，Expo 还包含导航、设备、账号、设置、分享、升级等模块。原型按可见卡片加载预览，Expo 有额外的置顶查询和预览处理。因此差额包括应用功能、启动工作量和框架开销。两包未按随机顺序交错测量，这组数据不能用于预测完整客户端、手持设备或后台耗电。

| 原始样本（按运行顺序） | Expo | 原型 |
|---|---|---|
| 首帧，ms | 1644、1631、1622、1686、1797 | 561、616、553、602、497 |
| 首组图文匹配，ms | 3156、3286、3353、3422 | 2783、2579、2569、2330 |
| 前台总 PSS，MiB | 215.08、215.94、215.72、215.40、215.15 | 90.45、90.64、89.88、89.87、90.58 |
| 滚动卡顿帧 / 总帧 | 27/966、27/986 | 22/946、27/955 |

建议保留 P0 继续验证，暂不切换产品。前台内存和包体改善超过预期目标。滚动的两轮结果有重叠，差异不足以认定稳定改善，更未达到 30% 的研究目标。首帧出现不代表历史可用，尤其不能把首帧降幅当作复制完成时间的降幅。下一步应在真机对齐功能和预览工作量后，从启动测到真实粘贴成功。

Expo APK SHA-256 为 `79ec72b6783937101bed4ca2d99c087ec49740bbf9ffab633bad852642793eee`。原型为 `10fe007f40067aa18882eb4ec294e3c477fd83b51092e5cb450bce7eaf2b22f0`。原始结果位于工作区 `.artifacts/p0/`。Expo 使用 `expo-series/results.json`、`expo-visible.json` 和 `expo-grid/results.json`。原型使用 `parity/native-series/results.json` 和 `parity/native-visible.json`。第一版的 `native-series/` 不参与最终比较。

## 可重复条件

- Windows、WHPX、API 35 默认 x86_64 镜像、4 核、4096 MiB、SwiftShader、1080 × 2400、420 dpi、应用语言 zh-CN。测试使用同一台专用模拟器。构建使用 Gradle 9.3.1、JDK 17、R8 Release、旧式 JNI 打包、同一测试签名。Expo 57 为真实 Engine 版本，保留测试包内的演示代码，运行时未选 demo。
- 两端均为单 ABI。AAR SHA-256 为 `edd1c8862b11f1058a1251ad2d717b244a05fabb44bb70f5b6438d72f3ba344a`。打包后 libgojni.so 的文件摘要不同，逐个比较全部 4 个 ELF PT_LOAD 段字节相同。按程序头顺序拼接的 SHA-256 为 `893902cbbe9ff39b823de032419b41cfe213dc8c40ff3372712592b0e88947a6`。
- 原型通过私有 provider 在服务进程调用 Go，依次提交 160 条合成文本和 40 张 480 × 350 PNG。所有提交指定 `local_only=true`，显式释放租约。按[构建说明](../../prototype/android-home/README.md)生成数据后不清除应用目录，轮换安装同签名测试包。测量顺序为 Expo、原型。每次安装后冷启动预热一次，不计入统计。
- 用 `adb -s "$SERIAL" shell am force-stop app.uniclipboard.android.dev` 停止两个进程，等待 900 ms，以 `am start -W -n` 启动对应 Activity。确认 `LaunchState: COLD`，记录 TotalTime。5 秒后按 PID 读取 `dumpsys meminfo` 中的 TOTAL PSS，逐轮相加 UI 与 :sync，按 1024 KiB 换算 MiB。各取 5 轮中位数。此处不扣除 SwapPSS，不适用后台常驻门槛。
- 另测图文出现时间。每个包单独稳定 5 秒后采集参考帧。强停 1 秒再启动，从发起 adb 调用开始持续读取原始 screencap，记录首张匹配图文的帧返回时刻，共 4 次。按 4 像素网格采样首条深色字符与右侧缩略图的彩色区域，与各自参考帧的 RGB 平均绝对差小于 9 视为匹配。轮询存在截屏传输和调度开销，仅反映图文可见，不能推断点击响应时间。
- 滚动沿用 [history-scroll](../../app/expo/e2e/perf/flows/history-scroll.mjs) 的方向、次数与等待。因 P0 没有 Expo 演示 ID，用 adb 输入手势。首次按原脚本从 25% 高度下滑时，P0 的起点落在筛选栏，第二轮结束时仍显示第 200 条。原始两轮 Expo 24/935、24/1031，P0 16/828、16/718。保留在 `*-series`，排除该组比较。
- 两端按修正后的手势各测两轮。Expo 使用 `scroll.py`，最终原型使用 `parity/measure.py`。每轮强停重开回到顶部，等待 5 秒，重置 gfxinfo。屏幕横向中点从 80% 到 20% 滑动 6 次，再从 **35%** 到 82% 滑动 6 次。每次 180 ms，间隔 1.5 秒。检查上滑及下滑后的截图和 `dumpsys gfxinfo`。不同列表的惯性、预取及卡片处理不同，同手势不保证经过相同条数。

## 验收范围

沿用 [移动端场景目录](../../e2e/CASES.md) 中历史、选择和搜索的观察点。独占模拟器，原生运行时，单端手动验收。按关键字搜索后清空或切换筛选，旧查询不能覆盖新结果，未匹配时不能保留上次的卡片。风险 F1，仅原型本地 UI 的查询切换，无匹配的形式化属性。未修改 Go 状态机或授权、提交、重试逻辑，TLC 不适用。无跨设备场景。

- 构建排障：首次 npm 缺少 patch，补入 Git usr/bin。首次 Expo CMake 使用 JDK 25 失败，切换到 JDK 17。Windows AIDL 在 Java 注释中生成反斜杠路径导致 Unicode 转义错误，两个构建使用相同的初始化脚本处理。原型离线依赖、JVM 目标和 Kotlin 源集问题已修复。
- 首次图片详情复制失败，主窗口失焦且未计入对话框焦点，原始截图保留在 `.artifacts/p0/copy-first.png`。卡片直接复制成功。最终版本按 Expo 的全屏详情设计复刻，复用同一 Activity 的焦点。
- 最终 Release 包实测图片筛选返回 40 条，链接筛选返回 20 条，搜索 `Meeting` 返回 20 条，继续输入至 `Meetingxyz123` 后为 0 条。图片详情复制和双击文本均出现系统剪贴板反馈。另检查了布局切换、添加菜单、长按预览、深色主题与前台恢复。320 dp 宽度下底部选中项的文字会截断，图标和加号仍可操作。
- `bench affected` 未匹配独立原型，因此使用上述专用 adb 脚本测量。原始输入、截图、脚本和 SHA-256 清单保存在 `.artifacts/p0/p0-evidence.zip`。
- 完整 Expo E2E 批次、外部应用粘贴、真实手机、后台常驻服务重开、耗电、远端同步、已发布配置升级和 iOS 回归均为 NOT_RUN。原型不具备这些产品路径的等价性。

## 交互复核（基线 bf0ed155d）

上面的包摘要、截图和启动数据对应首次提交的 P0。此轮沿用手机端 Expo Android 的布局、图标、内容次序和动作语义。动效按系统设置执行。未经真机手感评审，不把某个毫秒值当作最优值。

| 操作 | Expo 依据 | Compose 处理 |
|---|---|---|
| 点击、双击、长按 | [ClipboardCard](../../app/expo/src/components/ClipboardCard.android.tsx)、[useDoubleTap](../../app/expo/src/hooks/useDoubleTap.ts) | 用 [combinedClickable](https://developer.android.com/develop/ui/compose/touch-input/pointer-input/tap-and-press) 处理波纹、长按和双击。服从系统手势超时，未写死 Expo 的 350 ms。多选切到复选语义，单击立即生效。 |
| 复制 | [useCopyFeedback](../../app/expo/src/hooks/useCopyFeedback.ts) | 成功后才显示标记。默认 1.2 秒，再次复制重置计时。遵循无障碍超时设置。 |
| 添加菜单与底栏 | [添加按钮](../../app/expo/src/components/AddActionsFab.android.tsx)、[滚动判定](../../app/expo/src/navigation/floatingBarScroll.ts) | 保留错峰、45° 旋转和滚动阈值。用 [Material 3 MotionScheme](https://developer.android.com/reference/kotlin/androidx/compose/material3/MotionScheme) 区分位移与透明度。连续开关可[中断弹簧动画](https://developer.android.com/develop/ui/compose/animation/quick-guide)。 |
| 长按和详情 | [预览手势](../../app/expo/src/hooks/useCardContextTransition.ts)、[操作分组](../../app/expo/src/hooks/useCardContextDock.ts) | 保留下拉关闭和三秒确认窗口。先退出删除确认，再收起扩展面板。详情使用 [PredictiveBackHandler](https://developer.android.com/develop/ui/compose/system/predictive-back-progress)，仅完成手势时退出。 |
| 列表横滑 | [historySwipe](../../app/expo/src/components/android/historySwipe.ts) | 水平激活 24 dp，垂直容差 12 dp，激活后位移减半，最大 112 dp。行移过 80 dp 后松手生效，速度不参与判定。复制或删除复用原有宿主接口。 |

回放见[交互验收](../../prototype/android-home/README.md#交互验收)。F1，未命中现有形式化属性，TLC 不适用。关键反例为横滑越界后拖回仍误删、旧复制计时器清掉新反馈、取消返回仍退出。单端隔离模拟器手工验收，复用 Expo 历史、选择与搜索观察点。协议及 Go 状态机无变化。

### 交互验证记录

工作区产物位于 `.artifacts/motion/`，基线为 `bf0ed155de519e86708d592a80a52649089353f7`。原始数据见各目录的 `results.json`。继续使用同一 AVD 和 200 条合成记录，按上面修正后的 35% 起点执行两轮滚动。未重测冷启动和内存。

- 首次快速滚动触发 `Padding must be non-negative`，现场保留在 `padding-first.txt`。改为从限制在 48–64 dp 的高度计算内边距，避免空间弹簧越界。修复后短拖回弹、预览下拉关闭、菜单快速反向、点击遮罩、搜索返回原位置均通过。
- 增量构建遇到 Windows 锁住 R8 输出的 `classes.dex`，改用独立构建目录。最终 `assembleRelease` 和 `testReleaseUnitTest` 通过，4 项测试覆盖弹簧边界、导航阈值、横滑释放和预览关闭。
- `final/home.mp4` 记录了添加菜单、展开预览、多选、详情与底栏，录制包 SHA-256 以 `c03fea86` 开头。已检查全选 50 项、清空、复制首条和删除确认超时。另在同 AVD 的 `-read-only` 临时副本上用该包验证真实左滑删除、长按确认删除和批量删除，两条选中记录均从列表消失。临时副本退出时丢弃写入。
- 上述副本内测试多选横拖时，列表项会被意外反选，见 `final/list-multi.png`。最后增加多选横拖拦截。交付包 `candidate/native.apk` 的 SHA-256 为 `f3cf07ad9523c1725ee93285b3301b9a85a263841f426535b80ff130c56bb719`。该包在同样的横拖前后计数均为 2，见 `final/drag-start.png` 与 `final/drag-end.png`。
- 在手势导航模式下，首次用多段 adb 位移并抬手模拟撤销，系统完成返回，无法证明取消行为。补充显式 CANCEL 保留详情、正常边缘滑动回到列表的观察，见 `final/gesture-again.png` 与 `final/gesture-complete.png`。真机回拉阈值、实际振感、TalkBack 和多语言验收均为 NOT_RUN。

最终包回放见 `candidate/Compose.mp4`。关闭动画后菜单可开关，间隔约 90 ms 的双击出现系统复制反馈。图片筛选与 Meeting 同时生效时为零条，清除筛选后保留关键词并显示 20 条。另检查了 320 dp 宽度的长按菜单和展开面板。交互产物清单和对应源码见 `motion-evidence.zip`。

| 版本与采样目录 | 第一轮卡顿帧 / 总帧 | 第二轮卡顿帧 / 总帧 | 合计 |
|---|---:|---:|---:|
| P0 基线 `before` | 18/954 | 21/956 | 2.04% |
| 修复底栏 `after` | 20/955 | 21/949 | 2.15% |
| 增加退场保护和筛选重置 `final/sample` | 25/955 | 18/958 | 2.25% |
| 交付包 `candidate/sample` | 29/952 | 82/856 | 6.14% |
| 同一交付包停止其他文件操作后 `candidate/isolated` | 23/952 | 26/950 | 2.58% |

交付包的四轮合计 160/3710（4.31%）。首次测量的第二轮为 9.58%，当时宿主文件操作也明显变慢，滑动结束仍在第 47 条附近。该轮保留，原因未确定。交付包使用同一模拟器的临时副本，和初始基线分批采样。现有样本无法排除滚动性能回退，不能据此宣称流畅度提升。`bench affected` 没有匹配的仓库场景。

## 置顶、标签、分词与系统分享

2026-12-30，基线 `5b097a79d82eef3639cfafa02128e79e4af00c2e`，仅改动 [Compose 原型](../../prototype/android-home/README.md#交互验收)。风险 F1，覆盖弹窗交接、前台焦点和当前选区，仅单端 UI，无匹配的形式化属性 ID，不运行 TLC。Go SDK、同步和授权规则不变。归属移动端历史、搜索与选择场景。独占模拟器手动回放，Expo 测试驱动未覆盖原型 Activity。

- 首页按 Expo 的查询方式单独读取一页置顶记录，只有历史版本相同才合并。置顶列表和后续分页按 ID 去重。每次标签更新都带当前记录版本并使用响应中的新版本。置顶测试将第三项移到首位，连续添加两个标签，原生版重启后均保留，切回 Expo 仍能看到置顶项。移除标签再取消置顶后恢复时间顺序。另用独立副本验证搜索标签命中一条，移除后立即归零。跨页重复由单元测试覆盖。
- 分词和逐字模式保留 UTF-16 原文区间，跨越空白或标点时保留段内原文。检查了涂选、手柄、预览、编辑、复制及分享后返回。系统面板显示了修改后的文本、单图、图文混选和两张图片。单图另测保存至相册。未选择接收应用。
- 首次从详情菜单复制纯文本时，弹出菜单仍持有焦点，操作失败，见 `final-plain.png`。改为等待窗口恢复焦点，执行前再检查当前页面、所选记录和会话。修复后详情菜单复制、打开标签和单选菜单分享均通过，见 `release-plain.png`、`release-tags.png`、`release-menu-share.png`。
- 构建与 9 项单元测试通过。无障碍节点中，选中的 5 个字和逐字模式均报告 checked，复制、分享、清除及两种模式能读到名称。真机、TalkBack、系统接收端读取、外部网页访问、多语言和跨设备传输均为 NOT_RUN。

工作区产物在 `.artifacts/home-actions/`。首轮截图来自 `initial-build`，`final-*.png` 来自焦点修复前的 `candidate-build`，焦点修复后的对照截图和 `HomeActions.mp4` 来自 `release` 构建，APK 摘要以 `588ad213` 开头。最后修正分词页连续点按时读取旧选区的问题，选区更新直接读取最新值。320 dp 深色模式下原先三连点只选中两项（`narrow-taps.png`），修正后两次均选中三项（`delivery-taps.png` 和 `delivery-taps2.png`）。窄屏下键盘弹出后编辑区和按钮仍可触达，原有底栏「剪贴板」文字会省略。交付包 `delivery/native.apk` 的 SHA-256 为 `16744a0a3af6b4822f963dafe74f9cdc2aa844222332d8a7f6e6d6cebc446e2b`。证据包 `home-actions.zip` 含源文件、清单、截图、测试结果与测量脚本。

### 同场景截图

沿用首屏像素比较方法和同一 Expo Android 构建，排除系统栏。每个像素的 RGB 三通道分别比较，结果见 `release-pixels.json`。字形、边框、阴影和按钮位置仍有差异。静态画面不能用于判定手势和动画一致。

| 画面 | RGB 完全相同 | 各通道差值均 ≤ 8 |
|---|---:|---:|
| 分词连续选中两个词 | 96.45% | 98.09% |
| 逐字不连续选区，展开编辑 | 94.08% | 95.78% |
| 长按后编辑标签 | 88.27% | 96.25% |
| 链接详情 | 96.71% | 97.17% |

### 首组图文出现时间

增加置顶查询会影响首批内容加载。沿用上面的屏幕采样方法，保留同一批 200 条记录，测量时无置顶。每组先获取稳定参考图，再执行四次冷启动。运行各目录中的 `python -B visible.py native` 前需安装对应 APK、使用指定的隔离模拟器和空白输出目录。单次读屏可能耗时数百毫秒，数据是首次检测到目标的时间。

| 版本与目录 | 样本（ms） | 中位数（ms） |
|---|---|---:|
| 本轮基线 `before` | 2583、2820、3316、2798 | 2809 |
| 焦点修复前 `after` | 3143、2579、2617、2613 | 2615 |
| 焦点修复后 `release` | 3244、2742、3009、3058 | 3033.5 |
| 连点修复后交付包 `delivery` | 3279、3120、4170、4552 | 3724.5 |
| 同副本复测基线 `baseline-repeat` | 3926、3463、3920、2749 | 3691.5 |

焦点修复后中位数比基线高约 8%。前两组在一个临时副本顺序测量，后三组使用同一 AVD 的另一个只读副本。交付包的首次匹配时间变长，紧接着重测基线后，交付包比该组基线高 33 ms（约 0.9%）。两次基线中位数相差 882.5 ms。样本范围重叠，无法排除回退或把差异归因于单一改动。上文 Expo 的历史中位数为 3319.5 ms，本轮未重新测量 Expo 或滚动性能。`bench affected` 未匹配原型场景。
