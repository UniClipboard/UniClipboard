# TLA+ verification for UniClipboard

Use this standard when event order, failure or restart can change a user-visible
outcome. Start from the [current contracts](../contracts/README.md) and the
[architecture](../architecture/README.md). Use the [project skill](../../.agents/skills/unic-formal/SKILL.md)
for the execution checklist. A model describes the design within stated bounds.
Each claim about Go behavior or a physical device needs its own evidence.

## Risk levels

Choose the highest applicable level for each affected guarantee. Record the
reason in the existing plan. Reassess when a failure reveals a wider boundary.
File location and diff size alone do not determine risk.

| Risk | Decision and example | Minimum verification |
|---|---|---|
| F0 | No change to state transitions or ordering, such as a translation or layout correction | Ordinary project checks. No TLA+ deliverable |
| F1 | One local state machine, such as cancelling a waiting send while its replacement arrives | Deterministic Go regression for competing orders. Prefer a small model for subtle races. If modeled, check safety and add progress or mutation cases where relevant |
| F2 | Multiple owners, paths or durable steps, such as P2P and Relay racing to commit one receipt | Model safety and progress, run TLC and targeted mutations, inject faults in Go, replay the integration path and verify device-dependent claims on the required endpoints |
| F3 | A mistake can authorize a device, restore revoked access or corrupt a critical durable decision, such as LAN approval after a crash | All F2 evidence plus explicit trust boundaries, lifecycle and crash cuts, independent protocol review and real-device acceptance for device claims |

F describes model obligations. [DevLoop L0–L4](devloop.md) controls ownership,
approval and delivery. [E2E levels](e2e-development.md) describe observations.
Keep all three classifications. A copy edit on an approval screen can be F0
and still require visual review. An F3 label grants no device access. If the
assigned mode cannot supply required review, report the gap to the coordinator.

## Workflow

Use the [existing four gates](devloop.md#ci-and-delivery-gates) and their
assigned roles. Keep short plans short. Follow any narrower scope requested
by the user, including model-only work.

1. **Gate 1 — Define the claim.** The read-only planner identifies the owner,
   current behavior, failure sequence, forbidden outcome and observable success.
   Search existing models, counterexamples and [E2E cases](../../e2e/CASES.md).
   Name the F level, properties, bounds, fault cuts and test owners. For public
   changes present reproduction evidence, affected clauses and the proposed
   behavior. Wait for the required approval before changing the contract or
   implementing it.
2. **Gate 2 — Check the design, then implement.** The implementer reuses or
   extends the model before changing protocol behavior. Follow the checks below.
   Resolve unexpected counterexamples first. Map the verified transitions to
   Go ownership, transactions, callback guards and cancellation. Exercise the
   same failures through Go tests with race detection and the owning E2E suite.
   For modeled F1, F2 and F3 changes run the [development command](../../formal/README.md#pr-ci)
   against the starting commit. Verify that the selected models cover each
   affected guarantee. Register missing inputs and rerun before handoff.
   Skip TLC for F0 and unmodeled F1.
   Update affected live docs and run the normal preflight.
3. **Gate 3 — Verify the candidate.** Follow the assigned verification mode.
   For independent review, challenge omitted interleavings, unrealizable atomic
   steps, fairness, unreachable success and weak test oracles. Replay selected
   cases when the evidence is missing or stale at the candidate revision.
   Inspect actual assertions and skips.
   Capture the F3 protocol review in the existing verification record.
4. **Gate 4 — Reconcile evidence.** Report each required layer as PASS, FAIL or
   NOT_RUN with revision, evidence and remaining limitations. Keep mandatory
   gaps open. Apply the existing human, visual and merge rules. Recheck affected
   claims when the candidate changes.

## Model and TLC checks

- Keep a domain model and replay instructions under `formal/<domain>/`.
  Reuse its runner. Record the tool version, configuration, command, constants,
  state constraints and explored bounds. Identify the model action corresponding
  to each real atomic step. Split a write and a network send when a crash can
  separate them. Mark what survives a restart.
- Define **safety** as forbidden states or transitions. Define **progress** as
  an eventual outcome with explicit premises. State which workers must run,
  which messages must eventually arrive and whether failures must stop.
  Permanent loss can preserve safety while preventing delivery. If a slice has
  no progress claim, explain why and check the enclosing protocol's progress.
- Model relevant duplication, reordering, loss, stale callbacks, concurrent
  paths, retries, expiry, revocation and restart. Bound queues, identifiers,
  epochs and attempts. Document excluded behavior. Show the interesting states
  are reachable, including success and the failure boundary under test.
- Run the correct model first. For exhaustive PASS require successful completion
  of the selected checks with no unexpected violations and an empty exploration
  queue. Record generated and distinct states and the deadlock policy. Explain
  valid terminal states. Simulation, a timeout or a truncated run cannot
  establish exhaustive coverage.
- Inject one design fault at a time in a model variant. Name the expected
  property and trace before running. Require that violation and the causal
  steps, including a loop or stuttering for progress failures. A syntax error,
  unrelated violation or surviving mutant fails this check. Keep the correct
  variant clean. Preserve the first failure and a minimal replay.

## Traceability

Declare each domain in the [registry](../../formal/registry.yaml). Use [the Go gate](../../formal/README.md#pr-ci) for selection, checks and replay. Model-only runs do not establish implementation or device claims.

For a domain with a verification matrix run [formalcheck matrix](../../formal/README.md#检查验证追踪矩阵)
before collecting evidence and again with the saved reports. Keep stable IDs in
the acceptance plan and link the [0078 machine-readable matrix](../../formal/lan-invite/matrix.yaml)
to the existing suites. Review unmatched mutations per claim. A stale report
cannot satisfy a gate. Preserve the first failed observation.

Use the [Go AST checks](../../formal/README.md#检查-go-实现与测试) to pin receiver
types, test entry points and direct calls. Keep the previous matrix report for
`--baseline` and review declaration changes by guarantee ID. Static call order
does not establish successful persistence or device behavior.

Reuse existing identifiers. For new guarantees use stable domain IDs such as
`LAN-INV-004` for safety or `LAN-LIVE-002` for progress. Never reassign a retired
ID. Keep the mapping in the existing verification matrix and reference it in
the [E2E handoff](e2e-development.md#handoff-template). One guarantee may need
several observations. Keep a single owner for each test.

| Claim | Model and fault | Go boundary and regression | E2E observation |
|---|---|---|---|
| [0078 T06](../exec/0078-lan-invite-review.md#第六阶段验收) — persist before publishing final | [Lifecycle](../../formal/lan-invite/lifecycle/Lifecycle.tla) `PublishAfterWrite`, mutant `publishFirst` | [reviewAutomatic](../../engine/internal/devices/invite.go) calls [SaveLANReview](../../internal/store/lan_invite.go) before final. Exercise `TestInviteWriteBoundary` and `TestLANReviewDurability` | `auto-recover` observes a seal and remote grant, then recovery. It cannot alone establish write order or a physical process crash |

For each row record the contract clause, model configuration, fault and expected
trace, Go symbol and selector, suite and replay command, roles, observation
deadline, forbidden effects and per-layer verdict. Use REUSE, EXTEND, NEW or
EXEMPT under the existing E2E rules. Bind evidence to the tested revision and
any working-tree changes. Keep sanitized logs under `.artifacts/<topic>/`.
Exclude addresses, tickets, tokens, credentials and clipboard contents.

### Replay the LAN example

From the repository root use the [formalcheck runner and pinned tools](../../formal/README.md)
and [lifecycle configurations](../../formal/lan-invite/lifecycle/README.md).
The last command needs a private LAN interface and a race-capable Go toolchain.

```sh
go run ./tools/formalcheck all lan-invite --group lifecycle --jar "$TLA2TOOLS_JAR"
go test -race -count=1 -run '^Test(InviteWriteBoundary|LANReviewDurability)$' ./engine/internal/devices ./internal/store
UNIC_LAN_E2E=1 go test -race -count=1 -v -run '^TestLANBilateralApprovalEndToEnd$/^auto-recover$' ./engine
```

Check that the intended subtest ran. The last command uses two Engines on
one host. Physical acceptance requires an authorized lab and the actual
requested devices. Record missing endpoints or permissions as NOT_RUN.

## Feedback from failures

Preserve the first trace and identify the earliest divergence. If an event
was absent, extend the model and reproduce the failure before revising the
design. If Go violates an existing property, keep the property and add a
deterministic failing regression. If a driver or fixture failed, repair that
layer and replay the original observation. Retain the failure and recovery
evidence together. Send newly discovered contract changes back for approval.
