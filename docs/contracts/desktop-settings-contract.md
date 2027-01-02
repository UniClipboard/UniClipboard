# Desktop settings and diagnostics contract

> [Desktop runtime](../architecture/desktop-runtime.md#workspace-lifetimes) owns each visit. Reject stale results after navigation.
> Use the [private service API](local-service-contract.md#scope) and revision-checked writes. Never launch `unic`.
> Keep credentials, clipboard content and device addresses out of diagnostics. Sharing a report requires explicit confirmation.

| Task | Rules |
|---|---|
| Shortcuts, Cloud, Relay and preferences | [Settings](#settings) · [Configuration writes](#configuration-writes) · [Saved configuration and revisions](#saved-configuration-and-revisions) |
| History retention and cache budget | [Cleanup](#cleanup-settings-interface) |
| `desktop.update_channel`, About | [Native updates](#native-application-updates) |
| `audit.enabled`, performance and export | [Audit Log](#audit-log) · [Workspace](#audit-workspace) · [Engine audit](local-audit-contract.md#local-audit) |
| `telemetry.enabled`, local logs, support | [Client diagnostics](#client-diagnostics) · [Support reports](observability-contract.md#desktop-support-reports) |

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
[pending rotation](hybrid-relay-contract.md#cloud-session-recovery)
in that private session file. Switching to a custom server clears managed
device credentials while preserving any updated account tokens.
When reusing a standalone daemon, follow the
[shared profile rollout](release-contract.md#joint-cli-and-desktop-delivery).
An older daemon can lose the pending operation even under the profile lock.
The Cloud session guards concurrent operations
immediately. The view delays the busy indicator by 120 ms.

When Cloud sign-out leaves official Relay without a fallback key, the service
saves Relay as disabled and notifies the Engine. A temporary credential hold
keeps Relay configured. The Engine withdraws the mailbox route from compatible
peers only after Relay is disabled. See the [clipboard pipeline](../architecture/pipeline.md#current-behavior).

The Cloud and Sync pages show official monthly relay usage for a signed-in
account. The service projects its effective relay mode through the
[local configuration API](local-service-config-contract.md#hybrid-relay-host-status-projection).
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

**Share report** opens the [report sheet](../../app/desktop/internal/desktopui/reportui/panel.go)
from this page or the startup failure screen. Each upload requires confirmation
of a filtered snapshot. The local ZIP stays on the device. The
[Desktop report client](../../app/desktop/internal/desktopapp/reports)
prepares a local summary on demand, sends only the confirmed snapshot and
keeps private per-operation state for receipt checks and deletion. Opening
the sheet with prior receipts shows the most recent operation. **New report**
prepares a fresh snapshot. The [owner protocol](observability-contract.md#desktop-support-reports)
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
| `desktop.download_proxy` | `"auto"` | Settings → General → Network. [Network proxy](local-service-config-contract.md#network-proxy) for the marketplace, plugin installation, built-in updater and diagnostic reports. Clear and save to restore automatic routing. |
| `plugins.mirror_url` | `https://plugins.uniclipboard.app` | HTTPS mirror for the marketplace catalog and plugin downloads, with automatic GitHub fallback. An explicit empty value selects direct GitHub. Applies without restart. |

When automatic cleanup is off, Desktop retains the saved age, item-count and excluded-tag rules but disables their controls. The application storage limit remains editable. Reenabling cleanup makes the retained rules editable again.

The existing size parser uses powers of 1024: 100 MB is 104857600 bytes.
A file-size limit governs transfer, not local reference import or local history.
Protocol hard limits still govern content import.
No setting changes sync frequency. No setting creates metadata-only transfers or on-demand downloads.
The existing backend automatic-size filter remains a separate backend policy.

## Configuration writes

Neither editor automatically replays a write after an HTTP 409 conflict.

| Editor | PUT path | Revision | Recovery |
|---|---|---|---|
| [Global settings](../../app/desktop/internal/desktopapp/settings/session.go) | `/v1/config` | Hash of the reviewed configuration file | Read the current configuration on conflict or uncertain response. If that read fails, block edits until authoritative metadata arrives. |
| [Plugin instance form](desktop-devices-plugins-contract.md#external-plugin-settings) | `/v1/plugins/{id}/settings` | Last settings revision of the selected instance | [Show a conflict message](../../app/desktop/internal/desktopui/internal/plugins/session.go) asking the user to refresh and retry. |

Each Desktop window owns one settings session. Appearance, sort, panel,
shortcut, backup, tag color and host plugin configuration changes share a
serialized writer. The session applies the pending edit to a display
snapshot. It rejects reentry and checks the reviewed revision or plugin
draft before submission. A queue rejection clears only that edit.
Quick Panel shows the latest stack mode while a write is pending. It saves
a remaining change only after the previous write succeeds. Rejection or
reconnection clears that intent.

The global writer accepts the returned revision before it admits another
edit. A saved configuration with an application error retains its revision
and restart notice. It does not start a dependent history write. A late
result cannot replace newer state.

The [device session](../../app/desktop/internal/desktopapp/devices/session.go) owns discovery, invitations, channel and binding edits. Each action uses a captured request and a completion tied to its service generation. The UI owns input fields, modal selection, QR bitmaps and the visible busy delay. See [identity and trust](../architecture/identity-and-trust.md) for approval requirements.

## Saved configuration and revisions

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
for each [diagnostic report request](../architecture/observability.md#desktop-support-reports),
including when the service fails to start.
See [headless architecture](../architecture/headless.md#desktop-startup-settings) for desktop ownership, actual login status and platform limits.
An external editor does not share the daemon write mutex; a later external save remains authoritative through the file watcher.

Desktop tag color overrides use the same configuration API and CAS behavior. `desktop.tag_colors` holds at most 4096 SHA-256 tag-ID keys and palette or `#rrggbb` values. The desktop resolves them into its shared tag registry on refresh and reopen. The service stores and validates presentation values without depending on the UI Kit. See [tag controls and colors](../architecture/overview.md#tag-controls-and-colors).

## Cleanup settings interface

The desktop Settings tab reads `GET /v1/config` and `GET /v1/history/tags`.
The tag endpoint returns the persisted tag-name list, including unassociated imported tags.
It contains no content or file references.
Settings save through the existing revision-checked `PUT /v1/config` path.
The page provides the unified switch, retention time, count limit, excluded-tag checkboxes, and application storage limit.
Configured values outside the preset lists remain selectable. The storage limit remains editable when cleanup is off.
Explicit clipboard writes release a replaced file lease after importing the new snapshot; otherwise rebasing would hide that release from polling.
Native visual acceptance remains separate from CLI acceptance.

## Native application updates

Desktop registers an update-capable direct installation or standalone Windows portable archive with the profile's unicd. The service owns the background schedule, manual feed requests, release selection, and existing preferences in `updater.json`. Desktop verifies the signed update manifest returned by unicd before accepting the selected archive. The [release architecture](../architecture/releases.md) describes source selection and verified downloads. The background schedule continues while the registered service runs in lightweight mode. Settings > About and the tray menu open the same independent Update role for a manual check. The tray forwards actions and reads service status for About. The [local service contract](local-service-contract.md#desktop-updates) lists the service endpoints.

Each profile has at most one Update role and one native update window. The window reuses its instance across repeated check requests and main-window close or reopen. Windows requests normal Z-order placement above the active main window while preserving its keyboard focus on a background offer. The Update role presents release notes, manages installation through the mygo updater SDK, and relaunches the Desktop launcher. After verification of the full archive or the signed patch and its identity index, it asks for restart permission. It retires Desktop views and any tray-owned service once per approved installation. A fallback after reconstruction failure reuses that approval only within the same installation attempt.

The Update window measures downloads against the signed size of the active patch or full archive. The bar counts bytes retained in the staging file, excludes mirror probes and resets when a prefix is discarded. Reaching 100% indicates transfer completion only. Verification still gates the restart prompt. A full download after approval keeps installation controls locked.

Desktop packaging includes the `mygo_updates` build tag when the package has an update key. The SDK checks the installed build at `App.Run`. It retains the previous version until the first successful start. If that start exits abnormally before confirmation, a subsequent start restores the previous version and records the failed build in the profile. This check cannot detect failures that occur before the SDK starts. The profile installation lock blocks a new tray or lightweight service startup during installation. On macOS the Update role holds the lock until quit, when the SDK helper takes over the bundle replacement.

`desktop.update_channel` defaults to `stable` and applies on the next check. Switching About to `alpha` requires explicit confirmation before saving the preference and checking. Package-manager installations and portable archives on other platforms route About's update check to their package-manager or release-page instructions. The [release architecture](release-desktop-contract.md#native-application-updates) defines signed identity verification and deployment prerequisites.

The About view loads the public sponsor feed on demand and hides the sponsors section when empty or offline. Both sponsorship actions open the [official sponsorship page](https://www.uniclipboard.app/sponsor). The footer links to the [privacy policy](https://www.uniclipboard.app/privacy) and [terms of service](https://www.uniclipboard.app/terms).

## Audit Log

Settings → Diagnostics & Privacy exposes Local audit and performance statistics.
It saves `audit.enabled` through the profile configuration API. The default is off.
The live view creates the workspace on enable. On disable it cancels outstanding
requests, drops cached results and removes the workspace and shortcut. A user
viewing Audit Log returns to History. Late replies cannot update a new workspace.
Resident roles follow profile changes. Helper notifies running standalone Cue and Stack
instances to reread the same setting. Disabled roles stop PID lease renewal.
For query shutdown, retention and the next sampling run, see
[Engine audit lifecycle](local-audit-contract.md#local-audit).
Remote resource telemetry has its own switches.

## Audit workspace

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
reloads the service snapshot. See the [local audit API](local-audit-contract.md#local-audit-log).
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
See the [performance API](local-audit-contract.md#local-audit-performance).

## Client diagnostics

The host creates diagnostics before Engine construction and injects its logger and fixed-field callback.
Local logs are asynchronous and bounded under the profile directory. Remote logs, metrics, sampled traces and PostHog events default enabled. In `config.toml`, `telemetry.enabled` controls automatic uploads. Each signal also has its own switch under `telemetry` (`logs.enabled`, `metrics.enabled`, `traces.enabled`, `analytics.enabled`). Switch changes hot reload. Endpoint changes require restart. A build without release deployment metadata reports degraded uploads and keeps the service usable.
`unic dev logs level` queries the independent local/remote thresholds. A temporary override uses `--for` and `--target`.
`unic dev diagnostics telemetry` reports signal state, losses, and pending endpoint restart without disclosing the endpoint or credentials.
See the [observability architecture](../architecture/observability.md) and [contract](observability-contract.md) for the execution points, strict socket DTOs, privacy, and cancellation barrier.
