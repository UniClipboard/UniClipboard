# 0046 · 移动端并发同步冲突优先级与跨端防乱序覆盖

- 状态：已归档（2026-12-04）
- 落地：[流水线与本机历史](../../architecture/pipeline.md)、[仓库总览](../../architecture/overview.md)、[流水线提交契约](../../contracts/pipeline-contract.md)、[Engine 公共契约](../../contracts/engine-contract.md)、[混合中转同步契约](../../contracts/hybrid-relay-contract.md)、[同步后端业务契约](../../contracts/sync-backend-contract.md)
- 日期：2026-12-04
- 平台：iOS、Android、Go Engine 及桌面接收端（macOS / Windows / Linux）
- 相关决策：[剪贴板流水线 + 插件](../proposed/0004-clipboard-pipeline-lua.md)、[移动端集成 Engine](../proposed/0031-mobile-engine-integration.md)、[混合同步传输（P2P + E2EE 中转）](../proposed/0036-hybrid-e2ee-relay-and-p2p-handoff.md)

The adopted compatibility design carries Relay ordering metadata in the
encrypted `wire.Clip` header. The outer envelope format stays at version 1.
Only an opted-in in-process backend receives the new `rpc.Clip` fields.

## 背景与问题

在移动端日常使用中，三类剪贴板/同步事件经常在 App 回到前台或被系统分享唤起的同一时间窗口内并发触发：

- **内容 A（本机剪贴板自动捕获）**：用户此前在手机其他 App 中复制了内容 A，停留在系统剪贴板，尚未被 `unic` 观测。
- **内容 B（离线信箱拉取）**：手机此前处于离线/后台挂起状态，对端（如电脑）通过混合中转（Relay）投递了内容 B，正等待手机上线后由 `relayCoordinator` 拉取。
- **内容 C（用户显式分享）**：用户通过系统分享（iOS Share Extension `bundleID://share` 或 Android `ACTION_SEND` Intent）把内容 C 分享给 `unic`，拉起 App 并弹出 `SendSheet` 发送到电脑。

核心矛盾在于两处：

1. **手机端“拉取 B”与“保护 A / 发送 C”的冲突**：手机刚上线时，是优先拉取离线信箱 B，还是优先观测本机 A 或发送显式分享 C？
2. **电脑端“显式发送 C”被“自动捕获 A”覆盖的体感错乱**：用户明确通过分享界面把内容 C 发给了电脑，但切到电脑粘贴时，系统剪贴板里出来的却是此前复制的旧内容 A。

### 端侧虚拟机复现记录（2026-12-04）

我们在本地搭建了完整的真实双端 + 中转复现环境：

- **移动端**：Android Emulator `Pixel_8`（`emulator-5554`），运行 `app.uniclipboard.android`（v3.0.0，Live Go Engine），通过 `adb reverse tcp:18787 tcp:18787` 连接本地中转。
- **桌面/电脑端**：macOS 本地独立进程 `unicd`（`Mac-mini.local` / `7sty6r3n6d3yo3ihiip5bg2d4q`），与 Android 模拟器完成真实 6 位码配对（`online (direct, 1ms)`，`relay_route_ready: true`）。
- **离线信箱中转**：本地参考实现 `unic-relay`（`http://127.0.0.1:18787`）。

实测稳定复现出两类冲突：

#### 复现 1：离线信箱 B 抢跑覆盖本机未捕获的 A，并打断分享 C（`autoApplyReceived = true`）

1. 先由电脑发送 `BASELINE_0_SETUP` 到手机建立基线，随后将 `unic` 切入后台。
2. 在 Android 系统设置搜索框复制内容 A（`REPRO_A_MOBILE_CLIPBOARD`）。
3. 断开模拟器网络（`svc wifi disable; svc data disable`），确认电脑侧状态变为 `reconnecting`，由电脑向手机发送内容 B（`REPRO_B_OFFLINE_MAILBOX`），CLI 返回 `sent, relay, relay_stored`，确认 B 停留在离线信箱。
4. 恢复网络并立即触发系统分享 Intent（`ACTION_SEND`）发送内容 C（`REPRO_C_EXPLICIT_SHARE`）拉起 `unic`。
5. **实测现象**：
   - App 刚被分享拉起弹出 `SendSheet` 时，后台 `relayCoordinator` 立即从离线信箱拉取了 B，`autoApplyReceived` 抢在剪贴板观测前将 `REPRO_B_OFFLINE_MAILBOX` 直接写入 Android 系统剪贴板。
   - Android 系统剪贴板悬浮预览直接弹出 `REPRO_B_OFFLINE_MAILBOX`，遮挡在 `SendSheet` 的 `Send` 按钮上。
   - 手机历史列表中仅出现 `REPRO_C_EXPLICIT_SHARE` 与 `REPRO_B_OFFLINE_MAILBOX`，**用户刚刚复制的 `REPRO_A_MOBILE_CLIPBOARD` 在进入历史前就被 B 覆盖，永久丢失**。

#### 复现 2：旧内容 A 在分享发送 C 之后自动同步，覆盖电脑端最新内容

1. 在 Android 设置中复制内容 A2（`REPRO_A2_MOBILE_CLIPBOARD`，15:11），随后通过 `ACTION_SEND` 分享内容 C3（`REPRO_C3_EXPLICIT_SHARE`，15:12）并在 `SendSheet` 点击发送。
2. 电脑端在 `15:12:26` 收到 C3，`unic history list` 最新记录 `@1` 为 `REPRO_C3_EXPLICIT_SHARE`。
3. 期间由于 `SendSheet` 弹窗在 150 ms 窗口内抢占了 Activity 焦点，Android 侧 `syncForegroundClipboard`（`if (!hasFocus) return`）跳过本次观测，导致 `lastObservedFingerprint` 仍停留在旧值，A2 未被标记为已观测。
4. 随后用户切回主 App（`15:13:09`），`syncForegroundClipboard` 立刻检测到 `REPRO_A2_MOBILE_CLIPBOARD != lastObservedFingerprint`，将其自动提交并同步至电脑。
5. **实测现象**：电脑端最新记录 `@1` 在 `15:13:09` 立即变为 `REPRO_A2_MOBILE_CLIPBOARD`（早于 C3 复制的旧内容），把 `15:12:26` 显式发送的 `REPRO_C3_EXPLICIT_SHARE` 顶到 `@2`。若电脑端开启剪贴板自动写入，此时在电脑上粘贴出的即为 A2 而非 C3。

#### 代码链路根因补充（iOS / Engine / Desktop）

- **iOS 入口顺序问题**：`UnicEngineModule.swift` 的 `OnAppEntersForeground` 先调用 `probePasteboardIfNeededLocked()`（触发 `onClipboardChanged` 自动捕获 A），再发送 `onIncomingShare` 打开 `SendSheet`，未识别“本次唤起由分享 C 触发”。若触发系统粘贴权限弹窗，用户点击允许后 A 甚至可能在 C 已发出后才提交。
- **P2P 与 Relay 通道乱序**：冷启动或刚回前台时 P2P 尚未建连，自动捕获的 A 可能走 Relay 0 等待回退（慢路径）；几百毫秒后 P2P 建连完成，用户显式发送的 C 走 P2P（快路径）先到达电脑并写入电脑剪贴板，随后慢路径的 A 到达电脑。
- **接收端按到达顺序无条件覆盖**：桌面端 `internal/clipboardintegration/clipboard.go` 的 `tryApply()` 始终取 `ListReceived()[0]`（最新到达项）写入系统剪贴板，不校验发送端顺序与来源意图；iOS `applyReceivedToClipboard` 写 `UIPasteboard.general` 前也未像桌面端那样先 `tickLocked()` 检查本机剪贴板是否已有未观测新内容。

## 备选方案

### 方案 A：固定“拉取优先”

上线后先完成所有离线信箱 B 的拉取与自动应用，再开放本机捕获 A 与分享发送 C。

- **否定原因**：本机剪贴板 A 是易失的，拉取 B 优先写入剪贴板会直接销毁 A（已在复现 1 中证实）；且当离线信箱存在大图或文件时，会阻塞用户当前显式分享 C 的体验。

### 方案 B：固定“发送优先”，不做存储与副作用解耦

上线后先发 A 和 C，再拉 B。

- **否定原因**：仅靠“发送优先”无法解决 **A 与 C 之间的冲突**（A 仍会在分享 C 时被自动发出，并通过 Relay/P2P 乱序或延迟提交覆盖电脑上的 C），也无法在正常打开 App 时防止 B 在后台完成下载后反手覆盖本机 A。

### 方案 C（采纳）：按意图分级 + 存储与副作用解耦 + 四层纵深防护

将**“写入本地历史（不丢数据）”**与**“写入系统剪贴板 / 外发同步（用户可见副作用）”**明确解耦：

- 历史层：A、B、C 均按各自规则入库，互不覆盖。
- 调度与副作用层：确立 **显式意图（C）> 易失本机观测（A）> 持久离线补拉（B）** 的优先级顺序，并在移动端入口、前台定序、发送队列、接收端自动应用四层同时建立保护。

## 决策

### 核心优先级原则

| 场景 | 最高优先级 | 次优先级 | 最低优先级 | 关键不变量 |
|---|---|---|---|---|
| **分享唤起（A、B、C 并存）** | **发送 C**（立即入历史并走优先发送） | **抑制 A 本次自动外发**（不读/不自动同步，不弹粘贴权限窗） | **延后/低优拉取 B**（仅入历史，禁止自动写剪贴板） | 分享会话期间，系统不得悄悄发出 A，也不得用 B 覆写手机剪贴板 |
| **正常打开 App（仅 A、B）** | **先观测并保护 A**（读取快照入历史，视设置外发） | **拉取 B 入历史与接收列表** | **B 自动写剪贴板（仅当本机剪贴板未变更且非离线堆积时）** | 易失的本机剪贴板 A 绝不能被远端 B 在观测前覆盖丢失 |

---

### 第 1 层：移动端入口意图隔离（`share_session` 抑制态）

当移动端通过以下任一路径进入前台时，视为进入 **`share_session`**：

- iOS 通过 `<bundleID>://share` URL Scheme 唤起，或 `IncomingShare` 队列非空；
- Android 通过 `ACTION_SEND` / `ACTION_SEND_MULTIPLE` 启动或 `onNewIntent` 投递；
- `SendSheet` 正在展示期间。

在 `share_session` 激活期间：

1. **抑制自动剪贴板捕获与外发**：
   - iOS `OnAppEntersForeground` 必须先检查是否存在待处理 `IncomingShare`（或由 share URL 唤起）；若是，跳过本次 `probePasteboardIfNeededLocked()` 的自动读取与自动同步，避免触发 iOS 系统粘贴权限弹窗或悄悄外发 A。
   - Android 在收到 `ACTION_SEND*` 时标记本次 resume 为 share 会话，跳过 `syncForegroundClipboard` 的自动外发，同时在退出 `SendSheet` 时**将当前剪贴板指纹记录为基线（baseline）或降级为手动提示**，禁止把早于本次分享复制的旧剪贴板 A 在关闭 `SendSheet` 后补发到电脑（根治复现 2）。
2. **抑制自动写入剪贴板**：
   - `share_session` 期间到达的任何远端内容 B（无论是离线信箱补拉还是在线 P2P）均正常落本地历史和 `Received` 列表，但**不得触发 `autoApplyReceived` 写入手机系统剪贴板**，避免弹出系统剪贴板预览遮挡 `SendSheet` 或覆盖本机 A（根治复现 1）。
3. **分享结束后如何处理 A**：
   - 离开 `share_session` 后，若系统剪贴板仍有未观测内容 A，**不静默自动外发**，而是保持与“手动确认”一致的轻量提示（`pendingClipboardHint`），由用户决定是否把 A 同步出去；或在下一次用户真正复制新内容时恢复正常自动同步。

---

### 第 2 层：移动端前台定序与易失剪贴板保护（A vs B）

在非分享的正常启动 / 回到前台流程中，移动端必须对齐桌面端 [clipboard.go](../../../internal/clipboardintegration/clipboard.go) 的 *"user's newer copy wins"* 不变量：

1. **先观测 A，再允许 B 自动应用**：
   - 前台恢复时，先完成本轮剪贴板基线/变更观测（确保 A 已被安全读取或登记），再开放 `autoApplyReceived` 的自动写剪贴板动作。
2. **`applyReceivedToClipboard` 写前复检**：
   - iOS 与 Android 在真正向系统剪贴板写入远端内容 B 之前，必须复检当前系统剪贴板是否已变化（iOS 校验 `UIPasteboard.general.changeCount` 是否仍等于上次已观测/已应用值；Android 校验当前剪贴板指纹）。
   - 若检测到本机剪贴板存在未观测的新内容 A，立即放弃本次自动覆写并上报 `ApplyOutcomeDeferred`（`conflict`），先观测保护 A；B 完整保留在本地历史与 `Received` 列表中，供用户按需手动复制。
3. **离线信箱补拉（Catch-up）不自动覆盖本机剪贴板**：
   - Engine 在 `ReceivedContent` 元数据中区分实时到达（`live`）与离线信箱补拉（`catchup`，来自 `relayCoordinator.pollPending` 扫描的既有离线条目）。
   - 对于 `catchup` 条目，当本机剪贴板在本会话已发生本地复制变更（或存在未观测内容 A）时，默认**只写入历史与接收列表，不自动覆盖本机系统剪贴板**。

---

### 第 3 层：发送侧显式优先与自动发送取消（Engine 调度）

在 Engine 的 `peerProcBackend` 发送队列（[engine/peersend.go](../../../engine/peersend.go)）与混合中转发送（[engine/relay.go](../../../engine/relay.go)）中：

1. **显式发送（`explicit`）高于自动捕获（`local_system`）**：
   - 对同一目标设备，若队列中存在 `pending` 的自动捕获任务 A，新提交的显式发送 C 立即将其 `supersede`（与现有单槽队列一致，但禁止自动捕获反向 supersede 正在排队的显式发送 C）。
2. **取消同一目标上尚未完成的自动发送**：
   - 当同一目标设备发起显式发送 C 时，若该目标当前有一个仍在传输中的 `local_system` 自动发送任务 A（尤其是正在走 Relay 异步上传或等待 P2P 探测的慢任务），Engine 主动 cancel 该自动发送任务的传输上下文（释放 Relay 预留并标记目标为 `superseded`），确保通道带宽和到达顺序让位于显式发送 C。
   - A 已落入本机历史，取消同步不会丢失 A 的本地记录。

---

### 第 4 层：接收侧防乱序覆盖（跨通道兜底）

即使发送侧做了抑制和取消，在 P2P 直连与 Relay 中转并行（含小载荷 Hedging 与大载荷 Handoff）下，网络乱序仍可能发生。必须在协议与接收端建立最终兜底：

1. **发送端单调序号与来源意图**：
   - 每个 Engine 实例维护本地持久化单调递增的发送序号 `send_seq`（`uint64`，跨重启单调不回退）。
   - 线协议 `rpc.Clip` / `wire.Clip` 及 Relay `Envelope` 携带可选字段：
     - `send_seq`（`uint64`，0 表示旧版对端未提供，向后兼容）；
     - `send_intent`（`automatic` | `explicit`，可选）。
2. **接收端（桌面与移动）乱序判定**：
   - Engine 为每个已信任发送设备维护内存态 `lastAutoAppliedSeq[peerID]`（仅在某条目通过自动应用成功写入本机剪贴板，或更高序号条目到达并获准应用时推进）。
   - 当来自同一 `peerID` 的新内容到达时：
     - **始终正常写入本地历史**（保证不丢任何记录，去重与存储策略不变）。
     - 在自动写入剪贴板（桌面 `tryApply()` / 移动 `autoApplyReceived`）前检查：若 `incoming.send_seq > 0 && incoming.send_seq < lastAutoAppliedSeq[peerID]`，说明这是发送端更早发出、但经慢通道（如 Relay）晚到的旧内容——**直接跳过自动写入系统剪贴板**（标记为仅历史可见 / 不覆写当前剪贴板）。
     - 对于旧版对端（`send_seq == 0`），退回现有到达顺序行为，保持 100% 协议兼容。

## 影响范围与兼容边界

- **移动端（`app/expo/`）**：
  - iOS：`UnicEngineModule.swift`（`OnAppEntersForeground` 入口意图检查、`applyReceivedToClipboard` 写前 `changeCount` 复检）。
  - Android：`UnicEngineHost.kt`（`ACTION_SEND*` 会话标记、`syncForegroundClipboard` 退出分享后的基线/提示处理、`applyReceivedToClipboard` 写前指纹复检）。
  - JS Store：`store.ts`、`SendSheetHost.tsx`（`share_session` 状态协调与 `pendingClipboardHint` 降级）。
- **Engine 与协议（`engine/`、`internal/wire/`、`internal/relaycrypto/`、`plugin/rpc/`）**：
  - `store` 新增持久化单调 `send_seq` 计数器；
  - `ReceivedContent` 新增投递来源类别（`live` vs `catchup`）与 `send_seq`；
  - `peerProcBackend` 支持 `explicit` 取消同目标在途 `local_system` 发送且不被反向 supersede；
  - 接收端 `BeginApply` / `tryApply` 增加 `send_seq` 防乱序保护。
- **兼容性**：新增协议字段全部为可选字段（零值回退旧行为），新旧版本设备混连无破坏性变更。

## 验收标准（端侧与核心）

1. **核心 `-race` 单测**：
   - 模拟同一发送端先发 A（`send_seq=1`，慢通道 Relay）再发 C（`send_seq=2`，快通道 P2P），验证接收端 C 先写入剪贴板，晚到的 A 仅入历史、不覆盖剪贴板。
   - 验证同目标在途 `local_system` 发送被后续 `explicit` 发送取消/让位，且 `local_system` 不能 supersede 排队中的 `explicit`。
   - 验证 `catchup` 离线补拉与未观测本机变更同时存在时，`BeginApply` 返回 `conflict` / 跳过自动覆写。
2. **端侧虚拟机复现回归（Android Emulator + iOS Simulator + 本地 `unicd` + 本地 `unic-relay`）**：
   - **回归用例 1（复现 1 修复）**：A 在手机剪贴板、B 在离线信箱（`relay_stored`）、`autoApplyReceived=true`，通过系统分享拉起 C -> 确认 `SendSheet` 正常展示且无系统剪贴板 B 弹窗遮挡；B 落入历史；本机剪贴板 A 未被 B 覆盖。
   - **回归用例 2（复现 2 修复）**：A2 在手机剪贴板，通过系统分享拉起并发送 C3 -> 电脑端 `@1` 为 C3；关闭 `SendSheet` 并切回主 App 后，旧剪贴板 A2 不得自动覆盖电脑端 C3。
   - **回归用例 3（正常打开 App，仅 A + B）**：A 在手机剪贴板、B 在离线信箱 -> 正常打开 App 后，A 先被观测入历史，B 入历史与接收列表但不覆写手机剪贴板上的 A。
