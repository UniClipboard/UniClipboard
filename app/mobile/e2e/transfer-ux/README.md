# iOS Transfer UX & Send/Receive Feedback E2E Suite

End-to-end acceptance suite for iOS transfer progress presentation (bottom floating dock +
minimalist in-flight Transfer Sheet, with no in-history placeholder or sending progress cards)
and the 2×2 matrix of
**Auto-copy on receive** (`收到自动复制` / `settings-auto-apply`) ×
**Auto-send on copy** (`复制自动发送` / `settings-auto-push`).

Design reference prototype:
[`docs/prototypes/ios-transfer-ux-redesign.html`](../../../../docs/prototypes/ios-transfer-ux-redesign.html).

## Cases Covered

| Case ID | Auto-Copy | Auto-Send | Layout | Scenario & Key Assertions |
|---|---|---|---|---|
| **TX-01** | ON | — | Grid | Receive short text → #1 card lands, bottom pure-info pill ("已收到并自动复制") with **no Copy button**, auto-dismisses, iOS system clipboard updated automatically. |
| **TX-02** | OFF | OFF | Grid | Check the local sentinel after receipt and before tapping Copy. Verify the copy confirmation, removal of both Copy buttons and the new iOS clipboard value. |
| **TX-03** | ON | ON | Grid | Verify large-file reception surfaces via the bottom floating dock with no in-grid placeholder or sending card overlay, then lands as the matching file card without Copy actions. |
| **TX-04** | — | — | Grid | Receive large file in Grid layout → compact floating bottom dock appears immediately (no in-grid placeholder) and stays visible when scrolled down; tapping opens minimalist **Transfer Sheet** (`传输中`); asserts **no** Segmented Tabs, **no** Receive Preferences switch, **no** Recently Completed section, **no** "Continue in Background" button; sheet auto-closes when all transfers finish. |
| **TX-05** | ON | ON | Grid | Verify automatic capture or tap Read & Send and check its confirmation pill. Both paths require a matching card, no Quick Send action and exact desktop delivery. |
| **TX-06** | — | OFF | Grid | Read the local clipboard and verify the History card. Check that the desktop has no matching text before opening Send To and again before selecting the device. Tap the connected device and verify delivery. |
| **TX-07** | ON | ON | Grid | Send a file from iOS History while receiving a second file. Verify no in-history sending or receiving placeholder card appears; check the two-task dock and both sheet rows. Cancel only the receive. Require a `remote_discarded` receipt, continued send progress, automatic sheet dismissal and a verified file on the desktop. |
| **TX-08** | ON | ON | Grid | Interrupt an iOS send after the desktop receives part of the file. Observe the failed send via dock and sheet (no in-history sending overlay), reconnect the same peer, tap Retry once in the failed row and verify renewed progress and the complete file on the desktop. |
| **TX-09** | OFF | — | List | Switch Home to **List** layout → receive large file uses **bottom floating dock** (`home-transfer-dock`, no in-list placeholder row so zero height jump), completes into real list row with Copy CTA parity. |
| **TX-10** | ON | ON | Grid | 从历史发送文件，保留「发送到」面板并回到主屏幕。桌面端继续收包并收完文件后，回到原面板核对「已发送」和文件摘要。 |
| **TX-10** `--relay-lab` | OFF | OFF | Grid | 接收设备保持离线。中转确认最后一块前回到主屏幕，在后台完成暂存后核对原面板显示「已暂存中转」。 |

## Required `testID` Contract (Implementation Targets)

The mobile E2E flows use these iOS `testID`s.

| Element | `testID` | Notes |
|---|---|---|
| Inline card Copy CTA (Auto-copy OFF) | `history-card-copy-cta` | Only rendered when `autoApplyReceived === false` and receipt unapplied |
| Inline card Auto-copied badge (Auto-copy ON) | `history-card-auto-copied` | Pure status badge, non-actionable |
| Unified bottom feedback pill | `home-transfer-feedback-pill` | Pure info or actionable pill above tab bar |
| Bottom feedback Copy CTA | `home-transfer-feedback-copy` | Only present when `autoApplyReceived === false` |
| Bottom feedback Quick Send CTA | `home-transfer-feedback-send` | Only present when `sync.automatic === false` after local capture |
| Bottom floating live transfer dock | `home-transfer-dock` | Shown for any active or failed send/receive in Grid and List layouts; tapping opens Transfer Sheet |
| Minimalist Transfer Sheet container | `transfer-sheet` | Ephemeral in-flight sheet only |
| Transfer Sheet title | `transfer-sheet-title` | "传输中" / "Transferring" |
| Transfer Sheet close button | `transfer-sheet-close` | Single circular `×` |
| Transfer Sheet task row | `transfer-sheet-row-<id>` | Background-fill task card |
| Transfer Sheet cancel button | `transfer-sheet-cancel-<id>` | Single `×` cancel |
| Transfer retry button | `transfer-retry` | The dock opens the sheet. The failed send row resubmits the history item. |
| Removed legacy elements (asserted absent) | `history-receiving-placeholder`, `history-card-sending-<id>`, `transfer-tab-all`, `transfer-tab-send`, `transfer-tab-recv`, `transfer-sheet-auto-apply`, `transfer-sheet-recent`, `transfer-continue-background` | Must not appear in history cards/rows or Transfer Sheet |

## Running the Suite

Use a booted disposable iOS Simulator with the Release `app.uniclipboard.UniClipboard.dev`
`.app` and `ClipboardFixture.app`. Follow the [build steps](../conflict/README.md)
and install the [locked mobile E2E dependencies](../../../../e2e/mobile/README.md).
Use English or Simplified Chinese for the UI assertions. The controller checks
both bundle identifiers and executables, then verifies the booted simulator
UUID before it removes an existing isolated Shell and installs both apps.

For desktop TX-03, TX-04 and TX-07 through TX-10, including a full suite run, use the existing
[body pacing fixture](../../../../e2e/ios-sync-latency/README.md) on Apple silicon.
Build the simulator app copy and a private daemon with the same overlay from
the same checkout. Start with the original Release app in `IOS_APP_PATH` and
the matching `unic` and `derp` binaries in `$WORK/bin`.

```sh
bash e2e/ios-sync-latency/prepare-paced-app.sh "$IOS_APP_PATH" "$WORK/paced"
mkdir "$WORK/tx-bin"
cp "$WORK/bin/unic" "$WORK/tx-bin/unic"
go build -trimpath -overlay="$WORK/paced/overlay.json" \
  -o "$WORK/tx-bin/unicd" ./app/service/cmd/unicd
IOS_APP_PATH="$WORK/paced/$(basename "$IOS_APP_PATH")"
```

Run the full suite from the repository root.

```sh
python3 -B app/mobile/e2e/transfer-ux/run.py \
  --device "$IOS_SIMULATOR_UUID" \
  --app "$IOS_APP_PATH" \
  --fixture "$IOS_FIXTURE_PATH" \
  --bin-dir "$WORK/tx-bin" \
  --derp-bin "$WORK/bin/derp" \
  --output "$WORK/ios-transfer-ux-run"
```

在支持灵动岛的模拟器上，追加 `--case TX-10 --record-video` 验证后台发送。
同时追加 `--case TX-07 --case TX-08` 可验证并发取消和重试。TX-03、TX-04 和
TX-09 只需给模拟器应用限速。纯文本场景可用普通构建。

单独验证 TX-10 的 HTTP Relay 路径时，用本地中转和离线接收方替代桌面进程。
此路径可以使用普通 Release 模拟器构建。每次运行都要指定新的输出目录。

```sh
CGO_ENABLED=0 GOWORK=off go build -o "$WORK/bin/latency-lab" ./e2e/ios-sync-latency/lab
python3 -B app/mobile/e2e/transfer-ux/run.py \
  --device "$IOS_SIMULATOR_UUID" \
  --app "$IOS_APP_PATH" \
  --fixture "$IOS_FIXTURE_PATH" \
  --derp-bin "$WORK/bin/derp" \
  --relay-lab "$WORK/bin/latency-lab" \
  --case TX-10 --record-video --output "$WORK/ios-transfer-ux-relay"
```

以下命令仅验证纯文本场景。

```sh
python3 -B app/mobile/e2e/transfer-ux/run.py \
  --device "$IOS_SIMULATOR_UUID" \
  --app "$IOS_APP_PATH" \
  --fixture "$IOS_FIXTURE_PATH" \
  --bin-dir "$WORK/bin" \
  --derp-bin "$WORK/bin/derp" \
  --output "$WORK/ios-transfer-ux-tx01" \
  --case TX-01 --case TX-02
```

Use a fresh `--output` directory. Each run writes `receipt.json` and separate
mobile E2E artifacts for each step. The controller passes fixture variables
through the child environment. It compares the complete expanded iOS fingerprint
with the single pending desktop request in memory before either side approves.
It never saves the raw hierarchy. The private profile and receive directory
are siblings in a temporary directory. With `--record-video`, recording starts
after pairing and after the fixture clears the pasteboard again. Keep the
output private.

## Case coordination

Each case launches the Shell with the private DERP and pacing environment.
One mobile CLI session sets and verifies both preferences, returns to Home
and runs the case. Closing that session can terminate the app. The flow writes
`ready` under its private `TX_SIGNALS` directory after preparing the UI.
The controller waits up to 90 seconds for that signal and up to 45 seconds
for the paired peer to connect. It writes the foreground pasteboard for
TX-02, TX-05 and TX-06, then signals `start`. An early exit or timeout fails
the case before injection.

TX-01 and TX-02 check the iOS pasteboard separately. TX-02 blocks the Copy
tap until the controller confirms that the local sentinel survived receipt.
TX-04 seeds 16 synthetic entries after Home is ready. The flow signals
`grid-ready` when the last card appears. Only then does the file transfer start.
TX-09 waits for a list row or, with empty history, confirms the selected List
menu item before signaling `ready`. It restores Grid after copying the file.
TX-03, TX-04 and TX-09 match the file stem because the grid displays the
extension separately. The controller sends to the paired peer and requires
`remote_received` as well as a passing UI flow.

TX-05 and TX-06 query remote text history for the paired device. The list
contains metadata only. The controller reads matching `text/plain` parts
with `unic history show ID --part N` and compares the bytes in memory.
TX-06 checks for premature delivery before opening Send To. It checks again
throughout a two-second observation window with the device picker open and
the peer connected. Only then may the flow tap the device. Both cases require
the desktop to receive the exact synthetic text before the mobile session exits.

## 发送、取消和重试的验收证据

TX-07、TX-08 和 TX-10 的桌面路径在首页就绪后向 iOS 发送唯一的合成文件，要求收到
`remote_received`。长按历史中的文件，将它发回唯一连接的设备。TX-07 和
TX-08 检查历史卡片上没有发送浮层，并在 `home-transfer-dock` 显示发送进度后
发出 `sending`。控制器通过私有 Unix 套接字调用 `/v1/operations?active=true`，
核对配对设备和接收字节数。

- TX-07 starts the second file only after this check. The flow selects the
  receive row by direction because the sheet can reorder rows during progress.
- TX-08 stops only the private daemon. The flow signals `failed` when the
  named send row offers Retry. The controller restarts the daemon, verifies
  its PID and the original peer connection, and rejects delivery before Retry.
  It then signals `connected`. The flow signals `retrying` after the tap.
  The controller requires a second partial receive on the restarted daemon.
  Retrying a failed receive only refreshes the list, so this case must
  exercise a failed **send**.
- TX-10 保持「发送到」面板打开。桌面收到超过三分之一的文件后，模拟器回到主屏幕。
  控制器记录两次递增的接收字节数，等待桌面收完文件，并通过模拟器的 `EngineLifecycle`
  日志确认本次切入后台后引擎已释放，再打开原应用。桌面连接状态可能滞后，仅作对照。
  原设备卡片应显示「已发送」，没有重试操作。用 `verification.mp4` 人工核对灵动岛
  百分比递增，且回到应用前已自动收起。模拟器静态截图可能省略灵动岛。
  此路径只使用 P2P，关闭了 HTTP Relay 和 LAN Direct。
- TX-10 的 `--relay-lab` 路径在隔离目录中配对，预置一张合成 PNG，仅启动发送方。
  本地中转延迟 10 秒确认最后一块。控制器核对切入后台的时间落在这次请求内，
  所有上传分块都已确认，接收方没有发出 ACK。引擎释放后再打开应用，
  核对原设备卡片显示「已暂存中转」。录像中，等待最后一块确认时灵动岛应保持显示，
  确认后应在返回应用前收起。

The signals are private, per-case files under `TX_SIGNALS`. For desktop runs, the controller
checks the received file name, size and peer with `unic recv list`, then hashes
the bytes from `unic recv show`. The receipt includes the partial byte count,
final byte count and verified SHA-256. The original local history entry cannot
satisfy this check.

The default file size is 24 MiB. The controller disables LAN Direct and Relay
on the private daemon for these runs. It sets body read rates for about 16
seconds of iOS reception and 26 seconds of desktop reception. These rates
give the UI time to react. Ordinary builds ignore the rates. Missing a
required intermediate state fails the case even if the file arrives.
