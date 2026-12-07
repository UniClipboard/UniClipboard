# Issue 2738 execution archive

- Archived: 2026-12-07.
- Scope: the `0053-*` implementation notes and machine receipts for original clipboard image preservation. The prefix is historical; the original-image decision is now numbered 0054 because `main` assigned 0053 to the Quick Panel decision.
- Current rules: [original-image contract](../../../contracts/original-image-contract.md) and [capture pipeline](../../../architecture/pipeline.md).

These records document completed checks and first failures. They do not mark every issue acceptance item as complete. The first iOS Keyboard lock-handoff failure remains unexplained. HEIF clipboard input through iOS Shortcuts remains unsupported. Other native routes and boundary cases still need acceptance.

Some historical notes reference local `/private/tmp/` screenshots, logs, and simulator state. Those local files were removed during workspace closure. The committed JSON receipts retain the recorded hashes and results. Reproduce a native run to obtain new visual evidence.
