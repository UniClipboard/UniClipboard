# Native BoardUI component contract

Status: native controls and production presentation integration. Executed acceptance and pending platform work are recorded in the [component receipt](../exec/boardui-mygo-implementation.md) and [production migration receipt](../exec/boardui-production-migration.md). This contract does not change Engine, plugin, sync or local-service protocols.

## Scope and ownership

The reusable public Go package is `github.com/uniclipboard/unic/app/desktop/boardui`. It depends on mygo and Go standard-library resources. It owns public control paint, source-bound resources and native primitive composition. `app/desktop/internal/desktopkit` owns application-only compositions and adapters.

`desktopmodel` defines per-feature display values and action contracts.
The host supplies the client. Each `desktopapp/window` session owns its
worker queue, result delivery and event subscription. The renderer borrows display values on its
owner thread. It must never mutate a borrowed collection.
Separate signals update appearance, shell, dialogs and the mounted workspace.
The shell owns the single `workspace-shell` split view. Each page supplies
its layout, content and optional overlay. The Audit page receives traces
and sends a history ID to the shell for reveal or resend. It owns its
filters and dialogs. It cannot import the main window or another workspace.
Devices owns the roster, inspector and pairing sheet. It submits the
review version, fingerprint and revision that the user saw. The application
checks all three before admitting a decision. An invitation placeholder
reserves the image, padding and border so the dialog keeps its height.
The page derives display traits from the supplied device ID or pairing
fingerprint. Rendering must not load credentials or create a device key.
Plugins owns its workspace, form controls and icon cache. A sidebar click,
toolbar action and external request must keep the same item selected in
the sidebar and detail pane. A changed instance retires the old form and
pairing input. Shared name and icon lookups never start a plugin request.
Settings owns its sections, recording controls and local dialogs. A section
change updates both the selected sidebar item and the visible controls.
Changing the language keeps the current permission read. Leaving
Notifications retires that read. Passive shortcut permission checks never
open system settings. Each opening uses one revision-aware writer for host configuration edits.
The shell retires the current page on a route change. A feature supplies
the confirmation text and the action for the original target. The shell
accepts only the active request. Escape closes the top dialog before the
narrow sidebar. Replacing a request, leaving its route, reconnecting or
closing the window invalidates the previous confirmation.
History owns its toolbar, list, grid, detail drawer, tag editor, delivery
controls and action dialogs. An Audit jump passes the original ID to History
and requests selection and inspection of that record.
Resend uses its ID once and keeps Audit visible. Clearing history from
Settings keeps Settings visible. The opening admits the confirmed write.
Leaving History releases original image entries, including any thumbnail
stored in the same entry. Independent thumbnail entries can stay cached.
The main list and Quick Panel have separate `browse.View` and wake owners.
A stale query result must never move the selection. When replacing rows
in the same query, keep the first visible record anchored unless following
the newest item or acting on a navigation request. A panel cursor may
differ from its preview.
Reconnecting in either opening must preserve a valid cached preview and
must never issue a second write.
Repaint, resize and localization must never repeat a query or write.
A changed viewport can request an additional page or preview.

Only the main entry may bind the full Desktop workspace. Each page receives
the feature values and actions it uses. It must not import a sibling page
or a window entry. Keep `internal/frame` and `internal/wake` independent of `desktopmodel`.
A route change must dismiss the History send and action menus without
submitting a delivery. A route change alone must not change a valid selection.

The main window and `desktopui/panel` each bind a browser, command guard
and wake owner. They share implementation code in `internal/opening`,
`internal/browse` and `internal/wake`. Only the main window binds workspaces.
Run both window packages for DesignSpec. They share layout and hover
rules. The main package checks the five workspaces, History popups and
Cue. The panel package checks its own interactions and media selection.

`browse.View` holds the current filters and applies edits using
`desktopmodel/history.Filters`. The application session in
`desktopapp/history` owns queries, counts, cursor traversal, active IDs,
recovery, detail reads and history edits. The view owns rich text, bitmaps and paint-dependent release. The preview host supplies platform decoding and mapped storage. `desktopapp/refresh` routes service events and reads the requested metadata. `desktopapp/settings` owns revision-checked writes. `desktopapp/devices` owns device facts, discovery and reviewed approvals. `desktopapp/delivery` selects the paired targets, submits the original history ID and tracks retry receipts. The main window presents operation progress. Quick Panel hands a confirmed queued operation to Cue. Application packages and the model exclude mygo and BoardUI. `desktopui` owns the editor, interactions and render state. The production command connects the native host. Production and instrumented renderers must exclude application implementations, service clients, stored configuration and the Engine runtime. The demo uses the same bindings with isolated fixture data.

Workspace bindings report navigation and control actions. Application sessions own catalog requests, installation, plugin forms, management operations, audit queries and settings tasks. Rebuilding a row or changing the theme must not repeat a request. Leaving a page retires its visit, while the opening keeps its shared event subscription. A confirmed installation can continue after leaving Plugins. Native hosts provide platform capabilities. The view owns control focus, draft editors, translated messages and decoded images.

Main GUI, setup, Quick Panel, the full Desktop demo and the isolated component demo share one BoardUI content presentation on macOS, Windows and Linux. The former `internal/uikit` package, platform token snapshots and three-skin selector are removed. There is no legacy-skin fallback. System/light/dark are color-scheme choices rather than platform design systems.

Core Engine and UI-free CLI/service programs must not acquire either UI dependency. The public control package does not own windows, the clipboard, OS input delivery, networking or persisted application settings. The internal application composition must not become an additional public UI library or an independent theme source.

The Setup, Cue, Stack and Update renderers receive values and emit user actions. They have no service client or application session dependency. Native role hosts own window creation, focus, system access, shortcut registration and paste delivery. Setup, notification, shortcut, update, Cue, Stack and supervision decisions compile without mygo. The resident Helper must exclude the renderers and window hosts.

## Source and license identity

The sole BoardUI source reference is official MIT export `ec5c5eb3e29c2441be63b9422cd54f411ef23466`. Actual source takes precedence over stale comments or newer skill recipes. Source-derived code/resources retain the BoardUI MIT notice. Embedded Inter 4.1 retains OFL 1.1. Functional Remix assets retain their independent license.

The [public source lock](../../app/desktop/boardui/assets/source-lock.json) binds source files, exact reference compiler dependencies, font, generated resource counts and helper glyph hashes. The current generated resource set contains 111 semantic/accent colors per scheme, 52 complete typography styles and source geometry/motion. The [application icon lock](../../app/desktop/internal/desktopkit/icons-source.json) separately binds its finite Remix 4.9.0 vocabulary. The public helper-glyph set remains separate. Neither cache uses transient widget/row IDs.

The repository root license is GPL-3.0-only. Upstream MIT, OFL and Remix notices retain their independent scope; this work does not relicense existing repository code. No Pro implementation or source-unverified newer component is implied by catalogue metadata. Required new resources must be inspected/generated from lawful fixed source rather than silently approximated or fetched from restricted endpoints.

## State and lifecycle

`Kit{Dark, Colors}` selects immutable theme resources and does not own widget or domain state. A nil `Colors` preserves the source presentation. `NewPaletteTheme(light, dark)` accepts up to twelve base colors per scheme and derives component states with mygo Oklab mixing. Zero base colors inherit the scheme defaults; empty palettes preserve source tokens exactly. Omitted accent foreground chooses black/white for a changed accent. Literal white and text-on-accent/danger are separate roles. `WithOverrides` copies the resolved palette and applies exact final token replacements without further derivation. The lower-level `NewColorTheme(light, dark)` validates and copies token overrides. The [theme guide](../../app/desktop/boardui/README.md#code-defined-color-themes) defines token lookup, derived accent colors, independent scheme defaults and host injection. The [color catalogue](../../app/desktop/boardui/COLOR-TOKENS.md) lists all current values. Both public controls and native primitive defaults resolve through the selected theme. Source-only resource functions remain independent of overrides. `LoadFonts` registers one embedded font family once per process. `Theme` returns canonical defaults for mature native primitives. `Apply` installs the resolved scheme and in-content popover-menu policy on the view context. There is no runtime web or Node dependency.

Controls return their actual native interactive elements. Callers read native interaction results or bound values. Required state pointers must be nonnil. Repeated/reordered controls and collection items require stable IDs/keys. A scheme change must not reset editor values, selected data, scroll state or caller-owned async work.

The caller owns validation, persistence, requests, cancellation and stale-result rejection. mygo owns mature text editing, native selection, focus/keyboard groups, overlay scoping, dragging and accessibility machinery. There is no substitute editor, generic callback bus or platform renderer adapter in this library.

The application shell measures viewport and workspace in zoom-adjusted DIP.
During a window resize at fixed application zoom, changing sidebar mode
preserves the mounted workspace and the selected preview's focus, scroll
context and player lifetime. Automatic collapse must not reverse a preview
wrap during a one-direction resize. A pane that remains visible across a
split transition keeps its scroll container.
Resizing back restores the user's docked visibility choice. Fixed actions
keep their accessible names and hit areas when labels shrink or controls
move into a wrapping row. The [layout inventory](../architecture/desktop-runtime.md#adaptive-layout)
lists the application compositions and their content minima.

## Implemented control interfaces and limits

- Button preserves the source's four named variants, three named sizes, leading/trailing glyphs, icon-only accessible names, disabled activation and 0.98 press motion. `DressButton` applies that presentation to an existing native action base. The host's busy state displays the native spinner in the leading slot, exposes busy to accessibility and blocks activation.
- `DressLinkButton` styles an existing native button action. It does not create an anchor, URL navigation or browser behavior.
- Input accepts caller-owned text and preserves label/description/error association, placeholder, password, read-only and disabled behavior in two sizes. Error replaces the visible description. Required paints the source marker and adds an accessible description; the fixed mygo bridge exposes no separate required state. Hidden visual labels retain the accessible name.
- Select accepts a selected-value pointer, stable item IDs and an optional open pointer. It uses a real nonmodal in-window listbox on every OS. Clicking the trigger again closes only the listbox and preserves the selection. The trigger and listbox share a focus scope, including inside a parent popover. PopoverBase, FocusGroup and ButtonBase own outside dismissal, keyboard navigation and activation. The component retains initial selected focus, disabled choices, top-scope Escape, selection and trigger focus restoration. Typeahead, rich option renderers, sections and async option loading remain outside this API. Read the selection from the bound value. The trigger does not promise a Changed() notification.
- Dialog accepts caller-owned open state and body composition. It derives its surface/motion from the fixed Settings Modal shell, restricts Tab/Shift+Tab, closes the top overlay on Escape, supports outside dismissal and restores its opener. Initial programmatic panel focus follows mygo's recording of that opener. It is not the newer source-unavailable generic Modal API or a port of the complete official multi-page settings application.
- Switch accepts a caller-owned boolean and supports the inspected source md pill/rectangle presentation, disabled state and an optionally hidden visible caption. Checkbox accepts a boolean or the explicit three-state entry point; md/sm, mixed state, disabled state and label ownership are explicit.
- Slider accepts one caller-owned numeric value, bounded range and step. It is a single horizontal-thumb interface with source value-bubble presentation. Range and RTL slider interfaces are not claimed.
- SegmentedControl accepts one caller-owned value and stable items, with solid/plain presentation. Native focus groups own arrows/Home/End/Tab and native buttons own Enter/Space. Arrow focus alone does not commit or clear selection. Disabled items remain noninteractive.
- `CloseButton`, `Notification`, and `Toaster` (with caller-owned `ToastStore`) render floating BoardUI notification cards in a top-level overlay region. `CloseButton` supports `2xs`/`xs`/`sm`/`md` circular dismiss sizes with exact per-size diagonal strokes and a mandatory accessible label. Cards pair semantic status icon badges (`neutral`, `information`, `success`, `warning`, `error`), `background-primary-default`, `border-button-default`, `shadow-dropdown`, optional small action buttons, a circular `xs` close button (with optional per-toast `CloseLabel` overriding `ToasterProps.CloseLabel`), a 3-DIP `accent-600` countdown or explicit caller-supplied `Progress` (`0..1`) bar, enter/exit motion, stack limits (default 3), and pause-on-hover/focus. Error toasts expose `RoleAlert`; non-error toasts expose `RoleStatus`. Desktop error, warning, action, and active receive-progress notifications route through `Toaster`; the former `desktopkit.InlineNotice` banner is removed.
- An optional `TitleImage` displays a decorative image next to the notification title while preserving the semantic status badge or loading spinner.
- `Announcement` implements the pinned sidebar announcement card (20-DIP leading icon defaulting to `RiShieldStarFill`, `body-medium` title, optional `body-2-medium` description, optional full-width `secondary`/`small` CTA button, optional top-right `xs` `CloseButton`, optional `IntroDelay` entrance and 250ms blur/scale/fade exit respecting reduced motion). Callers own persistence and external URL navigation.

New control implementation is not automatic visual acceptance. Each added state set requires its own actual-React/native comparison and behavior evidence. Application search, code/combobox fields, lists/tables, settings/status/tag views, menus, sheets and previews are explicit `desktopkit`/`desktopui` compositions, not claims that all similarly named official catalogue APIs have been ported.

Unknown variants/resource names and nil mandatory pointers are programmer errors. Fail visibly rather than selecting an approximate fallback skin or missing token. Icon-only actions require a nonempty accessible name. Glyphs are decorative; the action or field supplies its semantic name.

## Native host boundary

Native title bars, traffic lights, Linux/Windows caption buttons, drag and resize regions, rounded ordinary window contours with edge straightening on maximize/fullscreen/tiling (according to host and session/compositor capabilities, omitting ARGB transparency on non-composited X11), actual maximize state and close lifecycle remain host responsibilities. On macOS, keep real system traffic lights over the application-owned top band. On Windows and Linux with `desktop.system_window_frame = false`, History, Settings and Devices share one unified 44-DIP Unic application toolbar without a separate application-name row (`NativeView` is not wrapped above ordinary pages). On Linux, caption controls (`minimize`, `maximize`, `close`) follow the session's resolved `mygo.Theme.WindowButtons()` layout (`Start` on the leading side, `End` on the trailing side, or omitted when empty/server-decorated) and adapt automatically when layout changes; empty button layouts alone do not imply compositor-drawn title bars unless compositor SSD preference is explicitly reported. macOS and Windows setup extend their panel backgrounds behind the caption area; Windows setup places the host caption buttons in the top-right and reserves clearance in each layout. Linux setup extends its panel backgrounds to the window top while placing host caption controls per session layout. Loading and startup-error views fill the client area on all three platforms, with a transparent drag region and any host caption actions overlaying the matrix. Do not draw replacement buttons for macOS traffic lights or Linux compositor-owned frames. Turning `desktop.system_window_frame = true` uses the session's single native/WM title bar and omits duplicate application caption buttons. Platform modifiers, tray/system menus, OS file/credential prompts, updater, notifications, shortcuts and clipboard/focus/paste integration remain native.

In-content Select, action and context menus use the shared BoardUI presentation. This does not replace the tray's OS menu or move native integration into the public control package. The separate GUI/Quick Panel/tray/service process roles and exclusive tray clipboard adapter remain intact.

## Rendering and acceptance

The exact source/dependency/font hashes, synthetic data, locale, scheme, viewport in DIP/CSS pixels, device scale and renderer identify a comparison. Reference images must be actual official React output at original device-pixel dimensions. Native software screenshots are view evidence, not OS window/compositor evidence.

The accepted first-slice comparison checks control geometry within 0.5 DIP and empty flat control interiors within 2/255 per RGB channel. Those gates apply only to the named component scenes. Text regions retain full unmasked raster metrics and source typography values; native/Chromium antialias differences remain explicit. New controls, product pages, shadows, animation trajectories and native hosts require their own scoped results. Do not translate/rescale images, hide text mismatches or use page-wide blank-space similarity as parity.

E2E must operate real controls and retain assertions, action timelines, images, geometry and SHA256SUMS. Failure artifacts are immutable. Investigate relevant/repeated failures before delivery; passing retries do not erase them. Native OS keyboard/IME, accessibility bridges, high-contrast policy, GPU material/compositor behavior, multi-monitor focus/paste and Windows memory require explicit platform evidence. Software Unicode editing and builds do not establish those results. User visual approval is separate.

## Coverage and historical evidence

Implementation coverage must distinguish reusable controls, application compositions, exact visual-state acceptance, native platform execution, source-unavailable free entries and Pro. Neither the historical 59-component Kit contract nor the 69 pinned public install items equals the delivered native library count. Do not advertise every component or a full template based on the first settings form.

The previous 0013 three-skin receipts remain historical evidence. They do not define current token choices or acceptance of the unified production presentation. Current architecture and the final component/production receipts are the source of present facts and unexecuted boundaries.

## Asynchronous confirmation completion

Application confirmations block user dismissal while BusyLabel is nonempty.
The caller may clear BusyLabel and Open in the same completion update. A prior
busy frame must not reopen a completed confirmation. The retained complete-view
scenario exercises busy Escape, idle Escape and same-update completion closure.
This UI state contract does not change service cancellation or Engine ownership.

## Application sidebar feedback

Application SidebarNav remains single-select. Pointer hover must not change the
filter or selection. Selected rows use a quiet neutral surface (elevated white
with a hairline border in light mode, soft borderless neutral tint in dark mode)
paired with primary ink and an accent leading icon, keeping tag swatches
legible and remaining distinct from the neutral hover wash. A symmetric 12-DIP
leading margin and 12-DIP trailing scrollbar lane keep the 4-DIP translucent
overlay indicator clear of row content and align the 28-DIP quiet chrome toggle
with the navigation grid. The main Desktop shell uses a 48-DIP activity
rail and a 196-DIP contextual sidebar. The rail contains History, Devices,
Plugins and the optional Audit Log. Settings stays at the bottom. Devices
shows pending approvals. Plugins shows updates. Settings can show a warning.
Active FlareRelease `/announcements` notices appear in the window's floating
notification area. A notice opens its `actionUrl` or a compact detail Sheet.
Desktop persists dismissed IDs for each profile in `desktop-setup.json`.
Application rows are 30 DIP with 13-DIP `body-2` typography, 16-DIP icons (8-DIP
circular swatches for tags), 8-DIP icon/label gaps, 2-DIP intra-section gaps and
14-DIP section separation. Text, Images and Files appear in the sidebar by default.
Other built-in tags are opt-in from the tag manager. Sidebar tag rows omit redundant `#`
prefixes. Section commands are quiet 24-DIP buttons aligned visually with row
counts; More is a 26-DIP secondary row aligned with navigation labels.

The Devices heading has a command that opens Device Management through the same
flow as the fixed footer entry. Device rows still select the history source
filter. Their leading glyph uses the reported phone or tablet category first,
then the reported operating system, then the computer or generic device glyph.
The trailing status uses a 12-DIP glyph in a fixed 16-by-24-DIP hover area. A green
check indicates Connected when the service reports a live connection. An amber
ellipsis indicates Connecting when an enabled and authorized path is connecting.
A gray dash indicates Offline. Both glyphs have localized accessible labels and
tooltips.

This is an application composition, not a claim that the full official dashboard
sidebar (team/user/badges) has been ported.
