package designspec

import (
	"image"
	"image/color"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func validBaseCues() CuesFile {
	return CuesFile{
		Version: 1,
		CapsuleProfile: CueCapsuleProfile{
			PillHeightDIP:           44,
			PillHeightToleranceDIP:  0.5,
			PillMinWidthDIP:         180,
			PillMaxWidthDIP:         640,
			PrimaryButtonHeightDIP:  32,
			CircularButtonSizeDIP:   30,
			ControlSizeToleranceDIP: 0.5,
			DividerWidthDIP:         1,
			DividerHeightDIP:        16,
			AlignCenterYTolerance:   0.5,
			MinControlGapDIP:        4,
			InteriorColorTolRGB:     2,
			LightBackdropHex:        "#e3e8f2",
			DarkBackdropHex:         "#161922",
			CornerMaxOpaqueAlpha:    179,
			BottomShadowTailMaxA:    2,
			TextContrastMin:         4.5,
			IconContrastMin:         3.0,
		},
		Cues: []CueSceneSpec{{
			ID:                     "action-cue:single",
			Family:                 "action",
			ToolbarNameKey:         "快捷操作",
			PillColorToken:         "cue.bg",
			MinInteractiveControls: 2,
			Controls: []CueControlSpec{
				{ID: "primary", Role: "button", Kind: "primary_pill", NameKey: "打开链接", ColorToken: "cue.accent_500"},
				{ID: "dismiss", Role: "button", Kind: "circular_30", NameKey: "关闭"},
			},
		}},
		Transitions: []CueTransitionSpec{{
			ID:                   "SPEC-CUE-DYN-DEMO",
			Scene:                "action-cue:single",
			Action:               "action_countdown_tick",
			AllowRegions:         []string{"dismiss"},
			ZeroBoundsShift:      true,
			ZeroPixelDiffOutside: true,
		}},
		Morphs: []CueMorphSpec{{
			ID:                     "SPEC-CUE-MORPH-DEMO",
			Scene:                  "action-cue:morph",
			ToolbarNameKey:         "快捷操作",
			DismissNameKey:         "关闭",
			Keyframes:              []float32{0.0, 0.5, 1.0},
			DismissRightInsetDIP:   6,
			DismissRightInsetTolDP: 1.5,
		}},
	}
}

func TestCueAntiTamperRejectsLoosenedBounds(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*CuesFile)
	}{
		{
			name:   "pill_height_changed",
			mutate: func(c *CuesFile) { c.CapsuleProfile.PillHeightDIP = 40 },
		},
		{
			name:   "align_tolerance_too_high",
			mutate: func(c *CuesFile) { c.CapsuleProfile.AlignCenterYTolerance = 2.0 },
		},
		{
			name:   "color_tolerance_too_high",
			mutate: func(c *CuesFile) { c.CapsuleProfile.InteriorColorTolRGB = 5 },
		},
		{
			name:   "corner_opaque_alpha_too_high",
			mutate: func(c *CuesFile) { c.CapsuleProfile.CornerMaxOpaqueAlpha = 250 },
		},
		{
			name:   "text_contrast_too_low",
			mutate: func(c *CuesFile) { c.CapsuleProfile.TextContrastMin = 3.0 },
		},
		{
			name:   "transition_disable_zero_diff",
			mutate: func(c *CuesFile) { c.Transitions[0].ZeroPixelDiffOutside = false },
		},
		{
			name:   "unknown_cue_token",
			mutate: func(c *CuesFile) { c.Cues[0].PillColorToken = "cue.nonexistent" },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			laws, interactions, scenes := validBaseSpec()
			cues := validBaseCues()
			tc.mutate(&cues)
			if _, err := CompileWithCues(laws, interactions, scenes, &cues); err == nil {
				t.Fatalf("expected CompileWithCues to reject %s, got nil", tc.name)
			}
		})
	}
}

// TestCueGateFaultInjection verifies 100% detection across the 5 synthetic Cue
// regressions: pill height drift, missing full-pill radius, vertical misalignment,
// hardcoded interior color drift, and 1px pixel leak outside allowed regions.
func TestCueGateFaultInjection(t *testing.T) {
	laws, interactions, scenes := validBaseSpec()
	cues := validBaseCues()
	spec, err := CompileWithCues(laws, interactions, scenes, &cues)
	if err != nil {
		t.Fatalf("compile base cue spec: %v", err)
	}
	sc := spec.CueScenes[0]
	ctx := EvalContext{
		Scene:    sc.ID,
		Theme:    "dark",
		Locale:   "zh-CN",
		Viewport: Viewport{Name: "cue", Width: 300, Height: 100},
		Scale:    1,
	}

	makeNodes := func(pillH, primaryY float32) []ui.AccessInfo {
		return []ui.AccessInfo{
			{Role: ui.RoleToolbar, Name: "快捷操作", Bounds: ui.Rect{X: 32, Y: 14, W: 220, H: pillH}},
			{Role: ui.RoleButton, Name: "打开链接", Bounds: ui.Rect{X: 38, Y: primaryY, W: 110, H: 32}},
			{Role: ui.RoleButton, Name: "关闭", Bounds: ui.Rect{X: 216, Y: 21, W: 30, H: 30}},
		}
	}

	// 1. Pill height mutated to 42 DIP -> SPEC-CUE-CAPSULE-GEOMETRY.
	t.Run("pill_height_drift", func(t *testing.T) {
		raw := image.NewRGBA(image.Rect(0, 0, 300, 100))
		vs := EvaluateCueCapsule(CueEvalInput{
			Spec:    spec,
			Scene:   sc,
			Context: ctx,
			RawImg:  raw,
			Nodes:   makeNodes(42, 20),
		})
		assertHasSpecID(t, vs, "SPEC-CUE-CAPSULE-GEOMETRY")
	})

	// 2. Opaque bounding-box corner pixel (R <= 13 rounded-rect) -> SPEC-CUE-PILL-RADIUS.
	t.Run("missing_full_pill_radius", func(t *testing.T) {
		raw := image.NewRGBA(image.Rect(0, 0, 300, 100))
		raw.SetRGBA(36, 18, color.RGBA{R: 30, G: 30, B: 35, A: 240})
		vs := EvaluateCueCapsule(CueEvalInput{
			Spec:    spec,
			Scene:   sc,
			Context: ctx,
			RawImg:  raw,
			Nodes:   makeNodes(44, 20),
		})
		assertHasSpecID(t, vs, "SPEC-CUE-PILL-RADIUS")
	})

	// 3. Control vertical center shifted by 2 DIP -> SPEC-CUE-ALIGN-Y.
	t.Run("vertical_center_misaligned", func(t *testing.T) {
		raw := image.NewRGBA(image.Rect(0, 0, 300, 100))
		vs := EvaluateCueCapsule(CueEvalInput{
			Spec:    spec,
			Scene:   sc,
			Context: ctx,
			RawImg:  raw,
			Nodes:   makeNodes(44, 22),
		})
		assertHasSpecID(t, vs, "SPEC-CUE-ALIGN-Y")
	})

	// 4. Hardcoded light interior color in dark mode -> SPEC-CUE-COLOR-TOKEN.
	t.Run("interior_color_drift", func(t *testing.T) {
		raw := image.NewRGBA(image.Rect(0, 0, 300, 100))
		comp := image.NewRGBA(image.Rect(0, 0, 300, 100))
		// Paint white at the capsule sample point (dismiss.X-2=214, pill.Y+4=18).
		comp.SetRGBA(214, 18, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		vs := EvaluateCueCapsule(CueEvalInput{
			Spec:    spec,
			Scene:   sc,
			Context: ctx,
			RawImg:  raw,
			CompImg: comp,
			Nodes:   makeNodes(44, 20),
		})
		assertHasSpecID(t, vs, "SPEC-CUE-COLOR-TOKEN")
	})

	// 5. 1px leak outside allowed region -> SPEC-CUE-DYN-DEMO + DiffHighlights.
	t.Run("zero_diff_1px_leak", func(t *testing.T) {
		before := image.NewRGBA(image.Rect(0, 0, 300, 100))
		after := image.NewRGBA(image.Rect(0, 0, 300, 100))
		after.SetRGBA(60, 30, color.RGBA{R: 255, G: 0, B: 0, A: 255}) // inside primary button
		nodes := makeNodes(44, 20)
		vs := EvaluateCueTransition(CueTransitionInput{
			Contract:     spec.CueTransitions[0],
			Context:      ctx,
			BeforeImg:    before,
			AfterImg:     after,
			BeforeNodes:  nodes,
			AfterNodes:   nodes,
			AllowedRects: []ui.Rect{{X: 214, Y: 19, W: 34, H: 34}},
		})
		assertHasSpecID(t, vs, "SPEC-CUE-DYN-DEMO")
		if len(vs[0].DiffHighlights) != 1 {
			t.Fatalf("expected 1 diff cluster highlight, got %d", len(vs[0].DiffHighlights))
		}
		if !strings.Contains(FormatViolations(vs), "打开链接") {
			t.Fatalf("expected diff attribution to blame primary button, got:\n%s", FormatViolations(vs))
		}
	})
}

func assertHasSpecID(t *testing.T, vs []Violation, wantID string) {
	t.Helper()
	for _, v := range vs {
		if v.SpecID == wantID {
			return
		}
	}
	t.Fatalf("expected violation %q, got:\n%s", wantID, FormatViolations(vs))
}
