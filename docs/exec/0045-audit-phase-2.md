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
existing partial index. A timed experiment is needed to measure its effect
on writer throughput and clear latency.

## Acceptance limits

Native Desktop save dialogs and system clipboard behavior remain unverified
in this receipt. The headless application check uses a separate adapter
process and a directory-backed clipboard fixture. The near-capacity run
measures the clear and retention operations against an isolated, seeded
database. The global disk bound for ordinary writer growth and other
maintenance transactions requires separate measurements.

Docs-Verified: docs/architecture/pipeline.md
Docs-Verified: docs/architecture/desktop-runtime.md
