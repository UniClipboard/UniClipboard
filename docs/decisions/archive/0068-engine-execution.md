# 0068 · Engine submission, delivery and publication

- 状态：已归档（2026-12-15）
- 落地：[Pipeline](../../architecture/pipeline.md), [Engine contract](../../contracts/engine-contract.md)
- CLI acceptance remains open. See the execution record for failures and skipped cases.
- Review baseline — `e637df662bf228b2e091495181b2fbbcd1ee0cf2`, 2026-12-15.
- [Execution plan](../../exec/archive/0068/0068-engine-execution.md)

## Decision

Use `CommitContent` as the only Go SDK entry for explicit submission of leased content. Remove `Engine.SubmitContent` and `api.SubmitRequest` together with their Go callers. A submission may save history without creating a transfer. Returning an operation ID alone hides that distinction. A second path also gives the same request two target normalization rules.

Keep the existing local adapter command and its lease checks at the service boundary. Keep clipboard observation, automatic text capture, actions, restore and history resend distinct. Each has a different source, authority or persistence rule. The [pipeline contract](../../contracts/pipeline-contract.md) and [Engine contract](../../contracts/engine-contract.md) describe the resulting SDK.

Submission owns request identity. Policy owns selection rules. Delivery prepares target-specific work and executes it after publication. History owns retention and database changes. Content owns live holds. Receive decides when an installation qualifies for confirmation. Runtime orders lifecycle transitions and coordinates publication. Preserve the [state ownership invariants](../../architecture/overview.md#engine-state-ownership).

## Trade-offs

Callers must rebuild and handle the full submission result. Keeping both Go entry points would retain a second error model and duplicate validation. The local protocol still needs its own result projection. Keep that projection outside Engine. No change to stored data, peer protocols, plugin privileges or mobile JSON is proposed.

Moving work outside a lock can expose stale authorization or capacity. Require evidence from contested publication, cancellation and snapshot recovery before shortening a critical section. Keep the existing barrier wherever a narrower scope cannot preserve those guarantees.
