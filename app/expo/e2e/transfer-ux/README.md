# iOS Transfer UX & Send/Receive Feedback E2E Suite

End-to-end acceptance suite for the redesigned iOS transfer placeholder cards,
minimalist in-flight Transfer Sheet, and the 2×2 matrix of
**Auto-copy on receive** (`收到自动复制` / `settings-auto-apply`) ×
**Auto-send on copy** (`复制自动发送` / `settings-auto-push`).

Design reference prototype:
[`docs/prototypes/ios-transfer-ux-redesign.html`](../../../../docs/prototypes/ios-transfer-ux-redesign.html).

## Cases Covered

| Case ID | Auto-Copy | Auto-Send | Layout | Scenario & Key Assertions |
|---|---|---|---|---|
| **TX-01** | ON | — | Grid | Receive short text → #1 card lands, bottom pure-info pill ("已收到并自动复制") with **no Copy button**, auto-dismisses, iOS system clipboard updated automatically. |
| **TX-02** | OFF | — | Grid | Receive short text → iOS system clipboard stays unchanged (`LOCAL_SENTINEL`), **Copy button** shown on pill & #1 card; tapping Copy writes system clipboard, morphs to "已复制", and clears button. |
| **TX-03** | ON / OFF | — | Grid | Receive large file at top of Home → #1 **Placeholder Card** fills its card background as progress; **no duplicate bottom progress dock** while visible at top; morphs seamlessly into real file card at 100%. |
| **TX-04** | — | — | Grid | Receive large file & scroll down → compact floating bottom dock appears; tapping opens redesigned **Transfer Sheet** (`传输中`); asserts **no** Segmented Tabs, **no** Receive Preferences switch, **no** Recently Completed section, **no** "Continue in Background" button; sheet auto-closes when all transfers finish. |
| **TX-05** | — | ON | Grid | Local iOS clipboard changes → prompt CTA reads **"读取并发送"** (or auto-captures); after read, #1 card lands, pure-info pill confirms auto-send, desktop receives text. |
| **TX-06** | — | OFF | Grid | Local iOS clipboard changes → prompt CTA reads **"读取"**; after read, #1 card lands locally, desktop does **not** receive it automatically, bottom pill shows "已存入本机历史" + optional **[发送]** quick action; tapping **[发送]** delivers to desktop. |
| **TX-07** | — | — | Grid | Concurrent receive + send → both green receive placeholder card and blue sending card visible; bottom dock summarizes multi-task progress; opening Transfer Sheet lists both; canceling one removes it while the other finishes and auto-closes the sheet. |
| **TX-08** | — | — | Grid | Transfer interrupted mid-flight → card & dock show red failed state with **[重试]** action; restoring peer and tapping **[重试]** completes transfer to 100%. |
| **TX-09** | OFF | — | List | Switch Home to **List** layout → receive large file uses **bottom floating dock** (`home-transfer-dock`, no in-list placeholder row so zero height jump), completes into real list row with Copy CTA parity. |

## Required `testID` Contract (Implementation Targets)

The Maestro flows assert against these stable `testID`s on iOS:

| Element | `testID` | Notes |
|---|---|---|
| Receiving placeholder card / row | `history-receiving-placeholder` | Rendered at position #1 while receiving |
| Placeholder background progress fill | `history-receiving-placeholder-progress` | Full-card / full-row background fill |
| Placeholder cancel button | `history-receiving-placeholder-cancel` | Single `×` button |
| Sending card progress state | `history-card-sending-<id>` | Card-level background progress while sending |
| Inline card Copy CTA (Auto-copy OFF) | `history-card-copy-cta` | Only rendered when `autoApplyReceived === false` and receipt unapplied |
| Inline card Auto-copied badge (Auto-copy ON) | `history-card-auto-copied` | Pure status badge, non-actionable |
| Unified bottom feedback pill | `home-transfer-feedback-pill` | Pure info or actionable pill above tab bar |
| Bottom feedback Copy CTA | `home-transfer-feedback-copy` | Only present when `autoApplyReceived === false` |
| Bottom feedback Quick Send CTA | `home-transfer-feedback-send` | Only present when `sync.automatic === false` after local capture |
| Bottom floating live transfer dock | `home-transfer-dock` | Shown on multi-transfer, send, failure, or when scrolled past #1 |
| Minimalist Transfer Sheet container | `transfer-sheet` | Ephemeral in-flight sheet only |
| Transfer Sheet title | `transfer-sheet-title` | "传输中" / "Transferring" |
| Transfer Sheet close button | `transfer-sheet-close` | Single circular `×` |
| Transfer Sheet task row | `transfer-sheet-row-<id>` | Background-fill task card |
| Transfer Sheet cancel button | `transfer-sheet-cancel-<id>` | Single `×` cancel |
| Transfer retry button | `transfer-retry` | Shown on failed card / dock / sheet row |
| Removed legacy elements (asserted absent) | `transfer-tab-all`, `transfer-tab-send`, `transfer-tab-recv`, `transfer-sheet-auto-apply`, `transfer-sheet-recent`, `transfer-continue-background` | Must not exist in redesigned Transfer Sheet |

## Running the Suite

Use a booted disposable iOS Simulator with the Release `app.uniclipboard.shell`
`.app` and `ClipboardFixture.app` (same build steps as
[`../conflict/README.md`](../conflict/README.md)):

```sh
python3 -B app/expo/e2e/transfer-ux/run.py \
  --device "$IOS_SIMULATOR_UUID" \
  --app "$IOS_APP_PATH" \
  --fixture "$IOS_FIXTURE_PATH" \
  --bin-dir "$WORK/bin" \
  --derp-bin "$WORK/bin/derp" \
  --output "$WORK/ios-transfer-ux-run"
```

Run a subset of cases with `--case`:

```sh
python3 -B app/expo/e2e/transfer-ux/run.py \
  --device "$IOS_SIMULATOR_UUID" \
  --app "$IOS_APP_PATH" \
  --fixture "$IOS_FIXTURE_PATH" \
  --bin-dir "$WORK/bin" \
  --derp-bin "$WORK/bin/derp" \
  --output "$WORK/ios-transfer-ux-tx01" \
  --case TX-01 --case TX-02
```

Every run writes `receipt.json`, Maestro logs, and per-step screenshots under
`--output`.
