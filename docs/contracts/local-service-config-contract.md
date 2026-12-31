# Local service configuration and CLI initialization contract

> **Parent contract**: [Local service and desktop adapter contract](local-service-contract.md).
> **Inherited global invariants**: All routes run over the owner-only private Unix socket (`local-service-contract.md#scope`, protocol version 1); Desktop runtime code must never invoke `unic` (`local-service-contract.md#desktop-runtime-dependencies`); `GET /v1/events` is a best-effort 32-event lossy SSE stream with no replay, so clients reconcile authoritative state (`local-service-contract.md#local-event-delivery`); offline log export (`unic dev logs export`) and `help` remain available before CLI initialization (`local-service-contract.md#offline-log-archive`).

## Explicit history search reads

The shared client exposes three POST routes through the service-owned Engine:

| Route | Request | Response |
| --- | --- | --- |
| `/v1/history/search` | `HistorySearchRequest` | Service history metadata plus bounded preview text/highlights, next cursor, collection revision and evaluation time |
| `/v1/history/search/candidates` | `HistorySearchCandidatesRequest` | A bounded tag/source/extension catalogue page and next cursor |
| `/v1/history/search/counts` | `HistorySearchCountsRequest` | Exact counts for at most 32 complete queries, one collection revision and one evaluation time |

Bodies are limited to 1 MiB and reject unknown fields or trailing JSON.
Each route admits at most four concurrent requests. The Store owns one separate read-only connection to the same WAL database; Engine deadlines include waiting for that connection.
Request text is never put in URLs, errors, logs, events or telemetry.
Search pages contain only explicit bounded previews, not image bytes, host references or absolute paths.
New search revisions serialize as decimal strings. Counts are JSON numbers in request order.
Exact semantics and errors are in the [history search contract](history-search-contract.md).

### Desktop Drop

`desktop.drop.enabled` defaults to true. `disable_shake` and `disable_hold`
default to false and independently suppress their triggers. The optional
`shake_strength` is `light`, `medium` (default), or `strong`. It changes the
required travel distance and is preserved while shaking is disabled. With both
suppressed, Settings can still open Drop when enabled. The saved `key`
(`alt`, `ctrl`, or `shift`, default `alt`) and `hold_ms` (500, 750, 1000,
or 1500, default 500) remain valid and unchanged while hidden. Unsupported
sessions preserve these preferences.

### Desktop shortcut preferences

The revision-checked configuration accepts `desktop.shortcuts`, a mapping
from supported action IDs to arrays of up to eight alternatives. Each alternative
is a one- or two-step binding. System-wide actions also accept a single-key
hold such as `hold:alt:2s`. Empty arrays disable an action. Omitted entries
select defaults. The existing
`desktop.quick_panel_shortcut` preference remains the preset fallback for panel
activation. `desktop.quick_panel_double_tap` accepts an empty string (off),
`alt`, `control`, or `meta`. Validation rejects ambiguous bindings and retains
the previous revision on rejected saves. The service persists preferences.
The Desktop tray owns system-wide registration, retry and effective status.
No target identity or OS input command enters service DTOs. See the
[Desktop quick-panel contract](desktop-quick-panel-contract.md).

`desktop.quick_panel_copy_only` defaults to false. When enabled, Quick Panel copies numbered selections, Enter actions, double-clicks and merged results without preparing or sending a paste shortcut. The saved double-click preference resumes when the switch is off. Floating Stack is independent.
Settings and CLI saves publish the active preference before reporting success.
Direct file edits take effect only after a successful service reload.
Before starting an older service that does not recognize this setting, remove
`quick_panel_copy_only` from `[desktop]` in `config.toml`.
An explicit `false` still fails strict parsing on those versions.

`desktop.quick_panel_layout` selects the keymap for the next Quick Panel
opening. Omitted, empty and `"default"` use the platform defaults and the
existing `desktop.shortcuts` panel entries. Global, Stack and main-window
bindings remain in that map for all layouts. `"vim"` opts into modal input.
The optional `desktop.quick_panel_layouts` table stores only differences.
For example:

```toml
[desktop]
quick_panel_layout = "my-vim"

[desktop.quick_panel_layouts.my-vim]
extends = "vim"
name = "My Vim"

[desktop.quick_panel_layouts.my-vim.modes.normal]
"quickPanel.copy" = ["y y"]
"quickPanel.delete" = []

[desktop.quick_panel_layouts.my-vim.modes.insert]
"quickPanel.next" = ["ctrl+j", "arrowdown"]
```

Each custom ID requires a single built-in base (`default` or `vim`).
The optional name is for display. The built-in `vim` table accepts mode
overrides without an extends field. No table may redefine `default`.
Custom layouts inherit the original base bindings independently of edits
to other layouts. A default-derived layout has one mode named `default`.
Vim uses `normal`, `insert`, and `visual`. Each action array replaces all
alternatives for that mode, with the same length, sequence and disable
rules as shortcuts. Unknown layouts, modes, unsupported actions and
overlapping bindings within a mode or with global keys fail validation.
All saved layouts are validated, including inactive ones. Modes may reuse keys. The same fields are available in the revision-checked
configuration API.

`desktop.quick_panel_double_click` is an optional Desktop preference in TOML
and the `/v1/config` response. It accepts `"copy"`, `"paste"` and
`"paste_reopen"`. An omitted or empty value selects `"copy"`. An unknown value
rejects the save and preserves the current revision. The service stores the
choice without a restart. Only Desktop handles the pointer action.

`desktop.quick_panel_cache` accepts `"low"` or `"hot"` and defaults to
`"low"`. It controls whether the hidden Quick Panel process retires after its
idle window or keeps its process-level runtime warm. The setting does not
retain hidden windows, history payloads, preview caches, captured target
identity or temporary clipboard state.

<a id="download-proxy"></a>

## Network proxy

The revision-checked `/v1/config` accepts `desktop.download_proxy` as one
profile-local string. The default is `"auto"`. An omitted or empty value
also selects automatic routing. Desktop saves `"auto"` when the field is
cleared. The setting is excluded from portable settings backups.

- On Windows, automatic mode uses WinHTTP to read the current user's
  proxy settings. Loopback stays local. A configured PAC script receives
  only the destination origin. Without a PAC URL or static proxy, enabled
  automatic detection uses Windows discovery. Bypass patterns match the
  hostname. The client uses the first applicable proxy entry. An explicit
  direct result stays direct. If Windows has no proxy configuration, the
  ordinary HTTP environment applies.
- For Desktop updates on macOS and Linux, automatic mode asks CFNetwork
  or the default GIO proxy resolver for the destination origin only. Keep
  loopback local and honor explicit direct results. Use the HTTP environment
  when no system route is configured or the resolver is unavailable.
  Marketplace refreshes, plugin downloads and diagnostic reports on these
  platforms keep using the HTTP environment in automatic mode.
- A manual URL selects `http://host:port` or `socks5://host:port`. Specify
  a port from 1 to 65535. The URL is limited to 512 bytes. Reject user
  information, paths other than a root slash, queries and fragments.
  Reject invalid saves without changing the previous revision. Never echo
  invalid input in diagnostics.
- Saving takes effect without restarting. Each new marketplace refresh,
  installation, feed request, download or diagnostic report request reads
  the current setting. A manual update check can reuse a matching scheduled
  check already in flight. Retries within one download keep its proxy.
  A user-initiated report retry reads the setting again.
  Manual proxy selection ignores environment exclusions such as `NO_PROXY`
  and never falls back to a direct connection.
  Existing cache and installed content remain available.

The setting covers [plugin downloads](local-service-plugins-contract.md#marketplace-and-installation-lifecycle),
[Desktop updates](local-service-contract.md#desktop-updates) and
[Desktop diagnostic reports](observability-contract.md#desktop-support-reports).
Pairing, sync, LAN Direct, Relay, telemetry, plugin execution and external
package managers remain independent. No proxy value is added to a pairing or sync message.

## Desktop language configuration

The existing configuration response and TOML save API include `desktop.language`.
Accepted values are `zh-CN`, `en`, `ja`, `pt-BR`, `ru`, `de`, and the empty string (OS language).
Missing configuration defaults to the empty string. Desktop uses a nonempty configured code directly.
When the value is empty, Desktop walks the OS preferred language list in order and uses the first matching supported language.
A nonempty preferred list with no supported match falls back to `en`; an empty preferred list falls back to `zh-CN`.
Unknown nonempty codes reject the whole configuration and preserve the previous valid state.
The field is host-only and does not change Engine settings, protocol version, device identity or sync payloads.
Saving uses the existing revision check. Desktop consumes the saved state through normal refresh and does not request a restart for this field.

## Directory extension

Directory selection references, preparation, manifests, file-policy grouping, bounds, and acceptance follow the [directory content contract](directory-contract.md). The 0024 execution receipt distinguishes specified behavior from verified implementation.

### Directory submission and cancellation

Exactly one of `snapshot` and `history_id` supplies content. A history source reference is prepared afresh; an immutable snapshot retains its stored bytes. `async=true` returns admission without waiting for preparation. Poll the existing submission endpoint for `phase` and `stage` (`scanning`, `preparing`, `processing`, `sending`, `complete`, or `failed`). Network completion still comes from the operation endpoint. Stages do not expose paths or filenames.

`history_id` with a nonempty `device_ids` selection uses Engine `SendHistory`.
The committed result and its send operation retain the source history ID.
The request does not create a history item or rerun captured processors.

`DELETE /v1/submissions/{request_id}` explicitly cancels a known admitted request, including the interval before Engine admission. Unknown IDs return not_found. Repeated cancellation is safe while the request is retained. Committed history is not rolled back. HTTP disconnection alone keeps the admitted request running. The host uses an independent per-request cancellation context; Engine `CommitRequest.CancelOnContext` opts into that lifetime without changing the default SDK caller-timeout behavior.

The adapter supports explicit leased `tree-paths` and `tree-references` calls. Only the host decodes custom root references. `CopyID` in a local snapshot is an observation marker and never enters peer transport. Tree application rechecks the current clipboard after preparation and before the platform write. Exact tree DTOs and bounds follow the [directory contract](directory-contract.md).

## Source application metadata

Clipboard content and history preserve optional source application identity and cached PNG icons.
See the [source application contract](source-application-contract.md) for capture attribution, resource bounds, and transport semantics.

## Desktop main-window frame preference

`config.desktop.system_window_frame` is a boolean with default `false`. The
revision-checked configuration API, CLI and TOML reload persist the same field.
It is a GUI creation preference, not a service restart requirement. The service
never adds this key to `restart_required`. Desktop captures the saved value when
creating its main window and compares subsequent saves with that window baseline.
Close and reopen GUI to apply a change without restarting tray or service.
Windows, Linux and macOS expose the same preference (labeled `"使用系统原生边框"`). A `true` value uses the OS/window-manager single native title bar and frame buttons. When `false`, Windows places fixed trailing controls inside the shared single-row Unic application toolbar with a minimal unpadded fallback only on pages without that toolbar; Linux uses host-managed controls adapted to the session layout inside the same unified toolbar, with a padded minimal fallback on pages without that toolbar; macOS embeds native traffic lights over the same top toolbar band. This field never adds a graphical dependency to the service.

## Desktop tray icon preference

The configuration API exposes `config.desktop.tray_icon` as `cat` or `glyph`. An omitted TOML key uses `cat`. Revision-checked saves, `unic config set` and direct file reloads use the same enum validation. Invalid values do not replace the previous valid configuration. The service stores the preference and does not render a tray. The tray watches saved configuration while Desktop integration is active and updates its image without requiring restart. Lightweight GUI close removes the tray. `desktop.tray_icon` is not a restart-required key.

## Desktop color mode preference

`config.desktop.color_mode` accepts `system`, `light` or `dark`. An omitted TOML
key uses `system`; other values, including the empty string, reject the complete
configuration. The existing revision-checked save API, CLI and file watcher use
the same validation. Invalid saves preserve the previous valid state. The field
is host-owned, does not change Engine settings and is not restart-required.
Desktop applies the saved value to mygo's shared theme source in each native
role, including startup/setup before the normal history view exists. The
service stores the value without importing or initializing a graphical host.

## Cross-network file and storage configuration

`GET /v1/config` and successful `PUT /v1/config` return the canonical settings
and optional `deprecation_warnings`. Warnings identify old and replacement
keys. They carry no paths or values. Saves use the canonical keys below.

- `sync.cross_network_file_max_bytes` bounds the combined file bytes in a
  cross-network batch. The default and maximum are 100 MiB. An explicit zero
  disables this file path. `sync.lan_direct.enabled` defaults to true and
  controls LAN Direct for ordinary clipboard sends and explicit LAN file
  sends. Each device needs a LAN grant, which can be included in the initial pairing approval. File sends also require permission to send files.
- `sync.transport_policy` (`enabled`, `p2p`, `cloud`, `lan_direct`) configures
  optional developer outbound transport restrictions. Defaults are
  `enabled = false` with all three channels `true`. When `enabled = true`, at
  least one channel must be `true`. Changes apply immediately without a service
  restart and constrain outbound delivery routes only.
- `storage.max_bytes` sets the application-managed budget. It defaults to 4 GiB,
  accepts 1 to 8 GiB and applies without a restart.
- `storage.inbox` specifies an absolute user-managed receive directory.
  An empty value selects the operating system Downloads directory directly.
  A missing or inaccessible Downloads directory produces a file receive error.
  The local API reports the active destination as `resolved_inbox` when
  available. Path edits require a service restart and appear as `storage.inbox`
  in `restart_required`. Completed files survive deletion or expiry of their
  history records and use no managed payload quota.

When no new file limit is present, the service takes the smallest positive
value from the legacy `limits.max_file_bytes`, `limits.max_total_bytes` and
built-in tailcat `sync.auto_file_max_bytes` keys, bounded by 100 MiB.
Legacy zero values leave the limit at its default unless a positive legacy
value is present. For storage, a positive `history.max_bytes` takes precedence
over `file_cache.max_bytes` and is raised to 1 GiB if needed. If only the cache
budget is set and it is below 1 GiB, the new budget is 4 GiB.
The root `inbox` key supplies a fallback when `storage.inbox`
is absent. An oversized saved `sync.relay.max_bytes` is capped at 100 MiB.

## Hybrid relay host status projection

Local HTTP v1 `GET /v1/config` and `PUT /v1/config` responses project
output-only redacted boolean indicators under `config.sync.relay`:
`access_key_set` (true when a persisted `sync.relay.access_key` exists in
`config.toml`) and the optional `env_access_key_set` (true when a non-empty
`UNIC_RELAY_ACCESS_KEY` is present in the running service host process
environment; omitted when false). The service also projects `official_mode`
using its effective relay mode resolver. It includes both true and false
values, even when relay is disabled. A saved custom URL or a host-only custom
`UNIC_RELAY_URL` yields false. The response does not expose the host-only URL
or credential values. Older responses can omit `official_mode`. Desktop then
uses the saved URL to decide whether to show official quota. These indicators
are not TOML settings. A `PUT /v1/config` TOML payload that attempts to set
`sync.relay.env_access_key_set` or `sync.relay.official_mode` returns HTTP 400
and preserves the configuration revision. Omitting `sync.relay.access_key`
in a service-backed `PUT /v1/config` TOML save (`localconfig.Manager.Replace`,
used by Desktop UI, `unic config set`, and `unic config apply`) preserves an
existing persisted key only while the canonicalized `sync.relay.url` remains
unchanged; changing `sync.relay.url` without supplying a new `access_key` clears
the previous key atomically so an old origin's credential cannot be sent to a new
origin, whereas an `apply` file that still carries an `access_key` line sends
it as explicit input. Direct on-disk edits reloaded via `Reload()` bypass
`Replace` and parse the file verbatim, retaining any remaining `access_key`
line. Host `UNIC_RELAY_ACCESS_KEY` fallback stays independent of `config.toml`
URL switches. Newer clients decoding older
service responses where `env_access_key_set` is omitted must default it to `false`
and never infer service fallback credentials from the client's own environment.

## Explicit CLI migration initialization

CLI and Desktop share one initialization decision for the resolved data directory.
Both use `cli-migration.json`. Explicit setup without an import, an explicit
decision to skip migration, or successful verified migration through either
entry point makes the profile ready for both. A pending first import requires
completion or an explicit decision to skip. Starting from the Desktop welcome
screen cannot discard a pending import. An optional import started after
initialization can remain pending while the profile stays initialized. Desktop
pauses its runtime while its migration workflow is open.

An existing `desktop-setup.json` with `complete: true` is evidence of completed
initialization. It grants admission even with a legacy pending import. Reading
that profile keeps the pending record intact. A bare service probe or database
does not establish CLI readiness. Desktop still recognizes its historical
database-only profiles when both receipts are absent.

`help`, per-command `-h`/`--help`, version, `init`, `migrate`, `doctor`, `completion`,
`profile`, `config path`, `daemon status|stop|logs`, and `dev logs export` remain available before initialization.
A blocked command exits **6** before contacting or starting a service, sync, or clipboard
adapter. JSON mode writes an error to stderr with `reason: migration_required`,
`next_command: unic init`, `initialize_command: unic init --json`, and `migrate_command: unic migrate`.
Plain text prints the same actionable instructions. No interactive answer or default consent is inferred.

- `unic init [--name NAME] [--fresh [--discard-pending]] [--json]` is the standard CLI initialization command.
  It validates directory separation, checks default v1 discovery and `UC_PROFILE`, writes
  default `config.toml` if absent (optionally setting `device_name`), probes exclusive offline
  Engine ownership, and publishes `cli-migration.json` (`outcome: no_source`). If a nonempty
  v1 source is detected: in an interactive terminal without `--json` and `--fresh`, `unic init`
  presents a 2-choice prompt (`[1] Import v1 history (recommended)` / `[2] Start fresh without v1 history`)
  to run migration or fresh initialization in one step; in non-interactive or `--json` mode,
  `unic init` refuses with `source_present` and guides the user to `unic migrate` or explicit
  `unic init --fresh` (`outcome: fresh`). A pending v1 import is never bypassed by ordinary
  `--fresh`; `unic init --fresh --discard-pending` (requiring `--fresh`, usage exit 2 alone)
  prompts for `y/N` confirmation in an interactive terminal (or proceeds directly in
  non-interactive/`--json` mode), holds the profile transition lock, probes exclusive offline
  Engine ownership to confirm no service is running, and overwrites `cli-migration.json` with
  `outcome: fresh` and preserves existing history. Repeated `unic init` on an
  initialized profile preserves any pending import unless explicitly discarded.
- `unic migrate [--source DIR] [--target DIR] [--service NAME] [--dry-run] [--passphrase-stdin] [--json]`
  uses the remembered pending source when available and `--source` is omitted.
  Desktop opens a pending CLI import with the same source selected. Both
  use the same offline importer and storage transaction. Only an error-free
  `complete` report publishes import completion. A partial report exits 3.
  Failure and cancellation exit 1. Dry-run leaves initialization state unchanged.
- `unic migrate --initialize-empty --json` remains supported as an explicit no-source
  completion path for migration scripts; it refuses a nonempty/unreadable v1 source or a
  pending import and accepts only `--target` and `--json`.
- Missing/invalid source paths and pre-unlock pending `keyslot_sha256` mismatches fail read-only
  before requesting credentials. Unlock runs read-only before creating the target directory,
  `unic.db`, or `pending` state (interactive terminals allow up to 3 passphrase attempts on
  credential unavailability; failure or cancellation leaves no `pending` state or empty database,
  so `unic init --fresh` remains available). Once unlock succeeds and a valid source import
  begins under the profile transition lock, completion of that source or an
  explicit decision to abandon it clears the pending state. Before unlock it is
  checked against any existing key-slot fingerprint; after unlock it is bound to the importer's
  stable source identity. Moving a source preserves its identity. An unrelated source cannot replace it.
- State is scoped to the exact target. Normal commands and migration use the
  same portable/development/`UNIC_HOME` resolver. Path selection is read-only
  until source/target overlap, including symlink overlap, has been rejected.
- Migration validates source structure, directory separation and read-only pre-unlock
  pending state first, unlocks read-only, then holds the profile transition lock and checks
  pending source identity. Existing storage must be available for exclusive offline use.
  A borrowed service keeps its ownership. The importer publishes `pending` bound to
  `source_id` before creating new storage, then runs import and verification. Waiting
  for the lock and passphrase input can be cancelled. Service acquisition checks completion
  again under that lock. Import and verification close the source and hold exclusive Engine
  ownership across atomic completion publication before emitting the final `complete` report
  to stdout. A failed publication emits the failure to stderr without printing a `complete`
  report to stdout, leaves pending intent, and can be retried idempotently.
- `unic init` and `unic migrate` flag-parse failures (`exit 2`, `reason: invalid_argument`)
  sanitize raw flag values and emit only validated flag names and usage guidance.
- Corrupt or unknown state fails closed. Help stays accessible. A fresh explicit
  verified import can repair a corrupt receipt. No skip or environment bypass
  exists. Atomic publication uses a private synchronized temporary file and rename.

The private initialization receipt can store the local pending source directory
and credential-store lookup name. It contains no content or credentials. CLI and
Desktop share its pending/source/completion transitions under the same lock. It
is separate from importer idempotence and Desktop navigation. Imported timestamps retain
v1 values. Normal configured age/count cleanup applies after startup; importing
does not silently disable a user's policy. Acceptance with historical synthetic
timestamps explicitly disables automatic cleanup and verifies stable identities
across service restarts. Review cleanup policy before importing old real history.

