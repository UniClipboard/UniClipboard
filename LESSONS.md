# Active Lessons (Short-Term Memory)

This file is **Layer 1** of `unic`'s three-layer self-evolving knowledge loop:

1. **Layer 1 — `LESSONS.md` (Short-Term Memory)**: Actionable rules distilled from recurring agent mistakes (nightly review of commits, PR fixes, and verifier bounce-backs). Capped at **25 active entries**.
2. **Layer 2 — Permanent Standards** ([docs/guidelines/go-development.md](docs/guidelines/go-development.md), [docs/guidelines/expo-development.md](docs/guidelines/expo-development.md), [.agents/rules/](.agents/rules/), `app/<platform>/AGENTS.md`, [AGENTS.md](AGENTS.md)): When a lesson reaches **`Seen: 3×`** across **3 distinct dates**, promote it to Layer 2 and remove it from this file.
3. **Layer 3 — Automated Guardrails** (`go test` guard tests such as [engine/boundary_test.go](engine/boundary_test.go), [tools/docscheck/](tools/docscheck/main.go), [.golangci-strict.yml](.golangci-strict.yml)): When a Layer 2 rule is still repeatedly missed, harden it into an automated test or lint rule.

## Entry Format (Enforced by `go run ./tools/docscheck`)

```markdown
### L-001: Short imperative title
- **Rule**: One concrete, verifiable rule to follow.
- **Why**: One sentence on the failure mode or root cause.
- **Evidence**: `<short-sha>` (YYYY-MM-DD) — concrete defect or rework summary
- **Seen**: 1× (YYYY-MM-DD)
```

Rules:
- Same-day repeats do **not** increment `Seen`; only distinct `YYYY-MM-DD` dates count.
- Entries at `Seen >= 3×` fail `docscheck` until promoted to Layer 2 and removed here.
- Never write secrets, clipboard content, device addresses, pairing tickets, or credentials here.
- Prune `1×` entries inactive for 60+ days to keep context lean.

## Active Lessons

<!-- No active lessons yet. Nightly review (.agents/skills/knowledge-loop/SKILL.md) appends entries here. -->
