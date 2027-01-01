# Local service plugins, sync backends, and Action Cue contract

> **Parent contract**: [Local service and desktop adapter contract](local-service-contract.md).
> Use the [owner-only socket](local-service-contract.md#scope) and protocol version 1.
> [Desktop runtime code](local-service-contract.md#desktop-runtime-dependencies) must never invoke `unic`.
> [Event delivery](local-service-contract.md#local-event-delivery) can lose notifications. Reconcile authoritative state after reconnecting and while connected.
> Keep secrets, clipboard text, URLs and file paths out of logs, events and telemetry.

## Plugin configuration

The service provides `GET /v1/plugins`, `GET /v1/plugins/{id}/settings`, and `PUT /v1/plugins/{id}/settings`. The [settings contract](plugin-settings-contract.md#4-runtime-configuration) defines DTOs, revisions, write-only fields, and activation.

`PluginInfo` also carries the optional manifest display text: `name`, `summary` and `i18n` (`{language: {name?, summary?}}`). The service does not know the UI language; the client resolves it as described in the [plugin contract](plugin-contract.md#展示文本与多语言).

The optional `PluginInfo.icon` is a glyph name from the plugin manifest. A
valid package PNG is returned in the optional `PluginInfo.icon_png` field as
standard base64. The marketplace response can carry both `plugins[].icon` and
`plugins[].icon_png` from the catalog. The service omits unavailable images.
See the [plugin icon syntax and limits](plugin-contract.md#display-icon).

### Marketplace and installation lifecycle

| Method and path | Request | Result |
|---|---|---|
| `GET /v1/plugins/marketplace` | Optional `refresh=1`/`true` or `cache_only=1`/`true` | `{version,source,updated_at?,warning?,service_version?,desktop_version?,plugins}` |
| `POST /v1/plugins/install` | `{repository,ref?,path?,build?,replace?,enable?,selection?}` | Installed `PluginInfo` |
| `POST /v1/plugins/{id}/start` | None | Enabled or configuration-pending `PluginInfo` |
| `POST /v1/plugins/{id}/stop` | None | Disabled `PluginInfo` after live stop |
| `DELETE /v1/plugins/{id}` | None | `{ok:true}` |
| `POST /v1/plugins/{id}/rollback` | None | Selected `PluginInfo` |

The service reports its own build version and the owning Desktop build
version in `GET /v1/service`. Desktop passes its release version when starting
a desktop-owned generation. Standalone and CLI-temporary services have no
Desktop owner. Releasing ownership clears the Desktop version. A file-based
CLI operation reads the service socket when the manifest requires a host.
It cannot substitute the CLI version or infer a missing Desktop version.

When the service enters `standalone`, it preserves `configured_enabled`
and clears `running_version` for each instance whose running pin requires
Desktop, including aliases. The service computes `incompatible` from the
selected pin. The two pins can differ while an update awaits restart.
The [plugin lifecycle](plugin-contract.md#2-生命周期与失败) defines cancellation
and recovery. No additional owner message or plugin setting is required.

Marketplace entries and installed records may carry `min_service_version`,
`min_desktop_version` and an `incompatible` reason. When a newer release
cannot be selected, `latest_version` and `latest_requirements` describe it. The service computes
`latest_incompatible` from the skipped release on each read. The value
`no matching platform asset` indicates that no listed package or permitted
build matches the current host. Ignore any registry-supplied rejection reason.
For a v2 install, send `selection` with `id`, `version` and both declared
minimums alongside the pinned `ref`. Reject disagreement with the effective
manifest. A manual request without a selection still checks the manifest.
See [host requirements](plugin-contract.md#host-version-requirements).

The install request is limited to 8192 bytes. Unknown fields, trailing JSON and
an empty repository are rejected. Boolean options default false. Installation
uses the existing commit-locked GitHub installer. `enable=true` also updates
the plugin configuration. The install route with `replace=true` activates a
verified update within the current service when the active, enabled instances
and the replacement support the same live-start capability class. A successful
live update returns the new running version and clears the restart requirement
for the update. An invalid replacement returns an error and the service
restores the previous installation and processes. Other installations that
require activation use the service restart lifecycle.

For the difference between disabling a plugin in the CLI and stopping a running process, see [disable and uninstall](plugin-contract.md#cli-禁用与卸载).

For an inactive installed Go Action-only, Enricher, or external-channel backend
with `live_start: true`, the explicit start route (`POST /v1/plugins/{id}/start`)
requests activation in the current service. It enables the instance, starts the
verified process and publishes its capabilities when ready. The symmetric stop
route (`POST /v1/plugins/{id}/stop`) persists disablement, closes the running
subprocess, releases its instance lock, and unregisters its capabilities without
restarting the service. An instance with missing required
values returns `needs_settings: true` and activates on the first successful
settings save. Sending the same start request to the running configured
version is idempotent. Start failures return an error and publish no runtime.
Uninstall disables the plugin and removes its installation lock entry. Running
code stops and old files are cleaned up after restart. Rollback selects the
retained previous version and also requires restart. History and local plugin
configuration remain intact.

`PluginInfo` includes optional `repository`, `commit`, `has_previous`,
`previous_version`, `processor_stage`, `events` and `actions`. Each action exposes
`{id,key,title,accepts?,placements?,post_actions?,timeout_ms?}`. The existing
`configured_enabled`, `running_version` and `restart_required` fields remain
the source of activation state.

The [network proxy](local-service-config-contract.md#network-proxy)
covers registry requests, ref resolution, repository archives and release
assets for installation and replacement. The mirror URL chooses a source.
An allowed fallback to GitHub keeps the manual proxy. Automatic mode can
select a different route for each destination. A cache-only read does not
resolve a proxy. External Go toolchain downloads during a
source build are outside this setting.

Marketplace `source` is `remote`, `cache` or `bundled`. Passing `cache_only=1`
(without `refresh=1`) reads the validated disk cache without network I/O
regardless of cache age, returning `version: 0` with `source: "cache"` on a
cache miss (or `source: "bundled"` when offline mode is configured). A network
or registry validation failure returns a usable fallback catalog with an
optional warning.
Each catalog entry includes `id`, `name`, `author`, `category`, `version`,
`summary` and `repository`. Optional fields are `official`, `description`,
`highlights`, `how_to`, `privacy`, `zero_config`, `ref`, `path`,
`build_fallback`, `capabilities` and `i18n`. The `i18n` map carries optional
localized `name`, `author`, `summary`, `description`, `highlights`, `how_to` and
`privacy` fields. The service returns the validated map without choosing a UI
language. Catalog metadata never bypasses installer
validation. See the [plugin contract](plugin-contract.md#marketplace-catalog).

Action `cancel_on_context` defaults false. CLI and Desktop opt in for explicit
user Actions. CLI permits up to five minutes plus five seconds of transport
margin for Action requests; other non-streaming requests keep their 60-second
budget. The Engine Action deadline remains at most five minutes. Request
cancellation revokes upload readers when the opt-in flag is true.

## Sync backend selection

`GET /v1/sync-backends` returns an array of `{id, implementation_id, transport_kind, pairing, external_channels, state}` for assembled sync backends. One installed Go sync implementation can have multiple runtime instances. `pairing` describes device-pairing support and never applies to external channels. This projection contains no address, ticket, credential or process-private state. `state` reports local process availability and does not attest to current remote connectivity.

`POST /v1/code` and `POST /v1/pairing-ticket` accept an empty body or `{ "backend_id": "instance.id" }`. An empty selection uses Tailcat. Unknown selections and unsupported transports fail explicitly and never fall back. Backend selection does not grant trust. The existing fingerprint and complete device/binding revision approval still applies.

Pair an installed external-channel backend through `POST /v1/channels/pair`.
Send `{backend_id, code}` for a new pairing or `{backend_id, resume: true}`
to resume an existing provider pairing. The response is the external peer
projection. The pairing code and group context are private. The CLI command
`unic channel pair INSTANCE` reads the code from standard input.
`unic channel pair INSTANCE --resume` requests explicit recovery without a code.

CLI exposes `unic device backends` and `unic device addr --backend INSTANCE`. Desktop exposes the same backend selection in the invitation task. Standard backend policies use `plugins.instances."INSTANCE".sync` through the existing revision-checked configuration route. Configuration-only enablement changes take effect on service restart. Eligible instances also support [explicit live start and stop](#marketplace-and-installation-lifecycle). Global sync and policies apply to the assembled running backend set while restart is pending. A zero-backend service retains local content, history and Actions.

The single-instance external-process acceptance and remaining contract decision are recorded in the [workflow receipt](../exec/sync-plugin-workflow.md).

### Instance creation and local pairing selection

`POST /v1/plugin-instances` accepts `{id, implementation_id, revision}` using the current configuration revision. It creates a disabled alias and returns its plugin projection. Conflicts return HTTP 409. Schema/settings routes address that alias. Installation is unchanged. CLI equivalent: `unic plugin instance add IMPLEMENTATION INSTANCE`, then configure, enable and restart.

`POST /v1/peers` accepts `{addr, backend_id?}`; `POST /v1/join` accepts `{code, backend_id?}`. `backend_id` selects the receiver's local instance, which can differ from the issuer's instance. Unknown fields, trailing JSON, unavailable selections and implementation mismatch are rejected without fallback. `unic device add [CODE|TICKET] --backend INSTANCE` uses these same routes. A missing local selection only permits an exact singleton match with the ticket implementation descriptor.

`GET /v1/status` retains one row per trusted device and includes its sanitized `bindings`. Pending approval includes `paths` plus the existing exact pending binding revision set. No address, credential or RPC token is included. Trusted devices remain listed after their last path is removed. Channels retain their separate kind and never gain fingerprints or device bindings.

`PeerStatus` entries in `GET /v1/status` also project:
- `fingerprint`: device identity fingerprint (devices only; omitted for external channels).
- `user_name`: optional user-assigned custom name (omitted when unset; `name` remains the effective display name, falling back to `reported_name`).
- `reported_name`: peer-reported name (omitted when unset).
- `revision`: current Engine CAS revision (populated for both devices and external channels).
- `last_error`: stable, redacted error class for external channels (omitted when empty; raw backend text is never exposed).

`PATCH /v1/peers/{id}` accepts a JSON body of at most 4096 bytes containing a positive `revision` and required `name` string (`""` clears the custom name and reverts `name` to `reported_name`), rejecting unknown fields and trailing JSON. It delegates to Engine `RenameDevice` with CAS and returns the updated `PeerStatus`. Missing or invalid fields, names exceeding 64 bytes, control characters or leading/trailing whitespace return HTTP 400 (`invalid_argument`); unknown peers return HTTP 404 (`not_found`); stale revisions return HTTP 409 (`conflict`).

`PeerStatus` for a paired device includes optional, read-only [`device_info: {kind, os}`](device-contract.md#peer-device-information). The projection in `GET /v1/status` includes this field. Desktop displays both values in the paired-device details. `unic device list` displays the values in text output and preserves the optional field in JSON output. Pending requests and external channels omit it.

`DELETE /v1/peers/{id}` accepts an optional `?revision=N` query parameter. When present, `N` must be a positive integer (otherwise HTTP 400 `invalid_argument`) and revocation uses Engine `UnpairDevice` CAS, returning HTTP 409 (`conflict`) without unpairing on a stale revision or HTTP 404 (`not_found`) for an unknown peer. When omitted, the route retains whole-device unpairing against the current revision.

`PATCH /v1/bindings/{id}` requires `revision` and at least one of `enabled` (path master switch) or `policy` (`{text, images, files}`, each one of `bidirectional`, `send_only`, `receive_only`, `disabled`). Changing `enabled` uses Engine CAS and revocation barriers; changing only `policy` uses Engine CAS without dropping live sessions or in-flight transfers and affects only subsequent automatic sends and receives (explicit sends ignore per-binding automatic policy). `DELETE /v1/bindings/{id}?revision=N` removes only that path. Stale revisions return HTTP 409. `unic device list --json` exposes current path revisions and policies; `unic device path pause|resume|remove BINDING_ID REVISION` and `unic device path policy BINDING_ID REVISION [--text DIR] [--images DIR] [--files DIR]` submit them. Desktop device details expose the same per-path switch, per-type direction policy controls and removal operation. Whole-device removal still revokes every path.

### Device connection refresh

`POST /v1/network/changed` schedules a coalesced Engine network-change check and returns `{"ok":true}` after scheduling. Completion of the request does not confirm that a peer is reachable.

`POST /v1/devices/refresh` accepts an empty body, `{}` or `{"device_id":"..."}`. An omitted or empty ID requests a check across devices. A nonempty ID selects a device. The service returns the refreshed `/v1/status` projection after the bounded check. Desktop exposes both scopes. `unic device list --refresh` uses the all-device scope and accepts `--json`.

The status projection includes per-binding `connection` and, when available, `connection_path`, `latency_ms` and `last_checked_ms`. The transport category is `direct`, `derp`, `peer_relay` or `unknown`. Latency is a measured application round-trip time in milliseconds. The check time uses Unix milliseconds. The fields carry no raw endpoints or credentials.

### Local external-channel registration

`POST /v1/channels` accepts `{backend_id,name}` on the owner-only service socket.
It registers a locally approved channel on the selected external backend
instance and returns the same peer projection as status. Registration is
idempotent by instance and registration name until removal.
`unic device channel-add INSTANCE NAME` uses this route.
`unic device channel pause|resume|remove ID REVISION` uses the existing
revision-checked update and removal routes. Channel IDs carry no device trust.

## History annotations and enrichment

| Method and path | Request | Result |
|---|---|---|
| `GET /v1/history/{id}/annotations` | None | `HistoryAnnotation[]` ordered by plugin priority |
| `GET /v1/history/{id}/annotations/{plugin}/{type}/assets/{key}` | None | Binary asset stream with stored `Content-Type` |
| `POST /v1/history/{id}/enrich` | `{plugin_id?, force?}` (≤ 4 KiB) | `{queued:true}` |

Missing or expired history items return HTTP 404 (`not_found`). Asset reads share the existing local content stream pool and never expose filesystem paths. Annotation payloads and asset bytes never enter service logs, events, or telemetry.

External Go plugins declaring only `enricher` (or `action` + `enricher`) also report `live_start: true` and support runtime `POST /v1/plugins/{id}/start` and live marketplace updates without restarting the service.


## Action Cue slot

`unicd` owns the single in-memory Action Cue slot while remaining strictly headless (never spawning GUI processes or opening URLs). Request bodies reject unknown fields and trailing JSON.

| Method and path | Request | Result |
|---|---|---|
| `GET /v1/cue` | None | `{slot?: CueSlot}` (`slot` omitted when none/expired) |
| `POST /v1/cue/{cue_id}/dismiss` | Empty | `{ok:true}` (idempotent no-op if already cleared or superseded) |
| `POST /v1/cue/{cue_id}/keepalive` | Empty | `{slot?: CueSlot}` (extends TTL while hovered, capped at 30s) |
| `POST /v1/cue/trigger` | `{cue_id?, action_key?, request_id}` (≤ 4 KiB) | `{triggered: bool, result?: ActionOutput}` |

- `CueSlot` carries `{cue_id, history_id, actions: [{key, kind, plugin_id?, title, icon?}], expires_at_ms}` (1..3 actions; `actions[0]` is primary; `kind` is `"host_open"` or `"plugin_action"`). Neither `CueSlot` nor `/v1/events` (`cue.updated`, `cue.cleared`) carries clipboard text, URLs, notices, or file paths.
- When `desktop.cue.enabled` is false, `unicd` does not publish Cue slots. Otherwise `unicd` merges enabled plugin Cue matches (suppressing `local_system` unless allowed by `desktop.cue.allow_local_copy` or per-plugin `cue_allow_local_copy`) with enabled host-owned Quick Open actions (`desktop.quick_open.*`, `remote_device` only), sorts by priority descending (plugin actions ahead of host Quick Open on ties), caps at 3 items, replaces the active slot with TTL = `desktop.cue.duration_ms` (default 5000, range 2000..15000), and broadcasts `cue.updated`.
- Expiry, dismissal, or trigger consumption clears the slot and broadcasts `cue.cleared`.
- `POST /v1/cue/trigger` atomically consumes the slot before execution, ensuring concurrent click and shortcut triggers execute at most once. When `cue_id` is supplied it must match the active slot; when omitted it targets the active slot and returns `{triggered: false}` if none is active. When `action_key` is omitted it selects `actions[0]`. Host Quick Open returns a validated `result.host_open` (`{target: "uri"|"file"|"reveal", value}`); plugin actions return `result.effect` (`open_url` or `notify`) or a committed `commit_text` item, executed by the graphical-session Desktop caller.

## Interactive channel registration

POST `/v1/plugin-management` carries the authorized management command and snapshot. Form input is submitted only with the current step and revision. A channel candidate appears as a host-only `register` step. Use reveal once for its display name, then explicitly submit or cancel. The candidate context stays private.
