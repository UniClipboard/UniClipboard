# 0061 · Peer sync compatibility version

- Status: Accepted
- Date: 2026-12-12

## Context

A user can upgrade one paired device while another is offline. The upgraded device should identify which device to update from the last version it observed. Desktop, CLI, Android, and iOS release independently. Desktop uses a packaged `unicd` for sync, and mobile runs a native Engine binding. The version that matters is the one used by the running sync Engine. [Product build and release contract](../../contracts/release-contract.md) · [Mobile Engine integration](../../architecture/overview.md#expo-mobile-client-and-in-process-engine)

Built-in peer sessions already exchange `device_info` after mutual approval. Engine keeps the accepted device information across disconnect and restart. The current receiver reads `kind` and `os` and ignores extra fields. This provides an existing path for optional version metadata. [Peer session contract](../../contracts/sync-backend-contract.md#peer-device-information) · [Device information contract](../../contracts/device-contract.md#peer-device-information) · [Receiver](../../../internal/session/engine.go#L1930)

## Options

| Version to compare | Effect |
|---|---|
| App version | Requires a mapping between independently released products and can flag app-only updates. |
| Engine release version or source revision | Identifies the build. Comparing it also flags Engine changes that preserve baseline sync. |
| Engine-owned sync compatibility version | Groups all builds that share a baseline sync contract under one value. The first policy can use equality across all platforms. |

Use the Engine-owned sync compatibility version. Syncthing shows how a peer can report a version on connection. Docker provides separate product and API versions. Both patterns inform this choice. [Syncthing Block Exchange Protocol](https://docs.syncthing.net/specs/bep-v1.html) · [Docker Engine API](https://docs.docker.com/reference/api/engine/)

## Decision

Engine defines `sync_compat_version` as a positive integer starting at `1`. Increase it when a change to baseline sync requires both devices to upgrade. App-only changes, compatible Engine changes, and optional negotiated capabilities share the existing value. Product versions select installation and update artifacts. Engine release versions and source revisions identify builds. The peer wire version identifies framing.

Add `sync_compat_version` as an optional field in the existing bounded `device_info` message on built-in peer sessions. Send the running Engine's value after mutual approval, once per authenticated session. Send the current value again on each new session. Accept reports only from the current authorized session. Other backends supply no version under this proposal.

Engine owns one latest version observation per paired device. Store the reported version, if present, with the local time when Engine accepted the observation. Keep that observation across disconnect and restart. A later valid `device_info` report without the version replaces a known version with unknown. A missing or malformed report cannot establish a new observation. Clear the observation when the device is unpaired. Reuse the device query and change notification so that all hosts use Engine's result.

On device queries, compare the current local value with the latest observed peer value. Deriving the result at query time makes a local upgrade visible even while the peer is offline. The first policy is an equality match, with a directional reminder when both values are known.

| Latest observed peer value | Device list and details |
|---|---|
| Equal to the local value | Show no upgrade reminder. |
| Lower than the local value | Ask the user to check for an update on the peer. |
| Higher than the local value | Ask the user to check for an update on this device. |
| Unknown | Show the version as unknown in device details. |

Label cached values as last observed when the peer is offline or the current session has supplied no valid report. Display the observation time when a cached value drives a reminder. A reminder describes a version difference. Pairing, transfer authorization, and sync results continue to follow their own contracts. Use the platform's existing update channel.

## Rollout

1. Ship reporting with compatibility version `1` across Desktop, CLI, Android, and iOS. Existing pairs learn the value on reconnect. A peer that has never supplied a valid version stays unknown until it reports one.
2. Record the value from the packaged `unicd` or embedded native binding in release evidence, alongside the exact package identity.
3. For a future baseline change, verify matching candidates for all affected platforms before stable promotion. Confirm update availability separately through each supported channel. During staggered delivery the reminder asks users to check for updates, because some channels may still serve the previous build.

The reporting path requires a mutually supported authenticated session. If a future protocol change prevents that session from starting, the device can only use its last observed version, if one exists.

## End-to-end acceptance

Use paired devices with isolated profiles and identifiable artifacts. Exercise a Desktop and mobile pair and cover the Desktop/CLI, Android, and iOS runtime projections with their packaged builds.

1. Pair two builds with different app versions and the same compatibility version. Verify the version matches and a clipboard item syncs.
2. Take the peer offline. Upgrade and restart the local Engine. Verify the device list shows the directional reminder from the cached peer version and labels it with the observation time.
3. Reconnect with different compatibility versions on a shared reporting path. Verify the newer device asks to update its peer and the older device asks to update locally. Upgrade the older device and reconnect. Verify both reminders clear and sync succeeds.
4. Connect a legacy build that never reports a version. Verify the unknown state and ordinary sync. Repeat with a previously reporting peer that reconnects and sends a valid versionless report. Verify its latest version becomes unknown. Verify unpairing clears the observation.

Save a reproducible receipt with both product versions, build numbers, source commits, artifact digests, runtime compatibility versions, run commands, and observed outcomes. Use synthetic clipboard content and keep device addresses, credentials, and clipboard bodies out of the receipt.

## Contract impact

Approval covers the optional peer field, persisted version observation, and host-facing compatibility result. Implementation will place the exact behavior in the [device contract](../../contracts/device-contract.md), [sync backend contract](../../contracts/sync-backend-contract.md), [Engine contract](../../contracts/engine-contract.md), and [local service contract](../../contracts/local-service-contract.md). Verified device behavior belongs in [Identity and trust](../../architecture/identity-and-trust.md), and verified packaging behavior belongs in [Product builds and releases](../../architecture/releases.md) and the [release contract](../../contracts/release-contract.md).
