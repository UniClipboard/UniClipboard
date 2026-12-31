# Desktop quick-panel system contract

Status: independent process integration implemented; native acceptance is a separate gate. Scope: Desktop host; Engine and headless services keep no OS target identity.

## Session ownership

The [panel entry](../../app/desktop/internal/desktopui/panel/process.go)
owns the compact window and its satellites. The launcher and demo use this
entry directly. It has no dependency on the main window or its workspaces.
Each opening has a new browser session and merge queue. It shares no
selection, metadata reads or work queue with the main window.
`panelhost` retains the captured target and binds the platform controller,
keyboard routing, placement and clipboard operations. The renderer receives
actions, display labels and availability. It cannot retain the native target.
Dismissal releases the target. A later opening must capture a new target
before a user can explicitly retry a paste. The application owns merge
eligibility and confirmation. Only the native host can perform a paste.

## Public entry, admission, and activation

`unic-desktop --quick-panel` (and `--quick-panel-favorites`) is a public Desktop entry that opens or focuses the profile's single Quick Panel process using the same executable and profile-scoped role lock (`quick-panel.lock`) as internal activation.

- **Argument rules**: `--quick-panel` and `--quick-panel-favorites` cannot be combined with `--role`, `--command`, `--background`, `--mode`, or positional arguments; invalid combinations fail immediately during local argument parsing with a non-zero exit code without touching sockets, configuration, or lock files. `--version` and `--version --json` continue to execute before initialization.
- **Service borrowing (never implicit launch)**: `--quick-panel` / `--quick-panel-favorites` resolves the profile using the shared path rules (`UNIC_HOME`, `UNIC_SOCK`, `portable.dat`, default/dev directories) without creating missing directories, and probes `GET /v1/service` with a 1-second timeout. If no service responds, the socket is unreachable or unrecognized, `service.Directory` does not match the canonical profile, or the service is `retiring` or `cli-temporary`, it exits non-zero with a direct error and never starts `unicd`, `tray`, or `gui`.
- **Read-only setup and migration admission**: before activating, `--quick-panel` / `--quick-panel-favorites` reads the [shared profile initialization state](local-service-config-contract.md#explicit-cli-migration-initialization) and probes an online tray for migration pause state. It creates no directory or receipt. It rejects first-time setup, a pending first import, a resumable Desktop migration screen, corrupt state, or an online tray migration pause. A legacy completed Desktop setup still grants admission when its pending import did not put the Desktop in migration mode. During setup, the online tray opens the GUI when it handles a global shortcut.
- **Unified activation actions**: `--quick-panel`, `--quick-panel-favorites`, tray menu, main-window button, and global shortcuts share one activation path with four explicit actions:
  - `open` (`--quick-panel`, tray menu, main-window button): reuses a visible panel without hiding it or recapturing its paste target. A regular panel takes focus (`AllowForeground` + `Show` + `Focus`). A keep-focus panel stays inactive (`ShowInactive`). Simultaneous `--quick-panel` launches converge on one panel PID and one `unicd` generation.
  - `toggle` (global `TogglePanel` shortcut): dismisses an already visible panel (restoring target focus only if `unic` still owns foreground), or captures target and opens when hidden.
- `toggle-keep-focus` (global `TogglePanelKeepFocus` shortcut, Windows only, unbound by default): toggles like `toggle`, but the target keeps keyboard focus. The nonfocusable window opens only while the captured target is in the foreground. Only registered keep-focus bindings enable the Helper opening guard. It buffers panel keys for up to 350 ms awaiting shortcut dispatch and up to 10 s after confirmation. The panel installs its own listener before redeeming the one-use activation token for the same foreground window. Cancellation, target mismatch and timeout discard the prefix. The panel processes the prefix before live typing and navigation. Each keep-focus activation starts with an empty text query, including when the previous panel was focused. Explicit filters, zoom and failed merge recovery survive reopening within the same Quick Panel process. A pending failed merge keeps its query. Ctrl, Alt and Win combinations pass through. The opening guard and the active panel route Enter, Escape, Backspace and arrow keys from software keyboard events through the same target and modifier checks as physical keys. They ignore injected text, lower-integrity input and the panel’s own injected paste. The Floating Stack interceptor continues to accept only physical Ctrl+V. The listener coalesces wakeups, preserves key order through a UI stall and requests dismissal on overload beyond 4096 pending events. It stops before paste. It cannot compose IME input, so `toggle` remains the default.
  - `favorites` (`--quick-panel-favorites`, global `ShowFavorites` shortcut): switches a visible panel to the Favorites filter without recapturing the target, or captures target and opens filtered when hidden.
- **Pre-activation target capture**: when opening a hidden panel, the activator captures the external foreground target before showing/focusing the panel window and rejects any PID belonging to the current profile's Desktop roles (self, `gui`, `quick-panel`, `tray`).
- **Opening main window / settings and lifetimes**: invoking `main` or `settings` from the panel calls the tray's `open-gui` when a tray is online, or invokes the normal Desktop launcher to start `tray` + `gui` and navigate to the requested destination when running standalone. Closing the panel window or exiting the panel process never stops a borrowed `unicd`. When a tray borrowing a standalone `unicd` exits on its own (without explicit full-application Quit, lightweight GUI close, service restart, or migration pause), it releases its global shortcuts. The independent Quick Panel and the service clipboard adapter keep running.

## Session and commands

Quick Panel strikes through a result when the service reports missing content
(`not_found`), expired content (`resource_expired`) or a changed source
(`source_changed`). A busy reader, a preview size limit or a decoding failure
leaves the row usable. A single-item paste uses the history ID independently
of the preview.

The activator (the tray or `unic-desktop --quick-panel`) captures the external foreground target before creating or activating the independent quick-panel OS process. Send the target only through private, profile-bound Desktop IPC. The panel validates and uses that original target before showing the panel. On macOS, Windows, and X11, a target is one process/window instance, never a name-based lookup. On Wayland, where compositors do not expose external window IDs/PIDs to clients, an eligible Wayland input backend captures a compositor-managed focus-return target (with no synthetic external PID) only when `unic` itself does not own focus. Opening from `unic` itself leaves paste unavailable and preserves Copy. Never recapture while the panel is visible. Reopening starts a new generation and invalidates pending work.

Unless otherwise noted, key examples here describe the Default layout. Enter pastes. Command+1–9 on macOS and Ctrl+1–9 on Windows/Linux select and paste the corresponding visible result through the same controller (or apply the matching relaxation proposal when the filtered list is empty). Shift+Enter requests a plain-text result from the service, applies the new history item, then pastes. A stored plain-text representation is required; HTML-only history receives an explicit rejection without a transform or clipboard write. Images/files cannot use plain mode. Command/Ctrl+Enter pastes and reopens the panel with the original target after a 150 ms dispatch interval and a fresh focus check. A user switch during that interval leaves the panel hidden. Copy applies history without synthetic input. Explicit filter prefixes (`#`, `/`, `@`, `on:`, `ext:`) open suggestions with the first candidate highlighted for immediate `↑`/`↓` (`Ctrl+P`/`Ctrl+N`) and `Enter`/`Tab` selection (`Shift+Tab` moves backward in open suggestions or cycles content types including folders when suggestions are closed; `Escape` dismisses suggestions before clearing filters or closing). Full keyboard navigation also covers: `quickPanel.favoritesFilter` (default `Cmd/Ctrl+F`) to toggle the Favorites-only filter; `quickPanel.send` (default `Cmd/Ctrl+Shift+D`) and the action menu's **Send to…** submenu to send the active history item to all paired devices or a chosen remote peer (including offline peers, never the local device, disabled when content is unavailable or no remote peer is paired) via `POST /v1/submissions` with `async=true`, handing off the queued operation to the bottom floating Cue pill (showing a brief completion pill for fast/short sends, live byte progress with cancel support for large/slow transfers, and failure/partial status on error) while dismissing and restoring focus once queued and keeping the panel open without inline alert banners on admission failure; action menu navigation (`↑`/`↓`/`→`/`←`/`Enter`/`Escape`) while blocking search text edits; `PageUp`/`PageDown`/`Home`/`End` list paging and `Alt+←`/`→` image-grid stepping while typing; immediate preview toggle (`Ctrl+Space`), preview scrolling (`Alt+↑`/`↓` and `Shift+PageUp`/`PageDown`), and image 1:1 preview zoom (`Cmd/Ctrl+0`). Auxiliary controls retain input focus so keyboard commands never stall.

The desktop application owns the ordered queue and merge request for one opening. It decides eligibility from typed content and part metadata. Labels have no effect. An uncertain reply leaves the panel open. An explicit retry reconciles the same request ID. After a committed merge and a hidden paste failure, the next opening can restore ordered IDs, lightweight content facts, input lengths, the separator and the request and history IDs. Rebuild filtered-out labels in the new opening. It must capture a new target. Only another user action can apply the committed row again.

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

**Host-owned multi-select and built-in text merge**: The Quick Panel supports ordered multi-select (`① → ② → ③`) across both the list and image grid (showing 2 visible rows in multi-select mode so the 2-row footer never clips visible shortcuts) while keeping open-to-type search intact and preserving the selected set across search/filter changes. Input priority resolves open action menu, IME composition, open suggestion flyout, and text selection ahead of list shortcuts: bare `Space` toggles the active row when no menu/suggestions/text selection/IME composition is active and either the query is empty or the user is actively browsing rows (`↑`/`↓`, `Ctrl+N`/`P`, `PageUp`/`PageDown`, `Home`/`End`, or image-grid arrows); `Shift+Space` toggles unconditionally outside menus/suggestions/IME; `Shift+↑`/`↓` extends selection outside menus/suggestions; `Cmd/Ctrl+Click` toggles by pointer; and in multi-select mode `Cmd/Ctrl+1–9` (bounded to visible items) toggles the corresponding item instead of pasting. `Escape` clears open suggestions first, then active search/filter (preserving selected items), then selected items, then multi-select mode, before dismissing the panel. The multi-select satellite window aligns to the top edge of the panel, expands automatically up to the max-height cap (accounting for wrapped separator chips), pins the separator (`Alt+S` to cycle) and merge preview/warning area at the bottom, scrolls only the selected queue when capped, and supports drag-to-reorder, reverse, and per-item removal. Merging (`Enter` / `Cmd/Ctrl+V` to merge & paste when a paste target is available, `Cmd/Ctrl+C` to merge & copy) is enabled only when at least 2 selected items are all text/rich-text/code/link with a `text/plain` part; it resolves part metadata (via `GET /v1/history/{id}` for filtered-out entries), verifies `text/plain` MIME, enforces the 16 MiB total cap including separators, commits once via `POST /v1/submissions` with `local_only=true` and `suppress_cue=true` (reusing the same `request_id` on retry), and applies the committed `HistoryID` with `plain=false` and `local_only=true` (no second history, no restore-sync, no Cue). Async merge binds to the panel session generation so blur/dismissal/selection edits cancel stale completions, and selection is cleared only after confirmed copy or paste dispatch.

**Floating Stack collection and sequential paste (Helper coordination)**: The resident Desktop Helper (`app/desktop/internal/desktopapp/stack`) coordinates a unified Floating Stack session entered either from Quick Panel multi-select (`Paste in Order`, auto-exiting after the last card is pasted) or via the global Toggle shortcut `global.toggleFloatingStack` (`Cmd+Ctrl+C` on macOS, `Ctrl+Alt+C` on Windows/Linux, entering with 0 items and returning to empty listening after pasting the last card until explicitly exited). While active, the coordinator reuses `unicd`'s `/v1/events` persisted-history stream (`EventHistory`) to append new entries FIFO without moving the current top card pointer, inheriting `builtin.security` filtering (`Persist=false` never enqueues), suppressing self-written sequential pastes, ignoring consecutive tail duplicates, and capping the queue at 50 history references. Session shortcuts (`Shift+←`/`↑` and `Shift+→`/`↓` cycle backward/forward, `Cmd+Ctrl+Shift+V` paste current card locally without cross-device sync, `Esc` exit on macOS; `Shift+←`/`↑` (previous) and `Shift+→`/`↓` (next), `Ctrl+Alt+Shift+V` and `Esc` on Windows/X11; disabled on Wayland first version) are dynamically registered only while the session is active and released on exit. While either the Quick Panel is visible or a Floating Stack session is active, `cuehelper.Coordinator` suppresses Action Cue windows and the temporary Cue shortcut, resuming automatically once both end.

Before handing back keyboard focus, validate the captured target and native permission. Prepare an authorized Wayland `RemoteDesktop` session if required. Apply history through the service-coordinated clipboard path and confirm one tracked write through read-back verification. All three platforms first request the clipboard adapter in `unicd` on demand. Only on Linux, if the service reports `clipboard_unsupported` during enablement, the panel can perform an explicit copy through its own board with authorization from `/v1/desktop/panel-apply/*`. A failed write never triggers a second attempt through a different adapter.

- **Windows**: Request activation of the captured window while the panel process still owns the foreground. Hide the panel and preview after the activation request succeeds. A denied activation sends no paste input and leaves the panel available while it retains focus. After hiding, wait one readiness interval (20 ms) before rechecking the session, focus and clipboard. The final focus check can wait through a transient empty foreground. Send the paste chord at most once.
- **macOS**: The Quick Panel is a nonactivating window. It can hold keyboard focus while the captured application remains frontmost. Identify the target by its PID and kernel process start time. This works when AppKit has no launch date for the application. Hide the panel and preview to relinquish keyboard focus. Verify the same process is still frontmost before sending input.
- **X11 and Wayland**: Hide the panel and preview first. On X11, activate the captured window. On Wayland, let the compositor return focus after unmap and confirm the panel lost keyboard focus.

Use a one-second deadline to wait for restored focus and released trigger keys and modifiers. Recheck the target and clipboard immediately before sending one paste chord. An operating-system send acknowledgement confirms dispatch. Acceptance also requires evidence that the target inserted the expected content. If opening the panel cannot capture a paste target, the footer offers Copy. The Quick Panel never renders inline error alert banners; failed operations leave the panel available (or preserve the multi-select merge queue on reopen after a post-hide paste failure) without displaying an inline error section.

Cancellation, external blur, a newer session, shutdown, failed apply, uncertain apply completion, missing permission, target exit/reuse, focus theft, clipboard replacement and partial input injection must never retry paste or replay the clipboard write. Clipboard application may already have completed after cancellation; do not roll it back or report it as pasted. Explicit Escape dismissal can restore focus only while unic still owns the foreground. External blur never restores focus. Hide/reopen and mutation completion must remain generation-bound.

## Drop

The [Drop preference](local-service-config-contract.md#desktop-drop) applies
when the primary mouse button is held before the configured modifier. A
keyboard-only hold keeps its binding. The mouse-first hold claims that press
until release. Premature release or a conflicting chord cancels the hold.
On X11 a source must begin an XDND drag. macOS uses Option for Alt and
requires access to global input. Settings can also open Drop manually.

Drop opens a separate inactive destination in the Quick Panel role, without
capturing the foreground target. Only a copy drop on a paired device avatar
can send. The supported native offers are local file lists (including image
files and directories), PNG and UTF-8 text, in that order. A text path remains
text. Move-only, partial file selections and background drops cannot send.
Identity and position remain fixed within a page. Connection hints describe
the opening snapshot. Actual route, limits and quota are service decisions.

Each accepted gesture submits one snapshot to one explicit device through
the [local service](local-service-contract.md), with Cue suppressed. This
records history under the usual policy without applying it to the local
clipboard. The client never falls back to broadcast. A retry after a definite
LAN reachability failure uses the existing history ID and a new request.
Closing stops observation and leaves admitted service work intact.

The ring reflects byte progress for the selected operation, request and peer.
At 100% the client waits for confirmation. Only `remote_received` denotes
delivery. Relay storage is pending pickup, a local write is unconfirmed and
remote discard is a rejection. Limit, quota, authorization and reachability
errors stay in the window without displaying source paths or backend messages.

## Shortcut preference

The resident Helper owns system-wide shortcuts while Desktop integration runs.
Regular bindings use the platform shortcut service. The default panel binding is
Command+Ctrl+V on macOS and Ctrl+Alt+V on Windows/Linux. The optional Show Main Window and Open Favorites
in Quick Panel actions are unbound by default. Opening favorites on a visible
panel changes its filter without recapturing the target. The normal panel
shortcut still dismisses an already visible panel.

Settings > Quick Panel > Opening methods shows the active preset combinations,
custom sequences, single-key holds and independent double-tap preference.
Clicking a preset adds or removes that combination while preserving the other
bindings. Custom and Add hold open the shortcut editor on the same page.
The page also exposes the separate favorites and Windows keep-focus actions.
Settings > Shortcuts edits the same global bindings.

On Windows, Settings > Quick Panel offers an opt-in Win+V preset. The tray
uses a session-local low-level keyboard hook for the exact Win+V combination.
Either Windows key works. The hook passes combinations that include Ctrl, Alt,
or Shift through to Windows. Holding V triggers the shortcut once per press.
The tray releases the hook with its other registrations so Windows resumes
handling Win+V. Windows clipboard history settings stay under system control.
If the tray installed the Win+V hook before the Desktop runtime was ready,
it refreshes the hook once when the runtime becomes ready. An explicit
shortcut retry refreshes a live Win+V hook or starts a new thread if its
message loop exited. The tray also refreshes on session unlock and resume.
An unexpected loop exit schedules bounded retries while the same binding
remains active. When the process has no other raw keyboard receiver, the
tray uses keyboard activity notifications to detect a silent hook loss.
It never reads raw input payloads. Recovery affects subsequent presses only.
The registration status reports the result of the last registration attempt.
Other platforms use their default shortcut when the stored preset is Win+V.
The stored value remains available when the profile returns to Windows.

The following Default layout keeps open-to-type search and existing overrides.
Settings stores shortcut alternatives in `desktop.shortcuts`. A recorded sequence
contains one or two space-separated key combinations. A two-step sequence
expires one second after its first combination. An empty array disables an
action. An absent entry uses the action default. For panel activation only, the
existing `desktop.quick_panel_shortcut` preset remains the fallback. Settings
rejects overlapping bindings and prefixes within each application window and
within system-wide bindings. A step claimed by a system-wide binding cannot
also belong to a window binding. History and main window scopes overlap.
The two independent windows may share bindings.

The Quick Panel key combinations described above are defaults. Settings >
Shortcuts lets users change panel actions, navigation, preview controls,
multi-select and numbered results. On each opening, the panel uses the first
active binding for each panel action hint and hides hints for disabled actions.
If a saved global or panel shortcut already uses a newly configurable default,
the panel omits that default without changing the saved settings. The editor
checks new assignments against the active bindings.

### Optional modal layout

Settings > Quick Panel and Settings > Shortcuts select a
[layout](local-service-config-contract.md). The shortcut editor targets one
mode at a time. The panel snapshots the layout at opening, clears unfinished
sequences on mode changes and uses the same action handlers for focused and
keep-focus input. Existing OS interception limits still apply.
Vim starts in Normal except when resuming an existing multi-selection, which
starts in Visual. The following keys are the built-in Vim defaults.

- Normal consumes ordinary characters. `i` edits at the cursor, `/` or `A`
  edits at the end, `I` at the start and `cc` replaces search text. Clicking
  the editor also enters Insert. `j/k` move, `h/l` navigate grids and menus,
  `gg/G` jump to the ends, Ctrl+U/D and Ctrl+B/F move half and full pages.
  Digits 1–9 invoke the corresponding numbered actions without a modifier.
  `p` or Enter pastes, `P` requests plain text, `gp` keeps the panel open,
  `y` copies, `dd` deletes, `o` opens and `q` dismisses. Space previews,
  `#/@` start tag/device searches, `J/K` scroll, `f/F` toggle favorite and favorites filter, `s` sends,
  In Normal and Visual, `:` or `L` opens actions. Lowercase `l` also opens
  actions in the list and moves right in the image grid. In a menu, `l`
  enters a submenu and `h` or `H` returns one level, closing only the menu
  at the top level. `?` displays active bindings.
- Insert accepts text, including digits and literal filter prefixes.
  Ctrl+N/P and arrows navigate. Ctrl+W and Ctrl+U delete the preceding word or the text up to the cursor. Ctrl+C copies selected text or leaves Insert. Escape or Ctrl+[ returns to browsing with
  the query intact. IME composition, open menus and suggestions take priority.
- `v` starts Visual with the active item. Space and digits toggle items,
  `J/K` extend selection, `a` selects numbered slots, `r` reverses order and
  `s` cycles separators. `p/y` use merge paste/copy. Searching retains
  selection. Escape leaves Visual and clears the queue. In Normal, Escape
  clears filters and search before dismissal.

Settings and the configuration file also accept `hold:<key>:<duration>` for
system-wide actions. For example, `"global.toggleQuickPanel" = ["hold:alt:2s"]` toggles
the panel after two seconds. The array replaces the preset. A hold uses one
shortcut key or modifier and a positive Go duration such as `750ms` or `2s`.
Left and right modifiers count as one key. Aliases such as Option and Alt
refer to the same key. A key can have only one hold and cannot also be a
standalone step of a system-wide shortcut. Modified combinations remain valid.

Helper samples each configured key every 20 ms. It fires once while the key
is down and requires a release before another activation. A release before
the threshold cancels the hold. For all Quick Panel opening actions on macOS and Windows,
another ordinary key or a different modifier sampled during the hold cancels
it, even on the activation sample. Releasing only the other key cannot
restart the hold. Other actions and platforms ignore additional keys.
A key already down at registration or after an unavailable sample must be
released first. Transitions between samples can be missed. No hold is enabled
by default. Holds pass through to the foreground application.

On macOS, a new ordinary key-down during a modifier hold cancels the hold
even if the key reads up at the next sample. Quartz can report a key as
down after the keyboard is idle. If exactly one ordinary key reads down
at registration and the latest key-up is newer than the latest key-down,
the modifier reader discounts that bit while the release remains newer.
The first observed up state ends the exception for that binding. Modifier
flags and the physical Fn key still participate in chord detection.

Quick Panel progress stays hidden for the first 200 ms or half the configured
duration, whichever is shorter. The ring fills over the remaining time.
The delay does not change the activation threshold.

On Windows, when a hold opens a hidden regular or favorites panel and
foreground authorization fails, the Helper may send one unused virtual-key
release (`0xFF`) and retry authorization once per activation attempt. It checks
the captured foreground window before sending and again before retrying.
This does not release the held modifier. Keep-focus holds skip this step.

macOS requires Accessibility permission and suspends detection during secure
input. Windows and native X11 also support holds. On Wayland, or when a key
cannot be observed at registration, Helper reports that binding as a conflict
and keeps unrelated shortcuts active.

The shortcut editor opens beside the selected binding. The plus button adds
an alternative and preserves the current bindings, including a fallback
preset. Only system-wide actions offer the Hold tab. Selecting a suggestion
fills the key and duration fields. The duration field accepts positive seconds
with a decimal point or comma. The user confirms the draft before Settings
writes it. On Wayland the editor explains the limitation and disables saving
a hold. Existing holds can still be removed or replaced by a sequence.
The empty panel shows the same configured opening shortcuts and localized
hold labels as Settings. Clearing the bindings hides this hint.

Unmodified Enter confirms a recorded sequence or submits the duration field.
Pressing Enter without a recorded combination leaves the binding unchanged.
Escape dismisses the editor without saving. The row menu in Settings >
Shortcuts provides clear and reset actions.

The tray retains unchanged registrations, releases superseded registrations
and reports failures for individual bindings. A saved preference can differ
from an effective binding. The user can retry registration. On Wayland the Helper calls
the GlobalShortcuts portal asynchronously. A request alone does not establish user approval. The tray
drops its registrations on pause, explicit quit or lightweight retirement.

`desktop.quick_panel_double_tap` independently enables two standalone presses
of Alt, Ctrl or the platform Super key. The setting defaults to off. The tray
samples only the selected modifier and the presence of other keys while this
feature is active. macOS requires Accessibility permission. Windows and native
X11 support the feature. Wayland cannot observe the global modifier gesture.

In single-select mode, a primary click selects a result. A primary double-click
on a history row or image tile applies the selected result once according to
[`desktop.quick_panel_double_click`](local-service-config-contract.md#desktop-shortcut-preferences).

| Value | Action |
| --- | --- |
| `copy` (default) | Copy without sending input. Close on success and stay open on failure. |
| `paste` | Use the same full-format paste as Enter and close the panel. |
| `paste_reopen` | Use the same paste and conditional reopen as Command/Ctrl+Enter. |

Both paste actions use the original captured target and the keyboard path's
permission, focus and clipboard checks. A double-click never captures a new
target. Shift-click still requests plain text. Multi-select and Command/Ctrl+click
take priority over the double-click preference.

`desktop.quick_panel_cache` selects the hidden Quick Panel process policy and
defaults to `"low"`. `"low"` keeps the current behavior: a hidden panel exits
after the 60-second idle window once its view and clipboard obligations are
released. `"hot"` keeps the Quick Panel process and its IPC/runtime bootstrap
resident for fast reopening. Both policies still dismiss the window, cancel
the history view scope, release query and preview caches, clear target identity
and temporary clipboard state, and discard other resources that are no longer
needed after dismissal. Hot caching retains only the smallest process-level
warm state that supports a quick new view and history read. It never keeps the
previous history payload or a captured target in standby.

`desktop.quick_panel_position` selects where the Quick Panel opens on macOS and
Windows. It accepts `"center"`, `"cursor"`, or `"caret"` and defaults to
`"center"`. On macOS, `"center"` uses native window centering. On Windows, it
centers in the work area of the captured window's display, then tries the
pointer's display and the primary display. `"cursor"` opens near the pointer
with an offset and stays inside the display's work area.

`"caret"` takes a fresh sample before creating the panel window, while the external
target still has focus. It places the panel below the text caret, or above it
when space is limited. If the caret is unavailable, it tries a focused compact
input control before falling back to the pointer.

`desktop.quick_panel_flip_above` (boolean, defaults to `true`) reverses the Quick
Panel's vertical layout into bottom-up order whenever `"cursor"` or `"caret"`
placement opens the panel above its anchor due to limited space below: the footer
moves to the top, the search input moves to the bottom closest to the anchor, list
and image-grid rows order from bottom (`⌘1` / `Ctrl+1`) upward, vertical navigation
(`↑`/`↓`, `Ctrl+P`/`N`, `Shift+↑`/`↓`, `PageUp`/`PageDown`) follows the visual
direction, normal preview/action satellites continue tracking the active row, and
panel-aligned satellites (multi-select / Wayland stable mode) align to the bottom
edge (`right-end`).

- macOS uses a bounded Accessibility query of the captured target. It tries
  browser text-marker bounds and native text-range bounds. It can approximate
  a missing insertion rectangle from adjacent character bounds. The query uses
  Accessibility permission and skips protected input. Placement uses macOS
  logical screen points and the selected display's work area.
- Windows follows the active text input in the foreground window. It falls
  back to the pointer after focus leaves the input, including when a document
  retains the old selection. A native caret must belong to the focused window
  and be visible. MSAA `OBJID_CARET` must report a successful location and a
  visible caret. The bounded UI Automation query rejects inactive carets and
  read-only elements. It accepts a selection as an insertion point only for a
  single collapsed range with evidence of editability. A focused, writable
  single-line `Edit` or editable `ComboBox` can supply the control bounds.
  Read-only fields and list-only native combo boxes fall back to the pointer.

Placement probes can read focus identity, control type, range metadata, and
geometry. They do not query input text, control names, or window titles.

## Floating Stack (`desktop.stack`)

The Helper coordinates an in-memory Floating Stack session (`desktopapp/stack`, with native paste in `stackhelper`) for sequential FIFO collection and local-only sequential paste, launched either via the global toggle shortcut (`global.toggleFloatingStack`, default `⌘⌃C` on macOS / `Ctrl+Alt+C` on Windows & Linux) or from Quick Panel multi-select (`Shift+Enter` / "悬浮"). While active, the Helper spawns an ephemeral non-activating overlay process (`--role stack` / `--stack`, `desktopprocess.Stack`) and suppresses Action Cue via multi-reason suppression (`floating_stack`).

- **Display mode (`desktop.stack.display_mode`)**: accepts `"cursor"` (default) or `"cue"`. `"cursor"` renders a click-through 3-card stacked deck with a perched pixel cat following the pointer (bottom-right offset) when cursor tracking and session shortcuts are available, falling back automatically to the pinned bottom capsule bar (3-tier Cue layout) when unavailable (e.g. Wayland). `"cue"` always pins the bottom capsule bar for keyboard-only workflows. Configurable in `Settings > Quick Panel > Floating Stack` and toggled live via Quick Panel multi-select's `⌘K` action menu (`toggle_stack_mode`).
- **Temporary session shortcuts (`stack.*`)**: configurable under `Settings > Shortcuts > Floating Stack` with multiple bindings per action (`stack.prev` defaults to `Shift+←` / `Shift+↑`, `stack.next` defaults to `Shift+→` / `Shift+↓`, `stack.paste` defaults to `⌘⌃⇧V` / `Ctrl+Alt+Shift+V`, `stack.exit` defaults to `Esc`). Navigation shortcuts (`stack.prev` / `stack.next`) are registered only while a session is active and at least 2 items are queued, and all temporary session shortcuts unregister immediately when the session ends.
- **Temporary system paste-key interception (`desktop.stack.intercept_paste`)**: defaults to `true` on macOS and Windows. While the stack queue is non-empty, the Helper arms a temporary low-level paste-key interceptor (`CGEventTap` on macOS, `WH_KEYBOARD_LL` on Windows) so `⌘V` / `Ctrl+V` dispatches `PasteCurrent` directly (`DirectPaster.PasteDirect`) without requiring the user to release modifiers; emptying the queue, exiting the session, or disabling the setting immediately disarms the hook and restores native system paste. When disabled or unsupported (Linux), only the dedicated session paste shortcut (`⌘⌃⇧V` / `Ctrl+Alt+Shift+V`) or the bottom bar Paste button is used.
- **Orphan prevention**: the `--stack` process runs a 1-second watchdog against the Helper IPC endpoint and exits cleanly if the Helper terminates or drops the session.

The quick-panel process registers no global shortcuts and acquires no background observer adapter session. It opts in on demand and uses the native adapter in `unicd` for tracked writes and clipboard checks. On Linux sessions where the daemon cannot enable the adapter, explicit copy can still use the local Desktop board under `unicd`'s bounded application protocol. The panel checks its local write mark if it used that path.

In normal mode, the ready Helper prewarms the panel after a new local clipboard copy. It uses the adapter's content-free copy event. It starts one windowless panel for the profile and renews the 60-second idle window when more copies arrive. The Helper does not prewarm at startup. Prewarming never captures a paste target or opens a window. Opening telemetry classifies the activation as warm when it finds the same panel ready before activation. An opening that starts or joins a process still starting is cold. Activation can join an in-progress start or start a new panel on demand through the Helper or the standalone entry. Each opening starts a view scope and the first history read while the main window is created. The search field accepts input while history loads. The preview flyout is created when a preview or action menu needs it.

Search suggestions use a nonfocusable flyout created on demand. The main panel and flyout reuse one candidate list while the query, selection, filters, language, and service metadata stay the same. Changing the highlighted suggestion only redraws the content when the flyout geometry and visibility stay the same.

Dismissal destroys the history window and its flyouts without clearing the system clipboard, cancels the history view scope, and drops its caches and view timers. Activation and completed dismissal renew the idle window in low-occupancy mode. At expiry the low-occupancy panel exits once its view and any pending paste are released. A hot-cache panel skips only this final process retirement and remains ready to create a new view. A new activation that reaches a retiring role waits for the role lock and retries. The daemon owns native clipboard data lifetime for adapter writes. A Linux local write keeps the windowless panel available while its clipboard provider or a managed file hold is still active. Once those obligations end, an expired low-occupancy panel exits without starting a new idle window. When such a local write holds managed files (`has_files: true`), the panel attaches event-driven ownership/change monitoring (`OnRelease` and `OnChanged` without background polling timers) and calls `/v1/desktop/panel-apply/release` once the clipboard no longer holds those file paths or on process exit; standby without held files retains zero clipboard listeners. The service can also reconcile an unreleased file hold on a later adapter observation. A pending paste retains the view only through its focus checks and optional guarded reopen. The next explicit activation starts a new view scope and reads fresh history. Search, filter and zoom may survive in process memory; each new opening resets selection to the first result. History payloads and target identity are released from the standby state in both policies.

Normal GUI close retains the tray. Lightweight close and lightweight login
keep only unicd. Manual activation reopens the GUI.

## Platforms and privacy

macOS uses NSWorkspace/NSRunningApplication target identity, Accessibility permission and process-directed CoreGraphics paste input. Windows uses HWND/PID/process creation identity and foreground-checked SendInput. X11 uses the current client window and XTest with foreground checks. Wayland supports automatic paste through sanctioned compositor-managed focus return plus pure-Go input injection without external CLI helpers or root/uinput access: when the Wayland compositor advertises `zwp_virtual_keyboard_manager_v1` + `wl_seat` (such as Niri, Hyprland, Sway, River, Labwc), the panel injects `Ctrl+V` via `zwp_virtual_keyboard_v1`; otherwise, when the session bus exposes `org.freedesktop.portal.RemoteDesktop` with keyboard device support (such as GNOME and KDE Plasma), the panel requests user-consented keyboard input through the portal and stores its opaque `restore_token` (0600, profile-scoped) for subsequent launches. When neither Wayland mechanism is available, or the user declines portal consent, or the panel was opened from `unic` itself, automatic paste falls back cleanly to Copy (including windowless selection serving after dismissal without a clipboard manager) without bypassing desktop security policy.

Never log target names, IDs, window titles, clipboard material, portal restore tokens, or raw native errors. No paste-success analytics is added. Native calls stay behind one Desktop-owned module. Reuse purego/x/sys, godbus/dbus, and mygo. X11 adds github.com/jezek/xgb v1.3.1 to use checked protocol errors and XTest instead of process-global Xlib error handlers or external command-line programs.

## Failure scenarios specified before runtime code

Shortcut conflict/replacement/disable/retry/quit; invalid `--quick-panel` flag/positional combinations; missing/unreachable/mismatched-profile/retiring/`cli-temporary` service rejected without implicit launch; uninitialized/incomplete-setup/pending-migration/paused-tray admission rejected read-only; concurrent and repeated `--quick-panel` convergence without hiding visible panel or overwriting target; standalone panel opening main window/settings without tray; macOS on-demand daemon opt-in without pre-existing clipboard broadcast; Windows/Linux standalone panel copy (text, image, file, plain paste) with and without background observer; zero duplicate write or capture/sync echo alongside tray; tray exit preserving standalone panel over borrowed standalone `unicd`; windowless selection serving after dismissal; managed file lease retention and release upon external clipboard replacement; interrupted/timed-out/stale-generation write completion rejected with zero paste injection and zero replay; external target captured before panel focus; self target rejected; Copy with no target; exact multi-format apply; plain paste removes rich format; missing adapter; duplicate Enter; cancellation during slow apply; session superseded; target exit/reuse; permission denied; held modifier timeout; delayed activation; user focus change; clipboard changed after apply; injected-input failure; keep-open target preservation; external blur without focus theft; Wayland unsupported auto-paste with successful Copy; no renderer or OS clipboard in process fixtures.

Process receipts must bind source and production-service binary hashes, exact directory-clipboard bytes and ordered platform-fixture events. Native OS acceptance remains separate.

## Native references

- [Apple Accessibility trust](https://developer.apple.com/documentation/applicationservices/1460720-axisprocesstrusted) and [CoreGraphics event dispatch](https://developer.apple.com/documentation/coregraphics/cgevent).
- [Windows foreground activation](https://learn.microsoft.com/en-us/windows/win32/api/winuser/nf-winuser-setforegroundwindow) and [SendInput](https://learn.microsoft.com/en-us/windows/win32/api/winuser/nf-winuser-sendinput).
- [Windows system-wide shortcut registration](https://learn.microsoft.com/en-us/windows/win32/api/winuser/nf-winuser-registerhotkey) and [low-level keyboard hooks](https://learn.microsoft.com/en-us/windows/win32/winmsg/lowlevelkeyboardproc).
- [XTest protocol](https://www.x.org/docs/Xext/xtest.pdf) and [XGB XTest bindings](https://pkg.go.dev/github.com/jezek/xgb/xtest).

Focus/clipboard verification immediately precedes input dispatch. The operating system offers no atomic focus-and-paste transaction. The keep-open interval reduces queue/focus interference; it does not acknowledge content insertion. Verify actual receiving applications and keyboard layouts through native acceptance.
