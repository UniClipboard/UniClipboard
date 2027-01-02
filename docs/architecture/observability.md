---
paths:
  - app/android/host/src/main/java/app/uniclipboard/engine/AndroidResourcePowerCollector.kt
  - app/android/src/main/java/SettingsDetail.kt
  - app/android/src/main/java/FirstRun.kt
  - app/android/src/main/java/ReportController.kt
  - app/android/src/main/java/ReportSheet.kt
  - app/android/host/src/main/java/app/uniclipboard/engine/AndroidSupportReports.kt
  - internal/diagnostics
  - engine/api/observability.go
  - engine/observability.go
  - engine/internal/observability/
  - engine/devices.go
  - engine/internal/delivery/
  - engine/internal/transport/links.go
  - engine/internal/transport/lan/approved.go
  - engine/internal/clipboard/restore_service.go
  - internal/clipboardintegration
  - tools/package
  - e2e/posthogcloud
  - e2e/cli/posthog_e2e_test.go
  - engine/options.go
  - engine/engine.go
  - engine/internal/policy/service.go
  - engine/history.go
  - engine/internal/submission/
  - engine/internal/receive/
  - engine/clipboard.go
  - internal/observability
  - internal/relayclient
  - internal/procmetrics
  - internal/syncdiag
  - internal/session
  - internal/tcnet
  - internal/plugins/tailcat
  - internal/wire
  - internal/localconfig
  - app/service/internal/host/submissions.go
  - app/service/internal/host/node.go
  - app/service/internal/host/resource.go
  - internal/localapi/diagnostics.go
  - app/service/internal/server/diagnostics.go
  - app/desktop/internal/resourcereport
  - app/desktop/internal/quickpanelreport
  - app/desktop/internal/desktopui/panel/telemetry.go
  - app/desktop/internal/desktophost/roles.go
  - app/desktop/internal/helper/roles.go
  - app/desktop/internal/helper/roles_native.go
  - app/desktop/cmd/unic-desktop/gui.go
  - app/desktop/cmd/unic-desktop/session_gui.go
  - app/desktop/internal/lifecycle/service.go
  - app/service/cmd/unicd/daemon.go
  - app/service/cmd/unic/cli.go
  - app/service/cmd/unic/main.go
  - app/service/cmd/unic/logs_export.go
  - app/desktop/cmd/unic-desktop/startup_telemetry.go
  - app/desktop/internal/desktophost/startup.go
  - app/desktop/internal/helper/startup_telemetry.go
  - app/desktop/cmd/unic-desktop/diagnostics_actions.go
  - app/desktop/internal/desktopapp/reports
  - internal/supportreports
  - app/desktop/internal/desktopui/reportui
  - internal/logarchive
  - e2e/cli/logs_export_e2e_test.go
  - app/service/cmd/unic/requirements.go
  - app/service/cmd/unic/session.go
  - app/service/cmd/unic/sendwait.go
  - app/service/cmd/unic/diagnostics.go
  - app/service/cmd/unicd
  - e2e/cli/traces_e2e_test.go
  - e2e/tracecloud
  - e2e/cli/observability_e2e_test.go
  - e2e/cli/resource_observability_e2e_test.go
  - e2e/cli/quick_panel_observability_e2e_test.go
  - e2e/cli/sync_observability_e2e_test.go
  - e2e/syncpath
  - bindings/mobile/diagnostics.go
  - bindings/mobile/support_reports.go
  - bindings/harmony/reports.go
  - app/harmonyos/entry/src/main/ets/SupportReports.ets
  - bindings/mobile/engine.go
  - bindings/mobile/resource.go
  - bindings/e2e/mobile-diagnostics
  - bindings/scripts/build-mobile.sh
  - app/ios/Host/ResourcePowerCollector.swift
  - app/ios/Host/MetricKitSubscriber.swift
  - app/ios/Host/MetricKitReports.swift
  - app/ios/Host/EngineHost.swift
  - app/ios/Host/EngineHostDiagnostics.swift
  - app/ios/Host/EngineHostStartup.swift
  - app/ios/Host/EngineHostLifecycle.swift
  - app/ios/Extensions/keyboard/KeyboardResourceCollector.swift
  - app/ios/Unic/RootSettings.swift
  - app/ios/Unic/SupportReportSheet.swift
---
# Client logs, metrics, traces and product analytics

The UI-free service owns OTLP/HTTP logs, metrics and sampled traces plus PostHog product events. All four signals default enabled; `config.toml` can disable the master switch or any individual signal. Missing release deployment metadata degrades uploads without preventing service startup. Standalone user-login startup checks profile and service ownership before opening the host. If a service already owns the profile and login startup reuses it, the login process creates no second telemetry exporter.
Current workspace implementation and acceptance scope are recorded in the [PostHog execution receipt](../exec/0019-posthog-integration.md). Local process evidence and Cloud read-back are recorded separately. The selected Cloud project is US Cloud / UniClipboard (722858).

## Current behavior

The [public observability types](../../engine/api/observability.go) describe
bounded diagnostic and trace values, product events, audit settings,
list queries, trace summaries and performance results. The host and the
observability service share the `api.Tracer` interface. The contract package owns
trace details, step metadata, receive evidence, availability and collection
gap windows. The recorder returns fresh gap snapshots. The capture service
reads only the source identifier and platform from the host application.
Transport resolves peer path evidence for both Delivery and Receive.
The audit store sanitizes route labels
and clears transport paths on relay evidence before recording them.
Background sampling builds caller-owned process and session summaries directly.
The SDK still projects audit storage records and plugin performance samples
into public results. Internal audit fields stay behind that boundary.

### Desktop clipboard capture

The Desktop adapter emits `desktop.clipboard_capture` only to bounded local logs.
At INFO it records readiness, reconnects and a minute summary of native read
attempts, accepted change observations (excluding unchanged results), failures,
the latest phase and time since the last poll. An active loop does not prove
a history write. DEBUG records individual observation dispositions. WARN records
failed phases with allowlisted codes, including `cancelled` for a cancelled
request and `closed` for a closed Engine. It detects a phase without progress for
at least five seconds, sampled every five seconds outside the observer lock.
Repeated warnings for the same phase and result are limited to one per minute
with a separate slot for known images (`content_kind=image`). A preceding
failure on another kind of copy cannot suppress the image warning.

Each summary counts successful unblocked image reads including the initial
baseline (`image_reads`), successful image imports for change processing
(`image_imports`), accepted image changes excluding unchanged results
(`image_observations`) and those returning a history ID (`image_persisted`).
The last count includes reused records. Each step counts in the interval in
which it finishes, so a single copy can span two reports. DEBUG includes
successful image reads and change imports alongside observation dispositions.
The adapter excludes native sequence numbers, application names, payloads, paths,
identifiers and raw errors. These records never enter remote export.

### Desktop clipboard writes

The built-in Desktop clipboard adapter records `desktop.clipboard_apply` in the
bounded local logs included in diagnostic exports. The `trigger` is `received`
for incoming content or `history` for a history item. The `result` is `applied`,
`failed`, `deferred` or `skipped`. Each attempt that enters the host write path
records elapsed milliseconds and a fixed failure reason when applicable. The reason
distinguishes snapshot preparation, pre-write checks, native writes, read-back
checks, baseline import and Engine confirmation. File read-back distinguishes
count and path mismatches. Failures use `WARN`. Applied and deferred outcomes
use `INFO` for received content and `DEBUG` for history. Before a ticket is
issued, the adapter logs an `INFO` skip for a superseded newest receipt,
disabled channel, unavailable baseline, unverified prior write, local change
or rejected request. Repeated polls of the same superseded head stay quiet.
These records use the local log level and contain no clipboard
content, paths, identifiers or raw errors. They stay outside the remote log bridge.

### Reconnect catch-up

Reconnect catch-up records a fixed query outcome and elapsed time at local
`DEBUG` level. The local audit identifies the catch-up trigger on the existing
send and receive steps. The receiver can link its commit evidence to the
request and record why the system clipboard kept its current content.
The query summary stays outside the remote log bridge.
[Local audit contract](../contracts/local-audit-contract.md#reconnect-catch-up-evidence)

### Mobile diagnostics

The in-process mobile binding instantiates the same controller per Engine with
`service.name=unic-mobile`.
It subscribes to categorical Engine diagnostics, product events, the
`engine.Options.Tracer` hook, and the built-in sync collector. On successful
`Start`, the main mobile Engine calls `StartProduct("mobile")` (emitting
`app_started` and stamping `product=mobile` with `os=ios|android` on all mobile
product events), while short-lived app extensions (`extension_mode=true`) call
`EnableProduct("mobile")` so they reuse the shared App Group `analytics-id` and
daily marker without emitting `app_started` on each extension activation. The
Boolean `mobile-telemetry.json` in the private profile holds the explicit upload
choice. Missing, unreadable, and invalid values leave uploads disabled.
Android asks after the introduction and before device setup. The guide waits for
the matching settings save and a fresh read of the configured preference. The
effective upload state remains subject to Engine policy. F-Droid omits both
the question and the upload controls.

The iOS app and keyboard read the same preference in the App Group. First-run
onboarding saves the choice before entering the main app. Privacy and
diagnostics settings can change it later. Local diagnostics remain available
when uploads are disabled.
The iOS diagnostics row shows a loading indicator until the Engine confirms
the local log level. It offers a retry after a failed first read and keeps
the last confirmed action during a refresh. A read cannot change the log level.
The native settings page supports a 10-minute temporary local `debug` log-level
override (`SetLocalLogLevelOverride`) and exports a redacted `.zip` diagnostic
bundle (`ExportDiagnosticArchive`) through the operating system share sheet (and
Android document save). On iOS, selecting the originating Unic app closes the
system share sheet and opens **Send To** in the app. The host retains the
original ZIP until it has staged a copy for local import. Tapping a device sends the ZIP.
In multi-select mode, the user selects recipients and taps **Send**.
The archive flushes the local log worker within a
bounded timeout, streams retained on-disk `logs/segment-*.jsonl` files under
`os.Root` size/symlink limits into `logs/engine/`, and writes `manifest.json`
with per-file SHA-256 digests plus safe app/runtime/telemetry/log-level state
(falling back to recent in-memory redacted records with explicit warnings if
disk logs are unavailable). Production binding builds
accept the same validated PostHog Cloud host and ingestion-only token as service
builds. Missing deployment metadata leaves local diagnostics active. Mobile
emits the shared logs, metrics, product-event, and trace hooks (`unic.submission`,
`unic.observe`, `unic.action`, `unic.commit`, `unic.sync.send`,
`unic.sync.receive`, and `unic.apply`).

### Engine and transport logs

- `host.Open` constructs diagnostics before `engine.New`. It injects a structured logger and a callback using public Engine types.
- Engine produces bounded categorical records at observation admission, processor completion, unique submission completion, send queue departure, send completion, receive completion, and apply ticket completion or invalidation.
- Receive admission records malformed part sizes, over-limit headers, or mismatched totals as categorical `rejected` outcomes (`invalid_argument`, `limit_exceeded`, `resource_exhausted`) before reserving resources. External channels supply their actual part byte lengths. No rejected bytes, source identity or raw error text enters the record.
- Receive failures/rejections and failed peer sends emit `WARN` `pipeline.failed` logs using only the allowlisted `stage`, `result`, `backend`, `content_kind`, and `code` attributes. Built-in peer-session body read/write idle timeouts are preserved as `timeout` across session close reasons, Engine diagnostics, and Operation target errors.
- Local `WARN` records named `sync.lan_discovery` identify the failed step, address family and reason category when LAN listener setup fails or the built-in mDNS responder or browser exits with an error. The Bonjour publisher, resolver and native browser bridge report terminal errors on the same local channel. Debug records distinguish a native registration or browse start from a portable multicast write. Preserve only approved operation names and numeric error codes. The [log handler](../../internal/observability/logs.go) drops incomplete records and excludes this event from telemetry. [Log specification](../contracts/observability-contract.md#41-结构与筛选)
- The local handler also accepts `clipboard.handoff` from marked clipboard submissions. It retains only origin and the sync decision. A queued decision does not confirm delivery.
- After publication, History sends at most one `history.decision` through the [local handler](../../internal/observability/history_log.go). Joins and exact or rich-text reuse appear at INFO. At DEBUG a miss can compare against one previous in-memory sample. No clipboard bytes are read for diagnostics. The record excludes content, file names, device identities and stored IDs. The remote bridge never receives it. [Log specification](../contracts/observability-contract.md#41-结构与筛选)
- Local `INFO` records named `sync.peer_send` show queue wait, route decisions, time to first receiver progress and terminal failures, including failures before route selection. Mobile extensions also log rejected history submissions without a queued operation. Ordinary route decisions can include the LAN setup result, elapsed LAN time and the initial passive P2P observation before preflight. The [LAN readiness probe](../../engine/internal/transport/lan/approved.go) distinguishes a faster peer from a timeout or lost connection. Fallback retains the result and the time spent waiting for LAN. A later session replacement does not update that snapshot. An unknown path can carry a freshness or session reason. The local queue retains these records independently of telemetry. [Log specification](../contracts/observability-contract.md#41-结构与筛选)
- Desktop and mobile diagnostic archives include retained `sync.connection` startup failures (`network_start` and `listener_start` with `result=failed`) at local `WARN` level, and include all other `sync.connection` and `sync.transfer` records at local `DEBUG` level when local debug logging is active. `sync.connection` covers Tailcat startup, listening, dialing, identity handshake, session publication and termination, manual checks, network-change handling, and liveness probes (distinguishing local frame writes, received frames, and expired response waits). `sync.transfer` records per-transfer P2P direction, content kind, result, transport path (`direct`, `derp`, `peer_relay`, or `unknown`), declared/transferred byte counts, and stage durations (`total_ms`, `body_ms`, plus outgoing `write_slot_ms`, `ack_ms`, and `receipt_stage`). Both use the local log queue independently of telemetry. [Log specification](../contracts/observability-contract.md#41-结构与筛选)
- The shared HTTP relay client records send steps as local `sync.relay_send` events. The mobile diagnostic archive includes failed steps at `WARN` and the successful first-chunk and transfer-level steps captured at `DEBUG`. A storage address rejection can include the blocked IP in `blocked_ip` on local send or receive events, including in a user-exported archive. See the [log specification](../contracts/observability-contract.md#41-结构与筛选).
- At debug level, Relay create logs measure job scheduling, sender preparation, and HTTP attempts separately. The local `inline_result` distinguishes an inline commit, a negotiated Direct write and a presigned upload grant. Only the first two complete the upload in that request. The optional official Relay request Ray ID lets a diagnostic archive match a create attempt to Cloudflare execution timing. The HTTP measurements identify connection reuse and distinguish the connection, request write, response wait, and response decode.
- Local `sync.relay_receive` records show when the event stream opens, receives a heartbeat or ends. They also show how the Engine discovers pending transfers, handles notifications and starts downloads. Each mailbox poll reports the number of entries returned by that mailbox. Use the local `DEBUG` capture to retain successful steps. See the [log specification](../contracts/observability-contract.md#41-结构与筛选).
- The `download_inline` step records the result of writing a short-text ciphertext chunk received in an inline event, or using a presigned download grant received in a live event. See the [hybrid relay contract](../contracts/hybrid-relay-contract.md#online-short-text-e2ee-inline-fast-path-single-chunk-text).
- Idempotent submission waits do not create another commit metric. A send result does not prove receive or apply success.

### Local audit and log retention

- With local audit enabled, a verified clipboard echo produces a blocked local observation with reason `clipboard_echo`. The trace records the source application when known and excludes write markers, paths and fingerprints. See the [local audit rules for clipboard content and credentials](../contracts/local-audit-contract.md#local-audit-log).
- With local audit enabled and the event admitted to its bounded queue, a peer receive rejected at header admission by a receiver size limit creates a local audit trace before any body is staged. Its impact and receive step are `blocked`. It records the declared content kind, byte count, file count, authenticated peer ID, and finite `size_limit` reason. It has no history ID or received content. The corresponding sender target audit result also uses `size_limit` when its discarded receipt carries `limit_exceeded`. The Desktop **Received from peer** filter selects remote origin, so it includes both accepted and rejected receives. See the [sync backend contract](../contracts/sync-backend-contract.md#5-接收准入流与交付).
- Local logs use an asynchronous 1024-record queue, JSON Lines, private files, 4 MiB segments, a 20 MiB combined bound, and seven-day retention. Filesystem operations use `os.Root` under the profile directory.
- Local and remote log levels are independent. The socket API and CLI support a per-target override lasting 1..3600 whole seconds. Overrides do not survive restart and do not enable uploads. The CLI command is `unic dev logs level`. When the service is a CLI-temporary `unicd` (`--cli-temporary`), setting an override holds the CLI usage lease until expiry, cancellation, reset, replacement or a failed level query. Query and reset return after their response. `unic dev diagnostics telemetry` reads signal state and dropped-record counters.
- Local audit writes grow the batch buffer on demand and reuse it for normal writes. Recovery records take precedence when present. Flushing clears references to processed records.

### Remote signal export

- Configuration reloads update levels and signal switches. The endpoint remains fixed for the process. Changes appear as `telemetry.endpoint` in restart-required state.
- Each remote signal has an independently cancelled generation. Disabling a signal closes admission, cancels the current export, discards queued data, and waits for cleanup. Re-enabling creates fresh aggregation and queues.
- Only the log worker allocates the remote log queue and batch. The queue holds pointers to cloned records. The export batch grows on demand. Only the metrics worker allocates the diagnostics queue. A custom processor uses public `sdk/log.Processor` methods, clones accepted records, and batches at most 128 records for the official HTTP exporter.
- Metrics use the official SDK and a ManualReader. The host worker controls collection and export every 60 seconds. PostHog `/i` endpoints use delta temporality; pathless Collector endpoints retain cumulative temporality. Histograms have fixed second-based boundaries; cardinality is capped at 1024 sets per instrument, and exemplars are disabled.
- Export attempts have a three-second HTTP timeout and no exporter retries. Logs, metrics, traces and analytics share one two-second shutdown flush budget.
- Each log event validates its allowlisted fields before encoding. Unapproved LogValuer values are never resolved. The log bridge receives a clean background context.
- OTel v1.47 merges environment Resource attributes even with `WithResource`. Metrics replace Resource before export. The private logs HTTP transport replaces Resource using the standard OTLP protobuf before sending. Both keep only service name/version, OS type, and architecture.
- Export failures update local counters and finite error categories. Exporter degradation messages only enter the bounded local path and respect the local level. They are rate-limited and never feed the failing exporter.

## Distributed, pipeline and mobile traces

Both the service (`service.name=unicd`) and the in-process mobile binding (`service.name=unic-mobile`) inject their `observability.Controller` into `engine.Options.Tracer`, a pure standard-library/Engine-type hook with zero OTel dependencies in `engine/`.

- **Roots and local spans**:
  - `unic.submission`: started by `host.commitExplicit` or mobile `CommitContent` / `CommitSharedItem` / `ResendHistoryItem` after unique admission. Import failures produce only a failed root; idempotent retries produce no extra spans.
  - `unic.observe`: started inside Engine `runSubmission` only when `ObserveClipboard` admits a real clipboard change (`baseline`, `unchanged`, `empty`, `echo` and duplicate sequence retries create no span).
  - `unic.action`: started inside Engine `runSubmission` for each unique admitted `RunAction` execution with `action_category=builtin|external`.
  - `unic.commit`: child of `unic.submission`, `unic.observe` or `unic.action` (or local root when invoked directly), measuring processing, persistence and dispatch; ended before `entry.done` closes so child timing stays contained in its parent.
  - `unic.sync.send` (`client`): child of `unic.commit` per target send execution, tagged with `backend` and `content_kind`.
  - `unic.sync.receive` (`server`): created at `admitReceive` (or early `OpenReceive` limit rejection), parented to the validated remote W3C `traceparent` when present.
  - `unic.apply`: child of `unic.sync.receive` for received `BeginApply` tickets (when the receive was sampled), or independently sampled root for `BeginApplyHistory`, ended on `ReportApplyResult` or ticket invalidation (`cancelled`).
- **Cross-device propagation**: When `unic.sync.send` is sampled, Engine writes W3C Trace Context v00 `traceparent` (`00-<32hex>-<16hex>-01`) into optional `rpc.Clip.TraceParent` and built-in `wire.Clip.TraceParent` (wire version remains 1). Unsampled sends (99% in production) omit the field. The built-in session layer sanitizes inbound `wire.Clip.TraceParent` before RPC admission; malformed peer headers are silently discarded as empty and never reject valid clips. `tracestate` and `baggage` are never propagated or accepted.

Each host owns an OTel v1.47 TracerProvider and matching official HTTP trace
exporter. It uses `ParentBased(TraceIDRatioBased(0.01))`, one 256-span queue and
at most 128 spans in an export batch. The worker exports every five seconds or
at batch capacity. It never waits for queue space. Overload can drop individual
spans and leave incomplete trees; these are lossy diagnostics. The explicit
sampler overrides used in synthetic builds are unavailable through TOML or
runtime environment. The [trace receipt](../exec/observability-traces.md) records
matched cost measurements and the sampling/capacity rationale.

Local host roots ignore caller OTel context, baggage and socket metadata. A private
context key carries only the local generation and SpanContext across Engine
boundaries. Span names are fixed to the seven names above. Allowed attributes
are strictly `result`, optional Engine `code`, `backend`, `content_kind`, and
`action_category` (SpanLimits: 5 attributes, 64 bytes max). Spans contain no
events, links or status descriptions. The final protobuf transport replaces
Resource and removes Scope attributes, including any SDK-added environment
values.

A trace generation follows the same disable barrier as logs and metrics. Disable
detaches admission, cancels in-flight HTTP, discards pending spans and waits for
worker/SDK/transport cleanup. A child (including a pending receipt's retained
trace context) cannot attach to a re-enabled generation. Local process totals
expose drops and finite export failures in `traces` state; health metrics
include `signal=traces` when metrics are enabled.

## Desktop support reports

Desktop offers **Share report** in Diagnostics & Privacy and on the
[startup error screen](../../app/desktop/cmd/unic-desktop/preparing_view.go).
The user must review the summary and confirm the filtered upload.
[Local log selection](../../internal/logarchive/export.go)
is shared with offline export. Desktop and mobile hosts bind the segment reader
to the selected profile so renderers do not import the archive exporter or Engine.
[The client](../../internal/supportreports)
uses the [support report contract](../contracts/observability-contract.md#desktop-support-reports)
to select fields and contact the dedicated reports origin. The Desktop adapter reads the
[network proxy](../contracts/local-service-config-contract.md#network-proxy)
from the active profile before each upload, status check, retry and deletion.
The startup error screen uses the same client without relying on the service.
The request deadline includes automatic proxy selection. A synchronous
system lookup may finish later. It receives only the origin and cannot
dispatch a request. Each client allows at most one such lookup at a time.
A failed manual proxy never triggers a direct connection. If local proxy
validation blocks a retry before dispatch, the same snapshot remains
eligible within the original retry window. Each operation
has its own key under the private profile's `support-reports` directory.
Neither the ZIP nor the key is shared with support. Only an explicit copy
action writes the public ID to the clipboard.

## iOS support reports

The native Diagnostics page opens a foreground [report sheet](../../app/ios/Unic/SupportReportSheet.swift)
that shows a summary before each upload. The [mobile binding](../../bindings/mobile/support_reports.go)
flushes local logs and delegates filtering, owner requests and journal updates
to the shared client. Empty or unreadable disk snapshots can fall back to the
local ring. The summary marks incomplete coverage. The sheet receives only
summary and receipt fields. The host serializes work on a separate queue and
keeps owner state in its private app container. Closing the sheet cancels
outstanding work. Reopening reads saved reports without uploading. See the
[iOS report contract](../contracts/observability-contract.md#ios-support-reports).

## Android UI smoothness

Developer options shows foreground frame callback intervals, including idle
ticks. These measure main-thread pacing and do not measure GPU presentation.
Each interval below two seconds counts once overall and once under a fixed
page label. Device details share one label. No device IDs, queries or clipboard
data enter the counters. Samples stay in memory and are never exported.

An interval exceeding 115% of the display budget contributes its excess over
budget to hitch time. Divide cumulative hitch milliseconds by sampled seconds
to get ms/s. Frozen frames exceed 700 ms. P95 and P99 use nearest ranks of
the latest 512 intervals. Counts and ratios cover the session since reset.

## Android support reports

The native [report sheet](../../app/android/src/main/java/ReportSheet.kt)
uses the same mobile binding through a session in the `:sync` process.
The host serializes journal access and stores owner state outside Android backups.
Dismissing the sheet or backgrounding the app closes the session. Opening it
prepares a local preview and offers access to saved receipts. Only explicit upload or retry sends
a report. See the [Android contract](../contracts/observability-contract.md#android-support-reports).

The separate ZIP action exports a local archive and grants temporary read access
through the system chooser. Android does not confirm delivery to the recipient.
There is no metric for completed ZIP transfers.

## HarmonyOS support reports

The [report bottom sheet](../../app/harmonyos/entry/src/main/ets/SupportReports.ets)
opens on a local preview, even with saved receipts. It shows the ID in place
after confirmation and publication. Earlier reports expand below the preview.
The [Go bridge](../../bindings/harmony/reports.go) serializes journal work
across visits outside the ordinary Engine command queue. Dismissing the sheet
cancels its token. Each new sheet reads the private journal without uploading.
The [report contract](../contracts/observability-contract.md#harmonyos-support-reports)
applies independently of ZIP export. The Demo cannot open a report session.

## Mobile report usage

To measure mobile report uploads over the last seven days, query the report
service's private Durable Object for `SELECT object_key FROM reports WHERE
received > unixepoch() - 604800`. Count the retained objects with
`platform=android`, `platform=ios` or `platform=harmonyos` separately in their validated metadata. Each row represents one published
report. Preview, cancellation before dispatch, status checks and idempotent
retries create no additional row. After dispatch, the service may publish a
report even if the app cancels the request or loses the response. That report
counts as soon as the service publishes it. Deletions and purges remove rows from this
count. This measures retained uploads and uses no new product event.

## Offline log archive

Desktop diagnostic export and the offline CLI command
[`unic dev logs export [--output FILE]`](headless.md#offline-cli-operations) call
`internal/logarchive` directly. The [private ZIP](../contracts/observability-contract.md#12-offline-local-log-export)
contains retained Engine log segments, optional hang snapshots and a manifest.
The exporter works offline and before initialization. It never starts a service,
flushes queues or reads the system clipboard. A reachable service may supply
safe summaries. The status probe has a shorter deadline so a blocked Engine
leaves time for config and diagnostics probes.

Long-lived `unicd` instances (desktop-owned and standalone) run a periodic hang watchdog
(`30s` interval, `5s` probe timeout, `2` consecutive `Status` probe failures, `15m` rate limit)
that probes both `/v1/status` and `/v1/service`, emits a categorical `WARN` `service.hang_detected`
event (`service_probe`, `status_probe`, `goroutines`), and writes up to `4` path-redacted
goroutine stack snapshots (`<= 512 KiB` each) to `logs/hang-*.txt`.

On Android and HarmonyOS, the local log writer verifies the opened directory
identity and sets mode 0700 through its file descriptor. This avoids the
sandbox-restricted fchmodat2 system call during startup.

Desktop-launched `unicd` captures its Go stdout and stderr in `desktop-daemon.log`.
The daemon rotates this log during writes, including after the Desktop owner exits.
It retains the active file and one `.1` backup, each at most `2 MiB`.
Both files stay outside exported diagnostic archives. Fatal Go runtime output
uses the separate crash capture.
Desktop writes categorical startup milestones to the same bounded local log
segments before contacting unicd. Startup uses the local writer in
`internal/observability/local_log.go` directly. The independent Helper
retains startup and crash capture. It forwards resource samples and recovered
exceptions to the service. The telemetry controller owns export workers.
The preparation and startup error screens offer the same local export as
Settings. A still-running phase has a
start record and may have a wait record before its result is available.
Windows tray and Quick Panel records in the same archive distinguish Win+V hook
registration, accepted key delivery, panel requests, and panel opening.

## Foreground startup performance

Desktop and mobile measure a foreground launch through the first history-ready view. Startup metrics share the OTLP worker and its existing metrics preferences. `unicd` drains Desktop measurements, and the mobile Engine drains mobile measurements. A small private journal preserves slow and terminal outcomes while the exporter is unavailable. A subsequent foreground launch can recover an interrupted attempt after its owner exits. The aggregation exposes per-release and per-platform startup distributions and 30-second phase counts. Full Desktop preparation details remain in local diagnostic logs. See the [startup metrics specification](../contracts/observability-signals-contract.md#15-foreground-startup-metrics).

## Quick Panel interaction telemetry

The activator passes elapsed monotonic time to the Quick Panel role over
private desktop IPC. The panel adds its own elapsed monotonic time to measure
the first visible view composition, the first composition with native window
focus, and the first history result applied to the view. These milestones omit shortcut delivery
before activation handling, IPC transit, display presentation, and verification
that the first keystroke reaches the search field.

An open attempt succeeds after both native input and initial history are ready.
The slow-open timer remains active while either milestone is pending. Initial
history failures and session dismissal finish an outstanding attempt immediately.
Each preview activation can record one readiness sample, including when the
user reopens the same history entry.

A bounded asynchronous reporter sends fixed-schema samples to `unicd`, the
sole desktop OTLP exporter. It uses the existing metrics switches and disable
barrier. Samples cover activation, action dispatch, sessions, search, and preview
readiness. The service validates every supplied diagnostic field before it writes
the `desktop.quick_panel` debug record. These records stay local.
Native timing acceptance on macOS, Windows, and Linux remains open. Remote
enablement is subject to the fleet-wide billing limits in the
[observability contract](../contracts/observability-contract.md#11-telemetry-billing-safeguards).
See the [Quick Panel metrics specification](../contracts/observability-signals-contract.md#16-quick-panel-latency-and-reliability-telemetry).

## Product analytics

The host injects `Options.ProductEvents` alongside Logger and Diagnostics.
Engine emits pairing trust commits, unique Action completions, manual send terminal results and successful explicit history application.
Events are emitted outside the Engine state mutex (`e.mu`); lifecycle and commit guards may still be held. Callbacks must not call Engine methods or wait for lifecycle work. Events do not rely on lossy GUI notifications.
Engine also emits successful device-receipt application, stored-origin history classification, and `daily_active` on committed real local clipboard observations (excluding baseline, unchanged, empty and echo). The remote-application event requires a nonempty peer ID and no channel ID; temporary-transfer and external-channel receipts do not qualify. The service and mobile binding coalesce remote receipt notifications (`analytics-remote-day`) and genuine usage (`analytics-active-day`, triggered by committed local observations or any non-startup product event, never by idle `app_started`) into persisted identity/UTC-day events (at most one per identity per UTC day). Per-operation automatic volume remains in metrics. See sections 10 and 11 of the observability contract.
The daily `remote_content_applied` event carries `source_kind=remote` and the content category from the receipt application selected for that UTC day. The marker stores only the day and analytics identity. A product event with `result=failed` keeps its finite Engine error code or uses `internal` when no safe code is available.
The service emits startup events. Desktop registration carries a bounded local launch key until the first ready acknowledgement; later reconnects omit it. The service remembers the last ready launch key to suppress duplicate ready calls and uncertain-result retries. The key never enters telemetry.
The service is the sole exporter; Desktop does not receive the analytics identifier.

`analytics.go` uses the official PostHog Go SDK with one aggregate 1024-event admission bound, 64-event batches, five-second batching, no retries and a three-second HTTP timeout.
A final transport filter removes SDK-added system properties. The transport bounds response reads and rejects destinations other than the selected origin and `/batch/`.
Person processing and GeoIP are disabled. A separate random profile identifier supports installation retention without using device identity.
The same PostHog channel also exports sanitized `$exception` error-tracking events (`internal/observability/exception_export.go` and `crash_collection.go`), gated by `telemetry.enabled && telemetry.analytics.enabled` on CLI/Desktop and `mobile-telemetry.json` on Mobile. `unicd`, `unic-desktop`, `unic-helper` and `unic-mobile` bind `runtime/debug.SetCrashOutput` to private files under `<profile>/logs/` so unrecovered panics and fatal crashes are parsed, sanitized, uploaded on next startup, and deleted; `unic-desktop` forwards recovered panics over `POST /v1/diagnostics/exception` (falling back to a sanitized pending file if `unicd` is unreachable). Crash pickup and the final transport filter use the same allowlist. Both preserve exact canonical runtime values and discard private details. Stack frames omit local filesystem prefixes. Per-fingerprint cooldown and hourly caps bound volume. See [section 17 of the observability contract](../contracts/observability-signals-contract.md#17-error-tracking-and-crash-reporting-exception).
The identifier persists while enabled, rotates after disable, and is never attached to logs or metrics. A CLI-temporary service start counts as a process start (`app_started`), not an installation; the identifier persists across temporary restarts. Disabling the telemetry master or analytics switch suppresses product events and analytics-identifier creation.
An invalidation marker prevents reuse after an interrupted identity cleanup where it can be persisted.

The master and four signal switches hot reload. Explicit false takes effect before startup initialization.
Endpoint changes require restart; changing the endpoint never forwards the compiled project token to the new destination.
Standalone CLI packaging reads the CLI version from `release/products.toml`. Desktop packages its embedded CLI with the version and build number from the Desktop release plan. Both paths preserve the validated deployment metadata. `--version` exits before telemetry initialization.
`tools/package` accepts validated build-time deployment metadata. No runtime `POSTHOG_*` or `OTEL_*` override grants upload or changes the project.
The exact settings and public hook are defined in the [observability contract](../contracts/observability-contract.md).

## Invariants

- Business execution never performs diagnostics network or disk I/O and never waits for diagnostics queue space.
- Engine diagnostic and product callbacks execute outside the Engine state mutex. Lifecycle/commit guards may remain held, so callbacks cannot call Engine methods or wait for lifecycle work. Callback panic is isolated from business results.
- No Provider, exporter, or internal type appears in public Engine Options.
- No device identity, address, pairing material, clipboard content, path, arbitrary plugin text, or raw error enters telemetry.
- Derived loggers share current level controls. A local threshold cannot filter a record accepted by the remote threshold.
- No new request starts after the disable barrier returns. Previously transmitted requests cannot be retracted.
- A metrics generation never replays work from a disabled period.
- Telemetry is lossy diagnostics, not durable delivery, billing, or audit history.

## Code map

| Path | Responsibility |
|---|---|
| `engine/api/observability.go`, `engine/internal/observability/service.go`, `engine/internal/observability/telemetry.go` | Finite public product-event hook and callback panic isolation |
| `internal/observability/analytics_daily.go` | Worker-owned private daily admission marker |
| `internal/syncdiag`, `internal/session/observability.go`, `internal/tcnet/path.go`, `internal/observability/sync.go` | Finite built-in records, session/recovery ownership, passive reduction and OTLP instruments |
| `internal/observability/analytics.go`, `deployment.go` | SDK lifecycle, private identity, final event filtering and release endpoint/token binding |
| `internal/observability/exceptions.go`, `exception_export.go`, `crash_output.go`, `crash_collection.go` | Sanitized PostHog `$exception` pipeline, rate limiter, `debug.SetCrashOutput` persistence and startup crash pickup |
| `e2e/cli/posthog_e2e_test.go` | Local TLS, delta aggregation, product events, privacy, faults and queue/generation acceptance |
| `engine/api/observability.go`, `engine/internal/observability/`, `engine/internal/clipboard/apply_service.go` | Public record types, categorical content/backend mapping, callback isolation, apply termination |
| `engine/internal/submission/`, `engine/internal/delivery/`, `engine/internal/receive/`, `engine/internal/clipboard/` | Business execution points and measurements |
| `internal/observability/config.go`, `controller.go` | Validated settings, snapshots, level overrides, lifecycle generations |
| `internal/observability/logs.go`, `local_log.go` | Safe slog handler, async local files, retention |
| `internal/observability/metrics.go` | Instrument catalog, validation, histogram and health counters |
| `internal/observability/export.go`, `privacy.go` | Official SDK/exporter assembly, bounded workers, cancellation, final Resource filtering |
| `app/service/internal/server/diagnostics.go` | Socket routes and strict flat JSON validation |
| `internal/diagnostics` | Shared display values for logging, telemetry status and Quick Panel samples. Collection and billing stay in the existing service paths. |
| `internal/localapi/diagnostics.go` | Shared diagnostics client methods |
| `app/service/cmd/unic/diagnostics.go`, `requirements.go`, `session.go`, `sendwait.go` | Level/telemetry commands, service acquisition and temporary override lifetime |
| `app/service/cmd/unic/logs_export.go` | Offline rooted archive and SHA-256 manifest |
| `app/service/cmd/unicd/*_e2e.go` | Build-tagged nonvisual test entry, fixed fixtures, local TCP transport seam |
| `e2e/cli/observability_e2e_test.go` | Real-process HTTP/protobuf, privacy, lifecycle, fault and resource acceptance |
| `e2e/cli/resource_observability_e2e_test.go` | Resource and power telemetry OTLP export, validation, disable barrier and cli-temporary exclusion |
| `internal/procmetrics` | CGO-free cross-platform CPU, OS memory footprint, Go heap, sleep-jump and macOS wakeups / Linux context switches probes |
| `internal/observability/resource.go` | Resource, mobile power, MetricKit validation and OTLP instruments (§14) |
| `app/desktop/internal/resourcereport` | Desktop `tray`, `gui` and `quick_panel` 60s and exit sample reporters over `/v1/diagnostics/resource-sample` |
| `bindings/mobile/resource.go` | Mobile `HostResourceProvider` bridge, MetricKit ingestion and pure-Go fallback collector |

## Host resource and mobile power telemetry

- `unicd` (excluding `--cli-temporary`) samples itself once per 60-second metrics export cycle via `internal/procmetrics` (`CGO_ENABLED=0`) and remains the sole desktop OTLP exporter (`service.name=unicd`).
- The metrics worker groups seven desktop and service resource series by their existing labels over five minutes. It retains individual CPU utilization observations in the histogram. Stable unsupported probes report hourly by role and probe, with first observations, changes and errors visible on the next tick. Normal shutdown flushes partial windows and disabling metrics discards them. Mobile and other metrics keep their existing cadence. See [§14.1 of the observability contract](../contracts/observability-signals-contract.md#141-control-aggregation-and-disable-semantics).
- The audit Performance view uses a separate PID memory probe. The telemetry `unic.resource.memory.footprint` instrument keeps its existing platform counters and fallback behavior.
- The profile switch `audit.enabled` controls local collection at runtime. Quick Panel registers its PID when collection starts or the panel launches with collection active. It releases the registration when collection stops or the panel exits. Live usage then clears, while the historical samples and peaks remain. GUI-free background averages include zero contribution at valid sampling ticks when the panel is absent.
- Desktop `tray`, `gui` and `quick_panel` processes run `app/desktop/internal/resourcereport`, submitting bounded (<= 1 KiB) samples to `POST /v1/diagnostics/resource-sample` while `telemetry.enabled && telemetry.metrics.enabled` is true. UI visibility callbacks capture monotonic transition timestamps non-blockingly without running probe I/O or waiting on probe/IPC locks; single-transition spill within threshold attributes cleanly to the prior state, whereas multi-switch, queue-overflow, or delayed cumulative counter windows are silently discarded and re-anchored (Decision C1), and disabling cancels in-flight IPC and resets baselines immediately.
- Mobile (`unic-mobile`) collects native OS CPU, memory (`phys_footprint` on iOS, `Debug.MemoryInfo.totalPss` on Android), Android aggregate UID `TrafficStats` bytes, Android piecewise timestamped background mode/screen/multicast-lock/suspended residency (`power_samples` with standby `background_screen_off` deep-sleep tolerance and `logcatProcess`-gated `overlay_event`), system thermal residency, Android-only strict >=10-minute unplugged system battery drain segments (per-value broadcast monitoring with 60s tick retry when transiently unregistered; iOS marks `system_battery.drain_rate` `unsupported` while keeping `power_source` and CPU/Memory/Thermal per Decision A1), and iOS main-app `MXMetricManager` 24-hour payloads (`unic.power.ios_metrickit.*`) with entry-bound consent generation, SHA-256 content-identity deduplication, and atomic persist-before-commit / seen-before-prune delivery up to Go ingestion admission (Decision B1).
- Hardware interrupt wakeups (`unic.power.wakeups`, macOS `proc_pid_rusage`) and voluntary context switches (`unic.power.context_switches`, Linux/Android `/proc/self/status`) are kept strictly separate. Missing or unsupported probes increment `unic.resource.probe_status` instead of zero-filling.

## Tailcat sync observations

The built-in plugin receives a finite `syncdiag.Observer` at service assembly.
Connection attempts are recorded before RPC error reduction. Admitted sessions share
one close claim for business cleanup and diagnostic termination. The session layer
tracks observed connected exposure and one recovery episode per eligible disconnected
peer. Pending ages accompany recovered, abandoned and interrupted terminal counts.
Bookkeeping uses existing peer/session ownership and does not survive process restart.

The existing metrics worker samples active sessions and pending recovery every 10
seconds. It stops its sampling timer when no work remains. Disable tears down that
worker and clears baselines. The collector does not dial or call Ping/DiscoPing.
The transport shares one server status snapshot across inbound sessions per collection. Each outgoing connection reads its own client status. Only finite path categories leave the transport.
Incoming mapping uses the pinned tailcat ULA/node-key representation and rejects
ambiguous matches. Active status requires a LastWrite within 30 seconds. The transport compares it with `mono.Now().WallTime()` on the same clock scale that magicsock uses for LastWrite. A surviving process can retain a wall-clock offset after device sleep or a system clock change. A valid
selected direct endpoint wins over a configured relay. Raw status never enters queues.
A missing client snapshot or a client snapshot without exactly one peer gives an unknown path. Real-stack path and shutdown acceptance must be reported separately from
loopback/fake-path export acceptance in the [0020 receipt](../exec/0020-tailcat-sync-observability.md).
The [Client status dependency record](../exec/0020-tailcat-client-status.md) defines
the conditions for accepting outgoing path classification.

Authorized/admitted declared size and actual partial body bytes are separate measures.
Body timing excludes queue, control headers and storage work after the last body I/O.
The start-path label uses a cached sample no older than 10 seconds. It cannot prove
the complete route or exact per-path traffic. Sender completion is not receiver ACK.
Successful receipt application proves host-reported clipboard availability, not paste.

The analytics worker persists a private identity/day high-water marker before daily
SDK enqueue. One reserved temporary filename bounds crash residue; startup and disable clear it. Marker I/O occurs outside business callbacks. A failed marker suppresses
the daily event while sync and operational volume continue. Persist-before-enqueue
can lose an event; it never backfills failed export. Clock rollback suppresses dates
through the stored high-water date. Disable removes the marker with the identity.

## Cloud Relay quality

The Engine passes the host observer to the Relay fleet. Sender, receiver and automatic clipboard application report independent local outcomes. The controller admits these aggregates only for an explicit loopback collector. The [Relay contract](../contracts/observability-contract.md#12-cloud-relay-quality) defines stage boundaries and the [monitoring kit](../../tools/monitoring/relay/README.md) contains the dashboard, alerts and local drill. Wire messages and receipt semantics stay unchanged.

## Cloud verification

`e2e/posthogcloud` builds two production services without test tags and drives ten synthetic submissions through the public CLI.
It uses isolated profiles with sync disabled, the normal 60-second metrics period, and explicit deployment metadata.
The Cloud query receipt confirms two anonymous startup events, ten manual submission outcomes, two sanitized warning logs, ten committed operations and corresponding histogram counts.
No person profiles were created. This acceptance is scoped to the recorded project and time window; it is not an installation or release publication.
The driver emits source/binary hashes and sanitized local state. Cloud query results are stored separately so local readiness cannot masquerade as ingestion success.
The [C acceptance receipt](../exec/observability-c-acceptance.md) also records
read-back of the two production services' sync bytes, size histograms, and
passive path samples over a forced local DERP.

## Specifications

- [Observability contract](../contracts/observability-contract.md).
- [Engine contract](../contracts/engine-contract.md).
- [Acceptance plan and receipt](../exec/0014-client-observability-otlp.md).

## Gaps

- Hosted PostHog Cloud trace upload/read-back (`observability-traces-hosted.md`), reliable offline upload, crash reports, and production Collector deployment remain open.
- PostHog delta counts and histogram sums are verified locally across processes. US Cloud read-back also confirms a combined commit delta of 10 and histogram sample counts of 3 and 7. A pathless cumulative Collector still needs isolated stream identity before multi-client deployment.
- Release assembly supports an ingestion-only project token bound to its exact endpoint. US Cloud / UniClipboard (722858) is selected and verified using isolated production builds; the ingestion token remains in private local build configuration, outside source and receipts. No production credential-store UI is shipped.
- Nonvisual acceptance uses the real session/wire protocol over the host's local TCP test transport. It does not establish public DERP, native clipboard, true system sleep, or Windows/Linux native acceptance.
- The C receipt records process-wide macOS wake counters and isolated collector timings at 0, 1 and 8 sessions. Its scope is the measured test configuration.
