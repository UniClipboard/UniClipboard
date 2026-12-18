# E2E consolidation plan

Apply the [ten rules](../guidelines/e2e-development.md#before-editing-e2e-tests)
and [ownership boundaries](../architecture/e2e.md) throughout. Keep the existing
DevLoop plan and handoff. Record one row per claim.

## Sample acceptance gate

1. Replay each [sample](../../e2e/samples/README.md) from the candidate.
   Inspect the named endpoint, negative assertion, selected child, native
   artifacts and cleanup. Record the source, build and lab identity privately.
2. Exercise failure paths. Reject empty selection, skipped required children,
   stale evidence, cleanup failure and a nonzero child exit after partial success.
   Missing lab permission must stop before device interaction.
3. Require two independent fresh runs for changed multi-device workflows.
   Retain the first failure. Keep missing resources as NOT_RUN.
4. Present the matrix for review. Wait for sample acceptance and an explicit
   migration decision. Keep all existing paths until equivalent coverage is proven.

## Ordered implementation

Start with M0. The sample acceptance gate above controls entry to M1.
Use one reviewable PR per row by default. Split a row when its changes can
be verified and reverted independently. Keep each working path available
until its replacement passes the comparison below.

| Batch | Work and owner | Exit evidence |
|---|---|---|
| M0 · Baseline | Pin one candidate for all 20 automated samples. Inventory selectors and callers from the [suite catalog](../../e2e/CASES.md), Make, CI, benchmarks and replay instructions. | Present a same-revision matrix. Repeat multi-device samples twice with fresh state. Track the supervised physical replay separately. Missing hardware blocks retirement of the affected path. |
| M1 · Runner reliability | Check Make pipelines with a failing child before `tee`, CLI locks, directory selection, service shutdown and mobile teardown. | Demonstrate failure propagation for every failure path in the sample gate. Check resource release after success, failure and timeout. |
| M2 · Mobile Driver | Move shared Flow execution, version and device checks out of the cross-app controller first. Then share pairing and fingerprint verification. Switch Conflict, Transfer UX and cross-app callers. | Remove dynamic imports of the cross-app controller after replaying affected iOS and Android flows, TX01–TX09, Paint and Safari. Preserve explicit approval and native input. |
| M3 · Lab | Bind sender, receiver and consumer roles using existing lab configuration. Reuse source capture, profile setup and DERP fixtures where compatible. Keep resource allocation in DevLoop. | Swap an eligible device without changing assertions. Verify clipboard isolation, build and driver provenance, network controls and cleanup. |
| M4.1–2 · Paint | Establish one PNG scenario for single, batch and sample execution. Then apply it to JPEG, TIFF, GIF, HEIC, HEIF and WebP with the existing format-specific expectations. | Compare original export digest, actual Paint paste, saved dimensions and decoded pixels. Require one delivery and one history entry over the original observation window. |
| M4.3 · Cross-app delivery | Migrate iOS and Android text and image delivery to Windows, then Windows to iOS Safari. Share delivery checks where equivalent. | Preserve MIME, digest, duplicate and echo checks where applicable. Verify real Safari paste separately from baseline delivery. |
| M4.4 · Mobile scenarios | Migrate conflict, transfer UX, image intake, permissions, history, migration, partial repair and restart by group. Distinguish business cases from steps and fixtures. | Each independently selectable case owns one set of assertions. Retain setup dependencies and failure capture. |
| M5 · Multi-host Runner | Compare [Twohost](../../e2e/twohost/README.md) with [Real](../../e2e/real/README.md). Move callers only after matching the workload below. | Compare both directions, HTML representation order, restart, historical replay, timing boundaries, binary hashes and cleanup. Verify benchmark and CI callers. |
| M6 · Native suites | Align CLI and Desktop selection, lifecycle and reporting. Share repeated Desktop operations. Keep testscript, native windows, software views and platform-specific fixtures in their owners. | Replay affected selectors through local and CI paths. Preserve native input, process isolation and capture. Keep Engine, network, bindings, plugin, browser, trace, packaging and release checks in their existing frameworks. |
| M7 · Discovery | Expose list, plan, doctor and run through one entry backed by existing suite catalogs. Delegate execution to the owning runner. | An agent can find and replay a single case or batch. Planning and diagnostics perform no test actions. No mirrored registry or second scheduler is needed. |
| M8 · Retirement | Audit remaining callers and remove verified transition code. Point sample documentation at the formal selectors. | Retire sample-only execution once all samples replay through the shared entry. Preserve historical evidence. Report every unresolved comparison. |

### Comparison for each replacement

1. In the existing DevLoop handoff, record each original selector, caller,
   endpoint, owner and proposed replacement. Choose retain, extract, combine,
   replace or retire. Mark blocked comparisons explicitly. Count independent
   scenarios separately from files, steps and fixtures.
2. Capture the original run before editing. If the old command has drifted,
   use the last compatible revision and record the difference. An unavailable
   baseline blocks deletion.
3. Run the smallest complete replacement with equivalent inputs, platform,
   build, topology and timing bounds. Compare positive and forbidden outcomes,
   native artifacts, failure propagation and cleanup. Keep the first failure.
   Require two fresh runs for changed multi-device workflows.
4. Switch every caller and delete the superseded path in the same batch once
   parity is proven. Have the verifier replay from the candidate using only
   checked-in instructions. If parity fails, restore the working path and
   keep the batch open.
5. Update the owning catalog and report remaining blockers, controller count,
   duplicated operations, setup and execution time, intermittent failures and
   cleanup failures. Expand coverage only after the workflow is consolidated.

### Twohost comparison workload

Use the original macOS and Windows roles. In each direction send text at
1 B, 1 KiB, 64 KiB and 1 MiB, square PNGs at 16, 256 and 1024 pixels per
side, and files at 0 B, 1 KiB, 1 MiB, 16 MiB and 100 MiB. Three repetitions
per cell give 72 transfers. Require a fresh history item and matching export
digest for each transfer. Keep fixture upload and connection setup outside
the timed interval. Check the additional M5 behaviors separately.
