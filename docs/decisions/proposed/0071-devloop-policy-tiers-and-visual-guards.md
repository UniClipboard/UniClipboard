# 0071 · Policy-driven DevLoop risk tiers (L0–L4) and orthogonal UI visual PR guards

- Status — Accepted, pending upstream `UniClipboard/devloop` cutover.
- Scope — DevLoop repository policy schema (`version: 2`), UniClipboard risk tiering (`L0`–`L4`), and mandatory PR-body media evidence for UI changes.
- Landing pages — [Repository overview](../../architecture/overview.md) and [DevLoop operations](../../guidelines/devloop.md).

## Context and choice

The initial DevLoop policy model ([0070](0070-github-dev-loop.md)) hardcoded four levels (`L0`–`L3`) in `UniClipboard/devloop` and grouped two distinct risk classes into `L3`:

1. **Bounded high-sensitivity changes** — dependency updates, non-release CI/tooling, `AGENTS.md`, large refactors (`>= 25` files), and internal fixes in sensitive networking/observability paths (`relay`, `tailcat`, `metrics`, `otlp`). These need stronger models, independent Gate 3 verification, and explicit human Gate 4 approval, but do not require blocking on human Gate 1 planning or coordinator-only intake.
2. **Irreversible / architectural boundaries** — public SDK (`engine/**`), contracts and decisions (`docs/{contracts,decisions}/**`), security/crypto/pairing/billing/release boundaries, and DevLoop policy self-modification. These genuinely require human Gate 1 plan approval, independent verification, and manual integration.

Additionally, UI changes across Desktop and Mobile require human visual review based on screenshots or videos attached directly in the PR description, without forcing non-UI high-risk changes to attach media or causing combinatorial level explosion (e.g., `L2+UI` vs `L4+UI`).

### Decisions

1. **Keep the lifecycle state machine fixed in `UniClipboard/devloop`; make tier count and edge guards fully policy-driven.**
   - `UniClipboard/devloop` keeps one auditable lifecycle skeleton (`triage -> planning -> ready -> in-progress -> verifying -> in-review -> verified -> merged -> released`) so fail-closed evidence invalidation, lease ownership, daemon dispatch, and Web UI semantics remain deterministic.
   - Policy `version: 2` replaces fixed `L0..L3` keys with an ordered `levels.tiers` list (`kind: allowlist | escalate`, arbitrary count and names). All rank comparisons use tier index order. The highest declared tier automatically owns safety ceilings (`policy_self_modification`, `on_violation: block`, `batch: false`, `gate4.merge: manual`).
   - `UniClipboard/devloop` continues to decode `version: 1` policies into the same internal `[]TierSpec` representation during cutover so live `main` workflows stay operational until repositories adopt `version: 2`.
2. **Split UniClipboard's policy into five tiers (`L0`–`L4`).**
   - `L0`–`L2` retain autonomous delivery (`auto` Gate 4 approval + `auto_squash`, with independent Gate 3 at `L2`).
   - **New `L3`**: `intake: daemon`, `agent_tier: reasoning`, `gate1: on_plan`, `gate3: independent`, `gate4: { approve: human, merge: auto_squash }`. The daemon advances work through implementation and independent verification to a ready PR; once a maintainer submits Gate 4 approval bound to the exact candidate head, DevLoop executes the squash merge.
   - **New `L4`**: `intake: coordinator`, `agent_tier: reasoning`, `gate1: required_human`, `gate3: independent`, `gate4: { approve: human, merge: manual }`. Covers public contracts/decisions, `engine/**` public SDK, security/crypto/pairing/billing/release boundaries, `release/*`, and DevLoop policy/workflows.
3. **Add orthogonal `pr_guards` for mandatory PR-body UI visual evidence.**
   - `pr_guards` match changed files independently of `levels.tiers` and compose monotonically onto the effective policy (never downgrading `gate1`, `gate3`, or `gate4.merge`).
   - UniClipboard's `ui-visual-review` guard matches Desktop and Mobile UI paths (excluding test-only files, `app/expo/src/engine/**`, and `app/expo/src/i18n/locales/**`) and enforces both:
     - `require_pr_media: true`: the PR description (`body`) must contain at least one uploaded image or video attachment (e.g., via `gh pr create --attach` or `gh pr edit --attach`).
     - `require_human_gate4: true`: effective `gate4.approve` is upgraded to `human` so a maintainer performs visual verification before integration.

## Cutover constraints

- Merge and deploy the `UniClipboard/devloop` `version: 2` policy and `pr_guards` support to `UniClipboard/devloop@main` (and rebuild local `devloop`/`devloopd` binaries together) before merging the `.github/devloop.yml` `version: 2` update to `UniClipboard/UniClipboard@main`.
- After cutover and live verification on a real UI PR and an L3/L4 PR, archive this decision into [Repository overview](../../architecture/overview.md) and [DevLoop operations](../../guidelines/devloop.md).
