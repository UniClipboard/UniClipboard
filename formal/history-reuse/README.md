# History publication

F2 covers two arrivals at a single history writer. Run
`go run ./tools/formalcheck all history-reuse` with the [pinned TLC setup](../README.md).
The first publication is durable. The second can stage a file before or after
that publication. A plain echo requires an earlier rich receipt. Invalidation
models deletion, expiry or a modified payload before the second commit.
Verification and the receipt hint are volatile. Publication rechecks the
candidate under the writer lock. A crash before publication loses staged work,
and a restart discards the echo window. The model assumes no restart during
the two operations and eventual scheduling of enabled steps.

| Property | Go guard and negative check |
| --- | --- |
| LiveOnly | `Records.verifyPayloads` and `Retention.planCommit` reject a stale match. The stale mutation uses it after invalidation. |
| ExactScope | `matchingPeerLocked`, `Records.Prepare` and `snapshotKey` exclude explicit observations and different content. The broad mutation admits them. |
| OneRow | `Retention.resolve` reuses an eligible live row. The miss mutation inserts another file. |
| Completes | The second commit eventually publishes under weak fairness. The echo probe reaches successful reuse. |

Run `go test -race -count=1 ./engine/internal/history -run 'TestImageFileFallbackAfterVerification|TestChangedPlainEchoFallsBack'`
and `go test -race -count=1 -artifacts -v ./engine -run '^TestClipboardEchoE2E$'`.
The [E1 case](../../e2e/CASES.md) checks paired Engines, a channel and synthetic
clipboard observations. It covers distinct receipts, deletion and the image group across three sources. It cannot establish physical Handoff timing. Run
`go test ./engine -run '^$' -bench '^BenchmarkHistoryImageFileRepeat$' -benchtime=5x -count=5`
to compare commit costs with an already imported PNG file.

## Image groups

F2 also covers three serialized publications in the same database. The first
two originals have matching dimensions and byte counts and come from local
and peer sources. The third models a local, peer or external arrival on
either side of the deadline. The store transaction makes membership and the
original durable together. `groupImage` enforces Window, Distinct and Metadata.
The mutations renew the first timestamp, admit a repeated source, ignore
different metadata or discard an original (Keep). Together and Done require
a qualifying third arrival to join and complete. The model abstracts away
exact reuse, eviction and SQL ranking. Run `go test ./internal/store -run TestImageGroup`
for persistence, expiry, paging, filtering and counts.

## Apple Handoff

F2 models one marked observation racing one paired receipt. Automatic sync
is enabled and the target is eligible. Capture samples prior receipts at
admission. Prune evicts the live receipt during staging. Intervene retires
it when a distinct stable generation was observed before capture, including
an ordinary local image without the Apple marker. The prune
and reuse mutations respectively lose a valid echo and suppress a fresh copy.
Dispatch abstracts the existing text match and the later staged
binary check in `handoffMatcher`. Exact denotes a current, unclaimed, trusted
match, including a recognized text projection. Bridge protects forwarding
against blanket blocking, size-only matches, late arrivals and manual
suppression. NoRepeat rejects sending a confirmed duplicate. Done assumes
fair scheduling and successful staging. The model excludes board writes,
failures, restarts and overlapping submissions. Replay the bridge case with
`go test -race ./engine -run '^TestClipboardEchoE2E$/apple-handoff-bridge' -count=1 -artifacts`.
