# 0041 Peer device information after pairing

- 状态：已归档（2026-11-30）
- 落地：[Identity and trust](../../architecture/identity-and-trust.md#peer-device-information), [device contract](../../contracts/device-contract.md#peer-device-information).
- Date: 2026-11-29
- Target living docs: [Identity and trust](../../architecture/identity-and-trust.md) and [device contract](../../contracts/device-contract.md#peer-device-information).

## Context

The pairing ticket identifies the issuing device key and supplies the connection material. The identity handshake proves possession of the device key. The current device record has a name but no device category or operating system. Desktop therefore uses the same computer icon for every paired device. A user needs to distinguish devices such as a Windows computer, a Mac, a Linux computer, and an Android phone after pairing.

## Decision

Record device category and operating system as separate, finite, peer-reported values. Desktop and CLI can use the same Engine identity through the same `unicd` process, so the pairing entry point has no stable meaning for that identity. The device name remains a user-facing label that can change independently of the two fields. [Device contract](../../contracts/device-contract.md#peer-device-information)

Exchange the two values through an optional control message in the authenticated peer session. This gives both devices a normal exchange point after approval and limits disclosure to paired peers. Negotiation allows an older peer to pair normally. A newer peer can populate an existing record on reconnect. Engine owns persistence and projects a single device record to each host. [Peer-session contract](../../contracts/sync-backend-contract.md#peer-device-information)

## Acceptance criteria

- Pair supported computer and mobile hosts using both the code and the full ticket paths. Let both users approve. Verify the correct values on both sides after the first compatible session, including Desktop, mobile, and CLI output where applicable.
- Pair with an older build and upgrade an existing pair. Verify that unknown values stay readable and that the next compatible connection fills the existing record under the same device ID.
- Verify that the last accepted values survive a local service restart and an offline peer. Verify that whole-device unpair removes them and that a superseded session cannot restore them.
- Verify that pending approval and external channels omit the fields. Check that malformed messages have no effect on the saved report, pairing, or clipboard transfer. Record the builds, host platforms, session steps, and sanitized device output in the end-to-end receipt.
