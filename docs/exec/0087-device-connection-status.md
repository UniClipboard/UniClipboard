# 0087 跨端设备连接状态执行计划

2027-01-02 · [决策草案](../decisions/proposed/0087-device-connection-status.md) · [问题 #3503](https://github.com/UniClipboard/UniClipboard/issues/3503)

基线 `083cd365d54378b633d4a33ec5ec3e50b04abd7e`。实施前已有 0087 草案、台账和执行计划。P0 固定样例，P1 修改 A、B，P2 验证原始双端场景。按后续要求提前实施 C、D 的列表和概览显示。其余跨端验证和归档仍留给 P3、P4。

## 本轮执行记录

- 四端列表改用头像角标和短状态，属于 F0 显示改动，无属性 ID。`badges/` 下的 iOS 预览复用设备行和合成数据，桌面截图来自离屏测试。Windows 先前的独立验证未包含这次布局。
- Android ARM64 模拟器通过长设备名、状态汇总、刷新稳定性及深浅色路由 5 项检查。`android-ui2.log` 中一次截图任务启动第二个 instrumentation 实例，系统终止前一实例。串行复跑见 `android-ui3.log`。正式 x86_64 像素门禁未执行。
- 鸿蒙用 Node 去除 `Engine.ets` 类型后，11 组共享样例正逆序均通过。缺少原生 SDK，ArkUI 编译与界面验证为 `NOT_RUN`。
- `badges/go2.log` 中暂停菜单测试复现基线间歇失败，`pause.log` 单项连续五次通过，`replay.log` 完整桌面 UI 包通过。保留首次失败，根因未确定。

- P0 已建立 [11 组共享样例](../../app/ios/Tests/device-status.json)。基线在全局关、仅 LAN 和缺失连接字段三例失败。Swift 与 Go 各自正向和逆向读取绑定。会话测试另查本机、重复 ID、外部渠道、旧回调、读取失效和恢复。保持 Engine 接口、配对、投递规则不变。
- P1 已修改 iOS 主应用、键盘、分享扩展和桌面公共代码。使用既有快照与刷新事件。F1，无对应属性 ID，跳过 TLC。两条路径的 Go 聚合基准在 M1 Pro 上为 30.36 ns/op，0 B/op。未实测原生操作的读取次数。
- 本地证据在 `.artifacts/0087-device-connection-status/`。`baseline.log` 保留规则反例。`go.log` 中路径暂停菜单和快速面板长文本两项间歇失败，`replay-base.log` 和 `replay.log` 分别保留基线及候选复跑。`run/` 的 Python 3.9 缺少 `Counter.total()`，改用 3.13 后 `run313/` 在 iOS 26.5 的“收到时自动复制”开关断言失败。以上均不能作为真机通过证据。
- `go-final.log` 记录 7 个相关桌面包完整回归通过。`race.log` 中设备会话、设备页和主窗口的定向竞态检查通过。`owners.log` 记录 53 组测试选择检查通过。`map-final/reconnect.png` 为 760 × 600 软件渲染，显示 4 台远端中的 2 台在线。
- `source-ci.json` 对应的 Release 模拟器构建通过。`run-ci/` 在 iPhone 18 Pro、iOS 27.2 上同样停在 `settings-auto-apply` 的 `expect.toBeChecked`，根因未确认。没有完成后续像素断言。两个临时模拟器均已关闭。
- P2 已获准使用 Windows 和 iPhone 模拟器。两端分别验证了候选代码，双端配对、断开与恢复仍为 `NOT_RUN`，保留 #3503。
- Windows AMD64 独立工作树基于同一基线，应用 17 个文件的补丁（SHA256 `6a715e59054f0e5e4168a44123cd37eaee94465587674bf8a5bd491fbf4d8bf0`）。共享样例、连接恢复、路径状态、路径刷新、设备地图渲染与重连入口 6 项定向测试通过。聚合基准 18.14 ns/op，0 B/op。服务和 CLI 构建成功，未启动服务。该工作树 `.artifacts/0087-p2/` 保留日志、摘要和离屏截图。
- iPhone 16 Pro 模拟器（iOS 26.5）Release 构建、首次启动、未配对设备页和键盘试用观察流程通过。`p2/setup/` 流程结束时收到自动复制仍开启，随后手动关闭并核实两个自动开关均已关闭。键盘试用使用模拟观察记录，不能确认系统完全访问权限。
- `p2/RailProbe.swift` 在独立 UIKit 宿主中复用 `KeyboardRailView`、`RailItemButton` 和 `KeyboardConnection`，向同一侧栏顺序输入在线、离线、错误、未知、降级、暂停、连接中、未配对、恢复在线。两次独立安装的无障碍值和圆点检查均通过。`p2/pixels.txt` 记录侧栏中 G 比 R 高 45 以上且比 B 高 35 以上的像素数，首尾各 88，中间均为 0。`p2/rail/` 和 `p2/rail-replay/` 保留原图。该检查未加载系统键盘或连接 Windows。
- 联测限制：Windows 仅有个人交互桌面，核验主机指纹后 SSH 身份验证未通过。模拟器自动同步宿主剪贴板已开启，未跑剪贴板传输。未修改系统或 SSH 设置，已关闭专用模拟器。需具备隔离交互环境和安全的配对通道后，按第 3 节复核两端，再另行核实真机。

```sh
out="$PWD/.artifacts/0087-device-connection-status"
mkdir -p "$out"
xcrun swiftc app/ios/Host/DeviceConnection.swift app/ios/Tests/DeviceConnectionTests.swift -o "$out/swift-status" && "$out/swift-status"
TMPDIR=/private/tmp go test -race -count=1 ./app/desktop/internal/desktopapp/devices ./app/desktop/internal/desktopui/internal/devices -run 'Test(ConnectionRecovery|SharedDeviceStatus|DeviceAggregateStatus|DeviceMapPathStates|DeviceMapPathRefresh)'
TMPDIR=/private/tmp go test ./app/desktop/internal/desktopui/internal/devices -run '^$' -bench '^BenchmarkDeviceConnection$' -benchmem
uv run --no-project --python 3.13 python -B tools/ci/pr_selection_e2e.py
```

## 1. 固定输入和预期结果

- [x] 记录基线和工作区改动，核对[移动端现行优先级](../architecture/identity-and-trust.md#device-connection-refresh)与草案的差异。混合路径只看启用路径，保持公开契约不变。
- [x] 核对 iOS 和桌面端 Engine 与本地服务快照中的授权、全局开关、路径策略、连接字段及缺省值。区分读取失败、成功返回空列表和明确断开。
- [ ] 将草案验收表转为各端可复用的合成样例，逐项断言设备状态、全局计数、路径说明。增加本机、待审批、重复设备、缺字段、绑定逆序和暂停路径仍连接的反例。先保留旧实现的失败结果。跨语言文件若由测试动态读取，按[所有权清单](../../tools/ci/pr_owners.json)登记消费者并运行 `python3 -B tools/ci/pr_selection_e2e.py`。

**完成条件**　同一输入只有一个预期结论。明确区分设备在线、允许发送和已送达，测试不改变后两者。

## 2. 分端实施

第一阶段通过后，A、B 并行，优先做双端回放。C、D 可按同一组样例独立推进。各端在已有状态层集中计算，界面只做本地化和展示。

| 工作项 | 入口和改动 | 必须通过的反例 |
|---|---|---|
| A · iOS 主应用、键盘与分享扩展 | 从 `Unic/Devices.swift` 和 `Host/Extensions/ExtensionDevice.swift` 对齐汇总。检查 `KeyboardSessionPeers`、`KeyboardActions`、`KeyboardItems`、`KeyboardRailView` 和 `KeyboardEngineSession`，分离连接快照、刷新进度和本地加载结果。保留原有发送与重试条件 | 读取失败、引擎降级、仅加载本地历史均不亮绿点。切换键盘后旧回调不能覆盖新状态。另一台设备在线时，离线目标不亮绿点 |
| B · Windows、macOS、Linux | 从 `desktopui/internal/devices` 的 `bindingStatus` 追到设备地图、路径详情、概览及发送目标。排除本机和外部渠道，检查服务断开时的缓存失效 | LAN 断开但跨网已连接时设备在线。暂停最后一条启用路径后显示已暂停。服务不可用时不沿用旧在线数 |
| C · Android | `SectionRepository.kt` 保留连接中和未知信息，`SectionState.kt` 汇总时检查 `enabled`。核对 `DeviceStatus.kt`、`DevicesPage.kt`、排序与首次配对流程 | 已暂停的连接不能使设备在线。连接中不计离线。展示逻辑不触发配对成功或跳过审批 |
| D · HarmonyOS | 核对 `Engine.ets`、`Components.ets`、`Preferences.ets` 的设备状态、计数和发送目标，复用现有 ArkTS 状态更新 | 两条在线路径只计一台设备。未知、暂停和待审批均不计离线 |

**并发与性能**　当前按 F1 局部显示状态处理，未匹配到专用模型或属性 ID。为「旧会话在线回调晚于新会话失败」「本地加载晚于断开」编写确定性顺序测试，反向顺序也要覆盖。未建模 F1 跳过 TLC。若需修改会话仲裁或多路径投递，先重新分级。禁止为显示新增轮询，比较相同操作前后的快照读取次数。实施后运行 `./bench affected --base <实施起点> --json`，核对未匹配路径和相关测量。

## 3. 验证与交接

以下命令从仓库根目录执行，仅覆盖现有局部测试。iOS 按 [iPhone 像素测试](../../app/ios/README.md#iphone-pixel-gate)构建和回放，使用 Python 3.13。

```sh
TMPDIR=/private/tmp go test -count=1 -v ./app/desktop/internal/desktopui/internal/devices -run '^TestDeviceAggregateStatus(DetailedStates)?$'
TMPDIR=/private/tmp go test -count=1 -v ./app/desktop/internal/desktopui -run '^Test(DeviceMapReconnectShortcut|DeviceReconnectImmediate|TrustedDeviceShowsConnectionAndCrossNetworkLimit)$'
(cd app/android && sh gradlew testReleaseUnitTest)
```

| 动作和禁止结果 | 级别与环境 | 归属和复用方式 | 基线与缺口 | 候选结果 |
|---|---|---|---|---|
| 断开、刷新、重连，计数和标签不得冲突 | E3，分别使用三个桌面系统的隔离配置 | EXTEND [桌面套件](../../app/desktop/e2e/README.md)，复用设备视图断言和原生进程驱动 | 原有 18 项 Go 测试及子测试通过，软件渲染不证明原生状态 | NOT_RUN |
| 设备列表、概览和发送目标读同一状态 | E3，各端独占测试环境 | EXTEND [iOS](../../app/ios/README.md)、[Android](../../app/android/README.md#原生回归测试)、[HarmonyOS 场景](../../e2e/mobile/README.md#harmonyos-scenes) | iOS 键盘试用流程只验证安装与近期观察，缺少真实连接指示 | iOS 像素套件 FAIL，目标验收 NOT_RUN |
| #3503 断线后不误亮，恢复后重新在线 | E4，真实 iPhone 键盘与 Windows 桌面 | NEW 双端场景，复用[跨端套件](../../e2e/mobile-to-desktop/README.md)可用的操作和观察。保留真机回放步骤 | 模拟器与虚拟机不能证明真机键盘状态 | NOT_RUN |

实施前按[用例目录](../../e2e/CASES.md)确认选择器。Runner 负责构建、超时、清理和报告，Scenario 持有业务断言，Driver 采集原生观察，Lab 绑定获授权且独占的设备。各端验证最小窗口、长翻译、无障碍说明及刷新时控件位置。缺设备或权限时保留 `NOT_RUN`。

### #3503 双端回放

场景 `ios-keyboard-windows-3503` 需要两次独立的干净运行。先依据[设备授权与锁](../guidelines/e2e-development.md)核实两端专用测试配置。仅用合成历史，禁止覆盖个人安装或剪贴板。每次使用独立输出目录，记录构建摘要、系统版本、路径开关、各端快照状态、界面结果和清理状态。排除地址、配对凭据与剪贴板正文。

1. 在隔离配置中仅配对这两台设备，确认键盘完全访问权限。记录候选版本和时钟偏差。打开键盘并同时观察全局指示、Windows 目标、桌面设备卡片及路径详情。
2. 先验证仅 LAN，再允许跨网并断开 LAN。确认跨网会话建立后，只有 LAN 路径显示断开。退出 Windows 客户端及其隔离服务，确认连接确实终止。刷新本地历史并重新打开键盘，检查旧绿点是否回现。
3. 重启 Windows 并恢复连接。每阶段最多观察 60 秒，记录两端快照变化与界面变化时间。此窗口只限制测试等待。若未达到目标快照，记录传输或环境缺口，不能判为界面通过。若快照已更新但显示仍不同，保留首个不一致画面。
4. 恢复环境，将脱敏录像、首次失败、重放步骤、版本和清理结果存入 `.artifacts/0087-device-connection-status/`。由独立验证者按相同步骤重放候选版本。

| 观察阶段 | 键盘全局与 Windows 目标 | Windows 上的 iPhone |
|---|---|---|
| 仅 LAN 已连接 | 在线 1 台，目标在线 | 设备在线，LAN 已连接 |
| 跨网已连接、LAN 断开 | 在线 1 台，目标保持在线 | 设备在线，仅 LAN 未连接 |
| Windows 服务退出，iPhone 已收到断开快照 | 无绿点，本地重载和重新打开后均不得误亮 | 服务退出期间不要求屏幕可用 |
| Windows 恢复且双方重新连接 | 恢复在线 1 台 | 同一设备恢复在线 |

## 4. 收尾

- [ ] A、B 和 E4 复核通过，确认没有持续的快照分歧，再判断是否关闭 #3503。若底层状态仍不一致，保持开放并追查状态传播。
- [ ] A 至 D 全部通过后，对照实现更新决策列出的架构页与契约，完成独立核对、`go run ./tools/docscheck` 和 `Docs-Verified` 记录，再归档 0087。部分完成时保留草案和未验证项。
- [ ] 如提交 UI PR，在描述中附各端视觉证据，合并前取得对当前画面的人工批准。

本次显示规则核对记录

```text
Docs-Verified: docs/architecture/identity-and-trust.md
```
