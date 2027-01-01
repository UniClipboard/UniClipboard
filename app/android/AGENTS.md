# Android 应用

先读 [Engine 公共契约](../../docs/contracts/engine-contract.md) 和 [0003](../../docs/decisions/proposed/0003-engine-sdk.md)。本目录是宿主：负责剪贴板、权限、主线程、通知；业务语义（配对、信任、同步策略）全部来自 Go 的 `engine`，不要在这里重新实现。

- 设备地址与配对票据是秘密，不要写进日志或界面之外的地方。
- 通过配对码进来的设备永远需要用户批准。
- 能力如实声明（`HostCapabilities`），不要用统一成功掩盖降级。

## 原生 Android 开发规范

适用于本目录及子目录。先读[构建渠道与复测步骤](README.md)以及根目录的 [AGENTS.md](../../AGENTS.md)。本目录独立构建 Kotlin 与 Compose，拥有 [Android 宿主](host/src/main/java/app/uniclipboard/engine)。本目录是 Android 唯一构建入口，Expo 只服务 iOS。不得把实验包安装到个人设备、已配对设备或有用户数据的模拟器上。

### 迁移边界

- 原生构建只能依赖本目录、Go 绑定、发行元数据及其读取工具和声明的 Gradle 依赖。不得反向引用旧版源码、node_modules、生成的 Gradle 工程或其签名文件。不得恢复 Expo Android、React 生命周期适配或 JS 打包入口。维护 [构建脚本](../../bindings/scripts/build-mobile.sh) 的 AAR 输出、实验构建和正式发布的输入检查。
- Dev 与 Lab 都使用开发包名。样本、实验标记和模拟器限制只属于 Lab。Dev 不得打包样本提供器或重置已有偏好。不得直接给开发构建套正式包名或发布签名。direct、play、fdroid 只生成未签名候选包。发布前核对签名、版本、已发布数据、权限和回退，保持 iOS 可用。
- 可信状态、连接授权及接收回执以 Engine 为准。配对请求与批准必须分开。审批绑定当时显示的指纹、设备版本及路径版本。过期、未知或 LAN 专用请求不得提交给普通跨网审批。不得记录或保存配对码、票据或剪贴板正文。必须明确授权后才可操作真实配对端。
- 变更前台、后台或剪贴板时使用现有 Binder 和宿主守卫。只在用户操作后请求权限，拒绝时不启动相应功能。Binder 事件只用于触发重新读取，不在回调线程修改 Compose 状态。

### 首页职责边界

在 [src/main/java](src/main/java) 保持以下依赖方向。按职责拆文件，不能只改名字或添加透传层。

```text
HomeActivity
└── HomeRoute
    ├── HomeViewModel
    │   ├── HistoryRepository
    │   ├── SearchState
    │   └── SelectionState
    ├── SendCoordinator
    └── HomeContent(uiState, onAction)
        ├── HomeHeader
        ├── HistoryCollection
        ├── NavigationBar
        └── HomeOverlays
```

- [HomeActivity](src/main/java/HomeActivity.kt) 仅负责主题、窗口、获取 ViewModel 和转发生命周期。禁止在 Activity 查询历史、编排发送或维护屏幕状态。
- [HomeRoute](src/main/java/HomeRoute.kt) 连接状态、事件和 Android 环境。负责焦点、无障碍超时、系统选择器和一次性启动请求。禁止在 Route 执行分页、删除、写标签或轮询回执。
- [HomeViewModel](src/main/java/HomeViewModel.kt) 是屏幕状态的写入口。对外提供 [HomeUiState](src/main/java/HomeUiState.kt)，用 [HomeAction](src/main/java/HomeAction.kt) 表达用户意图。不要持有 Activity、View、窗口或 Compose 调用方的闭包。前台任务离开会话后不得回写。配置变化保留查询、已加载页、选择和发送草稿。
- [HistoryRepository](src/main/java/HistoryRepository.kt) 封装 Binder、Engine、数据解码、缓存和宿主剪贴板操作。[HistoryPager](src/main/java/HistoryPager.kt) 管理刷新、续页、去重、搜索防抖和过期结果。列表只能发出加载请求。预览按可见订阅加载，按记录与版本区分，保留容量和并发上限。
- [SearchState](src/main/java/SearchState.kt) 管理搜索模式、条件、标签和搜索页。切换条件不得清掉主列表。即使查询词重新相同，也必须拒绝上一次查询的迟到结果。[SelectionState](src/main/java/SelectionState.kt) 负责选中 ID 和显示顺序。退出多选与取消全选要能区分。
- [SendCoordinator](src/main/java/SendCoordinator.kt) 由 ViewModel 持有，Route 连接面板生命周期。发送、设备轮询、取消、草稿及回执只由协调器管理。面板仅读快照并发出带所属面板标识的事件。历史重发按设备取消，草稿按批次取消。多选目的设备清空时不得自动转为无目标发送。不得把排队或中转暂存显示为远端已接收。
- [HomeContent](src/main/java/HomeContent.kt) 只接收只读状态、统一事件回调和可选 Modifier。HomeHeader、HistoryCollection、NavigationBar、HomeOverlays 不得依赖 ViewModel、Repository、可变发送面板、Binder 或 Engine。叶组件可保留滚动、焦点、动画和输入临时状态。跨组件或需要跨配置保留的业务状态向上提升。禁止在重组中启动 I/O。
- 异步结果校验所属会话、请求、面板和记录版本。遵守[异步界面生命周期](../../.agents/rules/async-ui-lifecycle.md)，替换弹层前等待退出和窗口焦点恢复。不能吞掉协程取消，也不能把旧面板结果交给新面板。系统 Intent 和选择器不能因重组再次启动。

### 原生 Android 像素门禁

新增页面、弹窗、交互或修复闪烁时使用 [unic-android-ui-gate](../../.agents/skills/unic-android-ui-gate/SKILL.md)。按八类不变量定义判据，将具体事故放进[反例样本库](src/androidTest/assets/designspec/counterexamples.tsv)。根栏目和设置子页走枚举自动覆盖，独立弹窗与手势补专门场景。下列案例说明故障机制与复测方法。

#### 关闭「发送到」后整页卡片反复闪烁

- **反例**：发送完成后，每收到一次历史通知就把当前列表重置为 `Feed()`，再从第一页加载。关闭面板时积压的通知接连触发，所有可见卡片被移出组合，预览随之退订并重新加载。即使记录 ID 稳定，列表一旦清空，卡片也会闪烁。
- **规则**：同一查询的后台刷新要合并积压通知，保留已加载的卡片、预览订阅和滚动位置。等新快照就绪后一次更新，失败时保留原内容并允许重试。只有查询成功且结果确实为空时才显示空状态。不要用延时或淡入动画掩盖清空过程。切换查询和手动下拉刷新按各自的交互规则处理。
- **验收**：模拟收到回执并关闭面板，连续刷新三次。未变化的可见卡片应始终显示，预览退订和重新订阅次数均为零。仅对比刷新前后的截图会漏掉中间的闪烁。运行 [HomeUiTest](src/androidTest/java/HomeUiTest.kt) 的 `dismissCompletedSendKeepsCardObserversAcrossRepeatedRefreshes` 和 [HomeStateTest](src/test/java/HomeStateTest.kt) 的 `silentRefresh` 系列，覆盖后续页延迟、失败重试和真实空结果。

#### 置顶时遮罩闪黑、卡片跳位

- 长按预览内的置顶与取消置顶直接切换状态，保留同一条记录的预览和遮罩。不要走先关闭再执行的通用菜单流程，也不要用更新后的整条记录作为遮罩动画的标识。
- 首页网格按记录 ID 保持卡片身份，只对槽位变化做弹簧位移。只在版本校验成功的本次标签写入后复用已加载的同内容预览。不能把旧版本仍在加载的结果写入新版本。
- 用带缩略图的文件验证置顶和取消置顶。面板保持打开、图钉切换，退出后顺序正确，未变的卡片不闪白或闪黑。覆盖 [HomeUiTest](src/androidTest/java/HomeUiTest.kt) 和 [PreviewStoreTest](src/test/java/PreviewStoreTest.kt)。

### 设备和设置

- **UI 反例：重复点击当前栏目时整页闪烁。** 设备或设置根页再次收到同一栏目点击或拖动落点时，不得重新导航、取消读取或触发刷新。重复加载会让标题栏的刷新按钮变成进度指示器，并让页面控件反复禁用和恢复。保留导航项的局部触控反馈、显式刷新、切换栏目和剪贴板底栏展开。回归测试见 [SectionUiTest](src/androidTest/java/SectionUiTest.kt) 的 `reselectingRootTabsNeverStartsRefresh`。

- [SectionController](src/main/java/SectionController.kt) 由 HomeViewModel 持有，统一处理选项卡、二级页、返回、刷新、主题与语言。界面只读 [SectionState](src/main/java/SectionState.kt)，通过 SectionAction 发出操作。保留各根页面的滚动位置，二级页隐藏底栏。不要在组件中直接操作偏好、Binder 或系统设置。
- [SectionRepository](src/main/java/SectionRepository.kt) 复用宿主连接和串行工作线程。按需读页面数据，切页和退后台后丢弃过期响应。设置修改应保留无关字段，提交用户看到的版本并回读。设备与连接使用各自的版本，不能用设置版本代替。禁止用本地开关模拟授权、同步成功或常驻状态。
- 新增入口同时更新四种语言、返回导航测试及 README 验收步骤。通过合成快照检查未授权、旧版本和最后一条通道等边界。真实配对、权限与系统操作按实验范围单独验收。

### 系统分享与授权

- 系统分享在上报前台前声明会话。由 [ShareCoordinator](src/main/java/ShareCoordinator.kt) 串行消费私有收件箱，调用既有 Engine 本地提交接口，提交成功才移除暂存。明确选定设备后才可重发该记录，保留系统分享来源。旧面板退出并恢复焦点后再打开下一项。不得在主线程复制文件或把 URI、正文写入状态恢复数据。
- [CloudLogin](src/main/java/CloudLogin.kt) 的 PKCE 验证材料仅存于内存。回调严格核对地址、单次状态值与有效期，取消、过期、进程重建后拒绝旧结果。令牌交换、会话及中转凭据由 Engine 管理。
- 系统授权、用户偏好与实际能力分别回读。短信权限回调只刷新界面，不自动启用。不得把权限申请、账号登录或诊断上传用作无人值守验收的前置操作。

### 验收与交付

1. 改动前记录基线和本地修改。按仓库要求评估并发、性能和 E2E 范围。状态规则用 JVM 测试覆盖正常及反向顺序，界面用可独立渲染的 Compose 测试验证状态和事件。不能用截图替代交互断言。
2. 按 [README](README.md#原生回归测试) 构建 Debug、缩减后的 Release 和测试 APK。运行两种 Lint、Release JVM 测试和受影响的仪器测试。保留 `Aligned16KB` 门禁。禁止用忽略警告、放宽权限或打开 Release 调试来通过检查。
3. 改首页运行链路、绑定或工具链时，按 [4 KiB 和 16 KiB 验收](README.md#4-kib-和-16-kib-验收) 用同一个不可调试 Release 包在两个全新专用 Android 15 x86_64 模拟器回放。指定序列号并核对 AVD、页大小和开发包安装状态。关闭宿主剪贴板共享，只用合成数据。记录进程稳定性、首次故障及复测结果。
4. 改 Go 绑定时用 [构建入口](../../bindings/scripts/build-mobile.sh) 或 README 的 Windows 等效路径，确认所有 ABI 的 ELF 加载段及 APK 的 ZIP 对齐。禁止直接修改本机 Go 工具链。升级 Go 后重新验证回退页大小探测。
5. 设备间发送必须有明确授权的专用配对目标。未执行的真机、双端、辅助功能等检查标注 NOT_RUN。交付时逐项列出证据和限制，更新 README 与相关活文档。本地证据存放在仓库根目录 `.artifacts/`，不要提交或擅删。
