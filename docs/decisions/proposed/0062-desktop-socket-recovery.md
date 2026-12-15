# 0062 · Desktop Unix socket recovery and storage

- Status: Both phases accepted. Cross-platform and native acceptance pending.
- Date: 2026-12-14
- Target: [Desktop runtime](../../architecture/desktop-runtime.md)

## Context

On macOS, Desktop 2.5.1 (build 1) could no longer reopen its main window.
Helper still held the tray lock and had an open listener, but the socket
pathname was absent. The socket directory was newer than Helper. Three
consecutive startup attempts timed out after about five seconds each.
The cause of the directory replacement is unknown.

Unlinking a Unix socket removes the name clients use to connect. The open
listener can remain blocked in `Accept`. In [Acquire](../../../app/desktop/internal/desktopprocess/process.go),
a competing Helper that finds the role locked waits up to five seconds for
the owner to answer a probe. Waiting longer cannot restore the missing name.

## Decision

The running `desktopprocess.Owner` that holds the role lock must restore a
missing endpoint as soon as the directory is safe and writable again.
Keep the PID, lock, role state, accepted connections and request handler.
A user who requests the main window immediately after deletion should see
it open on the first attempt.

Apply this to all Desktop roles using the [Unix listener](../../../app/desktop/internal/desktopprocess/platform_unix.go).
Keep role locks, the launch protocol and caller interfaces unchanged.
Windows named pipes, CLI, Engine and the local service are outside this change.

## Phase 1 — Recover in place at the current path

Keep `/tmp/unic-desktop-<uid>/<hash>-<role>.sock`. The hash encodes the
first 16 bytes of SHA-256 of the runtime directory path as 32 hex digits.
Locks and logs already live in `<profile>/desktop-runtime/`. Prove recovery
independently before changing endpoint selection.

### Detect loss

Record the socket file identity after binding. Check the pathname with
`Lstat` and compare it with `os.SameFile` every two seconds. Use an absolute
accept deadline to wake an idle Unix listener. Check the same deadline
between accepts so continuous traffic cannot postpone inspection. Treat a
scheduled timeout as a checkpoint. Preserve the existing handling of
unrelated errors. Healthy checks require no IPC traffic or periodic logs.

Two seconds leaves room for binding and probing within the current five-second
wait. Target a successful authenticated probe less than three seconds after
a single deletion on an awake, normally scheduled host with a writable
directory. Measure the latency and idle wakeups before landing.

### Restore only a missing endpoint

1. Serialize recovery with shutdown. Confirm the owner is still serving and
   holds the original role lock. Never release and reacquire the lock to repair
   a listener.
2. Reuse the private directory checks. Recreate a missing directory with mode
   `0700`. Reject symlinks, non-directories, foreign ownership and group or
   other access. Only a confirmed missing socket permits a new bind.
3. Stage the listener in the same directory with mode `0600`. Publish it
   at the original path with a hard link after validating the lock and checking
   for shutdown. If the path is occupied or a
   competing bind wins, leave it untouched. Never run startup stale-socket
   removal during recovery. A failed dial alone does not establish ownership.
4. Record the new identity and resume acceptance with the same peer checks,
   profile and build checks, request limits and shared concurrency budget.
   Retire the old listener without closing accepted connections. Do not
   replay commands or repeat role initialization.

Go can unlink a pathname when a Unix listener closes. Disable automatic
unlinking with `SetUnlinkOnClose(false)` from the first bind, including
replacement listeners. Clean up only a verified owned socket in a trusted
directory. An old listener must never remove its successor.

If a different socket, regular file or symlink occupies the path, leave it
in place. Recheck with backoff capped at 10 seconds and resume when the original entry
returns or the path becomes vacant. Apply bounded backoff to transient
filesystem errors as well. Report state changes using sanitized reason codes.
Keep retrying while serving. Recovery cannot guarantee the first launch
succeeds while a conflict or permission error persists.

### Stop safely

Drain, close and cancellation take precedence over recovery. Stop retries,
prevent publication of a replacement after shutdown begins and close any
unpublished listener. Drain lets accepted requests finish their replies.
Close cancels outstanding work, waits for workers and releases the lock last.
No recovery worker may outlive the lock.

## Phase 2 — Store sockets with the profile

Use the canonical active profile directory (user data directory) already
resolved by Desktop. For example, the default macOS Helper endpoint becomes
`~/Library/Application Support/unic/desktop-runtime/helper.sock` after home
expansion. Keep `tray.lock` for Helper. The directory already identifies the
profile, so omit the hash from local filenames. No new home directory,
configuration switch or data migration is needed.

1. Form `<profile>/desktop-runtime/<role>.sock` for the requested role.
   Count bytes of the absolute filesystem path after canonicalization,
   including separators and suffix. Reserve one byte for the terminating NUL.
   The macOS field holds 104 bytes, so 103 path bytes fit and 104 do not.
   Use the target platform's pathname capacity on other Unix systems.
2. Only when the path is too long, use the existing short hashed path from
   phase 1 for that role. A profile may have roles in both locations.
   Bind, probe, call, recovery and cleanup must agree on the same selection.
   A permission error or occupied path must never trigger fallback.
3. Keep one listener per role. During an upgrade, preserve discovery of
   released owners at the old endpoint and the existing legacy tray handoff.
   Use the existing verified retirement protocol before admitting a new
   owner. Never route ordinary commands to a mismatched build. If retirement
   cannot be verified, fail safely without deleting the old endpoint or
   bypassing the lock. Do not move live socket files.

**Lock loss is a different failure.** After relocation, deleting the entire
profile runtime directory also unlinks the lock. An open descriptor can still
lock the old inode while a second process locks a new one. Before rebinding,
verify that the lock pathname still identifies the held file. If it is missing
or replaced, stop admission and retire the old role without touching a
successor's files. Never recreate the lock directory as part of socket repair.
Same-PID recovery covers socket loss with an intact lock, including deletion
of the socket-only temporary directory. It cannot guarantee uninterrupted
ownership after external deletion of the lock itself.

## Alternatives

- Moving the socket reduces exposure to temporary directory cleanup. It still
  leaves deletion unhandled and must accommodate long custom profile paths.
- Directory notifications reduce idle checks but require watch registration
  again after directory replacement. The current macOS fsnotify backend skips
  direct socket watches. A deadline keeps recovery in the existing accept loop.
- Restarting Helper discards in-memory state. A second control channel adds
  another endpoint whose ownership and lifetime require management.

## Acceptance evidence required before landing

### Phase 1 — Recovery and regression checks

Use isolated profiles and real role processes on macOS and Linux. Isolate the
socket directory too. A private `UNIC_HOME` alone does not isolate the shared
per-user directory. Run whole-directory deletion only under a disposable OS
account or equivalent isolation.

| Fault or action | Required result |
|---|---|
| Close the GUI, unlink Helper’s socket, then immediately issue one normal open request. | The main window becomes visible within the existing 30 s launch budget without a second request. The first authenticated probe succeeds in less than 3 s from unlink. Helper keeps its PID and lock. |
| Remove the isolated socket-only directory while multiple roles serve. | All serving roles recover within the same 3 s limit. The recreated directory is owned by the current user with mode `0700`. Each socket has mode `0600`. |
| Repeat single deletion 100 times with concurrent launchers, a second profile and a request already accepted before each deletion. | All 100 probes meet the limit. Each accepted request completes once. No duplicate owner, lock gap, cross-profile delivery or leaked listener remains after settling. |
| Replace the entry with a regular file, symlink or unrelated socket. Repeat with an unsafe parent directory. | No overwrite, permission change or redirected command occurs. After removing the conflict, recovery succeeds within 13 s (10 s retry cap plus 3 s). |
| Race recovery with drain, close, cancellation and upgrade. | Drain delivers accepted replies. No retired listener removes its successor. No endpoint reappears from the retired owner within 20 s of shutdown. |
| Repeat with a mismatched peer, profile and executable build. | All unauthorized ordinary commands are rejected before dispatch. |
| Compare equal 10-minute idle runs before and after the change on the same host. | Record CPU, wakeups, descriptor and worker counts. Healthy monitoring adds no probe connections or periodic logs and at most one scheduled check per role per 2 s, allowing one boundary check. |
| Run existing Windows role launch and shutdown scenarios. | Named pipe discovery, single ownership and shutdown still pass. |

### Phase 2 — Path selection and compatibility checks

Repeat phase 1 for both path choices. Restrict the directory deletion case
to socket-only directories. Use these additional gates before relocation ships.

| Fixture | Required result |
|---|---|
| Default, named and custom profiles with short paths, including spaces and multibyte characters | Each role binds only its profile-local filename. Probe and command succeed. Removing the temporary socket directory leaves local roles reachable. |
| Absolute macOS paths of 103 and 104 bytes, plus equivalent platform boundaries on Linux | The shorter path binds locally. The longer path binds only at the phase 1 hashed endpoint. Verify actual socket files, authenticated calls, recovery and cleanup for both. |
| Two long profiles and one profile where only the longer role name exceeds the limit | Distinct profile hashes isolate the long paths. Both roles in the mixed profile remain reachable after independent deletions. |
| Unwritable or unsafe local path within the byte limit | Startup fails safely without creating a temporary listener. |
| Delete or replace the held lock during socket loss in a disposable profile | The old owner stops serving and never rebinds or deletes a successor’s files. A fresh owner can acquire and serve after retirement. |
| Upgrade a running released build with a hashed endpoint, then repeat with retirement refused | Verified handoff leaves one serving owner at the selected path. Refused handoff leaves the original owner intact and admits no replacement. |

### Evidence

The 10 s retry cap and 30 s window visibility limit are proposed acceptance bounds, not measured results.
Record each case as pass, fail or not run. An unrun required case leaves
that phase open. Measure recovery with a monotonic clock from successful
unlink to the first authenticated probe, independently of GUI render time.
Record the probe interval and per-trial latency, including the maximum.
Capture the single open action and visible window in the same native recording.

Save a reproducible receipt with the revision, OS, commands, monotonic timings,
role PIDs, lock observations, endpoint identity changes, request outcomes and
resource counts. Include native window evidence from a clean fixture. Preserve
the first failure separately. Exclude private paths and clipboard contents.
