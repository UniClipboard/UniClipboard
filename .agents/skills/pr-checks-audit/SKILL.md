---
name: pr-checks-audit
description: Audit recent merged UniClipboard PR checks against actual diffs for CI cost, latency, failure and coverage opportunities. Use for recurring reviews and evidence-backed triage, not for repairing a single live PR.
---

Run from the UniClipboard repository root with authenticated gh. Use a fresh output directory for each concurrent audit.

1. Set `audit=.agents/skills/pr-checks-audit/scripts/audit.py`. Run `python3 "$audit" collect`. Read `.build/pr-audit/batch.json` and [the shared review instructions](review.md). This selects the latest ten main merges by merge time. Do not use `--pending` for manual scans.
2. Act as the reviewer. Read `tools/ci/pr_changes.py`, `.github/workflows/pr-checks.yml` and relevant called workflows. Compare every diff with its final-head attempts. For ambiguous or truncated evidence, inspect the full PR diff, first failed step and available artifacts with gh. Never execute PR code. Check open issues and pending fixes before proposing work. Keep raw logs, identifiers from user data and patch contents out of public reports.
3. Write the specified JSON to `.build/pr-audit/review.json`. Run `python3 "$audit" preview` and check `.build/pr-audit/draft.json`. The existing agent supplies the LLM analysis. The scheduled workflow uses `review` with the repository Responses configuration instead.
4. With issue creation authorized, run `python3 "$audit" publish` once for confirmed findings. It uses the DevLoop offline preview and submits a triage-only issue with `ci:pr-checks`, `status:triage` and the issue type. No dispatch. Do not overlap a publishing workflow. After an uncertain write, confirm the batch marker in all open and closed reports before retrying. Never advance the automation checkpoint manually.
5. Report the reviewed PRs, measured bottlenecks, missing evidence and issue URL or clean result. Manual review never consumes an automated batch. Do not claim that a proposed change has achieved a projected saving.
