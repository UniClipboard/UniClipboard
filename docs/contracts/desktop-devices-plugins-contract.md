# Desktop devices and plugins contract

> [Desktop runtime](../architecture/desktop-runtime.md#workspace-lifetimes) owns each visit. Use only the private service API.
> Pairing by code always requires explicit approval. Never log addresses, tickets, credentials or clipboard content.
> The host controls authorization and plugin lifetime. Providers own their credentials and protocol.

| Task | Rules |
|---|---|
| `Setup required`, `live_start`, Go instance restart | [External sync instances](#external-sync-instances) · [Start and stop API](local-service-plugins-contract.md#marketplace-and-installation-lifecycle) |
| Device map, channels, invitations | [Devices](#device-management) · [Scoped LAN review](#scoped-lan-review) |
| Tailcat, classification, security | [Built-in plugins](#built-in-plugin-management) |
| Operations, manifests, settings | [External plugins](#external-plugin-settings) |
| History, `Placements`, `PostActions` | [Action menus](#history-action-menus) · [Share Actions](#external-share-actions) |
| `/v1/plugins/marketplace`, install, update | [Online marketplace](#online-plugin-marketplace) |

## External sync instances

The Plugins page separates installed programs from configured instances.
Each instance has its own ID. Its detail shows the local runtime state.

| New instance | Default |
|---|---|
| Enabled | No. The user must enable the instance. |
| Inherit credentials | No. Configure credentials separately for each instance. |

Save standard content policies through the revision-checked configuration route.

An enabled external plugin with missing required Schema values stays inactive.
The service and Desktop start with the other plugins. The Plugins page shows
**Setup required** and keeps the settings available.

- An enabled, inactive Go instance with `live_start: true` can start on
  the first successful settings save when the host meets its requirements.
  Other inactive instances wait for the next service start.
- Changing settings on a running Go instance requires a restart. When the
  new configuration loads, the Engine invalidates that instance's old
  bindings and channels before granting access. Other instances keep their
  authorizations.

See [instance ownership](plugin-settings-contract.md#runtime-instance-ownership)
and [explicit start and stop](local-service-plugins-contract.md#marketplace-and-installation-lifecycle).

## Device management

The map, history sidebar and send targets use the [same connection rules](../architecture/identity-and-trust.md#device-connection-refresh).
Map badges describe path switches. Their descriptions also give the
connection state for enabled paths. A failed status read or service recovery
clears cached connection evidence while preserving the device and its grants.
A fresh status reply can restore the online indicator.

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
badge when the user changes a map illustration. Remote rows and map cards
show a short status below the name and a connection dot at the lower right
of the image. The sidebar keeps device category at the lower left. Search
and accessible descriptions retain the operating system. The header combines type,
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
**Reconnect** is available in device settings and at the top right of a paired device card with an authorized path at normal zoom. Both controls immediately request a restart of the selected device’s direct connections without a confirmation dialog. Active transfers may stop. Pairing and sync settings remain unchanged. Connection checks remain separate.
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

The History list detail pane and grid drawer hide the delivery card when the sync state is empty or `not_requested` and there are no live or stored targets. Target details take precedence over the aggregate state and show progress, failures and eligible retry actions. For other states without targets, the card shows stored backend outcomes or the overall sync state. Details start collapsed and preserve the user's expansion choice when history or preview updates refresh the same entry. See [delivery status and disclosure](../architecture/overview.md#live-desktop-composition).

The Device Management toolbar offers **Refresh Status** for all devices. The selected device offers **Check Connection** where it supports that operation. A binding can show the connection state, transport category, measured round-trip time and last check time when the backend supplies them. On macOS, the active tray also notifies the service when the system wakes. See [device connection refresh](../architecture/identity-and-trust.md#device-connection-refresh).

`make desktop-e2e CASE=external-sync-workflow` drives the real mygo composition, production service and real external Go fixture processes. It seeds only the verified fixture installation; installation itself is covered by the real CLI GitHub-fixture workflow. It creates/enables a runtime instance through UI, restarts, changes policy, approves a cross-instance pair and checks exact bidirectional text plus per-instance results. Its recording is native application content, not OS clipboard, cross-application paste or user visual approval. See the [workflow receipt](../exec/sync-plugin-workflow.md).

### Scoped LAN review

Label the built-in paths “Local network direct sync” and “Cross-network sync” by capability. Keep backend identifiers out of user-facing labels. Cross-network sync can also work on the same network.

In device details and the pairing task, render the scoped request from the same pending snapshot as the action callbacks. Show the selected device, path choices, and a fingerprint for a new identity. Keep verification guidance on the individual request. For trusted peers, explain the LAN request and show that existing Tailcat access is preserved only when its binding is authorized. When both paths are pending, default the selection to both with one primary confirmation action, show the active selection alongside a compact change menu for choosing both or either single path, and keep rejection visible at lower visual weight. Opening, changing, or dismissing the menu submits no decision; only clicking the confirmation action submits the selected scope. Distinguish submission, rejection and cancellation. After a vote, show waiting and allow cancellation. Refresh from the service after a decision. Never infer LAN readiness from a pre-existing Tailcat connection or turn cancellation into device removal.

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

Content classification provides an independent switch for each default regular expression, including File path. Its Automatic tags section contains the default email address rule and the opt-in JSON, table text, IPv6 and date rules. Users can add, edit and delete custom rules that pair a pattern with a target tag. The form validates the draft before saving it through the same revision-checked configuration API. A valid save that changes the active rules appears in the service restart notice. See [classifier settings](plugin-contract.md#built-in-content-classification).

The built-in settings are host forms. See the [execution receipt](../exec/desktop-builtin-plugin-settings.md) for built-in management evidence.

Sensitive Content Guard invalidates pending row edits and deletions when
the rule draft reloads or a rule is added or removed. A stale action must
leave the current rules, validation error and unsaved state unchanged.

## External plugin settings

Desktop shows a declared operation only when the selected instance lists it
in `describe`, even if there is no settings form or a channel already exists.
A channel operation may invite another device without proposing a new local
channel. Opening the detail, changing instances, restarting the service or
finishing an operation refreshes availability. Desktop discards superseded
responses and hides pending operations. A failed lookup offers Retry.

Desktop checks availability again when the user selects an operation. If the instance has withdrawn it, Desktop refreshes the list without sending `start` or reporting a failure. Request and execution errors still produce feedback.

Each operation opens a host-rendered dialog over the mounted settings form.
Select Continue to acknowledge the displayed content. Desktop encodes QR
data in memory and renders plain text. Refresh retires the previous dialog
before starting another run. Close requests cancellation. Terminal results
close the dialog and reload its settings.

The Plugins workspace shows a single restart notice when plugin configuration
or the selected external plugin's settings require a restart.

The Plugins sidebar lists installed external plugins discovered by the service.
It shows the instance ID alongside the name for additional runtime instances.
An external plugin detail page shows enablement, pending restart and any form
defined by its manifest. The mygo renderer uses the same portable Schema as the
service. Password fields show presence and allow replacement or clearing.
Save writes to the [selected instance](plugin-settings-contract.md#4-runtime-configuration)
with its own settings revision. On HTTP 409, Desktop asks the user to refresh
and try again. The [global settings writer](desktop-settings-contract.md#configuration-writes)
has a separate recovery path. After a successful update,
Desktop reloads the selected instance's Schema and revision if that instance
uses the updated implementation. The service hot-replaces running Lua settings.
For Go instances, follow the [activation rules](#external-sync-instances).

The detail and list names come from the manifest's text for the current UI language, then the localized marketplace entry, then the plugin ID; the subtitle never repeats the ID. Marketplace cards and details resolve each `i18n` field for the current UI language and retain the default text for missing fields. Schema `title`, `description`, `group` and `option_labels` resolve the same way through `x-unic-ui.i18n` (see [plugin contract](plugin-contract.md#展示文本与多语言)). Top-level schema fields carry the same inset as a settings row, the instance-creation control is a settings row, and the sync policy caption is the group footer.

Desktop renders ordered management groups and actions from the installed manifest. The selected instance supplies available operations. The native dialog renders numeric forms, one-use reveals, waiting and confirmation steps. Only active waiting or polling steps trigger reads. A channel candidate requires a separate host-owned registration prompt. Channel names and pause state come from Devices. Closing the operation cancels outstanding work and clears the dialog. See the [management profile](plugin-rpc-contract.md#management-profile).

## History Action menus

Desktop filters plugin Actions by both `Accepts` and `Placements` and shows
the bundled icon and plugin name for each match.

| Entry point | Placement |
|---|---|
| Detail ActionDock `...` menu | `history.actionbar_more` and legacy `history.toolbar`, deduplicated by key. There are no duplicate buttons at the top of the item. |
| List or grid context menu | `history.context_menu` at the top level. |
| “动作” submenu | `history.item_menu` only for a single selection with matching Actions. |

For `export_file` effects such as `builtin.export/export_image`, Desktop
opens a native save dialog with format filters, streams the original history
part atomically to the chosen path and offers “Show in Finder” or “Show in
Folder” in the completion toast.

| `PostActions` value | Desktop behavior |
|---|---|
| `copy` | Apply through the active clipboard adapter. Failure leaves the committed result in history. |
| `notify` | Show a window-level status toast with cancellation while running. |
| `present` | Open a BoardUI result dialog with copy, view-item and explicit HTTP(S) open-link controls. For non-loopback HTTP(S) URLs within scannable length bounds, generate a QR code locally and expand it by default. |
| `select` | Focus the new history item. |
| `none` | Commit silently to history. |

## External share Actions

Go share Actions may declare text, image and file inputs. Their result remains a new text history
item and uses the existing explicit apply path. Desktop opts into cancelling
admitted Action work with the caller context. CLI allows the five-minute Action
budget plus transport margin. Provider upload behavior remains outside the
Desktop composition. See the [Action contract](clipboard-action-contract.md).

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
incompatible plugins. See [host requirements](plugin-contract.md#host-version-requirements).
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
[icon](plugin-contract.md#display-icon) before installation.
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
