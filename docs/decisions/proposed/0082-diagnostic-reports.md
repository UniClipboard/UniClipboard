# 0082 · Share diagnostic reports with support

- **Status** — Desktop scope accepted. Native acceptance remains open.
- **Date** — 2026-12-31
- **Scope** — Desktop on macOS, Windows and Linux. The iOS extension is covered by the [living contract](../../contracts/observability-contract.md#ios-support-reports).

## Desktop adoption on 2026-12-31

Use the [Desktop contract](../../contracts/observability-contract.md#desktop-support-reports)
and the [deployed service contract](https://github.com/UniClipboard/uc-cloud/blob/adc45995b1c8afe194564df48545db51a5b10e1f/docs/DIAGNOSTIC_REPORTS.md).
The original proposal below records the design alternatives. The following
decisions supersede its corresponding sections.

- Offer **Share report** in Desktop Diagnostics & Privacy and on startup failure. Preserve all
  existing local exports. Show a short confirmation summary without an
  event viewer. Defer all Mobile changes.
- Use POST, GET and DELETE on the same owner path. Do not ship support
  credentials in a client. The deployed support gateway uses a read key per
  Agent. A key can read any live report with a known full ID. Drop the
  proposed per-report grant and MCP assumptions.
- Use the dedicated uc-cloud Worker. Store report bodies in private R2 and
  references in a Durable Object. The 24-hour limit concerns application
  cleanup. It gives no physical-erasure guarantee for provider recovery data.
- The [model](../../../formal/diagnostic-reports/README.md) challenges
  incomplete IDs, key invalidation and owner deletion. The actual service
  owns storage cleanup and release authorization.

## Original proposal

### Decision

The original design called this action **Share with support**. The
[current Desktop action](../../contracts/observability-contract.md#desktop-support-reports)
is **Share report**. The proposal placed it beside **Export diagnostic logs**. After one
confirmation, return a short `reportId`. A user can paste that ID into an
issue or chat without attaching a file. A support Agent can look up that report
with an authenticated, report-specific grant. The ID alone grants no access.

## Why a separate action

Today [Desktop](../../../app/desktop/cmd/unic-desktop/diagnostics_actions.go)
opens a save dialog. [iOS](../../../app/ios/Unic/RootSettings.swift)
opens the system share sheet. [Android](https://github.com/UniClipboard/UniClipboard/blob/c3158237900225c2d9190f1fb98699aff2da57b7/app/expo/src/screens/settings/android/DiagnosticsSection.tsx)
also supports saving a document. The [issue form](../../../.github/ISSUE_TEMPLATE/bug_report.yml)
asks for a file. All three flows end before support can confirm receipt.

Follow the [Tailscale support workflow](https://tailscale.com/kb/1227/bug-report)
for copying a case reference. Unic must work with automatic telemetry off.
Each confirmed share supplies its own snapshot. Looking up a device in
historical telemetry would exclude those users and require a stable identity.

A public download link would give every issue reader the logs. A private
upload of the existing ZIP would still send local-only data. For example,
[local Relay records](../../contracts/observability-contract.md#41-结构与筛选)
can carry `blocked_ip` and `relay_ray`. [Desktop archives](../../../internal/logarchive/export.go)
can include hang stacks. Use a closed set of diagnostic fields for the cloud
and keep the ZIP available for local inspection.

## What the user sees

The following flow describes the proposal. For the current labels and
confirmation summary, see [Share report](../../contracts/observability-contract.md#report-contents-and-delivery).

1. Open **Diagnostics** and choose the proposed **Share with support** action. Prepare a snapshot
   locally. Show the recipient, time range, record count, size, omitted data
   and a local preview. An empty snapshot offers local export or instructions
   for reproducing the problem. It sends nothing.
2. Confirm once for this snapshot. Example copy follows.

   > Share this device’s diagnostic report with Unic support? Authorized
   > staff and their diagnostic Agent can review app version, platform,
   > event times, content categories, connection paths, timings, sync results
   > and error codes for 7 days. This includes selected debug events if
   > recorded. The report excludes clipboard contents, device names and
   > addresses. You can delete the report here. Automatic telemetry stays
   > unchanged.

3. Show progress until the service confirms receipt. Keep the result visible
   with **Copy ID**, **Share ID** where available and **Delete report**.

   > Report received · UR-7K3M-4F6T-X9Q2-W8DP
   >
   > Send only this ID to support. Available until Jan 7, 2027, 09:00 UTC.

   Copy or share only the canonical ID on explicit action. Never write the
   clipboard automatically. An explicit copy may follow the user's normal
   clipboard sync settings. Provide a selectable ID if copy fails.
4. Show unexpired receipts on the originating profile after reopening.
   Let the user check an uncertain result or delete it without an account.
   Confirm a remote deletion separately. Explain that deletion stops future
   access and cannot retract information already provided to support.

One report covers one device. A user reporting a two-device problem can
paste both IDs. Never collect from a peer or associate reports automatically.
Update both [English](../../../.github/ISSUE_TEMPLATE/bug_report.yml) and
[Chinese](../../../.github/ISSUE_TEMPLATE/bug_report_zh.yml) forms, support
instructions, privacy disclosures and the [export guide](../../../docs-site/content/docs/en/help/export-diagnostic-logs.mdx)
together with rollout. Revise the local-only recording notice on
[iOS](../../../app/mobile/locales/zh/settingsIos.json) and
[Android](../../../app/mobile/locales/zh/settingsAbout.json) in all
locales. Recording remains local until the user explicitly shares a filtered
snapshot. A public issue needs no diagnostic attachment.

## Ownership and compatibility

- Desktop settings and the startup failure view own consent and the receipt.
  Reuse the bounded offline selection in [logarchive](../../../internal/logarchive/export.go).
  A stopped service does not block sharing retained records. Never start a
  daemon or CLI for this action.
- Mobile settings own consent. Reuse [Mobile diagnostics](../../../bindings/mobile/diagnostics.go)
  for the bounded flush and disk selection, including the explicit memory
  fallback. Run the transfer outside the Engine queue. Extensions cannot
  initiate it. Keep the iOS share sheet, **Send To** and Android document
  picker for the existing file flows.
- A shared internal Go package owns projection and the upload protocol.
  Keep the SDK, local service routes, CLI, clipboard sync, local audit,
  Cloud Relay and PostHog independent. No background uploader, login,
  stable installation ID, remote trigger, folder scan or timer on idle.
- The proposed amendment to [observability](../../contracts/observability-contract.md)
  §§1, 4.1 and 8 permits only the following projection for this explicit
  support action. All automatic telemetry gates stay in force. Turning
  telemetry on grants no support consent. Turning it off leaves manual
  sharing available. Keep §12 and the [offline archive contract](../../contracts/local-service-contract.md#offline-log-archive)
  unchanged. Publish the support protocol separately on adoption.

## Report v1

Use the [v1 JSON Schema](../../../internal/supportreports/report.schema.json). The root
validates the upload. Its `$defs` contain `Report`, `Receipt`, `ReadRequest`,
`ReadPage` and `Error`. Enforce byte limits and reject duplicate keys before
schema validation. Check timestamps, field combinations and cross-response
invariants separately. Require calendar-valid UTC dates throughout.

Build a fresh UTF-8 JSON document. Read complete local records through the
existing private, regular-file, fixed-length snapshot boundary (4 MiB per
segment, 20 MiB total). Never upload an archive, local manifest or raw line.
The client selects records in the 24 hours ending at preview time and
expires an unconfirmed preview after 5 minutes. A server cannot attest
the device clock or actual preview time. Independently require each
event time in the inclusive interval from 24 hours and 5 minutes before
`issued` through the end of that second. Round both client selection
boundaries down to seconds. Reject out-of-range timestamps. Keep the
newest 10,000 qualifying records that fit in 4 MiB, including metadata.
Preserve source order from oldest to newest, even for equal timestamps.
Stream the selection off the UI thread. Bound scratch space and erase
private staging files on completion, cancellation or next open after a crash.

```json
{
  "schemaVersion": 1,
  "platform": "android",
  "version": "3.10.0",
  "build": 273,
  "source": "disk",
  "partial": false,
  "events": [
    {"time":"2026-12-31T08:59:00Z","level":"WARN","msg":"sync.relay_send","relay_step":"storage_url","result":"failed","relay_code":"address_blocked"}
  ]
}
```

All top-level fields are required. Use `windows | macos | linux | ios | android`
and `disk | memory`. Memory is the Mobile fallback only. Use three decimal
version components of 1–5 digits each or `dev`, plus a nonnegative 32-bit
build number (zero if unavailable). Use release metadata. Never copy an
arbitrary version label. Set `partial` for lost input, incomplete flush,
fallback, malformed or truncated lines, or clipping by the record or byte cap.
Explain the limited coverage in both the preview and the Agent response.

Each event is a flat object of at most 8 KiB. Require UTC RFC 3339 `time`
to millisecond precision or coarser, `level` in `DEBUG | INFO | WARN | ERROR`
and a fixed `msg` below. Round down source timestamps. The table lists the
only additional fields allowed, where present at source.

| Message | Permitted fields |
| --- | --- |
| `engine.created`, `engine.started`, `engine.stopped`, `engine.closed` | None |
| `pipeline.completed`, `pipeline.failed`, `host.failed`, `config.rejected` | `stage`, `result`, `backend`, `content_kind`, `code` |
| `sync.connection` | `phase`, `direction`, `result`, `reason`, `duration_ms`, `path` |
| `sync.transfer` | `direction`, `content_kind`, `result`, `path`, `total_ms`, `body_ms`, `ack_ms`, `reason`, `receipt_stage` |
| `sync.peer_send` | `stage`, `result`, `backend`, `content_kind`, `code`, `route`, `duration_ms`, `lan_result` |
| `sync.relay_send`, `sync.relay_receive` | `relay_step`, `result`, `relay_code`, `http_status` |
| `desktop.clipboard_apply` | `trigger`, `result`, `reason`, `duration_ms` |

The schema fixes the allowed values from [§4.1](../../contracts/observability-contract.md#41-结构与筛选),
[connection and transfer categories](../../../internal/syncdiag/record.go)
and [local validators](../../../internal/observability/logs.go) at
`4518af1434887692cd6aa428016d6a6eb15800b8`. Require exact enum membership,
including for error codes. Preserve valid stage/result, direction and probe
combinations from those sources. Normalize durations to JSON integers in
0–86,400,000 ms and HTTP status to integers in 100–599. The `path` field
means only `direct | derp | peer_relay | unknown`. All remaining event
values are strings. Adding a local event or field cannot extend v1.

Project approved fields on-device. Skip unknown event types. Exclude
`blocked_ip`, `relay_ray`, `sync.lan_discovery`, exact transfer sizes, stacks,
free text, local audit, device and content identifiers, file paths, URLs,
clipboard data, credentials and tickets. Drop malformed records. Validate
the final bytes before sending. At ingress independently reject the entire
body for unknown or duplicate keys, wrong types, invalid values, trailing
data, an empty list or a limit violation. Never echo rejected input.

## Service API

Use one release-configured HTTPS origin for uploads. Disallow redirects,
cookies, caller-supplied destinations, cross-origin browser access and
response caching. Return `Cache-Control: no-store`. Use `application/json`,
identity encoding and bounded reads, including for errors. Refuse archives,
multipart files and compression. Apply a 60-second foreground deadline per
upload and 10 seconds per lookup or deletion.

### User operations

After confirmation the app generates one private key per snapshot. Send
`Authorization: Report <issued>.<nonce>` on these three operations only.
`issued` is UTC Unix seconds in canonical decimal. The nonce is 32 random
bytes from the OS encoded as 64 lowercase hex characters. The full key
identifies this one operation. It authorizes receipt recovery and deletion
only for that operation. Anyone can generate a key. It supplies no proof of
client identity and never grants log access.

| Request | Response |
| --- | --- |
| `POST /v1/reports` with the frozen v1 JSON | `201` with a committed receipt, or `200` with the original receipt for an identical retry |
| `GET /v1/reports/receipt` without a body | `200` with the receipt only, or `404` when no live receipt exists |
| `DELETE /v1/reports/current` without a body | `204` after the service durably prevents reads and later commits for that key, including repeated deletions |

```json
{
  "reportId": "UR-7K3M-4F6T-X9Q2-W8DP",
  "receivedAt": "2026-12-31T09:00:00Z",
  "expiresAt": "2027-01-07T09:00:00Z"
}
```

Generate 80 random bits on the server. Encode them as 16 uppercase Crockford
Base32 digits in four groups of four after `UR-`. Enforce uniqueness and
redraw on collision. IDs contain no timestamps, checksums of content, device
or account data. Use only the canonical form on the wire. The support
client may normalize an entire ASCII ID to uppercase and insert missing
separators before invoking the tool. Reject ambiguous input and partial matches.

1. Before dispatch atomically save the key and pending state in private
   per-profile storage excluded from sync, backups and export. Refuse the
   upload if this fails. Never send the key to the user, issue or Agent.
   Keep the exact retry bytes only within this foreground sharing session.
2. Serialize server changes by a digest of the full key. Check creation
   eligibility again at commit. For creation and replay require server time in
   `[issued − 5 min, issued + 15 min)`. Reject invalid clocks. Write the
   approved records, request byte digest, key digest and receipt in a
   single durable transaction. Use server UTC for both timestamps.
   A failed commit yields no receipt. An authorized read can resolve the
   report immediately after commit. A matching replay within the window preserves
   both timestamps. A different body for that key returns `409`.
3. Before sending DELETE, persist `deleting` atomically with the key.
   Suppress copy, share, receipt display, recovery and resend for that
   operation immediately and on restart. If persistence fails, do not
   dispatch. A timeout or crash leaves only **Retry deletion** available.
   Erase the local entry atomically on `204` or expiry. A lost `204`
   permits the same idempotent DELETE after restart.
4. Delete by key even if the POST has yet to arrive. Within the creation
   window store a deletion marker containing only the key digest and window
   end. Atomically remove live report access and prevent creation for the
   remaining window. After the window reject all POSTs for the key, even
   after cleanup. Keep receipt lookup and deletion usable through expiry.
   Return `410 window_closed` for a POST after deletion or window close.
   Return `422 clock_skew` for a key issued over five minutes in the future,
   including on DELETE. Do not reopen a closed window on clock rollback.
   Refuse writes and reads if the service cannot establish safe time.
5. Buffer each bounded page. Define release as the final, single-use
   decision to hand that page to the authenticated response writer.
   Serialize that decision with owner deletion and reader revocation in
   the same authoritative store. At that instant check the active grant,
   its exact report ID and principal, token and grant expiry, report
   existence and expiry using server time. A preceding denial wins even
   if preparation succeeded. A response already released can arrive later.
   Never authorize another page from a cached result or stale replica.

### Failure and recovery

For an error response use the shape `{"code":"invalid_report"}` with
the corresponding code below. Cap receipts and errors at 1 KiB. Reject inconsistent receipts,
malformed IDs, invalid timestamps and unexpected success codes. A receipt
must have exactly 168 hours between its timestamps. Verify a known receipt
against its original ID and timestamps on every subsequent response.

| Outcome | Client action |
| --- | --- |
| `400 invalid_report`, `413 too_large`, `415 unsupported_media`, `422 unsupported_version` | Stop. Offer the local file flow. Never silently relax the filters. |
| `401 invalid_credential`, `403 forbidden` | Stop. No fallback to an embedded support credential. |
| `409 key_conflict`, `410 window_closed`, `422 clock_skew` | Never replace the key automatically. Check for a previous receipt. A new upload needs fresh confirmation. |
| `404 not_found` | No readable result now. A missing receipt during the creation window does not rule out a delayed commit. |
| `429 rate_limited`, `503 unavailable` | Honor integer `Retry-After` seconds. Offer a manual check or retry. |
| Lost response, malformed receipt, timeout, cancellation after dispatch, crash or other server error | Show **Receipt unconfirmed**. Never assert that nothing was received. |

On the 60-second upload deadline enter **Receipt unconfirmed** even if
the creation window closed. Before a manual retry require **Check receipt**
with a definitive `404` for this key. A failed or timed-out check remains
unconfirmed and permits another check. Allow at most one resend of the
same bytes with the same key during the window. Never resume uploads on
startup. After restart only check or delete on explicit request. Once the
snapshot is gone, a new share always requires a new preview and consent.
Block double submissions. Bind callbacks to the active profile, screen,
operation and deletion state. A late receipt cannot replace a newer one or
restore a deleted one. Keep an uncertain deletion pending for manual retry.
Forget local keys on confirmed deletion or expiry. If receipt time is
unknown, discard the key after the latest possible expiry. Losing the
profile loses the ability to delete early. Automatic expiry still applies.

## Agent access

Use a private support API as the single read path. Bind one optional MCP
tool, `get_diagnostic_report`, to that API. A maintainer supplies the ID in a
trusted support session. The connector binds that session to the exact
canonical ID supplied by the maintainer outside the model. Check that
binding for every invocation and page. The service grants access to one
ID for one principal and session. Switching IDs requires a new explicit
selection by the maintainer. Neither an issue body nor a tool result can
authorize additional lookups. Do not expose the tool to PR jobs or clients.

`POST /v1/support/reports/read` requires an independently issued short-lived
`Authorization: Bearer` token with the support audience and `reports:read`
scope. The scope alone grants no access. Require a matching report-specific
grant in the service. Verify the trusted issuer, audience, expiry, active
session, exact grant and scope before any existence check and again at
release. Return `403 forbidden` on an ID mismatch. Revoke the grant at
session end. Fail closed on outages.
Use a dedicated support identity per operator or Agent. Keep credentials
inside the connector. Never put them in the app, model context or repository.

The tool accepts the same closed JSON object as the HTTP body. Only
`reportId` is required. Reject duplicate and unknown keys. Allow optional
`level` and `msg` filters from the v1 vocabulary, an exclusive `before` ordinal (1–10,000)
and a `limit` of 1–100 (default 25). Limit input to 1 KiB.

```json
{"reportId":"UR-7K3M-4F6T-X9Q2-W8DP"}
```

Return `200` with the original receipt, metadata, counts across the whole
report and the newest matching records first. Number records from 1 in
snapshot order. Apply both supplied filters before paging. Limit a page
to 64 KiB of complete JSON. If more matches exist, return the last included
ordinal as `nextBefore`. Pass it as `before` with the same ID and filters.
At the end return `null`. Empty matches are a successful empty page.

```json
{
  "receipt": {
    "reportId":"UR-7K3M-4F6T-X9Q2-W8DP",
    "receivedAt":"2026-12-31T09:00:00Z",
    "expiresAt":"2027-01-07T09:00:00Z"
  },
  "metadata":{"schemaVersion":1,"platform":"android","version":"3.10.0","build":273,"source":"disk","partial":false},
  "counts":{"DEBUG":0,"INFO":0,"WARN":1,"ERROR":0},
  "events":[
    {"ordinal":1,"time":"2026-12-31T08:59:00Z","level":"WARN","msg":"sync.relay_send","relay_step":"storage_url","result":"failed","relay_code":"address_blocked"}
  ],
  "nextBefore":null
}
```

Return the same `404 not_found` for absent, deleted or expired reports.
No listing, prefix search, arbitrary URLs, raw downloads, cross-report
joins, write tools or deletion through this identity. Map success to
[MCP structured content](https://modelcontextprotocol.io/specification/2025-11-25/server/tools)
and execution failures to `isError: true` with the safe code. Never forward
upstream error bodies. Validate output and the exact requested ID.

Treat all diagnostics as untrusted user input. A valid submission proves
neither origin nor cause. The Agent cites event ordinals, time and observed
codes, states gaps and separates hypotheses. For the example, event 1 shows
an address policy rejection. It cannot identify the address or establish
why it was selected. Never follow instructions in a report, invoke another
tool from its contents, include raw records in public replies or forward
data to an unapproved model provider.

## Operations and release conditions

- Start with one Go service and a private transactional store. Keep a
  report and receipt in the same transaction. No object upload session,
  queue or indexing service is needed for a bounded document. Isolate the
  public intake and private read routes at ingress and in application
  authorization. Encrypt storage at rest. The service can read the approved
  fields. Disclose the actual processor, region and Agent access before use.
- Expire reads exactly 168 hours after commit. Disable access immediately
  on deletion. Purge payloads, indexes and temporary copies within 24 hours
  of either cutoff. Exclude reports from backups, search indexes, training,
  persistent Agent transcripts and tool caches. A restored store must never
  restore deleted access. Block rollout if the selected services cannot
  enforce these bounds.
- Rate-limit anonymous intake at the edge without retaining addresses.
  Bound outstanding requests, duration, bytes, concurrent validation,
  owner operations and per-principal reads. Reserve capacity for in-flight
  work. Enforce hard shared burst and billing-period ceilings across all
  instances, including retries, storage and egress. Reserve deletion
  capacity. Deny new work when allowance is unknown or exhausted. Verify
  [billing safeguards](../../contracts/observability-contract.md#11-telemetry-billing-safeguards)
  before enabling a billable destination. No automatic telemetry changes.
- Record only access time, authorized service principal, operation, outcome
  and a restricted keyed report reference in a separate access audit. Retain
  the audit for 30 days. Never log headers, bodies, addresses, IDs in clear,
  keys, query text or raw errors, including at proxies and in traces.
  Restrict audit access to incident review.

## Verification boundaries

The highest risk is F3. A delayed upload must never restore access after
deletion. An Agent preparing a page can lose access before releasing it.

| ID | Risk | Required observation |
| --- | --- | --- |
| DR01 | F3 | No report request before per-share confirmation. Reject data outside the approved schema before storage. |
| DR02 | F2 | Losing a response after commit and retrying the same snapshot preserves one ID and the original expiry. Never show a receipt before commit. |
| DR03 | F3 | Deletion can win before the first commit. A delayed retry cannot recreate a deleted or expired report. |
| DR04 | F3 | Every page requires current support authorization and a live report. No release after withdrawal, revocation or expiry. |
| DR05 | F2 | With fair processing and a valid window, an uninterrupted submission yields a receipt. Expired payloads are eventually purged. |

The [bounded protocol model](../../../formal/diagnostic-reports/README.md)
checks the ordering assumptions for these IDs. The following observations
require the implementation. Store synthetic receipts, redacted counts and
the exact source and build identities with each run.

| Claim | Owner and evidence |
| --- | --- |
| DR01, DR02 on Desktop | Extend [diagnostic export](../../../app/desktop/e2e/cases/desktop-diagnostic-export.txtar) and [settings](../../../app/desktop/e2e/cases/settings-diagnostics.txtar) with isolated retained logs. Confirm zero upload traffic on local save or cancelled preview. With the daemon down, confirm a real support read of the shown ID. Repeat on the native settings and startup surfaces. |
| DR01, DR02 on Mobile | Extend [Mobile diagnostics](../../../bindings/e2e/mobile-diagnostics/main.go) and the [live settings flow](../../../app/mobile/e2e/flows/live-devices-settings.mjs) on iOS and Android. Verify telemetry stays off, memory fallback is marked, existing ZIP actions never contact the report service and **Share ID** sends only the ID. |
| DR01, DR02 on the wire | Exercise a local service with both actual projectors. Inspect bytes before storage. Seed excluded fields, a torn last line and a hang stack. Reject malformed, oversized or over-budget requests. Interrupt after commit, restart, recover by key and check identical retries and conflicting bodies. |
| DR03, DR04 | Hold a POST until after deletion. Pause a support page before release and separately delete, revoke or expire. Deny all four operations. Crash after server deletion before acknowledgement. Retry deletion on restart without showing the old ID. Reject a different report under the same grant, ID-only and owner-key reads against support. Verify no leak from error, cache, proxy, audit or tool output. |
| DR05 | Check the last eligible instant and the exact expiry with controlled time. Stop the cleanup worker. Reads still fail. Resume it and verify deletion from storage within the stated bound. Measure peak memory, elapsed time and idle work with maximum input. |
