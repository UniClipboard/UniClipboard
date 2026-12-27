# macOS split Helper verification plan

Record the first failure before retrying. Use a disposable profile and a named
pasteboard. Never change login items, user permissions, data or the general
pasteboard. Do not stop a process unless both its identity and ownership match
this run. Do not publish a user profile or live credentials.

## Failure inventory before implementation

- Packaging omits a file, signs in the wrong order, accepts a corrupt or mixed
  pair, or trusts a name alone. Either IPC direction accepts another profile,
  a copied unrelated executable, an unvalidated sender, stale PID or binary.
  A missing companion or receipt causes fallback to the original heavy role.
- Launching the public entry, explicit Helper or previous tray alias chooses
  the wrong image. Concurrent launches race the profile lock, a second
  background process survives, or a view starts the wrong executable.
  Old view retirement bypasses existing path and process checks.
- A new profile starts a daemon before setup, migration does not pause
  admission, or a failed update leaves an owner permanently paused.
- An owned daemon fails to start, dies without recovery or outlives explicit
  quit. A borrowed daemon is stopped, detached, restarted or registered as
  owned. Lightweight close changes the generation or leaves a desktop role.
- The shortcut cannot be registered, changed, suspended or released.
  Quick Panel requires an extra role, fails to prewarm, fails to retire,
  duplicates a command or loses target capture and permission checks.
  A resident Cue starts a second process, acknowledges an undrawn frame,
  reuses a stale action, loses a queued send, or retains a hidden window,
  timer or graphics buffer. The Stack controller loses action handling.
- Login registration targets the companion. Badge, theme, tray icon, localized
  menu, settings updates, notification click, wake or update routing changes.
  A permission prompt, real clipboard event or production service interferes.
- Removing dependencies changes defaults, validation, plugin capabilities,
  authentication, telemetry opt-in, limits or crash and startup reporting.
  A client attempts direct database access. A build without
  `unic_client` loses the SQLite driver needed by migration or service startup.
  Startup reads depend on an unavailable service. Optional providers wake.
- Measurements include a stale process, early sampling, a debug build, system
  pressure, different workload or a transfer of memory to another process.
  Hidden tray results are attributed to visible UI. Partial evidence is lost.
- A second copy launches a duplicate panel or fails to renew the existing
  panel's idle timer. A late copy races shutdown or sends to a stale build.
  A reused peer buffer leaks a previous path or avoids a live identity check.
- A named pasteboard is empty between clearing and publishing content. The
  reader can observe that generation before the writer finishes. A copy
  workload counts a successful write without verifying its effect.
- Short runs end before the first garbage collection. More frequent collection
  can spend additional CPU, delay interactions or change another process.
  Report the cold interval and the end of a one-hour run separately.

## End-to-end evidence

Use the actual launcher and signed executables. Check the process paths,
identities, profile locks, service generation, operation results and shutdown.
Record build and input digests and non-sensitive time series. Report failed
and unexecuted acceptance cases separately. A simulated click or IPC command
cannot prove physical input, permission consent or cross-application paste.

## Three-platform promotion

- The launcher resolves itself, the wrong installation, a symlink, a replaced
  receipt, a mixed build or an unrelated same-directory executable. The
  Windows pipe reports a case variant, a Unix socket reports a different UID,
  or the wrong image can acquire a role.
- A standalone panel unexpectedly starts a Helper. A login item or Wayland
  binding launches the private executable. Windows starts a console or leaves
  a second resident launcher. The Helper inherits window-only resources.
- Packaging forgets the Helper, signs it after its container, drops the receipt
  during an update, or fails to check a locked executable during uninstallation.
- Cross builds run target code on the host. The E2E harness confuses desktop
  and Helper hashes or delegates to a real profile or clipboard.
- The named-board or directory-board fixture, warm panel, optional plugin
  configuration, service handoff, launch probes and notification policy drift.
  Preserve counters and distinguish signed native checks from build checks.
