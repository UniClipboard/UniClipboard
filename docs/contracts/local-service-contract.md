# Local service and desktop adapter contract

## Scope

`unic` and `unic-desktop` communicate with the single `unicd` that owns a private state directory.
The protocol uses HTTP over the existing owner-only Unix socket, including AF_UNIX on supported Windows hosts.
The control API runs only on the private socket. Socket access grants same-user control; an adapter session is a concurrency mechanism.
Protocol version remains 1.

### Desktop runtime dependencies

Desktop runtime code must never invoke `unic` to perform a Desktop operation. This rule applies to every Desktop role on every supported platform. It covers bundled and standalone copies, aliases such as `uniclip`, and calls through a shell, wrapper, or helper process.

Share in-process logic through internal Go packages. Use the documented local service protocol for operations owned by `unicd`. Keep command-line arguments, CLI initialization checks, and CLI exit codes at the CLI entry point.


<a id="external-clipboard-api"></a>

## Sub-contracts

Domain-specific local service endpoints live in focused sub-contracts that inherit the global transport, privacy, event-delivery, and lifecycle invariants in this document:

| Sub-contract | Covered routes & topics |
|---|---|
| [External clipboard API](external-clipboard-api-contract.md) | Separate `/ext/v1` listener (`GET/PUT /ext/v1/clipboard`, `/ext/v1/events`, `/ext/v1/health`), Bearer token (`external-api.token`), Host/Origin/CORS, concurrency & `Idempotency-Key` |
| [Configuration & CLI initialization](local-service-config-contract.md) | `POST /v1/history/search*`, `GET/PUT /v1/config` preferences (shortcuts, language, window frame, tray icon, color mode, cross-network file/storage, hybrid relay projection), directory submission/cancellation, source app metadata, explicit CLI migration initialization (`cli-migration.json`, exit 6 `migration_required`, `unic init`/`migrate`) |
| [Plugins, sync backends & Action Cue](local-service-plugins-contract.md) | `/v1/plugins*` settings/marketplace/install/start/stop/rollback, `/v1/sync-backends` & pairing backend selection, `/v1/history/{id}/annotations*` & `enrich`, `/v1/cue*` Action Cue slot |
| [Local audit log & performance](local-audit-contract.md) | `/v1/audit/traces*`, `capture-block`, `export`, `clear`, `retention` (7/30/90d), `/v1/audit/perf*` (1,024 FIFO, `MaxDiskBytes`, `background_window`, process registration) |

## Headless operations

| Method and path | Request | Result |
|---|---|---|
| `POST /v1/submissions` | `{request_id,snapshot?,history_id?,device_ids?,async?,local_only?,suppress_cue?}` | Engine `SubmissionResult` |
| `GET /v1/submissions/{request_id}` | None | Current Engine submission result |
| `GET /v1/capabilities` | None | Engine `Capabilities` |
| `GET /v1/received` | None | Engine `ReceivedContent[]` |
| `GET /v1/received/{receipt_id}/content?part=N` | Zero-based part, default 0 | Content stream |
| `DELETE /v1/received/{receipt_id}` | None | Dismiss transient record |
| `POST /v1/history/{id}/actions/{key}` | `{request_id,apply,cancel_on_context?}` | `{item,submission,applied,apply_error?}` |
| `POST /v1/history/{id}/copy-image` | Empty body | `{"ok":true}` after verified local application |

A snapshot has `Parts` with `Format` and base64 `Data`, and `Files` with absolute `Path`, `Name` and `Size`.
File paths refer to same-user local files. Engine imports stable references, checks changes on reads, and owns no source file.
`POST /v1/submissions` accepts a request body of at most 96 MiB. Representation and file limits also follow the Engine content contract.
Body limits depend on the route. The three [history search endpoints](local-service-config-contract.md) accept at most 1 MiB per request.
No operation interprets newest history as the current system clipboard.

The caller supplies a nonempty submission `request_id` of at most 128 bytes.
The service admits at most 1024 explicit request records and expires completed records after 30 minutes.
The service compares the submitted snapshot digest before importing it again.
A retry with an identical snapshot returns the first result. A different snapshot conflicts. The host cache hashes the snapshot, history ID, `local_only`, `suppress_cue`, presence/order of `device_ids` (distinguishing omitted from empty `[]`), and ordered device selection. Changing any of them conflicts. The async wait preference does not change the request identity. When `local_only=true`, network dispatch is skipped while local processing and history policy still apply; `local_only=true` is mutually exclusive with `device_ids` (whether empty or non-empty) and `history_id` and is rejected with `400 invalid_argument` before admission. When `suppress_cue=true`, Action Cue matching is skipped for the committed item (used by host-owned multi-select merge paste). Similarly, `POST /v1/desktop/clipboard/apply` and `POST /v1/desktop/panel-apply/begin` accept optional `local_only=true` to apply an already-committed history item to the local clipboard without triggering restore-sync; `local_only=true` is mutually exclusive with `plain=true` and is rejected with `400 invalid_argument` before any history or clipboard side effect.
Client disconnection does not cancel admitted processing. Service shutdown cancels the waiting host operation.
The CLI prints a generated key to stderr before sending. Scripts that require retry control supply `--request-id`.
The request cache and Engine operation handles do not survive a service restart.
The service counts submission IDs. Engine separately limits retained operations
with [`MaxOperations`](engine-clipboard-contract.md#7-资源租约与接收列表).
History metadata includes `last_seen_at_ms`, the most recent persisted occurrence on this device. A clock rollback cannot decrease this value.
A distinct submission or receipt can return the same history ID with updated source and occurrence time.
Creation and successful history application retain separate times. See the [history contract](history-contract.md).

`queued` means network dispatch admission. It does not prove remote receipt or system application.
`no_targets`, `no_backend`, `disabled` and policy dispositions remain successful local commits.
Received records default to a 30-minute TTL and 32 entries. They use Engine TTL and capacity limits, do not survive restart, and may have no persisted history.
Reading content retains and releases a lease, does not apply it, and does not dismiss the record.
A missing or expired receipt returns `not_found`; an invalid part returns a client error.

An Action defaults to no system application.
`apply=true` checks adapter ability before creating a new item.
A successful Action with a later application failure returns HTTP 200 with its item, submission and `apply_error`.
The service never reports that committed Action as an execution failure.
An explicit Action RequestID deduplicates execution; an explicit apply retry may issue a new local application request.
History restore retains the existing `sync.on_restore` contract. Action application does not trigger restore sync.

## Local event delivery

`GET /v1/events` is a best-effort SSE notification stream. Each subscriber has a 32-event queue; overflow drops notifications without blocking the service. Events contain no replay cursor or monotonically increasing sequence. The stream provides no replay or `Last-Event-ID` recovery; its 20-second comment heartbeat only keeps the connection active.

Clients must reconcile authoritative state after interrupted subscriptions and tolerate missed notifications on open connections. The event stream sets no polling interval. [Desktop history](history-search-contract.md#incremental-desktop-browsing) checks the collection revision on relevant events and schedules an idle recovery check at a 30-second interval. A broken stream invalidates cursors and schedules reconciliation. Background reads keep existing content visible.

The content-free event kind `clipboard-copy` signals a new eligible observation from a ready local clipboard adapter. It includes the event timestamp and omits both `Info` and `Peer`. Copies still emit the hint when sync is disabled or no targets are selected. Baselines, stale or repeated observations, empty snapshots, external writes and known or uncertain applied echoes do not emit it. Helper uses this hint for optional Quick Panel prewarming. Missing a hint leaves on-demand opening available.

### Desktop copy feedback

The built-in desktop adapter can publish a separate `desktop-copy-feedback`
hint on the existing best-effort stream. It uses the same local change
admission as `clipboard-copy`. The old hint is unchanged. The new hint has
an opaque correlation ID in `info` or no ID when a filtered copy should
clear the previous presentation. No content, filenames, source paths,
adapter sessions or Engine lease IDs enter either event. Never replay a
missed visual hint.

`POST /v1/desktop/clipboard/feedback` accepts the ID as a JSON string
(body limit 128 bytes) on the owner-only control socket. As with other
desktop adapter operations, the user account controls access. The ID
correlates the observation and does not confer an additional privilege.
The external clipboard API does not expose this endpoint.

- A successful response uses `Cache-Control: no-store` and contains
  `kind` (`text`, `image` or `files`). Optional `count` reports Unicode
  code points for a plain text representation up to 1 MiB or the number
  of selected files. File `bytes` is the known total, zero when omitted
  and negative when unavailable. Text and filenames are never returned.
- Optional `width` and `height` describe the original image. `pixels` is
  base64-encoded, tightly packed premultiplied RGBA with dimensions
  `preview_width` and `preview_height`. Limit the longer edge to 192 pixels
  for pointer feedback and 512 for corner cards. Prefer the PNG part.
  In-memory PNG, JPEG and TIFF and staged JPEG and TIFF use the bounded
  preview decoder. A disabled, busy, oversized or unsupported preview
  can yield an image confirmation without pixels.
- When image feedback and thumbnails are enabled, a single copied image
  file may provide an image confirmation. Prefer the snapshot's PNG
  alternate or the native alternate for its unchanged copy generation.
  Without that alternate, only a regular PNG, JPEG or TIFF file under
  the temporary directory, `/tmp` or directly inside the current macOS
  user’s `Library/Application Support/PixPin/Temp` qualifies for a file preview. Check
  file identity and size on open and cap the source at 16 MiB. Keep
  multiple files, directories and ordinary file-only copies as files.
  This presentation choice never changes the imported content, history
  record, sync behavior or plugin capabilities.
- Invalid input returns 400. Absent, expired, consumed or superseded
  identifiers return 404. Only one reader can take the current result.
  Each eligible copy retires its predecessor. A configuration change
  affecting feedback or adapter reset also invalidates the slot.
- The slot expires after two seconds. Decode at most one preview at a
  time, outside the adapter lock, with a 1.2-second cancellation budget.
  Recheck identity after decoding. The observer releases its original
  lease normally. Staging descriptors belong either to the slot or to
  its active reader and close on retirement or reader completion.

## Adapter session

`POST /v1/adapter` accepts `{session?,method,value?}` and returns `{value?,error?}`.
The error is an Engine error with a stable code; platform exception text is excluded.

1. `register` returns a random session generation. A live owner causes `in_use`.
2. `capabilities` replaces the host clipboard capability declaration.
3. `import` converts a snapshot into a session-owned Engine lease.
4. `observe` implements the Engine baseline/change protocol. A new epoch begins at sequence 1.
5. `ready` snapshots and returns all existing receipt IDs, then enables desktop command dispatch after a successful baseline. The adapter excludes those IDs before starting automatic application.
6. `heartbeat` renews the ten-second session deadline. The desktop sends it every two seconds.
7. `close` releases the generation and its resources. A one-second service sweep expires abandoned generations.

The same session also supports `retain`, `release`, `received`, `dismiss`, `reconcile`,
`apply`, `apply-history`, `report`, `restore-sync`, `path`, and `reference`.
These methods use the corresponding Engine DTOs and retain the Engine's single application slot.

The `copy-image` adapter command carries a history ID and the local command
deadline in `deadline_ms`. A worker must stop before the native write if
preparation has exhausted the budget. The owner calls
`apply-history` with `as_image=true`, checks `derive_png`, and stages the
original under the lease. It checks the native generation before writing
and verifies the resulting PNG before reporting the new baseline. A file
list alone fails. Report success to the caller only when Engine accepts
the read-back. A failed or uncertain copy never triggers an automatic retry,
a file restore or a restore send. The [image contract](original-image-contract.md)
specifies the formats and limits.

The adapter also accepts `method="submit"`. Its `value` is a local protocol
object defined by `localapi.AdapterSubmit`. Use these JSON field names.

| Field | Requirement |
| --- | --- |
| `RequestID` | Nonempty string in the [submission namespace](pipeline-contract.md#4-幂等并发与保留). |
| `LeaseID` | String identifying a lease owned by the active adapter session. |
| `Origin` | Required string `explicit`. Use `observe` for clipboard changes. |
| `BackendIDs` | Optional array of backend IDs. |
| `DeviceIDs` | Optional array of paired device IDs. |

Omitted or null arrays leave selection unrestricted. Empty arrays and
duplicate IDs return `invalid_argument`. Before calling `CommitContent`,
the service checks session lease ownership (`resource_expired`) and rejects
any origin other than `explicit` (`invalid_argument`). These checks apply
even on replay. Forward the original request ID, lease and selections.

The socket returns the operation ID string in `value` only for `queued`.
Commit errors pass through. After commit, both in-process and remote
clipboard paths use the same mapping.

| Sync disposition | Adapter response | Clipboard write and send |
| --- | --- | --- |
| `queued` | Operation ID | Emit `sent` once for the write. |
| `no_targets` | Error `no_targets` | Local success without notification. |
| `not_requested`, `disabled`, `policy_filtered`, `no_backend` | Error `sync_disabled` | Local success without notification. |
| `failed` | Dispatch error from `SyncError` | Report the failure without repeating the commit. |

An adapter error can follow a successful local save. Do not retry that
write with a new request ID.

`wants-file-image` reports current Engine demand for an optional image representation of a single copied file.
When the adapter reads that representation, it sends the bytes as `file_image_png` in the `import` request.
The field is optional and does not change the imported file reference.
`GET /v1/adapter/content?lease=...&part=...` requires the generation in `X-Unic-Adapter` and streams a leased part.
Paths and content are available only through explicit requests; state events carry neither.

The service tracks at most 128 leases and 16 pending desktop commands per generation.
All local content endpoints share a four-stream pool and an eight-second stream/write deadline.
Adapter uploads allow at most eight concurrent requests before decoding, with a 15-second HTTP body read deadline.
Adapter RPC operations have an eight-second deadline.
`next` waits up to eight seconds for a command and returns an empty command on timeout.
`result` completes the command by ID. Missing or completed command IDs conflict.
An expired queued command is not dispatched. A dispatched write whose response is lost has an uncertain outcome.
The caller must not infer success or automatically replay that write.

Clipboard reads, explicit copy, history application and restore execute in the active clipboard adapter. On supported macOS, Windows and Linux desktop sessions, `unicd` owns the adapter after Desktop opts in.
The adapter serializes these operations with observation and automatic application.
A write succeeds only after actual read-back and an accepted Engine application result.
Copy writes, establishes a new baseline and submits once, even for unchanged content.
Automatic capture uses monotonically increasing observation sequences.
Applied content uses the Engine application ticket and read-back baseline to prevent echo.
The private adapter can supply a verified `CopyID` in `observe` and `report`.
For image writes, include the local write marker only after matching read-back.
Conditional writes still use the native generation alone. Marker data is excluded from clipboard content, history and transfers.
An `observe` change marked `LocalOnly` retains the snapshot under the ordinary history policy and skips synchronization.
These fields have the [Engine observation semantics](engine-clipboard-contract.md#8-剪贴板观察应用与防回环).
Only file application leases remain held until the clipboard changes.

Session expiry withdraws Observe/Apply capabilities, fails pending commands, closes an outstanding application,
and releases session-owned leases. Old generations and their late results return `resource_expired` or `conflict`.
A service restart invalidates all sessions, handles and application tokens.
The service does not retain a system clipboard lease across restart.
On reconnect the adapter reads a fresh baseline, does not broadcast that content, and ignores the receipt IDs returned by the service readiness snapshot. A failed receipt snapshot cannot establish readiness.
The adapter never replays disconnected backlog into the system clipboard.
Normal GUI close terminates the GUI process and leaves clipboard capture and application running. Lightweight GUI close also terminates tray and quick panel, unregisters the shortcut, and retains the same service generation after confirmed ownership release. Explicit application Quit stops only an owned service. An enabled service retains its adapter until service exit, including after ownership release and after a borrowing Desktop exits. Manual activation opens the GUI again.

On macOS, Windows and Linux, the local Desktop client or Quick Panel uses `POST /v1/desktop/clipboard/enable` to opt in after setup. An existing standalone service can opt in without changing its generation. A CLI-temporary or retiring service rejects opt-in with HTTP 409. The repeated request uses the same adapter. The first successful response follows the ordinary adapter baseline and readiness barrier. Direct `unicd` startup is headless and needs no graphical session. Clipboard access requires the active macOS console user, an interactive Windows session, a local X11 or Wayland session on Linux, or local X11 on FreeBSD. The setting is in memory and resets when the service stops.

On FreeBSD and Linux, `unic daemon start` (including foreground mode) and `unic daemon restart` request clipboard access for standalone services in local X11 or supported Linux Wayland sessions. SSH sessions, forwarded X11 displays and absent displays skip detection. The CLI sends the service `instance` ID, resolved `display` and normalized `x11` display (including the Wayland fallback, with `unix:N` equivalent to `:N`) in JSON to `POST /v1/desktop/clipboard/enable/auto`. A session or instance mismatch returns 409 before adapter access. This request does not enable automatic LAN review. Failure leaves the service running. Start can enable a matching existing standalone service. Restart from the local session to change displays.

`--no-clipboard` skips detection for that invocation only. The CLI checks a reused service with `GET /v1/desktop/clipboard/enable/auto?instance=ID`. This returns whether the daemon retains the adapter, including during reconnect, without reading clipboard content. An instance mismatch returns 409. If an existing service has clipboard access, `start --no-clipboard` fails without stopping it. Use `restart --no-clipboard` for a standalone service. A later ordinary start can enable access again.

FreeBSD uses the X11 selection and INCR transfers without source application attribution. An inaccessible display returns 501 with reason `clipboard_unsupported`. Linux prefers native Wayland when the compositor exposes `wl_seat` and either `ext_data_control_manager_v1` or `zwlr_data_control_manager_v1` version 2 or later. If native Wayland is unavailable, the adapter tries a reachable local X11 display, including XWayland. An XWayland adapter can observe and apply the selection exposed by the compositor's X11 clipboard bridge. Captures in a Wayland session leave the source application unset. If neither backend is usable on Linux, or the Windows session is unsupported, the enable request returns HTTP 501 with reason `clipboard_unsupported` and observation stays unavailable.

On macOS, native adapter writes use AppKit's current-host-only option. The adapter only confirms application when the native write generation and read-back match. A confirmed snapshot can be pasted locally. Universal Clipboard does not carry these writes to other devices.

The native macOS adapter enumerates explicitly advertised image types in owner order and chooses the first supported encoded PNG, JPEG, or TIFF representation. It captures the selected bytes without AppKit image conversion. PNG has a 64 MiB representation limit; JPEG and TIFF have a 128 MiB limit. An unsupported-only image offer, invalid selected container, over-limit selected representation, or failed image import ends that capture attempt without falling back to another format or advancing the observation baseline. The observer skips the same failed native generation and retries after the clipboard changes. A readable file selection follows the file import flow. An automatic capture stages original JPEG and TIFF images in private temporary files and imports them in-process under the active adapter session. The built-in adapter also completes read commands in-process using the same generation and pending-command checks. The external adapter protocol keeps its 96 MiB request body limit.

Automatic application and explicit history restore of TIFF or JPEG use the original macOS pasteboard type. The adapter reads the bytes under an Engine lease, stages them for native write, and verifies the read-back by size and SHA-256. The adapter removes the staging files after the operation and uses the verified read-back as the observation baseline.

The Windows adapter declares `derive_png_from` separately from
`write_formats`. The optional `derive_png` flag in an apply or apply-history
ticket authorizes local conversion of the leased original. The adapter and
standalone panel service use the same bounded renderer. Panel grants carry
the resulting PNG snapshot. The normal generation and read-back checks still
apply. See the [original image contract](original-image-contract.md).

Quick Panel uses the owner-only service socket for tracked write and match. Before applying on a standalone service whose daemon adapter is not yet enabled, Quick Panel calls the idempotent `POST /v1/desktop/clipboard/enable` and waits for readiness. The panel then calls `POST /v1/desktop/clipboard/apply` with a history ID and a plain-text flag. The response carries a write mark or a stable failure category. `POST /v1/desktop/clipboard/match` checks the mark immediately before the Desktop sends native paste input. On macOS and Windows, marks bind to the native clipboard generation. On Windows, clipboard change notifications do not open the clipboard themselves, and the observer skips a generation that already matches its verified baseline. Before native paste input, the match endpoint allows a short bounded wait for an external lock to clear and verifies the generation again. Neither operation records clipboard contents or paste targets.

### Explicit application without a native daemon adapter

When a Linux desktop session cannot enable a daemon adapter, the GUI and Quick Panel may use their local clipboard board for explicit copy under bounded coordination with `unicd` over three owner-only socket routes. Protocol version remains `1`. Request bodies reject unknown fields and trailing JSON.

| Method and path | Body limit | Request | Result |
|---|---|---|---|
| `POST /v1/desktop/panel-apply/begin` | 96 MiB | `{profile, service_id?, request_id, history_id, plain, local_only?, observed_before?}` | `{service_id, epoch, token, snapshot, has_files}` |
| `POST /v1/desktop/panel-apply/complete` | 96 MiB | `{profile, service_id, request_id, token, outcome, read_back?, error_code?}` | `{applied, restore?}` |
| `POST /v1/desktop/panel-apply/release` | 4 KiB | `{profile, service_id, token, current_paths?}` | `{ok:true}` |

1. **Identity and generation binding**: `profile` must equal the service's canonical state directory. When `service_id` is supplied (optional on `begin`, required on `complete` and `release`), it must match the live `servicelifecycle` generation ID. A `cli-temporary` or `retiring` service rejects `begin` and `complete` with HTTP 409 (`unavailable` / `conflict`). `request_id` is required and bounded to 1..128 bytes.
2. **Idempotency and plain-text transformation**:
   - When `plain` is false and `local_only` is false, the service reuses the 1024-entry, 30-minute restore request cache (a conflicting `history_id` for the same `request_id` returns `conflict`) and marks `UserRestore: true`.
   - When `local_only` is true (`plain` must be false; combining `local_only=true` with `plain=true` returns `400 invalid_argument`), the service skips the restore request cache and marks `UserRestore: false`.
   - When `plain` is true, the service verifies that `history_id` contains a `text/plain` representation before preparing the result. Missing plain text returns `plain` without modifying history or the clipboard. The service uses a deterministic request key to create an `origin=action` record with the existing `builtin.text` provenance. It applies the result with `UserRestore: false`. The plain paste command is available independently of installed plugins.
3. **Single in-flight application and observation baseline**:
   - Panel applications share the Engine's single application slot (`e.ticket`) and are serialized with background adapter observations and applications. An abandoned panel transaction expires after 8 seconds and is automatically reported as `failed`, freeing the slot and any non-held lease.
   - **With an active background observer session**: the service binds the panel application to the active observer's `epoch` and current Engine sequence (`lastEngineSeq`), and gates observer `observe`, `apply`, and `apply-history` calls until the panel transaction completes or expires.
   - **Without an active background observer session**: the service sets host capabilities to `{Apply: available, WriteFormats: [text/plain, text/html, image/png], WriteFiles: true, Observe: unavailable}`, imports `observed_before` (or an empty lease if omitted/unreadable), and submits `ObserveClipboard(Mode: baseline, Sequence: 1)` to establish the baseline required for the explicit application.
4. **Verification, baseline advancement and zero-echo mapping**:
   - `complete` requires matching `profile`, `service_id`, `request_id`, and `token`; stale or expired transactions fail with `conflict` or `resource_expired` without advancing the baseline.
   - On `outcome: "applied"`, the service imports `read_back` as a temporary baseline lease, computes `nextSeq = lastEngineSeq + 1`, and calls `Engine.ReportApplyResult(Token, Applied, BaselineLeaseID, Epoch, nextSeq)`. When an active background observer session exists on that epoch, the service advances the epoch's server-side sequence offset so subsequent observer polls continue monotonically on `Engine` and match `DispUnchanged` without capture echo, sync echo, or session reset.
   - File lease handoff imports the new read-back snapshot and reconciles clipboard files before releasing any previously held panel file lease; when `has_files` is true, the service retains the ticket's file lease until replaced or released via `/v1/desktop/panel-apply/release`, observer reconciliation, or service shutdown.
   - When `UserRestore` is true, the service invokes `Engine.SyncRestoredHistory` with an independently retained content lease, caches the result under `request_id`, and returns `{applied: true, restore}`.
   - On `outcome: "failed"`, the service calls `Engine.ReportApplyResult(Token, Failed, ErrorCode)` without advancing the baseline and releases non-held leases.
   - A write whose completion request times out, disconnects, or meets a new service generation has an uncertain outcome; the panel must report failure without injecting paste input or automatically replaying the write.
5. **File lease release**: `release` is idempotent. When `service_id` and `token` match the currently held panel file lease and `current_paths` no longer match the held file paths, the service calls `Engine.ReconcileClipboardFiles(current_paths)` and releases the held panel lease.

On macOS, `POST /v1/desktop/notifications/enable` returns a boolean identifying whether the daemon accepted fallback notification responsibility, and `POST /v1/desktop/notifications/disable` releases it. In normal Desktop mode, the running tray process owns native system notifications (foreground presentation, click-to-navigate, and badge updates) and disables any prior daemon notification subscription. In lightweight mode without a running tray, Desktop opts in a bundled service for the active console user. An enabled bundled service subscribes once per daemon generation, honors `desktop.notifications` and the current Desktop language, presents foreground banners, and submits only new pairing events to the native notification center. System authorization is requested in response to the first pairing notification. An unbundled, retiring or CLI-temporary service declines responsibility. Neither endpoint nor the daemon logs notification text.

## Desktop updates

The [network proxy](local-service-config-contract.md#network-proxy)
applies to scheduled and manual feed checks, signed metadata, mirror
lookups, Range probes, resume, patches and full archives. The Update role
uses the same profile for direct downloads and for a full archive after
daemon shutdown. Private IPC stays local. The proxy never changes URL
admission or artifact verification.

`POST /v1/desktop/update/register` accepts the current numbered Desktop version and its public archive verification key. An eligible Desktop installation registers once per service generation. The [release contract](release-contract.md#numbered-desktop-updater-and-delivery) defines eligible installation sources. The service checks soon after registration and then daily when automatic checks are enabled. A successful manual check resets that schedule. Requests for the same registered identity and settings can share an in-flight periodic check. The service retains the preferences in the existing `updater.json`.

`POST /v1/desktop/update/check` accepts the current Desktop version and public verification key and returns a manifest and an opaque selection token. The service uses the fixed release origin, the configured channel, the service host target, and the current Desktop language. A manual check reads the latest valid channel setting before fetching. The caller supplies the installed identity only. The returned manifest carries the original signed envelope as `signedManifest`. Desktop rechecks the signature and artifact fields against its packaged key and native target before accepting either a fresh or cached selection. Selections never cache regional mirror addresses. The process downloading the archive resolves and verifies the [mirror list](release-contract.md#numbered-desktop-updater-and-delivery) at download time.

`GET /v1/desktop/update/status` returns the check and download preferences and the available version. `POST /v1/desktop/update/preferences` updates supplied preferences or the skipped version. `POST /v1/desktop/update/candidate` returns the cached eligible candidate for the registered identity without querying the feed. When no candidate is available, it returns an empty selection. These endpoints reject CLI-temporary and retiring services. macOS also requires an active console session.

Archive and delta GET requests may opt into download progress with
`Unic-Update-Progress: bytes`. The service sends HTTP 102 interim responses
with `Unic-Update-Progress` set to the decimal number of retained bytes.
The client uses the verified selection's size as the total. Offsets exclude
probes, include resumed prefixes and can return to zero on a clean retry.
Completion still requires a successful final response and verification.
Requests without the header receive only the final response.

`GET /v1/desktop/update/delta/{token}` streams only the [signed patch](release-contract.md#numbered-desktop-updater-and-delivery) matching the selection’s registered Desktop version. It accepts no caller-selected URL. The same admission and transfer lock apply to both objects. An expired token or absent patch returns 404. Transfer or verification failure returns 502. Desktop verifies the received bytes again. The archive remains available under the same token. Desktop reconstructs the installer’s delta offer only from the verified signed envelope. Desktop also takes the archive and patch `signature2` values from that envelope. Ignore independent delta offers and file signatures in the local response.

`GET /v1/desktop/update/archive/{token}` streams the selected archive after verifying its size, digest, signature and embedded numbered release identity. The daemon admits one feed query or archive transfer at a time. Periodic checks do not replace the active manual selection token. macOS Desktop verifies the completed local transfer with its embedded public key. Windows and Linux Desktop retrieve and verify the selected archive directly. On macOS the initial download also supports a patch through unicd. Approved preparation can stop unicd. If reconstruction then fails, Desktop downloads the same signed full selection directly. No fresh channel selection or second confirmation is allowed. A download failure before preparation leaves Desktop processes running.

## Export and CLI behavior

Global flags `-p`/`--profile NAME` (env `UNIC_PROFILE`) and `--json` apply across CLI commands. Named profiles resolve to `<UserConfigDir>/unic-<name>` (or `unic-development-<name>` in development builds), keeping Unix socket paths short; explicit `--profile` overrides `UNIC_HOME` and `UNIC_SOCK`, while `UNIC_HOME` overrides `UNIC_PROFILE`. `unicd` also accepts `--profile NAME`.

`unic init [--name NAME] [--fresh] [--json]` is the primary first-run initialization entry point. `unic daemon start [--foreground] [--no-clipboard]|stop|restart [--no-clipboard]|status|logs` manages a standalone `unicd` generation without implicitly stopping a `desktop`-owned or `cli-temporary` generation. `unic status [--json]` probes the local socket read-only without launching a temporary service. `unic profile [list|path]`, `unic doctor [--json]`, and `unic completion <bash|zsh|fish|powershell>` operate locally without starting `unicd`.

Both `unic` and `uniclip` generate scripts that register both names. Successful generation writes only the script to stdout. Unsupported shells return 2 and list supported shells on stderr. Help, version, script generation and completion callbacks work without a service. Generation and callbacks use static command metadata and never inspect profiles, user configuration or runtime data. Public text help and completion omit development commands. The JSON catalog retains their lifecycle declarations for compatibility.

With terminal stdin and stderr, bare `unic send` opens a content and destination picker. `-i` or `--interactive` also opens the destination picker for supplied input. Explicit interactive mode rejects `--to`, JSON, redirected stdin or stderr and dumb terminals. Piped input without `-i` still reads stdin. Selecting devices, all devices or a transfer code uses the existing named, broadcast or temporary send path respectively. No submission occurs until Enter confirms a destination. Esc or Ctrl+C in the picker exits 4 without sending. `-f` submits local file references; `--png PATH` imports PNG.
`unic dev submission REQUEST_ID` queries a result. `unic recv list|show|dismiss` exposes transient receives.
`unic device rename ID [NAME] [--clear]` updates or clears a custom peer name via `PATCH /v1/peers/{id}`. `unic device suggest [list|pair|ignore|restore]` manages introduced candidates (retaining `suggestions` and `suggest-*` aliases). `unic channel pair|add|pause|resume|remove` manages external channels.
`POST /v1/peers/{id}/reconnect` accepts only `{"revision": N}` with a positive current revision. It calls `ReconnectDevice` and returns the updated peer. The caller must refresh before another reset. A successful request does not guarantee that the remote device is online.
`GET /v1/status` and `unic status --json` expose the Engine's `sync_compatibility` result in trusted peer entries. `PATCH /v1/peers/{id}` returns the same result when renaming a trusted peer. The `peers` event tells hosts to refresh status. The CLI text list includes update guidance and the last confirmation time when the guidance comes from a cached report. External channels omit `sync_compatibility`. See the [Engine device projection](engine-contract.md#5-配对与设备).
`unic history action ID KEY [--apply] [--request-id KEY]` separates execution from application.
`unic dev copy`, `paste`, `history use`, and Action `--apply` require desktop abilities.
No adapter yields `unavailable`; unsupported capabilities yield `unsupported`; denied access yields `permission_denied`.
Every command and subcommand accepts `-h`/`--help` locally (exit 0) without requiring profile initialization or acquiring a service.
CLI success exits 0. Operation failures exit 1. Usage, flag, and unknown-command errors (and invoking `unic` with no command) exit 2.
See [CLI initialization](local-service-config-contract.md#explicit-cli-migration-initialization) for exit 6, the JSON `reason` on stderr and commands available before setup.
Submission and Action JSON expose stable codes and independent commit/network/application results.

`unic history export ID --output DIR` executes in the CLI process.
It streams every part into an `os.Root` rooted at DIR, uses exclusive creation, and rejects unsafe names.
Directory snapshots use the [directory export contract](directory-contract.md#cli-snapshot-export), including distinct root containers and rollback. Directory references require an explicit snapshot first.
For other content, file parts retain their declared names; representations use `part-N.txt`, `.html`, `.png`, or `.bin`.
Duplicate names, existing files, symlinks at output file names, and path escape fail instead of overwriting.
A failed export removes only files created by that export.
Exported copies belong to the user and are independent of Engine cleanup.

## Service lifecycle

`GET /v1/service` returns `{id,pid,directory,mode,started_at_ms,leases,retiring}` on the owner-only local socket.
`id` is a random 128-bit generation identifier. `directory` is the service state-directory identity.
`mode` is `standalone`, `desktop` or `cli-temporary`. `leases` counts live CLI usages. `retiring` is true once admission is closed.
`POST /v1/service/stop` accepts `{id}` and rejects a mismatched generation with HTTP 409.
A successful response flushes `{ok:true}` before requesting service cancellation.
It acknowledges shutdown admission, not completion. Socket removal follows Engine closure and lock release.
The caller waits for socket removal before starting a replacement.
No lifecycle endpoint is exposed over TCP. Socket permission remains the same-user authority boundary.
A launcher does not stop a service whose reported directory differs from its selected profile.

### Lifetime modes

- `unicd` (standalone) ignores stdin. CLI commands borrow it and never stop it.
- `unicd --desktop-owned` reserves stdin for an anonymous tray-lifetime pipe. Empty EOF, a read failure, a wrong marker, a truncated marker or extra bytes retire and cancel the service, including after abrupt parent death. Only the exact `unic-desktop-release-standalone-v1\n` message followed by EOF releases the exclusive owner. The lifecycle mutex changes the same non-retiring generation from `desktop` to `standalone`; Engine, PID, generation, directory and history remain unchanged. A retiring generation cannot be released. CLI commands borrow this generation and never stop it.
- `unicd --cli-temporary` reserves stdin for the launcher's initial ownership pipe and lives while at least one lease exists.
- The OS login entry uses internal `unicd --login ABSOLUTE_PROFILE_DIRECTORY`. It selects the default socket of the registered profile and uses the same transition lock as the other launchers until the service listens. It exits successfully when a persistent generation for that directory is already ready. It waits for a temporary or retiring generation within the startup budget. It does not stop that generation or a listener with an unknown identity.
  An invalid argument list exits with code 2.

The macOS bundle may activate its canonical default profile using the
internal `unicd --launch-agent` entry. This entry requires launchd and a
signed same-user activation matching the installation and default directory.
A job cannot choose a different profile or arbitrary environment from an
XPC message. The launcher retains the transition lock during activation.
The agent checks in without acquiring that lock a second time. Readiness
requires the service PID, directory, ownership mode and a non-retiring
generation on the local socket. A failed activation never authorizes a
second direct launch for that request.

The desktop owner passes the read end of its anonymous pipe through XPC
for an agent launch. It keeps the writer. The same marker and EOF contract
applies as for inherited stdin. A separate pipe reports agent exit. A
timeout does not authorize signaling a system-managed PID. The job label
and Mach service name are scoped to the bundle identifier. Only the
default profile uses this job. Explicit custom homes and sockets outside
the default location retain their existing launch policy.

Both Desktop modes use the same tray service-acquisition policy. An existing same-profile standalone generation is borrowed without replacement or an owned-service handle. If no service is running and the profile's CLI login entry is enabled, Desktop starts a standalone generation so either login order has the same service lifetime. Otherwise Desktop starts a desktop-owned generation and retains its lifetime pipe. A live desktop-owned generation and a CLI-temporary generation are refused without stopping them. A retiring generation receives a bounded acquisition retry. GUI and quick-panel processes never own this service pipe. Explicit Desktop Quit never stops a standalone generation.
The tray can release its owned generation when lightweight GUI closure ends Desktop integration. `Process.Detach(ctx)` writes the fixed marker once and closes its writer. It confirms release only through `GET /v1/service` reporting the original generation, PID and directory as non-retiring `standalone`. A repeated detach queries that original identity; it never writes a second marker. A timeout or lost response remains uncertain. It never authorizes a service stop, kill, replacement or retry against another generation. Cleanup after confirmed detach is a no-op for the released service; cleanup after an unconfirmed attempt refuses to stop or kill it. Independent service acquisition has no owner handle and never uses this protocol.

If CLI login startup was enabled after the tray acquired its owned generation, the tray checks that registration under the transition lock on exit. It uses the same exclusive-owner release protocol to retain the service. If the registration cannot be inspected, a receipt from the login entry can confirm reuse of the exact current generation.

A direct `unicd` start meets the exclusive profile lock. It does not take over active temporary clients.

### Exclusive owner release failure specification

Specified before implementation: release must retain the same generation, PID,
state directory and durable history. A normal EOF or owner crash must still stop
a desktop-owned service. A truncated or unrecognized release marker must stop it.
A valid release must not revive a retiring generation. Only the exclusive inherited
pipe can release ownership. A repeated or uncertain detach must only query the
original generation; it must never kill, restart or stop a replacement generation.
After confirmed release, normal owner cleanup must leave the standalone service
running. Borrowed standalone services have no owner handle and are never stopped.

### Usage leases

A lease admits one CLI invocation to exactly one generation. The open HTTP response is the lease.

| Method and path | Request | Result |
|---|---|---|
| `POST /v1/service/leases` | `{id}` (generation) | 200, then a held stream whose first line is `{"lease":"<local id>"}` |
| `DELETE /v1/service/leases/{lease}` | `{id}` (generation) | `{"last":bool}`; `last` is true when this release retired a temporary generation |

Closing the stream releases the lease, including when the client process is killed.
There is no durable counter, lease file or idle timer. A lease identifier is local control material and never enters logs, telemetry or status output.
A mismatched generation returns 409 with reason `generation_changed`. A generation that closed admission returns 409 with reason `retiring`.
The service admits at most 64 leases (`servicelifecycle.MaxLeases`). More requests return 429 with reason `resource_exhausted`. Capacity returns after release.
Leases exist in every mode. Only a `cli-temporary` generation retires.

A temporary generation starts owned by its launcher. The service does not exit while that claim exists.
The first admitted lease replaces the initial claim. The launcher then closes its ownership pipe.
If the pipe reaches EOF before any lease is admitted, the initial claim ends and the service retires. This covers a launcher that dies before readiness.
The last release of a temporary generation closes admission and answers `last:true` before the service cancels itself. Admission and last release are decided under one lock:
a client either obtains a lease in the live generation or receives `retiring` before it submits business work.
After `retiring` or `generation_changed` a client retries acquisition only. It never repeats a business request.

### Launcher rules

1. A launcher performs local argument parsing first. The `recv` source shape (6-digit code or transfer link) is also checked locally. State-dependent validation, and resolving a code, occur in the service and can fail after acquisition. A service is acquired by the first service request, not earlier.
2. It takes the profile transition lock (`service-transition.lock`, shared with desktop startup), probes `GET /v1/service`, and holds the lock only for probe, optional launch and lease admission.
3. An authoritative absence (no listener) permits launch. EOF, unexpected EOF, connection reset and broken pipe during control-plane probing or lease admission are retried within the acquisition budget before any business request. This does not authorize replay of business requests. A timeout, a permission error, an unrecognized listener and a different `directory` are errors. The launcher never unlinks a socket or kills a process in those cases.
4. It resolves `unicd` beside its own executable. It never searches PATH. The child receives `UNIC_HOME` and `UNIC_SOCK` explicitly, its own detached session, and the initial ownership pipe as stdin. Child output goes to `cli-daemon.log` in the state directory (truncated at each launch).
5. Readiness requires the launched PID, the profile `directory` and `mode: cli-temporary`. Socket existence is not readiness. Exit code 75 is retried every 100 ms inside the startup budget.
6. After the first lease, the launcher closes the ownership pipe. The generation then lives by leases only.
7. On release the client sends `DELETE` and waits for the generation to stop only when the answer is `last:true`.
   A launcher that created the generation, and only that launcher, may kill that process after the graceful budget. A borrower reports the failure instead.

Frozen budgets (client side): probe 1 s; acquisition including retirement wait 45 s; one launched `unicd` becoming ready 30 s;
last-user graceful stop 12 s plus 5 s after a forced kill of the launcher's own child; one non-streaming request 60 s, starting after acquisition.
The event stream, `dev watch`, invitation and override sessions are not subject to the 60 s request deadline.
Cleanup uses its own context even when the command context is cancelled.

### Operation observation

`GET /v1/operations` returns the Engine `Operation[]` retained by this generation (newest first) and supports optional filters `active=true` (in-flight send/receive operations and recently completed sends) and `history_id=<id>`.
`GET /v1/operations/{id}` returns the Engine `Operation` for an operation created by this generation. Operations are in memory and do not survive restart. Send operations include optional `history_id` and per-target `receipt_stage` and `progress` snapshots; receive operations include `receive` progress snapshots (both without filenames or paths). LAN Direct receive operations set `receive.transport_route` to `lan_direct`. Throttled `EventOperations` updates emit content-free `operations` events on `GET /v1/events`.
`POST /v1/operations/{id}/discard` requests user-initiated discard of an in-flight receive operation (`engine.DiscardReceive`). It returns `{"ok":true}` (idempotent if already discarded), `404` (`not_found`) for unknown IDs, `400` (`invalid_argument`) for non-receive operations, and `409` (`conflict`) if the receive already committed.
A command that initiates a send waits only for the operation it created. `SubmissionResult.SyncDisposition=queued` is not completion.
The client polls every 200 ms until the operation is done, its 60 s observation budget expires, or the command is cancelled. LAN Direct data activity renews the observation budget. The command reads the operation update time separately from the receiver-verified progress count. It never resubmits.
Reported result values are `success`, `partial`, `failed`, `superseded`, `timeout`, `interrupted` and `none` (no operation: disabled, no backend, no target). An operation-query error produces an internal `unknown` result, but the handlers return the error before emitting the send report; the CLI exits 1. The local commit may already exist.
Local commit and network outcome stay separate. `send --json` prints `{submission, send:{outcome, operation?}}`.
Exit code 4 means committed but not fully completed: `partial`, `failed`, `timeout` or `interrupted`.
`success`, `superseded` and `none` exit 0. After a timeout under a temporary service the message states that the service is stopping and that referenced files stay in use until the command exits.
Under a persistent service it names `unic dev submission REQUEST_ID`.

By default, the client gives selected paired devices a connection opportunity before a send. It polls status every 200 ms while a selected device is offline and fewer than 10 s have passed since the service generation started. For broadcast, it considers all paired devices. The same rule applies to every service generation.

An explicit `--connect-timeout` uses the peer connection status before dispatch. For named targets it waits for every selected device. For broadcast it waits for at least one connected paired device when paired devices exist. A positive timeout can end the command before submission. Use `--connect-timeout 0` to submit immediately and let Engine evaluate available routes, including an independently approved LAN session while Tailcat is disconnected.

### Session commands

| Command | Under a temporary service | Under a persistent service |
|---|---|---|
| `dev watch` | Holds a lease for the stream. A stream that ends without cancellation exits 4 (`stopped or was replaced`). | Same. |
| Interactive `pair`, `device add` (no arg, CODE, or TICKET), `device approve` (0–1 arg) | Holds a lease through code/QR wait, fingerprint review, and up to 2 minutes for a connection after local approval. | Uses the same interactive review and connection wait. |
| Noninteractive `device add ADDRESS` or `device add CODE` with approval pending | Waits up to 2 minutes for the peer to connect. Connected exits 0. Pending, removed, interrupted or stopped exits 4. | Returns after the pending request is recorded. |
| Noninteractive `device add` / `pair` (no argument) | Holds the lease until the invitation expires, is used, is cancelled or is replaced by a different code. | Returns after printing. |
| `device addr` | Prints the address and notes on stderr that it works only while a service runs. | Returns after printing. |
| `dev logs level LEVEL --for D` | Holds the lease until that override expires or is reset or replaced (its `expires_at_ms` changes). | Returns after acceptance. |

An older command's exit never withdraws a newer invitation or override: a command compares the code or the expiry it created.
The held duration is announced on stderr. Stdout stays the command result.

Interactive pairing (`pair`, `device add`, and 0–1 argument `device approve`) requires a terminal on stdin and text mode. When issuing a code in a terminal, the CLI displays the 6-digit code and a compact local QR code (unless `--no-qr` or the terminal is non-color/narrow), waits for the joining device, and transitions inline to fingerprint review. On both sides (and for ticket joins and interactive `device approve`), the CLI displays the full 8-group fingerprint and pending approval snapshot. It submits that snapshot only after the user enters `y` (`yes`). Entering `r` (`reject`) rejects the pending request and exits 0. A revision conflict requires a new confirmation. Enter, `n`, EOF and Ctrl+C during confirmation exit 4 without approving or revoking the request. A piped `y` follows the noninteractive path.

Local approval is independent of approval on the other device. Successful interactive completion requires an authenticated connection. When the CLI submitted an approval snapshot, it requires a connection (or newly recorded active timestamp on an authorized binding) from that snapshot. A connected result exits 0. Removal, timeout or interrupted waiting exits 4. A timeout after local approval reports that the local approval succeeded and the connection did not open.

### Temporary transfer routes

| Route | Meaning |
|---|---|
| `POST /v1/transfers` `{snapshot}` | Start an offer. Returns `{id, state:"waiting", link, code?, expires_at_ms, items, bytes}`. Only this response carries the link and code. Limits: 20 MiB, 50 items; larger content is 413 `limit_exceeded`. |
| `GET /v1/transfers/{id}` | `state` is `waiting`, `sending`, `delivered`, `failed` (with `reason`), `expired` or `cancelled`. A finished transfer stays queryable for 5 minutes. |
| `DELETE /v1/transfers/{id}` | Cancel. |
| `POST /v1/receive` `{source}` | Pull from a 6-digit code or a link. A 90 s budget covers dial/pull after ticket resolution; subsequent file placement is outside that context; the CLI exempts it from the 60 s request deadline. Returns `{items:[{kind,name,mime,size,text?}]}`. Failures carry reasons `invalid`, `expired`, `rate-limited`, `unavailable`, `pairing_code`, `busy`, `too-large`, `integrity`, `peer-cancelled`, `timeout`, `connection-lost`. |

The sender reports `delivered` only after a successful hash-verification ACK. The receiver sends that ACK before host file placement and `TransferInbox.Complete`; delivery does not prove history persistence or clipboard application. Receive completion remains subject to pipeline policy.

`POST /v1/submissions` accepts `device_ids` to limit a send to paired devices. `send` without `--to` holds its command (and a temporary service) until the offer is delivered, fails, expires or the user interrupts; an offer that did not deliver exits 4.

### Exit codes

0 done; 1 operation failed; 2 usage, flag, or unknown-command error (or no command); 3 migration partial; 4 committed but not fully completed; 5 command done but stopping its temporary service failed; 6 profile not initialized.

A directory-in-use startup failure exits `unicd` with code 75.
Other daemon startup failures exit 1. Invalid daemon arguments exit 2.

### Command requirements

Every leaf command declares one requirement in `app/service/cmd/unic/requirements.go`: `local`, `service`, `service+clipboard` or `offline`.
Aliases resolve to the same leaf. `history action` becomes `service+clipboard` with `--apply`.
`unic help --json` prints the catalog. Text help lists commands without requirement badges or lifecycle-window descriptions. This is a known help gap; the declarations still control dispatch.
A `local` command receives a client that fails on any request. `offline` (`migrate`) never starts or stops a service; its target-profile lock decides.
`service+clipboard` commands acquire the service, then the existing adapter errors apply (`unavailable`, `unsupported`, `permission_denied`). The CLI never starts a GUI.
Locally detected syntax, arity and flag errors are reported before any service starts. Values that need service state, such as a configuration key, are checked after acquisition. `recv` source shape is validated locally; resolving a code and rejecting a pairing code happen after acquisition.


## Product analytics ownership

The service owns one PostHog analytics generation and random identifier per profile.
Registration may carry a 16-character alphanumeric `launch_id` for a pending Desktop process startup. The client omits it after the first successful ready acknowledgement, including later reconnects. The service keeps only the last ready launch key to suppress duplicate ready calls and retries after an uncertain acknowledgement. Registration without a launch key is valid and does not announce a new Desktop startup. The launch key is local-only and never enters telemetry.
The adapter never receives the analytics identifier or ingestion token.
Action, send, pairing and explicit history-application events come from authoritative Engine completions, not activity notifications.
`GET /v1/diagnostics/telemetry` includes analytics health and pending/loss counters, with no identity or credential values.
`POST /v1/diagnostics/resource-sample` accepts bounded (<= 1 KiB) anonymous resource samples from Desktop roles (`tray`, `gui`, `quick_panel`) using strict flat JSON validation with no unknown or duplicate keys. When metrics upload is disabled, the endpoint discards the sample and returns HTTP `204`. When the service is shutting down, it returns HTTP `503` (`unavailable`). Malformed JSON, unknown/duplicate fields, oversized payloads, or invalid enum/numeric bounds return HTTP `400` (`invalid_argument`).
`POST /v1/diagnostics/quick-panel-sample` accepts bounded (<= 1 KiB) anonymous Quick Panel latency, action, session, search, and preview samples using the same strict flat JSON validation, HTTP `204` disabled/cli-temporary discard, HTTP `503` shutdown behavior, and HTTP `400` (`invalid_argument`) rejection semantics.
See the [observability contract](observability-signals-contract.md#10-posthog-product-events).

## Offline log archive

`unic dev logs export [--output FILE]` and Desktop diagnostic export work
before CLI initialization, while a migration receipt is pending and with
`unicd` stopped. Neither starts a temporary service. A reachable service can
provide safe summaries through bounded read-only queries. The CLI prints the
absolute path on success. See the [offline export contract](observability-contract.md#12-offline-local-log-export)
for destination rules, archive contents, limits and snapshot consistency.

## Nearby pairing

`POST /v1/nearby` accepts one JSON object (up to 4 KiB). The service forwards the Engine `NearbyRequest` and returns `NearbyState` on success. Unknown fields, unsupported actions and invalid field combinations return HTTP 400.

| Action | Required fields besides `action` | Effect |
|---|---|---|
| `open` | None | Replace the current foreground window. Return its opaque `window` immediately. The initial `label` may be empty. |
| `status` | `window` | Read the current snapshot without extending the 120-second lifetime. |
| `select` | `window`, `handle` | Start identity verification for one live observation from this window. |
| `close` | `window` | Stop discovery and unfinished pairing. Established connections survive. |

The snapshot contains `window`, `label`, `expires_at_ms` (Unix milliseconds), `status`, `peers` and optional `peer_id`. Each observation contains `handle`, `instance` and `label`. Only the handle selects an observation. Never treat a temporary label as a pairing code, an identity or an authorization.

Poll only while the sheet is active in `scanning`, `ready`, `duplicate`, `connecting` or `review`. Enable selection only in `ready`. Either device can initiate. In `review`, match `peer_id` to the pending device ID carrying a nonempty `lan_request_id`. Follow the scoped LAN approval flow below on each device. Wait for the matching snapshot if it has not arrived yet. Only `connected` confirms success. Stop polling on `connected`, `failed`, `denied`, `expired` or `closed`.

Close the window on exit or before an explicit refresh. Discard late responses from previous windows. Never reopen automatically on expiry.

## Device approval

For the difference between reading `GET /v1/status` and issuing a ticket
with `POST /v1/pairing-ticket`, see the [desktop host rules](engine-contract.md#11-桌面宿主).

For a code or ticket pair, send the reviewed `fingerprint`, device `revision`
and complete pending `bindings` list (each with `id` and `revision`) to
`POST /v1/pending/{id}/approve`. The [handler](../../app/service/internal/server/server.go)
rejects malformed or incomplete requests with HTTP 400. A fingerprint or
revision conflict returns 409. Refresh the device and let the user review it again.
The optional [pairing scope](device-contract.md#unified-device-pairing) uses
`pairing_scope`. Omitting it keeps the reviewed paths. Do not combine it with a LAN request.

## Scoped LAN requests

Desktop requests review support when starting the adapter via `POST /v1/desktop/clipboard/enable?auto_lan_review_v1=1`. Absence means false. A live adapter declares `auto_lan_review_v1` in its host capabilities. Clear the declaration on lease loss. Without opt-in there is no new automatic review. An automatic request appears on the trusted peer without opening Nearby. `lan_request_automatic` is an optional response-only boolean, independent of `lan_request_sent`. Display LAN only and explain that declining stops automatic invitations. The CLI can decide the same live request. Never infer approval from a disappearing request or an existing cross-network session. Old IDs expire on restart.

A pending peer may carry `lan_request_id`, `lan_request_expires_ms`, `lan_request_sent` and `trusted`. Keep the request attached to the existing device. A trusted key on this proven connection needs no new fingerprint comparison. A pending identity still requires the full matching fingerprint.

Restore starts automatically. The old empty-ID restore action is invalid. A trusted peer in pending with `lan_request_restore` and no positive `lan_request_expires_ms` is awaiting verification. Its opaque `lan_request_id` permits rejection only. Refresh after every change. The refusing endpoint may send `{"revision":3,"lan_action":"rearm","lan_request_id":"<lan_rearm_id>"}` with the latest local token, without bindings, scope or fingerprint. An enabled retained LAN path remains selectable for an active restore. Both parties must approve.

Use `POST /v1/pending/{id}/approve` with the displayed device revision, request ID in `lan_request_id` and `lan_action`. For `allow`, include the selected binding IDs and revisions. For `reject` or `cancel`, omit bindings. Never use the device rejection or unpair endpoint to decline a LAN request. A successful response acknowledges the decision with the device ID and reviewed revision. Refresh pending and peer state to observe bilateral approval. Discard expired snapshots and require another user decision on a new request.

The CLI prints `lan:<request>` for this scope. Use `device approve lan:<request> lan|tailcat|both [fingerprint]` or `device reject lan:<request>`. A scripted approval acknowledges local input only. Interactive LAN review selects LAN Direct alone. Other hosts pass the same reviewed selection. No host can select an unavailable path or authorize one from an endpoint observation.

## Plugin management

The private service accepts a 4 KiB JSON `POST /v1/plugin-management` using `api.ManagementCommand` and returns `api.ManagementSnapshot` with `Cache-Control: no-store`. Supply an enabled instance, profile `instance-display-wait-v1` and a fresh high-entropy authorization per interaction. Keep this capability in memory across requests. Describe supplies the subject revision and available IDs. Include the subject on subsequent calls. Start, submit and cancel require distinct request IDs. Read returns the current run. Only `reveal` with the original authorization, run and revision consumes display data. A lost reveal requires a new interaction. No clipboard access or implicit policy changes are allowed.
