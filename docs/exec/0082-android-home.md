# 原生 Android 首页 P0 实验

2026-12-30，基线 `517b4e850c29989c997b96d0e45f59061773d92b`，候选为该基线加本工作区的 [Compose 原型](../../app/android/README.md)。仅隔离实验，不改变产品行为。架构见[移动端总览](../architecture/overview.md#expo-mobile-client-and-in-process-engine)。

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
- 原型通过私有 provider 在服务进程调用 Go，依次提交 160 条合成文本和 40 张 480 × 350 PNG。所有提交指定 `local_only=true`，显式释放租约。按[构建说明](../../app/android/README.md)生成数据后不清除应用目录，轮换安装同签名测试包。测量顺序为 Expo、原型。每次安装后冷启动预热一次，不计入统计。
- 用 `adb -s "$SERIAL" shell am force-stop app.uniclipboard.android.dev` 停止两个进程，等待 900 ms，以 `am start -W -n` 启动对应 Activity。确认 `LaunchState: COLD`，记录 TotalTime。5 秒后按 PID 读取 `dumpsys meminfo` 中的 TOTAL PSS，逐轮相加 UI 与 :sync，按 1024 KiB 换算 MiB。各取 5 轮中位数。此处不扣除 SwapPSS，不适用后台常驻门槛。
- 另测图文出现时间。每个包单独稳定 5 秒后采集参考帧。强停 1 秒再启动，从发起 adb 调用开始持续读取原始 screencap，记录首张匹配图文的帧返回时刻，共 4 次。按 4 像素网格采样首条深色字符与右侧缩略图的彩色区域，与各自参考帧的 RGB 平均绝对差小于 9 视为匹配。轮询存在截屏传输和调度开销，仅反映图文可见，不能推断点击响应时间。
- 滚动沿用 [history-scroll](https://github.com/UniClipboard/UniClipboard/blob/6d16b5ba05db667b678d1a09c574599b29850828/app/expo/e2e/perf/flows/history-scroll.mjs) 的方向、次数与等待。因 P0 没有 Expo 演示 ID，用 adb 输入手势。首次按原脚本从 25% 高度下滑时，P0 的起点落在筛选栏，第二轮结束时仍显示第 200 条。原始两轮 Expo 24/935、24/1031，P0 16/828、16/718。保留在 `*-series`，排除该组比较。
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
| 点击、双击、长按 | ClipboardCard（原版本）、[useDoubleTap](https://github.com/UniClipboard/UniClipboard/blob/c3158237900225c2d9190f1fb98699aff2da57b7/app/expo/src/hooks/useDoubleTap.ts) | 用 [combinedClickable](https://developer.android.com/develop/ui/compose/touch-input/pointer-input/tap-and-press) 处理波纹、长按和双击。服从系统手势超时，未写死 Expo 的 350 ms。多选切到复选语义，单击立即生效。 |
| 复制 | [useCopyFeedback](https://github.com/UniClipboard/UniClipboard/blob/c3158237900225c2d9190f1fb98699aff2da57b7/app/expo/src/hooks/useCopyFeedback.ts) | 成功后才显示标记。默认 1.2 秒，再次复制重置计时。遵循无障碍超时设置。 |
| 添加菜单与底栏 | 添加按钮（原版本）、[滚动判定](https://github.com/UniClipboard/UniClipboard/blob/c3158237900225c2d9190f1fb98699aff2da57b7/app/expo/src/navigation/floatingBarScroll.ts) | 保留错峰、45° 旋转和滚动阈值。用 [Material 3 MotionScheme](https://developer.android.com/reference/kotlin/androidx/compose/material3/MotionScheme) 区分位移与透明度。连续开关可[中断弹簧动画](https://developer.android.com/develop/ui/compose/animation/quick-guide)。 |
| 长按和详情 | [预览手势](https://github.com/UniClipboard/UniClipboard/blob/c3158237900225c2d9190f1fb98699aff2da57b7/app/expo/src/hooks/useCardContextTransition.ts)、[操作分组](https://github.com/UniClipboard/UniClipboard/blob/c3158237900225c2d9190f1fb98699aff2da57b7/app/expo/src/hooks/useCardContextDock.ts) | 保留下拉关闭和三秒确认窗口。先退出删除确认，再收起扩展面板。详情使用 [PredictiveBackHandler](https://developer.android.com/develop/ui/compose/system/predictive-back-progress)，仅完成手势时退出。 |
| 列表横滑 | historySwipe（原版本） | 水平激活 24 dp，垂直容差 12 dp，激活后位移减半，最大 112 dp。行移过 80 dp 后松手生效，速度不参与判定。复制或删除复用原有宿主接口。 |

回放见[交互验收](../../app/android/README.md#交互验收)。F1，未命中现有形式化属性，TLC 不适用。关键反例为横滑越界后拖回仍误删、旧复制计时器清掉新反馈、取消返回仍退出。单端隔离模拟器手工验收，复用 Expo 历史、选择与搜索观察点。协议及 Go 状态机无变化。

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

2026-12-30，基线 `5b097a79d82eef3639cfafa02128e79e4af00c2e`，仅改动 [Compose 原型](../../app/android/README.md#交互验收)。风险 F1，覆盖弹窗交接、前台焦点和当前选区，仅单端 UI，无匹配的形式化属性 ID，不运行 TLC。Go SDK、同步和授权规则不变。归属移动端历史、搜索与选择场景。独占模拟器手动回放，Expo 测试驱动未覆盖原型 Activity。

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

## 拍照、文件、剪贴板与设备发送

2026-12-31，提交基线 `0b3bd787d86f0218a1a5e86e761657df275812d7`。工作区交付 APK 的 SHA-256 为 `f2ae659cbce1432f54bcd8a3566fed157f570473cadd246f400c2a1815a9efac`。源码和产物摘要在 `.artifacts/send/manifest.json`，交互录像为 `ImportAndSend.mp4`。复测见[原型说明第 10–12 步](../../app/android/README.md#交互验收)。

### 行为与验收边界

单端交互风险 F1，未匹配现有形式化属性 ID。新增代码只管理本地选择、面板交接、调用现有宿主和显示回执，未修改 Go 的持久提交、传输、配对或撤销规则。跳过 TLC。选择器返回后等待 Activity 恢复及 Engine 进入 active，已失效的草稿不能提交文件。历史发送按接收方分别使用宿主会话，关闭面板后首页继续跟踪已提交操作。空目标不能触发历史群发。仅 remote_received 显示已发送。

| 观察层 | 方法与结果 |
|---|---|
| Android 15 模拟器 | 复用移动端历史、搜索与手动发送观察点，原型 Activity 使用 adb 手动回放。系统相机确认、相册选择、文档导入及显式读取合成剪贴板均写入首页。文件和相机取消后首项不变。文件详情和分词选区均可进入发送面板，无目标时草稿保存到本地。已检查 320 dp 键盘弹出和从文档选择取消后草稿保留。 |
| 布局专项 | `fixture-*.png` 来自单独的模拟设备列表构建，关闭实际提交。观察到三张设备卡片，直连和中转各一台可用，另一台离线。长按后再点第二台，计数从 1 变为 2。该组在最终调整选中文字对比度之前采集。交付包不含此列表。 |
| 单元测试 | Release 构建与 14 项测试通过，包括目标失效、空目标、群发范围、回执区分、文件类型和像素头像。 |
| 双 Engine，E1 | 复用[场景目录](../../e2e/CASES.md)中的本地双 Engine 测试和设备选择回归，以下 4 项均通过。Windows 当前没有可用的 C 编译器，未开启 race。 |
| Android 发送至第二端 | NOT_RUN。没有已获批准的配对目标。真机、真实接收端回执、传输中取消和退后台交接、TalkBack、多语言及大文件传输仍待验收。原型仍无设备管理页面。进行中的操作可由右下角按钮恢复发送面板，尚未完整复刻 Expo 的独立传输详情浮层。 |

```sh
go test ./engine -count=1 -v -run '^(TestShareIntentReceive|TestCommitContentDeviceSelectionAndHistoryResend|TestClipboardEchoE2E|TestReceiveBetweenEngines)$' -artifacts -outputdir "$PWD/.artifacts/send"
```

首次从系统文件选择和拍照返回时分别显示导入失败，见 `doc-import.png` 与 `camera-result.png`。旧实现只等待 Activity 恢复，宿主另行异步恢复 Engine。加上运行状态检查后，文件和拍照在修复构建及交付包均成功，保留首轮失败记录。没有记录原始正文、URI 或异常详情，未独立证实失败时的确切运行状态。

### 同机测量

沿用上述像素比较方法，源图为 `expo-*.png` 与 `delivery-*.png`。表内保留文字、时间、阴影和遮罩差异。添加菜单的背景抽样分别为 RGB (171,169,174) 与 (170,168,173)，两端遮罩透明度均为 32%。详情卡片高度与字形仍有差异。

| 场景 | RGB 完全相同 | 各通道差值均 ≤ 8 |
|---|---:|---:|
| 添加菜单 | 12.26% | 97.15% |
| 文档详情 | 93.10% | 96.36% |
| 历史发送 | 96.62% | 97.65% |
| 选区草稿 | 94.34% | 95.65% |

`bench affected` 没有匹配原型路径。复用前次启动脚本，跳过滚动，两个原生版本轮换安装至同一份 200 条记录的只读 AVD 副本，先预热一次，再分别冷启动三次。原始记录见 `before/sample/results.json` 与 `after/sample/results.json`。首帧取 am start -W 的 TotalTime，总 PSS 为启动 5 秒后 UI 与 :sync 的合计。

| 构建 | 首帧样本（ms） | 中位数（ms） | 总 PSS 中位数（MiB） |
|---|---|---:|---:|
| 本轮基线 | 487、578、524 | 524 | 89.97 |
| 交付包 | 498、559、599 | 559 | 89.90 |

交付包增加 73,620 字节。样本少且启动时间范围重叠，无法断言首帧性能变化。本轮未复测 Expo 启动、滚动或传输吞吐量。

## 2026-12-31 原生首页五阶段复核

基线为 `0b3bd787d86f0218a1a5e86e761657df275812d7` 加上工作区已有的目录迁移。仅在全新 Android 15 x86_64 模拟器中复用 200 条合成记录。变更限于原生实验及共享宿主中对 Android 12 的 AttributionSource 调用加版本检查。正式 Android 构建入口仍为 Expo。

1. 将回执状态与翻译分开。多选时禁用不接受目标参数的剪贴板读取，文件必须有目标。最后一台设备消失时保留多选模式。历史重发按设备取消，草稿发送按批次取消。修改草稿会清除旧回执，附件回执不会把未发送的文字标为完成。滑动松手按抬起位置判定。
2. 首页 ViewModel 持有前台会话、分页结果、查询和发送操作。配置变化继续使用原有页面和草稿。首页和历史卡片可独立传入状态和操作，主列表和搜索分别保存滚动位置。
3. 固定 Java 和 Kotlin 编译工具链为 17，增加 Compose 测试入口。构建时从 Expo 锁定的字体映射生成图标索引。共享宿主需要的后台服务在实验包里禁用且不导出，通知权限只声明，不发起授权。
4. 预览缓存以记录 ID 和版本为键，容量上限 8 MiB。最多同时运行两个预览任务，避开前台串行任务队列。长文本在后台分词，每 64 个词元分一组按需布局，离屏组销毁时释放坐标。
5. 四套语言资源的 185 个键和格式参数一致。补充焦点和选择语义，处理横向安全区域、大字号与软键盘。来源筛选明确区分本机、迁移和外部来源，远端记录使用独立标签。压缩包筛选带文件扩展名约束。

### 验收范围

风险 F1，未匹配形式化属性 ID，跳过 TLC。复用已有 SDK 的目标校验、取消和回执语义。没有改变持久化、重试、配对、撤销或传输协议。沿用移动历史、搜索和选区观察点。Expo 驱动无法启动原生实验 Activity，单端回放见[原生回归测试](../../app/android/README.md#原生回归测试)和[交互验收](../../app/android/README.md#交互验收)。

- Debug 和缩减后的 release 构建成功，18 个 JVM 测试及 7 个 Compose 组件测试通过。Lint 为 0 错误、56 条警告，包括现有 AAR 的 16 KiB 对齐提示。组件测试不覆盖实际设备传输。
- Engine 的 TestShareIntentReceive、TestCommitContentDeviceSelectionAndHistoryResend、TestClipboardEchoE2E、TestReceiveBetweenEngines 均通过。
- 首轮组件测试暴露重复字符定位和触摸模式下 Tab 焦点两处问题。使用唯一首尾字定位，显式进入键盘输入模式后重测。首次横屏键盘挤压发送区域，修复为短窗口中左右排列，并增加 116 dp 高度的回归用例。
- NOT_RUN 包括真实双端回执和取消、真机、TalkBack 朗读。没有已获批准的配对目标，独占模拟器没有安装 TalkBack。未使用个人历史或个人设备。
- 本地证据保留在 `.artifacts/android-five/`，包括首轮 `ui-1.txt` 和 `landscape-ime.png`、最终 `ui-verified.txt`、`verified.log`、`lint-verified.txt`、`go.log`、`sources.sha256` 和 `builds.csv`。

### 性能复测

`bench affected` 无匹配的原生实验场景，按前次方法用 release 包在同一专用模拟器上复测。分辨率 1080 × 2340，密度 440 dpi，中文，默认字号。每次安装先预热一次，再强停后用 `am start -W` 读取冷启动 TotalTime，5 秒后只统计首页进程 PSS，不包含 `:sync`。本轮 PSS 与前面的双进程总量不可直接比较。

首轮基线和候选包各 3 次，冷启动中位数分别为 523 和 725 ms。修正字符串资源命名和一处英语文案后，以基线、交付包的顺序交替 3 轮，每次安装测 2 次，详见 `alternating.csv`。首轮差异未稳定复现，不能据此宣称性能改善。

| 构建 | 冷启动样本（ms） | 中位数（ms） | 首页 PSS 中位数（KiB） |
|---|---|---:|---:|
| 迁移时原生包 | 518、753、743、671、601、489 | 636 | 36,732.5 |
| 本轮交付包 | 592、584、560、535、558、529 | 559 | 36,688 |

同一脚本先上滑 6 次再下滑 6 次，`gfxinfo` 异常帧为基线 23/912（2.52%）、首轮候选 23/904（2.54%）、最终包 25/912（2.74%）。各一次滚动序列，差异只有数帧。交付 APK 为 22,925,268 字节，比基线多 141,922 字节。没有测量传输吞吐量。

### 单端界面回放

- 手机从两列旋转到四列后，原第 42 条记录仍在第一行。俄语、320 dp 宽、1.35 倍字号下选中全部文字进入草稿，横屏键盘打开后编辑区和主操作均可见。切换到 853 dp 宽和巴西葡萄牙语后草稿仍在。见 `before-rotate.png`、`after-rotate.png`、`final-picker.png`、`final-landscape.png`、`final-tablet.png`。
- 首次从系统文件选择器返回后连续输入与返回，只截取到已关闭的面板，无法判断取消后的状态。分步复测，取消文件选择后草稿原样保留，编辑并保存一条合成文本后，首页新增一条记录，唯一词搜索命中一条。调整到英文手机布局后查询仍在，Tab 聚焦清除键。见 `tablet-return.png`、`tablet-history.png`、`tablet-search.png`、`final-search-en.png`。

## 2026-12-31 Android 16 KiB 页大小复测

基于 `0b3bd787d86f0218a1a5e86e761657df275812d7` 和当前工作区。此次仅调整 Android 绑定构建和运行时页大小探测，F0，无对应属性 ID，跳过 TLC。沿用移动历史 E3 的单端观察点，按[原生 Release 复测步骤](../../app/android/README.md#4-kib-和-16-kib-验收)在两个独占 Android 15 x86_64 模拟器执行。Expo 驱动无法启动原生实验 Activity。

### 故障与定位

- 解决上轮 56 条 Lint 警告并修复 ELF 对齐后，16 KiB 系统上不可调试的测试包仍在读取 Engine 状态时崩溃，写入样本时也出现 `found pointer to free object`。首次堆栈保留在 `.artifacts/android-lint/first-crash-stack.txt` 和 `sample-crash-stack.txt`。
- Go 1.27.4 共享库启动时读不到辅助向量，退回 `mincore`。16 KiB 模拟器允许 4096 和 8192 字节偏移，Go 因此选中 4096。独立匿名内存实验显示，丢弃前 8 KiB 时，16 KiB 模拟器连同后 8 KiB 的标记一起清零，4 KiB 模拟器保留后半段。Go 回收内存时可能误丢同一系统页中的活对象。
- 仅在 Android x86_64 的回退探测中用 `madvise(MADV_NORMAL)` 复核偏移。修复后诊断包分别得到 4096 和 16384。构建时使用临时 overlay，自动下载的 Go 工具链位于模块缓存内，需要临时 GOROOT 路径才能应用 overlay。原工具链保持不变。最终 Release 和 Debug 库均已移除诊断代码。

### 复测结果

两台模拟器使用同一个测试签名的原生 Release APK，SHA-256 为 `c1139095facb8f6fea71c05ce46710ac225f4f77d071a303dd1628d39bc4f673`。每台分别生成 200 条合成历史，搜索 `Meeting` 命中 20 条。各强停再冷启动 5 次，历史均可读。前后台恢复、文本和图片详情、连续翻页到编号 199 后，`:sync` 进程号保持稳定，未发现应用崩溃或 Go 内存错误。

| 系统页大小 | 冷启动 TotalTime（ms） | 中位数（ms） | 翻页后 :sync PSS（KiB） |
|---|---|---:|---:|
| 4 KiB | 872、1004、1082、953、1017 | 1004 | 59,098 |
| 16 KiB | 991、969、1197、885、683 | 969 | 58,884 |

两台模拟器同时运行，系统镜像不同。数据仅用于确认启动和负载后的进程状态。此前的性能对比使用不同测量条件。

- 两种 APK 均通过 16 KiB ZIP 对齐检查，三种 ABI 的 Go JNI 库各有 4 个符合 16 KiB 对齐的加载段。旧 AAR 被校验脚本拒绝。Debug 和 Release Lint 均无问题，18 个 Release JVM 测试通过。
- 两台模拟器各通过 7 个 Compose 测试。16 KiB 模拟器第一次执行组件测试前，系统进程 `system_server` 在 `libart.so` 的 `AppOpsService` 调用路径发生 SIGSEGV，测试进程收到 `DeadSystemException`。系统恢复后使用同一 Debug 包复测一次通过。系统崩溃的深层原因未查明。两边重新安装原 Release 包后都能打开历史。
- 本轮本地证据保留在 `.artifacts/android-pages/`，包括 `syscalls-*.txt`、`probe-release-*.txt`、`probe-corrected-*.txt`、`cold-*.jsonl`、`release-*.json`、`bottom-*.png`、`tests-*.txt`、`system-stack-16.txt` 和 `recheck-final-*.png`。真机和 ARM 运行验证为 NOT_RUN，ARM 仅验证构建与 ELF 对齐。


## 2026-12-31 原生首页单向数据流重构

基线为 `0b3bd787d86f0218a1a5e86e761657df275812d7` 加重构前工作树，重构前源码保留在本地 `.artifacts/android-udf/before.zip`。F1，仅涉及本地屏幕状态机，未匹配形式化属性 ID，跳过 TLC。搜索 A 切换后再打开同一条件时，第一次请求的结果不能覆盖新的分页状态。未改动 Go、Binder 契约、授权、发送会话取消或回执协议。

### 逐项验收

| 节点 | 验收方式与结果 |
|---|---|
| HomeActivity | 原 537 行文件缩为 50 行，仅设置主题、创建 Route 并转发生命周期与焦点 |
| HomeRoute | 43 行，绑定 ViewModel、发送协调器、选择器、焦点与一次性系统启动请求 |
| HomeViewModel | 处理 HomeAction 和前台任务，配置变化后搜索、多选和发送草稿保持 |
| HistoryRepository | 对比原始源码，保留数据访问、缓存和剪贴板实现。分页移到 HistoryPager |
| SearchState | 搜索切换不覆盖主列表，过期结果、重复请求、续页与刷新失败重试有 JVM 测试 |
| SelectionState | 测试空选择与退出的区别、按显示顺序取选中项，实测选中两条后旋转仍为两条 |
| SendCoordinator | 由 ViewModel 持有，Route 按面板生命周期订阅。实测无设备状态、编辑与旋转、取消文件选择和本地保存 |
| HomeContent | 可仅用状态和回调渲染。测试搜索和添加只发事件，输入状态不变 |
| HomeHeader | 回放搜索焦点、Tab 清空、退出搜索及多选状态 |
| HistoryCollection | 只发分页和预览事件，测试续页触发与列表末尾停止，实测第 200 条可见 |
| NavigationBar | 回放添加按钮、滚动收起与多选底栏切换 |
| HomeOverlays | 回放长按、文本和图片详情、分词、标签编辑、置顶、取消置顶、复制及删除新建的合成记录 |

### 回放与证据

- E3，REUSE 移动历史、搜索与选择观察点。原生实验入口使用 [Release 单端步骤](../../app/android/README.md#4-kib-和-16-kib-验收)和[状态回归](../../app/android/README.md#状态与事件回归)。Expo 自动化入口不适用。负向检查覆盖旧请求不能替换新页、文件取消不提交及未选目标时禁止读取剪贴板。
- 本地证据位于 `.artifacts/android-udf/`。Release APK SHA-256 为 `f88d1174ad3b98d9d8626502686fd6a14ceb23038dc0cfdc838152f34ac1c9e0`。AAR、旧包及新包的 x86_64 Go JNI 库哈希一致，均无诊断探针。ELF、两个 APK 的 ZIP 对齐和两种 Lint 通过，24 个 JVM 测试及两个页大小分别 9 个 Compose 测试通过。见 `binaries.txt`、`architecture-check.txt`、`candidate.log`、`tests-4.txt` 和 `tests-16.txt`。
- 两台专用 Android 15 x86_64 模拟器均写入 200 条合成样本，确认输入法提交后搜索 Meeting 命中 20 条，打开图文详情并连续翻到编号 199。4 KiB 连续五次冷启动、历史回读及前后台恢复均通过。4 KiB 还完成了上表的扩展交互，见 `selection-rotated-4.png`、`draft-rotate-4.png`、`file-return-4.png`、`tag-added-4.png` 和 `deleted-4.png`。
- 首台 16 KiB 模拟器首次启动时系统低内存回收了应用和服务，返回前台重新连接后完成上述样本回放。第一次冷启动检查时系统进程 ActivityManager 在 AppOpsUidStateTrackerImpl 中抛出数组越界异常，系统重启打断检查。保留 `lmk-16.txt`、`first-exit-16.txt`、`system-cold-16.txt` 和 `cold-error-16.png`。系统恢复后使用同一 APK 完成五次冷启动和前后台恢复，见 `cold-after-system-restart-16.jsonl`。系统异常的深层原因未查明，未出现原 Go 内存错误。
- `bench affected` 无匹配原生场景。手工记录冷启动 TotalTime 中位数为 4 KiB 605 ms 和 16 KiB 系统恢复后 733 ms。两台模拟器并行滚动 18 次，异常帧为 75/823 和 68/804。工作负载与旧基线不同，不据此判断性能升降。
- 独立复测采用新建的 4 GiB 内存、16 KiB 系统页 Android 15 模拟器，单独运行并等待首次系统初始化完成。安装同一不可调试 APK，生成 200 条样本，搜索命中 20 条，图文详情和连续翻页至编号 199 均通过。此段操作前后 `:sync` 进程号相同。随后五次冷启动均读到历史，中位数 508 ms，前后台恢复通过。系统进程稳定，无应用低内存回收、崩溃和 Go 内存错误。系统分享面板打开后取消，列表、下拉刷新与紧凑列表均显示历史。见 `solo-result.json`、`solo-cold-16.jsonl`、`solo-exit.txt`、`solo-share-sheet-16.png` 和 `solo-compact-16.png`。此轮改变了内存配置和系统启动时机，不能单独归因于内存大小。
- NOT_RUN 包括 ARM 和真机、真实配对双端发送和取消、TalkBack 朗读。没有使用个人设备或真实历史。

## 2026-12-31 设备页与设置两级导航

基线 `0b3bd787d86f0218a1a5e86e761657df275812d7` 加工作区 Android 原型。F1 未建模，无现有属性 ID。只调整宿主显示和请求归属，保持现有公开契约、同步策略语义、配对审批和前台限制。复用移动端历史、设置的单端 E3 手工验收，按 [README](../../app/android/README.md#设备和设置回放) 回放。Expo 自动化依赖其自身运行时，原生工程由 Compose 仪器测试覆盖。证据在本地 `.artifacts/android-sections/`。

- 设备和设置复用同一个前台 Binder，切页后取消读取并拒绝过期结果。设置用完整快照和期望版本提交，连接授权与设备备注各自校验版本。仅提供配对说明。登录、遥测开关和后台自动读写不在实验范围。
- APK 摘要为 `d3040f75c57b3cf6c45ab71617988a481df8ac715a9c8c6fcb7f5bc3ce6bd68a`。Debug 和 Release 的 Lint 均无问题，两个 APK 的 ZIP 检查通过。x86_64 Go 库的 4 个加载段均满足 16 KiB 对齐。28 个 Release JVM 测试通过。见 `locale.log`、`elf.txt` 和 `release/`。基准选择器未匹配本模块，保留两组启动观测，不推断性能提升。
- Android 15 x86_64，4096 字节页。200 条样本、文本和图片详情、滚动至编号 199、切换到设备页再回到 199 均通过，服务进程号保持 2433。首次注入按键后搜索框仍空白（`search-4.png`），重新点输入框并提交 `Meeting` 后命中 20 条（`search-ready-4.png`）。没有确认首次输入未进入文本框的原因。5 次冷启动均读到历史，中位数 583 ms，恢复前台后服务进程未变。见 `cold-4.jsonl`、`flow-4.txt` 和 `runtime-4.json`。
- 4 KiB 设置页修改置顶排除项，强停后回读再还原。两组截图逐字节相同（`write-4.png` 与 `persistent-4.png`，`history-settings-4.png` 与 `restored-4.png`）。切换深色主题和俄语后检查 320 dp 宽的设备和设置首页，见 `narrow-devices-4.png`、`narrow-4.png`。Debug 仪器测试 12 项通过，见 `tests-4.txt`。
- Android 15 x86_64，16384 字节页。相同 Release，200 条合成记录，文本与图片详情、翻页至编号 199 并切换设备页返回通过，服务进程号保持 5949。5 次冷启动均读到历史，中位数 494 ms，恢复前台后服务进程未变。见 `cold-16.jsonl` 与 `flow-16.txt`。
- 16 KiB 首次注入也未写入文字，点击文本区域后正常。冷启动检查后再次点击搜索图标中心，以 UI 层级确认文本框自动聚焦后直接输入，键盘显示及隐藏时均有 20 条结果。见 `search-16.png`、`search-ready-16.png`、`focus-16.txt` 与 `auto-*-16.png`。复测未复现手工输入故障，仍无法确认首次按键未生效的原因。两种页大小均保留首次截图。
- 16 KiB 修改并还原同一设置，强停前后对应截图只在系统状态栏有差异。见 `history-settings-16.png`、`write-16.png`、`persistent-16.png` 和 `restored-16.png`。
- 16 KiB Debug 仪器测试 12 项通过，见 `tests-16.txt`。16 KiB Release 从设置一级页依次进入 11 个二级页面并返回，逐页检查真实数据与入口。诊断页显示 16 KiB。取消清理预览前后用量一致，返回首页仍有历史和图片，见 `settings-16.txt`、`diagnostics-16.png`、`confirm-16.png`、`cancelled-16.png` 和 `after-settings-16.png`。两台模拟器的应用崩溃与 Go 运行时错误筛查均为零，见 `runtime-4.json`、`runtime-16.json`。
- NOT_RUN 包括 ARM、Android 13 以下的语言切换、真机、TalkBack、账号登录、真实配对和双端传输。已信任设备与待批准设备的显示、版本冲突和未授权路径使用合成快照，无真实设备授权变更。

## 原生 Android 独立构建与宿主接管

起点 `0b3bd787d86f0218a1a5e86e761657df275812d7` 加未提交的首页、设备、设置和宿主改动。目标是移除 Expo Android。正式发布与旧测试入口在等价验证前仍保留。先抽离同一份 Kotlin 宿主、Gradle、图标和 AAR，再接入 Android 事件、权限、后台和配对操作。保留 P0 的隔离验收构建。

- F2，涉及 `photo-delivery` 和 `lan-images`。沿用宿主自动写入前的焦点、当前剪贴板版本、共享会话和接收状态检查。前台回调不能授权后台操作。
- F3，涉及 `lan-invite` 的 NoStaleApproval、MutualApproval。只使用既有 Engine API。过期的设备版本或授权路径不能生效，配对码及扫码均不能替代用户核对指纹后确认。不得把已发起显示为已连接。独立评审与真实双端验收尚未完成。
- E3 单端复用原生 README 和 Compose 仪器测试。原图 Shizuku 用例沿用原有 Python 驱动和 Android 夹具，仅调整证据输入路径。双端和系统授权用例需要独占的已授权测试环境。

### 2026-12-31 独立 Android 构建与双页大小回放

本地证据位于 `.artifacts/android-native/`。所有操作仅对独占且关闭宿主剪贴板共享的 Android 15 x86_64 模拟器执行。开发包名与签名相同，先装 Lab 再覆盖为 Dev。此结果不覆盖正式 Expo 升级。

- lab 缩减版 SHA-256 为 `8dcf20f1db3919d49bc1afeb66bc2ad00dc8f11d2b234ead69da2af6010dac58`。
- 首轮 Dev 缩减版（筛选 ABI 前）SHA-256 为 `4b63f993e904708c6ee5c1cc745790f2d612894da50e204b45c39df3aeee8b10`。
- 两个构建均通过 30 个 Release JVM 测试、Debug 和 Release Lint、两个 APK 的 ZIP 对齐检查。Dev 仪器测试在两种页大小上分别通过 14 项。未匹配现成的基准场景，使用相同样本观察启动时间，结果仅供本次验证。
- 4 KiB 生成 200 条，搜索 Meeting 命中 20 条。文本与图片详情、分页至编号 199、切换到设备页后返回原位置均通过。覆盖安装后 5 次冷启动读到历史，中位数 615 ms，前后台恢复后服务进程保持。见 `cold-4.jsonl`、`runtime-4.json` 和 `tests-4.txt`。
- 16 KiB 生成 200 条，搜索 Meeting 命中 20 条。文本与图片详情、分页至编号 199、切换到设备页后返回原位置均通过。覆盖安装后 5 次冷启动读到历史，中位数 614 ms，前后台恢复后服务进程保持。见 `cold-16.jsonl`、`runtime-16.json` 和 `tests-16.txt`。
- 16 KiB 首次长按后的截图仍为空，首次历史断言失败。保留 `seed-16.png`。确认服务 PID 未变且仍是空历史后，在图标中心延长按压，出现加载动画后读到样本。未定位首次手势未生效的原因。见 `generating-16.png`、`seed-verified-16.png`。
- 4 KiB 自动读取的开关可重启回读并恢复关闭，未授权通知时开启后台服务会跳转系统设置，未授权返回仍关闭。16 KiB 拒绝相机权限回到设备页。未签发或保存真实配对码。开发包与实验包未观察到应用崩溃和 Go 运行时错误。
- 默认 Java 25 上 TLC 在两个模型穷举结束时抛出除零异常，首次日志 `formal.log`。切换到 Java 17 通过 TLC，协议测试因 Go 竞态检查缺少 C 编译器退出，见 `formal17.log`。Java 17 加本机 UCRT64 GCC 后运行 `go run ./tools/formalcheck dev --risk F3 --base 0b3bd787d86f0218a1a5e86e761657df275812d7` 返回成功，见 `formal-gcc.log`。六个域本地门禁通过，LAN 邀请的 150 个模型用例、125 条轨迹重放、15 个本地协议用例通过。12 个双引擎和 25 个设备场景 NOT_RUN，矩阵 complete 为 false。
- 未做真实设备配对、授权和撤销、跨端自动写入、重启常驻、发布签名、正式渠道升级、ARM 运行测试或独立协议复核。保留正式 Expo 入口及原有 E2E，不能据此切换发布。

### 2026-12-31 独立构建和后台恢复复核

在没有 Expo 和 Node 工程的单独目录用 Windows Gradle Wrapper 离线构建。核对 111 个源码、资源与构建输入和工作树一致。AAR 由仓库绑定脚本构建，包含 arm64-v8a、armeabi-v7a 和 x86_64，每个 Go 库的 4 个 ELF 加载段满足 16 KiB 对齐。按 Engine 库筛选 ABI，避免 x86 等仅有图形库的架构进入包。详见 `.artifacts/android-native/multi-elf.txt`、`recovery/apk-abi.json` 和 `standalone-boot.log`。

- 最终 Dev 使用开发签名，Release APK 的 SHA-256 为 `beaaebe32f2275095b7f824c0916a3d7e758fd057325df7c40028fe6bb653990`。独立 Dev 和 Lab 各通过 33 个 JVM 测试及 Debug、Release Lint。新增恢复条件测试覆盖非系统广播、关闭、主动停止、暂停、策略停用及通知授权。沿用既有恢复决策，未引入新持久状态。受影响的 photo-delivery 模型复核 9 项通过，见 `formal-recovery.log`。
- 关闭后台同步时，在两种页大小的模拟器覆盖安装、重启系统，确认恢复接收器已注册，未发现运行中的后台同步服务。见 `recovery/update-*.txt` 和 `recovery/boot-*.txt`。未授予通知权限，启用后的正向恢复 NOT_RUN。
- 两台系统重启后的首次启动，固定等待 2 秒后只读到导航栏，历史断言失败。保留 `recovery-cold-*.jsonl`、`recovery/first-*.xml` 和 `recovery-first-*.png`，稍后在同一服务 PID 下观察到合成历史，无崩溃。尚未量出这次内容就绪的确切延迟。复测记录首次探测并限制后续等待，两端各 5 次均首次探测成功，前后台恢复稳定。4 KiB 和 16 KiB 的 am start -W 中位数分别为 865 ms 和 683 ms，不表示内容就绪时间。见 `boot-check-*.jsonl` 和 `boot-check-runtime-*.json`。
- Expo 旧适配层首次离线 Debug 编译缺少 React Native 缓存，在线补齐。后续在 Windows 联合编译出现 EngineBridgeConnection 未解析，自动应用同一份 Windows AIDL 处理脚本后，离线 Debug 和 Release 的 Kotlin、Java 编译均通过。见 `legacy-boot.log` 与 `legacy-boot-aidl.log`。未验证整个 Expo 正式包。
- 最终仪器测试在 4 KiB 通过 14 项。16 KiB 首轮在短窗口滚动后断言失败，测试 Activity 于系统动态主题更新后发生重建，Compose 测试树丢失。保留 `recovery/tests-16.txt`、`recovery/test-lifecycle-16.txt`、`recovery/test-theme-16.txt`。系统主题稳定后使用同一测试包重放，14 项全部通过，见 `recovery/tests-replay-16.txt`。未改动断言。


### 2026-12-31 系统分享、账号和授权设置

基线 `0b3bd787d86f0218a1a5e86e761657df275812d7`，包含本地未提交的独立宿主改动。证据目录 `.artifacts/android-share/`。本轮只使用禁用电脑剪贴板共享的两台独占 Android 15 模拟器及前一轮的合成历史。没有使用真实账号、敏感授权或真实设备。

- F2，分享会话必须先于前台剪贴板自动操作，关闭旧面板不能投递给旧收件人，暂存目录标识沿用原 Go 幂等键。F3，账号回调遵守一次性、地址、状态及过期检查，沿用 cloud-refresh 的会话隔离与旧结果拒绝规则。沿用已有审批与撤销约束。形式化检查见 `formal.log` 和 `formal-cloud.log`，六域本地 machine_pass，未覆盖 Android 窗口生命周期本身。邀请矩阵中 12 个双引擎及 25 个真实设备场景 NOT_RUN。未独立复核。
- 以现有移动端 live-history 的合成文本和 PNG 夹具做单端回放。冷启动分享、运行中替换、无设备、取消后保留原图与文本均已观察。最终 4 KiB 包在账号页接收同一个 Intent 的文本与 PNG，依次关闭两个面板后均保留。见 `batch-4.png`、`batch-next-4.png` 和 `batch-kept-4.png`。多文件来源的 ACTION_SEND_MULTIPLE、发送到已配对目标及接收端自动应用 NOT_RUN。
- 4 KiB 拒绝短信授权后保持关闭，16 KiB 未安装 Shizuku 时引导设置并切回轮询。初次 Lint 发现短信权限隐含要求电话硬件及广播校验位于辅助函数，已将硬件标记为可选并把校验移至两个接收入口。未授予短信、悬浮窗、日志或 Shizuku 权限，未开启诊断上传。Go 绑定层的受控账号登录、中转和登出竞态测试见 `binding-tests.log`。真实浏览器授权与云端账号操作 NOT_RUN。
- 隔离目录比对 120 个构建输入后离线构建，三架构 Dev 缩减 APK SHA-256 为 `73bccba20f7980a8c375b5e740a2b64e65f87886cb424dd0706a4d360f606171`。开发签名及 16 KiB ZIP 对齐检查通过。独立 Dev 和 Lab 各通过 36 个 JVM 测试及 Debug、Release Lint。旧 Expo 适配层 Debug 和 Release 的 Java、Kotlin 编译通过。未构建正式渠道包。现有 bench 无匹配任务。两端各 5 次冷启动均能读取分享历史，am start -W 中位数分别为 928 ms 和 466 ms，前后台恢复后服务 PID 保持。见 `boot-check-4.jsonl` 和 `boot-check-16.jsonl`。不用于跨设备性能比较。
- 4 KiB 通过 17 项仪器测试。16 KiB 早期构建通过 17 项，最终隔离构建首次运行在 tabsOpenDevicesAndEverySettingsDetail 中出现一次 SIGSEGV。见 `standalone-tests-16.txt` 与 `stack-app-16.txt`。Android UI 进程栈包含 JIT、IconButtonDefaults.getStandardShape 与 SectionContent，零地址，没有 libgojni 帧。当时仪器测试已强停 :sync。原安装包单独复现该用例、完整复跑均通过，见 `repro-navigation-16.txt` 与 `replay-16.txt`。未定位根因，不能视为已经排除风险。
- 同一个 16 KiB 模拟器上的最终 Release 包实际逐页打开 11 个设置详情页面并返回，全部命中页面标题且服务 PID 未变，见 `navigation-16.txt` 与 `nav-privacy-16.png`。两端 Release 回放未观察到 Go 错误，见 `runtime-4.json`、`runtime-16.json`。


## 退役 Expo Android 的代码与构建验收

以 `0b3bd787d86f0218a1a5e86e761657df275812d7` 和本地未提交改动为起点。Android 仅保留 [Compose 工程](../../app/android/README.md)，移除 Expo 安卓模块、生成插件、导航、平台 UI、专用 JS API 及 F-Droid 补丁。Expo 配置、模块、脚本及包检查只面向 iOS。旧的测试夹具和录制断言保留，不能把它们计入原生端通过数。使用同一开发包进行本地回放，现场存于 `.artifacts/android-cutover/`。

| 验收项 | 结果与证据 |
|---|---|
| 构建隔离 | 从独立目录构建，目录只有原生工程、现有三 ABI Go AAR、产品元数据及读取脚本。无 Expo 源码和 JS 依赖。Dev、Lab、直装三架构、F-Droid arm64、Play 双架构共 7 份产物。36 个 Release JVM 测试通过，各构建 Release Lint 及 Dev Debug Lint 无问题。 |
| 产物 | `runtime.json`、`unsigned-checks.json`、`aar-elf.txt`、`bundletool.log`。全部 ABI 存在 Go 运行库。六份 APK 通过 16 KiB zipalign，三种 Go 切片各 4 个 PT_LOAD 全部对齐。5 个发行格式产物的包名、版本、构建号和同步兼容标记一致。Play 校验使用 bundletool 1.18.3。未签名，没有生成可发布凭据。 |
| 4 KiB 与 16 KiB | 在禁用宿主剪贴板的专用模拟器运行 [重放脚本](../../e2e/mobile/android-native.sh)，`e2e-4` 与 `e2e-16-solo` 各通过 17 项仪器测试。随后安装压缩后的 Dev Release，冷启动系统分享并读回合成文本，见各目录 `share.png`。两次运行使用同一组 APK，输入哈希保存在 `apks.sha256`。 |
| 首次失败 | 16 KiB 首次仪器测试的 `draftCannotUploadClipboardWhileTargetingDevices` 出现 SIGSEGV。保留 `e2e-16`、`crash-16.txt` 与 `trace16.txt`。堆栈起于 ART ClassTable::Lookup，未见 Go 帧，其他系统进程也曾崩溃。启动稳定后单独复测通过，根因未定。与前一轮 JIT 崩溃一并保留为发布风险。 |
| iOS 与流水线 | TypeScript、27 项 DesignSpec、iOS 配置解析、Metro 包与源码映射校验通过。Windows 上的 Xcode 工程生成和 iOS 原生执行为 NOT_RUN。25 项发布准备、37 项 PR 路径测试、归档摘要校验与损坏归档反例、APK 与 AAB 旧运行库反例通过。Windows 使用 Git Bash、Go 实现的 jq 与临时命令适配调用测试夹具。 |
| 性能与形式验证 | 本次渠道切换不改变原有传输、信任和授权语义。保留上文 F2/F3 检查范围。首次运行期间更新了发行负面用例，源码快照过期。固定输入后重跑，`formal-final.log` 中 6 个域 machine_pass，邀请协议 15 项通过。双 Engine 12 项和真机 25 项均为 NOT_RUN。bench affected 无匹配场景，单次系统分享冷启动仅作功能检查。 |

### 发布前仍需验证

本轮只切换源码与构建。发行格式验证复用本地测试绑定，尚未运行正式凭据和生产环境的完整流程。配置受保护的原始证书密钥库、上传证书并验证签名轮换后，还要在授权环境验证已发布版本升级、历史和旧设置、首次设置及旧库导入、局域网邀请、应用内更新、图片选择恢复、真实双端和后台行为。旧演示 APK 的设备面板视频测试尚未移植。F-Droid 服务器扫描与从源码构建、商店上传和真实发布均为 NOT_RUN。

## 后台回收实测

基线为原生迁移后的 Dev Release，工作区基于 `0b3bd787d86f0218a1a5e86e761657df275812d7`，含尚未提交的迁移改动。比较对象为同配置的 x86_64 Release。按 [Android 后台内存回归](../../app/android/README.md#后台内存回归) 在 Android 15 的两个专用只读模拟器上运行。仅使用合成历史，未开启后台同步。仓库性能场景没有直接覆盖此路径，使用本地采样脚本和现有原生 Android 回放。数据和脚本在 `.artifacts/android-retention/`。

| 指标 | 4 KiB 优化前 → 后 | 16 KiB 优化前 → 后 |
| --- | --- | --- |
| 冷启 5 秒总 PSS，MiB | 89.44 → 88.50 | 88.62 → 88.57 |
| 滚动后总 PSS，MiB | 103.22 → 106.58 | 104.47 → 104.41 |
| 后台 15 秒 UI / :sync，MiB | 42.51 / 58.35 → 36.77 / 56.33 | 42.66 / 56.40 → 36.40 / 55.68 |
| 后台 15 秒总 PSS，MiB | 100.88 → 93.24 | 99.06 → 92.08 |
| 后台 60 秒总 PSS，MiB | 101.99 → 94.26 | 99.61 → 93.99 |
| 恢复后 2 秒总 PSS，MiB | 104.81 → 98.15 | 102.54 → 96.28 |
| 冷启 / 恢复 TotalTime，ms | 505 / 38 → 507 / 39 | 549 / 53 → 586 / 60 |

除 60 秒单次采样外，每格取三轮中位数，总量先按轮求和。各轮两个进程 PID 不变，恢复后历史可读。后台 15 秒的 UI Native Heap 降低约 6 MiB。`:sync` 的动态库干净文件页仍约 34 MiB，不能视为 Go 活跃堆。4 KiB 只改 Kotlin 时，后台 15 秒总 PSS 为 93.89 MiB。新绑定下为 93.24 MiB。4 KiB 滚动时 UI 的 Dalvik 堆读数较高，16 KiB 冷启动和恢复耗时中位数增加。样本少，不能断定是稳定变化。16 KiB 后台 60 秒的同步进程单次读数从 56.62 升到 56.75 MiB。

本次为 F1 本地缓存和延迟回收，无既有形式化属性变动。覆盖晚到解码、重复调度、取消、冷却及操作未结束。Windows 主机 `TestTwoEnginesPairApproveAndSync/ImageMemory` 传输 9 张 PNG，三轮恢复期堆页中位数均小于 23 MB。未执行真实双端传输、后台常驻通知或小米 14 真机 69 MiB 门槛验证。

新包另用同一进程连续切换六次，交替停留后台 1 秒、15 秒。两组均保留原 PID，每次返回均可读到合成记录。第 2、4、6 次后台总 PSS 在 4 KiB 下为 102.01、102.77、103.44 MiB，在 16 KiB 下为 100.36、101.06、102.27 MiB。该组额外开启了界面自动化读取，没有优化前的同流程对照，不能用来断言长时间内存稳定。见 `cycles4.json` 和 `cycles16.json`。

4 KiB 通过 19 项仪器测试和 Release 系统分享。16 KiB 首轮 Debug 仪器测试在 `tabsOpenDevicesAndEverySettingsDetail` 遇到 UI 进程 ART MarkCompact SIGSEGV。进程日志显示当时 `:sync` 已停止。相同 APK 完整复跑通过 19 项与 Release 系统分享，复跑仪器测试进程中未见 libgojni 映射。见 `accept-16/`、`first16-crash.log`、`first16-trace.log` 与 `replay-16/`。保留为未定位的发布风险。

## Compose 历史滚动与切换复测

本轮沿用上一节的优化版作为起点。Android 15、x86_64、Dev Release 和合成历史保持一致。两版 APK 中的 `libgojni.so` 与其他原生动态库逐字节相同。对照方法见 [后台内存回归](../../app/android/README.md#后台内存回归)，本地报告与脚本位于 `.artifacts/android-scroll/`。本轮不在六轮之间强停应用，读数不能直接与上一节的独立冷启轮次比较。

| UI 进程 PSS，MiB | 4 KiB 前 → 后 | 16 KiB 前 → 后 |
| --- | --- | --- |
| 滚动时采样峰值中位数 | 48.38 → 43.67 | 47.91 → 43.60 |
| 停止滑动 2 秒 | 46.63 → 40.10 | 46.64 → 40.53 |
| 退后台 15 秒 | 46.33 → 40.02 | 46.65 → 40.25 |
| 退后台 60 秒，单次 | 39.96 → 38.92 | 40.19 → 39.04 |

第 2、4、6 次切换到后台 15 秒时，4 KiB 新包的 UI PSS 为 39.08、40.02、40.28 MiB，16 KiB 为 39.23、40.25、40.34 MiB。每轮使用相同进程，恢复后读回合成记录。缩小预览缓存后各轮占用降低，仍有小幅增长。数据没有证明长期泄漏已消除。

本轮属于 F1 本地预览管理，不涉及现有形式模型。验证同一条目的重复订阅、停止后清理、全文面板、旧结果晚到、不同图片尺寸的缓存隔离及单卡片重组。41 项 JVM 测试通过，两种页大小各通过 22 项仪器测试和 Release 系统分享。16 KiB 基线发生过一次 Windows 模拟器进程启动故障。重启后系统桌面崩溃，首次回前台未返回有效耗时，保留 `boot-crash.txt`、`baseline16-os.log` 和 `base16.log`。桌面恢复后从冷启动重做，使用完整的 `stable16.json` 作为基线。未运行真机、真实双端或后台同步负载测试。

另一组仅连续切换 20 次，不滚动。第 20 次恢复时，4 KiB 的 UI PSS 从 36.10 降至 35.50 MiB，16 KiB 从 37.64 降至 37.44 MiB。新包在第 10、15、20 次恢复时分别为 35.32、35.36、35.50 MiB 和 37.69、37.47、37.44 MiB。16 KiB 第 10 次在后台出现 42.97 MiB 的瞬时读数，第 20 次等待 15 秒后为 34.86 MiB，基线为 34.38 MiB。此组的差异较小。

滚动采样期间，4 KiB 每轮帧耗时 P95 的中位数均为 17.5 ms，16 KiB 从 21 增至 25 ms。在 16 KiB 上另做八轮交替上下滑动，滑动中不采内存。扣除两轮预热后，帧耗时 P95 的中位数从 17 增至 18 ms，卡顿帧从 45/1601（2.81%）增至 56/1619（3.46%）。缩小缓存有可能增加回滚时的重复解码。单次模拟器结果不足以确定原因或推断真机表现。

## 图片预览与首页滚动复测

保留上轮的前后台释放、按展示尺寸解码和 2 MiB 缓存上限。对照包为上轮内存优化后的缩减版 Release。本轮给纯文本和文件名保留 128 KiB，其余 1920 KiB 用于含位图的预览。命中内存缓存时直接返回，未命中时仍在后台处理，最多并发两个任务。导出后若订阅已取消就跳过解码，解码完成后再次检查取消状态再准备绘制。详情和发送保留原图路径。网格卡片只裁剪一次，单卡片独立读取预览，底栏状态未变时跳过状态复制。

按 [Android 首页滚动步骤](../../app/android/README.md#单独测量首页滚动) 测量 Android 15 x86_64 模拟器上的合成历史。沿用此前的合成历史快照，首测分别在每种页大小上顺序运行两版，普通与快速滑动各计入六轮和四轮。P95 一列取各轮 P95 的中位数，卡顿帧按总数合并。

| 页大小与手势 | P95（ms） | 卡顿帧占比 | 卡顿帧 / 渲染帧 |
| --- | ---: | ---: | ---: |
| 4 KiB 普通 | 23.5 → 21.5 | 3.83% → 3.57% | 61/1594 → 57/1595 |
| 4 KiB 快速 | 30 → 24.5 | 4.12% → 5.36% | 35/850 → 45/840 |
| 16 KiB 普通 | 23.5 → 22.5 | 3.97% → 3.47% | 63/1588 → 55/1584 |
| 16 KiB 快速 | 27 → 17.5 | 3.50% → 3.42% | 30/858 → 29/847 |

4 KiB 新包最后一轮快速下滑的 P95 为 42 ms，卡顿帧为 22/198。保留该轮，在另一次开机后按旧、新、新、旧顺序做快速滑动复测，每版共计十二轮。各轮 P95 的中位数为 20 → 17 ms，卡顿帧从 115/2515（4.57%）变为 76/2539（2.99%）。复测最后一组旧包也出现一轮 26/177 卡顿帧，P95 为 57 ms。两次实验的异常分别出现在不同版本，不能由此推断真机体感。

停止滚动后的 UI PSS 在 4 KiB 上从 41.68 降到 39.44 MiB，在 16 KiB 上从 42.65 降到 38.28 MiB。退后台 15 秒后分别为 38.56 → 37.90 MiB 和 38.29 → 38.16 MiB。恢复后分别为 39.83 → 39.19 MiB 和 39.91 → 40.08 MiB。每次测量内两个进程的 PID 均未变化。这些是单次读数，未测滑动峰值、单张图片解码耗时、真机帧率或跨设备同步。

本轮属于 F1 本地预览优化，无对应形式模型。41 项 JVM 测试、两种 Lint 和 16 KiB ZIP 对齐检查通过。两种页大小各通过 23 项仪器测试及 Release 系统分享。两版 APK 的原生库哈希一致。16 KiB 对照包首次预热时系统进程 `system_server` 崩溃，未取得有效样本。保留首次日志，待系统恢复后重新冷启测量。
