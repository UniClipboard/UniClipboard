# Android root background runtime execution plan

Status — Proposed. The Magisk debug lab provides the baseline. Each phase
produces a rerunnable receipt from the tested APK, module, and device.

## Phase 0 — Prove the production boundary on Magisk

Start from the latest main branch and an isolated checkout. Record the lab
revision and port only the behavior needed for the production candidate.
Use a provisioned Magisk phone with enforcing SELinux, a signed staging
variant with the same access restrictions as production, and a disposable
profile created through the normal App. The lab copy controller is useful as a
fault-injection reference.

- Prove that the manager can start a low-privilege worker after first unlock
  with the expected UID, SELinux domain and Android user. Open the existing
  profile and use the same SQLite files, identity, history, settings, content
  cache, and credential paths that ordinary mode uses. Check existing account
  session or relay settings when present in the fixture.
- Keep the elevated helper scoped to the expected App and Android user. Verify
  unauthorized clients, mismatched signing identity, reinstall or UID change,
  revoked authorization, and a secondary user are denied. Check that no
  permissive SELinux, shared shell UID, debug App API, or staging-directory data
  dependency is needed. Verify the worker's network and SELinux permissions
  separately from its file access.
- Verify that Recents dismissal leaves the worker available and that a system
  force-stop stops the authorized user's clipboard and sync work. Verify the
  independent process detects the stopped state and only resumes after the
  proposed explicit user action.
- Run both hosts against one profile, with concurrent startup and an old
  launch delayed across handoff. Confirm that only the current generation can
  serve, and exactly one host opens the Engine lock. Verify that the ordinary
  path opens the existing profile after the module exits.
- Deliver the matching staging APK, minimal Magisk probe ZIP, reproduction
  commands, and a receipt of UID/domain, profile identity, lock transitions,
  and one real bidirectional text transfer. Keep the production setting
  unavailable until this proof passes. Capture failures and return to design
  review if needed.

## Phase 1 — Assemble the Magisk text preview

- Implement the private Android control interface and App integration. Include
  user opt-in and revoke, compatible module detection, requested and actual
  mode, switching, running, recovering, and unavailable. Reuse the existing
  Engine binding, background policies, and local history UI. Separate the
  regular profile lock and the ownership generation so interrupted switching
  cannot open two Engines or replace the profile with a stale copy.
- Add the standalone host, clipboard helper, network notifications and health
  controller. Keep the stop and restart paths bound to a verified process
  instance. Verify the content and receipt independently. In the text preview,
  declare the exact supported clipboard formats and preserve user selection
  for automatic upload and apply.
- Avert lost data on disable, module removal with and without the uninstall
  hook, safe mode, owner process death, reboot, and incompatible APK/module
  versions. Exercise both handoff directions without re-pairing. Simulate
  process races and interrupted owner commits without user data.
- Package an opt-in Magisk preview ZIP from the matching APK source revision.
  Record matching version/ABI, supported Android and Magisk versions, checksums,
  signing/verification, install instructions, and emergency return to ordinary
  mode. Upgrade via an explicit activation boundary with a tested recovery
  path. Validate storage compatibility before permitting an older binary to
  open the profile. Validate the APK and native worker on every declared ABI
  and page size.

## Phase 2 — Magisk release acceptance and framework rollout

Use a Magisk real-device release candidate with an installed-version fixture.
Test clean install, existing-profile enablement, cold boot through first
unlock, locked screen, Recents dismissal, system process reclaim, explicit
force-stop/resume, permission and trust withdrawal, and Wi-Fi/mobile
handover. Verify the first receive receipt, actual clipboard application,
duplicate suppression, and uncertain receipt rendering separately.

Test update in both APK/module orderings, last known compatible version
recovery, manager disable/enable, module removal, App removal, and re-pairing
behavior. Assert same-profile history, device identity, and pairing across
normal mode changes. Test retained authority if a switch or recovery is
interrupted. Run an overnight locked-screen comparison against the ordinary
host on the same phone. Record battery delta, CPU wakeups, memory, process
restart count, and failed transfers before approving the release.

Images and files require independent gates for MIME negotiation, content
URI/file descriptor access, size limits, cleanup, Android clipboard read-back,
and handoff. Until those gates pass, the opt-in root preview declares text
capability. An ordinary-only or Shizuku installation remains a release
regression target.

After the Magisk vertical slice, add KernelSU, KernelSU Next, and APatch
adapters in that order. Reuse the same host and App contract. For each, verify
actual late-start, process identity, ABI, SELinux, restart, UI, text delivery,
update, disable, and uninstall on the supported setup. Publish only the
framework and Android version pairs with matching runtime receipts.

## Required evidence

For each phase, record worktree revision, APK and module SHA-256, framework,
Android build, ABI, relevant SELinux status, pairing preservation, a
machine-readable scenario result, and reproducible test commands. For
failure injection, retain the first failure and the bounded retry result.
Keep synthetic fixture content and redact device keys, credentials, and
clipboard data from shared logs. Only claim native results from actual
emulator or device runs.
