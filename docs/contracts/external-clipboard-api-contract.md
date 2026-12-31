# External clipboard API contract

> **Parent contract**: [Local service and desktop adapter contract](local-service-contract.md).
> **Inherited global invariants**: Control, history, configuration, plugin, and lifecycle routes stay on the owner-only private Unix socket (`local-service-contract.md#scope`, protocol version 1); Desktop runtime code must never invoke `unic` (`local-service-contract.md#desktop-runtime-dependencies`); tokens, clipboard content, file paths, and credentials never enter logs, events, telemetry, or diagnostic bundles.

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

In Mobile Settings > Extensions > External access, the main app uses the
same listener and defaults. The foreground host applies changes immediately.
A bind failure preserves the saved settings. Refresh status to retry.
Backgrounding retires the listener even when Android background sync is active.
Returning to the foreground reapplies the saved setting. The system can deny
clipboard access. Mobile system writes support one plain text or PNG representation per write.
The adapter returns `415 unsupported` before modifying the clipboard when it
cannot represent the complete input. Use `mode=sync` for files or multiple
representations. The native clipboard queue verifies the write and sets
a baseline before the explicit commit. Neither extensions nor shortcuts start
listeners. Mobile creates a missing token only on an explicit show or rotate
action. Without a token all bearer requests fail authentication.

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

