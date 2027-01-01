# Desktop workspace and window contract

> [Desktop runtime](../architecture/desktop-runtime.md#window-ownership) owns window sessions. Pages own visit state.
> Use [native BoardUI controls](boardui-native-contract.md). Keep primary controls reachable across locales and state changes.
> Retire late callbacks with their window. Verify layout in both themes and at supported display scales.

| Task | Rules |
|---|---|
| `SplitView`, sidebar and workspace width | [Adaptive layout](#adaptive-layout) · [Surfaces](#workspace-surfaces) |
| Transition timing and pixel checks | [Motion](#desktop-motion) · [Contrast](#interactive-control-contrast) |
| `desktop.system_window_frame`, X11, Wayland | [Window decoration](#main-window-decoration) |
| Tray, tooltip, icon styles | [Application and tray icons](#application-and-tray-icons) |
| Sound, Action Cue, copy feedback | [Receive sound](#receive-sound) · [Action Cue](#action-cue) · [Inbound receive progress](#inbound-receive-progress) · [`quickPanel.send` progress and cancellation](#outbound-send-notices) · [Copy feedback](#copy-feedback) |

## Rendering and invalidation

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
See the [Desktop memory check](../architecture/desktop-benchmark.md#macos-desktop-idle-memory-gate).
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

The [startup-error page](../../app/desktop/cmd/unic-desktop/preparing_view.go)
shows the failure inline and offers Retry, Export Diagnostic Logs and Share report.
Export saves a local ZIP and reports the result in a toast. Sharing requires
confirmation for each [filtered report](observability-contract.md#desktop-support-reports).
It excludes the archive and stack snapshots.

## Application and tray icons

Desktop generates its launch artwork from the supplied Unic logo. The packaged macOS Dock uses the bundle icon through Launch Services. The unbundled macOS binary uses the matching embedded PNG. Windows and Linux windows use their platform artwork. About uses the 512-pixel PNG. See the [asset guide](../../app/desktop/internal/appicons/README.md).

The tray tooltip displays `Unic` and appends a localized count when device requests await approval.

Settings > Appearance > Tray icon presents a visual icon grid offering ten pixel-cat styles (`cat` by default, plus `amber-tabby`, `tuxedo-one-bit`, `pastel-calico`, `voxel-siamese`, `mint-lcd`, `violet-arcade`, `moon-dither`, `tin-robot`, and `golden-shaded`). The Desktop demo keeps its selection in the in-memory configuration endpoint. Legacy `glyph` remains accepted via CLI and TOML. The revision-checked configuration API persists `desktop.tray_icon`. The Desktop file watcher applies the saved preference immediately. `unic config set desktop.tray_icon '"cat"'` and direct TOML edits use the same validation and update path. Invalid values retain the previous valid configuration. The tray applies this preference while it runs. Normal GUI close retains the tray. Lightweight GUI close removes it.

`app/desktop/internal/trayicon` owns geometry, platform palettes and image publication. It uses the generated alpha mask for the original glyph and x/image for scaling. Run `go generate ./app/desktop/internal/trayicon` after changing the source glyph. macOS uses a 44-pixel canvas with a centered 36-pixel template glyph or a 38-pixel full-color non-template cat. Windows uses the system small-icon metric with the taskbar theme foreground for `glyph` and full-color non-template rendering for `cat`. Linux uses 22 pixels, explicit light/dark foreground colors and the v1 KDE/gsettings palette selection for `glyph`, and full-color rendering for `cat`. macOS template images follow AppKit. Windows refreshes the icon on theme, display scale and settings messages. Linux checks KDE palette changes once per second while the Helper runs. Other Linux desktops read the palette when rendering.

Unchanged style preferences do not publish an image. A failed image update leaves the previous style eligible for retry. Windows retains the icon handle when Explorer is absent at launch and republishes it after Explorer starts. Style changes update the native image. Language, pending requests and update availability determine the menu. The tray image has no state badges or animation.

The [style execution receipt](../exec/desktop-tray-icon-styles.md) records nonvisual acceptance and remaining native tray appearance, DPI, theme-event and open-menu acceptance boundaries.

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

Apply the [Helper UI idle memory rule](../architecture/desktop-runtime.md#helper-ui-idle-memory) whenever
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
service directly. The [service slot](local-service-plugins-contract.md#action-cue-slot)
owns the ID, expiration and atomic trigger. The launcher checks the
background lock again after acquiring the standalone role. A Helper
starting later asks that owner to yield and waits for its role lock.
Only one Cue surface can own the profile. A transfer can hand its active
send notice to the new owner.

### Inbound receive progress

For inbound file/directory transfers or payloads at or above 256 KiB, Cue displays
live receive progress (source device, content category, determinate/indeterminate
bar, and byte progress, without exposing filenames or clipboard text) with a
discard button (`POST /v1/operations/{id}/discard`). On completion, if a
follow-up Action Cue slot arrives, the same pill briefly shows completion and
morphs in place (width + cross-fade) into the Action Cue; otherwise it holds the
completed status briefly and dismisses. Cue translates host open actions into the
Desktop language and preserves plugin titles verbatim. Both pill width estimation
and rendering use the title returned by `cueview.ActionTitle`.

### Outbound send notices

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

### Cue actions and settings

On Windows, the shortcut and pointer action share the reveal executor.
Explorer receives a separately quoted path with `/select,`. For a custom
file manager, the shell opens the parent directory.
Settings > Quick Panel exposes `desktop.cue.*` (including
`allow_local_copy`, defaulting to false) and the six host-owned Quick Open
toggles (`desktop.quick_open.*`), while the Plugins workspace excludes host Quick
Open from the built-in plugin list.

### Native Cue rendering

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
[short-lived private response](local-service-contract.md#desktop-copy-feedback).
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
- The [Helper idle memory rule](../architecture/desktop-runtime.md#helper-ui-idle-memory) applies to all
  modes. Include service-side image decoding in comparative measurements.
