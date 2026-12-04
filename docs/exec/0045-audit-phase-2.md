# 0045 Phase 2 acceptance

This receipt covers local audit evidence and management. See the
[pipeline architecture](../architecture/pipeline.md#local-audit-log) and the
[local service contract](../contracts/local-service-contract.md#local-audit-log).

## Reproduce

Run on macOS from the repository root. Each scenario uses an isolated profile
and synthetic data. The software-view case uses the production Desktop
renderer and service with an injected export destination.

```sh
audit_receipts=$(mktemp -d /private/tmp/unic-audit-phase2.XXXXXX)
TMPDIR=/private/tmp UNIC_HEADLESS_E2E=1 UNIC_HEADLESS_ARTIFACTS="$audit_receipts" \
  go test -race ./e2e/headless -run '^TestProductionHeadless$' -count=1 -v

action_receipts=$(mktemp -d /private/tmp/unic-audit-action.XXXXXX)
TMPDIR=/private/tmp UNIC_ACTION_RECEIPTS="$action_receipts" \
  go test -race ./e2e/actioncontent -count=1 -v

channel_receipts=$(mktemp -d /private/tmp/unic-audit-channel.XXXXXX)
TMPDIR=/private/tmp UNIC_E2E=1 UNIC_E2E_ARTIFACTS="$channel_receipts" \
  go test ./e2e/cli -run '^TestMarketplaceLivePluginUpdate$' -count=1 -v

make desktop-e2e CASE=data-binding
```

The headless manifest records the source commit, source-file checksums,
binary checksums, and assertions. The headless receipt includes filtered JSONL
and CSV exports, trace details, and a synthetic slow export with 400 traces.
The first run stopped after the burst fixture failed to reach its expected
trace count. The paced fixture requires each group of 40 traces to commit
before adding the next group. The first paced run timed out with a reduced
Unix socket receive buffer. The final run passed with the normal socket
settings and paused reads after the first export bytes. The exact cause of
the reduced-buffer timeout remains unverified.

The final macOS ARM64 process run verified rollback after an injected SQLite
failure, retained history after clear, and a rejected late audit write. The
slow export ended with a generation conflict. The observed submission and
clear took 18 ms and 95 ms in that run.

The Action receipt uses a real plugin subprocess. The plugin writes a fixture
marker before cancellation and can return an ordinary URL as text. The audit
record keeps the source and result relationship and the local outcome. The
current Action contract carries text alone. The audit record reports a possible
external effect as unknown and omits the URL.

The channel receipt records successful add, policy change, and removal through
the service. The scenario checks that a stale revision adds no removal event
and that provider metadata stays outside the audit record.

The Desktop software-view case passed export, retention, clear confirmation,
and service restart. The unchanged history count confirmed the separation
between the audit and history stores. Linux ARM64 and Windows ARM64 Desktop
builds passed.

## Near-capacity clear

The original capacity measurements in this receipt use the earlier 256 MiB
default. The local service now reports a default target of 512 MiB for both
fresh and existing profiles. An existing profile kept its saved 90-day
retention after restart with the new build.

At the 512 MiB target, three production clear runs started with 463.50 MiB
of database and WAL after pruning 200 expired traces in each run. The clear
requests returned in 321.10, 338.80, and 386.66 ms. The combined database,
WAL, SHM and rollback journal peaked at 464.08 MiB. Every clear receipt
survived restart.

On macOS ARM64, three production service runs started from a 243,286,016-byte
audit database. The retention request removed 200 expired traces before each
clear. The three clear requests returned in 1841.29, 1942.25, and 1839.11 ms.
Each returned the only remaining trace, and a service restart preserved the
receipt. The sampled database and WAL peak was 480,429,128 bytes in each run.
All three runs exceeded the 256 MiB disk limit.

The fixed build ran against the same fixture. Clear returned in 73.74,
105.16, and 115.95 ms. The sampled database and WAL peak was 245,135,928
bytes (233.78 MiB), and the peak including SHM was 245,168,696 bytes. Each
run crossed the same retention boundary and verified the receipt after a
service restart.

An additional run started from a 254.17 MiB fixture with audit attempts and
targets. The file observations show that the writer truncated the WAL before
committing the clear. Clear returned in 129.41 ms. The sampled database and
WAL peak was 268,022,384 bytes (255.61 MiB). Including SHM, the peak was
268,055,152 bytes. The clear removed all attempts and targets. The receipt
persisted across restart.

The capacity runner sampled the database, WAL, SHM and rollback journal
from fixture setup through restart. It requested 0.2 ms between observations
and recorded the actual observation count and largest interval per run.
The same build passed `TestProductionHeadless` under the race detector,
including clear rollback, retention, late writes and slow-export cancellation.

## Matched process latency

The macOS ARM64 run used two local `unicd` processes over a fixed TCP loopback
transport. Each workload used three audit-off and audit-on pairs. Each arm
warmed for 60 seconds and processed 600 distinct submissions. The target
rate was 20 per second. Text and PNG made up 95% and 5% of the workload. The
control bypassed the collector through the existing Engine audit option. Both
arms used the same binary and telemetry settings. The fixture probed the sender's
confirmed receive receipt and verified the directory-backed clipboard bytes
after each application. An independent timing probe measured the application
report call.

Two initial slow-export runs reached the 30-second stream deadline while
submissions were still in progress. They covered 521 and 571 of the 600
samples. The runner retained both results. One retry of each pair opened
the next throttled stream before closing the previous stream. Both audited
retries covered all 600 samples, as did the first pair in the initial run.
All three fully covered slow-export pairs exceeded the submission, receive
receipt and end-to-end clipboard application latency limits. The first pair
also filled the audit queue and reported 7,741 dropped audit events.

The concurrent clear requests returned in 5840.32, 86.72, and 706.18 ms. Each
request overlapped business operations. The first pair exceeded the 2-second
clear limit and the latency limits. The other two pairs met both sets of limits.
The initial full queue predated the first clear request. The reported interval
includes writer wait and transaction time.

The backlog fixture paused the audit writers and offered 1,000 capture-block
reports to the receiver over ten seconds. All three audit runs reached
1,024 queued events and recorded a persisted overflow gap. The time from
releasing the writer to reading the drain marker was 63.09, 87.73, and
108.4 ms. Two pairs met the latency limits. The third exceeded the submission,
receipt and clipboard application p95 limits.

Each table cell shows the pooled p95 in milliseconds from 1,800 samples per
mode. The pass column uses the per-pair p95 and p99 limits. The initial and
retry runs completed 13,200 measured operations with zero business failures.

| Workload | Submit off → on | Receive receipt off → on | Clipboard apply off → on | Pairs passing latency limits |
|---|---:|---:|---:|---:|
| Slow export | 8.15 → 38.34 | 8.17 → 19.39 | 4.20 → 14.49 | 0 / 3 |
| Concurrent clear | 10.08 → 39.49 | 11.18 → 37.80 | 5.92 → 14.74 | 2 / 3 |
| Write backlog | 9.79 → 12.93 | 10.97 → 14.92 | 5.05 → 9.77 | 2 / 3 |

The audit history lookup scanned the fixture's trace table in a separate
query-plan check. An explicit nonempty history-ID predicate selected the
existing partial index. The writer and exact history-ID queries now use that
predicate.

An instrumented follow-up used a single binary with the old lookup in one arm
and the indexed lookup in the other. Each arm processed 240 operations with
audit enabled. Sender write batches of at least 5 ms fell from 162 to 13.
Both arms completed every business operation and recorded zero drops. The
indexed arm spent 1,171.86 ms of its 1,173.48 ms clear request in the transaction
body and 0.018 ms waiting for the writer. The experiment did not reproduce
the previous 5.84-second clear.

### Indexed matched rerun

The same macOS host repeated all 18 arms with the indexed queries. The run
completed 10,800 measured operations with zero business failures. All three
slow-export arms ran through the full sample window with zero audit drops.
The concurrent clear requests returned in 102.57, 101.30, and 526.70 ms. All
backlog arms confirmed a persisted gap after the queue reached 1,024 events.
They drained within 130 ms after releasing the writer.

| Workload | Submit p95 off → on | Receive receipt p95 off → on | Clipboard apply p95 off → on | Pairs passing p95 and p99 limits |
|---|---:|---:|---:|---:|
| Slow export | 7.31 → 7.49 | 6.93 → 6.84 | 3.67 → 3.65 | 3 / 3 |
| Concurrent clear | 8.55 → 8.43 | 7.52 → 7.55 | 3.90 → 3.95 | 2 / 3 |
| Write backlog | 8.57 → 11.28 | 8.43 → 13.34 | 4.68 → 8.18 | 2 / 3 |

The third concurrent clear pair exceeded the receive receipt p95 and p99
limits. Its slowest receipts occurred outside the clear interval. The third
backlog pair exceeded the submission, receipt and application limits. Its
largest p95 differences occurred after the writer pause ended.
All paired runs met the active memory limit. The greatest peak physical
footprint increase was 21.69 MiB. At least one node in every pair exceeded
the 15% active CPU time limit. The greatest increase was 142.33%.

The connected idle comparison ran for five minutes in each mode. Both nodes
met the CPU and memory limits. The measured median physical footprint
increased by 3.70 MiB on the sender and 3.03 MiB on the receiver. The
one-core CPU percentage-point change stayed below 0.01 on both nodes.

### Steady audit visibility and query shapes

At a measured rate of 20 business submissions per second, both arms completed
600 submissions and peer receipts. All 600 audited sender traces became
query-visible with zero recorded drops on either node. From enqueue to first
query visibility, p95 was 25.98 ms and p99 was 30.33 ms. The audited filtered
50-row list and 128-step detail each returned the expected result in all 120
requests. Their p95 latencies were 12.55 ms and 16.78 ms respectively.

The synchronous burst offered 1,000 requests to each arm at 100 per second.
The audited arm committed 1,000 submissions, delivered 968 peer receipts, and
reported 32 superseded sends. Both writers drained within 29 ms with zero
recorded drops. The control committed 942 submissions, delivered 657 receipts,
and reported 285 superseded sends. Its remaining 58 requests hit the local API
concurrency limit. The control failure prevents a matched terminal-outcome
claim for this workload.

A bounded retry used the existing asynchronous submission option and read the
committed results afterward. Both arms accepted 1,000 submissions at the same
measured rate, with zero HTTP rejections or unexpected business outcomes.
The control recorded 935 receipts and 65 superseded sends. The audited arm
recorded 921 receipts and 79 superseded sends. Both audited writers drained
within 83 ms and reported zero drops. The peer contract permits a newer send
to supersede an earlier pending send.

## Global storage capacity baseline

A production daemon at `b072c1753` started each workload from a separate copy
of a 254.17 MiB audit database. The sampler followed the audit database and
sidecars from setup through shutdown. The three workloads exceeded the
256 MiB limit without failing a service request.

| Workload | Peak including audit sidecars | Observed outcome |
|---|---:|---|
| Ordinary audit writes | 259.87 MiB | A post-write prune removed about 8,000 retained traces. |
| Pinned SQLite read snapshot | 259.63 MiB | The reader kept a stable snapshot while the WAL grew. |
| Large retention sweep | 482.90 MiB | The retention request removed 17,005 expired traces. |

The previous clear fix stays within the measured bound for its own workload.
The storage gate remains open for the wider writer and maintenance workload.
The indexed matched-run binary reproduced all three failures. Its sampled
peaks including sidecars were 259.86, 259.86, and 482.90 MiB respectively.
An isolated macOS ARM64 SQLite VFS probe rejected WAL growth at a 640 KiB
test budget. The pinned reader kept its snapshot. After it released the
snapshot, the writer checkpointed, resumed, and reopened with a valid value
and successful `quick_check`. This probe uses a synthetic database and clean
reopen. The production audit store still uses its existing file handling.

## Segmented SQLite acceptance

The final development format starts a new audit catalogue and segments. It
ignores any `audit.sqlite` from the earlier development prototype. The
prototype file stays in place and its data and settings are outside the new
catalogue. A macOS ARM64 real-daemon check covers rollover, query, expiry,
clear and restart under the new format. The original file kept the same hash
after the new store was cleared and restarted. The 512 MiB run observed a
9.47 MiB peak and returned the committed clear receipt in 3.71 ms.

The final catalogue uses active membership for both reads and file cleanup.
A replay recreated an owned segment file after clear committed. Startup
removed it and preserved an unrelated file in the segments directory. The
segmented read path resolves lineage once. The production schema omits the
unused request ID and source application name columns.

An 8 MiB test-only override repeated the sequence with a pinned SQLite
reader. The service recorded a `disk_cap` gap. The snapshot stayed stable,
and the writer committed a new record after release. The sampled peak was
1.88 MiB. Clear returned in 2.26 ms and the receipt survived restart.

A short follow-up used one audit-off/audit-on pair per workload, a ten-second
warmup and 240 operations per arm. All 1,440 business operations completed.
The slow export and concurrent clear pairs met the latency thresholds. The
clear receipt took 6.44 ms and overlapped one business operation. The backlog
pair recorded its persisted overflow gap and drained within 163 ms. Its
submission, confirmed receipt and end-to-end application latency exceeded
the thresholds. This short comparison measured the original segmented
prototype. The final development format requires a fresh performance run.

## Acceptance limits

An isolated named macOS pasteboard verified end-to-end native clipboard
application in standalone and Desktop-owned service lifecycles. Both paths
read back the exact bytes and returned ordered audit application steps for
the same attempt. The general pasteboard, graphical save dialogs, and native
Desktop display performance remain open. Linux and Windows runtime acceptance
remains open. The headless application check uses a separate adapter process
and a directory-backed clipboard fixture. The near-capacity run
measures the clear and retention operations against an isolated, seeded
database. The historical global disk failures were measured before segmentation.
The segmented acceptance covers its listed workloads, one pinned snapshot,
and process restart. Sustained 512 MiB growth and cross-platform crash
recovery remain open.

Docs-Verified: docs/architecture/pipeline.md
Docs-Verified: docs/architecture/desktop-runtime.md
