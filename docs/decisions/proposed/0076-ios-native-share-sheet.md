# 0076 · Send to selected devices from the iOS Share Extension

- 状态：已采纳，实现中
- **Date** — 2026-12-23
- **Scope** — The Unic action in the iOS system share sheet. Keep in-app Send To, the keyboard and Android unchanged.
- **Preview** — [Interactive walkthrough](../../../prototype/ios-native-share-sheet.html) and [SwiftUI preview](../../../prototype/ios-native-share-sheet.swift). Both use synthetic devices and simulated receipts.
- **Target** — [Mobile architecture](../../architecture/overview.md#expo-mobile-client-and-in-process-engine) and [iOS packaging](../../../app/ios/README.md#production-builds).

## The interaction

Follow Apple's [Share Extension guide](https://developer.apple.com/library/archive/documentation/General/Conceptual/ExtensibilityPG/Share.html) and [sheet guidance](https://developer.apple.com/design/human-interface-guidelines/sheets). The system provides the app chooser and the presentation context. Unic controls the extension content only.

1. In Photos, Files, Safari or another source app, choose Share and then Unic. iOS owns the system picker. Unic presents one native extension view over the source app. Show the preview as soon as metadata is available.
2. Tap one or more trusted devices. Tapping again deselects a device. Start with no selection. Show a checkmark, a clear border and the device name or count in the primary action. Do not send on selection, refresh, reconnect or presentation.
3. Tap Send once. Freeze the selection. Keep progress on each selected avatar. Show a spinner without a percentage until the Engine supplies byte counts. At the end of the write, keep the panel open for the receiver result.
4. Show the result on the same cards. Done closes the extension and returns to the source app. Keep the result visible until the user dismisses it. A failed target offers a targeted retry.

The existing [iOS Send To view](../../../app/expo/src/screens/SendSheet.ios.tsx) supplies the visual language. Keep the grouped background, compact preview, two equal columns, 12 pt gap, 18 pt card corners, 68 pt avatar rings, device badges and pixel cats. Use a 44 pt header action and a 52 pt minimum primary button above the safe area. Keep the heading and action fixed. Scroll the preview and devices together. Use the width provided by the extension, including iPad presentations. At accessibility sizes switch to one column and let the status wrap. Use a short action label if needed. VoiceOver reads the full name, selection and state. Announce phase changes and outcomes once.

Use the same tap-to-select interaction for one or several devices. This adds a confirmation tap compared with in-app direct send. It makes the recipients visible before any content leaves the device. Omit broadcast, pasteboard reads, composition and background-transfer controls. The source app has already supplied the content.

## What the user can trust

| Observation for the selected item and device | Presentation | Next action |
|---|---|---|
| Content still loading or trust unverified | Show progress or a specific blocked state | Disable Send. Retry a busy session or continue in Unic |
| Local save, queue admission or bytes in flight | Preparing, queued or sending | Wait or request a stop |
| Local write complete, receiver result pending | Waiting for confirmation | Keep the same panel and targets |
| `remote_received` | Received, with a checkmark | Done. This confirms the remote Engine commit only |
| `relay_stored` | Stored on Relay, with a cloud | Done. The recipient can collect it later |
| Terminal local write without receiver proof, lost operation or timeout | Receipt unconfirmed | Check the recipient or history before sending again |
| `remote_discarded` | Recipient declined, with the reported size reason if present | Review the receiving device |
| Confirmed retryable failure | Failed, with a reason | Retry only the failed item and device pairs |
| Some targets complete and others pending or failed | Keep all per-target outcomes visible | Never resend successful, Relay-stored or uncertain pairs automatically |

Use [submission and operation semantics](../../contracts/engine-contract.md#62-提交与操作) and the [Relay receipt contract](../../contracts/hybrid-relay-contract.md). A local save, an empty active-send list and 100% progress cannot establish delivery. Never claim that a receiver applied the item to its clipboard.

Before sending, Close discards the private draft. During transfer, prevent accidental dismissal. Close asks whether to stop outstanding work. Preserve receipts that win the race. Report uncertainty when stopping cannot be confirmed. If iOS terminates the extension, there is no promise of continued execution or automatic resend.

## Optional continuation in Unic

Expose **Unic ↗** in the header. Before submission, explain that the user must open Unic manually and ask for confirmation to keep the share. Atomically move each unsent draft into the existing App Group inbox under its lowercase UUID. If a move fails, identify the remaining items and offer to save those items again. Leave published items alone. The app consumes the inbox on activation and asks for a destination. Never transfer automatically. Disable continuation during active sends. After a local commit, point to the existing history record without importing another copy.

Apple [documents URL opening](https://developer.apple.com/documentation/foundation/nsextensioncontext/open(_:completionhandler:)) for specific extension points. It does not promise this capability to Share Extensions. The previous [controller](../../../app/expo/targets/share/ShareViewController.swift) located `UIApplication` through the responder chain. Remove that dependency. Only offer a direct launch where the OS documents support for the extension point. Keep manual opening functional without a URL, notification permission or network connection. Any supported launch signal must carry no shared content.

## Implementation boundary

The [in-app host](../../../app/expo/src/screens/SendSheetHost.tsx) imports staged shares and presents the React Native sheet. This requires the containing app to run. A picker that only writes to that queue cannot report a remote receipt while the app is suspended. A separate Swift transport would duplicate pairing, policy and delivery logic.

**Approved change to [0035](0035-ios-keyboard-live-sync.md)** — Allow `.Share` to link the single app-embedded dynamic UnicCore framework and own the existing profile while the extension is visible. Keep exclusive ownership and the existing [Engine lifecycle](../../contracts/engine-contract.md#4-生命周期). No public Engine API or wire change is proposed.

1. Host SwiftUI directly in the existing iOS 17+ `ShareViewController`. Preserve `exportJs: false`. Reuse the [keyboard linkage pattern](../../../app/expo/plugins/withKeyboardUnicCore.js) without embedding another framework or importing keyboard clipboard logic. Resolve the variant-specific App Group from the containing app ID, stripping `.Share`. Never initialize a second profile.
2. Start one short-lived `MobileEngine` off the main thread. Set `extension_mode` and mark clipboard observation and application unavailable. Reuse the [Shortcuts](../../../app/expo/modules/unic-engine/ios/ShortcutSyncCoordinator.swift) startup pattern and [keyboard](../../../app/expo/targets/keyboard/KeyboardEngineSession.swift) ownership rules. Omit app-only background task APIs. Require an initialized profile. Bound contention retries with the main app, keyboard or Shortcuts. Do not steal the lock or open another instance after an unconfirmed close. Keep the Share Extension out of [keyboard resource attribution](../../../bindings/mobile/resource.go).
3. Read trusted devices from `ListDevices`. A Shortcuts snapshot may supply display names while loading. Revalidate every selection against live trust before dispatch. If trust changes, require a fresh selection. Keep card order stable while refreshing connection labels. Only the Engine decides actual routes. Keep explicit selection possible for a trusted device whose LAN reachability is unknown.
4. Stage each provider once using the existing file and text rules. Keep working directories invisible to the host's [UUID inbox scan](../../../app/expo/modules/unic-engine/ios/IncomingShare.swift). Retain the 20-provider, 64-entry, 4 GiB pending and 256 KiB per-text limits. Account for concurrent drafts. Stream file copies, downsample previews, and never load an entire movie into memory. Surface unreadable items before submission. Keep the original bytes and names. Share metadata and identifiers stay out of logs, URLs and telemetry.
5. On Send, [commit each item locally](../../../bindings/mobile/shared_content.go) with a stable item ID and `deviceIDsJSON: ""`. Require a retained history ID. If local policy prevents retention, explain that the item cannot be sent and stop. Check for cancellation again after this non-cancellable import. Submit [ResendHistoryItem](../../../bindings/mobile/engine.go) with that ID, a fresh request ID, `cancel_on_context: true`, a [live cancel token](../../../bindings/mobile/cancel.go) and the exact nonempty trusted selection. Keep the token until the operation ends. This preserves the [SendHistory policy](../../contracts/engine-contract.md#63-device-selection-and-temporary-transfer). A retry reuses the history ID. Never repeat the local commit with changed targets. Compared with the current app import, this defers saving until Send or a confirmed handoff. Closing an untouched draft leaves no new history.
6. Observe only the returned operation IDs. Reconcile event notifications through `GetOperation` and recover missed events from the same live instance. Serialize items for each recipient so a later item cannot supersede a waiting send. Track results by item and recipient. Show a received count for a batch and report success only when every pair is confirmed. Never infer an outcome from another instance's in-memory operation ID.
7. Ignore callbacks from earlier requests. On dismissal, cancel outstanding work, release subscriptions and file handles, and close the owned Engine before completing or cancelling the extension request once. Remove only this session's private staging. Reclaim abandoned drafts only after checking that no writer owns them. An interrupted draft must never appear as an app send request. Preserve committed history and explicitly published inbox items. No background task can guarantee completion.

## Evidence needed for adoption

- Extend the [iOS transfer UX coverage](../../../app/expo/e2e/transfer-ux/README.md) from a real source app. Check the foreground app before, during and after the share, including a cold Unic launch state. Verify no unsolicited clipboard read, app launch, save on cancellation or reopened sheet.
- Reuse the [cross-app delivery runner](../../../e2e/mobile-to-desktop/README.md) for a selected receiver and an unselected control. Observe one correct delivery, zero deliveries before Send and none to the control. Include text, URL, photo, file, movie, mixed providers, a duplicate tap, partial failure and retry.
- On a signed device, check app, keyboard and Shortcuts contention, revocation, Relay-only storage, a missing receipt, file limits, interruption and manual handoff. Reopen the app twice and verify no duplicate import or transmission. Measure first usable frame, peak footprint, transfer duration and profile release separately. Keyboard measurements cannot establish Share Extension limits.
- Compare compact and regular presentations, dark appearance, long translations, Dynamic Type, Reduce Motion and VoiceOver. Retain revision-bound screenshots and replay evidence. Prototype timers and preview images establish no live transfer result.
