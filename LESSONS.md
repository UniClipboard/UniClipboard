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

### L-001: Update Nix `vendorHash` whenever Go dependencies change
- **Rule**: Whenever modifying `go.mod` or `go.sum`, update `vendorHash` in both `nix/package.nix` and `nix/unic.nix` in the same commit.
- **Why**: Bumping or adding Go modules invalidates the vendored dependency hash and breaks the Nix CI check after push.
- **Evidence**: `7ae3db242` (2026-12-07, `Review-Source: ci`) — Nix `vendorHash` in `nix/package.nix` and `nix/unic.nix` was not updated after bumping `tailcat` to `v0.7.0-unic.2`
- **Seen**: 1× (2026-12-07)

### L-002: Persist a removal tombstone atomically when auto-registering defaults
- **Rule**: When startup or live plugin activation auto-registers default resources (such as default channels), persist an explicit removal decision atomically in the same transaction as user deletion so reconciliation never recreates a user-removed item.
- **Why**: Treating an absent row as never registered causes startup or live activation to silently undo explicit user deletions.
- **Evidence**: `55d4ad4e7` (2026-12-07, `Review-Source: coderabbit`) — default channel auto-registration recreated explicitly removed channels until removal was persisted atomically with deletion
- **Seen**: 1× (2026-12-07)

### L-003: Preserve `nil` vs empty slice `[]` in JSON APIs with distinct semantics
- **Rule**: When a JSON slice field distinguishes omitted/`nil` (e.g., default/broadcast) from an explicit empty slice `[]` (e.g., no targets / local-only), do not use a plain `[]T` with `json:"...,omitempty"`; use `*[]T` or custom `MarshalJSON`.
- **Why**: Go's `encoding/json` omits both `nil` and non-nil empty slices under `omitempty`, silently converting an explicit empty list into the default broadcast path.
- **Evidence**: `7535fff53` (2026-12-07, PR #2745 review) — `localapi.SubmitInput.DeviceIDs` with `omitempty` dropped explicit empty `[]`, bypassing local-only validation
- **Seen**: 1× (2026-12-07)

### L-004: Guard async Desktop UI callbacks against stage or session transitions
- **Rule**: Before mutating Desktop UI state or applying clipboard actions from an asynchronous callback, verify that the screen stage or panel session token is still current and discard stale completions.
- **Why**: Late async completions arriving after the user advances a setup stage or closes a Quick Panel session overwrite active state or apply unintended actions.
- **Evidence**: `a8c743886` (2026-12-07) — late async v1 detection result overwrote setup `Stage` after entering the accessibility step; `bbb283d8a` (2026-12-07, PR #2745 review) — async merged text could apply after the Quick Panel session ended
- **Seen**: 1× (2026-12-07)

### L-005: Keep primary collapsible toggles reachable above the 720px fold in Desktop UI
- **Rule**: Place primary interactive toggles and entry controls above long dynamic schema forms (within the default 720px Desktop E2E viewport) so users and `ui-click` E2E steps can reach them without offscreen misses.
- **Why**: Rendering a collapsed toggle below an expanded settings form pushes it past Y=720 in the default test window, breaking E2E click reachability and discoverability.
- **Evidence**: `8d37cd309` (2026-12-07, `Review-Source: ci`) — collapsed new-instance toggle rendered offscreen at Y=832 in a 720px window, causing `external-sync-workflow` `ui-click` failure
- **Seen**: 1× (2026-12-07)

### L-006: Retry `WinError 32` on Windows temp-dir cleanup after binary execution
- **Rule**: In Windows smoke or release scripts that execute a freshly unpacked `.exe` inside a temporary directory, wrap cleanup in a bounded retry loop for `WinError 32` (sharing violation) instead of relying on immediate `TemporaryDirectory` teardown.
- **Why**: Windows OS handle release or AV scanning briefly locks a recently exited executable, causing deterministic cleanup failures right after a passing smoke check.
- **Evidence**: `06006daed` (2026-12-07, `Review-Source: ci`) — Windows ARM64 CLI smoke cleanup hit `WinError 32` while deleting the just-exited `unic.exe`
- **Seen**: 1× (2026-12-07)

### L-007: Gate repeated Desktop section edges and surface contrast with rendered pixels
- **Rule**: For a Desktop page with repeated sections, assert their shared rendered edges within one physical pixel and sample card fill and border against the workspace in both themes and display scales.
- **Why**: Independent padding values and identical table/workspace fills let a page pass functional checks while its sections drift and its table disappears into the canvas.
- **Evidence**: `1cc3a2b9b` (2026-12-08) — Performance trends used a 12-unit gutter while adjacent sections used 18 units, and the ranking table shared the scroll canvas fill.
- **Seen**: 1× (2026-12-08)

### L-008: Keep Wayland flyout geometry stable and cache `MeasureText` sizes across callbacks
- **Rule**: Keep Wayland flyout anchor, placement, and size constant during in-mode interactions (preview browsing, action-menu navigation, multi-select edits); cache `c.MeasureText`-computed dimensions so out-of-render event callbacks never fall back to rough text estimates, and guard `SetAnchor`/`SetSize`/`ShowInactive` against no-op calls.
- **Why**: On Linux Wayland, `mygo`'s GTK3 `xdg_popup` cannot reposition or resize in place — every `SetAnchor` or `SetSize` unmaps and remaps the popup, causing visible flicker or vanishing frames on every move or click.
- **Evidence**: `fix/niri-quick-panel-flicker` (2026-12-08) — Quick Panel satellite vanished on every action-menu keypress (`p.measureText == nil` oscillated height between estimate and measured) and on every Wayland row or multi-select change (`SetAnchor`/`SetSize` remapped `xdg_popup`).
- **Seen**: 1× (2026-12-08)
