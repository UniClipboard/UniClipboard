---
paths:
  - engine/internal/content/directory.go
  - engine/api/directory
  - internal/localcontent/directory.go
  - app/desktop/internal/trayicon
  - app/desktop/internal/appicons
  - app/desktop/internal/appupdates
  - app/desktop/internal/lifecycle
  - app/desktop/internal/desktopprocess
  - app/desktop/internal/setupflow
  - app/desktop/internal/setupui
  - app/desktop/internal/setuphost
  - app/desktop/internal/windowchrome
  - app/desktop/internal/display
  - app/desktop/e2e
  - app/desktop/internal/desktopui
  - app/desktop/internal/desktopapp
  - app/desktop/internal/desktopmodel
  - app/desktop/internal/previewhost
  - app/desktop/internal/panelhost
  - app/desktop/internal/drophost
  - app/desktop/internal/dropui
  - app/desktop/internal/waylandbinds
  - internal/localdata
  - internal/preferences
  - internal/diagnostics
  - app/desktop/internal/desktopdemo
  - app/desktop/cmd/unic-desktop-demo
  - internal/localapi
  - app/desktop/internal/desktopkit
  - app/desktop/boardui
  - app/desktop/internal/i18n
  - app/desktop/internal/notifications
  - app/desktop/internal/cue
  - app/desktop/internal/cuehelper
  - app/desktop/internal/cueview
  - app/desktop/internal/cuenative
  - internal/waylandwire
  - app/desktop/internal/quickpanel
  - app/desktop/internal/passivewindow
  - app/desktop/internal/stackhelper
  - app/desktop/internal/stackui
  - app/desktop/internal/resourcereport
  - app/desktop/cmd/unic-desktop
  - app/desktop/cmd/unic-helper
  - app/desktop/internal/desktophost
  - app/desktop/internal/helper
  - app/desktop/internal/resident
  - app/desktop/internal/nativekey
  - app/desktop/internal/xdgportal
  - app/desktop/build
  - app/desktop/internal/desktopimage
  - app/desktop/prototype/helper
  - internal/localconfig
  - internal/localpaths/receive.go
  - internal/cloudauth
  - internal/relayclient
  - internal/desktopkeys
  - internal/desktopupdate
  - internal/pairnotice
  - internal/v1migration/shortcuts.go
  - internal/localapi
  - internal/localcontent/content.go
  - internal/clipboardintegration
  - internal/imagecodec
  - internal/imagepreview
  - internal/nativeboard/board_darwin.go
  - app/service/internal/server
  - app/service/internal/host
  - app/service/internal/luascripts/icon.go
  - app/service/internal/luascripts/marketplace.go
  - app/service/cmd/unic/cli.go
  - app/service/cmd/unic/history.go
  - app/service/cmd/unic/requirements.go
  - app/service/cmd/unic/session.go
  - app/service/cmd/unic/sendwait.go
  - internal/servicelaunch
  - internal/servicelifecycle
  - app/service/cmd/unicd/daemon.go
  - app/service/cmd/unicd/clipboard_desktop.go
  - app/service/cmd/unicd/update.go
  - engine/history.go
  - engine/internal/history/cleanup_service.go
  - engine/internal/content/file_cache.go
  - engine/internal/clipboard/restore_service.go
  - engine/content.go
  - engine/internal/content/types.go
  - engine/options.go
  - engine/types.go
  - engine/internal/policy/service.go
  - engine/internal/delivery/peer_backend.go
  - engine/internal/receive/service.go
  - internal/store/file_cache.go
---
# Desktop runtime and process ownership

Desktop uses a resident Helper and independent window processes. The UI-free service owns Engine. All roles share the [private service API](../contracts/local-service-contract.md#scope). Desktop never invokes the `unic` CLI.

| Task | Start here |
|---|---|
| Startup, `unic-helper`, role locks, hidden UI budget | [Resident Helper](#resident-helper) · [Idle memory](#helper-ui-idle-memory) |
| `desktopui`, BoardUI, adaptive layout, title bars | [Window ownership](#window-ownership) · [Workspace and decoration](../contracts/desktop-workspace-contract.md) |
| Cue, sounds, copy feedback, Quick Panel and Stack | [Action Cue](../contracts/desktop-workspace-contract.md#action-cue) · [Copy feedback](../contracts/desktop-workspace-contract.md#copy-feedback) · [Shortcuts, merge and paste](../contracts/desktop-quick-panel-contract.md) |
| Search, previews, restore, Downloads, cache cleanup | [Desktop history and files](../contracts/desktop-history-contract.md) · [Quick Panel preview readiness after reopening](desktop-benchmark.md#现状) |
| `config.toml`, `PUT /v1/config`, updates, `audit.enabled` | [Desktop settings](../contracts/desktop-settings-contract.md) · [Audit Log](../contracts/desktop-settings-contract.md#audit-log) |
| Pairing, LAN review, channels, plugin marketplace | [Devices and plugins](../contracts/desktop-devices-plugins-contract.md) · <a id="online-plugin-marketplace"></a>[Online plugin marketplace](../contracts/desktop-devices-plugins-contract.md#online-plugin-marketplace) |
| Native demo and tests | [Workspace demo](#desktop-workspace-demo) · [Acceptance](#desktop-acceptance-entry) · [Code map](#code-map-and-validation) |

## Service and startup

The UI-free service loads `config.toml` and exposes the effective saved configuration over its local socket.
CLI changes and file edits use the same validation and Engine settings.

The service Engine compares automatic clipboard captures with recent
authenticated paired-device receipts before dispatch. See the
[clipboard pipeline](pipeline.md#current-behavior).

For an automatic receipt with a stable native copy ID, a transient pre-write
read failure or a native write error without a reported write generation can
retry on up to two subsequent polls. Each attempt closes its ticket and
releases the failed lease. The next poll checks the selected receipt,
observation epoch, sequence and native copy ID before requesting a new ticket.
A newer local copy, even of identical content, cancels the retry. Windows also
checks the original sequence under the clipboard lock before clearing it.
Partial writes, read-back failures and manual history actions never schedule
a retry. Receipt notifications alone cannot trigger a retry.

The signed macOS Desktop bundle supplies a per-user LaunchAgent for
its default profile and socket. The desktop launcher or Helper registers
the bundled job through SMAppService and requests activation over its
Mach service only when the existing service acquisition policy permits
a new generation. The user agent runs the bundled `unicd` directly. The
desktop login item remains a separate user choice. Approval to run in
the background does not establish local network access.

The app declares `_uniclip._tcp` and the local network usage description.
The service performs the real Bonjour publication, browsing and outbound
LAN connections. Opening a GUI window alone does not start a permission
probe. A Bonjour result does not establish that an outbound TCP connection
can succeed. Keep native policy errors distinct from ambiguous route errors.

XPC carries the activation and lifetime descriptors. Business operations
stay on the existing owner-only socket. The job has no unconditional
restart policy. The tray still owns the desktop lifetime pipe and monitors
process exit. An explicit release leaves the same service generation in
standalone mode. A missing approval stops automatic retry until an explicit
startup request. Named profiles, custom sockets and unbundled programs
retain their existing launch path.

`desktopkit/material.go` selects the effect for windows that request a
material through `desktopkit.WindowVibrancy`. It also handles accessibility
preferences, secondary text and dividers. Liquid Glass and Acrylic have
separate settings in `material_glass.go` and `material_acrylic.go`.
`windowchrome` applies the native settings and handles inactive windows.

Quick Panel, its flyouts and Drop use `desktopkit.Kit.PanelSurface` for
their backgrounds and layout. The main window keeps its workspace surface.

On macOS 26 and later,
Quick Panel and Drop request regular Liquid Glass through mygo's
`VibrancyGlass`. Quick Panel flyouts use `Element.NativeGlass` behind
the card instead. The satellite keeps a taller transparent window so the
card can animate between rows without resizing the Metal surface. Glass
must follow the card and leave the unused space transparent. Quick Panel
and its flyouts use a 12 DIP corner radius. Older macOS versions retain
solid backgrounds. On regular glass, Quick Panel, its flyouts and Drop
share the primary background color at 40% opacity in the light theme and
60% in the dark theme. Quick Panel and its flyouts use 1 DIP filled strips
for dividers. The fill fades toward both edges. In the light theme, Quick
Panel darkens secondary labels to preserve contrast over dark backgrounds.
History, preview, multi-select, action menus and suggestions share the same
theme tint in focused and keep-focus openings.

On Windows, Acrylic uses a cool 68% light fill and an 80% dark fill for
Quick Panel and its flyouts. Drop uses 52% in both themes. Solid dividers
use 55% opacity in light mode and 20% in dark mode. The clipboard windows
draw a 1 DIP inner highlight. DWM supplies the outer outline and shadow.
The mounted panel
measures text before showing a satellite to avoid animating from an estimated
height. Text and selection stay opaque. If the system material is unavailable,
transparency is reduced or high contrast is enabled, the panel uses its solid
theme background.

Quick Panel reads its [keyboard layout](../contracts/desktop-quick-panel-contract.md#optional-modal-layout)
once per opening. `internal/desktopkeys` resolves mode-specific bindings
for the shortcut editor and panel. Default keeps the existing platform
bindings without constructing Vim tables. The panel view owns mode changes
and uses the existing multi-selection queue. The helper owns global shortcuts
independently of the selected layout.

On macOS, the [panel host](../../app/desktop/internal/panelhost/host.go)
requests Accessibility access through mygo permissionflow when the initial
paste check fails for lack of permission. The controller finishes the failed
action before System Settings can take focus. Opening the panel, positioning
it and copying remain passive. See [focus and paste](../contracts/desktop-quick-panel-contract.md#focus-and-paste).

The independent GUI process uses the production `desktopui` renderer with live service data. While active, the tray process owns global shortcuts, login intent, Desktop system notifications (`app/desktop/internal/notifications`), pending-request tray/badge state and the service-lifetime pipe. In normal mode on all platforms, the tray delivers native system notifications with foreground banners and click-to-navigate routing to Device Management (and disables any prior macOS daemon fallback subscription). On macOS in lightweight mode (when the tray is not running), a bundled `unicd` service delivers fallback pairing notifications after Desktop opt-in and honors `desktop.notifications`. Desktop opts in to the sole supported native clipboard adapter in unicd. Quick Panel runs in a separate OS process with bounded windowless standby. The separate `unicd` process owns Engine. Manual activation always opens the GUI. Normal GUI close keeps tray and service. Lightweight GUI close retires all Desktop roles and leaves only unicd; unless suppressed in `desktop-setup.json` (`dismissed_lightweight_close_prompt`), a user-initiated main window close in lightweight mode first prompts to confirm (with a "Don't ask again" option or a one-click switch back to normal mode that keeps the window open). Settings > General > Startup & Mode also exposes a "Stop background service & quit" action that calls `StopService` on `unicd` before quitting Desktop.

The tray offers **Pause sync** or **Resume sync** according to this device's
`sync.enabled` setting. Helper uses the same revision-checked edit as
Settings → Sync without opening a window. The menu captures the displayed
action, ignores duplicate clicks during a save and follows configuration
changes from other clients. Pausing keeps local history and device pairings.

The tray's Settings item opens or focuses the main window and uses the same
Settings navigation as the sidebar. It opens General on first use and keeps
the selected section while the window is running. The Quick Panel's Settings
command opens the Quick Panel section directly.

### First launch

Fresh profiles show first-install setup and optional v1 migration before normal runtime startup. Completed setup and established v2 profiles open history directly. There is no recurring unlock flow. The marker, source detection and exclusive migration lifecycle are described in the [live desktop composition](overview.md#live-desktop-composition).
Settings > Storage > Migrate from v1 reopens the migration flow. The GUI requests a serialized tray pause. The tray closes its quick panel and unregisters its shortcut. It retires the tray-owned adapter on platforms that use one. It stops and waits for its owned service, including the in-service adapter on macOS, before permitting offline import. The pause and shared profile initialization receipt form the migration admission barrier before the GUI shows migration. The receipt preserves the selected import and lets either CLI or Desktop resume it. A marker write failure prevents migration. Cancellation or process exit preserves this pending state; reopening Desktop returns to migration with its selected source. Import completion alone does not complete setup. Explicit entry starts the normal runtime again and persists completion after service readiness. An external target owner blocks import before credential access; it is not automatically stopped by migration.
General, Sync and Storage controls save through the revision-checked local configuration API.
The Startup & Mode group stays mounted across unrelated view updates so its
switches keep the same pointer target between press and release.
The language picker keeps its pointer target and open list across unrelated
view updates.
The External API page sits directly below Sync in the Sync & Data group.
It uses the same save API for its enable and read/write switches.
The documentation action uses the BoardUI link button with a lighter accent in dark mode.
The page displays the configured loopback endpoint and the CLI token
command when enabled. The listener is disabled by default and is owned by
`unicd`. See the [external clipboard API contract](../contracts/external-clipboard-api-contract.md#external-clipboard-api).
Saved-but-not-applied failures remain visible. Native login status remains a separate launcher-owned receipt.
See the [live binding execution receipt](../exec/desktop-live-data.md) for supported operations and gaps.
`unic-desktop --version --json` reports build identity before configuration, service ownership or UI initialization. See the [release architecture](releases.md).

### Shared migration admission

Desktop and CLI imports publish the same profile-scoped migration receipt under
the service transition lock. A partial or cancelled Desktop import remains
pending for CLI initialization, including custom sources outside default
discovery. Only a verified complete import records a successful import.
Choosing to skip migration and enter Desktop can write a `fresh` receipt
that initializes the profile for both Desktop and CLI. Opening the welcome
screen or browsing history alone does not complete setup. See the
[initialization contract](../contracts/local-service-config-contract.md#explicit-cli-migration-initialization).

## Resident Helper

On macOS, Windows and Linux, Desktop starts `unic-helper --role helper`. Helper and the
previous `tray` role share the profile's kernel lock. On upgrade the new build
verifies a live legacy endpoint against the installed executable identity before
requesting retirement. It waits for the shared lock before opening its endpoint.
Existing resource metrics and crash reports keep the `tray` role label.

Helper attaches its notification and copy event stream after service acquisition.
The adapter cancels this subscription when the owned service exits or a
health check on a borrowed service fails.
The stream remains best effort. The normal-mode panel can prewarm on a copy.
Settings > Quick Panel selects low-occupancy mode, which retires the hidden
panel on its idle timer, or hot-cache mode, which keeps only the process-level
runtime warm. Both modes release the hidden view, history and preview state,
target identity and temporary clipboard resources before standby. A warm panel
renews the low-occupancy timer with one authenticated request. If the panel is
absent or stale, Helper checks launch admission again under the shutdown lock
and uses the normal role launcher.

The dedicated Quick Panel process caps default Go parallelism at six to
limit the stacks and allocation caches retained after scaling thumbnails.
It preserves lower runtime defaults and explicit `GOMAXPROCS` settings.
It uses a GC target of 50 percent unless `GOGC` is set.
After a view finishes closing, both cache modes schedule one
background return of unused Go heap pages to the OS. Reopening within one
second cancels the pending collection. Prewarming alone never schedules it.
This does not change the retirement deadline or clipboard ownership.
The native move listener calls the current view's window update hook. Closing
the window clears that hook so a retained listener cannot keep the satellite
animations, the last painted scene or the encoded preview images alive.

macOS reuses the scratch space for executable paths. Each connection still
resolves and verifies the live peer.

Use `go run ./app/desktop/build -out dist` to produce both executables and
`unic-desktop.roles` together. On all three platforms the builder compiles
`cmd/unic-desktop` for the launcher and window roles and `cmd/unic-helper`
for the private resident entry, applying a temporary Go overlay that replaces
`internal/i18n/i18n.go` with read-only per-language lookup functions in both
binaries (and pre-rasterized AppKit tray icons in `unic-helper` on macOS). Both use `internal/desktophost` for role
startup, IPC payloads, clipboard adapters and resource reporting.
`internal/helper` owns the tray, shortcuts, notifications and service
lifetime. The packaged launcher delegates the resident role to its verified
companion. An unpaired Helper command cannot start a session.

The Helper owns one native event loop in `internal/resident`. AppKit provides
the macOS menu bar item, menu and Carbon shortcut dispatch. Windows uses a
hidden top-level window, notification area icon and registered hotkeys. It
restores the icon after Explorer restarts. Linux serves a StatusNotifierItem
and DBusMenu on the session bus and registers again when the panel returns.
The common tray controller owns the current menu, pending count and action
routes. Primary activation opens the main window. On macOS the menu attaches
only during a secondary click. macOS and Windows keep the targets for the
open menu. Linux assigns new IDs to a replacement menu and ignores events
from earlier revisions.
A missing tray host does not disable the rest of the Helper.

`internal/nativekey` maps physical shortcut strokes and hold keys to the
platform keyboard. Ordinary global shortcuts and temporary Cue and Stack
shortcuts share the native registration table. Win+V has a dedicated hook.
The Windows resident window routes resume and session unlock events to
the active Win+V binding. Removing the binding releases its session
notification registration. Presses and recovery retries return to the
resident event thread and check the binding and hook identities there.
Wayland uses a portal session for persistent bindings. The Helper identifies
Wayland from `WAYLAND_DISPLAY` or `XDG_SESSION_TYPE`.
For temporary Floating Stack bindings on Hyprland Lua, the Helper uses
`hl.bind` and listens for the corresponding custom events on the instance's
event socket. The stack coordinator owns registration and cleanup. A config
reload invalidates the previous handles. The Helper never edits the user's Lua file.

See [native Cue rendering](../contracts/desktop-workspace-contract.md#native-cue-rendering)
for platform surfaces, scaling and fallback.

The installed Helper excludes MyGo, BoardUI, main GUI composition,
search, SQL driver registration,
plugin execution and telemetry exporters. The Helper build uses `unic_client`
to retain update registration without linking the MyGo installer.
The Update role in the launcher owns installation.
The Helper retains the full translation catalogue, native
tray, notifications, shortcut handling, service supervision and local logs.
The Helper honors explicit runtime settings. The default Helper uses one Go execution
slot and a smaller heap growth target. Only macOS applies allocator hints.

The [launcher](../../app/desktop/cmd/unic-desktop/history_files.go)
owns the native history export dialog and hands the window entries
their external-link actions. The shared host package remains free of MyGo.

The launcher composes the independent role sessions. Each session owns one
operation or window lifetime. Host callbacks deliver worker results on that
role's owner thread. The renderers take values and return actions.

- [Setup](../../app/desktop/internal/setupflow/session.go) drives source detection, migration, access and dismissal. `setuphost` owns source access, credentials and the native guide. `setupui` renders the current step and retains local input and animation state. The [welcome tour](../../app/desktop/internal/setupui/welcome_stage.go) keeps page and animation progress across layout and appearance changes. Each mounted view owns its own signal updates and repaint callback.
- Each history window and Quick Panel opening owns a [delivery session](../../app/desktop/internal/desktopapp/delivery/send.go). It snapshots explicit paired device IDs, including offline peers, and submits the existing history ID. An empty selection sends nothing. A lost response triggers one admission lookup by the original request ID. Processing submissions use normal result polling. The client never resubmits that request.
- The main window follows the operation. An early cancel waits for service admission. A retry addresses one paired device. Matching backend and target pairs update in place. Other receipts remain visible. Unpairing disables retry. Quick Panel stays open on rejection or paused sync. It hands the operation to Cue once after `SyncQueued`. Changing the selection or closing the panel detaches its callback.
- [Cue](../../app/desktop/internal/desktopapp/cue/session.go) reconciles the current action and transfer slots. [Stack](../../app/desktop/internal/desktopapp/stack/coordinator.go) owns queue order and shortcut outcomes. Their private messages and display values live in `desktopmodel/cue` and `desktopmodel/stack`. The `cue` and `stackui` renderers do not open windows. Their `window` subpackages own native placement and window lifetime. `stackhelper` owns paste delivery.
- [Global shortcuts](../../app/desktop/internal/desktopapp/shortcuts/session.go) plan and match bindings. [Notifications](../../app/desktop/internal/desktopapp/notifications/notifications.go) apply preferences, suppress duplicates and route clicks. Helper supplies registration, delivery and tray adapters. The [service supervisor](../../app/desktop/internal/lifecycle/supervise.go) distinguishes borrowed and owned services.
- The [update session](../../app/desktop/internal/desktopapp/update/session.go) binds each selection to the verified download and releases workers on close. The [installer](../../app/desktop/internal/appupdates/installer/install.go) keeps approval within one attempt, including a verified full download after a delta failure. `desktopui/updatewindow` renders status and emits user decisions. The launcher handles the installer and process handoff.
- The Update role writes one `desktop_update_install` JSON line to stderr
  when an installation attempt returns. The Desktop launcher redirects stderr
  to `<profile>/desktop-runtime/update.log`. A background launch by unicd
  discards stderr, so the file can lack an entry for that attempt.
  `from` and `to` identify numbered builds. `selected` and `last` identify the
  first and last requested payloads (`delta` or `full`). Both are empty if
  installation fails before requesting a payload. A change from `delta` to
  `full` records a `fallbackReason` of `delta_download_or_verification`,
  `delta_index` or `delta_apply`. `verifiedBytes` counts complete authenticated
  payloads, including a patch rejected during index validation or application.
  It excludes probes, partial transfers and retry overhead. `fullBytes` is the
  signed archive size. `result` distinguishes `cancelled`, `failed`,
  `installed` and macOS `staged` (replacement after exit). This record does
  not confirm the next startup. It omits addresses, paths and raw errors.


The launcher remains the login target. On Linux and Windows the native API
registers the calling executable, so the Helper asks the verified launcher to
apply the saved login preference. macOS uses the containing app bundle.
Helper handles native global shortcuts directly. Wayland compositor bindings,
window processes and update actions use the public launcher. The legacy `--role tray` and explicit `--role helper` entries hand
off to the private binary. A direct untagged Go build remains a development
build that runs all roles from one executable.

The [builder](../../app/desktop/build/main.go) generates a fresh Ed25519 key
per pair. Each image embeds the public key. A detached receipt binds their
ordered build digests. The [digest implementation](../../app/desktop/internal/desktopimage/pair.go)
covers the entire Linux ELF file. It accounts for the native code signing
fields on macOS and Windows. A missing, replaced or inconsistent member fails
verification. The live IPC checks still use the complete file digest, OS peer
PID, expected executable path, role and canonical profile. Only the installed
Helper owns the Helper lock. The launcher image owns the role locks for GUI, Quick Panel, standalone Cue,
Stack and Update. During shutdown, a GUI or Quick Panel process can exit
between the PID and executable lookups. The read-only probe then tries one
new connection with full peer verification. It never repeats a quit command.
A matching installation suffices for standalone Quick Panel
with an existing service, without a running Helper. See the
[macOS sampling procedure](../../app/desktop/prototype/helper/README.md)
and [Helper memory check](desktop-benchmark.md#macos-helper-memory-gate).
The service protocol stays unchanged. [Release packages](releases.md) install
both executables and the receipt together.

On Linux, replacing the installed files while Helper is running can leave
the old process listening on the profile socket. The next Desktop launch
rechecks that socket under the installation lock. It requests a graceful
shutdown only when the kernel identifies the same user's peer, the expected
Helper executable has been unlinked and the peer still has this profile's
background lock file open. The launcher signals and waits on the socket's
process handle (`SO_PEERPIDFD`). Without that handle it returns an error.
It never signals the daemon. A standalone daemon can keep running its
previous version until separately restarted.

If the old Helper exits between the locked probe and peer lookup, the
launcher checks again without sending another signal. It reuses a verified
successor or waits for the background lock to clear.

For unlinked views on kernels with `SO_PEERPIDFD`, the launcher waits for
the process to exit before reusing the role. If the kernel returns
`ENOPROTOOPT`, views use the existing numeric PID fallback. That path can
treat a closed listener as exit while the view still holds its lock.
Only views allow forced shutdown.

During final shutdown, Helper asks the GUI, Quick Panel, standalone Cue
and Stack to quit independently under one eight-second deadline. A GUI
that disconnects or rejects the request cannot block the other requests.
Restart and update preparation still report close failures to the caller.

On Unix, Desktop binds each role at
`<canonical profile>/desktop-runtime/<role>.sock`. Each address must leave
room for the terminating NUL in the platform socket address (103 usable
bytes on macOS). Only an overlong address uses the old private
`/tmp/unic-desktop-<uid>/<hash>-<role>.sock` path. Clients can still find a
previous build there during handoff. Both locations require an owner-only
directory. The existing profile, PID and executable checks apply to both.
Windows roles use named pipes.

The Unix accept loop checks the socket and held lock every two seconds,
including while idle. A missing socket is rebound by the same owner without
releasing its lock or closing accepted streams. The owner prepares a private
socket in the same directory and publishes it with a hard link. Publication
fails if another entry already occupies the address. The temporary socket-only
directory can be recreated. A conflicting entry is left untouched and retries
back off to ten seconds. A missing or replaced role lock stops admission and
requests normal role shutdown. Close and drain serialize with rebind. Cleanup
only removes the owned socket while the original lock still matches.
See [Unix listener](../../app/desktop/internal/desktopprocess/listener_unix.go)
and [endpoint selection](../../app/desktop/internal/desktopprocess/platform_unix.go).

Helper also coordinates Floating Stack sessions (`app/desktop/internal/desktopapp/stack`)
and launches an ephemeral `--role stack` overlay (`desktopprocess.Stack`, rendered by
`app/desktop/internal/stackui`) when a session is active. Settings changes to
`desktop.stack` (`display_mode` and `intercept_paste`, edited in Settings > Quick Panel
or via Quick Panel multi-select's `⌘K` action menu) hot-reload into the active
`desktopapp/stack` coordinator without restarting Desktop. See
[Floating Stack contract](../contracts/desktop-quick-panel-contract.md#floating-stack-desktopstack).

### Helper UI idle memory

Every new or changed host UI interaction must add **near-zero resident
memory while hidden** on macOS, Windows and Linux. This applies before
first display, while suppressed and after every dismissal or cancellation.
The budget measures the extra cost of the interaction above the existing
Helper with the same triggers enabled.

Keep only the state needed to detect triggers and coordinate pending work.
Reuse the native event loop. Load UI assets and create rendering resources
on demand. At dismissal, release the interaction's window, backing buffers
and drawing caches. Stop its animation timers, polling and rendering workers.
A late callback must not recreate a dismissed surface.

* **Cue.** Helper creates the native surface only for a visible interaction.
  Disabling, suppressing, dismissing or expiring the Cue releases its window,
  stops animation and transfer polling, and drops drawing buffers. The
  hot path reuses the Helper event stream without starting a Cue child.
* **Quick Panel hold progress ring.** Reuse the configured key reader.
  Start the redraw worker only after the [feedback delay](../contracts/desktop-quick-panel-contract.md).
  On macOS and Windows, check for simultaneous keys during an eligible hold.
  On macOS, a modifier binding also samples the session key-down counter
  and checks for a single stale ordinary key at registration. While idle,
  refresh the counter and retire that exception when the key reads up.
  Do not scan the keyboard on every idle tick.
  A combination cancels feedback and activation until the held key is released.
  Release, interruption, unbinding or activation can end a hold. When the
  last pending panel hold ends, release the surface and bitmap and stop the
  redraw worker. The reader can stay active for the next configured hold.
  On Windows, the Helper distinguishes polled panel holds from registered
  hotkeys until it grants foreground access to the panel process. The
  [foreground retry](../contracts/desktop-quick-panel-contract.md) runs only
  on opening and adds no background worker.

Verify the [idle memory delta](desktop-benchmark.md#helper-ui-idle-memory-checks)
separately from the total Helper memory limit.

## Window ownership

The [GUI host](../../app/desktop/cmd/unic-desktop/session_gui.go) creates
the main window session. The [panel host](../../app/desktop/internal/panelhost/host.go)
creates a session for each opening. The host supplies the client and can
reuse it. Each [session](../../app/desktop/internal/desktopapp/window/session.go)
owns its cancellation context, work queue, results and event subscription.
Cancelling a session only stops its work. Host policy can close other
roles as well, for example when the main window closes in lightweight mode.

```text
desktopui (main) ───┐
desktopui/panel ────┴→ desktopmodel/window ← desktopapp/window → localapi
    Production     cmd/unic-desktop → host adapters → unicd
    Demo           desktopdemo → in-process demoapi
```

The [main window](../../app/desktop/internal/desktopui/view.go) selects
History, Devices, Plugins, Settings or Audit. Each page supplies a
[layout](../../app/desktop/internal/desktopui/internal/frame/workspace.go)
to the same split view. Only the main window allocates
[workspace sessions](../../app/desktop/internal/desktopapp/window/desktop.go).
It can prewarm History before mounting any page.

The [production boundary check](../../app/desktop/e2e/acceptance_boundary_test.go)
checks transitive imports. Pages cannot import each other or a window entry.
The [main entry](../../app/desktop/internal/desktopui/live.go) receives
`window.Desktop`. The [panel entry](../../app/desktop/internal/desktopui/panel/process.go)
receives `window.Panel`. Both pass their own `window.Browser` to
[opening.New](../../app/desktop/internal/desktopui/internal/opening/binding.go).
The `frame` and `wake` packages do not depend on `desktopmodel`.
The shared toolbar reserves the same space while a refresh is pending.
The main window owns the rail animation and routes scrollbar input across
workspace changes. History holds its list while the scrollbar is pressed.
The History results pane watches the scroll position across row updates.
Rebuilt rows bind to the current indicator. The pane releases its timer
and animation when it closes.

The [window contracts](../../app/desktop/internal/desktopmodel/window/ports.go)
expose feature actions and borrowed display values. The ordinary settings
snapshot carries editable fields, revision and status. It excludes the
full configuration, relay secrets and plugin credentials. The dedicated
[external API session](../../app/desktop/internal/desktopapp/settings/external.go)
can provide the token for display and copying. It clears the token on exit.
The service validates and persists changes. Shared history and plugin
records live in `internal/localdata`. Display settings and diagnostics use
`internal/preferences` and `internal/diagnostics`.

The Devices page shows whether a trusted peer can restore its LAN path.
The [device session](../../app/desktop/internal/desktopapp/devices/approval.go)
checks the active source and revision and prepares the rearm request. Rearming
permits another request. It never approves the next invitation.

Each opening owns a [browse.View](../../app/desktop/internal/desktopui/internal/browse/view.go)
for search editing, projected rows, labels and bitmap lifetime. The
application admits queries and schedules content reads. The
[panel view](../../app/desktop/internal/desktopui/panel/live.go) can render
supplied rows before starting its observer. Its keyboard cursor, merge
selection and satellite belong to that opening.

Each live opening starts one event observer. Workers queue replies and
wake the owner. On recovery the owner invalidates pending history page
reads before applying queued replies. A [detail result](../../app/desktop/internal/desktopapp/history/details.go)
must still match the active query, requested item, revision and preview
level. Only the main window has workspace visits to retire.
The [wake owner](../../app/desktop/internal/desktopui/internal/wake/owner.go)
coalesces posts to a weakly held UI context. The
[opening](../../app/desktop/internal/desktopui/internal/opening/deadlines.go)
arms the owner's timer for the earliest pending deadline. A zero deadline
or session cancellation disarms it. Panel interactions and permission
refreshes can have separate timers.

The [retained view](../../app/desktop/internal/desktopui/retained.go)
tracks appearance, shell, dialogs and the visible page separately.
The panel has its own render signal. Repainting must never resubmit an
action. The view owns focus, selection display and bitmap release.
History restore normally uses the service. The host supplies standalone
text copying, clipboard fallback, Wayland shortcut files and probe output.

## Workspace lifetimes

A route change retires the previous visit. Window subscriptions and shared
history updates continue across visits. Rebuilding a control never starts
a second visit. Each warm Quick Panel reopen creates a new view with its own
[preview readiness signal](desktop-benchmark.md#现状), even for the same history item.

- [History](../../app/desktop/internal/desktopui/internal/history/page.go) owns the list, grid, scroll anchor, search controls, inspector and dialogs. Leaving dismisses transient menus and releases original previews. An [Audit jump](../../app/desktop/internal/desktopui/live_audit.go) selects the trace's history ID and requests the inspector. [Resend](../../app/desktop/internal/desktopapp/delivery/send.go) uses the same ID through the delivery session while Audit stays visible. Confirming a clear request in Settings queues the [storage operation](../../app/desktop/internal/desktopapp/storage/session.go) without leaving Settings.
- [Devices](../../app/desktop/internal/desktopui/internal/devices/devices.go) owns the pairing task, nearby discovery and invitation image. Leaving stops discovery and clears the task and image. Hiding the window also dismisses Nearby. The opening keeps the device snapshot used by other pages.
- [Plugins](../../app/desktop/internal/desktopapp/plugins/management.go) retires form reads and management actions when the instance, version or service changes. [Form reads](../../app/desktop/internal/desktopapp/plugins/form.go) leave the write queue available. The [marketplace](../../app/desktop/internal/desktopapp/marketplace/catalog.go) uses the disk cache on first automatic load. Explicit refresh and revalidation request remote data. Leaving cancels catalog reads. An explicit [installation](../../app/desktop/internal/desktopapp/marketplace/install.go) can continue. If the inventory reload fails after installation, only the returned plugin is updated.
- [Audit](../../app/desktop/internal/desktopapp/audit/session.go) starts reads only on a mounted visit. Leaving cancels queries and stops performance polling. The service keeps sampling while `audit.enabled` is true. Returning starts a fresh visit. The host supplies the export destination.
- [Settings](../../app/desktop/internal/desktopui/internal/settings/page.go) owns the selected section, drafts, shortcut recording, About and both Stack previews. Section changes update the selected row and body together. [Visits](../../app/desktop/internal/desktopui/internal/settings/live_settings_pages.go) follow section and host generation. A language or theme change keeps the current visit. [Notification permission](../../app/desktop/internal/desktopapp/notifications/permission.go) refreshes five seconds after a completed read while visible. Leaving cancels the read. A passive [shortcut check](../../app/desktop/internal/desktopapp/settings/shortcut_permission.go) cannot open system settings.
- The [window writer](../../app/desktop/internal/desktopui/live_settings_binding.go) admits revision-checked host configuration edits even while Settings is hidden. Update preferences use Helper. Audit retention and plugin forms have dedicated save operations. The host installs CLI tools, supplies local network addresses and opens file dialogs.
- The [cloud session](../../app/desktop/internal/desktopapp/cloud/session.go) handles login and relay configuration. Leaving Cloud and Sync stops usage reads. About loads sponsors while visible. [Announcements](../../app/desktop/internal/desktopapp/about/announcements.go) use the current version, release channel and language. The main window owns the refresh deadline. The [update workspace](../../app/desktop/internal/desktopapp/update/workspace.go) evaluates status and confirmation. The Update process installs and restarts.

## CLI service usage

Service commands acquire a generation-bound usage lease on their first request.
They reuse a running service or launch the sibling `unicd --cli-temporary` under the shared profile transition lock.
The final usage release retires a CLI-temporary service. CLI commands do not stop a borrowed standalone or desktop-owned service.
`unic config path` and `unic dev logs export` run without a service.
`unic history use` requires an available desktop clipboard adapter; starting a temporary service does not supply that adapter.
See [headless architecture](headless.md) for acquisition, ownership and adapter requirements.

## Unified content presentation and component acceptance

Main GUI, first-install setup, Quick Panel and demos use the same native BoardUI content resources through the public `boardui` controls and application-only `desktopkit` compositions. The former skin engine, platform token snapshots and selector are removed. System/light/dark remain scheme choices. OS frame policy, modifiers, tray/system menus, file and credential prompts, updater, clipboard ownership and focus/paste dispatch remain native host integration.

### Desktop workspace demo

From the repository root, `make run-desktop-demo` runs the native device map
with the five-peer sample in `app/desktop/internal/desktopdemo/testdata/`.
`DEVICES=10` and `DEVICES=20` select larger samples. `SEED` overrides the
sample path and `ARGS` passes additional options to the demo.

Desktop workspaces and Quick Panel each have one service-backed renderer. `unic-desktop-demo` opens these views with the production local API client and serves its `/v1` requests from an in-process HTTP handler. The demo stores changes in memory and publishes local API events through `GET /v1/events`. Restarting the demo restores the initial state from the built-in fixtures or the supplied seed. The production executable connects to `unicd` over a socket. Its dependency graph excludes the demo handler and its fixtures.

The demo accepts the JSON document generated by `tools/uipreview/seed.mjs` and converts it into local API, Engine and configuration types before serving requests. The handler supplies history, devices, audit traces and performance, plugins, and settings. The host supplies synthetic cloud usage and prevents external URL launches and native paste. The standalone Cue and Stack views use synthetic inputs directly. The optional `ui_preview` build tag adds the recorder's automation endpoint.

The software-view guard opens the production renderer, navigates its workspaces and Quick Panel, and verifies that all observed local API routes have handlers. A separate integration test verifies history updates, event delivery, and cancellation of the event stream. DesignSpec and workspace interaction tests also render through the production client and an in-memory handler. Unknown routes return HTTP 501. See the [UI preview guide](../../tools/uipreview/README.md) for the repeatable check.

The independent `boardui-demo` uses synthetic local form state and creates no product service/GUI/panel/tray role. Production pages use their existing live binding and runtime configuration. Canonical `boardui-settings`/`boardui-states` cases and the real-React replay cover the named component scenes. Production composition/migration/menu/surface cases cover their own shared-renderer scenarios. These results do not imply native OS keyboard/IME, platform accessibility, compositor or Windows memory acceptance. See the [native BoardUI contract](../contracts/boardui-native-contract.md) and [production migration receipt](../exec/boardui-production-migration.md).

## Desktop acceptance entry

`make desktop-e2e` is the canonical local and CI acceptance entry. Declarative testscript cases live under `app/desktop/e2e/cases`; the generated catalogue is checked during ordinary Go tests. The runner owns source snapshots, binary assembly, private profiles, per-case results and one HTML report. Batch smoke, nightly and native target jobs verify the corresponding shared build against the frozen source and keep per-case installations private. The owned service recovery case runs separately from the external service and panel lifecycle checks. It retains screenshots and continuously sampled window-content recordings for native cases, with source/program/evidence hashes. All 25 former Desktop acceptance entries are migrated into package-local scenario registries. The generated catalogue identifies each case's mode and environment. For Desktop changes, PR checks validate the catalogue. [Full checks](releases.md#ten-merged-prs) runs the curated smoke suite and affected isolated cases across four duration-balanced shards with a twenty-minute limit per job. Nightly CI (`desktop-e2e-nightly.yml`, also callable on demand) runs all ordinary isolated cases in six disjoint duration-balanced shards (thirty-minute budget per job) alongside the timing report and cross-platform native acceptance; full acceptance requires all six shards to pass. View cases retain decodable software-rendered checkpoints. The runner verifies Go JSON events and rejects skipped subcases. Registry/catalogue mismatches fail preflight. Original test entries and standalone scripts are removed.

The native script runner sets Simplified Chinese in its private profile so accessibility selectors resolve consistently across host locales. The separate `i18n` case exercises language changes.

Each DesignSpec cell owns its window fixture. For service-backed scenes,
set the requested language in the demo service before opening the window.
A history refresh can reapply that configuration during rendering.
History and the plugin marketplace also check the visible workspace
navigation label in the requested language. History layout and hover captures
wait until each entry in the current viewport has a cached detail and no
preview request remains pending.

The `boardui-surfaces` view case captures its idle baseline after entrance motion settles. It requires exact pixel restoration after pointer exit in both themes and checks that the Send to picker can be cancelled without sending.

The `settings-cloud-relay` view case applies asynchronous service results through
the Desktop view update path. It publishes simulated session, draft and busy
timestamp changes before rendering. With provisioning held, it checks that the
relay switch becomes disabled at the 120 ms threshold and keeps its bounds.

The `audit-management` process case toggles live collection and runs export, retention, cancel, clear, and restart assertions with a private service profile and its own deadline. The `data-binding` process case covers history, pair approval, send, and reconnect with its own service processes.

The `desktop_e2e` build tag imports mygo's opt-in automation plugin, assigns a unique application name and normally supplies the existing directory clipboard through the host Board seam. Untagged builds use the original system board and do not import automation. Ordinary native cases execute real desktop view actions against a production service and check directory-clipboard bytes. Those cases do not establish global key delivery, OS focus policy, system clipboard or cross-application paste.

Explicit `Environment: disposable-guest` cases retain the production system board only in a verified, authorized QEMU/KVM Wayland guest with its SPICE clipboard user agent stopped. They initialize private profiles through the production CLI, refuse locked sessions and hold only temporary idle inhibition. Ordinary runs and CI shards exclude these cases and retain NOT_RUN verdicts. The UTM adapter verifies VM/network identity and delivers each physical-input request at most once. Native clipboard read-back, actual target insertion, OS-window screenshots and mygo window-content recordings remain separate evidence. The [native integration receipt](../exec/desktop-native-integration.md) records exact scopes and unresolved failures. In the recorded Fedora KDE Wayland run, fresh capture failed while the main window was hidden; reopening and new capture passed. This is an unresolved acceptance failure, not an accepted background-capture guarantee.

The runner builds from a private frozen snapshot, so edits in the developer checkout do not change an active run. It rejects missing evidence, failed/skipped selected cases and source-snapshot mutation. It publishes the final verdict only after report/checksum generation succeeds. Native windows and services are stopped before private artifacts are removed. See the [E2E contract](../contracts/desktop-e2e-contract.md), [developer guide](../../app/desktop/e2e/README.md), and [execution receipt](../exec/desktop-e2e.md).

## Workspace verification identity

The [documentation review](README.md#verification) covers the tracked source.
It does not establish native interaction acceptance.
The startup acceptance manifest binds the current source and executable hashes.

## Code map and validation

Use `make desktop-e2e CASE=production-boundary` to check the installed tags,
the instrumented launcher and the dependencies of the Helper and demo.
The `search-contract` case uses a [window-free driver](../../app/desktop/e2e/historydriver/windows.go)
to page through real history and reconcile a rejected configuration write.
It replays the rows with a disconnected software list. The `data-binding`
case also drives the owner against two isolated services. It checks that one
paused submission retains the original history ID and the approved peer.

- [History session](../../app/desktop/internal/desktopapp/history/session.go) owns per-window admission, paging, selection and recovery.
- [History reads](../../app/desktop/internal/desktopapp/history/browse.go) probe the service revision and traverse the bounded window.
- [Service events](../../app/desktop/internal/desktopapp/refresh/events.go) select the affected readers. [Metadata reads](../../app/desktop/internal/desktopapp/refresh/metadata.go) fetch only the requested fields after startup. The [operation reader](../../app/desktop/internal/desktopapp/delivery/operations.go) tracks transfers and retries independently of history.
- [Search values](../../app/desktop/internal/desktopmodel/history.go) carry criteria, preview facts and selected IDs without a renderer or service client.
- [Browsing](../../app/desktop/internal/desktopui/internal/browse/results.go) projects accepted pages for one opening. The [main list](../../app/desktop/internal/desktopui/internal/history/live_history.go) restores its scroll anchor. Quick Panel keeps the keyboard cursor independent of the delayed preview.

- `internal/localconfig/manager.go` and `app/service/cmd/unic/cli.go` handle configuration and cache inventory.
- `app/desktop/internal/lifecycle/service.go` manages service ownership. `app/desktop/internal/desktopprocess` owns role locks and activation IPC.
- [Service and CLI](headless.md#code-map) covers command leases, launch, command requirements and adapter sessions.
- [History, restore and files](../contracts/desktop-history-contract.md) covers content ownership and cleanup. See [the pipeline](pipeline.md) and [history contract](../contracts/history-contract.md) for Engine behavior.

CLI E2E uses real paired daemons and directory clipboards.
See the [execution receipt](../exec/0016-sync-and-file-settings.md) for exact verification and remaining limits.

## Gaps

The Audit jump selects a record in the current History projection. It does
not fetch a record outside the loaded pages or change active filters.
The [jump scenario](../../app/desktop/internal/desktopui/acceptance_audit_test.go)
covers an already loaded record and an unavailable record.

Release signing, installation, update and rollback require native acceptance
with both executables and the receipt in the installed application.

The Settings tab does not expose every configuration key. For example, set `rendezvous_url` through the CLI or TOML. When it is empty, the service uses `UNIC_RENDEZVOUS_URL`.
Native clipboard and folder-picker interaction acceptance remains with the user.
Crash injection at every filesystem/database instruction and forced disk-full/unlink-failure acceptance are not complete.
Unknown retained-cache entries are not deleted through filename scans; only the ledger grants retained-payload deletion authority.

## Drop

Settings > Drop (闪传 in Chinese) edits [desktop.drop](../contracts/local-service-config-contract.md#desktop-drop).
The settings preview uses synthetic portraits and the radar's device badges
and completion mark. It shows the configured shake when enabled, then a
file dragged onto one phone. With shake disabled it starts on the open radar.
The pointer returns to pick up the next file before the loop repeats.
Reduced motion shows a still frame. The preview has no drop handlers and
does not read clipboard data or contact devices.

Helper watches both drag motion and the optional modifier hold. On macOS,
AppKit requires a fresh drag pasteboard with an advertised supported format
after primary-button down. Helper reads no payload. Windows samples only
during an explicit drag or while the foreground OLE drag window
(`CLIPBRDWNDCLASS`) owns mouse capture with the primary button held.
Explorer may omit the drag WinEvents. Ordinary selection capture does
not qualify. Overlapping notifications share one sampling session. X11 shares its existing XFixes XDND observation.
Wayland skips registration. No platform polls while idle.

The resident thread owns the detector in `app/desktop/internal/helper/drop_motion.go`.
Two reversals within 600 ms require three strokes, each returning within
about 35 degrees. The minimum travel per stroke is 20 logical points for
Light, 30 for Medium (default), or 45 for Strong. Changing the strength
discards the current gesture. Compare the first two
completed lengths within a factor of three to reject overshoot after a
long approach. The first successful trigger cancels the hold indicator.
Ignore further activations during that observed drag. Release, pause and
unregistration discard the samples. A modifier pressed before dragging
still follows the keyboard-only shortcut policy.

For held drags the radar opens centered on the pointer or beside it near a work area edge. If neither placement is safe the gesture ends without opening a window.
The private Drop command enters the Quick Panel role before clipboard panel
activation. `app/desktop/internal/drophost` creates an inactive window and
selects a `dropRuntime` for that opening. The production runtime queries paired
devices, submits content and observes receipts. A preview can supply an isolated
runtime before opening without changing the renderer or accessing the service.
The session publishes `desktopmodel/drop` snapshots. The `dropui` renderer reads those snapshots
and emits drop, retry, paging and close actions. It caches fingerprint traits
for the lifetime of the window and draws compact vector cat portraits around
a clear center. Pairing retains the full verification artwork. A monochrome
badge uses the shared device icon from `desktopkit` or the unknown icon.
The 320 × 518 DIP window shows up to eight devices per page. The opening
snapshot puts connected devices first and sorts each group by most recent
binding activity, preserving the service order for ties. Five to eight
devices follow an oval. Seven and eight use smaller portraits and targets.
During a copy drag, hovering for 500 ms over an available side arrow turns
the page. Leaving the edge or dropping there cancels the pending turn.
Only an avatar can submit. Busy windows disable both paging controls.
Before submission, each label shows a connection snapshot. During a send,
the selected device shows route selection until the operation reports its
transport. A Relay route on a LAN target shows the switch to Relay.
History and Audit also distinguish target identity from actual transport.
The progress ring follows one continuous path around the avatar. Once the
remote device receives the item or the relay stores it, a check replaces
only that avatar and its badge. Over 350 ms the portrait shrinks and fades,
the disc expands and settles, and the check draws from left to right.
Reduced motion shows the final check immediately. The footer distinguishes
the two outcomes.
Reaching 100% alone does not show the check.
The radar uses the window paint clock for a nine-second clockwise sweep and a
4.4-second ripple. The sweep briefly lights each portrait as it passes, then
fades over 1.6 seconds. Progress updates preserve the animation phase. The
center always shows a paper plane and the footer reports outcomes. Reduced motion
keeps the background static. Removing the view stops its frame requests.
On Windows, the frameless window requests system corners and Acrylic.
When shown without focus, it requests active nonclient appearance to keep
the material visible without activating the window. The renderer keeps an
opaque background if the material is unavailable, transparency is reduced
or high contrast is enabled. macOS rounds the window at 26 DIPs.
On macOS 27 and later, Drop enables `effectIsInteractive` on the existing
`NSGlassEffectView` when the setter is available. The drawing surface
continues to own drag events.

The close button precedes the title on macOS and follows the gear on Windows and X11.
The header gear closes the radar and opens Settings > Drop through the
existing main-window route. The panel role waits for this request to finish
before retiring. The close button dismisses the radar without navigating.

The role checks the button again on gesture opening. A late release can
dismiss the window but cannot synthesize a drop. Closing cancels UI work.
A cold Drop-only role retires immediately under normal cache policy, while a
prewarmed or already used clipboard role retains its existing idle policy.

`desktopapp/delivery.SubmitDrop` rechecks the selected peer and uses the
existing explicit submission API. The service owns admitted work. The client
never calls clipboard apply, capture or paste. See the
[Drop interaction contract](../contracts/desktop-quick-panel-contract.md#drop).
