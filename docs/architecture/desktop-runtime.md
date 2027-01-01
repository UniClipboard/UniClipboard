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
# Desktop configuration and received files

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

Quick Panel and Drop share a panel material policy. The window and flyout
constructors in `windowchrome` resolve native material, corners and inactive
window appearance. Both request Acrylic on Windows. `desktopkit.Kit.PanelSurface`
owns the canvas, tint and accessibility fallback. History, preview,
multi-select, action menu and suggestion windows
share a theme tint in focused and keep-focus openings. On Windows, the
clipboard uses a cool light tint, softer dividers and a 1 DIP inner highlight
when Acrylic is active. DWM supplies the outer outline and shadow. The mounted panel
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

Desktop imports `github.com/egoist/mygo`. The root `go.mod` pins the UniClipboard
fork of beta.19 for the Windows D3D11 and Linux Vulkan backends. Check the
resolved revision with `go list -m github.com/egoist/mygo`. Desktop view tests
use one `AccessAll` snapshot for parent IDs, visible bounds and unclipped layout.

The desktop renderer uses mygo's retained view model. Native events and completed
service requests publish state on the window thread. Query and detail
updates keep history selection and scroll position in the collection model.
The History list and grid retain the Shift range anchor by entry ID across
content refreshes. In list mode, selecting multiple entries opens a batch
selection inspector with kind/size/favorite facts, a removable selected-items
card, a clear-selection header control, and a floating bottom batch action
dock (favorite/unfavorite and delete). The selection delete action and Delete
key confirm the current selection. The grid drawer, context menu and hover
shortcut (D) target the whole selection when invoked on a selected entry. An
unselected target remains a single-entry action. Cancellation leaves the
entries intact.
Only a measured viewport advances the thumbnail and paging windows.
Startup, recovery, and delayed loading indicators use deadlines.
The workspace border draws the two straight edges as rectangles and rasterizes
only the rounded corner. An unchanged device snapshot preserves the device
identities used by the History action dock, including on scheduled recovery.
For a single selection, a favorite reply updates the mounted button's color
and accessible label. The same button finishes its release animation even if
the service confirms the write before the next frame.
Desktop reads sync compatibility from the local service. The Devices
navigation indicator gives pending approvals priority over update reminders.
Affected map cards show an update badge. The device settings panel
shows which device needs an update in an inline pill. Its
popover displays the report acceptance time for cached guidance and offers to
recheck the peer or check for a local update. The badges and popover preserve
the height of the device cards and header.
On macOS, the main window returns unused Go heap pages when no detail reads
remain, ten seconds have passed since the last History paint or image preview
read, and the backed heap reaches 32 MiB. The existing wake scheduler handles
this one-shot deadline. A paint can restore GPU textures without changing any
history records. The background collection preserves the preview cache.
See the [Desktop memory check](desktop-benchmark.md#macos-desktop-idle-memory-gate).
The upgrade to mygo 1.0 changes the Linux backend to GTK 4.14 or later.
Window chrome and the Wayland dismissal backdrop use GTK4. X11 and Wayland
require separate native acceptance.
`windowchrome.NewMainWindow` owns taskbar identity for both frame styles.
Windows uses the Windows icon. On Linux, the active GDK display selects the
backend. X11 (including XWayland) receives the PNG icon and keeps its window
class. Wayland sets the shared desktop entry ID `app.uniclipboard.Unic` on the
GTK surface before the first map so Plasma can resolve the installed icon.
An unknown backend skips native identity setup. Other windows keep their
existing frame and identity policies.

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

## Receive sound

The Desktop Helper plays a bundled three-note electronic chime once when a sync
receipt containing files is committed. The receipt can come from a device or an
external sync channel. Helper listens to the live
service event stream and reads the current **Settings > Notifications >
System notifications** switch at delivery time. Playback works while Helper
is active, including after closing the main window in normal mode, and uses
the system audio output. Text and image representations stay silent. Local
copies, send events, transfer progress, temporary transfers, and existing
history do not trigger playback.

## Action Cue

Apply the [Helper UI idle memory rule](#helper-ui-idle-memory) whenever
Cue is hidden, including while another interaction suppresses it.

Helper uses the notification event stream (`cue.updated`, `cue.cleared`, and
`operations`) to reconcile the current Cue slot and active inbound receive
transfers with the local service. Helper draws the confirmed state in a
non-activating 44 DIP window. It limits pointer input to the visible pill.
On Windows, the layered window excludes transparent pixels and reports
painted pixels as client area so the underlying STATIC control cannot
pass button clicks through to another window.
An action button changes its background while pressed under the pointer.
Releasing restores its hover color. Moving off the button removes the tint.
The same native session handles replacement, hover and progress. A new
slot invalidates a pending click. Closing a slot releases its shortcut and
drawing resources. An action that has already consumed its slot can finish
after the window closes.

Both views use the Cue controller's width. The first frame opens at the
estimated width of 180–640 DIP, subject to the available display area.
Each transfer reserves space for percentages and byte counts. Updates
within the same operation and phase keep the target width and any running
transition, even when the total becomes known or a unit changes.

A new operation, terminal state or action may resize the capsule. A
language or shortcut change can also resize an action. Each transition
starts at the current width and uses `cubic-bezier(0.22, 1, 0.36, 1)` over
360 ms. The close control follows the right edge. The expanding body
reveals action labels at their final layout widths.

`unic-desktop --cue` asks a running Helper to reconcile the service state.
When no Helper owns the profile, the launcher can still display a standalone
Cue with the existing service. `--cue-trigger` continues to invoke the
service directly. The [service slot](../contracts/local-service-plugins-contract.md#action-cue-slot)
owns the ID, expiration and atomic trigger. The launcher checks the
background lock again after acquiring the standalone role. A Helper
starting later asks that owner to yield and waits for its role lock.
Only one Cue surface can own the profile. A transfer can hand its active
send notice to the new owner.

For inbound file/directory transfers or payloads at or above 256 KiB, Cue displays
live receive progress (source device, content category, determinate/indeterminate
bar, and byte progress, without exposing filenames or clipboard text) with a
discard button (`POST /v1/operations/{id}/discard`). On completion, if a
follow-up Action Cue slot arrives, the same pill briefly shows completion and
morphs in place (width + cross-fade) into the Action Cue; otherwise it holds the
completed status briefly and dismisses. Cue translates host open actions into the
Desktop language and preserves plugin titles verbatim. Both pill width estimation
and rendering use the title returned by `cueview.ActionTitle`.

When the Quick Panel queues an explicit
outbound **Send to** request (`quickPanel.send`, `POST /v1/submissions` with
`async=true`), it hands off a `desktopmodel/cue.SendNotice` to Helper (`send-cue`, with
a standalone fallback that refreshes an existing Cue or starts `--role cue`)
and hides the panel. Helper keeps the latest pending notice for up to
15 seconds. Cue reconciles the send operation over `/v1/events` and
`/v1/operations`. Short sends display a green completion pill ("已发送到 …" / "Sent to …") for
1.6s, while slower/large sends display live determinate or indeterminate upload
progress with a cancel button (`DELETE /v1/submissions/{request_id}`) before
transitioning to the completion or failure pill. Helper preserves pending send
notices across Quick Panel dismissal suppression and registers its Cue shortcut
only after a matching action is visible. Opening Quick Panel or Stack
suppresses Cue. When both close, Helper reads the current service state.
On Windows, the shortcut and pointer action share the reveal executor.
Explorer receives a separately quoted path with `/select,`. For a custom
file manager, the shell opens the parent directory.
Settings > Quick Panel exposes `desktop.cue.*` (including
`allow_local_copy`, defaulting to false) and the six host-owned Quick Open
toggles (`desktop.quick_open.*`), while the Plugins workspace excludes host Quick
Open from the built-in plugin list.

## Copy feedback

**Settings → Copy Feedback** owns `desktop.copy_feedback`. Its `enabled`
switch defaults to false. The independent `text`, `images`, `files` and
`preview` switches default to true. The position is `cursor` by default,
or `left` or `right` for bottom corners. `duration_seconds` accepts 2, 4 or
8. Zero selects 2 seconds at the pointer and 4 seconds in a corner.
The Display options group places a single animated example below the duration
control. The example and its description sit side by side when space permits
and stack on narrow screens. The description reflects the selected timeout
or the fixed check duration. The GIF follows the selected
content type, corner or pointer position and image preview switch. Reduced
motion uses a representative frame. The Try it button sends only a sample
choice to Helper and leaves the clipboard and history untouched.

The service binds the accepted local observation to a
[short-lived private response](../contracts/local-service-contract.md#desktop-copy-feedback).
The existing Helper stream initiates a read. Only the current generation
may use its result. Quick Panel, Floating Stack and Action Cue take
priority. A new copy, changed preferences, suppression or shutdown retires
the old presentation. No new watcher, system notification or independent
window process is required. There is no background feedback without Helper.

- `helper/feedback.go` paints a passive 850 ms check or an aspect-fitted
  image and badge. The frame fits the image within 88 × 72 DIP, with a
  narrow border and an overlapping corner badge. The window follows the pointer and flips at display
  edges. macOS and Windows use static frames when system motion is
  reduced. X11 uses a static shaped window. Where tracking is unavailable,
  a supported Wayland layer can show a compact input-transparent fallback.
- `cuenative/copy_card.go` reuses the interactive Cue backend for fixed
  cards. Hover pauses dismissal. Selecting an image switches between
  compact and enlarged presentations of the same bounded thumbnail.
  A card never registers a shortcut or consumes an Action Cue slot.
  The countdown targets 60 Hz and repaints its own region. macOS and
  Windows fade the card during the final 180 ms. Hover pauses expiry.
- The [Helper idle memory rule](#helper-ui-idle-memory) applies to all
  modes. Include service-side image decoding in comparative measurements.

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

`internal/desktopapp/cue` manages admission, the controller, shortcuts and
the active transfer. `internal/cuehelper` executes confirmed open effects.
`internal/cueview` shares layout, localized text and palette calculations
between the standalone renderer and `internal/cuenative`. Helper uses an AppKit panel and
Core Graphics with Core Text on macOS, a layered Win32 window on Windows,
and Cairo with Pango on Linux. Windows draws shapes with GDI and text with
DirectWrite and Direct2D. It selects the base font by UI language and uses
system fallback for mixed-script labels. Grayscale text coverage is composited
at the window DPI. The visible surface keeps only the last label mask per
text style. It drops these masks on language changes and releases all text
resources with the bitmap. GDI also draws labels if native text setup fails.
Linux uses a shaped X11 window on a local display or a non-keyboard Wayland
layer surface where supported. Pango uses regular weight and the UI language.
Chinese and Japanese labels prefer the corresponding Noto Sans CJK family
and fall back to installed system fonts. X11 uses an explicit `GDK_SCALE`
or the root window's `Xft.dpi` relative to 96 DPI. Wayland uses the
compositor's preferred fractional scale with a viewport when both protocols
are available. Without a viewport it uses an integer buffer scale. Logical
control bounds stay fixed as the backing bitmap changes size.
If the display cannot present a safe surface, Helper leaves the shortcut
unbound.

On macOS the first bitmap renders in parallel with panel creation. Both
tasks use interactive priority only until the first frame completes or
fails. Helper releases the bitmap after drawing it. Later countdown frames
redraw only the close control. On Linux the private font map belongs to
the visible surface. System libraries may keep mapped pages after the
surface closes. Include those pages in the idle memory comparison.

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
a second visit.

- [History](../../app/desktop/internal/desktopui/internal/history/page.go) owns the list, grid, scroll anchor, search controls, inspector and dialogs. Leaving dismisses transient menus and releases original previews. An [Audit jump](../../app/desktop/internal/desktopui/live_audit.go) selects the trace's history ID and requests the inspector. [Resend](../../app/desktop/internal/desktopapp/delivery/send.go) uses the same ID through the delivery session while Audit stays visible. Confirming a clear request in Settings queues the [storage operation](../../app/desktop/internal/desktopapp/storage/session.go) without leaving Settings.
- [Devices](../../app/desktop/internal/desktopui/internal/devices/devices.go) owns the pairing task, nearby discovery and invitation image. Leaving stops discovery and clears the task and image. Hiding the window also dismisses Nearby. The opening keeps the device snapshot used by other pages.
- [Plugins](../../app/desktop/internal/desktopapp/plugins/management.go) retires form reads and management actions when the instance, version or service changes. [Form reads](../../app/desktop/internal/desktopapp/plugins/form.go) leave the write queue available. The [marketplace](../../app/desktop/internal/desktopapp/marketplace/catalog.go) uses the disk cache on first automatic load. Explicit refresh and revalidation request remote data. Leaving cancels catalog reads. An explicit [installation](../../app/desktop/internal/desktopapp/marketplace/install.go) can continue. If the inventory reload fails after installation, only the returned plugin is updated.
- [Audit](../../app/desktop/internal/desktopapp/audit/session.go) starts reads only on a mounted visit. Leaving cancels queries and stops performance polling. The service keeps sampling while `audit.enabled` is true. Returning starts a fresh visit. The host supplies the export destination.
- [Settings](../../app/desktop/internal/desktopui/internal/settings/page.go) owns the selected section, drafts, shortcut recording, About and both Stack previews. Section changes update the selected row and body together. [Visits](../../app/desktop/internal/desktopui/internal/settings/live_settings_pages.go) follow section and host generation. A language or theme change keeps the current visit. [Notification permission](../../app/desktop/internal/desktopapp/notifications/permission.go) refreshes five seconds after a completed read while visible. Leaving cancels the read. A passive [shortcut check](../../app/desktop/internal/desktopapp/settings/shortcut_permission.go) cannot open system settings.
- The [window writer](../../app/desktop/internal/desktopui/live_settings_binding.go) admits revision-checked host configuration edits even while Settings is hidden. Update preferences use Helper. Audit retention and plugin forms have dedicated save operations. The host installs CLI tools, supplies local network addresses and opens file dialogs.
- The [cloud session](../../app/desktop/internal/desktopapp/cloud/session.go) handles login and relay configuration. Leaving Cloud and Sync stops usage reads. About loads sponsors while visible. [Announcements](../../app/desktop/internal/desktopapp/about/announcements.go) use the current version, release channel and language. The main window owns the refresh deadline. The [update workspace](../../app/desktop/internal/desktopapp/update/workspace.go) evaluates status and confirmation. The Update process installs and restarts.

## Built-in plugin management

Open Plugins from the Activity Rail. Its sidebar links directly to each built-in
plugin, including Tailcat sync, Sensitive Content Guard, Smart Preview, content
classification and Export. The toolbar title and accessible label follow the
selected Plugins sidebar entry while the workspace stays open.
Its header shows status and offers an enable switch for independently
configurable plugins. The overview shows capabilities, pipeline stage and
subscribed events.

The detail pages edit the existing configuration through the revision-checked
local API. Desktop copies plugin maps and pointer values before editing and
retains the authoritative service snapshot after a failed write. A successful
save publishes the returned configuration on the view thread before controls
accept another write. Saved-but-unapplied and invalid-file states remain visible.

Tailcat exposes `text`, `images` and `files` policies. They apply immediately. The file permission covers files and entire directory snapshots, including empty trees. Settings > Sync owns global synchronization permissions, automatic-directory intent and the cross-network file limit. Other backends can set an additional `auto_file_max_bytes` threshold for automatic sends. The configuration writer omits zero backend thresholds so an unrelated edit cannot recreate the retired Tailcat key.

Content classification exposes enablement and a processor failure policy. The dropdown offers inheritance from `plugins.on_error`, explicit continue and explicit block-sync choices. The inherited choice shows the current global policy; the accessible value shows the displayed choice. These settings apply after restarting the service. Quitting and reopening Desktop restarts a tray-owned service. An independently started service requires a separate restart by its owner. The Plugins page shows a pending-restart notice and does not claim the saved intent is already running. Service restart notices across Settings and Devices expose a restart action. The tray closes the graphical views, restarts its owned service, and reopens the main window. If the tray cannot close a view, it returns the error to the requesting window so the user can retry. Reverting to the startup settings clears the restart notice. Existing history is not reprocessed.

Content classification provides an independent switch for each default regular expression, including File path. Its Automatic tags section contains the default email address rule and the opt-in JSON, table text, IPv6 and date rules. Users can add, edit and delete custom rules that pair a pattern with a target tag. The form validates the draft before saving it through the same revision-checked configuration API. A valid save that changes the active rules appears in the service restart notice. See [classifier settings](../contracts/plugin-contract.md#built-in-content-classification).

The built-in settings are host forms. See the [execution receipt](../exec/desktop-builtin-plugin-settings.md) for built-in management evidence.

Sensitive Content Guard invalidates pending row edits and deletions when
the rule draft reloads or a rule is added or removed. A stale action must
leave the current rules, validation error and unsaved state unchanged.

## External plugin settings

Desktop shows each declared operation only when the selected instance lists it in `describe`. This also applies to plugins without a settings form. Opening the detail, changing instances, restarting the service or finishing an operation refreshes availability. Desktop discards superseded responses and hides pending operations. A failed lookup offers Retry.

Desktop checks availability again when the user selects an operation. If the instance has withdrawn it, Desktop refreshes the list without sending `start` or reporting a failure. Request and execution errors still produce feedback.

Each operation opens a host-rendered dialog. Select Continue to acknowledge the displayed content. Desktop encodes QR data in memory and renders plain text. Refresh retires the previous dialog before starting another run. Close requests cancellation. Terminal results close the dialog and reload its settings.

The Plugins workspace shows a single restart notice when plugin configuration
or the selected external plugin's settings require a restart.

The Plugins sidebar lists installed external plugins discovered by the service.
It shows the instance ID alongside the name for additional runtime instances.
An external plugin detail page shows enablement, pending restart and any form
defined by its manifest. The mygo renderer uses the same portable Schema as the
service. Password fields show presence and allow replacement or clearing. Save
checks the last revision for the selected instance. After a successful update,
Desktop reloads the selected instance's Schema and revision if that instance
uses the updated implementation. The service hot-replaces running Lua settings
and reports a restart for Go settings.

The detail and list names come from the manifest's text for the current UI language, then the localized marketplace entry, then the plugin ID; the subtitle never repeats the ID. Marketplace cards and details resolve each `i18n` field for the current UI language and retain the default text for missing fields. Schema `title`, `description`, `group` and `option_labels` resolve the same way through `x-unic-ui.i18n` (see [plugin contract](../contracts/plugin-contract.md#展示文本与多语言)). Top-level schema fields carry the same inset as a settings row, the instance-creation control is a settings row, and the sync policy caption is the group footer.

Desktop renders ordered management groups and actions from the installed manifest. The selected instance supplies available operations. The native dialog renders numeric forms, one-use reveals, waiting and confirmation steps. Only active waiting or polling steps trigger reads. A channel candidate requires a separate host-owned registration prompt. Channel names and pause state come from Devices. Closing the operation cancels outstanding work and clears the dialog. See the [management profile](../contracts/plugin-rpc-contract.md#management-profile).

The bottom detail ActionDock `...` more menu (`history.actionbar_more` and legacy `history.toolbar`, deduplicated by key), the history list/grid right-click top-level context menu (`history.context_menu`), and the right-click "动作" submenu (`history.item_menu`) expose matching plugin Actions filtered by both declared `Accepts` and `Placements`, displaying each Action's bundled icon and plugin provenance subtitle (the duplicated per-item top history toolbar buttons are removed). When a single item has no matching Actions (or multiple items are selected), the context menu hides the "动作" submenu. For `export_file` effects (such as `builtin.export/export_image`), Desktop opens a native save dialog with format filters, streams the original history part atomically to the chosen path, and shows a completion toast with a "Show in Finder" / "Show in Folder" reveal action. Desktop honors each Action's declared `PostActions`: `copy` requests clipboard application through the active adapter, `notify` shows a window-level status toast (with running cancellation), `present` opens a BoardUI result dialog with copy, view-item, explicit `http(s)://` open-link controls, and a locally generated QR code (expanded by default) for non-loopback `http(s)://` URLs within scannable length bounds, `select` focuses the new history item, and `none` commits silently to history. A clipboard failure leaves the committed result in history. See the [settings contract](../contracts/plugin-settings-contract.md) and [Action contract](../contracts/clipboard-action-contract.md).

## Audit Log

Settings → Diagnostics & Privacy exposes Local audit and performance statistics.
It saves `audit.enabled` through the profile configuration API. The default is off.
The live view creates the workspace on enable. On disable it cancels outstanding
requests, drops cached results and removes the workspace and shortcut. A user
viewing Audit Log returns to History. Late replies cannot update a new workspace.
Resident roles follow profile changes. Helper notifies running standalone Cue and Stack
instances to reread the same setting. Disabled roles stop PID lease renewal.
Remote resource telemetry has its own switches.

The [Audit page](../../app/desktop/internal/desktopui/internal/audit/workspace.go)
owns filters, selection presentation, dialogs and performance controls. The
[window](../../app/desktop/internal/desktopui/live_audit.go) binds the export
destination and routes history jumps and resends using the displayed record ID.
The main window mounts one split view using the page's layout. The page observes
the current projection and starts a visit only while mounted. The
[application session](../../app/desktop/internal/desktopapp/audit/session.go)
cancels reads on exit and controls the next refresh.

When enabled, open Audit Log from the Activity Rail. The session queries the service for local
trace details, related Action traces and collection availability. Workspace,
timeline, and management labels follow the selected Desktop interface language.
The sidebar keeps **Clipboard traces** and **System & diagnostics** visible
when the selection changes. Audit Log opens with **All traces** selected.
Select a trace filter, **System and trust**, or **Performance** from the sidebar.
Resetting filters in **System and trust** keeps that view selected.
Trace IDs and structured evidence retain their stored values.
The **Received from peer** filter selects remote-origin traces, including
size-limit rejections. A rejected header has no retained content, history ID,
or receive-path evidence; its timeline shows the `size_limit` reason.
Clipboard timeline cards clip the header hover fill and expanded body to the
10 DIP corner radius. DesignSpec checks all four corners against the adjacent
canvas in the hovered remote receive stage.
The remote receive timeline shows the observed payload route, the underlying
P2P transport path (`direct`, `derp`, `peer_relay`, or `unknown`) when
available, and per-path bytes, chunks, and reception times. Sync target pills
likewise distinguish UDP direct P2P from DERP or peer-relayed P2P when
recorded. Older records show that route evidence is unavailable.
The sync target row shows the route, receipt status, and an optional localized
reason. The `transport_error` reason describes a transfer failure. History's
delivery details show the recorded target error when available.
The management menu exports the selected trace or the current filter results
in JSONL or CSV, sets the audit retention period, and asks for confirmation
before clearing.
Desktop owns the save dialog and publishes the destination file after the
service confirms a complete stream. Clearing invalidates the current view and
reloads the service snapshot. See the [local audit API](../contracts/local-audit-contract.md#local-audit-log).
The audit view distinguishes a verified clipboard echo from a host block before content access. A blocked echo has no history item or delivery operation.

The **Performance** view reads live and retained samples from `unicd`.
Its summary, background, trend, and ranking sections share an 18-unit horizontal
gutter. The ranking table uses an elevated card surface with a distinct border.
The Desktop smoke suite checks rendered section edges within one physical pixel at
1x and 2x, and samples the table fill and border against the workspace.
It labels the memory metric by platform: private working set on Windows,
memory footprint on macOS, and PSS on Linux. It displays unavailable process
memory as unavailable rather than zero. Legacy memory samples do not enter
the current memory trend; CPU samples remain visible.
The view filters by runtime type and preset or custom absolute time range, and
can refresh on demand. It can show a period sampled before a service restart.
Its trend charts and sparklines draw up to 1,024 returned timestamps. For raw
points they place each sample at its recorded time, hold its value until the
next sample (including Cue and Stack exit boundaries), and stop at the last
returned timestamp. They break at unobserved positions. Aggregated historical
points use separate columns and display their time resolution. Relative `15m`
and `1h` charts keep the newest 1,024 raw positions; custom and longer ranges
can aggregate older positions while retaining interval statistics. If a malformed response contains
decreasing timestamps, the Desktop view uses sample order for positions,
hover, and axis labels instead of drawing a line backward.
When `audit.enabled` is true, GUI, Helper and Quick Panel register their
PIDs and renew the registration every 30 seconds. Standalone Cue and Stack
register after acquiring their process roles. Disabling collection stops
renewal. Each process attempts to unregister its own PID on normal exit.
Standalone Cue releases its role lock before unregistering. Standalone Cue
and Stack use the local performance API without
enabling remote resource telemetry. Process registration runs independently of
telemetry settings.

The view separates current process totals from a GUI-absent background period.
`unicd` collects background samples after the previous GUI PID becomes
unreadable to the OS probe. It does not infer GUI absence merely from a missing
registration at service startup. It persists committed sampled periods in the audit
segments. The view can select a historical period or show the summary for the
selected time range. A period interrupted by a service restart is marked as
interrupted. Hovering a background timeline segment displays its detail summary
in a floating `RoleTooltip` overlay so the timeline card and downstream sections
never shift; the declarative DesignSpec suite enforces zero hover layout shift,
pixel-change isolation outside the target/overlay, and exact unhover pixel
restoration. The background total covers `unicd`, Helper and Quick Panel.
A valid tick contributes zero for an absent Quick Panel. Its peaks and sample
count describe actual readings. A Cue drawn inside Helper contributes to
the Helper reading once. Standalone Cue and Stack processes have separate
short-lived readings.
The period includes timestamps and a sample count; it remains available after
GUI returns or `unicd` restarts. `chart_gaps` marks unobserved service downtime.
The trend view breaks the line there. It does not draw a measured zero or
extend an earlier resource value through the gap.
See the [performance API](../contracts/local-audit-contract.md#local-audit-performance).

## Desktop workspace styling

### Adaptive layout

`desktopui/view.go` mounts one `SplitView` per workspace. At a fixed
application zoom, resizing preserves the workspace root. Chrome, toolbar
groups and panes can change independently. A change to application zoom
rebuilds the scaled root. `desktopkit.ShellChrome.Measure` divides the
client width by application zoom once. Display scale determines the raster
resolution. It does not change the layout thresholds in DIP.

The sidebar docks when the viewport can fit the rail, sidebar and requested
workspace minimum, with a floor of 900 DIP. Below 540 DIP the drawer also
contains navigation. The shell remembers a manual hide across automatic
transitions. Opening or dismissing a temporary drawer leaves that preference
alone. A change of docking mode immediately ends the old width animation.
Manual toggles within a mode keep their normal motion.

`WorkspaceMetrics.Width` describes the target body after visible chrome.
Flex rows wrap inside their measured parent. A layout that needs a minimum
for its first row declares it through `frame.Workspace.MinimumWidth`.
For optional density changes such as adding another virtual grid column,
`Kit.ReflowWidth` caps the measured width at the capacity just before
automatic collapse. This prevents a narrower viewport from promoting
content because chrome returned space. Explicit hiding releases that space.
The unified toolbar spans the client width and accounts for host controls
separately. Its controls never subtract the docked sidebar a second time.

| Consumer | Shared layout and ownership | Content-specific constraint |
| --- | --- | --- |
| Settings → Copy Feedback | `SettingsPreview` supplies one wrapping media and controls row. The selected example owns its GIF player. | Only this section requests the 674 DIP preview minimum. With the default rail and sidebar it docks at 918 DIP and stacks below 722 DIP. |
| Settings → Floating Stack | `CardGrid` wraps two selectable cards without replacing the players. | A card needs 240 DIP for the illustrated gesture and caption. The 12 DIP gap belongs to the grid. |
| Devices | `ToolbarMetrics.CommandText` keeps Add Device ahead of the refresh label. Map tools use the measured canvas. | Map tools reserve the opposite zoom cluster. Node coordinates and popover placement depend on the map pose. |
| Audit | `ToolbarGroup` moves filters with their focus below the toolbar when they cannot fit. `SplitDensity` selects list/detail and performance layouts. A pane that stays visible keeps its scroll container. | The 300 DIP list and 400 DIP inspector need 700 DIP together. Wider inspector tiers at 420, 460 and 540 DIP fit trace-specific fields. Process pairs and trend charts require different plot widths. |
| History | `Pane` owns single-pane navigation. `GroupedGrid` uses `CardGrid` capacity after padding. `ToolbarMetrics.Fits` budgets the card-size slider. | Card size follows the user setting. The virtual grid needs an integer column count for row indexing. |
| Plugins | The marketplace header, artwork, skeletons and cards use the same two-card capacity on direct entry and on return from an instance. Only settings routes add `SettingsContent`. Schema and security form headers reuse `SettingsRow`. | Marketplace cards reserve 300 DIP and a 14 DIP gap. Nested fields provide their own outer padding. |

The [component guide](../../app/desktop/internal/desktopkit/README.md#adaptive-layout)
shows how to add a preview. The [Desktop replay](../../app/desktop/e2e/README.md#resize-replay)
checks the whole shell at the transitions.

### Workspace surfaces

History and Plugins share the selected sidebar surface in
`desktopkit.SidebarSelection`. Devices uses the map accent to highlight
the selected row. History and Marketplace keep their search fields
in their existing locations and share a 32 DIP surface with the same focus and
hover feedback. Device refresh and plugin update checks use a 28 DIP toolbar
button that switches to an icon in compact windows.

Device settings use dividers between sync paths and above the device
actions. Approval panels retain their separate emphasis.
Device and plugin status badges share semantic colors. Green indicates a
positive state, blue indicates information or an available update, and
installed plugins without configuration use a neutral label. Category and
publisher tags remain distinct from operational status.

Link covers anchor the dark gradient to the title and description so wrapping
does not move text into the bright part of the image. Marketplace recommendations
use a shallow tint and reserve artwork space only in wide windows.

## Desktop motion

Use the shared timings in `desktopkit/motion.go` for new main-window interactions.
Keep layout, hit targets and system controls stable. Start independent effects together.
Respect Reduce Motion, including when the user changes workspaces repeatedly.

| Interaction | Timing | Behaviour |
| --- | --- | --- |
| Rail press | 60 ms | Scale the icon while keeping the hover background unchanged. Commit on click. |
| Hover | Immediate row highlight, 120 ms dwell, 80 ms reveal | Reserve the timestamp slot. Cancel pending quick copy on exit, menu open or disposal. |
| Workspace | 100 ms heading and commands, 120 ms sidebar, 160 ms panes | Fade in the destination with up to 4 DIP of vertical travel in the panes. Keep the frame still. |
| Navigation | 160 ms | Move the selection between adjacent or nonadjacent top items from its current position. Settings stays independently anchored. |

Initial display, same-page updates and resizing do not trigger page entry.
Keep only the destination tree interactive. Drive paint properties from the UI
clock and stop at rest. Reduced motion skips interpolation but preserves hover
intent. Keep the rail position outside the page lifetime in `desktopui/view.go`.
In the single-item History dock, update the favorite icon and accessible action
label in place so a fast favorite write does not interrupt the release animation.

## Main-window decoration

`windowchrome` creates application-owned Desktop windows and selects the frame
for each window. History, Settings, Devices and Setup use the main window.
Quick Panel uses a frameless window with a parent-owned mygo flyout for preview
and Actions. On macOS and Windows, switching between visible single-item
previews eases the row anchor and visible height over 180 ms. A new target
starts from the current geometry. The incoming preview uses its final layout
inside a moving clip. Windows updates the native flyout bounds. On macOS,
AppKit can stretch a previous Metal frame during native resizing. Keep the
transparent preview surface at a fixed size for the current zoom and animate
the card inside it. Use the actual window origins to account for work-area
clamping. Verify text proportions in composited window captures because
application-rendered screenshots omit this scaling.
First display, menus, multi-select, reduced motion and Linux skip interpolation.
For a content-sized link preview with cover art, the flyout measures
the wrapped title, description and URL before applying its height cap. The body
scrolls independently of the tags. The `quick-panel:link-satellite` scene checks
the 16 DIP gutter above the tag bar and the visibility of both tags.
The independent Update window uses the system frame and includes the application
name in its title. The content pairs the application icon and name with the
current status. The window expands for an update offer, reserves a scrollable
area only when release notes exist, and returns to a compact size for download
and restart confirmation. Native
operating-system dialogs use their platform frame.

`desktop.system_window_frame` is a persisted boolean, defaulting to `false`.
Settings > Appearance exposes the same switch on Windows, Linux and macOS. The host
captures its value when creating each GUI window. Saving a change leaves the
existing window intact. The restart action recreates only the main window when
the frame preference is the only pending change. It preserves the tray, quick
panel, and service. Closing and reopening the main window also applies the preference. The GUI
compares saved intent with its own captured value for the pending notice. The
UI-free service stores the preference and never adds this host-only key to
`restart_required`; an older service generation does not keep a recreated GUI pending.

With the preference off, the host uses mygo's hidden native title bar, retaining
resize edges, rounded corners and shadows. macOS keeps its real system traffic
lights over the application-owned window top. History and Settings use one
44-DIP top band across macOS, Windows, and Linux. There is no separate
application-name row. The full-height sidebar reserves the native control band;
its persistent toggle remains outside the hidden/inert sidebar. The content
heading leads its toolbar, and view/search/actions trail. The 32-DIP search
field has 6 DIP of vertical clearance on each side. In a narrow window it
slides no farther than half the 6-DIP gap to the stationary close button.
Both hit targets remain separate throughout the transition. Collapsed and
overlay layouts clear the native control area reported by mygo. Traffic
lights use a (14,14)-DIP native inset; no replacement buttons are drawn.
Setup extends its panel backgrounds behind the traffic lights and reserves a
draggable area. Loading and startup-error views fill the client area, including
the top band. A transparent drag area overlays the matrix below the native
traffic lights.

At Linux Desktop startup, an empty `GDK_BACKEND` is cleared so GTK can select
the display backend from the session. Nonempty overrides pass through to GTK.

Linux custom mode (`desktop.system_window_frame = false`) removes the separate
`NativeView` white strip and shares the same unified 44-DIP Unic application
toolbar across History, Settings, Devices, and full-bleed Setup (`Settings >
Appearance` labels this switch `"使用系统原生边框"`). `windowchrome` probes runtime
`SessionCaps` (`Display` of type `display.Server`, `Decoration` of type `DecorationMode`, `StartButtons`, `EndButtons`,
rounded-corner / tiled-edge support) via GTK/GDK and `mygo.Theme`:
- Ordinary floating main windows clip root content (`ScaledUiRoot`, Setup, and
  startup/fallback views) to 12-DIP rounded corners through the MyGo renderer.
  GTK4 CSS tracks straight and tiled edges. Composited X11 uses an empty
  native title bar to retain the GTK decoration margins. Opaque X11 uses
  the XShape bounding region when available. GTK4 reports maximized,
  full-screen and tiled edges through `GdkToplevelState`.
- Quick Panel and its flyout share the Linux surface setup, root clipping, and
  XShape fallback. mygo provides the GTK popup surface and keeps it anchored
  to the panel. Keyboard focus stays in the panel. On Wayland, the compositor's
  server-side decoration preference applies to ordinary top-level windows.
  Frameless panel windows and popups use the available client-side rounding.
- Window buttons (`minimize`, `maximize`, `close`) bind dynamically to
  `mygo.Theme.WindowButtons()` (`Start` before toolbar heading/sidebar controls,
  `End` after trailing toolbar actions, updated live on `mygo.Theme.OnUpdated`).
- **Capability fallback matrix** (design targets vs runtime probes; real-DE visual acceptance remains gated per environment):
  - GNOME X11 / XFCE / Openbox (composited X11): live `gdk_display_get_default` X11 detection + `gdk_display_is_composited` enables `Transparent = true` ARGB rendering, GTK CSD shadows/`_GTK_FRAME_EXTENTS` (with an unshown zero-height titlebar widget so no second title bar appears), `ApplyRootFrame` 12-DIP rounded corners (skipping `XShape` masks on RGBA composited screens), inner + CSD edge resize, and GTK button layout via `mygo.Theme.WindowButtons()` (`appmenu:close` -> right-side close button only, or user's configured layout).
  - GNOME Wayland (`xdg-decoration` absent): Wayland GTK CSD shadows/resize edges + alpha-enabled GTK4 surfaces + `Theme.WindowButtons()`.
  - KDE Plasma / KWin (GTK decoration probe + empty `WindowButtons`): `ResolveSessionCapsWithProbe` detects both `CompositorPrefersSSD` and empty `mygo.Theme.WindowButtons()`, resolving `DecorationCompositorSSD` and omitting duplicate toolbar caption controls and CSD corner rounding.
  - Tiling / buttonless compositors (Sway, Hyprland, Niri, i3, or GNOME with empty `gtk-decoration-layout`): when `WindowButtons` is empty without compositor SSD preference, `ResolveSessionCapsWithProbe` resolves `DecorationTilingMinimal` rather than assuming a compositor-drawn title bar, omits caption buttons, and straightens screen-contact edges.
  - Non-composited X11 (`!gdk_screen_is_composited`) or non-RGBA X11 visual fallback: `windowchrome.Configure` keeps `Transparent = false` (opaque visual, no transparent root clear), retains a 1-DIP hairline border, and applies direct X11 XShape (`XShapeCombineRectangles`/`XShapeCombineMask`) rounded corners when available or crisp `0`-radius corners when `XShape` is absent.
- **DE / Compositor extension checklist** for adding new Linux environments:
  1. Verify display server detection in `app/desktop/internal/display/display.go` and decoration policy in `app/desktop/internal/windowchrome/session.go` (`SessionCaps`).
  2. Verify `gtk-decoration-layout` / `mygo.Theme.WindowButtons()` mapping for Start/End button slots and RTL/LTR sidebar placement.
  3. Verify `GDK_TOPLEVEL_STATE_*_TILED` / workarea snapping flags for edge-straightening in `ResolveCornerRadii` / `LinuxWindowEdges`.

With the preference on (`desktop.system_window_frame = true`), Windows, Linux
and macOS use the single normal native/WM title bar with matching theme styling,
omitting duplicate in-toolbar caption controls and fallback bands.

Windows custom mode disables native caption buttons. The existing SplitView
provides a trailing toolbar slot. The host supplies Minimize, Maximize/Restore
and Close after the existing history commands. Search, history commands and
caption buttons share one 44-DIP band. Settings and plugin details use the same
slot. Ordinary pages have no separate `unic` caption row. Search shrinks to the
available width while caption and command hit targets retain their sizes.

Setup and offline migration extend their panel backgrounds to the window top.
The same controls occupy the top-right of a transparent 40-DIP draggable
region. Setup reserves space for the region in both wide and compact layouts.
Loading and startup-error pages extend the matrix to the window top. A
transparent 44-DIP drag region overlays the matrix and holds caption actions.
Linux positions those actions according to the session button layout.
Only empty toolbar regions drag. Interactive children retain input. mygo owns
native hit testing, edge resize and double-click maximize. Maximize/Restore reads
the OS window state; the maximize element uses mygo's native maximize-button
marker. Windows 11 Snap behavior requires separate native acceptance. Close
invokes the existing GUI-close lifecycle and does not recreate a tray. System
mode uses the native caption controls. See the
[acceptance receipt](../exec/desktop-window-chrome.md).

The startup-error page shows the failure inline and offers Retry and Export
Diagnostic Logs. Diagnostic export results appear in a toast.

## Native application updates

Desktop registers an update-capable direct installation or standalone Windows portable archive with the profile's unicd. The service owns the background schedule, manual feed requests, release selection, and existing preferences in `updater.json`. Desktop verifies the signed update manifest returned by unicd before accepting the selected archive. The [release architecture](releases.md) describes source selection and verified downloads. The background schedule continues while the registered service runs in lightweight mode. Settings > About and the tray menu open the same independent Update role for a manual check. The tray forwards actions and reads service status for About. The [local service contract](../contracts/local-service-contract.md#desktop-updates) lists the service endpoints.

Each profile has at most one Update role and one native update window. The window reuses its instance across repeated check requests and main-window close or reopen. Windows requests normal Z-order placement above the active main window while preserving its keyboard focus on a background offer. The Update role presents release notes, manages installation through the mygo updater SDK, and relaunches the Desktop launcher. After verification of the full archive or the signed patch and its identity index, it asks for restart permission. It retires Desktop views and any tray-owned service once per approved installation. A fallback after reconstruction failure reuses that approval only within the same installation attempt.

Desktop packaging includes the `mygo_updates` build tag when the package has an update key. The SDK checks the installed build at `App.Run`. It retains the previous version until the first successful start. If that start exits abnormally before confirmation, a subsequent start restores the previous version and records the failed build in the profile. This check cannot detect failures that occur before the SDK starts. The profile installation lock blocks a new tray or lightweight service startup during installation. On macOS the Update role holds the lock until quit, when the SDK helper takes over the bundle replacement.

`desktop.update_channel` defaults to `stable` and applies on the next check. Switching About to `alpha` requires explicit confirmation before saving the preference and checking. Package-manager installations and portable archives on other platforms route About's update check to their package-manager or release-page instructions. The [release architecture](releases.md#native-application-updates) defines signed identity verification and deployment prerequisites.

The About view loads the public sponsor feed on demand and hides the sponsors section when empty or offline. Both sponsorship actions open the [official sponsorship page](https://www.uniclipboard.app/sponsor). The footer links to the [privacy policy](https://www.uniclipboard.app/privacy) and [terms of service](https://www.uniclipboard.app/terms).

## Incremental history browsing

When switching between list and grid, History paints the results in place at
full opacity. The grid uses the retained content area's width for its first
frame, then follows its own measured width on resize. The toolbar can animate
the layout selection and card size slider independently.

Last Recorded orders the main window and Quick Panel by recording order. Each row shows the last occurrence time.
Recently Used also considers the last successful restore and displays its time when it is later than the last occurrence.
Creation filters still use the first creation time.

Desktop loads history in 50-entry cursor pages as the list or grid approaches its loaded end. It retains a 500-entry sliding window, bounded cursor checkpoints and one selected detail outside that window. Scrolling toward an evicted newer page reloads it automatically. Stable item keys retain surviving scroll anchors.

When a replacement query publishes results, the main history list or grid scrolls to the first group header. If the results contain an item that Desktop has requested to reveal, Desktop scrolls that item into view instead.

The [tag manager sheet](../../app/desktop/internal/desktopkit/sheet.go)
keeps its modal scope and selection through the exit animation. The native
owner schedules the end of that animation at the BoardUI deadline so input
returns to history even if the host stops delivering frames. Reopening the
sheet cancels the previous deadline.

### Interactive control contrast

`TestDesignSpecLaws` checks visible enabled controls in each registered scene,
including the selected and checked states shown by the fixture. The minimum
contrast and required roles are in `app/desktop/designspec/laws.toml`.
`TestDesignSpecInteractions/contrast` also moves the pointer over each target,
presses it and cancels the press. It follows newly revealed row actions and
opens the history context menu in a separate fixture. This sweep runs in both
themes at 2x with Chinese labels and the scene's default viewport.

The pixel check covers labeled controls at least 20 × 20 DIP. It compares
separate ink runs against the control fill so a bright icon cannot compensate
for a dim label separated by at least 3 DIP of whitespace. Empty editors,
occluded controls and decorative color swatches do not supply label samples.
The static scan uses full layout bounds to avoid treating the visible top
of a card cut off by the viewport as a complete button.

### History previews

Hovering a history list row reveals the quick-copy button. Hovering the
button switches both its icon and label to `text-on-accent` on `accent-500`.
DesignSpec checks the hovered label against the button fill in both themes.

When copying a history item returns `unsupported`, Desktop tells the user that
the device cannot copy the content. Only pairing should suggest switching
sync channels for an incompatible ticket.

Desktop keeps link-tagged items as text. The list, grid and selected detail use a valid stored `link_preview.v1` annotation for the link preview. Without an annotation, they show the original text. When enrichment updates an item's revision, Desktop refreshes its cached annotation and assets through the local service while retaining the cached clipboard content. See [history enrichment](pipeline.md#asynchronous-history-enrichment).

The history list, grid and both detail layouts use stored Smart Preview annotations for verification codes, colors, JSON, QR codes, archives and tables. The verification code detail includes the original message. Color previews use swatches and show HEX, RGB and HSL in detail. JSON previews show the top-level count and a bounded, collapsible field tree. The original JSON text is available in the detail. QR previews keep the image and display the decoded text in detail. The user can select the decoded text or explicitly open an HTTP(S) link. Archive cards show up to 12 top-level ZIP/TAR entries. CSV/TSV and XLSX cards show at most four columns and five data rows; an XLSX without a readable grid shows sheet names. Copy and send use the original history item. Items without an annotation use the normal content presentation.

Web link previews use available artwork as the full-card background in the grid and selected detail. The list uses a compact preview. In the grid, enriched links without artwork and video metadata cards use solid tinted backgrounds. The video play emblem retains its hover feedback.

Image preview admission occurs before `HistoryContent` can open or materialize a
response. Each UI process owns one slot through response close and decode completion.
The independent GUI and Quick Panel reuse this implementation but have separate
queues; this is not service-wide admission. Selected originals take priority over queued
neighbors. Cancelling a queued request removes it without opening a response; a
cancellation racing admission returns the transferred slot. Each view retains its
four-job bound and cancels one pending neighbor when selection needs that job.
Text and directory metadata do not take the image slot. Single-file candidates
also take it because their image MIME/name can be known only after response open.

The Quick Panel requests visible rows first and prefetches up to three items
on each side (one image-grid row). Main History keeps ten on each side.
One second after the last image job finishes, with no detail reads pending,
the panel returns unused Go heap pages in the background if the backed heap
is at least 32 MiB. The selected original and visible thumbnails stay available.

History and Quick Panel share the same preview loader. When the service refuses
to open a content stream with `resource_exhausted`, the loader waits 25, 50 and
100 ms before successive retries. The same view job, cancellation and deadline
cover all attempts. If the service stays busy, the view pauses further neighbor
prefetches. Changing the selection or query lets the view retry those entries.
Rendering another frame does not restart the read. Preview retries never replay
a copy or paste.

One preview policy selects a supported image representation from history and
detects the encoded format of a single image file from a bounded prefix. It
handles PNG, JPEG, TIFF, WebP, GIF, HEIC, and HEIF, and accepts BMP files.
Animated GIF and WebP show their first frame. A file preview keeps the file
kind. Copy and export retain all original bytes, including later frames.

Streaming thumbnails use one 64 KiB input buffer over the shared byte limiter.
This separates codec read sizes from local-socket reads and permits short reads.
They stream the existing 32 MiB-bounded input through the existing
image codec and EXIF handling. Only inspected dimension-header bytes are replayed;
ordinary encoded images are not first copied into a whole-input buffer. The header
replay buffer uses the same encoded-input budget. Full decoding starts only after
the existing 16-million-pixel dimension check. A bounded remainder read detects
trailing input beyond the byte limit. Context checks cover reads and codec/resize
phase boundaries; a running codec/resize call is not preempted. Selected streaming
previews retain full dimensions and encoded reconstruction bytes within
32 MiB. An offset GIF frame generates a full-size PNG for reconstruction.
For a selected
original, a fixed 64 KiB copy buffer bounds individual read requests when the
response supplies a valid length. On macOS, PNG originals with a length hint
from 2 to 32 MiB use a read-only mapping of an unlinked private file for
reconstruction bytes. The bitmap owns that mapping until collection. Other
originals reserve their known buffer size once. Unknown or over-limit lengths
keep the bounded fallback. The actual byte limiter and raster check stay
authoritative when a hint is inaccurate. Neighbor thumbnails keep their streaming
path. See the [image implementation receipt](../exec/desktop-image-memory.md) and
[independent quick-panel receipt](../exec/quick-panel-memory.md).

JPEG, TIFF, and WebP image representations, animated WebP files, and all
HEIC and HEIF previews stage encoded input in a private temporary file.
Desktop limits staged image representations to 128 MiB and file previews
to 32 MiB. The staged decoder
checks dimensions before decoding. The source limit is 20 million pixels and
8,192 pixels on either edge. Selected previews have a longest edge of 1,024
pixels. macOS Image I/O handles staged JPEG and TIFF. The Go decoders handle
HEVC primary images, still WebP, and the first composited frame of animated
WebP. Desktop previews and cross-platform clipboard rendering share HEVC, animated WebP and first-frame GIF decoding in `internal/imagecodec`. Mobile
bindings reuse the shared bounded TIFF decoder. PNG, GIF, BMP and
single-file JPEG, TIFF and still WebP use the
streaming limits above. The GIF preview places the first frame at its
original offset on the logical canvas. Receiver history uses the same local
preview policy for content from direct connections, DERP and Hybrid Relay.

The GUI history list, grid, detail pane and Quick Look use the same bitmap
paint callback as the Quick Panel. They schedule CPU-pixel release after
accelerated painting. Software previews reuse their decoded pixels while the
view owns them. The bitmap keeps the encoded preview or original image for
texture recovery.

Windows history detail and Quick Look offer **Copy image** for a single file
with a supported, decoded image preview. GIF and animated WebP use **Copy
first frame**. The detail menu and Quick Look retain **Copy file**. Enter,
list actions, Quick Panel and automatic receive use ordinary restore semantics.
The GUI sends only a history ID to the [local service](../contracts/local-service-contract.md).
The adapter reads the leased original and verifies the native clipboard
before showing success. The [image contract](../contracts/original-image-contract.md)
defines the supported formats, limits and preservation rules. The dock shows
the completed action for 1.5 seconds. Copying the file leaves the image
button unchanged.

The Quick Panel keeps an available row thumbnail while loading the selected
image preview. When selection moves, it can restore that thumbnail immediately
and release the larger preview without fetching the thumbnail again.

Quick-panel reopening invalidates its cleared row projection even when the
service reuses an unchanged query/revision. It preserves the service cache and
reconstructs the real result list and satellite instead of an empty panel.

History events trigger revision checks. Configuration, peer, candidate and operation events wake their own readers. A 30-second bounded recovery probe detects missed notifications. An unchanged revision does not reload search results. Stream failure renews cursors, while query changes cancel stale generations. When the first result remains visible and singly selected in the main history list or grid, Desktop follows incoming results from the first page, selects the new first result, scrolls to the top and updates its detail. Otherwise, background reconciliation preserves the selection and scroll anchor. Filters and open detail state persist. Deleting the selected item closes its detail and preview. See the [search contract](../contracts/history-search-contract.md#incremental-desktop-browsing) and [execution receipt](../exec/desktop-incremental-browsing.md).

## History source application

The history detail header shows the stored source application's icon and name immediately after device/time.
It uses `HistoryItem.SourceApplication`, including metadata received from another device.
Application identity stays separate from the clipboard preview image and source-device label.
Desktop uses the supplied display name, or the application identifier if the name is empty.
A missing or malformed PNG uses the existing generic package icon; unknown application metadata adds no header item.
Long names stay on one line within a bounded area. The tooltip retains the full name and identifier.
Application names are never translated. The accessible group label uses the desktop locale.

The History list, grid, detail, and Desktop and Quick Panel source filters localize the built-in `local` and `migration` source IDs using the current Desktop language. Service catalogue labels cannot override these two display strings. Other catalogue labels, including device display names, are preserved. Source IDs, matching aliases, and stored history stay unchanged.
The [source application contract](../contracts/source-application-contract.md) defines capture and storage semantics.
The [Desktop source application receipt](../exec/desktop-source-application.md) records view acceptance and native evidence limits.

## Settings

Settings organizes active categories into three grouped sidebar sections:
General & Experience (`general`, `appearance`, `shortcuts`, `quickPanel`, `notifications`), Sync & Data
(`cloud`, `sync`, `external-api`, `storage`), and Diagnostics & System (`diagnostics`,
`developer`, `about`).

Settings page jumps use `Page.Select` to update the section and the sidebar
highlight together. A sidebar click is a no-op only when both the stored
value and the highlighted row already match the chosen item.

Settings > Sync preserves the cross-network file limit menu and keyboard focus
when unrelated settings refresh. Selecting a limit updates the latest configuration
so the save preserves other changes.

On macOS, Desktop uses `internal/keycap` to format shortcuts. Control and
Option appear as `⌃` and `⌥`. Settings, shortcut recording and the action
menu show a separate cap for each physical key. A slash separates alternative
bindings and an arrow separates successive strokes. Each binding opens its
own editor. The plus button adds a binding. Buttons, search fields and
explanatory text use compact labels. The controls retain their accessible
names and keyboard behavior.

Setup and empty History use the first configured Quick Panel binding, including
a hold duration. They use the platform preset only when there is no override.
An explicitly empty binding list suppresses the hint. Setup refreshes its
examples on settings changes. Quick Panel resolves its hints and commands
from the same snapshot. On macOS, list rows and image tiles always show
the complete result shortcut, including modifiers (for example, `⌘1`).
Image tiles use a contrasting backing.
Unbound results have no hint.

The Stack coordinator publishes the first registered paste and exit
accelerators in its private window snapshot. It refreshes them on binding
changes and clears them on registration failure. A live system paste
interceptor takes precedence for the paste hint. Native Cue uses the
configured trigger without loading the view toolkit.

Settings > Quick Panel keeps the double-click and position menus open through
unrelated background refreshes. Both controls save against the latest configuration
snapshot. Only macOS and Windows show the position controls.

In Settings > Sync > Hybrid Relay, the **Self-hosting guide** link opens the
system browser even when sync is paused or Relay is off. A Chinese interface
opens the [Chinese guide](https://docs.uniclipboard.app/zh/core-features/self-hosting-relay).
All other languages open the [English guide](https://docs.uniclipboard.app/core-features/self-hosting-relay).

Settings > Cloud and Settings > Sync > Hybrid Relay separate managed Cloud sign-in
from self-hosted relay keys: when `sync.relay.url` is empty (official hosted relay),
the UI hides the `sync.relay.access_key` input, replacement/clear buttons, and any
key-refetch control, highlighting only Cloud sign-in state (`active`, signed out,
`reauth_required`, or a non-secret manual/env fallback note derived strictly from the
service host's redacted `GET /v1/config` / `PUT /v1/config` `access_key_set` and
`env_access_key_set` flags rather than the Desktop process environment), the hybrid
relay enable toggle (which provisions a managed credential or starts sign-in when
needed), and the custom server URL field. Older daemon responses omitting `env_access_key_set`
default to `false`. In official fleet mode, `sync.relay.url` stays empty in
`config.toml`. The service supplies Engine with the authenticated origin directory
and the credential for each origin from `cloud-session.json`. Entering a custom `sync.relay.url` reveals the write-only access key controls
exclusively for that self-hosted server and hides the Cloud account row. Managed
device credentials remain isolated in `cloud-session.json` and are never shown or
written into `config.toml`. Desktop and the daemon share the
[pending rotation](../contracts/hybrid-relay-contract.md#cloud-session-recovery)
in that private session file. Switching to a custom server clears managed
device credentials while preserving any updated account tokens.
When reusing a standalone daemon, follow the
[shared profile rollout](releases.md#joint-cli-and-desktop-delivery).
An older daemon can lose the pending operation even under the profile lock.
The Cloud session guards concurrent operations
immediately. The view delays the busy indicator by 120 ms.

When Cloud sign-out leaves official Relay without a fallback key, the service
saves Relay as disabled and notifies the Engine. A temporary credential hold
keeps Relay configured. The Engine withdraws the mailbox route from compatible
peers only after Relay is disabled. See the [clipboard pipeline](pipeline.md#current-behavior).

The Cloud and Sync pages show official monthly relay usage for a signed-in
account. The service projects its effective relay mode through the
[local configuration API](../contracts/local-service-config-contract.md#hybrid-relay-host-status-projection).
A saved custom URL or a service-host environment override to a custom relay
suppresses quota requests and quota indicators, including the Cloud sidebar
indicator. The sidebar still reports sign-in recovery. Desktop discards
pending usage results when the profile or sign-in changes.
The Sync page places monthly usage after the account controls so an async
usage result keeps sign-in and sign-out controls in place.

Settings > Notifications exposes `desktop.notifications.enabled` and `desktop.notifications.device_pairing` (both defaulting on and applying immediately without a restart), passive system notification status reading, an explicit test notification trigger, and an Open System Settings action. While this page is open, the next passive permission read starts five seconds after the previous result is applied, even when the page is idle. The view cancels its scheduled wake when it is replaced.

Pending device and sync-path approvals appear on the Devices navigation icon and the map's approval button. The GUI also updates the Dock/app badge count, shows a dismissible toast with a direct link to fingerprint verification when viewing other pages, and offers a tray menu shortcut.

Settings > Appearance exposes `desktop.color_mode` as `system`, `light` or
`dark` (default `system`) via visual theme cards, alongside `desktop.tray_icon`
and `desktop.system_window_frame`. The revision-checked configuration path
persists these host-only preferences. Window roles set MyGo's theme source
and watch configuration changes. The macOS Helper updates its AppKit
appearance. Windows and Linux use the shell's menu theme.
Main GUI, setup and Quick Panel therefore consume the same saved scheme. The
[appearance receipt](../exec/desktop-settings-appearance.md) proves configuration
and production binding behavior; native appearance remains separate acceptance.

Settings > Diagnostics & Privacy exposes persistent local/upload log levels,
per-signal telemetry switches with inline runtime/dropped status pills,
effective diagnostic state and bounded fifteen-minute debug overrides with live
countdown badges. Overrides use existing diagnostic operations without editing
the saved configuration. The view schedules status refreshes while this page is
open. The Desktop host selects the archive destination and calls
`logarchive.Export` in the current process for the active profile. Export safety follows the offline log
archive contract. Opening the logs directory remains host-owned. See the
[diagnostic receipt](../exec/desktop-settings-diagnostics.md).

The [report sheet](../../app/desktop/internal/desktopui/reportui/panel.go)
serves both this page and the startup failure screen. The
[Desktop report client](../../app/desktop/internal/desktopapp/reports)
prepares a local summary on demand, sends only the confirmed snapshot and
keeps private per-operation state for receipt checks and deletion. Opening
the sheet with prior receipts shows the most recent operation. **New report**
prepares a fresh snapshot. The [owner protocol](../contracts/observability-contract.md#desktop-support-reports)
runs independently of service availability, account state and telemetry.

Settings > Storage & Backup shows bytes and file counts for the legacy managed
cache through the existing service operation. It also shows the application
storage limit, receive directory, history retention tag exclusions, a confirmed
clear-history action and local data
directory/migration actions. The native folder picker and **Use Default Folder**
save `storage.inbox` through the revision-checked configuration API. The storage
row shows when the saved destination requires a service restart. The host
validates the selected folder against the same profile boundary as the service.
Clear history enumerates the current unfiltered
history through the service, then uses each record's normal deletion path.
The action includes favorites and records excluded from automatic cleanup. It
releases app-managed image and file content when no other holder remains. It
preserves source files and files in a user-managed receive directory. A partial
failure reports how many snapshot records were processed and permits retry.
Cache
values exclude the database, logs, user-managed receive directories and other
user files. An explicit refresh failure marks any retained sample as previous
data. The profile-directory opener remains host-owned. Full disk inventory,
manual cache maintenance and explicit search-index
maintenance are not supplied by these reads. See the
[storage receipt](../exec/desktop-settings-storage.md).

Storage also exports and imports a bounded portable-preference backup. It uses
an explicit typed allowlist rather than copying the profile or serializing the
full configuration. Import validates before preview, requires confirmation and
saves against the preview's original revision. Local identities, credentials,
plugin settings, paths, login registration, shortcut bindings and the separate
Desktop updater preferences remain excluded. Exports refuse existing destinations.
Version 2 carries the new file limit, LAN Direct preference and storage budget.
Version 1 backups map their legacy limits into the same settings.
See the [version 1 backup receipt](../exec/desktop-settings-backup.md) for
earlier process acceptance and native-file-panel boundaries.

On macOS, first-install setup offers an optional Accessibility step before
entering Desktop when permission is missing. The step can open a floating guide
beside System Settings, where the user grants permission. Users can skip the step.
The guide appears and reappears without taking keyboard focus from System
Settings or its authorization prompt. After a grant, the success message
stays visible while the main window regains keyboard focus.

Quick Panel settings display the current application's Accessibility permission
status and provide Refresh and Open System Settings actions. If permission is
missing, Open System Settings also opens the guide. When the guide reports a
grant or closes, Desktop rereads the status. macOS uses mygo permissionflow.
Other platforms report this permission as unsupported. Reading status never
requests permission. The paste owner checks permission before use. Reads and
actions use independent bounded workers with generation and cancellation checks.
See the [permission settings receipt](../exec/desktop-settings-shortcuts.md).

| Key | Default | Effect |
|---|---|---|
| `desktop.color_mode` | `"system"` | Select the shared system/light/dark scheme for native Desktop roles; apply saved changes without a restart. |
| `desktop.mode` | `"normal"` | Manual activation always opens the GUI. Normal GUI close keeps tray/service; lightweight GUI close leaves only unicd. Explicit background entry omits the GUI after setup. Lightweight login is service-only; normal login uses its background preference. |
| `desktop.launch_at_login` | `false` | The running tray applies login registration; actual OS status is displayed separately. |
| `desktop.tray_icon` | `"cat"` | Immediately select one of the ten pixel-cat styles (`cat`, `amber-tabby`, `tuxedo-one-bit`, `pastel-calico`, `voxel-siamese`, `mint-lcd`, `violet-arcade`, `moon-dither`, `tin-robot`, `golden-shaded`) or legacy `glyph`; no restart required. |
| `desktop.start_in_background` | `false` | Normal login startup only: true omits the GUI, false opens it. Manual activation always opens the GUI; explicit `--background` always omits it after setup. |
| `desktop.notifications.enabled` | `true` | Master switch for native Desktop system notifications; applies immediately without a restart. In-app badges and prompts remain visible. |
| `desktop.notifications.device_pairing` | `true` | Send system notifications when a device requests to join or add a sync path; applies immediately without a restart. |
| `sync.enabled` | `true` | Pause content sends and receives. Keep Tailcat connectivity and local history. Close LAN Direct listeners and connections while paused. |
| `sync.automatic` | `true` | Send new observed copies. Local history, manual sends, receives, and Actions remain independent. |
| `sync.on_restore` | `false` | After a successful explicit history restore, dispatch the restored content once. |
| `sync.directories.automatic` | `false` | Prepare and send directory copies automatically; explicit send remains available. |
| `sync.files` | `true` | Permit file sends and receives, subject to each backend's policy. |
| `sync.relay.enabled` | `false` | Enable hybrid Direct-to-S3 relay fallback when devices are offline. |
| `sync.relay.url` | Empty | Empty uses the official hosted relay via Cloud session credentials; non-empty targets a self-hosted server and clears an omitted previous `access_key` on URL changes. |
| `sync.relay.access_key` | Empty | Write-only manual scoped Cloud API key (`uc_ak_...`) or self-hosted `X-Unic-Relay-Key`; hidden in official UI when `url` is empty, cleared on URL change when omitted, and never returned in status or backups. |
| `sync.relay.max_bytes` | `"25MiB"` | Per-transfer Relay ciphertext limit, up to 100 MiB. |
| `sync.cross_network_file_max_bytes` | `"100MiB"` | Bound combined file bytes in cross-network sync. Zero disables file batches. |
| `sync.lan_direct.enabled` | `true` | Allow authorized devices to sync clipboard content and send selected large files over the local network. |
| `sync.transport_policy.{enabled,p2p,cloud,lan_direct}` | `false` / `true` / `true` / `true` | Optional developer outbound transport override exposed under Settings → Developer Options; combines any non-empty subset of P2P, Cloud Relay, and LAN Direct without blocking inbound receives, persists across restarts, and applies immediately without a service restart. |
| `storage.inbox` | Empty | Empty selects the operating system Downloads directory. Changes take effect after restart. |
| `storage.max_bytes` | `"4GiB"` | Share a live budget across managed storage, from 1 GiB to 8 GiB. |
| `history.auto_cleanup` | `true` | Enable unified history and managed-file cleanup. |
| `history.retention_days` | `180` | Age from record creation; 0 disables the age limit. Applies to existing records. |
| `history.max_items` | `0` | Limit eligible records; 0 means unlimited. Excluded records do not count. |
| `history.excluded_tags` | `["favorite"]` | Skip any record with an exact matching tag, including its managed files. An explicit list replaces the default. |
| `desktop.download_proxy` | `"auto"` | Settings → General → Network. [Network proxy](../contracts/local-service-config-contract.md#network-proxy) for the marketplace, plugin installation, built-in updater and diagnostic reports. Clear and save to restore automatic routing. |
| `plugins.mirror_url` | `https://plugins.uniclipboard.app` | HTTPS mirror for the marketplace catalog and plugin downloads, with automatic GitHub fallback. An explicit empty value selects direct GitHub. Applies without restart. |

When automatic cleanup is off, Desktop retains the saved age, item-count and excluded-tag rules but disables their controls. The application storage limit remains editable. Reenabling cleanup makes the retained rules editable again.

The existing size parser uses powers of 1024: 100 MB is 104857600 bytes.
A file-size limit governs transfer, not local reference import or local history.
Protocol hard limits still govern content import.
No setting changes sync frequency. No setting creates metadata-only transfers or on-demand downloads.
The existing backend automatic-size filter remains a separate backend policy.

## Configuration writes

Each Desktop window owns one [settings session](../../app/desktop/internal/desktopapp/settings/session.go). Appearance, sort, panel, shortcut, backup, tag color and host plugin configuration changes share a serialized writer. Each instance form submits its own schema revision through `SavePluginSettings`. The session applies the pending edit to a display snapshot. It rejects reentry and checks the reviewed revision or plugin draft before submission. A queue rejection clears only that edit. Quick Panel shows the latest stack mode while a write is pending. It saves a remaining change only after the previous write succeeds. Rejection or reconnection clears that intent.

The owner accepts the returned revision before it admits another edit. A conflict or uncertain response triggers a read without repeating the PUT. An unsuccessful read blocks further edits until authoritative metadata arrives. A saved configuration with an application error retains its revision and restart notice. It does not start a dependent history write. A late result cannot replace newer state.

The [device session](../../app/desktop/internal/desktopapp/devices/session.go) owns discovery, invitations, channel and binding edits. Each action uses a captured request and a completion tied to its service generation. The UI owns input fields, modal selection, QR bitmaps and the visible busy delay. See [identity and trust](identity-and-trust.md) for approval requirements.

`GET /v1/config` returns the saved typed configuration, its raw-file hash revision, errors, and restart requirements.
`PUT /v1/config` accepts `{revision,toml}` and rejects stale or observed external edits with HTTP 409.
The daemon validates the whole document and replaces the file from a private temporary file in the same directory.
A failed parse preserves the last valid typed configuration.
The revision tracks the latest observed disk document, including an invalid document, so a CLI apply can repair the file.

The saved file and runtime Engine state do not share a transaction.
`apply_error` reports a saved configuration that the host could not apply.
`restart_required` reports fields that need a restart, including `storage.inbox` for the service.
`resolved_inbox` gives the active receive directory for local settings display.
`deprecation_warnings` identifies old keys read for compatibility.
`desktop.mode` applies to the next GUI close. `desktop.start_in_background` applies
to normal-mode login startup. Neither field requires a restart flag or suppresses manual activation.
Desktop owns login registration and window presentation. The service validates and
stores these preferences. It also reads the network proxy for marketplace requests
and Desktop update checks and downloads. Desktop reads the saved profile directly
for each [diagnostic report request](observability.md#desktop-support-reports),
including when the service fails to start.
See [headless architecture](headless.md#desktop-startup-settings) for desktop ownership, actual login status and platform limits.
An external editor does not share the daemon write mutex; a later external save remains authoritative through the file watcher.

Desktop tag color overrides use the same configuration API and CAS behavior. `desktop.tag_colors` holds at most 4096 SHA-256 tag-ID keys and palette or `#rrggbb` values. The desktop resolves them into its shared tag registry on refresh and reopen. The service stores and validates presentation values without depending on the UI Kit. See [tag controls and colors](overview.md#tag-controls-and-colors).

## CLI service usage

Service commands acquire a generation-bound usage lease on their first request.
They reuse a running service or launch the sibling `unicd --cli-temporary` under the shared profile transition lock.
The final usage release retires a CLI-temporary service. CLI commands do not stop a borrowed standalone or desktop-owned service.
`unic config path` and `unic dev logs export` run without a service.
`unic history use` requires an available desktop clipboard adapter; starting a temporary service does not supply that adapter.
See [headless architecture](headless.md) for acquisition, ownership and adapter requirements.

## Desktop clipboard images

The desktop adapter and standalone Quick Panel declare the same local write
capabilities. Each host prefers native writes and accepts a ticket for a derived PNG when a single image
has no native write path. The host verifies the full-resolution PNG after
writing it. Preview scaling never applies. See the [clipboard pipeline](pipeline.md)
and [image contract](../contracts/original-image-contract.md).

For example, when applying a single TIFF, the service stages the leased TIFF,
decodes the first frame at its original dimensions within the
[image limits](../contracts/original-image-contract.md), and verifies the
clipboard against the generated PNG. History, export and later sync continue
to use the TIFF.

## macOS clipboard images

The native adapter in `unicd` reads the pasteboard's advertised PNG, TIFF or JPEG representation. TIFF and JPEG stay in their original encoding. The capture path stages their bytes in a private temporary file for the in-process Engine import. History restore and automatic application write the original representation under an Engine application ticket. The adapter verifies the native generation and the bytes it reads back before it advances the observation baseline. The Quick Panel reuses this path for history application. See the [local service contract](../contracts/local-service-contract.md#adapter-session).

## Restore

`unic history use` accepts a history ID or `@N`.
The command waits up to 60 seconds for its own send operation, when one exists.
JSON output contains separate `restore` and `send` objects. Text output includes the local result, network disposition, operation ID and send outcome.
An incomplete send reports exit code 4 after printing the result. A local clipboard write remains applied.
`unic history action` also waits for its own send operation; `--apply` adds the desktop clipboard adapter requirement.
The CLI can supply `--request-id` for retry deduplication and `--json` for machine-readable output.
The host keeps up to 1024 restore results for 30 minutes per daemon instance.
A full result cache rejects new requests instead of forgetting a result early.
A restart ends that deduplication window. The application does not promise durable exactly-once delivery.

Engine authorizes resend with the last successful history apply token.
`SyncRestoredHistory` dispatches existing content without a new commit or captured processor call, excluding the origin peer when restoring a `remote_device` history item so received content is not bounced back to its sender.
The stored processor prohibition still blocks resend.
Applying an Action result uses the local-only apply path and does not trigger a second send.
Global sync, global file permission, backend policy, limits, and trust still apply.
A network failure cannot undo the local clipboard write.

## Send from Desktop history

Send To and Retry send the existing history item to explicitly selected paired devices.
Desktop expands All Devices to its paired device list, including offline devices.
The service uses Engine `SendHistory` for submissions with both a history ID and a device selection.
The transfer updates delivery status on the original item and does not create a new history item or rerun its processors.
Directory references are prepared for the transfer. Stored snapshots are sent from their retained content.
When a user copies a file that exceeds the cross-network file limit, the file stays in history. The user can choose Send To from the history entry's context menu and select a paired device. Engine requires a separate LAN Direct approval for that device. A cross-network pairing alone cannot send this file.

Retry shows activity in the button the user presses. It preserves the position of the button and the other delivery rows.
When the service reports the retry operation, the existing delivery card shows progress on the matching target row and preserves delivered receipts of other targets.
The history detail action dock stays in place during Retry and after completion.
Send To can open the device picker during Retry. The picker disables device selections until the retry completes.
History delivery details show LAN Direct when Engine uses that route, and Audit records the selected route for each target.
History detail shows per-item delivery status and offers Retry. Audit Log records retries. Desktop has no sidebar transfer center or popup.
Desktop waits for service admission before requesting cancellation.

## File ownership

The desktop host supplies `DataDir/inbox/file-cache` through `Options.CacheDir` to reopen legacy managed files.
Engine also supports app-private receives for hosts with no receive callback.
Temporary import and receive staging remains separate from retained cache ownership.
Other hosts can supply a different app-private directory without exposing a user-selected destination to Engine.
Its SQLite ledger records payload identity, size, completion time, and availability.
Engine journals ownership before creating each payload directory.
Default-cache history, Received, and content leases share the retained payload.
Unified cleanup removes eligible history records and releases their managed payloads.
Capacity reclamation uses the same deletion path and tag exclusions.
If automatic cleanup is off or eligible records cannot free enough bytes, default-cache admission fails.
`parts[].available=false` reports unavailable default-cache content.
Reading or restoring unavailable content returns `resource_expired`.

The default Downloads destination and a configured receive directory both produce user-managed files.
The host supplies `Options.StoreReceivedFile` and `Options.StoreReceivedDirectory` for either destination.
The host opens the system Downloads directory on the first receive that uses the default.
Engine calls that callback with `ReceivedFile{Name, MIME, Size, Reader}` after processing the received content.
The callback consumes the stream and returns a readable `PersistentFileSource`.
The desktop host creates the file exclusively and owns its destination, permissions, and reference format.
For `send_intent=share`, text creates no file and files use the normal path.
A single image from Photos or a file manager uses the same destination and exclusive writer for an
independent copy of the encoded image. The receiver generates a unique
`Photo-<id>.<format>` name because image parts carry no filename. The history
entry remains an image and pastes normally even after the file is moved.
Automatic clipboard sync and ordinary history sends skip this write.
Ordinary received files keep their original basename when the local filesystem supports it.
If that name already exists in the receive directory, the host saves the incoming file in a new subdirectory under the same name.
The clipboard passes those paths to the file manager, which handles name conflicts in the paste destination.
Engine validates the source and stores its persistent reference without interpreting the reference.
A callback failure publishes no received item or history and does not fall back to the default cache.
The callback runs without Engine state, history, or content locks and must honor its context.
User-managed receives do not consume the retained managed payload budget.
Transfer limits, transient transfer resources, and disk-write errors still apply.
Custom finalization never silently overwrites an existing file.
The desktop host uses an opaque `desktop-received:` reference for custom received files.
`ResolveFileRef` resolves that reference after restart.
`FileReference` returns a checked host reference under a content lease.
`LocalFilePath` returns paths only for Engine-owned files and reports `unsupported` for host sources.
Only the desktop host decodes references for system clipboard writes and Quick Open
file actions. Quick Open obtains the checked file reference under a content lease
before resolving and validating the local path. The History list and grid reuse
the host reveal action when the user chooses Show in Finder or Show in folder
for a file or folder entry. The service resolves the first backed path on demand
and Desktop opens its existing location in the current graphical session. On
Linux the reveal command opens a directory in the file manager. On Windows,
Desktop checks the Directory and Folder default verbs on each reveal. With a
custom verb, Windows Shell opens the parent directory through the configured
handler. With the standard Explorer association, Desktop retains file selection
and quotes the full path. Neither route executes the received file.
Ordinary history responses, cache inventory, logs, and events contain no host references.
A partial custom destination from failed finalization remains for the user to inspect.

## Cleanup invariants

- Delete retained file content only when the default-cache ledger proves ownership and the open root confines the deletion.
- Use `os.Root` for cache publication and deletion. Refuse cleanup when the default-root identity changes.
- Reject a symlink as a managed root. Never follow a payload symlink into an external directory.
- Never scan a custom receive directory for old files, orphan files, or filename prefixes.
- Never unlink a custom received file on history deletion, history expiry, lease release, restart, or shutdown.
- Never enroll an earlier custom received file in cleanup after changing the active location.
- Keep payloads held by reads, sends, applies, or the clipboard.
- When a host defers startup cleanup, keep all cache payloads held. Admit new
  file reservations against available capacity without reclaiming held bytes.
- Service restart invalidates prior clipboard leases; persisted history and current content holders retain their own managed files.
- Admit headless file receives without waiting for a desktop baseline.
- Run bounded age/count cleanup after startup, policy changes, commits, and every 30 seconds while running. Each pass deletes at most 256 eligible records.
- Remove independent file-retention settings and payload-only eviction. One switch governs age/count cleanup and capacity-driven history deletion.
- Keep excluded records and their managed files. Manual deletion and explicit per-item expiry remain available independently.
- Delete logical records first. Reclaim physical payloads only after the final history reference and content/clipboard holder are gone.
- Keep failed-deletion bytes charged until physical deletion and ledger removal succeed.
- Do not run cache cleanup in offline migration mode.

The daemon no longer scans `clip-*` paths in the configured receive directory.
Temporary receive staging stays under the daemon's application storage.
After acquiring the profile lock, Engine removes plain `unic-content-*` and `unic-recv` directories from its InboxDir through `os.Root`.
This startup scan does not follow symbolic links, inspect the custom receive destination, or reclaim retained cache payloads.
Cleanup does not enumerate unknown default-cache directories merely because their names resemble generated IDs.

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

- `internal/localconfig/manager.go`: serialized saves, raw-file revision, watcher, and restart status.
- `app/service/cmd/unic/cli.go`: configuration commands and cache inventory.
- `app/desktop/internal/lifecycle/service.go`: tray acquisition policy (borrow a standalone service, start an owned service when absent, refuse another desktop owner or CLI-temporary service); process primitives are in `internal/servicelaunch`.
- `app/desktop/internal/desktopprocess`: profile-scoped kernel role locks, private activation IPC, OS peer executable verification, and handle-verified retirement of orphaned previous-build view roles (`gui`, `quick-panel`) after executable replacement.
- `app/service/cmd/unic/history.go`: explicit history restore, Action execution and retry key.
- `app/service/cmd/unic/requirements.go`, `session.go`, `sendwait.go`: command requirements, generation-bound service usage and own-operation completion.
- `engine/clipboard.go`, `engine/internal/clipboard/restore_service.go`: token-authorized resend without a new commit.
- `engine/internal/content/file_cache.go`: private-cache ownership, quota reservation, pins, orphan reclamation, and host callback validation.
- `engine/internal/history/cleanup_service.go`, `engine/internal/history/retention.go`: unified age/count cleanup, tag exclusions, and capacity-driven record deletion.
- `app/service/internal/host/received_files.go`: service destination validation, custom file writing, and reference encoding/resolution.
- `engine/content.go`: separate access to Engine-owned file paths and opaque host references.
- `engine/internal/content/cache.go`: the shared directory-sync helper used by cache finalization and history imports.
- `internal/store/file_cache.go`: durable ownership and availability transitions.
- [Pipeline](pipeline.md), [Engine contract](../contracts/engine-contract.md), and [history contract](../contracts/history-contract.md).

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

## Cleanup settings interface

The desktop Settings tab reads `GET /v1/config` and `GET /v1/history/tags`.
The tag endpoint returns the persisted tag-name list, including unassociated imported tags.
It contains no content or file references.
Settings save through the existing revision-checked `PUT /v1/config` path.
The page provides the unified switch, retention time, count limit, excluded-tag checkboxes, and application storage limit.
Configured values outside the preset lists remain selectable. The storage limit remains editable when cleanup is off.
Explicit clipboard writes release a replaced file lease after importing the new snapshot; otherwise rebasing would hide that release from polling.
Native visual acceptance remains separate from CLI acceptance.

## Client diagnostics

The host creates diagnostics before Engine construction and injects its logger and fixed-field callback.
Local logs are asynchronous and bounded under the profile directory. Remote logs, metrics and PostHog events default enabled. The `telemetry.enabled` master switch and independent `telemetry.logs.enabled`, `telemetry.metrics.enabled`, and `telemetry.analytics.enabled` switches can disable them through config.toml. Switch changes hot reload; endpoint changes require restart. A build without release deployment metadata reports degraded uploads and keeps the service usable.
`unic dev logs level` queries the independent local/remote thresholds. A temporary override uses `--for` and `--target`.
`unic dev diagnostics telemetry` reports signal state, losses, and pending endpoint restart without disclosing the endpoint or credentials.
See the [observability architecture](observability.md) and [contract](../contracts/observability-contract.md) for the execution points, strict socket DTOs, privacy, and cancellation barrier.

## Workspace verification identity

The [documentation review](README.md#verification) covers the tracked source.
It does not establish native interaction acceptance.
The startup acceptance manifest binds the current source and executable hashes.

## Search reads

Quick Panel hides the result count while a search is pending. With no rows,
it centers a single spinner and search status in the results area. With
previous results still visible, a thin progress bar in the search field
indicates the update. The search icon stays in place in both layouts.

The main window and Quick Panel search persisted history through the service. Each opening owns a [browse.Editor](../../app/desktop/internal/desktopui/internal/browse/editor.go). It tracks the editable text, rune selection, active filter word, ranked suggestions and accepted filter IDs. The windows share the editor implementation and keep independent input and request state. While matching suggestions are open, the active word stays out of the text terms. An unquoted `#favorite` activates the Favorites filter immediately.

The editor projects accepted filters, free text, sidebar scope and sort order into `desktopmodel.HistoryCriteria`. Both windows use the tokenizer and query builder in `desktopmodel/history/query.go` for results, pagination and empty-result suggestions. Main-window filter previews use the same builder. The sidebar constructs separate scope queries. The filter menu and empty-result actions use the same edits for previews and accepted changes. Complete candidate pages survive search edits. History and device changes invalidate them.

Each window constructs its own `history.Session`. The session accepts one active traversal. A new query cancels that traversal and keeps the latest edit until the old worker releases its slot. Returning a result checks the generation, window lifetime and requested query. The owner processes each completion on its serial queue. The view supplies stable visible IDs and the current selection. The session resolves activation, selection after removal and whether to follow a new head row. Explicit activation takes priority. A main-window refinement retains an existing match in the same scope. Quick Panel resets its active row for a new query. A delayed hover preview does not change that row.

A service event marks only the affected readers. History changes schedule a revision probe. A new revision renews the tag list, counts and candidate catalogues. A peer change updates device facts. A configuration event also covers plugin and backend changes. A sort change yields a new query key. Color changes reuse the current page. The operation reader retains its own schedule. A broken event stream invalidates pending work before the owner applies queued results. The next reconciliation starts with fresh cursors.

On first open, the main window publishes the rows after the auxiliary reads. A failed first read, including a failed device candidate lookup, keeps the unfiltered History page in an error state with a Retry button. Until a successful read, the window uses the host language setting and hides the count and sample-copy prompt. A manual retry uses the same read slot as automatic recovery. The error stays visible while that read is pending. Quick Panel publishes the rows first and keeps them if the auxiliary read fails. Its metadata reader admits only settings, paired device status and tags. It skips pairing candidates, plugin lists, actions and sync backends. The binding retains raw record references for existing detail and action handlers. The panel uses a separate binding for these controls and opens no main window.

The `search-contract` process runs both sessions without a renderer. It holds a result while closing and reopening a panel and checks the main selection after recovery. The software list replays pages without a service client. See the [execution record](../exec/desktop-history-search.md).

In the main window, the toolbar owns focus, grouped badges, the filter menu and the narrow layout. The sidebar updates scope counts and their accessible labels in place. A count update between pointer press and release preserves the click.
Escape clears the active query and filter tokens. When the field is empty, Escape closes an open filter menu or leaves the field. Focus returns to the narrow toolbar's search button or to the history region in the wide layout.
The [detail scheduler](../../app/desktop/internal/desktopapp/history/details.go) owns one bounded cache per window. It gives the selection first access to four read slots. Cancelled jobs hold their slots until the owner receives their completions. A process-wide queue admits one main image or single-file read before opening its stream. Thumbnail sizing and encoded preview bytes have separate 32 MiB bounds. Search counts and content reads have independent cancellation and never share the desktop mutation queue.

The [reader](../../app/desktop/internal/desktopapp/history/content.go) selects representations, validates annotation payloads and closes streams. Only confirmed missing, expired or changed content marks an item lost. A busy service pauses prefetch after bounded backoff. The renderer prepares rich text and bitmaps on the worker and installs them on the serial owner after the ID, revision, query and viewport checks. The [native adapter](../../app/desktop/internal/previewhost/original.go) supplies optional mapped storage and platform decoding. A successful bitmap owns its mapping until the renderer drops it. Software paint retains CPU pixels.

History owns favorites, tag edits, accepted deletions, restore, action results and original-byte export. The binding keeps selection gestures, prompts and visual progress. The main window supplies file pickers and external open actions. Quick Panel uses its own open action. These writes retain the existing request identity and use the same local service as the read session.
Quick Panel keeps its compact field, horizontally scrollable filters, separate suggestion flyout and 300 ms typing delay. It supports multiple types and sources. It can display its first results before device and settings metadata arrives. It skips sidebar counts. Both windows require every selected tag and every text term in one item.
Search edits that cancel a request keep the latest query pending until a search slot is available, even when trimming whitespace leaves the query key unchanged.
The Quick Panel highlights the current filter suggestion across the full row with a BoardUI accent fill and on-accent text in both color schemes. The highlight follows arrow-key navigation.
Unsupported OS paste and semantic classifications remain separate from retrieval. See the [search contract](../contracts/history-search-contract.md) for current checks. The [original acceptance record](../exec/desktop-search-implementation.md) covers the earlier implementation.

## Drop

Settings > Drop (闪传 in Chinese) edits [desktop.drop](../contracts/local-service-config-contract.md#desktop-drop).
The settings preview uses synthetic portraits and the radar's device badges
and completion mark. It shows the configured shake when enabled, then a
file dragged onto one phone. With shake disabled it starts on the open radar.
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

## Quick-panel system interaction

When the OS provides no application name, the platform adapter leaves `Target.Name` empty. The panel translates the entire fallback action and preserves real application names. The empty floating stack keeps the Esc key label and translates its exit action.

`desktop.quick_panel_copy_only` defaults to false. When enabled, Quick Panel copies numbered selections, Enter actions, double-clicks and merged results without preparing or sending a paste shortcut. The saved double-click preference resumes when the switch is off. Floating Stack is independent.
A panel opened before a save can still show its original hints. Before checking
the paste target, the controller reads the active service configuration off
the UI thread with a one-second timeout. Copy only, a failed read or a rejected
reload selects copy without paste. Cancellation still stops the action. A panel
already in Copy only mode stays that way until reopened. After a successful
clipboard write, the controller rechecks the preference before the focus
handoff so a save during portal consent can suppress the pending paste.
A change after this final check cannot recall an input already in flight.
When either check selects Copy only, a double-click copies and closes even
if the saved action is paste and reopen. An explicit keep-open shortcut
still keeps the panel open. With no paste target, a merged Enter action
checks the preference before creating history. If paste is still enabled,
the selection stays intact and no merge is submitted.

The activator (either the tray or the public `unic-desktop --quick-panel` entry) captures the external foreground target before starting or activating the independent quick-panel process, rejecting any PID belonging to the profile's own Desktop roles. It sends the ephemeral target through private Desktop IPC. The quick-panel process owns the target session in `app/desktop/internal/quickpanel`, its history window and its nonfocusable preview. `--quick-panel`, tray menu, main-window button and global shortcuts share one activation path with explicit `open` (reuse the visible window without recapturing its target and focus it only in regular mode), `toggle` (global shortcut hides visible window), `toggle-keep-focus` (Windows only, toggles without taking focus from the target) and `favorites` (switch filter without recapturing target) semantics.

`unic-desktop --quick-panel` borrows an existing non-temporary same-profile `unicd` after read-only setup/migration admission (`setupflow.CheckAdmission`) and online-tray pause checks; it rejects missing, mismatched, retiring or `cli-temporary` services without launching `unicd`, `tray` or `gui` or creating marker files. From a standalone panel, requesting the main window or Quick Panel settings launches `tray` + `gui` through the standard Desktop startup flow when no tray is online. When a tray borrowing a standalone `unicd` exits on its own (`SIGTERM`), it releases shortcuts. The service retains the enabled adapter and any independent Quick Panel remains running; explicit Quit, lightweight GUI close, service restart and migration pause retain their existing view-retirement rules.

In normal Desktop mode, a new local clipboard copy triggers asynchronous prewarming through the existing service event stream. A prewarmed panel keeps its IPC endpoint, event loop and settings watcher. A new copy, activation, or completed dismissal renews the 60-second idle window. The panel exits after the window expires once the view and clipboard obligations are released. Each activation creates a new history view and begins its first-page read before native window creation. The view publishes the first page before fetching supplementary settings, tags and device metadata. Preview and suggestion flyouts are created on demand. The suggestion flyout shares the history view's candidate cache and uses geometry measured by the history window. After a completed dismissal, the role cancels the view context and destroys the history window and its flyouts without clearing the system clipboard, leaving applied clipboard contents owned by the daemon or the OS. A local Linux explicit copy can retain its selection source in the windowless panel until ownership ends. The panel clears the previous view's binding and projected rows after teardown. Paste temporarily hides the windows while the controller completes native focus checks and any guarded reopen. The next opening reads fresh history.

The panel submits bounded interaction measurements to the current profile's
`unicd`. See [Quick Panel interaction telemetry](observability.md#quick-panel-interaction-telemetry).

Settings > Shortcuts groups actions by where they run. All actions accept
one or two recorded key combinations. For global actions, the editor also
offers a single-key hold with a duration in seconds. New holds and suggestions
start at 0.5 seconds for Quick Panel, including favorites and Windows keep-focus
mode. Other global actions start at 2 seconds. Editing a saved hold preserves
its duration. Suggestions only update the draft. Clicking the key selector
again closes its list and keeps the editor and draft open. Both modes share
validation and the normal settings save path. Window navigation, history actions and quick-panel actions read
the current profile preferences.

Quick Panel resolves its shortcuts from `internal/desktopkeys` at each opening.
Settings groups actions, navigation, preview, multi-select and numbered results
under Shortcuts. The list, grid, menus and footers show the first active binding.
The empty panel shows all opening shortcuts, including localized holds.
An empty binding list hides the hint and disables that keyboard action.
Saved global or panel shortcuts take precedence over newly exposed defaults.
The editor checks new assignments against the effective bindings.
Search editing keeps priority for selected text and ordinary typing.
Menu navigation uses the same bindings as the list. Windows keep-focus mode
only handles keys delivered by the existing listener.

The Helper registers ordinary system-wide keys independently. Wayland
submits a single set to the portal. Settings reports failed bindings per action and per key
chip in Settings > Shortcuts (with a retry footer bar and a red-dot indicator on
the Shortcuts sidebar entry and Activity Rail settings icon). Settings >
Quick Panel edits the same bindings for opening the panel, opening favorites
and keeping focus on Windows. It shows conflicts and a retry action only for
these shortcuts. Presets, custom sequences and holds can be combined, with
double-tap configured independently.

Helper also accepts single-key holds on global actions through
`desktop.shortcuts`. It resolves each configured key in the native platform
adapter and dispatches to the same action handlers as ordinary shortcuts.
Holds bypass system accelerator registration and portal requests. An unchanged
hold survives a settings refresh. Removing the binding, pausing or stopping
Helper stops its reader. With no holds configured, no hold reader runs.

For Quick Panel, keep-focus and favorites holds, Helper shows one 28-DIP
progress ring beside the pointer. It samples the pointer once when the ring
opens. The existing key samples drive the ring from the same start time and
duration as the action. Overlapping holds show the earliest deadline.
The native overlay takes no focus or pointer input. It closes on release,
interruption, removal or activation when no other panel hold is pending.
The `quickpanel` package selects the position and paints each frame.
The `passivewindow` package owns native window creation, bitmap presentation
and teardown. On X11 it borrows the reader's connection. Floating Stack uses
`quickpanel.PlaceBesideCursor` for edge flips and clamping while retaining
its own display selection and offsets. The ring reuses one bitmap during a
hold and starts no window role or animation timer. A missing display capability leaves the shortcut active.
Between holds, the [Helper UI idle memory rule](#helper-ui-idle-memory) applies.
See the [quick-panel contract](../contracts/desktop-quick-panel-contract.md).

On Wayland the Helper registers the desktop entry ID (`app.uniclipboard.Unic`
by default) on the same private D-Bus connection that requests global
shortcuts. Sandboxed installations use their portal identity. The Helper
groups changes into one binding set with stable action IDs and localized
descriptions. Replacing the session clears effective bindings until the new
response arrives. The Helper ignores replies from retired sessions. `internal/xdgportal` supplies
the request and response handling shared with the separate RemoteDesktop
paste session. Cue keeps pointer and command triggers. Stack uses its
clickable control bar. Neither creates temporary portal registrations. Compositor-managed bindings for Niri, Hyprland and Sway use a separate generated include. The compositor runs the Desktop commands after the user adds the include to its configuration.
Normal mode keeps shortcuts available after the GUI closes. Lightweight mode
releases all Desktop registrations when only unicd remains.

Offline v1 migration imports configured shortcuts and the double-tap setting
from the selected source profile. Existing v2 overrides take priority. An
imported v1 binding takes priority over an overlapping newly added default.
Migration reports unsupported bindings. See the [quick-panel contract](../contracts/desktop-quick-panel-contract.md).

In single-select mode, a primary click selects a history row or image tile. The shared row handler reads the current double-click preference on release. By default it copies and closes after a successful write. The other choices reuse the Enter or Command/Ctrl+Enter paste path. Shift-click still pastes plain text. Multi-select takes precedence over these actions.

Enter applies history through the service-coordinated clipboard path, returns keyboard focus to the captured target, and sends one paste chord after both panel windows are hidden. Command+1–9 on macOS and Ctrl+1–9 on Windows select the visible row and use the same paste path. Shift+Enter applies the plain-text representation from a new history item prepared by the service. Command/Ctrl+Enter waits 150 ms after input dispatch and reopens the panel only if the target still owns focus. Copy does not inject keyboard input. The panel opts in to the native adapter in `unicd` on demand. It calls `/v1/desktop/clipboard/apply` and `/v1/desktop/clipboard/match`. Linux sessions that cannot enable a daemon adapter can use the local clipboard under the bounded explicit `/v1/desktop/panel-apply/*` protocol. Local writes that hold managed files use event-driven ownership monitoring and release their leases when the clipboard changes or the local process exits.

The Quick Panel footer shortens the paste target label with an ellipsis when space is limited so the control row stays inside the panel.

The Quick Panel satellite uses the History renderers for stored Smart Preview
cards. Copying a preview value keeps keyboard focus in the panel.
Image previews show available QR details below the image. A wrapping tag bar
shows the selected entry's tags, and the satellite sizes itself to fit the
preview and tags within its height cap. On Windows, the panel checks the
satellite and search suggestion windows before showing them and after the
panel moves or resizes. If a DPI change scaled a window twice, the panel
reapplies its current size in device-independent pixels. Native placement
still constrains the window to the display's work area.

Each Quick Panel opening creates a history view and its own history session. It never constructs the main window or its workspaces. A keyboard selection and a delayed hover preview may identify different records. The [ordered selection](../../app/desktop/internal/desktopapp/panel/queue.go) uses content types, availability and MIME facts. The [merge reader](../../app/desktop/internal/desktopapp/panel/merge.go) resolves missing parts and reconciles an uncertain commit by request ID. The native controller owns target capture, focus, clipboard validation and paste. After a hidden paste fails, [the host](../../app/desktop/internal/desktopui/panel/process.go) retains only ordered IDs, content facts, input byte counts, the separator and request and commit identities for a deliberate retry. It discards the old target and all preview data. The new opening reads the committed text once to reconstruct selected rows outside the active filter. Byte counts preserve empty separators and separators that also occur in an input.

Selection state survives search/filter edits (`Escape` clears suggestions and filters before selection), `Space` adapts between list-browsing toggle and search-input space outside IME/text selection (`Shift+Space` toggles outside menus/suggestions/IME; `Cmd/Ctrl+1–9` toggles visible items in multi-select), and the top-aligned satellite window auto-expands up to the height cap with a pinned merge footer and drag-to-reorder queue. The merge footer reserves four lines at the current text zoom. Switching separators updates the preview and selected button without resizing the satellite or shifting the queue and controls. The satellite size cache excludes the merged text. Single-entry preview text that exceeds the measurement line or rune limit uses the satellite height cap, avoiding a partial text measurement. Live merge resolves `text/plain` parts (fetching metadata via `/v1/history/{id}` for filtered-out entries), enforces the 16 MiB total cap including separators, commits one local-only item via `POST /v1/submissions` with `local_only=true` and `suppress_cue=true` (reusing `request_id` on retry), and applies that `HistoryID` with `plain=false` and `local_only=true` so no second history, restore-sync, or Cue is triggered; selection is cleared only after confirmed copy/paste and stale completions are cancelled across blur or edits.

Floating Stack session coordination (`app/desktop/internal/desktopapp/stack`) runs inside the resident Desktop Helper alongside `desktopapp/cue.Coordinator` on the shared `/v1/events` stream. It handles global empty-stack Toggle (`desktopkeys.ToggleStack`), Quick Panel multi-select handoff (`stack-start` IPC), FIFO persisted-history auto-enqueue with self-write suppression, tail deduplication and 50-item cap, local-only sequential paste dispatch, dynamic session shortcut registration/release, and mutual exclusion with Action Cue (suppressing Cue during both Quick Panel visibility and active Floating Stack sessions via `desktopapp/cue.Coordinator.SetSuppressed`). The global Floating Stack toggle defaults to `⌘⌃C` (`super+ctrl+c`) on macOS and `Ctrl+Alt+C` on Windows and Linux; saved shortcut overrides remain in effect. When active, the Helper launches and syncs the ephemeral `desktopprocess.Stack` (`unic-desktop --stack` / `--role stack`) non-activating transparent overlay (`app/desktop/internal/stackui`), rendering either click-through cursor-following stacked cards with a perched `20×14` direct-painted pixel cat micro-interaction (respecting reduced motion) or the clickable 3-tier bottom control bar fallback when shortcuts, cursor position, or explicit placement are unavailable, exiting on session end to release GPU memory.

Stack requests a local-only write from `unicd`. If Linux reports
`clipboard_unsupported` while enabling background access, the active Stack
window performs the local-only copy. It asks the Helper to confirm that the
selected history ID belongs to a paste in progress. The clipboard commands
exchange the ID and a one-use marker over private role IPC. Queue snapshots
travel separately. Failed writes never switch to another clipboard owner.
The Helper checks clipboard ownership before paste. On Wayland the compositor
manages focus. Stack cannot identify the foreground application there.

The Helper suppresses Action Cue immediately on Stack activation. For cursor mode it waits for the initial shortcut registration result before launching or syncing the overlay. A failed registration selects the control bar. An explicit control bar preference does not wait for registration.

The Helper remembers history IDs already queued in the current session. Later `EventHistory` notifications for those IDs can update metadata without adding another card. New copies receive new history IDs and still enter the queue in FIFO order.

On Windows, the Stack converts physical pointer and target-window coordinates to mygo display DIPs before placing the overlay. Its window remains programmatically movable because the Windows backend also applies the move restriction to `SetBounds`. The resident Helper installs the temporary `Ctrl+V` low-level hook with its process module and a message-pumping thread while the stack contains items. The hook passes injected paste input through and is removed when interception ends.

Generation cancellation prevents stale clipboard completions from sending input. Focus checks, held-key waits and input dispatch are bounded; failed or uncertain write completions never inject paste input or automatically replay the write. External blur does not restore focus. Explicit Escape dismissal restores the original target only while unic still owns the foreground. Target names, IDs and clipboard fingerprints remain transient host state and never enter logs or analytics.

macOS uses a nonactivating mygo panel, Accessibility-gated CoreGraphics input, and NSRunningApplication identity. The original application remains frontmost while the panel receives keystrokes. Hiding the panel relinquishes keyboard focus. Windows uses process/window identity and SendInput. It requests target activation while the panel still owns the foreground, then hides the panel and verifies the target again before sending input. The opt-in `toggle-keep-focus` panel is nonfocusable: the Helper watches registered keep-focus shortcuts and buffers panel input for the original foreground window during activation. Both keyboard listeners use dedicated Windows message loops that pump low-level callbacks through GetMessageW even after idle. The panel installs its listener before claiming that input once over private Desktop IPC. A keep-focus opening resets the previous text query before replay, except when recovering a failed merge. Live typing and navigation follow in order. The Windows keyboard hook distinguishes panel commands from Floating Stack paste. Remapped Enter, Escape, Backspace and arrow keys follow the panel’s normal foreground and modifier checks. Lower-integrity events and the panel’s own injected input pass through. Paste verifies that the target is still in the foreground. The Quick Panel never renders inline error alert banners; failed operations leave the panel available (or preserve the multi-select merge queue on reopen after a post-hide paste failure) without displaying an inline error section. Windows restores only a minimized target and preserves the size and placement of a visible target when returning focus. Linux X11 uses checked XGB/XTest requests and EWMH activation. Linux Wayland uses the Helper’s GlobalShortcuts portal session and supports Copy (including windowless selection serving after dismissal), and supports automatic paste via compositor-managed focus return plus pure-Go input injection: `zwp_virtual_keyboard_v1` (with standard `libxkbcommon` XKB keymap) on compositors that advertise `zwp_virtual_keyboard_manager_v1` (Niri, Hyprland, Sway, River, Labwc), or `org.freedesktop.portal.RemoteDesktop` (with `persist_mode=2` and a profile-scoped 0600 `restore_token`) on GNOME/KDE and other portal desktops.

On Windows, Quick Panel samples the foreground input before opening its window. In caret mode, the host rejects hidden caret locations and selections retained by a read-only document after blur. Without an active text input it uses the pointer. See [Quick Panel placement](../contracts/desktop-quick-panel-contract.md#shortcut-preference).

On Wayland, the panel defers automatic dismissal on focus loss only while the portal handles `RemoteDesktop.Start` and for up to 500 ms while keyboard focus returns after approval. Session creation, device selection, and reuse of an open session do not suppress dismissal. The panel never requests focus to complete authorization. It checks the target and waits for actual foreground ownership before applying the selection. If focus does not return, it dismisses without writing or pasting. After a verified write, the normal focus and clipboard checks still apply before a single paste.

An explicit decline (`Start` response 1) falls back to Copy without activating the target. Copy retains windowless selection serving after dismissal. Copy also remains available when neither input mechanism is available or when unic opened the panel from its own window. Cancellation, shutdown, a newer operation, timeout, and other portal failures never trigger the fallback.

Windows ARM64 native hotkey delivery, panel foreground ownership and Escape target restoration passed in the [process receipt](../exec/desktop-process-lifecycle.md). Real-VM standalone Quick Panel and cross-app auto-paste passed on Fedora 44 Niri Wayland (`zwp_virtual_keyboard_v1`), Fedora 44 native X11 (`Xvfb +extension XTEST` + `Openbox`), and Windows 11 ARM64 (`SendInput` with maximized geometry preservation and minimized target restore), along with Fedora 44 KWin Wayland Copy/lease and macOS 26.5 VM real `NSPasteboard` on-demand activation and file-lease reclamation, in [0033 execution receipt](../exec/0033-standalone-quick-panel.md); interactive GNOME/KDE portal consent dialogs, macOS Accessibility cross-app paste, and non-US keyboard-layout acceptance remain pending. See the [system contract](../contracts/desktop-quick-panel-contract.md) and [execution receipt](../exec/desktop-quick-panel-system.md).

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

## Directory capture, send, and receive

The directory flow follows the [directory contract](../contracts/directory-contract.md). Default capture stores a cheap source reference. Desktop history distinguishes this reference from a frozen snapshot. Its send menu submits the selected history item and selected devices through the existing service. Scanning, preparation and sending have separate progress labels and an explicit cancel action. Linux settings disclose the identical-copy marker limitation. Native clipboard and visual acceptance are recorded separately in the [execution receipt](../exec/0024-directory-copy-and-send.md).

Default-cache directory application builds lease-owned views from retained members. Custom receives stage one complete batch under the configured destination, then publish it by rename. The host journals only its exact unpublished staging path in private profile storage before creation. Startup recovery uses those journals and validates destination identity; it never scans the custom destination or deletes published trees. Failed cleanup retains its journal. Existing custom destinations are never merged into or overwritten.

Before writing a prepared tree, the adapter rechecks the current clipboard against its observed baseline. A newer local copy defers the old application. Copying the same held paths again keeps their application lease while the new copy action is processed.

## Application and tray icons

Desktop generates its launch artwork from the supplied Unic logo. The packaged macOS Dock uses the bundle icon through Launch Services. The unbundled macOS binary uses the matching embedded PNG. Windows and Linux windows use their platform artwork. About uses the 512-pixel PNG. See the [asset guide](../../app/desktop/internal/appicons/README.md).

The tray tooltip displays `Unic` and appends a localized count when device requests await approval.

Settings > Appearance > Tray icon presents a visual icon grid offering ten pixel-cat styles (`cat` by default, plus `amber-tabby`, `tuxedo-one-bit`, `pastel-calico`, `voxel-siamese`, `mint-lcd`, `violet-arcade`, `moon-dither`, `tin-robot`, and `golden-shaded`). The Desktop demo keeps its selection in the in-memory configuration endpoint. Legacy `glyph` remains accepted via CLI and TOML. The revision-checked configuration API persists `desktop.tray_icon`. The Desktop file watcher applies the saved preference immediately. `unic config set desktop.tray_icon '"cat"'` and direct TOML edits use the same validation and update path. Invalid values retain the previous valid configuration. The tray applies this preference while it runs. Normal GUI close retains the tray. Lightweight GUI close removes it.

`app/desktop/internal/trayicon` owns geometry, platform palettes and image publication. It uses the generated alpha mask for the original glyph and x/image for scaling. Run `go generate ./app/desktop/internal/trayicon` after changing the source glyph. macOS uses a 44-pixel canvas with a centered 36-pixel template glyph or a 38-pixel full-color non-template cat. Windows uses the system small-icon metric with the taskbar theme foreground for `glyph` and full-color non-template rendering for `cat`. Linux uses 22 pixels, explicit light/dark foreground colors and the v1 KDE/gsettings palette selection for `glyph`, and full-color rendering for `cat`. macOS template images follow AppKit. Windows refreshes the icon on theme, display scale and settings messages. Linux checks KDE palette changes once per second while the Helper runs. Other Linux desktops read the palette when rendering.

Unchanged style preferences do not publish an image. A failed image update leaves the previous style eligible for retry. Windows retains the icon handle when Explorer is absent at launch and republishes it after Explorer starts. Style changes update the native image. Language, pending requests and update availability determine the menu. The tray image has no state badges or animation.

The [style execution receipt](../exec/desktop-tray-icon-styles.md) records nonvisual acceptance and remaining native tray appearance, DPI, theme-event and open-menu acceptance boundaries.


### Shared migration admission

Desktop and CLI imports publish the same profile-scoped migration receipt under
the service transition lock. A partial or cancelled Desktop import remains
pending for CLI initialization, including custom sources outside default
discovery. Only a verified complete import publishes completion. Desktop
welcome/skip and history navigation do not publish CLI completion. See the
[initialization contract](../contracts/local-service-config-contract.md#explicit-cli-migration-initialization).

## External sync instances

Plugins separates installed program identity from configured runtime instances. Create an instance with its own ID, edit its Schema values, enable it and restart. A new instance starts disabled and never copies another instance's credentials. The detail shows local runtime state; standard content policies save through the existing revision-checked configuration route. Go settings changes take effect after restart and invalidate that instance's old authorizations before its new process starts.

An enabled external plugin with missing required Schema values stays inactive.
The service and Desktop start with the other plugins. The Plugins page shows
**Setup required** and keeps the settings available. Saving the required values
allows the plugin to activate on the next service start.

The [Devices page](../../app/desktop/internal/desktopui/internal/devices/page.go)
owns selection, rename drafts, the pairing sheet and fingerprint controls.
The [window](../../app/desktop/internal/desktopui/live_devices.go) supplies
write admission, navigation, notices and the host clipboard action.
The [device session](../../app/desktop/internal/desktopapp/devices/session.go)
publishes the roster, external channels and immutable reviews. The same
observations supply History source labels, Audit targets and the pending
badge. The pairing session combines channel capabilities and the restart
notice in one update. Repainting the roster never issues a service read.

Device management renders service responses with BoardUI and uses "sync channel" terminology. The sync channel overview surfaces running, restarting, unavailable, and disabled channels plus pending-restart notices and links to plugin settings. When global sync is off, a banner above the map offers to turn it back on. Pending requests distinguish brand-new device joins from new-path requests on already-trusted devices. External channels (`kind == "external"`) appear in their own section without device fingerprints.

Plugin settings render the operations returned by the current instance’s `describe` response even when a channel exists. A channel operation may invite another device without proposing a new local channel. The settings stay mounted behind the modal during each run and refresh after it closes.


Device Management pairs a searchable sidebar with the connection map.
The sidebar lists this computer, paired devices and external channels.
It uses the same width and collapse controls as History. Below 900 DIP
the list opens as a drawer and closes on selection. Below 540 DIP the
drawer also includes workspace navigation. The search filter persists
while switching devices and clears when leaving the workspace.
Selecting a row reveals the target layer and fits the map if the card
is outside the viewport. Selecting a row or a map card opens the same
settings panel. Another selection switches the panel in place. A background
click or Escape closes it. The approval button opens the queue, and a
notification can open a specific request on the same canvas.

The sidebar and settings header keep the pairing cat and device category
badge when the user changes a map illustration. The header combines type,
operating system and connection status. This computer exposes its name
(`config.DeviceName`), its actual `DeviceID` and a link to channel status.
A trusted device supports revision-checked rename (`PATCH /v1/peers/{id}`,
clear to restore `reported_name`), connection checks and path switches
(`PATCH /v1/bindings/{id}`). Each authorized path has a switch and direction
presets. While a path is paused, its direction controls and the reset action stay
disabled. Resuming the path keeps the saved direction. **By type** (**Custom** for mixed directions)
shows separate controls for text, images and files, plus the file limit
when available. The path menu opens channel policy
or asks for confirmation before removing the path.
Pause or resume all paths appears for two or more authorized paths.
Fingerprint verification expands on demand. A pending path always shows
its review controls. Rejecting a request for additional paths removes
its pending bindings through `DELETE /v1/bindings/{id}` and keeps authorized
paths. LAN requests use the explicit LAN approval flow. Confirmed removal of the device uses
`DELETE /v1/peers/{id}?revision=N`.

External channels support rename, enable and auto-apply
(`PATCH /v1/channels/{id}`) and revocation-aware confirmed removal
(`DELETE /v1/channels/{id}?revision=N`). A removed default stays absent
across daemon or plugin restarts. Disabled channels stay disabled.
Users can explicitly add a channel again.

The map centers this computer and arranges devices and visible external
channels around it. The resting map shows the links without gear or pencil
buttons. Hovering a card or link reveals only that connection's
controls. Keyboard focus on a card reveals the same controls in Tab order.
An open popover keeps the selected connection visible. Above seven surrounding
nodes, focusing a peer expands its two directions. On smaller maps a single
pulse follows each enabled peer arrow on entry. Focusing a peer on any map
plays two passes on its enabled arrows only. This illustrates the configured
directions without indicating live transfers. An open settings panel, reduced
motion, hidden windows and inactive windows suppress the pulses.

On the map, the wheel zooms around the pointer, a background drag
pans and Fit recenters the map. Wheel and trackpad gestures over the
settings panel scroll its content without moving or zooming the map,
even at either scroll limit. The optional discovery layer draws read-only
links for unambiguous introducer names from the local service. A suggestion
retains its device ID and sync instance when opened. Introductions do not
establish trust or imply an active connection between other peers.

Peer cards show cross-network and LAN status badges separately from
online status. The path switches are in the settings panel. The card tooltip and accessible description give the full
state of each path, including additional plugin instances. The path identity
comes from the binding instance. A direct cross-network connection still
belongs to the cross-network binding. Pending paths and LAN restoration
requests require review in the existing device workflow.

Each arrow edits one direction of the existing local binding policy. Its
gear opens a non-modal popover beside the connection. Content toggles take
effect immediately. External channel gears use the same placement. Clicking
the opposite direction switches the editor in one step. Clicking outside or pressing
Escape closes the popover. Dragging
an arrow or gear onto blank space immediately turns off the selected
direction across all enabled, authorized paths to that peer, including
offline paths. No path picker opens. The reverse direction, locked types
and paused paths keep their settings. Clicking an arrow still opens the
per-path editor for multiple paths. A single path can restore its previous
selection during the current session. Without a saved selection, the user
chooses the types to enable. Each write checks the binding revision. After a
failure, successful writes stand and the remaining optimistic edits roll back.
The channel card and its gear share the same enable and auto-apply controls.
Both surfaces link to the installed plugin instance that
owns the channel. The link is disabled when the instance is unavailable.

Device illustrations use shared SVG templates. Shape and color overrides
are stored in `desktop-device-appearance.json` alongside the local profile
configuration. They do not change the reported device information, pairing
identity or the fingerprint. Previews without a profile keep them in memory.

Device invitation and connection tasks select a running peer-sessions channel (hiding the selector when only one channel is running, and replacing the form with plugin-settings guidance when zero are running). External-channel and unsupported object-store types do not enter device pairing. Opening the pairing sheet snapshots existing pending revisions so inline approval switches only for matching new or updated requests.

When Nearby opens or refreshes, the device list and local label reserve their space. After 120 ms without a label they show the shared Desktop skeletons. Once the local label is ready, an empty list shows a pixel cat searching for a food can. Only the illustration requests repaints, at 10 frames per second. Reduced Motion keeps it still. Results and errors replace the illustration.

The invitation sheet places the QR code beside the six-digit code or full ticket. It reserves the QR and text areas while the request is pending. After 120 ms without a value, it shows the shared Desktop skeletons in those areas. The copy and refresh controls stay in place. Only a current code shows a countdown.

The History list detail pane and grid drawer hide the delivery card when the sync state is empty or `not_requested` and there are no live or stored targets. Target details take precedence over the aggregate state and show progress, failures and eligible retry actions. For other states without targets, the card shows stored backend outcomes or the overall sync state. Details start collapsed and preserve the user's expansion choice when history or preview updates refresh the same entry. See [delivery status and disclosure](overview.md#live-desktop-composition).

The Device Management toolbar offers **Refresh Status** for all devices. The selected device offers **Check Connection** where it supports that operation. A binding can show the connection state, transport category, measured round-trip time and last check time when the backend supplies them. On macOS, the active tray also notifies the service when the system wakes. See [device connection refresh](identity-and-trust.md#device-connection-refresh).

`make desktop-e2e CASE=external-sync-workflow` drives the real mygo composition, production service and real external Go fixture processes. It seeds only the verified fixture installation; installation itself is covered by the real CLI GitHub-fixture workflow. It creates/enables a runtime instance through UI, restarts, changes policy, approves a cross-instance pair and checks exact bidirectional text plus per-instance results. Its recording is native application content, not OS clipboard, cross-application paste or user visual approval. See the [workflow receipt](../exec/sync-plugin-workflow.md).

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

## External share Actions

History Action menus filter declarations by the selected item type. Go plugins
may declare text, image and file inputs. Their result remains a new text history
item and uses the existing explicit apply path. Desktop opts into cancelling
admitted Action work with the caller context. CLI allows the five-minute Action
budget plus transport margin. Provider upload behavior remains outside the
Desktop composition. See the [Action contract](../contracts/clipboard-action-contract.md).

Desktop Action jobs use a five-minute plus thirty-second worker budget for
execution, response and clipboard application. Other queued jobs and mutations
retain their fifteen-second budget. The Engine independently enforces each
Action declaration's execution deadline.

## Online plugin marketplace

The [Plugins page](../../app/desktop/internal/desktopui/internal/plugins/page.go)
owns sidebar selection, the marketplace detail view, form controls, built-in
editors and management dialogs. Toolbar actions, external navigation and an
installation notice all update the retained sidebar selection. The page
looks up names and images in the existing installation and channel snapshots.
Devices and History receive those lookups through the main window. Using a
lookup never starts a catalogue visit.

The window passes the active service identity and visibility to the page.
The application retires the previous instance read when the target changes.
An install can continue after leaving the page. The result can offer a
return to setup without replacing the current page. Policy controls build
edits through `settings.PluginEditor`. The window admits the write and the
application checks the reviewed revision.

The Plugins workspace opens in the Plugin Marketplace. Its sidebar also links
to the built-in plugins, installed third-party plugins, Execution Order and
Advanced Settings. The service owns release selection and admission.
Desktop supplies its own release identity when it launches a desktop-owned
service. The service reads its own release identity independently. The
installer also checks manual CLI requests and the startup loader isolates
incompatible plugins. See [host requirements](../contracts/plugin-contract.md#host-version-requirements).
The marketplace shows the selected release, host versions and upgrade
requirements below the primary controls. `GET /v1/plugins/marketplace` reads a static JSON registry
from the official mirror by default and falls back
to GitHub. `UNIC_PLUGIN_REGISTRY_URL` overrides the registry and accepts `off`
for offline bundled mode. The service caches
validated entries locally under `$UNIC_HOME/plugins/marketplace-cache.json`,
and falls back to the cached or bundled official catalog when offline. On the first automatic load, Desktop requests
`cache_only=1`. A valid cached result appears immediately while Desktop
requests `refresh=1`. A valid result from another source completes the visit.
An empty cache or failed cache read also leads to a remote request. Subsequent
visits keep the loaded catalog visible during revalidation. Silent revalidation
preserves it on failure. Explicit refresh skips the disk lookup.
Cold visits without a persisted cache show
the reusable `desktopkit.LazyLoad` / `SkeletonCardGrid` shimmer placeholder
after the 120 ms anti-flash delay instead of an empty state. The
bundled catalog includes the zero-configuration [Wenshushu](https://github.com/UniClipboard/unic-plugin-wenshushu)
and [Wormhole](https://github.com/UniClipboard/unic-plugin-wormhole) share
Actions. The Wormhole link contains the decryption key and follows normal
Action result history and sync policy.

Device details, the marketplace header and grid, and plugin settings fill the available pane with fixed 24 DIP side margins. DesignSpec checks both edges of the local device, featured plugin and built-in preview cards against their respective content panes.

The unfiltered marketplace features the first official catalog entry once,
above a wrapping grid of the remaining plugins. Searches and category filters
show only the matching grid. Cards offer direct installation. Opening a card
shows its detail in the content pane at all window sizes. Back navigation
restores the search and category.
The sidebar updates when installed instances and catalog results arrive.
Each card shows the available author, version, category and install status.
Cards and details can show the catalog
[icon](../contracts/plugin-contract.md#display-icon) before installation.
Desktop resolves a shared image for an installed plugin implementation and
uses it in marketplace views, sidebar entries, settings, execution order and
installation notices. Sync channel and path rows use the icon of their backend
instance's implementation. Native device and source application icons retain
their existing roles.

History shows the sending plugin in an external item's source metadata. Live
delivery detail shows plugin icons for external targets. Without a live
operation, the delivery detail uses persisted per-backend summaries when
available. These summaries describe the local send outcome and do not establish
remote receipt.
The marketplace shows a skipped release’s platform restriction even when its host version requirements are satisfied. The marketplace exposes the selected card state to accessibility. The Plugins
workspace uses quiet 28-DIP toolbar controls for update checks and the
overflow menu. Manual installation from a URL is available in the toolbar
overflow menu. The marketplace list has no fixed footer.

One-click install and update call `POST /v1/plugins/install`, reusing the
existing GitHub commit-locked, SHA-256-verified installer
with a three-minute Desktop worker budget. The marketplace, individual plugin
details and Update All share a single update task per implementation. Any
instance view for that implementation shows the same progress and can cancel
the task. Each completed update refreshes that implementation's rows. The
configuration action from an instance update opens that instance. Eligible
active Go plugins switch
versions in the current service. The installed and running versions match
after the update, and Desktop uses the returned restart state for its notice.
An invalid replacement leaves the previous version selected and running.
Uninstall (`DELETE /v1/plugins/{id}`)
and rollback (`POST /v1/plugins/{id}/rollback`) update the immutable
installation lock and mark restart required while preserving history and local
configuration. Zero-config plugins omit empty settings sections and display
their declared Actions, usage steps and privacy boundary. Execution Order
edits `plugins.order`. Advanced Settings contains the global `plugins.on_error`
policy, plugin mirror and manual URL install. The overflow menu also opens
these pages and the manual install dialog.

### Scoped LAN review

Label the built-in paths “Local network direct sync” and “Cross-network sync” by capability. Keep backend identifiers out of user-facing labels. Cross-network sync can also work on the same network.

In device details and the pairing task, render the scoped request from the same pending snapshot as the action callbacks. Show the selected device, path choices, and a fingerprint for a new identity. Keep verification guidance on the individual request. For trusted peers, explain the LAN request and show that existing Tailcat access is preserved only when its binding is authorized. When both paths are pending, default the selection to both with one primary confirmation action, show the active selection alongside a compact change menu for choosing both or either single path, and keep rejection visible at lower visual weight. Opening, changing, or dismissing the menu submits no decision; only clicking the confirmation action submits the selected scope. Distinguish submission, rejection and cancellation. After a vote, show waiting and allow cancellation. Refresh from the service after a decision. Never infer LAN readiness from a pre-existing Tailcat connection or turn cancellation into device removal.
