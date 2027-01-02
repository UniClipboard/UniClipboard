# 0087 Device connection status across desktop and mobile

Proposed on 2027-01-02 for [#3503](https://github.com/UniClipboard/UniClipboard/issues/3503).
See [connection refresh](../../architecture/identity-and-trust.md#device-connection-refresh),
[desktop devices](../../contracts/desktop-devices-plugins-contract.md),
[iOS extensions](../../contracts/ios-extensions-contract.md) and
[mobile clients](../../contracts/mobile-client-contract.md).

## Why the displays disagreed

The iOS keyboard showed a green dot while Windows reported a disconnection.
Later diagnostics recorded one connection on each side. They cannot establish
which indicator the user saw or whether transport failed at that time.

At `083cd365d` the clients interpreted the same events differently.

- [Keyboard actions](../../../app/ios/Extensions/keyboard/KeyboardActions.swift) mapped connected, idle and degraded operation to a green idle state. [Local history](../../../app/ios/Extensions/keyboard/KeyboardItems.swift) also set it. A [failed device read](../../../app/ios/Extensions/keyboard/KeyboardSessionPeers.swift) could leave the old dot visible.
- [Desktop](../../../app/desktop/internal/desktopui/internal/devices/devices.go) showed offline when a paused path stayed connected and the only enabled path disconnected. The mobile architecture gave pause priority.
- [iOS](../../../app/ios/Unic/Devices.swift) subtracted online devices from the total, potentially counting connecting, paused and pending devices as offline.

Reuse existing snapshots and calculate status centrally in each client. Verify
the results with common fixtures. This preserves the Engine API, approval,
sync policy, routing, delivery eligibility and protocols.

## Reading a snapshot

Compare Windows, macOS, Linux, iOS and its extensions, Android and HarmonyOS
after each receives the latest event. Arrival times can differ.

1. A path describes one binding instance. LAN, direct WAN and WAN via DERP can carry live sessions. Relay availability, historical receipts, discovery and a running local service alone cannot establish connectivity.
2. Count trusted remote IDs once. Exclude this device, external channels and pending approvals. Only `authorized` bindings qualify. Apply global sync, transport policy and `sync_enabled` to determine enabled paths.
3. Count each state separately. Show a global green dot only with an online device and expose the online count to assistive technology. Show the unpaired state when there are no trusted devices.

Use the first matching row regardless of binding order.

| Condition | Device label | Counts as online |
|---|---|---|
| No current snapshot or read failed | Unknown, with an error on failure | No |
| No authorized path | No paths | No |
| Every authorized path is paused or disabled by policy | Paused | No |
| Any enabled path is `connected` | Online | Yes |
| Any enabled path is `connecting` | Connecting | No |
| All enabled paths explicitly disconnected | Offline | No |
| Anything else, including missing connection data | Unknown | No |

Keep paused paths marked in details even when a lower-level session remains
connected. The enabled paths determine whether to wait for reconnection.

## Presentation

Place a dot about 10 logical units wide at the lower right of the avatar with
a 2-unit border matching the card. Use green for online, blue for connecting,
orange for review and gray for other states. Add a short label below the name.
Omit the dot on this device. Desktop and HarmonyOS put the device type at the lower left.

Truncate long names at the end at standard text sizes. Allow wrapping at
large sizes. Keep actions stable and preserve full details for screen readers.

- Desktop maps, lists, summaries and send targets share one device result. Show LAN and WAN separately in details and label device and path counts explicitly.
- Mobile lists, sorting, summaries and send targets share the same result. The keyboard refresh button describes all devices. Each send target describes only that peer.
- Keep refresh progress separate. Clear stale green indicators on degraded startup or read failure. Local history cannot establish remote sync success. Start each keyboard appearance at unknown, ignore late callbacks from earlier appearances and reuse existing events without polling.

## Acceptance

Check labels, counts and accessibility descriptions with shared fixtures.
Reverse binding order and render verbose locales in the smallest supported viewport.

| Scenario | Expected result |
|---|---|
| LAN drops while direct WAN or DERP stays connected | Online with LAN disconnected in details |
| Two active paths, then one disconnects | One online device throughout |
| Pause the connected path while the other is disconnected, then pause both | Offline, then paused |
| Only cloud relay remains available | Offline with delivery eligibility preserved |
| One online, one connecting, one paused and one pending | One online, zero offline, separate request |
| Read fails, local history loads and an old online callback arrives | No green until the current session confirms connectivity |
| Windows exits and restarts while the keyboard refreshes | Green clears after disconnection and returns after reconnection |

Run the [two-device replay](../../exec/0087-device-connection-status.md#two-device-replay)
before closing #3503. Preserve persistent snapshot differences for a separate
investigation of state propagation.
