# 0046 执行计划 · 移动端并发同步冲突优先级与跨端防乱序覆盖

- 落地文档：[流水线与本机历史](../architecture/pipeline.md)、[仓库总览](../architecture/overview.md)、[流水线提交契约](../contracts/pipeline-contract.md)、[Engine 公共契约](../contracts/engine-contract.md)、[混合中转同步契约](../contracts/hybrid-relay-contract.md)、[同步后端业务契约](../contracts/sync-backend-contract.md)
- 日期：2026-12-04
- Status: Landed and archived (2026-12-04). Core `-race`, cross-route native X11 clipboard E2E-04, and Android/iOS E2E-01/E2E-02 passed; remaining runtime limits are recorded below.

## 总体策略与分期

按“**立竿见影止血 → 发送侧调度对齐 → 协议层防乱序兜底 → 端侧验收与文档落地**”拆分为 4 个可独立提交、独立验收的阶段：

| 阶段 | 优先级 | 目标 | 主要落点 | 独立验收方式 |
|---|---|---|---|---|
| **Phase 1** | P0 | 移动端 `share_session` 抑制态 + 前台定序 + 写前复检 | `app/expo/`（iOS Swift / Android Kotlin / JS Store） | Android Emulator + iOS Simulator 回归复现 1 & 复现 2 |
| **Phase 2** | P1 | Engine 区分 `live`/`catchup` + 发送侧显式优先与取消在途自动发送 | `engine/`、`bindings/mobile/` | `go test -race ./engine/...` and `(cd bindings && go test -race ./mobile/...)` |
| **Phase 3** | P1 | 持久化单调 `send_seq` + 协议可选字段 + 接收端防乱序覆写 | `internal/store/`、`internal/wire/`、`internal/relaycrypto/`、`plugin/rpc/`、`engine/`、`internal/clipboardintegration/` | `go test -race ./...` + 慢 Relay / 快 P2P 乱序 E2E |
| **Phase 4** | P2 | 全量双端虚拟机实测回归 + 契约与活文档更新 | `docs/contracts/`、`docs/architecture/`、`docs/exec/` | E2E-01 through E2E-04 and `go run ./tools/docscheck` |

---

## Phase 1 · 移动端入口意图隔离与本机剪贴板保护（P0）

**目标**：直接根治端侧复现 1（离线信箱 B 覆盖未观测的 A 并遮挡 `SendSheet`）与复现 2（旧剪贴板 A 在分享 C 之后补发覆盖电脑端 C）。

### 1.1 iOS 入口意图识别与写前复检
- **文件**：
  - `app/expo/modules/unic-engine/ios/UnicEngineModule.swift`
  - `app/expo/modules/unic-engine/ios/IncomingShare.swift`
- **改动**：
  1. 在 `OnAppEntersForeground` 中调整顺序：先检测 `IncomingShare().list()` 是否非空（或是否由 `<bundleID>://share` 唤起）；若是，标记本次前台进入为 `shareSessionActive = true`，**跳过本次 `probePasteboardIfNeededLocked()`**，直接发送 `onIncomingShare`，避免在分享流中弹出 iOS 粘贴权限窗或自动同步 A。
  2. 新增原生方法 `setShareSessionActive(active: Bool)` 供 JS 层在 `SendSheet` 打开/关闭时同步状态；离开 `share_session` 时，如检测到 `UIPasteboard.general.changeCount` 相比上次观测有变化，只记录基线或发轻量提示事件（不触发自动外发）。
  3. 在 `applyReceivedToClipboard` 真正写入 `UIPasteboard.general` 之前，校验当前 `UIPasteboard.general.changeCount` 是否与 `lastProbedChangeCount` / `lastAppliedChangeCount` 一致；若不一致（说明存在未观测的本机新内容 A），主动调用 `reportApplyResult(outcome: "deferred", error_code: "conflict")` 并中止覆写。

### 1.2 Android 入口意图隔离与退出分享防补发
- **文件**：
  - `app/expo/modules/unic-engine/android/src/main/java/app/uniclipboard/engine/UnicEngineHost.kt`
  - `app/expo/modules/unic-engine/android/src/main/java/app/uniclipboard/engine/UnicEngineModule.kt`
- **改动**：
  1. 当 `MainActivity` 收到 `ACTION_SEND` / `ACTION_SEND_MULTIPLE`（冷启动或 `onNewIntent`）时，标记 `shareSessionActive = true`。
  2. `syncForegroundClipboard` 在 `shareSessionActive == true` 时跳过自动 `observeClipboard(mode: "change")`；退出分享会话时，若剪贴板仍停留在分享前复制的旧内容 A，将其刷新为 `baseline`（或仅发手动提示事件），禁止在切回主界面后自动补发旧 A 覆盖刚发出的 C。
  3. 在 `applyReceivedToClipboard` 写入 Android `ClipboardManager` 前增加复检：
     - 若 `shareSessionActive == true`，直接返回 `deferred/conflict` 跳过写入；
     - 否则读取当前剪贴板指纹，若与 `lastObservedFingerprint` / `lastAppliedFingerprint` 不一致（本机有未观测的新内容 A），上报 `ApplyOutcomeDeferred`（`conflict`）并先观测保护 A，绝不覆盖。

### 1.3 JS Store 协同状态
- **文件**：
  - `app/expo/src/screens/SendSheetHost.tsx`
  - `app/expo/src/engine/store.ts`
  - `app/expo/src/engine/nativeModule.ts`
- **改动**：
  1. `SendSheetHost` 在 `request` 入队（或开始导入 `IncomingShare`）时调用 `setShareSessionActive(true)`，`didDismiss` 且队列为空时调用 `setShareSessionActive(false)`。
  2. `store.ts` 的 `refreshReceived` 在 `shareSessionActive === true` 时跳过 `autoApplyReceived` 自动写入（仍更新 `received` 列表与历史，保持用户可手动点复制）。
  3. `onClipboardChanged` 监听器在 `shareSessionActive === true` 时不触发自动 `readSystemClipboardAndCommit`，仅在退出分享后按需保留 `pendingClipboardHint`。

### Phase 1 验收
- TypeScript check: `npm --prefix app/expo run type-check`.
- 原生编译：Android Gradle 与 iOS Simulator 构建通过。
- Re-run reproductions 1 and 2 on Android Emulator and iOS Simulator.

---

## Phase 2 · Engine 离线补拉分类与发送侧显式优先（P1）

**目标**：让 Engine 明确区分“离线信箱补拉”与“实时到达”，并在发送侧确保显式发送 C 绝不被同目标的自动发送 A 阻塞或取代。

### 2.1 区分实时到达（`live`）与离线补拉（`catchup`）
- **文件**：
  - `engine/types.go`、`engine/receive.go`、`engine/relay.go`
  - `bindings/mobile/`（透传 `delivery_mode` 到移动端 JSON DTO）
  - `app/expo/src/engine/types.ts`、`app/expo/src/engine/store.ts`
- **改动**：
  1. 在 `ReceivedContent` 与内部 `receiveRequest` 新增 `DeliveryMode`（`"live"` | `"catchup"`，默认 `"live"`）。
  2. The path that first admits an assembly sets its mode. A pending mailbox query sets `catchup`. A live WebSocket event or P2P receive path sets `live`.
  3. 移动端 `refreshReceived` / 原生自动应用逻辑：对于 `DeliveryMode == "catchup"` 且本会话已有本机剪贴板变更的条目，默认仅入历史与接收列表，不自动覆写本机剪贴板。

### 2.2 发送侧显式优先与取消同目标在途自动发送
- **文件**：
  - `engine/peersend.go`、`engine/relay.go`、`engine/backend.go`
- **改动**：
  1. 为 `peerJob` 与 `peerQueue` 记录当前在途任务的 `manual bool`（`explicit` vs `local_system`）与 `cancel context.CancelFunc`。
  2. 入队策略调整：
     - 若新任务是 `local_system`（`!manual`），且 `q.pending` 已是 `explicit`（`manual`），**不得 supersede `explicit` 任务**（直接丢弃本次自动排队或标记 `superseded`）。
     - 若新任务是 `explicit`（`manual`），不仅 supersede `q.pending` 中的 `local_system` 任务，且若当前在途任务 `q.active` 是 `local_system`（特别是走 Relay 上传的慢任务），主动调用 `q.active.cancel()` 取消该在途自动发送并释放 Relay 预留，让 `explicit` 任务立即接管通道。

### Phase 2 验收
- Run the two-Engine send-priority and Relay catch-up E2E under `-race`.
  1. 在途慢速 `local_system`（P2P / Relay）被后续同 peer `explicit` 发送取消，最终对端收到 `explicit`。
  2. 排队中的 `explicit` 不会被后续 `local_system` 反向 supersede。
  3. `pollPending` 离线补拉条目携带 `DeliveryMode == "catchup"`。
- Run `go test -race ./engine/...` and `(cd bindings && go test -race ./mobile/...)`.

---

## Phase 3 · 跨通道防乱序覆盖（单调 `send_seq` + 接收端保护）（P1）

**目标**：彻底兜底 P2P 与 Relay 并发下的网络乱序（“慢 A 后到达电脑，覆盖快 C”），并保持对旧版对端 100% 向后兼容。

### 3.1 持久化单调发送序号 `send_seq`
- **文件**：
  - `internal/store/`（SQLite meta 表或单调计数器 `NextSendSeq()`）
  - `engine/submission.go`、`engine/restore.go`
- **改动**：
  1. 在 SQLite 中持久化本地单调递增的 `send_seq`（`uint64`），每次触发跨端同步派发（`ObserveClipboard` 自动发送、`CommitContent` 显式发送、`SyncRestoredHistory` / `ResendHistoryItem`）分配一个新的严格递增 `send_seq`。
  2. 跨进程重启后继续单调递增，不依赖系统时钟。

### 3.2 协议可选字段透传（向后兼容）
- **文件**：
  - `internal/wire/wire.go`（`wire.Clip` 新增可选 `SendSeq uint64`、`SendIntent string`）
  - `plugin/rpc/send.go`（`rpc.Clip` 新增对应可选字段）
  - Relay uses its existing encrypted `wire.Clip` header. The signed outer envelope stays unchanged.
  - `internal/plugins/tailcat/`、`engine/peersend.go`、`engine/peerrecv.go`、`engine/relay.go`
- **改动**：
  1. Direct and Relay routes carry `SendSeq` and `SendIntent` in `wire.Clip`. Engine sends the optional `rpc.Clip` fields to opted-in in-process backends.
  2. 接收端解码并透传到 `receiveRequest` 与 `ReceivedContent`；旧版对端未携带时默认为 `0` / `""`。

### 3.3 接收端（桌面与移动）防乱序自动应用
- **文件**：
  - `engine/receive.go`、`engine/clipboard.go`
  - `internal/clipboardintegration/clipboard.go`
- **改动**：
  1. Engine 维护内存态 `lastAutoAppliedSeq map[DeviceID]uint64`。
  2. 任何通过准入的远端内容（无论乱序与否）**始终完整写入本地历史**（保证不丢数据）。
  3. 自动应用路径（桌面 `tryApply()` 调用 `BeginApply`、移动端 `autoApplyReceived`）：
     - 若 `r.SendSeq > 0 && r.SendSeq < lastAutoAppliedSeq[r.PeerID]`，判定为“早发晚到的过期内容”，跳过自动写入系统剪贴板（标记为无需自动应用 / 静默保留在历史），不覆盖当前剪贴板上的更新内容 C。
     - 当 `r.SendSeq > lastAutoAppliedSeq[r.PeerID]` 且自动应用成功时，推进 `lastAutoAppliedSeq[r.PeerID] = r.SendSeq`。
     - 当 `r.SendSeq == 0`（旧版对端）时，完全保持既有按到达顺序应用的兼容行为。

### Phase 3 验收
- Run the CLI and service cross-route ordering E2E under `-race`.
  1. 模拟发送端先发 A（`send_seq=1`，慢 Relay 延迟到达）、再发 C（`send_seq=2`，快 P2P 先到达）→ 接收端历史同时包含 C 与 A，剪贴板最终停留在 C，不被晚到的 A 覆盖。
  2. 模拟旧版对端（`send_seq=0`）→ 保持原有到达顺序应用，无回归。
  3. 验证 `internal/relaycrypto` 确定性向量测试全绿。
- 运行 `go test -race ./...`。

---

## Phase 4 · 端侧虚拟机回归、契约同步与文档落地（P2）

### 4.1 端侧虚拟机回归矩阵（必跑）
搭建与复现基线一致的真实环境（Android Emulator `Pixel_8` + iOS Simulator `iPhone 17 Pro` + 本地 `unicd` + 本地 `unic-relay`）：

| 用例 | 场景 | 通过标准 |
|---|---|---|
| **E2E-01** | A 在手机剪贴板 + B 在 Relay 离线信箱（`relay_stored`）+ `autoApplyReceived=true` + 系统分享拉起 C | `SendSheet` 正常展示且无 B 剪贴板预览遮挡；B 落入历史；手机剪贴板 A 未被 B 覆盖 |
| **E2E-02** | A 在手机剪贴板 + 系统分享拉起并发送 C + 关闭 `SendSheet` 切回主 App | 电脑端最新记录与剪贴板始终为 C，旧剪贴板 A 不得自动补发覆盖 C |
| **E2E-03** | 无分享（仅 A 在手机剪贴板 + B 在离线信箱），正常打开 App | A 先被观测入历史；B 入历史与接收列表，不覆写手机剪贴板上的 A |
| **E2E-04** | 人为延迟 Relay 通道使 A（`send_seq=1`）晚于 P2P 的 C（`send_seq=2`）到达电脑 | 电脑端历史包含 A 和 C，但系统剪贴板保持为 C |

### 4.2 契约与活文档更新
- 更新契约：
  - `docs/contracts/pipeline-contract.md`（入口意图优先级与 `DeliveryMode`）
  - `docs/contracts/engine-contract.md`（`ReceivedContent` 新字段与 `BeginApply` 乱序行为）
  - `docs/contracts/hybrid-relay-contract.md` and `docs/contracts/sync-backend-contract.md` (optional `send_seq` and `send_intent` in clip headers).
- 全部阶段落地并完成端侧回执后，按 `/unic-maintain-docs` 流程将结论并入 `docs/architecture/pipeline.md` 与 `docs/architecture/overview.md`，归档 0046，并运行 `go run ./tools/docscheck`。
- 创建 PR 前按仓库规则运行 `docs-site-reviewer` 检查对外文档一致性。

---

## 验收回执（2026-12-04）

| 阶段 / 用例 | 结果 | 关键证据与可复跑命令 |
|---|---|---|
| **Phase 1 · Android 后台剪贴板保护（Overlay）** | **PASS** | `emulator-5560` 授予 `SYSTEM_ALERT_WINDOW` 运行 `python3 -B app/mobile/e2e/conflict/run.py --platform android --device emulator-5560 --grant-overlay ...`：分享期间暂停自动捕获与自动写入（E2E-01、E2E-02 通过），退出后手动复制 B 到系统剪贴板验证通过。 |
| **Phase 1 · Android 后台剪贴板保护（Shizuku）** | **NOT_RUN（运行时）** | `ClipboardUserService.kt` / `ShizukuClipboardController.kt` / `AndroidClipboardVersion.kt` 已实现空剪贴板 / 无法读取 / 不支持非空内容区分及分享态抑制，并随 `./gradlew :app:assembleRelease` 编译通过；当前模拟器未安装 Shizuku 服务，需在已启 Shizuku 的设备上补测运行时行为。 |
| **Phase 2 · 发送队列契约 & Relay 取消竞态** | **PASS** | `TMPDIR=/private/tmp go test -race ./engine -run 'TestExplicitSendPreservesRelayCommitE2E|TestExplicitSendPriorityAndRelayCatchupE2E' -count=1 -v` 全绿（覆盖单块与 3 分块最后一块已提交但回执未到时发 C 仍保留并收到 A，sender `DELETE` 计数为 0）。 |
| **Phase 3 · 协议兼容 & 多设备自动应用** | **PASS** | `TMPDIR=/private/tmp go test -race ./engine -run '^TestAutomaticClipboardIgnoresStaleReceiptFromAnotherPeerE2E$' -count=1 -v`、`TMPDIR=/private/tmp go test -race ./engine/... ./internal/clipboardintegration/... ./internal/store/... ./internal/wire/... ./internal/relayclient/... ./internal/relaycrypto/... ./plugin/rpc/... ./internal/session/...`、`(cd bindings && go test -race ./mobile/...)`、`npm --prefix app/expo run type-check` 全绿；新旧版本双向传输与旧版 RPC 插件兼容验证通过。 |
| **Phase 4 · Android E2E-01 / E2E-02** | **PASS** | `emulator-5560`（Overlay 权限开启）：E2E-01 确认 `relay_stored`、`relay_acknowledgements=1`、分享面板无遮挡、手机剪贴板保持 A、B 入历史；E2E-02 确认桌面历史与隔离 AppKit 桌面剪贴板保持 C，旧 A 未覆盖（宿主机系统剪贴板未触碰）。 |
| **Phase 4 · iOS E2E-01 / E2E-02** | **PASS** | `Unic 0046 Replay`（iOS 26.3 Simulator）：E2E-01 经真实 iOS 系统分享面板拉起 `SendSheet`，确认 `relay_stored`、`relay_acknowledgements=1`、无系统粘贴弹窗遮挡、剪贴板保持 A、B 入历史；E2E-02 确认桌面历史与隔离 AppKit 桌面剪贴板保持 C，旧 A 未覆盖。 |
| **Phase 4 · Android & iOS E2E-03** | **PARTIAL（核心保护通过）** | 双端均确认 A 与 B 均入历史、B 进入接收列表（`Transfer results` 可见 `64.0 B`）、手机系统剪贴板保持 A 未被覆盖；历史列表排序中 A 仍显示在 B 上方（iOS 16+ 读取跨 App 剪贴板需等待用户确认系统「允许粘贴」弹窗，Relay 补拉 B 在弹窗确认前先入库；Android 冷启动聚焦前后的提交顺序仍使 A 的 `created_ms` 晚于 B）。 |
| **Phase 4 · 原生系统剪贴板 E2E-04** | **PASS** | 独立 Alpine ARM64 HVF 虚拟机（`Xvfb :99`）运行 `DISPLAY=:99 UNIC_E2E=1 UNIC_E2E_ISOLATED_SYSTEM_CLIPBOARD=1 go test -race ./e2e/cli -run '^TestRelayCrossRouteOrderingNativeClipboardE2E$' -count=1 -v -artifacts` 通过：`pending=1`（A 先提交到 Relay）→ `clipboard=process-fast-p2p-C`（C 先经 P2P 写入 X11 系统剪贴板）→ `receiver_history=2`、`catchup_sequence=1; automatic_write_blocked=true; manual_apply=available`、`pending=0`、`clipboard=process-fast-p2p-C`。 |
| **文档与归档检查** | **PASS** | `go run ./tools/docscheck` 通过（0 errors），0046 已落地至 `docs/architecture/pipeline.md`、`docs/architecture/overview.md` 及对应契约并归档至 `docs/decisions/archive/`。 |
