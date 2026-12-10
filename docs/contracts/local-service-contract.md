# Local service and desktop adapter contract

## Scope

`unic` and `unic-desktop` communicate with the single `unicd` that owns a private state directory.
The protocol uses HTTP over the existing owner-only Unix socket, including AF_UNIX on supported Windows hosts.
The control API runs only on the private socket. Socket access grants same-user control; an adapter session is a concurrency mechanism.
Protocol version remains 1.

### Desktop runtime dependencies

Desktop runtime code must never invoke `unic` to perform a Desktop operation. This rule applies to every Desktop role on every supported platform. It covers bundled and standalone copies, aliases such as `uniclip`, and calls through a shell, wrapper, or helper process.

Share in-process logic through internal Go packages. Use the documented local service protocol for operations owned by `unicd`. Keep command-line arguments, CLI initialization checks, and CLI exit codes at the CLI entry point.

## External clipboard API

The separate `/ext/v1` listener exposes clipboard operations to local programs.
Configure it in Desktop Settings > External API or in the active profile's
`config.toml`. A missing table has the following defaults.

```toml
[external_api]
enabled = false
listen = "127.0.0.1:17420"
allow_read = true
allow_write = true
```

The listener accepts `127.0.0.1`, `localhost`, `[::1]`, or `0.0.0.0` with a
decimal port from 1 to 65535. `localhost` binds to `127.0.0.1` without name
resolution; `0.0.0.0` binds all interfaces for trusted LAN access.
The configuration takes effect immediately for `standalone` and `desktop`
generations. Changes to the address or permissions restart the listener.
Disabling it closes existing connections. Binding failure is reported as a
saved-but-not-applied configuration error (and surfaced on `ConfigState` via
runtime-only `listening` and `listen_error` fields). The private control socket
remains available. A `cli-temporary` generation always skips the listener. When
disabled, the service allocates no listener, request buffers, event queues,
subscriptions, file watch, or timers. Explicit token commands still work.

Every request requires `Authorization: Bearer <token>`. On loopback listeners
(`127.0.0.1`, `localhost`, `[::1]`), accepted Host values are
`127.0.0.1:<port>`, `localhost:<port>` and `[::1]:<port>`. When explicitly
bound to `0.0.0.0`, any valid Host matching the configured port is accepted.
A nonempty Origin or an invalid Host returns 403. Responses carry no CORS
headers. Query credentials are rejected. Missing or invalid credentials return
401. Control, history, configuration, plugin, and lifecycle routes stay on the
private socket. Error bodies expose a fixed `reason` and a generic `error`.

`unic api token show` prints the current token, creating it when needed.
`unic api token rotate` replaces the 256-bit token atomically and revokes
existing event streams authorized by the old token. Desktop and local clients
may also manage the token over the owner-only control socket using
`GET /v1/external-api/token` (read without creating), `POST /v1/external-api/token`
(read or create), and `POST /v1/external-api/token/rotate` (rotate and revoke
active streams); all token responses carry `Cache-Control: no-store`. The CLI
can rotate the token file directly while the daemon is stopped. These commands
never start a daemon.
The token is kept in the private profile file `external-api.token`, with mode
`0600` on Unix and a current-user ACL on Windows. It is
excluded from configuration, events, logs, telemetry, and diagnostic bundles.

| Method and path | Access | Result |
|---|---|---|
| `GET /ext/v1/health` | Bearer token | `{ok,capabilities:{read,write,system_clipboard}}` |
| `GET /ext/v1/clipboard` | `allow_read` | JSON metadata or the selected text or PNG representation |
| `GET /ext/v1/clipboard/parts/{index}` | `allow_read` | Content stream with length, MIME and attachment disposition |
| `PUT /ext/v1/clipboard` | `allow_write` | `{ok,mode,seq,client_write_id,sync_disposition}` |
| `GET /ext/v1/events` | `allow_read` | SSE metadata stream |

### Clipboard reads

Use `source=system` (the default) to read the active clipboard adapter. A
missing adapter returns 503 with `clipboard_unavailable`. Use
`source=received` to read the newest transient Received record. Add
`ref=<receipt_id>` to read a specific record. Received has a default 30-minute
TTL and holds up to 32 records. Use `source=auto` to select system when an
adapter is ready and Received otherwise. An empty result returns 204.

The default representation is `application/json` with
`{source,ref?,seq,parts:[{index,kind,name?,mime,size}]}`. The Received result
includes an opaque `ref`. Use `Accept: text/plain` or `Accept: image/png` to
stream an available representation directly. HTML and files can be read by
part index. System results carry an opaque sequence in `ETag`. Pass that value
in `If-Match` when downloading a system part. A changed clipboard returns 409
with `clipboard_changed`. Received part downloads use the same receipt
reference. File names are restricted to safe display names. Directory
selections and local paths are outside the API.

### Clipboard writes

`mode=auto` (the default) uses the current adapter when available and commits
through Engine otherwise. `mode=system` requires a ready adapter.
`mode=sync` commits through Engine without changing the OS clipboard.
`sync=false` requests a local-only commit. Standard synchronization and history
policies apply. After a verified OS write, a commit failure is represented by
`sync_disposition: "failed"`. A successful response does not establish remote
receipt or application.

| Content-Type | Body | Limit |
|---|---|---|
| `text/plain` | UTF-8 text | 4 MiB |
| `application/json` | One or more of `text`, `html`, `png` (base64) | 4 MiB |
| `image/png` | PNG bytes | 16 MiB |
| `multipart/form-data` | One or more `file` fields, optional `mode` and `sync` fields | 64 MiB and 20 files |

The Engine content and any configured per-file limit also apply. A zero per-file setting keeps the separate HTTP body limit in force. Filenames containing path
separators, traversal markers or control characters are rejected.
Multipart staging is removed when the request finishes or the listener stops.
Listener startup clears staging left by an interrupted enabled generation.

An optional, nonempty `Idempotency-Key` can be at most 128 bytes. Repeating a
key with identical decoded content and write options returns its first result.
Different content or options return 409. Each listener retains up to 1024
keys. Completed records expire after 30 minutes. A new listener starts
with an empty cache. A missing response can leave an uncertain OS write
outcome. Retrying the same key within its lifetime never replays that write.

### Clipboard events

The stream uses `text/event-stream`, `Cache-Control: no-cache` and
`X-Accel-Buffering: no`. A `ready` event includes the current `seq` and
`capabilities`. A `clipboard.changed` event carries `seq`, `source`, `origin`,
`kind`, `formats`, `part_count`, `timestamp_ms`, the Received `ref` when
applicable, and the `client_write_id` for a system write from this interface.
Clients fetch content explicitly using the read endpoint. Event frames carry
no clipboard bytes, file names, local paths, or credentials.

Changed events carry an SSE ID. The listener retains 64 changes for
`Last-Event-ID` replay. Per-connection queues hold up to 32 events. An expired
cursor or a queue overflow returns `resync` with the current `seq`. Re-read the
clipboard before continuing. A comment heartbeat is sent every 20 seconds.
The limits are four concurrent reads, four concurrent writes, and eight event
streams. Excess requests return 429. Ordinary reads, writes, and individual
event frames have an eight-second deadline.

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

A snapshot has `Parts` with `Format` and base64 `Data`, and `Files` with absolute `Path`, `Name` and `Size`.
File paths refer to same-user local files. Engine imports stable references, checks changes on reads, and owns no source file.
A request body is limited to 96 MiB. Representation and file limits also follow the Engine content contract.
No operation interprets newest history as the current system clipboard.

The caller supplies a nonempty submission `request_id` of at most 128 bytes.
The service admits at most 1024 explicit request records and expires completed records after 30 minutes.
The service compares the submitted snapshot digest before importing it again.
A retry with an identical snapshot returns the first result. A different snapshot conflicts. The host cache hashes the snapshot, history ID, `local_only`, `suppress_cue`, presence/order of `device_ids` (distinguishing omitted from empty `[]`), and ordered device selection. Changing any of them conflicts. The async wait preference does not change the request identity. When `local_only=true`, network dispatch is skipped while local processing and history policy still apply; `local_only=true` is mutually exclusive with `device_ids` (whether empty or non-empty) and `history_id` and is rejected with `400 invalid_argument` before admission. When `suppress_cue=true`, Action Cue matching is skipped for the committed item (used by host-owned multi-select merge paste). Similarly, `POST /v1/desktop/clipboard/apply` and `POST /v1/desktop/panel-apply/begin` accept optional `local_only=true` to apply an already-committed history item to the local clipboard without triggering restore-sync; `local_only=true` is mutually exclusive with `plain=true` and is rejected with `400 invalid_argument` before any history or clipboard side effect.
Client disconnection does not cancel admitted processing. Service shutdown cancels the waiting host operation.
The CLI prints a generated key to stderr before sending. Scripts that require retry control supply `--request-id`.
The request cache and Engine operation handles do not survive a service restart.
A committed history item and its identity remain durable under history policy.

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

Clients must reconcile authoritative state after interrupted subscriptions and must tolerate missed notifications while a connection remains open. Desktop uses event-triggered reads plus five-second background reconciliation. These background reads do not show foreground loading or replace existing content with a loading placeholder. Pure event-only refresh requires a separate reliable recovery contract before periodic reconciliation can be removed.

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

The same session also supports `retain`, `release`, `received`, `dismiss`, `reconcile`, `submit`,
`apply`, `apply-history`, `report`, `restore-sync`, `path`, and `reference`.
These methods use the corresponding Engine DTOs and retain the Engine's single application slot.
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
An `observe` change marked `LocalOnly` retains the snapshot under the ordinary history policy and skips synchronization.
These fields have the [Engine observation semantics](engine-contract.md#8-剪贴板观察应用与防回环).
Only file application leases remain held until the clipboard changes.

Session expiry withdraws Observe/Apply capabilities, fails pending commands, closes an outstanding application,
and releases session-owned leases. Old generations and their late results return `resource_expired` or `conflict`.
A service restart invalidates all sessions, handles and application tokens.
The service does not retain a system clipboard lease across restart.
On reconnect the adapter reads a fresh baseline, does not broadcast that content, and ignores the receipt IDs returned by the service readiness snapshot. A failed receipt snapshot cannot establish readiness.
The adapter never replays disconnected backlog into the system clipboard.
Normal GUI close terminates the GUI process and leaves clipboard capture and application running. Lightweight GUI close also terminates tray and quick panel, unregisters the shortcut, and retains the same service generation after confirmed ownership release. Explicit application Quit stops only an owned service. An enabled service retains its adapter until service exit, including after ownership release and after a borrowing Desktop exits. Manual activation opens the GUI again.

On macOS, Windows and Linux, the local Desktop client or Quick Panel uses `POST /v1/desktop/clipboard/enable` to opt in after setup. An existing standalone service can opt in without changing its generation. A CLI-temporary or retiring service rejects opt-in with HTTP 409. The repeated request uses the same adapter. The first successful response follows the ordinary adapter baseline and readiness barrier. Ordinary service startup is headless and needs no graphical session. Clipboard access requires the active macOS console user, an interactive Windows session, or a local X11 or Wayland session on Linux. The setting is in memory and resets when the service stops.

Linux prefers native Wayland when the compositor exposes `wl_seat` and either `ext_data_control_manager_v1` or `zwlr_data_control_manager_v1` version 2 or later. If native Wayland is unavailable, the adapter tries a reachable local X11 display, including XWayland. An XWayland adapter can observe and apply the selection exposed by the compositor's X11 clipboard bridge. Captures in a Wayland session leave the source application unset. If neither backend is usable on Linux, or the Windows session is unsupported, the enable request returns HTTP 501 with reason `clipboard_unsupported` and observation stays unavailable.

On macOS, native adapter writes use AppKit's current-host-only option. The adapter only confirms application when the native write generation and read-back match. A confirmed snapshot can be pasted locally. Universal Clipboard does not carry these writes to other devices.

The native macOS adapter enumerates explicitly advertised image types in owner order and chooses the first supported encoded PNG, JPEG, or TIFF representation. It captures the selected bytes without AppKit image conversion. PNG has a 64 MiB representation limit; JPEG and TIFF have a 128 MiB limit. An unsupported-only image offer, invalid selected container, over-limit selected representation, or failed image import ends that capture attempt without falling back to another format or advancing the observation baseline. The observer skips the same failed native generation and retries after the clipboard changes. A readable file selection follows the file import flow. An automatic capture stages original JPEG and TIFF images in private temporary files and imports them in-process under the active adapter session. The built-in adapter also completes read commands in-process using the same generation and pending-command checks. The external adapter protocol keeps its 96 MiB request body limit.

Automatic application and explicit history restore of TIFF or JPEG use the original macOS pasteboard type. The adapter reads the bytes under an Engine lease, stages them for native write, and verifies the read-back by size and SHA-256. The adapter removes the staging files after the operation and uses the verified read-back as the observation baseline.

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

`POST /v1/desktop/update/register` accepts the current numbered Desktop version and its public archive verification key. An eligible direct Desktop installation registers once per service generation. The service checks soon after registration and then daily when automatic checks are enabled. A successful manual check resets that schedule. Requests for the same registered identity and settings can share an in-flight periodic check. The service retains the preferences in the existing `updater.json`.

`POST /v1/desktop/update/check` accepts the current Desktop version and public verification key and returns a manifest and an opaque selection token. The service uses the fixed release origin, the configured channel, the service host target, and the current Desktop language. A manual check reads the latest valid channel setting before fetching. The caller supplies the installed identity only.

`GET /v1/desktop/update/status` returns the check and download preferences and the available version. `POST /v1/desktop/update/preferences` updates supplied preferences or the skipped version. `POST /v1/desktop/update/candidate` returns the cached eligible candidate for the registered identity without querying the feed. When no candidate is available, it returns an empty selection. These endpoints reject CLI-temporary and retiring services. macOS also requires an active console session.

`GET /v1/desktop/update/archive/{token}` streams the selected archive after verifying its size, digest, signature and embedded numbered release identity. The daemon admits one feed query or archive transfer at a time. Periodic checks do not replace the active manual selection token. macOS Desktop verifies the completed local transfer with its embedded public key. Windows and Linux Desktop retrieve and verify the selected archive directly. A download or verification error leaves Desktop processes running.

## Export and CLI behavior

Global flags `-p`/`--profile NAME` (env `UNIC_PROFILE`) and `--json` apply across CLI commands. Named profiles resolve to `<UserConfigDir>/unic-<name>` (or `unic-development-<name>` in development builds), keeping Unix socket paths short; explicit `--profile` overrides `UNIC_HOME` and `UNIC_SOCK`, while `UNIC_HOME` overrides `UNIC_PROFILE`. `unicd` also accepts `--profile NAME`.

`unic init [--name NAME] [--fresh] [--json]` is the primary first-run initialization entry point. `unic daemon start [--foreground]|stop|restart|status|logs` manages a standalone `unicd` generation without implicitly stopping a `desktop`-owned or `cli-temporary` generation. `unic status [--json]` probes the local socket read-only without launching a temporary service. `unic profile [list|path]`, `unic doctor [--json]`, and `unic completion <bash|zsh|fish>` operate locally without starting `unicd`.

`unic send [text]` reads stdin when text is omitted. `-f` submits local file references; `--png PATH` imports PNG.
`unic dev submission REQUEST_ID` queries a result. `unic recv list|show|dismiss` exposes transient receives.
`unic device rename ID [NAME] [--clear]` updates or clears a custom peer name via `PATCH /v1/peers/{id}`. `unic device suggest [list|pair|ignore|restore]` manages introduced candidates (retaining `suggestions` and `suggest-*` aliases). `unic channel pair|add|pause|resume|remove` manages external channels.
`unic history action ID KEY [--apply] [--request-id KEY]` separates execution from application.
`unic dev copy`, `paste`, `history use`, and Action `--apply` require desktop abilities.
No adapter yields `unavailable`; unsupported capabilities yield `unsupported`; denied access yields `permission_denied`.
Every command and subcommand accepts `-h`/`--help` locally (exit 0) without requiring profile initialization or acquiring a service.
CLI success exits 0. Operation failures exit 1. Usage, flag, and unknown-command errors (and invoking `unic` with no command) exit 2.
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

An explicit `--connect-timeout` uses the peer connection status before dispatch. For named targets it waits for every selected device. For broadcast it waits for at least one connected paired device when paired devices exist. A positive timeout can end the command before submission. Use `--connect-timeout 0` to submit immediately and let Engine evaluate available routes, including a cached LAN Direct candidate after Tailcat disconnects.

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
See the [observability contract](observability-contract.md#10-posthog-product-events).

## Offline log archive

`unic dev logs export [--output FILE]` reads the selected profile's retained local logs
and works when `unicd` is stopped (never starting a temporary service). Default output
is a UTC-timestamped `unic-diagnostics-*.zip` in the current directory. Success prints
the absolute path. When an existing `unicd` socket is already running and reachable,
the CLI may perform a bounded best-effort read-only query to include safe runtime,
telemetry and log-level summaries in `manifest.json`; otherwise those fields are
omitted. The command never replaces an existing output, follows a log symlink, or
includes profile configuration, credentials, database or clipboard history. Archive
membership, size limits, checksums and live-snapshot semantics follow section 12 of the
[observability contract](observability-contract.md#12-offline-local-log-export).

Desktop diagnostic export and the CLI command call the same internal Go implementation. Both can export retained logs before CLI initialization and while a migration receipt is pending.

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

### Desktop shortcut preferences

The revision-checked configuration accepts `desktop.shortcuts`, a mapping
from supported action IDs to arrays of one- or two-step bindings. Empty arrays
disable an action. Omitted entries select defaults. The existing
`desktop.quick_panel_shortcut` preference remains the preset fallback for panel
activation. `desktop.quick_panel_double_tap` accepts an empty string (off),
`alt`, `control`, or `meta`. Validation rejects ambiguous bindings and retains
the previous revision on rejected saves. The service persists preferences.
The Desktop tray owns system-wide registration, retry and effective status.
No target identity or OS input command enters service DTOs. See the
[Desktop quick-panel contract](desktop-quick-panel-contract.md).

## Desktop language configuration

The existing configuration response and TOML save API include `desktop.language`.
Accepted values are `zh-CN`, `en`, `ja`, `pt-BR`, `ru`, and the empty string (Simplified Chinese).
Missing configuration uses `zh-CN`. Unknown nonempty codes reject the whole configuration and preserve the previous valid state.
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
  sends. File sends still require permission to send files.
- `storage.max_bytes` sets the application-managed budget. It defaults to 4 GiB,
  accepts 1 to 8 GiB and applies without a restart.
- `storage.inbox` specifies an absolute user-managed receive directory.
  An empty value selects `Unic` under the operating system Downloads directory.
  The service creates the default `Unic` child on first receive. A missing or
  inaccessible Downloads directory produces a file receive error.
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
| `GET /v1/plugins/marketplace` | Optional `refresh=1` or `refresh=true` | `{version,source,updated_at?,warning?,plugins}` |
| `POST /v1/plugins/install` | `{repository,ref?,path?,build?,replace?,enable?}` | Installed `PluginInfo` |
| `POST /v1/plugins/{id}/start` | None | Enabled or configuration-pending `PluginInfo` |
| `DELETE /v1/plugins/{id}` | None | `{ok:true}` |
| `POST /v1/plugins/{id}/rollback` | None | Selected `PluginInfo` |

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

Marketplace `source` is `remote`, `cache` or `bundled`. A network or registry
validation failure returns a usable fallback catalog with an optional warning.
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

CLI exposes `unic device backends` and `unic device addr --backend INSTANCE`. Desktop exposes the same backend selection in the invitation task. Standard backend policies use `plugins.instances."INSTANCE".sync` through the existing revision-checked configuration route. Enablement changes require service restart. Global sync and policies apply to the assembled running backend set while restart is pending. A zero-backend service retains local content, history and Actions.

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

## Local audit log

| Method and path | Request | Result |
|---|---|---|
| `GET /v1/audit/traces` | Query params: `since_ms`, `until_ms`, `kind`, `trace_id`, `history_id`, `origin`, `content_type`, `target`, `impact`, `reason`, `q`, `cursor`, `limit` | `{traces, next_cursor?, availability}` |
| `GET /v1/audit/traces/{id}` | None | `{trace, steps, attempts?, child_trace_ids?}` or 404 (`not_found`) |
| `POST /v1/audit/capture-block` | `{source_application?, os_marker?, reason_code?, at_ms?}` (≤ 4 KiB) | `{trace_id}` |
| `POST /v1/audit/export` | `{format}` (≤ 4 KiB). Use the trace-list query filters in the URL. The export ignores page size and cursor. | Stream with an `Unic-Audit-Export-Status` trailer. |
| `POST /v1/audit/clear` | Empty request body. | The committed `audit.cleared` trace detail. |
| `PUT /v1/audit/retention` | `{days}` (≤ 4 KiB). Accepts 7, 30, or 90. | `{days}` after saving the setting and pruning expired audit data. |

`GET /v1/events` emits a content-free `{"kind":"audit"}` refresh hint when new local audit records commit. Clients reconcile from `GET /v1/audit/traces` on workspace open, reconnect, and notification. Collection `availability` (including `degraded`, `dropped_count`, and known `gaps`) is returned independently of whether the filtered trace list has matches. All fields follow the typed allowlist and exclude clipboard content, paths, credentials, and raw errors.

Trace detail includes the ordered steps and related trace IDs. When a child has
a parent ID, `parent_trace_available` indicates whether the parent is currently
retained. An unavailable parent can follow retention or a collection gap.
Application requests and application results are separate steps. A successful
local write requires an accepted host application report.

On a paired-device `receive.admitted` step, optional
`meta.receive_transfer` records the receiver's payload evidence. Its
`route` is `p2p`, `relay`, or `hybrid`. The latter requires both paths to
contribute accepted chunks. The P2P path uses the peer session, including
sessions carried through DERP. `delivery_mode` is `live` or `catchup`.
Each contributing path has a `p2p` or `relay` object with `bytes` and
optional `chunks` and `duration_ms`. On the `p2p` path object, optional
`transport_path` records the finite underlying tunnel classification
(`direct`, `derp`, `peer_relay`, or `unknown`) when the peer backend supports
passive link inspection; `relay` objects never carry `transport_path`. On
`sync.target_route` and `sync.target_result` steps for a paired-device `p2p`
route, optional `meta.transport_path` carries the same finite enum (omitted
for Cloud Relay, external channels, or backends without link inspection).
`transport_path` never contains IP addresses, ports, DERP regions, or node
identities.

- For chunked transfers, credit the first path to validate and stage each
  chunk. Count its ciphertext body bytes. Exclude duplicate, invalid and
  abandoned chunks and control frames.
- For an ordinary peer stream, count the accepted content body bytes. Omit
  `chunks` because the stream has no application-level chunk count.
- The per-path duration is measured on the receiver. It sums the body read
  durations for credited P2P chunks or the successful request durations for
  credited Relay downloads. An ordinary stream reports its local body read and
  staging duration. The durations can overlap and exclude inter-chunk waits.
  Omit duration when a credited chunk has no timing sample, including inline
  Relay event payloads. Zero milliseconds is a measured duration.

A path object that is absent from available transfer evidence contributed
no payload. An absent `receive_transfer` field means no path evidence was
recorded. The receive step's existing `duration_ms` measures its lifecycle
stage and uses a different time window.

Export format `jsonl` uses `application/x-ndjson` with one trace detail per line.
Format `csv` uses `text/csv` with a header and one row per trace. Its
`detail_json` column carries the same typed trace detail. Export reads bounded
batches from one audit generation and releases each database read before
writing to the client. The stream has a 30-second deadline and a 64 MiB limit.
An error before the body starts uses the normal JSON error response. Once the
body starts, the trailer reports `complete` or a fixed error reason. Clients
must discard partial output when the trailer is missing or differs from
`complete`.

Clear makes traces, related steps and collection gaps inaccessible in the
same catalogue transaction that advances the audit generation and adds the
clear receipt. The service removes retired files after commit and retries
incomplete cleanup. A failed transaction preserves the previous generation
and records. Operations accepted
in the previous generation cannot restore cleared records. An older export stops
before its next batch. Bytes already delivered to a client remain outside the
clear operation. History and its files use a separate retention policy.

## Local audit performance

| Method and path | Request | Result |
|---|---|---|
| `GET /v1/audit/perf` | `window` (`15m`, `1h`, `24h`, `7d`, `30d`, `90d`) and `runtime` (`all`, `core`, `proc`, `lua`, `builtin`). Optional paired positive `since_ms` and `until_ms` override `window`; `since_ms` must not exceed `until_ms`. Defaults are `1h` and `all`. | `AuditPluginPerfResult` with sample timing, selected totals, `plugins` rows, `chart_gaps`, `memory_chart_gaps`, and optional `background_window`. Memory values use the platform metric specified in the [Engine audit contract](engine-contract.md#local-audit). Invalid absolute bounds return HTTP 400. |
| `GET /v1/audit/perf/background` | Optional paired positive `since_ms` and `until_ms` select overlapping GUI-free intervals. Optional `limit` is 1 through 100. | `{summary, sessions}` with selected GUI-free statistics and historical interval rows. Each window's `memory_supported` reports whether it has a complete resident-memory reading. Invalid bounds or limit return HTTP 400. |
| `POST /v1/audit/perf/process` | `{role, pid, expected_pid?}` (maximum 4 KiB). Accepts `gui`, `helper`, `tray`, `quick_panel`, `quick-panel`, `cue`, and `stack`. A nonpositive `pid` removes the registration; a positive `expected_pid` makes removal conditional on the current PID. | HTTP 204 on success, including a stale conditional removal. HTTP 400 for an invalid body, role, or negative `expected_pid`. |

The current Engine keeps a 1,024-entry global FIFO for live queries. The audit
store also retains committed five-second samples and lifecycle points for all
core processes and plugin runtimes. Historical queries can cross Engine restarts
and use all retained raw points within the requested interval for averages and
peaks. A long-range chart may show at most 1,024 time buckets with
`chart_resolution_ms` set to the bucket width. Raw responses use `0`.
The result includes shared audit `availability`, including known collection
gaps when a performance sample could not be retained.
Narrowing the interval to at most 1,024 raw points restores
the exact process start and exit positions. Reduced charts do not remove points
from interval statistics. `chart_gaps` aligns with `timestamps_ms`; `true`
marks an unobserved position. Clients break the line there instead of drawing
a measured zero. Service gaps therefore do not extend nonzero resource usage
across downtime. Each CPU and memory series and
its total have the same length and use the same timestamp positions. Current-run
timestamps are projected from monotonic sample age onto the response's
`generated_ms` wall-clock anchor. Earlier-run persisted timestamps use their
recorded wall-clock anchor for absolute-range filtering. A later clock change
can shift those earlier readings outside a newly selected wall-clock range.
Current-run projected milliseconds can repeat,
remain in FIFO event order, and never exceed `generated_ms`. Array position
distinguishes events within the same millisecond. All points in a response use
one elapsed-time source for current-run projection. The Engine uses its platform boot clock when all
readings remain available and ordered; after an unavailable or regressed boot
reading, it uses Go's monotonic clock for all later responses. Individual series
carry their last known value between process samples; totals sum the aligned
values. The five-second sampler, query samples, and process lifecycle events
all consume FIFO space in relative `15m` and `1h` charts; these charts may
cover less time than the selected window. Longer presets and custom ranges
aggregate display points when necessary while their interval statistics still
use retained readings. A running process
can use its preceding sample as a left-edge chart baseline. A process that
exited before the window and has no in-window sample is omitted.
Rows carry runtime, last sampled state, activity measurements and any
available memory readings. A purely historical interval has no old live PID or
old current CPU/memory value. The performance snapshot combines the current
Engine's live state with retained audit performance data. Performance records
retain plugin call counts by Engine run. A historical interval sums observed
increases within each run and does not invent calls before its first retained
baseline. Performance records
and clipboard lifecycle evidence share one audit generation, the 7/30/90-day
retention setting, and the `MaxDiskBytes` target (512 MiB by default). Space
pressure removes the oldest audit segments containing either kind of record.
`ClearAudit` removes both kinds; `ExportAudit` continues to export clipboard
lifecycle traces only. See the [Engine audit contract](engine-contract.md#local-audit)
for sampling and CPU attribution.

When audit collection is disabled, relative performance windows use only the
current Engine's memory. Absolute historical ranges return unavailable.

`background_window` is present only after at least one complete GUI-free
regular sample. It has `status` (`active`, `completed`, or `interrupted`), start/end times,
duration, sample count, simultaneous resident CPU/memory averages and peaks,
`processes`, and optional `on_demand`. The resident rows include only running
`unicd`, Helper, and Quick Panel processes observed in that interval. Cue and
Stack are listed in `on_demand`; GUI is never included. A completed window remains
available after GUI reopens or Engine restart. A restart interrupts an active
interval; downtime has no samples and cannot continue an earlier active value.
The background history endpoint lists retained intervals and returns a summary
restricted to the requested time range. Its resident totals exclude GUI in all
cases. A historical session keeps its final retained status when the selected
end precedes its completion marker; its displayed end and duration are clipped
to the selected interval. Current live intervals use monotonic projection after a wall-clock
change; persisted intervals retain their committed absolute times and elapsed
durations.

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
