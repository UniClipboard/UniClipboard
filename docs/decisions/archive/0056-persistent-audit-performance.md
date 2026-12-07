# 0056 · Persistent local audit performance

- 状态：已归档（2026-12-07）
- 落地：[Clipboard pipeline](../../architecture/pipeline.md), [Desktop runtime](../../architecture/desktop-runtime.md), [Engine contract](../../contracts/engine-contract.md), and [local service contract](../../contracts/local-service-contract.md).
- Date: 2026-12-07
- Architecture targets: [Clipboard pipeline](../../architecture/pipeline.md), [Desktop runtime](../../architecture/desktop-runtime.md)
- Contract targets: [Engine](../../contracts/engine-contract.md), [local service](../../contracts/local-service-contract.md)

## Context

The Audit performance page originally retained at most 1,024 recent sample
positions in Engine memory and one completed GUI-free interval. Restarting
`unicd` removed that history. Users need to inspect earlier performance,
including GUI-free periods, after a service restart and within a selected time
range.

The local clipboard lifecycle audit already owns a segmented SQLite store,
retention setting, generation, and a bounded disk budget. A second performance
store would make the space limit ambiguous.

## Decision

Store all sampled process and plugin performance readings, short-lived process
lifecycle points, and GUI-free session markers in the existing local audit
segments. Preserve the original five-second readings and lifecycle points.
Do not replace them with minute averages. Batch each sampling event before
enqueueing it to the existing nonblocking audit writer.

Performance and clipboard lifecycle records share one `MaxDiskBytes` budget,
one 7/30/90-day retention setting, one oldest-segment retirement order, and
one audit generation. Clearing local audit removes both histories. The default
budget is 512 MiB and the default retention is 30 days. The disk budget can
retire old records before the retention cutoff.

Extend local performance queries with an absolute time range. Return exact
CPU and memory aggregates from retained original readings. Bound chart output
to 1,024 positions; a long-range chart may aggregate display positions and
must report its resolution. A narrower range exposes original lifecycle
points. Show service downtime and missing samples as gaps rather than measured
zero use or continued use. Keep Cue and Stack separate from the resident
GUI-free total. Recover an unfinished GUI-free interval as interrupted after
a service restart.

The trace JSONL/CSV export keeps its trace-only shape. Performance data stays
local and does not enter resource OTLP telemetry.

## Alternatives

- A separate performance database and limit would violate the shared space
  contract and require coordination between two eviction mechanisms.
- Minute-only aggregates would lose short Cue and Stack lifetimes and could
  not answer an arbitrary sub-minute range from original observations.
- Keeping only Engine memory would lose history at each `unicd` restart.

## Verification

Use production `unicd` process acceptance with a nonvisual Desktop fixture
to inspect all process roles, restart recovery, arbitrary ranges, GUI-free
sessions, retention, a shared small disk budget, clear, and trace-only export.
Use software UI acceptance for historical selection and gap rendering. Record
checksums and source identity in the reproducible E2E artifact.
