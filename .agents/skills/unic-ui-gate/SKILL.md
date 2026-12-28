---
name: unic-ui-gate
description: Convert a Desktop UI visual or motion counterexample (screenshot, screen recording, or description) into a permanent pixel-level UI gate in app/desktop/designspec/ (laws.toml, scenes.toml, cues.toml, interactions.toml, Go pixel/geometry evaluators, anti-tamper bounds, and unit tests), verify the gate catches the counterexample first, fix the underlying UI defect, and prove parity across the full 2x/6-locale matrix. Use when the user shares a UI反例/screenshot/recording and asks to add it to the pixel-level UI gate or create a new visual standard.
---

# unic-ui-gate

Turn a concrete Desktop UI counterexample (screenshot, screen recording, or description) into a durable, anti-tamper **pixel-level UI gate** under `app/desktop/designspec/` and `app/desktop/internal/desktopui/designspec/`, then fix the counterexample and verify across the full matrix.

## Architecture Map

| File | Responsibility |
|---|---|
| `app/desktop/designspec/laws.toml` | Global `[matrix]`, `[full_matrix]`, `[geometry]`, and `[pixel]` laws (Single Source of Truth) |
| `app/desktop/designspec/scenes.toml` | Registered Desktop scenes, semantic anchors, and scene-level constraints |
| `app/desktop/designspec/cues.toml` | Bottom floating Cue capsule profile, scenes, dynamic transitions, and morph keyframes |
| `app/desktop/designspec/interactions.toml` | `<120ms` fast-window, slow-window, and resolved-frame pixel stability contracts |
| `app/desktop/internal/desktopui/designspec/spec.go` | TOML schema, compiler, and `SPEC_TAMPERED` anti-tamper meta-invariants |
| `app/desktop/internal/desktopui/designspec/roles.go` | Declarative role name <-> `mygo/ui.Role` mapping |
| `app/desktop/internal/desktopui/designspec/geometry.go` | Structural bounds, overlap, containment, hit-target, and control-height checks |
| `app/desktop/internal/desktopui/designspec/pixel.go` | Text bleed, vertical wrap/bleed, keycap/label fit, contrast, token color, fast-window pixel diff |
| `app/desktop/internal/desktopui/designspec/icon_size.go` | Icon-to-button fill ratio (`SPEC-PIX-ICON-FILL`) and sibling icon parity (`SPEC-PIX-ICON-PARITY`) |
| `app/desktop/internal/desktopui/designspec/cue.go` & `cue_dynamic.go` | Unified Cue capsule pixel-alignment, backdrop, shadow tail, and morph continuity checks |
| `app/desktop/internal/desktopui/designspec/compiler_test.go` | Anti-tamper fault-injection tests and synthetic pixel/geometry unit tests |
| `app/desktop/internal/desktopui/designspec_test.go` and `panel/designspec_test.go` | Each window owns its scenes and interaction fixtures. Both use the shared matrix in `designspec/matrix.go`. |

## Procedure

### 1. Inspect the Counterexample & Locate Root Cause

- **Screenshot**: Read the image directly with `read_file` to identify the exact visual defect (protruding/oversized icon, clipped text, low contrast, misaligned edges, wrong surface fill, badge collision, etc.).
- **Screen recording (MP4 / MOV / GIF / WebM)**: Extract keyframes around the defect into a temporary directory (e.g. `ffmpeg -i <video> -vf fps=10 /tmp/ui-gate-frames/frame_%03d.png`) and inspect the offending before/during/after frames with `read_file` to pinpoint whether the defect is a static frame error, a `<120ms` flash/flicker, a layout bounds shift, or an animation/morph discontinuity.
- Locate the exact rendering code in `app/desktop/internal/desktopkit/`, `app/desktop/internal/desktopui/`, or `app/desktop/internal/cue/`, and identify the concrete root cause (hardcoded pixel size, missing `SingleLine()`/`Shrink(0)`, hardcoded color instead of `boardui` token, layout jump on `busy`, etc.).

### 2. Choose the Gate Layer & Generalize the Law

Select the right layer instead of hardcoding a one-off check:

1. **Global Pixel Law** (`laws.toml` `[pixel]` + `designspec/<law>.go` or `pixel.go`): Universal visual invariants that apply across pages (e.g. `SPEC-PIX-ICON-FILL`, `SPEC-PIX-ICON-PARITY`, `SPEC-PIX-TEXT-BLEED`, `SPEC-PIX-VERTICAL-BLEED`, `SPEC-PIX-CONTRAST`).
2. **Global Geometry Law** (`laws.toml` `[geometry]` + `geometry.go`): Universal bounds, overlap, containment, spacing, or control-height invariants.
3. **Scene-Level Constraint** (`scenes.toml` `[[scenes.constraints]]`): Page- or control-specific anchors and relative/token rules (`align_center_y`, `horizontal_order`, `interior_color_matches_token`, `no_label_truncation`, or a new reusable constraint rule).
4. **Cue Gate** (`cues.toml` + `cue.go` / `cue_dynamic.go`): Bottom floating Cue pill geometry, contrast, corner alpha, or morph keyframes.
5. **Interaction Stability Contract** (`interactions.toml` + `designspec_test.go`): Multi-frame fast-window (`<120ms`), slow-window, or transition pixel-diff / bounds-stability defects captured from screen recordings.

When designing a pixel probe:
- Make it **theme-agnostic** (light & dark), **DPR-agnostic** (`1x` & `2x` HiDPI using `ctx.Scale`), and **locale-agnostic** (`zh-CN`, `en`, `ja`, `pt-BR`, `ru`, `de`).
- Handle real UI geometry cleanly: rounded/circular button borders (use inscribed/cardinal interior sampling), top-right notification badges/dots, later-overlay occlusion (`isOccludedByLaterOverlay`), and scroll-area clipping (`isPartiallyScrollClipped`).
- Add **anti-tamper meta-invariants** in `spec.go` (`SPEC_TAMPERED`) so future edits cannot loosen bounds or disable the check to silence failures.
- Keep functions modular so `golangci-lint --config .golangci-strict.yml` passes with `0 issues` (watch `gocognit <= 30`, `modernize`, `gocritic`).

### 3. Calibrate Against All Existing Scenes

Run the new gate against existing scenes before touching business UI:

```sh
TMPDIR=/private/tmp go test ./app/desktop/internal/desktopui ./app/desktop/internal/desktopui/panel -run TestDesignSpecLaws
```

- If an existing scene triggers a violation, inspect whether it is a **genuine latent UI bug** (fix it) or a **probe geometry edge case** (refine the measurement cleanly — never weaken legal meta-invariants).

### 4. Red Test First (Prove the Gate Catches the Counterexample)

1. If the counterexample state is not yet covered by `scenes.toml` (or `cues.toml` / `interactions.toml`), register a dedicated deterministic scene (e.g. `history:transfer-done`, `quick-panel:multi-satellite`) and wire its fixture in `app/desktop/internal/desktopui/designspec_test.go`.
2. Run the targeted scene **before fixing the UI**:
   ```sh
   TMPDIR=/private/tmp go test -v ./app/desktop/internal/desktopui ./app/desktop/internal/desktopui/panel -run "TestDesignSpecLaws/<scene-id>"
   ```
   Confirm the test **FAILS** with the exact new `SPEC-*` violation ID, accurate measured numbers, and `Highlight` bounds pointing to the offending control.
3. Add synthetic unit tests (passing case + counterexample failing case + edge cases) and `SPEC_TAMPERED` fault-injection cases in `app/desktop/internal/desktopui/designspec/compiler_test.go`.

### 5. Fix the Counterexample

- Fix the root cause in `app/desktop/internal/desktopkit/`, `desktopui/`, or `cue/` using semantic `boardui` tokens and shared layout constants.
- Re-run the targeted scene test and confirm it turns green.

### 6. Full Matrix, Lint & Visual Verification

Run all mandatory gates:

```sh
# 1. Designspec & desktopkit race tests
TMPDIR=/private/tmp go test -race ./app/desktop/internal/desktopui/designspec/... ./app/desktop/internal/desktopkit/...

# 2. Full CI matrix (light+dark, 1x+2x HiDPI, 6 locales, default+narrow)
TMPDIR=/private/tmp UNIC_DESIGNSPEC_FULL=1 go test ./app/desktop/internal/desktopui ./app/desktop/internal/desktopui/panel -run "TestDesignSpecLaws|TestDesignSpecInteractions"

# 3. Strict pre-commit lint on changed lines
golangci-lint run --config .golangci-strict.yml --new-from-rev=HEAD \
  ./app/desktop/internal/desktopui/designspec/... \
  ./app/desktop/internal/desktopkit/... \
  ./app/desktop/internal/desktopui/...

# 4. Documentation check
go run ./tools/docscheck
```

Capture a 2x screenshot of the fixed scene to visually confirm the fix and upload it inline with `lody_upload`:

```sh
TMPDIR=/private/tmp UNIC_DESIGNSPEC_FULL=1 \
  UNIC_DESIGNSPEC_SHOT_DIR=/tmp/ui-gate-verify \
  UNIC_DESIGNSPEC_SHOT_ALL=1 \
  go test ./app/desktop/internal/desktopui ./app/desktop/internal/desktopui/panel -run "TestDesignSpecLaws/<scene-id>/light/zh-CN/default/2x"
```

## Guardrails

- **Never relax** existing tolerances, remove locales/viewports/anchors, or skip `TestDesignSpec*` tests.
- **Never skip** the Red Test step: a gate that was never observed catching the original counterexample is not a verified gate.
- **Never use** `--no-verify`, `LEFTHOOK=0`, or unjustified `//nolint`.
- Keep all `designspec` fixtures deterministic (`ui.Preferences{ReduceMotion: true}` for static laws, mock `liveState` with no live network/daemon dependency).
