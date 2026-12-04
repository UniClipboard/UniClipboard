# 0045 · Local audit log and clipboard lifecycle tracing

- Status: Accepted. Phase 1 and Phase 2 functional implementation. Performance acceptance is open.
- Date: 2026-12-04
- Architecture targets: [Clipboard pipeline](../../architecture/pipeline.md), [Desktop runtime](../../architecture/desktop-runtime.md)
- Contract targets: [Engine](../../contracts/engine-contract.md), [local service](../../contracts/local-service-contract.md)
- Related contracts: [Pipeline](../../contracts/pipeline-contract.md), [history](../../contracts/history-contract.md), [hybrid Relay](../../contracts/hybrid-relay-contract.md), [Actions](../../contracts/clipboard-action-contract.md), [observability](../../contracts/observability-contract.md)
- Desktop prototype: [Audit log](../../../prototype/audit-log.html), with synthetic records and simulated operations
- Acceptance: [Phase 2 receipt](../../exec/0045-audit-phase-2.md)

## Context

History and its sync summaries share a retention boundary. A capture that is blocked before it reaches history has no history row. Deleting a history item also deletes its stored sync summaries. The Engine can observe processing outcomes, target results and local clipboard application at different points in the pipeline. Users need one local view that shows the evidence available for each operation, including the limits of that evidence.

## Decision

### 1. Evidence and presentation

The audit log records business events observed on this device. Keep sender and receiver traces local to their respective devices. Keep the audit log independent of diagnostic logs and telemetry. Use these distinctions in the API, Desktop view and exports.

| Local evidence | Audit result |
|---|---|
| Host filters a clipboard event before reading its content | Local capture blocked. Record only the available source application identifier and the fixed OS marker type. |
| Engine policy prohibits synchronization before dispatch | Sync not started for this operation. |
| `local_written` | Sent locally. Show whether remote confirmation is pending or was not received. |
| `relay_stored` | Stored by Relay. Remote receipt is unconfirmed. |
| `remote_received` | Peer confirmed receipt. |
| `remote_discarded` | Peer confirmed discard. |
| Local host successfully reports `ReportApplyResult` with `applied` | Written to this device's clipboard. |
| A step is known to be missing, or an interrupted operation has no recorded result | Audit record incomplete. The affected result is unknown. |

Record observed P2P and Relay route outcomes separately within a target attempt. Keep a confirmed Relay upload visible even when P2P later completes delivery. A send failure describes the operation result and does not by itself establish whether bytes left the device. A receive acknowledgment gives no evidence of an OS clipboard write or paste on the peer. A local application ticket gives evidence of a request, while a successful host report gives evidence of the write.

Record Action invocation, local result and external effect separately. Record invocation before the plugin receives content. Mark an external effect confirmed only when the existing Action contract supplies that evidence, such as a confirmed share URL. Record the outcome code and omit the URL. Local cancellation or commit failure leaves a possible external effect unknown unless evidence confirms it. Apply the same evidence rule to any other plugin network activity.

### 2. Trace identity and lifecycle

Generate a random `trace_id` after the Engine accepts a new operation at its existing idempotency boundary. Create copy traces for accepted local observations and submissions, Action results and accepted inbound content. Include automatic host text and temporary inbound transfers under their existing origins. A host may record a pre-read capture block as a separate content-free trace. Unchanged and echo observations remain outside the pipeline. Receive retries and competing routes for a single accepted delivery reuse the existing admission and deduplication identity. A request replay reuses the result and the trace or attempt already assigned to that request.

Keep one primary trace association per `history_id` while the trace is retained. Hold only a weak history reference so deletion and expiration can leave the trace intact. A send of existing history appends an attempt to that trace under a stable attempt ID assigned at acceptance. Attach its `OperationID` when one exists. Each attempt records its selected targets, backend instances, route evidence and disposition. Distinguish an intentional retry with a new request ID from a replay of the same request ID. Record dispositions that finish before an operation is created. Give old history a trace on its first audited operation, with earlier stages marked as unavailable.

| Stage | Evidence |
|---|---|
| Capture / Receive | Entry type and origin, approved source application identifier, fixed OS marker, content type and size when already available. |
| Processing | Ordered guard and annotate outcomes, duration, committed policy changes, fixed reason codes and timeout or error dispositions. Append async enrichment outcomes as separate steps. |
| Commit | Actual commit or deduplication result and weak history reference. |
| Sync | Each accepted send attempt, target and backend disposition, observed routes and highest verified receipt stage. |
| Use | Confirmed local clipboard application and Action invocation and outcome. Connect the source trace and a committed Action result through a parent trace ID. |
| End | Observed history removal or expiration, or capture terminated by policy. Track audit retention separately from history retention. |

Use an explicit unknown state when evidence is unavailable. A removed Action parent appears as expired when audit retention removed it. A removed history item remains identifiable as unavailable without attributing a cause unless the Engine observed the removal. System records cover local trust changes, channel changes, aggregate history cleanup and audit clear receipts.

### 3. Data boundary

Use one typed allowlist for stored audit fields, local API responses and exports. Permit fixed enumerations, bounded numbers, timestamps, opaque IDs and validated source application identifiers. Resolve display names from local metadata where available. Generate titles and summaries from fixed templates and approved fields. Use fixed reasons such as `blocked_app`, `concealed_type`, `api_token`, `private_key` and `custom_pattern`. Custom rules report the fixed category.

Omit clipboard content, partial matches, content hashes, file names and paths, raw plugin or OS errors, arbitrary labels, device addresses, pairing tickets, credentials and provider URLs. Omit the content type and size for pre-read capture blocks when unavailable. Audit collection adds no content reads, hashing or directory enumeration. Audit records stay in the local profile. They do not enter sync, OTLP, PostHog or diagnostic bundles. Export requires an explicit local user action.

### 4. Storage, completeness and retention

Use private SQLite segments and a small catalogue in the Engine profile. Rotate by observed UTC day and file size. Remove whole segments during expiry or space retirement so that those operations release disk space without a row-by-row rewrite. A trace and its steps, attempts, and targets stay in one segment. Preserve trace identity and global sort keys for lookups by history, target, time and impact. Keep list and detail responses bounded. Stream exports in bounded batches with time and size limits. Finish each database read before writing the batch to the client so a slow export cannot hold a database read open.

Use one audit writer. Business paths make nonblocking attempts to enqueue already prepared metadata. They do not wait for audit database I/O or hold a business lock across it. Set hard limits on queue length, step count per trace, field sizes and on-disk audit usage, including journal files. Enforce storage limits during sustained load as well as during scheduled cleanup. Retain records for 30 days by default. The second phase adds 7- and 90-day options. Audit cutoffs and caps apply independently of History retention and favorites.

On overflow, a cap hit or write failure, continue the primary operation. Mark the affected trace incomplete when it can be identified. Expose a time-window warning when the failure cannot be attributed to one trace. Publish current audit availability through the list response, independently of whether the list contains matches. Persist the gap marker when the writer can write again. A crash can lose queued events or a gap marker. After restart, render recorded in-flight steps with no terminal evidence as unknown. A trace that never reached storage may be absent. An empty list therefore establishes only that no matching records were found.

### 5. Local API and Desktop workspace

Propose `GET /v1/audit/traces` for paginated results and collection availability. Support filters for time, kind, trace or history ID, origin, content type, target, impact and reason code. Propose `GET /v1/audit/traces/{id}` for the ordered steps, attempts, evidence completeness and related trace references. Add a content-free `audit` event to `/v1/events`. Treat events as refresh hints. Fetch the current snapshot on workspace open, reconnect and notification. The existing event stream does not replay missed events.

Place Audit Log on the Desktop Activity Rail. Use the existing master-detail prototype with a filterable list, a timeline and a structured view of the approved fields. Present known incomplete records and collection gaps alongside the affected results. Recovery actions use the original history item and the existing send path. If history is unavailable, keep the audit evidence and disable resend.

In Phase 2, add `POST /v1/audit/export` for allowlisted JSONL and CSV. Add `POST /v1/audit/clear` for the local clear operation. The audit writer retires the prior generation and creates `audit.cleared` in one catalogue transaction. Return success after commit. Unlink retired files and retry incomplete removal on reopen. Keep the generation attached to the accepted operation so queued entries and late results from the prior generation cannot restore cleared traces. A failed transaction leaves the previous records and generation intact. Apply normal retention to the clear receipt. Bind an export to the generation it began in and stop it before the next batch if that generation changes. Previously emitted bytes and exported files are outside the local clear operation.

## Delivery and acceptance

### Phase 1 · Queryable local audit

Deliver capture and receive admission, processing policy outcomes, commit, per-target send attempts and a read-only Desktop workspace. Wire host pre-read capture blocks into the audit stream when the host supplies a content-free event. Display any stage outside the current coverage as unavailable.

Run the normal local service and Engine in end-to-end acceptance with synthetic content. Verify a policy block that produces no history row, local write versus remote receipt, Relay storage without receipt, retry versus request replay, and weak references after history removal. Inject audit failure and queue pressure while verifying that the business operation completes. Restart with an unfinished recorded attempt and verify the unknown state. Check that the audit data excludes injected content and identifiers outside the allowlist. Verify the Desktop read-only view with those same outcomes.

### Phase 2 · Local application and management

Add local clipboard application, Action lineage and outcome, trust events, history removal details and audit management. Validate local application only after the host reports it. Verify cancellation or commit failure after an Action provider effect. Verify JSONL and CSV against the allowlist, concurrent clear with a late result, rollback on clear failure and bounded primary-path latency during a slow export. Verify settings and the Desktop management flows through their normal entry points.

For each phase, retain a reproducible acceptance artifact with the source commit, exact commands, synthetic fixture parameters, allowlisted API or export snapshots and assertion results. Record platform and native UI coverage separately.

### Performance acceptance

These are proposed acceptance limits. Measure on each OS and hardware class in the delivery scope. Reuse the [Desktop benchmark harness and report format](../../architecture/desktop-benchmark.md) where applicable. Use the same source revision for both sides of the comparison. The benchmark harness bypasses the audit collector for the control run. Use the same machine, build options, history fixture, transport and telemetry settings. Use isolated profiles, alternate control and audit runs, and compute latency percentiles from monotonic timestamps. Warm up both sides for 60 seconds. Run three matched pairs per workload and require each pair to meet the limits.

Use two real `unicd` processes with one paired peer over a fixed loopback transport. Drive 600 distinct submissions per run at 20 per second, using 95% synthetic 1 KiB text and 5% synthetic 256 KiB PNG. Saturate the audit path separately with 100 submissions per second for 10 seconds. Run the read workload against 50,000 retained traces or a representative fixture at 90% of the audit disk limit, whichever occurs first. Use a fixed mix of successful sends, policy blocks and incomplete traces. Exercise filtered pages and trace details during the primary workload. Include retention pruning and a stalled audit writer in separate runs. Phase 2 adds a throttled export, a concurrent clear and active local application. The clear run uses a near-capacity audit store.

| Gate | Pass limit |
|---|---|
| Primary service latency | From observation or submission entry to its result, and separately from dispatch to a confirmed receive receipt, the audit-side p95 increase is at most the greater of 2 ms or 10% of the matched control. The p99 increase is at most the greater of 5 ms or 15%. Apply the same limits during concurrent reads, pruning, a stalled writer, and Phase 2 export and clear. Phase 2 applies these limits to the local apply report as well. |
| Primary service correctness under pressure | Zero extra business timeouts or failed commits, sends or applications compared with the matched control. Count failures separately from latency. Require the same terminal business outcomes under the controlled workload. |
| Audit write latency | At 20 submissions per second, p95 enqueue-to-query visibility is at most 250 ms and p99 is at most 1 second, with zero drops. After the burst, drain accepted audit entries within 5 seconds of stopping submissions. Under a stalled writer or deliberate overflow, allow drops within the queue limit and verify the incomplete-record or collection-gap indicator. |
| Audit reads and Desktop display | Under concurrent submissions, a filtered page of 50 traces and a detail response with up to 128 steps each complete within 100 ms at p95. Measure over at least 100 requests per query shape. On each Desktop platform in scope, a warm workspace open or trace selection displays the result within 250 ms at p95 over at least 40 actions of each type. Measure from input to the first visible result. |
| Phase 2 management | At near capacity, each of the three clear runs completes within 2 seconds, measured from request to durable receipt. A stalled export client can hold no database read open between batches. On clear, an older export stops before reading the next batch. |
| Audit disk and queue limits | At most 1,024 queued events, 2 KiB of encoded metadata per event and 128 persisted steps per trace. Beyond those limits, keep the trace bounded and expose missing evidence. Combined audit database, journals and audit-owned temporary files stay within the default 512 MiB disk limit throughout the run. Exclude user-selected export destinations. The near-capacity run must cross a retention or space-pruning boundary. |
| CPU and memory | Over a five-minute connected idle run, audit adds at most 0.5 percentage points of average CPU use on a one-logical-core scale and 8 MiB of median memory per service process. Over the active workloads, audit adds at most 15% CPU time per completed submission and 32 MiB of peak memory per service process. Use the existing platform memory metric from the benchmark harness. |

Record raw samples, sample counts, control and audit p50/p95/p99, failures, queue high-water mark, drops, maximum disk usage, CPU and memory. Sample resources at least every 100 ms during load and observe audit allocation or file high-water marks for hard caps. Record the exact OS, CPU, storage and binary identities. A skipped platform or workload remains unverified. Publish the report and checksum manifest with the reproduction command. A functional smoke run does not satisfy the performance gate.

## Scope

This proposal covers local observations and local exports. A fleet-wide audit, remote clipboard application proof, user paste detection, and mobile audit UI are outside the proposal. Engine integrations can provide the same local recording coverage to mobile hosts.
