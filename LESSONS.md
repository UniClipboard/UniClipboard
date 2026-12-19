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

### L-001: Validate Nix `vendorHash` against the fixed-output build after Go dependency changes
- **Rule**: Whenever modifying `go.mod` or `go.sum`, update `vendorHash` in both `nix/package.nix` and `nix/unic.nix` in the same commit and validate it against the Nix fixed-output build; do not derive it solely from locally fetched module ZIPs.
- **Why**: Dependency changes invalidate the vendored hash, and direct Git fetches can produce ZIP bytes that differ from the Go module proxy even when module checksums match.
- **Evidence**: `7ae3db242` (2026-12-07, `Review-Source: ci`) — Nix `vendorHash` was not updated after bumping `tailcat`; `a53075539` (2026-12-10, `Review-Source: ci`) — locally fetched module ZIPs produced a hash that differed from the Linux Nix fixed-output build.
- **Seen**: 2× (2026-12-07, 2026-12-10)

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

### L-005: Keep Desktop controls reachable in constrained viewports
- **Rule**: In the smallest supported Desktop viewport, keep primary controls above long dynamic forms and let variable-length labels shrink and ellipsize before fixed actions; verify reachability with verbose locales.
- **Why**: Long forms and non-shrinking labels can push required controls outside the visible viewport.
- **Evidence**: `8d37cd309` (2026-12-07, `Review-Source: ci`) — a collapsed new-instance toggle rendered below the 720px fold; `6320fb1ba` (2026-12-10, `Review-Source: ci`) — the Quick Panel paste target label pushed footer actions past the 380-DIP viewport.
- **Seen**: 2× (2026-12-07, 2026-12-10)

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

### L-009: Preserve per-OS default bindings when updating desktop shortcuts
- **Rule**: When changing a default shortcut in `internal/desktopkeys/keys.go` for one OS (such as Windows or Linux), explicitly preserve the other `GOOS` branches (`darwin`, `windows`, `linux`) and assert all three platforms in unit tests (`buildActionsForGOOS`) plus any affected shortcut assertions.
- **Why**: Updating a shared default variable and deleting a platform override silently breaks other operating systems' established shortcuts.
- **Evidence**: `9c23c196f` (2026-12-08, `Review-Source: human`) — `244f1e704` dropped `toggleStack = "super+ctrl+c"` for `darwin` when changing the non-macOS default to `ctrl+alt+c`; `3070a5290` (2026-12-08, `Review-Source: ci`) — device Escape test still pressed `Cmd+3` after the device shortcut moved to `Cmd+2`
- **Seen**: 1× (2026-12-08)

### L-010: Apply the active `desktopkit.Kit` in UI text measurement helpers for cross-OS DesignSpec parity
- **Rule**: Any Desktop UI layout helper in a live context must use the active configured `desktopkit.Kit` (reserving `desktopkit.Kit{}` for isolated DesignSpec/test helpers) so Linux CI measures with the bundled boardui font rather than host fallback fonts while preserving the active theme, and must budget multi-row fallbacks for verbose locales such as German.
- **Why**: Measuring text without the active UI kit falls back to DejaVu Sans on Linux, causing text-width drift, 2-row button overflow, and contrast failures only visible in Linux CI.
- **Evidence**: `bdc9520bb` (2026-12-08, `Review-Source: ci`) — Linux CI DesignSpec failed because `measureSingleLineTextWidth` omitted `desktopkit.Kit{}`, German secondary buttons overflowed 2 rows, and dark-mode Japanese separator chips dropped to 2.92:1 contrast
- **Seen**: 1× (2026-12-08)

### L-011: Read dedicated Stable feeds and preserve upstream fields in package-manager generators
- **Rule**: Package-manager livechecks and manifest generators (Homebrew Cask, Scoop) must read the product's dedicated Stable feed instead of paginated shared GitHub release lists, and must preserve existing upstream manifest fields such as CLI `bin` shims and indentation.
- **Why**: Shared GitHub release pagination can push the current Desktop Stable build off the livecheck page, and regenerating manifests without upstream shims or formatting breaks CLI installs and triggers manual review churn.
- **Evidence**: `448f04d16` (2026-12-08, `Review-Source: human`) — Homebrew livecheck switched from shared GitHub release pagination to the Stable feed; `b8cd4cdb9` (2026-12-08, `Review-Source: human`) — Scoop renderer omitted CLI `bin` shims and 4-space JSON indentation
- **Seen**: 1× (2026-12-08)

### L-012: Re-validate upstream PR templates immediately before submission after approval waits
- **Rule**: In release workflows with a manual approval pause, re-run upstream PR body/template validation right before submission rather than relying solely on the pre-approval preflight check.
- **Why**: Upstream repositories such as `homebrew-cask` can change their PR template while a workflow waits for human approval, causing automated PR closure on submit.
- **Evidence**: `812210f6b` (2026-12-08, `Review-Source: human`) — added post-approval Homebrew Cask template recheck; `3bdb13a16` (2026-12-08, `Review-Source: ci`) — omitted upstream template items caused Homebrew `check-prs` to close the release PR
- **Seen**: 1× (2026-12-08)

### L-013: Cover every affected supported page in Desktop UI previews
- **Rule**: For a Desktop change affecting multiple supported pages, include each affected page in the automated UI preview plan within the configured scenario limit; collect all matching fallback pages instead of stopping after the first match.
- **Why**: A fixed two-scenario cap and first-match fallback can leave changed pages without recorded visual evidence, even when the planner identifies them.
- **Evidence**: `5fe2ccb8d` (2026-12-08, PR #2824) — raised the default preview limit from two to six and changed fallback planning to collect every matching affected page after the multi-page demo refactor exposed missing recordings
- **Seen**: 1× (2026-12-08)

### L-014: Validate nested mobile module dependencies after shared Go imports change
- **Rule**: Before adding a dependency to a shared Go package imported by the nested mobile module, check that `bindings/go.mod` and `bindings/go.sum` resolve it and run the affected nested-module check; keep Desktop-only format dispatch and codec imports in Desktop code.
- **Why**: Shared imports can introduce missing dependencies or checksums in the nested module and block its builds or tests.
- **Evidence**: `ade05bbd02` (2026-12-09, `Review-Source: ci`) — moving HEIC and animated WebP codecs into `internal/imagepreview` broke the nested mobile module until Desktop format dispatch was moved back to `desktopui`; `5776da78c` (2026-12-17, `Review-Source: ci`) — the new LAN multiplexer lacked `bindings` module dependencies and transitive checksums, blocking Engine test setup.
- **Seen**: 2× (2026-12-09, 2026-12-17)

### L-015: Provision file receive destinations in isolated E2E fixtures
- **Rule**: In isolated file-receive E2E fixtures, create an existing receive directory outside the application profile and configure it explicitly for each receiving process.
- **Why**: Isolated user homes and Linux runners may have no system Downloads directory, so file receipt waits can time out.
- **Evidence**: `f11427820` (2026-12-09, `Review-Source: ci`) — production daemon fixtures relied on a missing Downloads directory until each daemon received an explicit inbox; `eeb040b59` (2026-12-18) — the browser transfer fixture needed an initialized private inbox before checking the received file.
- **Seen**: 2× (2026-12-09, 2026-12-18)

### L-018: Stop fixture daemons even when process observation fails
- **Rule**: In E2E fixture cleanup, identify the active daemon generation, request its shutdown even if exit observation cannot be installed, and verify process exit before deleting its profile.
- **Why**: A shutdown acknowledgment does not mean a detached daemon has released its log files; skipping shutdown after an observer error can leave the process running.
- **Evidence**: `8b387534f` (2026-12-10) — lightweight Desktop cleanup removed the private profile before the detached daemon exited; `a42803900` (2026-12-10, `Review-Source: verifier`) — observer setup failure skipped the best-effort stop request.
- **Seen**: 1× (2026-12-10)

### L-020: Clear blocking UI overlays before E2E clicks
- **Rule**: Before an E2E click, dismiss or wait out any toast or overlay covering the target in the tested viewport and locale.
- **Why**: A visible target can still be unreachable when a prior operation's overlay intercepts its click.
- **Evidence**: `12ed8de8a` (2026-12-10, `Review-Source: ci`) — a prior CLI toast covered the copy button in the narrow English settings fixture; `20953a183` (2026-12-11) — the Desktop CLI fallback acceptance dismissed the removal toast before clicking Copy.
- **Seen**: 2× (2026-12-10, 2026-12-11)

### L-022: Refresh peer state before asserting disconnection in E2E fixtures
- **Rule**: After stopping a fixture daemon, refresh the surviving peer's connection state before asserting that the stopped peer is offline.
- **Why**: The stopped network stack can exit without delivering a TCP close, leaving a cached connected session until the next probe.
- **Evidence**: `42475b345` (2026-12-11, `Review-Source: ci`) — reconnect acceptance polled cached connectivity after peer shutdown until it used the existing device refresh.
- **Seen**: 1× (2026-12-11)

### L-023: Wake retained Desktop views when asynchronous work becomes ready
- **Rule**: When a retained Desktop view schedules a deadline or releases a bounded worker slot, schedule a view wake at that transition so pending work can run without another user action.
- **Why**: Recording a deadline or pending query does not trigger rendering; the view can remain stale until a later recovery poll.
- **Evidence**: `addeb6c89` (2026-12-12, `Review-Source: ci`) — notification permission refresh had a deadline but no wake; `98a49d4da` (2026-12-12, `Review-Source: ci`) — a canceled Quick Panel search left its replacement pending until the worker released its slot and woke the view.
- **Seen**: 1× (2026-12-12)

### L-024: Include the active language in retained Desktop view keys
- **Rule**: When a retained Desktop view renders translated labels or options, include the resolved language in its view key so language changes rebuild those controls while unrelated refreshes keep them mounted.
- **Why**: A key that tracks only control values can preserve stale translations after configuration changes the interface language.
- **Evidence**: `0813a7c2c` (2026-12-12, `Review-Source: ci`) — the main window appearance key ignored the resolved language; `2d7ef22bd` (2026-12-12, PR #3154 CodeRabbit review) — the Quick Panel position view key still omits the current language.
- **Seen**: 1× (2026-12-12)

### L-025: Classify every changed CI input from complete PR and merge-preview paths
- **Rule**: Register each extracted workflow helper as an input to every consuming job. When classifying PR changes, compare the original PR paths with the merge preview, include both sides of renames, and run all affected checks if the path sets are missing or divergent.
- **Why**: An unregistered helper or an incomplete path set can skip checks that need to exercise a changed CI input.
- **Evidence**: `1824548a8` (2026-12-12, PR #3149 CodeRabbit review) — `tools/ci/install-cjk-fonts.sh` was extracted for three CI jobs but remained outside the classifier's global input and DesignSpec selection paths; `352e4b4c1` (2026-12-16, `Review-Source: verifier`) — counting renamed paths could hide a shared package input missing from the merge preview, so package acceptance could skip affected platforms.
- **Seen**: 2× (2026-12-12, 2026-12-16)

### L-027: Ground generated release notes in the selected product's changes
- **Rule**: Before writing generated release notes, classify the comparison for the selected product and reject feature claims or PR citations that cannot be traced to its source commits.
- **Why**: A shared comparison can include changes for other products, and generated text can attribute those changes to the wrong release.
- **Evidence**: `37a950361` (2026-12-13, `Review-Source: verifier`) — an iOS maintenance artifact claimed features from other products; `d463f905c` (2026-12-13) — a Desktop Alpha note cited a PR unrelated to the feature commit; `a5ed80bc6` (2026-12-15) — the iOS build 248 changelog still contained an unsupported feature template and placeholder commit IDs until the release PR replaced them with source commits.
- **Seen**: 2× (2026-12-13, 2026-12-15)

### L-028: Scope readiness deduplication to the view lifecycle
- **Rule**: When a benchmark or UI probe suppresses repeated readiness events, include the view identity in its deduplication key so a newly opened view can report the same selected item.
- **Why**: A process-wide item key can suppress the first readiness event of a new view and make warm lifecycle acceptance time out.
- **Evidence**: `f05247c4b` (2026-12-14, `Review-Source: ci`) — a warm Quick Panel reopen selected the same image, but the benchmark probe suppressed its new readiness event.
- **Seen**: 1× (2026-12-14)

### L-029: Recheck CI job inventory at merge recording
- **Rule**: Before recording a merged PR as integrated, read its current required and optional jobs again; require an explicit policy and reason for each newly skipped optional job, and reject failed, cancelled, or missing required jobs.
- **Why**: Closing an issue can add skipped optional jobs after approval, so an earlier CI snapshot cannot describe the merge-time job set.
- **Evidence**: `0c53f1dc3` (2026-12-15, `Review-Source: ci`) — DevLoop rejected the merged PR because three optional jobs appeared as skipped after approval and had no closure policy.
- **Seen**: 1× (2026-12-15)

### L-030: Keep pressed Desktop controls mounted during content refreshes
- **Rule**: When a Desktop control receives pointer input, keep its element identity stable across metadata refreshes and update its content in place until the pointer sequence completes.
- **Why**: Replacing a pressed element can discard the pending release event and lose a click or double-click.
- **Evidence**: `7fbafbbb8` (2026-12-18, `Review-Source: verifier`) — a Quick Panel result was replaced after metadata changed while pressed, so the second release never reached the button.
- **Seen**: 1× (2026-12-18)
