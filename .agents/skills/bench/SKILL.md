---
name: bench
description: Use the repository benchmark CLI to plan measurements, compare revisions and cite reproducible evidence.
---

Run from the repository root. Keep the working tree unchanged.

1. Run `./bench list --json` and `./bench affected --base origin/main --json`. Review each reason and unmatched path. Use `--add ID` for extra coverage.
2. Run `./bench plan ID --json` and `./bench doctor ID --json`. Check windows, build modes, missing tools and side effects. Use a comma-separated selection for multiple workloads. Require explicit authorization for desktop interaction and device access. Keep inventory files private.
3. Use `./bench run ID --quick --json` for exploration. Use `./bench compare ID --base REV --json` for a measured comparison against the working tree. Add `--candidate REV` for a pinned pair. Use `--soak` for prolonged observation.
4. Capture the exit code and stdout separately from stderr. Preserve the first failure directory. Check `complete`, `skipped`, `verdict`, `findings` and `unassessed`. A successful run alone establishes no performance claim.
5. Verify `shasum -a 256 -c SHA256SUMS` in the returned directory. Cite both source hashes, workload settings, counts, spread, units and applicable rules. Link the manifest, JSON and HTML. State which platforms and devices were not run. Keep raw profiles and local diagnostics private.

For existing artifacts, use `./bench compare BASE.json CANDIDATE.json --json`. Never replace missing device evidence with a shared-host run.
