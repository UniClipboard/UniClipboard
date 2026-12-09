# 0057 · Android root background runtime

- Status — Proposed.
- Related decision — [Mobile Engine integration](0031-mobile-engine-integration.md).
- Landing targets — [Mobile architecture](../../architecture/overview.md#expo-mobile-client-and-in-process-engine), [Engine contract](../../contracts/engine-contract.md), and [release architecture](../../architecture/releases.md).
- Execution plan — [Android root background runtime](../../exec/0057-android-root-background-runtime.md).

## Context

Android users who opt into root mode want clipboard sync to keep running after closing the UniClip Activity. The Magisk lab demonstrated a manager-started Engine, bidirectional text sync, and recovery through handoff, process death, and repeated startup failure. It used a disposable profile, a debug bridge, and offline profile copies. Production must support an installed user's existing identity, history, and settings through mode changes and module removal.

The ordinary Android host already assembles the Go Engine in the private `:sync` process. The [Engine contract](../../contracts/engine-contract.md) already makes its private data directory the ownership boundary. Android stores credential-encrypted data behind first unlock and enforces both UID and SELinux isolation. These constraints apply to the independent host as well. [Android Direct Boot](https://developer.android.com/privacy-and-security/direct-boot) · [Android application sandbox](https://source.android.com/docs/security/app-sandbox)

## Proposed decision

1. **Keep a single physical profile in the installed App's credential-encrypted storage.** Ordinary `:sync` and the manager-started host take turns owning that profile through the existing Engine directory lock. A durable handoff record carries the requested mode and a generation that fences old launches. The current lock owner, requested mode, and health are separate facts. Each host must verify the current generation before serving Engine or clipboard operations. Start only after first unlock. A later screen lock can retain the run for the same authorized user.

2. **Build a second Android host from the existing Engine binding.** The module starts a low-privilege worker that runs the existing Engine and sync backends. A narrowly privileged local helper owns approved clipboard operations and lifecycle actions. Keep account credentials, history, network transfers, and policy in the worker. The App retains its navigation, rendering, permission prompts, and picker flows. Reuse existing App-facing operations and events over a versioned, private Android endpoint. Implementation must prove the effective UID, SELinux domain, and user-scoped access on a real Magisk device before this host can be offered to users.

3. **Treat root mode as an explicit local choice.** Installation and authorization are separate actions. Default to ordinary mode. The control channel binds the product package and its signing identity to the installed UID and selected Android user. Each endpoint authenticates its peer. The helper accepts only local, bounded clipboard and lifecycle operations for that user and declared content formats. Keep command execution, arbitrary file paths, general root services, and network listeners outside this interface. Clipboard capture and application follow the ordinary sync settings, peer trust, filtering and echo suppression. Revocation, user change, or generation loss fences further work. Closing or removing the Activity from Recents can leave sync running. A user force-stop suspends root-mode activity and requires an explicit user action to resume. [Android stopped state](https://developer.android.com/about/versions/15/behavior-changes-all#stopped-state)

4. **Treat mode changes, faults, and removal as ownership transitions.** Close the current Engine and wait for the existing lock before admitting the next one. Hold the confirmed generation through transfer of ownership. Keep offline recovery and retry available when the Engine is unhealthy. Use bounded liveness checks and a restart budget, then expose retry and return to ordinary mode. Ordinary mode uses the same profile after removal. It must prove exclusive ownership even if a manager removal hook did not run. An IPC timeout alone gives no authority to take over the profile.

5. **Ship a separately installed, versioned Android module.** Build the worker from the same Engine source revision as the compatible APK. Verify release identity, APK/module compatibility, ABI and profile compatibility before enabling. Use the root manager's late lifecycle scripts as a small framework adapter. Start with Magisk. Keep KernelSU, KernelSU Next, and APatch in the P0 rollout with separate compatibility claims and acceptance. Preserve Shizuku in ordinary mode. [Magisk module guide](https://topjohnwu.github.io/Magisk/guides.html) · [KernelSU module guide](https://kernelsu.org/guide/module.html) · [KernelSU Next module lifecycle](https://github.com/KernelSU-Next/KernelSU-Next/blob/dev/website/docs/guide/metamodule.md) · [APatch module guide](https://github.com/bmax121/APatch/blob/main/docs/cn/ap_module.md)

## Alternatives

- **Root clipboard helper plus the ordinary foreground service.** This keeps one Android host and may improve clipboard access. The foreground service would still be responsible for Engine uptime, which leaves the independent-runtime requirement open.
- **Separate ordinary and root profiles with offline copies.** The lab proved a handoff through copies. For production this adds disk usage, copy and recovery boundaries, duplicate credential-bearing data, and uninstall paths that depend on a working module. The single-profile design gives ordinary mode a viable recovery path when the module is absent.
- **Run the entire host under broad root privileges or inject into system processes.** This enlarges the privileged surface to include networking, data and plugins. Keep the planned root privileges limited to local clipboard and lifecycle integration. LSPosed and Zygisk remain separate research tracks.

## Interfaces and approval

The existing public Engine, plugin, peer wire, and receipt contracts apply. Mode changes preserve the same device, bindings, storage, and delivery policy. The formal Android-private control interface will specify peer authentication, generations, cancellation, framing, permissions, and version matching. Any required change to a public contract returns for a separate decision.

Review is requested for the single-profile architecture, the initial scope in the execution plan, and the proposed force-stop behavior. If the real-device ownership proof fails, retain ordinary mode on that device and review the architecture before offering a release candidate.
