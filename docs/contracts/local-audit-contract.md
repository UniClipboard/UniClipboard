# Local audit log and performance contract

> **Parent contract**: [Local service and desktop adapter contract](local-service-contract.md).
> **Inherited global invariants**: All routes run over the owner-only private Unix socket (`local-service-contract.md#scope`, protocol version 1); Desktop runtime code must never invoke `unic` (`local-service-contract.md#desktop-runtime-dependencies`); `GET /v1/events` emits only content-free best-effort `{"kind":"audit"}` refresh hints with a 32-event lossy queue and no replay, so clients reconcile from `GET /v1/audit/traces` (`local-service-contract.md#local-event-delivery`); all audit fields follow the typed allowlist and never leak clipboard content, paths, credentials, or raw errors.

| Task | Specification |
|---|---|
| Settings and Audit Log navigation | [Desktop Audit Log](desktop-settings-contract.md#audit-log) |
| JSONL, CSV, incomplete downloads and clear receipts | [Export and clear](#export-and-clear) |
| `audit.enabled`, `/v1/audit/traces` | [Local audit log](#local-audit-log) · [Reconnect evidence](#reconnect-catch-up-evidence) |
| `/v1/audit/perf`, sampling and resource caps | [Local audit performance](#local-audit-performance) |
| `Options.Audit`, `SetAuditEnabled`, shutdown | [Engine lifecycle](#local-audit) · [Queries and retention](#queries-and-retention) · [Engine API](engine-contract.md) |

## Local audit log

`audit.enabled` in `config.toml` defaults to false. The service applies the setting
during configuration reload or save. Desktop uses the same setting in
Settings → Diagnostics & Privacy. A successful change needs no restart.
Disabling stops the sampler, drains the writer and closes audit storage.
Existing records remain on disk. Re-enabling starts a new sampling interval. Collection is independent of logging
and remote telemetry. When disabled the trace list is empty with availability
`unavailable`. No audit files are opened, pruned or deleted. Enable collection
before managing existing records. The routes below describe enabled operation.

A confirmed clipboard echo records one blocked `local_system` observation with
reason `clipboard_echo`. Its steps are `capture.echo` and `end.terminated`.
Processing, commit and sync are skipped. Sequence replay adds no trace.
The trace can include the source application, content type, size and count.
It excludes paths, payloads, digests, copy IDs and write markers. Normal audit
retention and clear operations apply.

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

A sender that cannot establish LAN Direct before selecting a route records
`lan_unreachable` on the failed target. Neither P2P nor Relay has an outcome
without evidence of an attempt. A selected LAN Direct route remains
`lan_direct` through the remote receipt.

A target admitted under `engine:lan` keeps its identity on fallback. Use the
recorded route and outcomes to display the actual transfer. A
`sync.target_route` step can explain a LAN fallback with `timeout` or
`lan_unreachable`. This step reason does not replace the final receipt reason.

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

### Reconnect catch-up evidence

An actual reconnect catch-up request or recorded rejection uses a local
`sync.reconnect_catchup` audit step. Its fixed disposition records the query
decision or rejection. A corresponding local receive trace can link to the
request trace. The `meta.trigger=reconnect_catchup` value identifies the
receive step and the sender's existing send attempt independently of route.
Duplicate delivery can record `receive.dedup` on the request trace. A policy
decision to keep the local clipboard records `use.apply_deferred` with a
fixed reason, such as `local_clipboard_changed`,
`clipboard_baseline_unavailable`, or `superseded`. The Engine records a
catch-up deferral when the receipt is published, an eligible receipt becomes
manual-only, or an automatic apply request hits the guard. Reading the
receipt list does not write audit records.

The send, receive commit, and clipboard application steps retain their
existing meanings. The request does not confirm that a peer accepted, sent,
committed, or applied any content. See the
[local diagnostic summary](observability-contract.md#41-结构与筛选).
Candidate IDs, source sequences, content hashes, addresses, and payloads stay
out of catch-up audit records.

### Export and clear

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
| `GET /v1/audit/perf` | `window` (`15m`, `1h`, `24h`, `7d`, `30d`, `90d`) and `runtime` (`all`, `core`, `proc`, `lua`, `builtin`). Optional paired positive `since_ms` and `until_ms` override `window`; `since_ms` must not exceed `until_ms`. Defaults are `1h` and `all`. | `AuditPluginPerfResult` with sample timing, selected totals, `plugins` rows, `chart_gaps`, `memory_chart_gaps`, and optional `background_window`. Memory values use the platform metric specified in the [Engine audit contract](#local-audit). Invalid absolute bounds return HTTP 400. |
| `GET /v1/audit/perf/background` | Optional paired positive `since_ms` and `until_ms` select overlapping GUI-free intervals. Optional `limit` is 1 through 100. | `{summary, sessions}` with selected GUI-free statistics and historical interval rows. Each window's `memory_supported` reports whether it has a complete background memory reading. Invalid bounds or limit return HTTP 400. |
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
lifecycle traces only. See the [Engine audit contract](#local-audit)
for sampling and CPU attribution.

When disabled, both performance read routes return unavailable for all valid
windows. Valid process registrations and removals return 204 without retaining
a PID or probing a process. Malformed requests retain their validation errors.

`background_window` is present only after at least one complete GUI-free
regular sample. It has `status` (`active`, `completed`, or `interrupted`), start/end times,
duration, sample count, simultaneous background CPU/memory averages and peaks,
`processes`, and optional `on_demand`. The background rows cover `unicd`,
Helper, and Quick Panel when observed in that interval. Quick Panel averages
include zero contribution on valid regular samples taken while it was absent.
Its peaks and sample count still reflect its actual process readings.
The Helper sample includes Cue windows hosted by that process. Only
independently registered Cue and Stack processes appear in `on_demand`. A completed window remains
available after GUI reopens or Engine restart. A restart interrupts an active
interval; downtime has no samples and cannot continue an earlier active value.
The background history endpoint lists retained intervals and returns a summary
restricted to the requested time range. Both sum the background processes.
A historical session keeps its final retained status when the selected
end precedes its completion marker; its displayed end and duration are clipped
to the selected interval. Current live intervals use monotonic projection after a wall-clock
change; persisted intervals retain their committed absolute times and elapsed
durations.

## Local audit

Local audit and performance sampling are one opt-in facility. Set
`Options.Audit` to `&api.AuditOptions{Enabled: true}` before creating the Engine.
Nil and zero options start with both facilities off. Call
`Engine.SetAuditEnabled(ctx, enabled)` to change the running instance.
The host owns persistence of this setting. Repeating the same value is a no-op.
An explicit `Disabled` flag or migration mode prohibits enabling collection.
A successful disable waits for active queries, stops sampling, drains queued
writes and closes the recorder. Re-enabling uses a new sample run ID and
preserves previous records under the configured retention policy.
An unavailable store also prevents sampling. The disabled Engine opens no audit
storage, starts no audit writer or sampler, and holds no plugin activity cache.
It leaves existing records untouched. The following collection guarantees
apply only when enabled.

## Queries and retention

`ListAuditTraces` reports the current collection availability and filtered
metadata. `GetAuditTrace` returns ordered evidence and weak related trace IDs.
For a paired-device receive, `api.AuditStepMeta.ReceiveTransfer` can contain the
payload path, delivery mode, and per-path reception measurements (including
optional `api.AuditReceivePath.TransportPath` on `P2P`: `direct`, `derp`,
`peer_relay`, or `unknown`). Paired-device P2P `sync.target_route` and
`sync.target_result` steps can carry the same finite enum in
`api.AuditStepMeta.TransportPath`. Missing values represent unavailable evidence
as described in the local service contract.
Audit applies the same privacy boundary to queries and `ExportAudit`. A host
application request records a pending step. `ReportApplyResult` records a
successful write only after it accepts an applied outcome for the current
ticket. Replayed results do not add another step.

`ClearAudit` returns a durable clear receipt. Operations that began in the
previous audit generation cannot restore removed traces. `SetAuditRetention`
persists 7, 30, or 90 days for the profile with a 30-day default. Audit
management applies to both clipboard lifecycle evidence and performance
history. `ClearAudit` removes both kinds from the current audit generation;
`SetAuditRetention` prunes both kinds by the selected retention period. Neither
operation changes history content, sync, or the system clipboard.
See the [pipeline architecture](../architecture/pipeline.md#local-audit-log)
and [local audit endpoints](#local-audit-log).

`GetAuditPluginPerf` returns a local snapshot of process and plugin activity.
The tracker keeps up to 1,024 global timestamps and 1,024 samples per record
in memory, with oldest entries removed first. The current Engine's live cache
starts empty; retained performance samples from earlier Engine instances remain
queryable from the audit store. The regular sampling interval is five seconds.
A query can collect an
extra sample when the previous one is at least two seconds old. Event samples
also consume live FIFO capacity, so the live cache can span less than 85 minutes.
The audit writer persists the regular samples and process lifecycle points for
all core processes and plugin runtimes. Each committed point keeps its original
CPU, memory, running-state, and activity measurements. The writer stores these
points in the existing audit segments. Performance and clipboard lifecycle
records share the audit disk target, retention period, generation, and oldest
segment eviction policy. No separate performance database or disk allowance
exists. The disk target and retention period are upper bounds; capacity-driven
eviction can remove older records sooner.

`AuditPluginPerfQuery` accepts either a relative `Window` or both `SinceMs` and
`UntilMs` for an absolute inclusive interval. Supplying only one absolute bound,
a negative bound, or a reversed interval is invalid. Absolute bounds take
precedence over `Window`. A historical query aggregates averages and peaks from
retained readings actually sampled inside the interval. Values carried forward
to align a chart do not add another reading to an average. Relative `15m` and
`1h` charts retain the latest 1,024 original positions in FIFO order, even if
the selected interval contains more readings. Other ranges may reduce a long
interval to at most 1,024 displayed time buckets. The result reports the bucket
width in `chart_resolution_ms` (`0` for raw points). A range with at most 1,024
raw points preserves the exact sample and process-boundary order; a larger
custom or long preset range shows bucketed values and requires narrowing the
range to inspect individual starts and exits. Service
gaps are explicit and never extend a nonzero value across downtime.
`chart_gaps` has one Boolean entry per displayed timestamp; `true` marks an
unobserved position. Clients break the line there instead of drawing a measured
zero. Points omitted from the displayed chart still contribute to interval statistics. A
historical interval does not report an old PID or old
current resource usage as live.
The result carries audit collection availability. A rejected or dropped sample
marks the shared audit collection degraded; a final missing point may appear
only in this availability until a later accepted point reveals a sequence gap.

At query time, the tracker projects current-run samples from their monotonic
age onto the response's `generated_ms` wall-clock anchor. A wall-clock change
therefore cannot make a recent sample appear in the future or outside the
requested window. Samples retained from an earlier Engine run use their recorded
wall-clock milliseconds for absolute-range filtering. A later wall-clock
correction can move those historical readings outside a newly requested wall
range; the API does not infer a clock correction across process or OS boots.
The platform boot clock includes sleep where available. If
any boot-clock reading is unavailable or regresses, that Engine instance uses
Go's monotonic clock for every later query and background summary. The switch
applies to all retained samples together and does not mix clock sources within
a response. Go's monotonic fallback does not count time spent asleep.
Projected millisecond timestamps may repeat when several
events occur in one millisecond. Their array order preserves FIFO event order;
the tracker never advances a timestamp to make it unique. Current-run projected
timestamps are no later than `generated_ms`; earlier-run historical timestamps
keep their recorded wall-clock anchor. Internal sample order distinguishes events that
share a millisecond. All process series and totals use the same
timestamp positions and length. At a position without a new sample for a given process, its series carries
the last known value until that process exits. Totals sum those aligned values.
Samples before a process starts and after its exit contribute zero. A process
already running at the window's left edge uses its immediately preceding sample
only as a chart baseline; that sample does not enter window averages or peaks.
An exited process with no in-window sample is omitted. A currently registered
host process with no in-window sample remains listed using its last known point;
its window average and peak do not include that preceding point.

OS process rows use CPU time and a platform-specific user-facing memory reading:
Windows private working set (`PrivateWorkingSetSize`), macOS physical footprint
(`ri_phys_footprint`), and Linux proportional set size (`smaps_rollup.Pss`).
The performance probe reports memory unavailable if that metric cannot be read;
it does not substitute private commit, resident size, or `VmRSS`.
Background totals include a sample only when every sampled resident process has
the chosen memory metric; `memory_supported` distinguishes an available zero
from a period without a complete memory reading.
This does not change the separate resource telemetry memory-footprint contract.
Persisted entries carry `memory_basis`. A retained entry without the current
platform's basis keeps its CPU and call data, but contributes no memory reading
to totals, averages, peaks, or background summaries. `memory_chart_gaps` marks
legacy or unavailable memory positions separately from `chart_gaps`, so the
memory trend cannot connect readings with different meanings or present a
partial process total. A bucket containing any such position is a memory gap.
Lua and built-in rows use elapsed time from Processor, Action, and Enricher
callbacks. That elapsed time includes waits. Totals sum the selected rows, so
the total can include both in-process elapsed time and its host's CPU time.
The live `calls` field is the current Engine run's cumulative count. A
historical interval adds the visible count increase separately for each Engine
run. If the interval begins without an earlier retained count baseline, the
query does not infer calls that happened before its first visible sample.
`RegisterHostProcess` associates a local Desktop role with a PID. Supported
roles are GUI, Helper, Quick Panel, Cue, and Stack. Registration immediately
captures an OS baseline when the process is readable. Its first CPU value has
no interval and is unavailable until a later sample; supported memory is
reported immediately. Unregistration probes the still-running
process once more, then records an inactive point with zero current CPU and
memory. This captures short Cue and Stack lifetimes without a permanent extra
sampler. Historical peaks remain within the selected window. `UnregisterHostProcess` accepts an
expected PID so an older instance cannot unregister a replacement. A regular
probe that finds both CPU and memory unavailable removes a dead registered PID.

The tracker also maintains an in-memory background window. A newly started
Engine does not infer GUI absence from a missing registration. GUI unregistration
first enters a pending state. A process probe must find that the old GUI PID
is no longer readable before the window starts. The confirmation sample is a
boundary and does not enter the window; the next regular sample has a complete
GUI-free CPU interval. Each subsequent regular sample aggregates the actual
running `unicd`, Helper, and Quick Panel processes. Quick Panel contributes zero
to its background CPU or memory average when no panel PID is registered at a
valid regular sample for that metric. A registered PID with an unreadable
sample remains present. The background averages cover the observed interval
and preserve the peaks from sampled Quick Panel processes. Cue and Stack
activity during that interval is reported separately from background totals.
Re-registering GUI completes the window. A window with no valid background
sample does not replace the most recently completed window. The audit store
persists every sampled background interval. `GetAuditBackgroundPerf` returns
the intervals overlapping a requested absolute time range, with a summary
computed only from the selected GUI-free samples. It never adds GUI CPU or
memory to background totals. Cue and Stack remain separate on-demand rows.
An Engine restart closes any previous active interval as `interrupted`;
the next Engine does not infer continuity across its downtime.
`GetAuditPluginPerf.background_window` shows the most recent retained interval
that overlaps its selected range. A current Engine can also show its active or
last completed interval from memory. Older intervals remain selectable through
`GetAuditBackgroundPerf` after a restart.
GUI reopening does not add its own resource use to the completed summary.
An active in-memory summary uses the monotonic elapsed-time projection. Stored
session markers keep recorded wall-clock start and end timestamps and a
monotonic duration when both boundaries were observed in one Engine run.
A completed in-memory window also reports the stored monotonic duration;
independent millisecond rounding of its displayed endpoints can differ by
one millisecond from that duration.
A selected partial interval uses the selected wall-clock bounds.
Its status comes from the latest retained session marker, even when the
selected end precedes the completion marker. A partial interval clips its
displayed end and duration without changing a completed session to interrupted.
When disabled, both performance APIs return `CodeUnavailable` for valid queries,
including relative windows. Valid process registrations are no-ops. Trace lists
are empty with availability `unavailable` until collection is enabled again.
