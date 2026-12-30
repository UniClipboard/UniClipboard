package designspec

import (
	"image"
	"image/color"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestLayoutFrameStability(t *testing.T) {
	_, interactions, _ := validBaseSpec()
	ctx := EvalContext{Scale: 2}
	toolbar := ui.Rect{W: 10, H: 2}
	frame := LayoutFrame{Image: image.NewRGBA(image.Rect(0, 0, 20, 20)), Item: ui.Rect{Y: 3, W: 5, H: 5}}
	settled := frame
	settled.Image = image.NewRGBA(frame.Image.Bounds())
	check := func(want int) {
		t.Helper()
		vs := EvaluateLayoutFrame(interactions.Interactions[1], ctx, toolbar, frame, settled)
		if len(vs) != want {
			t.Fatalf("got %v, want %d violations", vs, want)
		}
	}
	frame.Image.SetRGBA(5, 3, color.RGBA{A: 255})
	check(0)
	frame.Image.SetRGBA(5, 7, color.RGBA{A: 255})
	check(1)
	frame.Item.W++
	check(2)
}

func validBaseSpec() (LawsFile, InteractionsFile, ScenesFile) {
	laws := LawsFile{
		Version: 1,
		Matrix: MatrixSpec{
			Themes:  []string{"light", "dark"},
			Scales:  []float32{1},
			Locales: []string{"zh-CN", "ru"},
			Viewports: []Viewport{
				{Name: "default", Width: 1120, Height: 688},
				{Name: "narrow", Width: 760, Height: 600},
			},
		},
		FullMatrix: MatrixSpec{
			Themes:  []string{"light", "dark"},
			Scales:  []float32{1, 2},
			Locales: []string{"zh-CN", "en", "ja", "pt-BR", "ru"},
			Viewports: []Viewport{
				{Name: "default", Width: 1120, Height: 688},
				{Name: "narrow", Width: 760, Height: 600},
			},
		},
		Geometry: GeometrySpec{
			WorkspaceInsetDIP:              24,
			ViewportToleranceDIP:           0.5,
			ContainerToleranceDIP:          0.5,
			MinGapDIP:                      0,
			OverlapToleranceDIP:            0.5,
			MinHitWidthDIP:                 20,
			MinHitHeightDIP:                20,
			MinInputWidthDIP:               80,
			MinInputWidthRoles:             []string{"text_field", "search"},
			PrematureWrapEnabled:           true,
			PrematureWrapMaxLineGapDIP:     16.0,
			PrematureWrapMinSpareMarginDIP: 16.0,
		},
		Pixel: PixelSpec{
			TextBleedEnabled:       true,
			TextBleedInsetDIP:      1,
			TextBleedRGBThreshold:  36,
			TextBleedRoles:         []string{"button"},
			VerticalBleedEnabled:   true,
			VerticalBleedInsetDIP:  1,
			MaxSingleLineHeightDIP: 36,
			MaxSingleLineInkRatio:  0.72,
			ContrastEnabled:        true,
			MinContrastRatio:       3.0,
			ContrastRoles:          []string{"button", "popup_button", "tab", "menu_button", "toggle_button", "menu_item", "menu_item_checkbox", "menu_item_radio", "link", "disclosure", "combobox", "checkbox", "radio"},
			IconSizeEnabled:        true,
			IconSizeContainerRoles: []string{"navigation", "toolbar"},
			IconSizeRGBThreshold:   24,
			MaxIconFillRatio:       0.56,
			MaxIconSiblingRatio:    1.30,
		},
		Hover: HoverSpec{
			Enabled:               true,
			LayoutShiftTolDIP:     0.5,
			TargetHaloDIP:         4.0,
			OverlayShadowHaloDIP:  24.0,
			RequireUnhoverRestore: true,
			MaxUnhoverDiffPixels:  0,
		},
		StateStability: StateStabilitySpec{
			Enabled:                    true,
			HeightShiftTolDIP:          0.5,
			PositionShiftTolDIP:        0.5,
			ForbidConditionalRowGrowth: true,
		},
		PopupStability: PopupStabilitySpec{
			Enabled:                    true,
			DismissOnScroll:            true,
			ForbidOriginTeleport:       true,
			OriginTeleportThresholdDIP: 16.0,
			MaxOutsideDiffPixels:       0,
		},
	}
	interactions := InteractionsFile{
		Version: 1,
		Interactions: []InteractionSpec{{
			ID:                             "SPEC-STAB-DEMO",
			Scene:                          "history",
			Action:                         "copy",
			FastWindowMS:                   120,
			ForbiddenTexts:                 []string{"正在处理…"},
			ZeroBoundsShift:                true,
			DisabledUnchanged:              true,
			ZeroPixelDiffOutside:           true,
			SlowWindowZeroBoundsShift:      true,
			SlowWindowDisabledUnchanged:    true,
			SlowWindowZeroPixelDiffOutside: true,
			ResolvedImmediateState:         true,
			ResolvedZeroPixelDiffOutside:   true,
		}, {
			ID: "SPEC-STAB-HISTORY-LAYOUT", Scene: "history", Action: "history_layout_switch",
			FastWindowMS: 120, ZeroBoundsShift: true, ZeroPixelDiffOutside: true, AllowRegions: []string{"toolbar"},
		}},
		HoverInteractions: []HoverInteractionSpec{{
			ID:                    "SPEC-STAB-HOVER-DEMO",
			Scene:                 "audit:perf",
			Action:                "timeline_hover",
			ZeroBoundsShift:       true,
			ZeroPixelDiffOutside:  true,
			RequireUnhoverRestore: true,
			RequireHoverOverlay:   true,
			OverlayRole:           "tooltip",
		}},
		SelectionMediaInteractions: []SelectionMediaInteractionSpec{{
			ID:                      "SPEC-STAB-MEDIA-DEMO",
			Scene:                   "quick-panel:image-grid",
			Action:                  "quick_panel_image_grid_switch",
			MaxChangedPixelRatio:    0.02,
			RGBThreshold:            18,
			MinTransitionFrames:     3,
			RequirePreviousAndNext:  true,
			RequireNonBlankBaseline: true,
		}},
		StateInteractions: []StateInteractionSpec{{
			ID:                         "SPEC-STAB-STATE-DEMO",
			Scene:                      "devices",
			Action:                     "devices_peer_update_notice",
			ZeroHeightShift:            true,
			ZeroDownstreamShift:        true,
			ForbidConditionalHeightRow: true,
		}, {
			ID: "SPEC-STAB-QP-MERGE-SEPARATOR", Scene: "quick-panel:multi-satellite", Action: "quick_panel_merge_separator",
			ZeroHeightShift: true, ZeroDownstreamShift: true, ForbidConditionalHeightRow: true,
		}},
		PopupInteractions: []PopupInteractionSpec{{
			ID:                   "SPEC-STAB-POPUP-DEMO",
			Scene:                "history",
			Action:               "history_list_context_menu_scroll",
			PopupRole:            "menu",
			DismissOnScroll:      true,
			ForbidOriginTeleport: true,
			ZeroPixelDiffOutside: true,
			TestRebuildStability: true,
		}, {
			ID: "SPEC-STAB-SELECT-RECLICK", Scene: "settings:shortcuts", Action: "select_reclick",
			PopupRole: "listbox", DismissOnReclick: true,
		}, {
			ID: "SPEC-STAB-LANGUAGE-SELECT-RECLICK", Scene: "settings", Action: "select_reclick",
			PopupRole: "listbox", DismissOnReclick: true,
		}},
	}
	scenes := ScenesFile{
		Version: 1,
		Scenes: []SceneSpec{{
			ID:                     "history",
			MinInteractiveControls: 1,
		}, {ID: "devices:local"}, {ID: "plugins:market"}, {ID: "plugins:preview"}, {
			ID: "audit:timeline", Anchors: []AnchorSpec{{ID: "stage", Role: "region", NameKey: "① Receive · 远端接收"}},
			Constraints: []ConstraintSpec{{ID: "SPEC-PIX-CORNER-OVERFLOW", Rule: "rounded_corners", Target: "stage"}},
		}, {
			ID: "quick-panel:link-satellite", CustomViewport: &Viewport{Name: "panel", Width: 400, Height: 480},
		}, {
			ID: "settings:copyFeedback", MinInteractiveControls: 7,
			Anchors: []AnchorSpec{{ID: "files", Role: "toggle_button", NameKey: "文件"}, {ID: "sample", Role: "button", NameKey: "体验效果"}},
		}},
	}
	return laws, interactions, scenes
}

// TestAntiTamperRejectsLoosenedBounds verifies fault-injection gate M4:
// weakening tolerances, removing expanded locales/narrow viewports, or lowering
// fast_window_ms must fail with SPEC_TAMPERED.
func TestAntiTamperRejectsLoosenedBounds(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*LawsFile, *InteractionsFile, *ScenesFile)
	}{
		{
			name: "workspace_inset", mutate: func(l *LawsFile, _ *InteractionsFile, _ *ScenesFile) { l.Geometry.WorkspaceInsetDIP = 18 },
		},
		{
			name: "min_input_width_too_small", mutate: func(l *LawsFile, _ *InteractionsFile, _ *ScenesFile) { l.Geometry.MinInputWidthDIP = 20 },
		},
		{
			name: "min_input_width_missing_text_field", mutate: func(l *LawsFile, _ *InteractionsFile, _ *ScenesFile) {
				l.Geometry.MinInputWidthRoles = []string{"search"}
			},
		},
		{
			name: "min_input_width_missing_search", mutate: func(l *LawsFile, _ *InteractionsFile, _ *ScenesFile) {
				l.Geometry.MinInputWidthRoles = []string{"text_field"}
			},
		},
		{name: "missing_corner_probe", mutate: func(_ *LawsFile, _ *InteractionsFile, s *ScenesFile) { s.Scenes[4].Constraints = nil }},
		{name: "missing_preview_action", mutate: func(_ *LawsFile, _ *InteractionsFile, s *ScenesFile) { s.Scenes[6].Anchors = s.Scenes[6].Anchors[:1] }},
		{name: "workspace_scene", mutate: func(_ *LawsFile, _ *InteractionsFile, s *ScenesFile) { s.Scenes = s.Scenes[:2] }},
		{name: "viewport_tolerance_too_high",
			mutate: func(l *LawsFile, _ *InteractionsFile, _ *ScenesFile) { l.Geometry.ViewportToleranceDIP = 10 },
		},
		{
			name:   "overlap_tolerance_too_high",
			mutate: func(l *LawsFile, _ *InteractionsFile, _ *ScenesFile) { l.Geometry.OverlapToleranceDIP = 5 },
		},
		{
			name:   "negative_min_gap",
			mutate: func(l *LawsFile, _ *InteractionsFile, _ *ScenesFile) { l.Geometry.MinGapDIP = -4 },
		},
		{
			name:   "disable_premature_wrap",
			mutate: func(l *LawsFile, _ *InteractionsFile, _ *ScenesFile) { l.Geometry.PrematureWrapEnabled = false },
		},
		{
			name:   "premature_wrap_line_gap_too_small",
			mutate: func(l *LawsFile, _ *InteractionsFile, _ *ScenesFile) { l.Geometry.PrematureWrapMaxLineGapDIP = 2.0 },
		},
		{
			name: "premature_wrap_spare_margin_too_high",
			mutate: func(l *LawsFile, _ *InteractionsFile, _ *ScenesFile) {
				l.Geometry.PrematureWrapMinSpareMarginDIP = 100.0
			},
		},
		{
			name:   "missing_expanded_locale",
			mutate: func(l *LawsFile, _ *InteractionsFile, _ *ScenesFile) { l.Matrix.Locales = []string{"zh-CN", "en"} },
		},
		{
			name: "missing_narrow_viewport",
			mutate: func(l *LawsFile, _ *InteractionsFile, _ *ScenesFile) {
				l.Matrix.Viewports = []Viewport{{Name: "wide", Width: 1440, Height: 900}}
			},
		},
		{
			name:   "fast_window_too_short",
			mutate: func(_ *LawsFile, it *InteractionsFile, _ *ScenesFile) { it.Interactions[0].FastWindowMS = 20 },
		},
		{
			name:   "remove_history_layout_switch",
			mutate: func(_ *LawsFile, it *InteractionsFile, _ *ScenesFile) { it.Interactions = it.Interactions[:1] },
		},
		{
			name: "allow_history_content_flash",
			mutate: func(_ *LawsFile, it *InteractionsFile, _ *ScenesFile) {
				it.Interactions[1].AllowRegions = []string{"content"}
			},
		},
		{
			name: "disable_zero_pixel_diff",
			mutate: func(_ *LawsFile, it *InteractionsFile, _ *ScenesFile) {
				it.Interactions[0].ZeroPixelDiffOutside = false
			},
		},
		{
			name: "missing_localized_isolation_contract",
			mutate: func(_ *LawsFile, it *InteractionsFile, _ *ScenesFile) {
				it.Interactions[0].SlowWindowDisabledUnchanged = false
				it.Interactions[0].SlowWindowZeroPixelDiffOutside = false
				it.Interactions[0].ResolvedZeroPixelDiffOutside = false
			},
		},
		{
			name: "slow_window_pixel_without_disabled_unchanged",
			mutate: func(_ *LawsFile, it *InteractionsFile, _ *ScenesFile) {
				it.Interactions[0].SlowWindowDisabledUnchanged = false
			},
		},
		{
			name:   "contrast_disabled",
			mutate: func(l *LawsFile, _ *InteractionsFile, _ *ScenesFile) { l.Pixel.ContrastEnabled = false },
		},
		{
			name: "contrast_missing_menu",
			mutate: func(l *LawsFile, _ *InteractionsFile, _ *ScenesFile) {
				l.Pixel.ContrastRoles = []string{"button", "popup_button", "tab"}
			},
		},
		{
			name:   "min_contrast_too_low",
			mutate: func(l *LawsFile, _ *InteractionsFile, _ *ScenesFile) { l.Pixel.MinContrastRatio = 1.5 },
		},
		{
			name:   "full_matrix_missing_2x",
			mutate: func(l *LawsFile, _ *InteractionsFile, _ *ScenesFile) { l.FullMatrix.Scales = []float32{1} },
		},
		{
			name: "full_matrix_missing_locale",
			mutate: func(l *LawsFile, _ *InteractionsFile, _ *ScenesFile) {
				l.FullMatrix.Locales = []string{"zh-CN", "en", "ja", "ru"}
			},
		},
		{
			name:   "vertical_bleed_inset_too_high",
			mutate: func(l *LawsFile, _ *InteractionsFile, _ *ScenesFile) { l.Pixel.VerticalBleedInsetDIP = 6 },
		},
		{
			name:   "max_single_line_ink_ratio_too_high",
			mutate: func(l *LawsFile, _ *InteractionsFile, _ *ScenesFile) { l.Pixel.MaxSingleLineInkRatio = 0.95 },
		},
		{
			name:   "max_icon_fill_ratio_too_high",
			mutate: func(l *LawsFile, _ *InteractionsFile, _ *ScenesFile) { l.Pixel.MaxIconFillRatio = 0.75 },
		},
		{
			name:   "max_icon_sibling_ratio_too_high",
			mutate: func(l *LawsFile, _ *InteractionsFile, _ *ScenesFile) { l.Pixel.MaxIconSiblingRatio = 1.60 },
		},
		{
			name: "icon_size_container_roles_empty",
			mutate: func(l *LawsFile, _ *InteractionsFile, _ *ScenesFile) {
				l.Pixel.IconSizeContainerRoles = nil
			},
		},
		{
			name:   "hover_disabled",
			mutate: func(l *LawsFile, _ *InteractionsFile, _ *ScenesFile) { l.Hover.Enabled = false },
		},
		{
			name:   "hover_layout_shift_tol_too_high",
			mutate: func(l *LawsFile, _ *InteractionsFile, _ *ScenesFile) { l.Hover.LayoutShiftTolDIP = 4.0 },
		},
		{
			name:   "hover_overlay_halo_too_high",
			mutate: func(l *LawsFile, _ *InteractionsFile, _ *ScenesFile) { l.Hover.OverlayShadowHaloDIP = 100 },
		},
		{
			name:   "hover_disable_unhover_restore",
			mutate: func(l *LawsFile, _ *InteractionsFile, _ *ScenesFile) { l.Hover.RequireUnhoverRestore = false },
		},
		{
			name:   "hover_allow_unhover_pixel_diff",
			mutate: func(l *LawsFile, _ *InteractionsFile, _ *ScenesFile) { l.Hover.MaxUnhoverDiffPixels = 10 },
		},
		{
			name:   "hover_interactions_deleted",
			mutate: func(_ *LawsFile, it *InteractionsFile, _ *ScenesFile) { it.HoverInteractions = nil },
		},
		{
			name: "hover_interaction_disable_zero_bounds_shift",
			mutate: func(_ *LawsFile, it *InteractionsFile, _ *ScenesFile) {
				it.HoverInteractions[0].ZeroBoundsShift = false
			},
		},
		{
			name: "hover_interaction_invalid_overlay_role",
			mutate: func(_ *LawsFile, it *InteractionsFile, _ *ScenesFile) {
				it.HoverInteractions[0].OverlayRole = "button"
			},
		},
		{
			name:   "selection_media_interactions_deleted",
			mutate: func(_ *LawsFile, it *InteractionsFile, _ *ScenesFile) { it.SelectionMediaInteractions = nil },
		},
		{
			name: "selection_media_ratio_too_high",
			mutate: func(_ *LawsFile, it *InteractionsFile, _ *ScenesFile) {
				it.SelectionMediaInteractions[0].MaxChangedPixelRatio = 0.25
			},
		},
		{
			name: "selection_media_rgb_threshold_too_high",
			mutate: func(_ *LawsFile, it *InteractionsFile, _ *ScenesFile) {
				it.SelectionMediaInteractions[0].RGBThreshold = 40
			},
		},
		{
			name: "selection_media_min_frames_too_low",
			mutate: func(_ *LawsFile, it *InteractionsFile, _ *ScenesFile) {
				it.SelectionMediaInteractions[0].MinTransitionFrames = 1
			},
		},
		{
			name: "selection_media_disable_prev_next",
			mutate: func(_ *LawsFile, it *InteractionsFile, _ *ScenesFile) {
				it.SelectionMediaInteractions[0].RequirePreviousAndNext = false
			},
		},
		{
			name: "selection_media_disable_non_blank_baseline",
			mutate: func(_ *LawsFile, it *InteractionsFile, _ *ScenesFile) {
				it.SelectionMediaInteractions[0].RequireNonBlankBaseline = false
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			laws, interactions, scenes := validBaseSpec()
			tc.mutate(&laws, &interactions, &scenes)
			_, err := Compile(laws, interactions, scenes)
			if err == nil {
				t.Fatalf("expected SPEC_TAMPERED error for %s, got nil", tc.name)
			}
			if !strings.Contains(err.Error(), "SPEC_TAMPERED") {
				t.Fatalf("expected SPEC_TAMPERED marker, got: %v", err)
			}
		})
	}
}

// TestGeometryOverlapAndOverlayScoping verifies M2 overlap detection while
// confirming that overlay dialogs do not false-positive against background controls.
func TestGeometryOverlapAndOverlayScoping(t *testing.T) {
	laws, interactions, scenes := validBaseSpec()
	compiled, err := Compile(laws, interactions, scenes)
	if err != nil {
		t.Fatal(err)
	}
	ctx := EvalContext{Scene: "history", Theme: "light", Locale: "ru", Viewport: Viewport{Name: "narrow", Width: 760, Height: 600}, Scale: 1}

	overlapping := []ui.AccessInfo{
		{Role: ui.RolePopUpButton, Name: "Политика синхронизации", Bounds: ui.Rect{X: 400, Y: 100, W: 200, H: 32}},
		{Role: ui.RoleButton, Name: "Удалить", Bounds: ui.Rect{X: 580, Y: 100, W: 100, H: 32}},
	}
	vs := EvaluateGeometry(compiled, ctx, overlapping, nil)
	if len(vs) != 1 || vs[0].SpecID != "SPEC-GEO-OVERLAP" {
		t.Fatalf("expected 1 SPEC-GEO-OVERLAP violation, got %+v", vs)
	}

	// Same overlap when second button is inside a modal Dialog must NOT false-positive.
	withOverlay := []ui.AccessInfo{
		{Role: ui.RolePopUpButton, Name: "Background", Bounds: ui.Rect{X: 400, Y: 100, W: 200, H: 32}},
		{Role: ui.RoleDialog, Name: "Modal", Bounds: ui.Rect{X: 300, Y: 50, W: 400, H: 300}},
		{Role: ui.RoleButton, Name: "Confirm", Bounds: ui.Rect{X: 580, Y: 100, W: 100, H: 32}},
	}
	if got := EvaluateGeometry(compiled, ctx, withOverlay, nil); len(got) != 0 {
		t.Fatalf("expected 0 violations with modal overlay scoping, got:\n%s", FormatViolations(got))
	}
}

// TestFastWindowFlickerAttribution verifies M1: pixel flicker outside allowed
// regions is caught and attributed back to the offending semantic control.
func TestFastWindowFlickerAttribution(t *testing.T) {
	before := image.NewRGBA(image.Rect(0, 0, 200, 100))
	after := image.NewRGBA(image.Rect(0, 0, 200, 100))
	fillRect(before, image.Rect(0, 0, 200, 100), color.RGBA{255, 255, 255, 255})
	fillRect(after, image.Rect(0, 0, 200, 100), color.RGBA{255, 255, 255, 255})
	// Simulate an unrelated button flashing gray in after-frame.
	fillRect(after, image.Rect(120, 20, 180, 50), color.RGBA{180, 180, 180, 255})

	_, interactions, _ := validBaseSpec()
	in := FastWindowInput{
		Contract:  interactions.Interactions[0],
		Context:   EvalContext{Scene: "history", Theme: "light", Locale: "zh-CN", Viewport: Viewport{Name: "default", Width: 200, Height: 100}, Scale: 1},
		BeforeImg: before,
		AfterImg:  after,
		BeforeNodes: []ui.AccessInfo{
			{Role: ui.RoleButton, Name: "复制", Bounds: ui.Rect{X: 10, Y: 20, W: 60, H: 30}},
			{Role: ui.RoleMenuButton, Name: "更多动作", Bounds: ui.Rect{X: 120, Y: 20, W: 60, H: 30}, Disabled: false},
		},
		AfterNodes: []ui.AccessInfo{
			{Role: ui.RoleButton, Name: "复制", Bounds: ui.Rect{X: 10, Y: 20, W: 60, H: 30}},
			{Role: ui.RoleMenuButton, Name: "更多动作", Bounds: ui.Rect{X: 120, Y: 20, W: 60, H: 30}, Disabled: true},
		},
		AllowedRects: []ui.Rect{{X: 10, Y: 20, W: 60, H: 30}},
		TargetRole:   ui.RoleButton,
		TargetName:   "复制",
	}

	vs := EvaluateFastWindowStability(in)
	formatted := FormatViolations(vs)
	if !strings.Contains(formatted, "更多动作") || !strings.Contains(formatted, "Disabled") {
		t.Fatalf("expected flicker attribution naming 更多动作 and Disabled flip, got:\n%s", formatted)
	}
}

// TestLocalizedSlowWindowAndResolvedIsolation verifies that localized mutations
// isolate slow-window (>=120ms) busy/disabled/pixel changes to the triggered
// control and resolved-frame updates to the affected row, including when two
// sibling rows share identical button labels.
func TestLocalizedSlowWindowAndResolvedIsolation(t *testing.T) {
	before := image.NewRGBA(image.Rect(0, 0, 260, 140))
	fillRect(before, image.Rect(0, 0, 260, 140), color.RGBA{255, 255, 255, 255})

	// Clean slow-window frame: only row 1's button changes pixels (spinner).
	cleanSlow := image.NewRGBA(image.Rect(0, 0, 260, 140))
	copy(cleanSlow.Pix, before.Pix)
	fillRect(cleanSlow, image.Rect(150, 50, 240, 80), color.RGBA{220, 230, 250, 255})

	// Dirty slow-window frame: unrelated refresh button spins and sibling button disables.
	dirtySlow := image.NewRGBA(image.Rect(0, 0, 260, 140))
	copy(dirtySlow.Pix, cleanSlow.Pix)
	fillRect(dirtySlow, image.Rect(150, 10, 240, 35), color.RGBA{180, 180, 180, 255})

	_, interactions, _ := validBaseSpec()
	contract := interactions.Interactions[0]
	ctx := EvalContext{Scene: "settings:diagnostics", Theme: "light", Locale: "zh-CN", Viewport: Viewport{Name: "default", Width: 260, Height: 140}, Scale: 1}
	targetBounds := ui.Rect{X: 150, Y: 50, W: 90, H: 30}
	beforeNodes := []ui.AccessInfo{
		{Role: ui.RoleButton, Name: "刷新诊断状态", Bounds: ui.Rect{X: 150, Y: 10, W: 90, H: 25}, Disabled: false},
		{Role: ui.RoleButton, Name: "临时调试 15m", Bounds: targetBounds, Disabled: false},
		{Role: ui.RoleButton, Name: "临时调试 15m", Bounds: ui.Rect{X: 150, Y: 95, W: 90, H: 30}, Disabled: false},
	}

	// Passing slow-window case: only target button changes, sibling with same name stays enabled.
	if vs := EvaluateLocalizedSlowWindowStability(FastWindowInput{
		Contract:     contract,
		Context:      ctx,
		BeforeImg:    before,
		AfterImg:     cleanSlow,
		BeforeNodes:  beforeNodes,
		AfterNodes:   beforeNodes,
		AllowedRects: []ui.Rect{targetBounds},
		TargetRole:   ui.RoleButton,
		TargetName:   "临时调试 15m",
		TargetBounds: targetBounds,
	}); len(vs) != 0 {
		t.Fatalf("expected 0 violations for isolated slow-window update, got:\n%s", FormatViolations(vs))
	}

	// Failing slow-window case: sibling same-named button disables + refresh button repaints.
	dirtyNodes := []ui.AccessInfo{
		{Role: ui.RoleButton, Name: "刷新诊断状态", Bounds: ui.Rect{X: 150, Y: 10, W: 90, H: 25}, Disabled: true},
		{Role: ui.RoleButton, Name: "临时调试 15m", Bounds: targetBounds, Disabled: false},
		{Role: ui.RoleButton, Name: "临时调试 15m", Bounds: ui.Rect{X: 150, Y: 95, W: 90, H: 30}, Disabled: true},
	}
	slowVS := EvaluateLocalizedSlowWindowStability(FastWindowInput{
		Contract:     contract,
		Context:      ctx,
		BeforeImg:    before,
		AfterImg:     dirtySlow,
		BeforeNodes:  beforeNodes,
		AfterNodes:   dirtyNodes,
		AllowedRects: []ui.Rect{targetBounds},
		TargetRole:   ui.RoleButton,
		TargetName:   "临时调试 15m",
		TargetBounds: targetBounds,
	})
	formattedSlow := FormatViolations(slowVS)
	if !strings.Contains(formattedSlow, "刷新诊断状态") || !strings.Contains(formattedSlow, "临时调试 15m") || !strings.Contains(formattedSlow, "slow-window") {
		t.Fatalf("expected slow-window isolation violations for refresh button and sibling button, got:\n%s", formattedSlow)
	}

	// Resolved-frame isolation: repainting outside row 1 (e.g. cascading refresh) must fail.
	rowRect := ui.Rect{X: 0, Y: 45, W: 260, H: 40}
	if vs := EvaluateResolvedPixelIsolation(FastWindowInput{
		Contract:     contract,
		Context:      ctx,
		BeforeImg:    before,
		AfterImg:     cleanSlow,
		BeforeNodes:  beforeNodes,
		AfterNodes:   beforeNodes,
		AllowedRects: []ui.Rect{rowRect},
	}); len(vs) != 0 {
		t.Fatalf("expected 0 violations for isolated resolved row update, got:\n%s", FormatViolations(vs))
	}
	resVS := EvaluateResolvedPixelIsolation(FastWindowInput{
		Contract:     contract,
		Context:      ctx,
		BeforeImg:    before,
		AfterImg:     dirtySlow,
		BeforeNodes:  beforeNodes,
		AfterNodes:   dirtyNodes,
		AllowedRects: []ui.Rect{rowRect},
	})
	if len(resVS) == 0 || !strings.Contains(FormatViolations(resVS), "resolved frame") {
		t.Fatalf("expected resolved frame pixel isolation violation, got:\n%s", FormatViolations(resVS))
	}
}

// TestToolbarContainerContainment verifies that a control spilling outside its
// toolbar background (e.g., when a weak model hardcodes container Width without
// shrinking children) is caught by SPEC-GEO-CONTAINER-CONTAINMENT.
func TestToolbarContainerContainment(t *testing.T) {
	laws, interactions, scenes := validBaseSpec()
	compiled, err := Compile(laws, interactions, scenes)
	if err != nil {
		t.Fatal(err)
	}
	ctx := EvalContext{Scene: "history", Theme: "light", Locale: "ru", Viewport: Viewport{Name: "default", Width: 1120, Height: 688}, Scale: 1}
	nodes := []ui.AccessInfo{
		{Role: ui.RoleToolbar, Name: "ActionDock", Bounds: ui.Rect{X: 560, Y: 629, W: 320, H: 42}},
		{Role: ui.RoleButton, Name: "Копировать", Bounds: ui.Rect{X: 565, Y: 634, W: 145, H: 32}},
		{Role: ui.RoleMenuButton, Name: "Другие действия", Bounds: ui.Rect{X: 900, Y: 634, W: 32, H: 32}},
	}
	vs := EvaluateGeometry(compiled, ctx, nodes, nil)
	if len(vs) != 1 || vs[0].SpecID != "SPEC-GEO-CONTAINER-CONTAINMENT" {
		t.Fatalf("expected 1 SPEC-GEO-CONTAINER-CONTAINMENT violation, got:\n%s", FormatViolations(vs))
	}
}

// TestContrastDetectsDarkModeIllegibility verifies M3: low-contrast hardcoded
// foreground on dark background fails SPEC-PIX-CONTRAST.
func TestContrastDetectsDarkModeIllegibility(t *testing.T) {
	laws, interactions, scenes := validBaseSpec()
	compiled, err := Compile(laws, interactions, scenes)
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 200, 80))
	fillRect(img, image.Rect(0, 0, 200, 80), color.RGBA{24, 24, 26, 255})
	// Low-contrast dark gray text (#333) on dark button (#18181a) -> ~1.3:1.
	fillRect(img, image.Rect(40, 24, 120, 40), color.RGBA{51, 51, 51, 255})

	ctx := EvalContext{Scene: "settings", Theme: "dark", Locale: "zh-CN", Viewport: Viewport{Name: "default", Width: 200, Height: 80}, Scale: 1}
	nodes := []ui.AccessInfo{
		{Role: ui.RoleButton, Name: "保存", Bounds: ui.Rect{X: 20, Y: 16, W: 140, H: 32}},
	}
	vs := EvaluateContrast(compiled, ctx, img, nodes)
	if len(vs) != 1 || vs[0].SpecID != "SPEC-PIX-CONTRAST" {
		t.Fatalf("expected 1 SPEC-PIX-CONTRAST violation, got:\n%s", FormatViolations(vs))
	}
}

func TestContrastSeparatesIconAndLabel(t *testing.T) {
	laws, interactions, scenes := validBaseSpec()
	spec, err := Compile(laws, interactions, scenes)
	if err != nil {
		t.Fatal(err)
	}
	ctx := EvalContext{Theme: "dark", Viewport: Viewport{Width: 100, Height: 32}, Scale: 1}
	bg := color.RGBA{43, 127, 255, 255}
	dim := color.RGBA{115, 115, 115, 255}
	white := color.RGBA{255, 255, 255, 255}
	for _, tc := range []struct {
		name        string
		icon, label color.RGBA
		want        int
	}{
		{"readable", white, white, 0},
		{"dim label", white, dim, 1},
		{"dim icon", dim, white, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			img := image.NewRGBA(image.Rect(0, 0, 100, 32))
			fillRect(img, img.Bounds(), bg)
			fillRect(img, image.Rect(8, 8, 20, 24), tc.icon)
			fillRect(img, image.Rect(25, 8, 80, 24), tc.label)
			nodes := []ui.AccessInfo{{Role: ui.RoleMenuItem, Selected: true, Name: "Copy", Bounds: ui.Rect{W: 100, H: 32}}}
			if vs := EvaluateContrast(spec, ctx, img, nodes); len(vs) != tc.want {
				t.Fatalf("got %v, want %d violations", vs, tc.want)
			}
		})
	}
}

// TestControlHeightAndTokenColorAndAnnotation verifies SPEC-GEO-CONTROL-HEIGHT,
// SPEC-PIX-TOKEN-COLOR, and red-box visual annotation on failures.
func TestControlHeightAndTokenColorAndAnnotation(t *testing.T) {
	laws, interactions, scenes := validBaseSpec()
	laws.Geometry.ControlHeightRoles = []string{"popup_button"}
	laws.Geometry.AllowedControlHeightsDIP = []float32{28, 32}
	laws.Geometry.ControlHeightToleranceDIP = 0.5
	scenes.Scenes[0].Anchors = []AnchorSpec{{ID: "lang", Role: "popup_button", NameKey: "界面语言"}}
	scenes.Scenes[0].Constraints = []ConstraintSpec{{
		ID:           "SPEC-LANG-BG",
		Rule:         "interior_color_matches_token",
		Target:       "lang",
		Token:        "background-primary-default",
		ToleranceRGB: 2,
	}}
	compiled, err := Compile(laws, interactions, scenes)
	if err != nil {
		t.Fatal(err)
	}

	ctx := EvalContext{Scene: "history", Theme: "dark", Locale: "zh-CN", Viewport: Viewport{Name: "default", Width: 200, Height: 80}, Scale: 1}
	nodes := []ui.AccessInfo{
		// Stretched 46dip height (not in {28, 32}) + wrong hot-pink background.
		{Role: ui.RolePopUpButton, Name: "界面语言", Bounds: ui.Rect{X: 10, Y: 10, W: 140, H: 46}},
	}
	geoVs := EvaluateGeometry(compiled, ctx, nodes, nil)
	if len(geoVs) != 1 || geoVs[0].SpecID != "SPEC-GEO-CONTROL-HEIGHT" {
		t.Fatalf("expected 1 SPEC-GEO-CONTROL-HEIGHT violation, got:\n%s", FormatViolations(geoVs))
	}

	img := image.NewRGBA(image.Rect(0, 0, 200, 80))
	fillRect(img, image.Rect(0, 0, 200, 80), color.RGBA{255, 0, 255, 255})
	colorVs := EvaluateColorConstraints(compiled, ctx, img, nodes, nil)
	if len(colorVs) != 1 || colorVs[0].SpecID != "SPEC-LANG-BG" {
		t.Fatalf("expected 1 SPEC-LANG-BG color violation, got:\n%s", FormatViolations(colorVs))
	}

	annotated := AnnotateImage(img, colorVs, 1)
	if annotated.RGBAAt(10, 10) != (color.RGBA{R: 239, G: 68, B: 68, A: 255}) {
		t.Fatalf("expected red annotation outline at (10,10), got %+v", annotated.RGBAAt(10, 10))
	}
}

func fillRect(img *image.RGBA, r image.Rectangle, c color.RGBA) {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			img.SetRGBA(x, y, c)
		}
	}
}

func TestVerticalBleedAndMultiLineWrapDetection(t *testing.T) {
	laws, interactions, scenes := validBaseSpec()
	compiled, err := Compile(laws, interactions, scenes)
	if err != nil {
		t.Fatal(err)
	}
	ctx := EvalContext{Scene: "history", Theme: "light", Locale: "en", Viewport: Viewport{Name: "default", Width: 240, Height: 80}, Scale: 1}
	nodes := []ui.AccessInfo{
		{Role: ui.RoleButton, Name: "Merge & Copy", Bounds: ui.Rect{X: 20, Y: 20, W: 150, H: 28}},
	}

	// Clean single-line glyph band inside [dy=9..20] -> 12dip / 28dip = 43% -> PASS.
	cleanImg := image.NewRGBA(image.Rect(0, 0, 240, 80))
	fillRect(cleanImg, image.Rect(0, 0, 240, 80), color.RGBA{255, 255, 255, 255})
	fillRect(cleanImg, image.Rect(40, 29, 140, 41), color.RGBA{24, 24, 26, 255})
	if vs := EvaluateVerticalTextBleed(compiled, ctx, cleanImg, nodes); len(vs) != 0 {
		t.Fatalf("expected 0 violations for clean single-line button, got:\n%s", FormatViolations(vs))
	}

	// Wrapped 2-line keycap colliding with top/bottom inner edges -> SPEC-PIX-VERTICAL-BLEED.
	edgeBleedImg := image.NewRGBA(image.Rect(0, 0, 240, 80))
	fillRect(edgeBleedImg, image.Rect(0, 0, 240, 80), color.RGBA{255, 255, 255, 255})
	fillRect(edgeBleedImg, image.Rect(110, 22, 145, 32), color.RGBA{40, 40, 44, 255})
	fillRect(edgeBleedImg, image.Rect(110, 36, 145, 47), color.RGBA{40, 40, 44, 255})
	if vs := EvaluateVerticalTextBleed(compiled, ctx, edgeBleedImg, nodes); len(vs) != 1 || vs[0].SpecID != "SPEC-PIX-VERTICAL-BLEED" {
		t.Fatalf("expected 1 SPEC-PIX-VERTICAL-BLEED for edge bleed, got:\n%s", FormatViolations(vs))
	}

	// Wrapped 2-line ink inside interior (dy=3..24 -> 22dip / 28dip = 79% > 72%) -> SPEC-PIX-VERTICAL-BLEED.
	spanImg := image.NewRGBA(image.Rect(0, 0, 240, 80))
	fillRect(spanImg, image.Rect(0, 0, 240, 80), color.RGBA{255, 255, 255, 255})
	fillRect(spanImg, image.Rect(110, 23, 145, 32), color.RGBA{40, 40, 44, 255})
	fillRect(spanImg, image.Rect(110, 36, 145, 45), color.RGBA{40, 40, 44, 255})
	if vs := EvaluateVerticalTextBleed(compiled, ctx, spanImg, nodes); len(vs) != 1 || vs[0].SpecID != "SPEC-PIX-VERTICAL-BLEED" {
		t.Fatalf("expected 1 SPEC-PIX-VERTICAL-BLEED for wrapped ink span, got:\n%s", FormatViolations(vs))
	}
}

func TestLeftEdgeBleedDetection(t *testing.T) {
	laws, interactions, scenes := validBaseSpec()
	compiled, err := Compile(laws, interactions, scenes)
	if err != nil {
		t.Fatal(err)
	}
	ctx := EvalContext{Scene: "history", Theme: "light", Locale: "ru", Viewport: Viewport{Name: "narrow", Width: 240, Height: 80}, Scale: 1}
	nodes := []ui.AccessInfo{
		{Role: ui.RoleButton, Name: "Отправить повторно", Bounds: ui.Rect{X: 20, Y: 20, W: 160, H: 28}},
	}
	img := image.NewRGBA(image.Rect(0, 0, 240, 80))
	fillRect(img, image.Rect(0, 0, 240, 80), color.RGBA{255, 255, 255, 255})
	// Simulate an overlapping sibling badge colliding with the left inner edge (x=22..24).
	fillRect(img, image.Rect(16, 26, 28, 42), color.RGBA{80, 160, 40, 255})

	vs := EvaluateTextBleed(compiled, ctx, img, nodes)
	if len(vs) != 1 || vs[0].SpecID != "SPEC-PIX-TEXT-BLEED" {
		t.Fatalf("expected 1 SPEC-PIX-TEXT-BLEED for left inner edge collision, got:\n%s", FormatViolations(vs))
	}
}

func TestControlTextFitAndKeycapGuards(t *testing.T) {
	laws, interactions, scenes := validBaseSpec()
	scenes.Scenes[0].Anchors = []AnchorSpec{{ID: "merge_copy", Role: "button", NameKey: "Merge & Copy"}}
	scenes.Scenes[0].Constraints = []ConstraintSpec{{
		ID:          "SPEC-COPY-NO-TRUNC",
		Rule:        "no_label_truncation",
		Target:      "merge_copy",
		Keycap:      "Ctrl+C",
		FontSizeDIP: 12,
		FontWeight:  500,
		PaddingXDIP: 8,
		GapDIP:      6,
	}}
	compiled, err := Compile(laws, interactions, scenes)
	if err != nil {
		t.Fatal(err)
	}
	ctx := EvalContext{Scene: "history", Theme: "light", Locale: "en", Viewport: Viewport{Name: "default", Width: 400, Height: 200}, Scale: 1}
	nodes := []ui.AccessInfo{
		{Role: ui.RoleButton, Name: "Merge & Copy", Bounds: ui.Rect{X: 160, Y: 100, W: 135, H: 28}},
	}
	vs := EvaluateControlTextFit(ControlTextFitInput{
		Spec:    compiled,
		Context: ctx,
		Nodes:   nodes,
		Texts:   []string{"Merge & Copy", "Ctrl+C"},
		FindText: func(s string) (ui.Rect, bool) {
			if s == "Ctrl+C" {
				// Simulate a 2-line wrapped keycap overflowing past right edge of button.
				return ui.Rect{X: 258, Y: 101, W: 42, H: 25}, true
			}
			return ui.Rect{}, false
		},
		MeasureText: func(text string, _ float32, _ int) float32 {
			if text == "Merge & Copy" {
				return 86
			}
			return 20
		},
	})
	formatted := FormatViolations(vs)
	for _, want := range []string{"SPEC-GEO-KEYCAP-WRAP", "SPEC-GEO-KEYCAP-OVERFLOW", "SPEC-COPY-NO-TRUNC"} {
		if !strings.Contains(formatted, want) {
			t.Fatalf("expected %s in violations, got:\n%s", want, formatted)
		}
	}
}

func TestIconSizeFillAndSiblingParity(t *testing.T) {
	laws, interactions, scenes := validBaseSpec()
	compiled, err := Compile(laws, interactions, scenes)
	if err != nil {
		t.Fatal(err)
	}
	ctx := EvalContext{Scene: "history", Theme: "light", Locale: "zh-CN", Viewport: Viewport{Name: "default", Width: 60, Height: 220}, Scale: 1}
	nodes := []ui.AccessInfo{
		{Role: ui.RoleNavigation, Name: "工作区", Bounds: ui.Rect{X: 0, Y: 0, W: 58, H: 220}},
		{Role: ui.RoleButton, Name: "历史", Bounds: ui.Rect{X: 7, Y: 8, W: 44, H: 44}},
		{Role: ui.RoleButton, Name: "设备, 2", Bounds: ui.Rect{X: 7, Y: 58, W: 44, H: 44}},
		{Role: ui.RoleButton, Name: "传输任务", Bounds: ui.Rect{X: 7, Y: 108, W: 44, H: 44}},
		{Role: ui.RoleButton, Name: "设置", Bounds: ui.Rect{X: 7, Y: 158, W: 44, H: 44}},
	}

	makeRailImg := func(transferHalf int) *image.RGBA {
		img := image.NewRGBA(image.Rect(0, 0, 60, 220))
		fillRect(img, image.Rect(0, 0, 60, 220), color.RGBA{239, 239, 242, 255})
		// Three normal 18x18 icons centered in 44x44 buttons.
		for _, y0 := range []int{8, 58, 158} {
			cx, cy := 7+22, y0+22
			fillRect(img, image.Rect(cx-9, cy-9, cx+9, cy+9), color.RGBA{80, 80, 88, 255})
		}
		// Corner notification badge on "设备, 2" overlapping top-right of icon must not trigger false positive.
		fillRect(img, image.Rect(7+27, 58+2, 7+42, 58+17), color.RGBA{220, 48, 48, 255})
		// Transfer button icon centered at (29, 130).
		fillRect(img, image.Rect(29-transferHalf, 130-transferHalf, 29+transferHalf, 130+transferHalf), color.RGBA{60, 99, 0, 255})
		return img
	}

	// Uniform 18x18 icon (half=9) passes cleanly even with top-right badge on sibling.
	if vs := EvaluateIconSize(compiled, ctx, makeRailImg(9), nodes); len(vs) != 0 {
		t.Fatalf("expected 0 violations for uniform rail icons, got:\n%s", FormatViolations(vs))
	}

	// Oversized 28x28 transfer icon (half=14) trips both SPEC-PIX-ICON-FILL and SPEC-PIX-ICON-PARITY.
	vs := EvaluateIconSize(compiled, ctx, makeRailImg(14), nodes)
	formatted := FormatViolations(vs)
	for _, want := range []string{"SPEC-PIX-ICON-FILL", "SPEC-PIX-ICON-PARITY", "传输任务"} {
		if !strings.Contains(formatted, want) {
			t.Fatalf("expected %s for oversized transfer icon, got:\n%s", want, formatted)
		}
	}

	// Undersized 10x10 transfer icon (half=5) trips SPEC-PIX-ICON-PARITY.
	underVs := EvaluateIconSize(compiled, ctx, makeRailImg(5), nodes)
	if len(underVs) != 1 || underVs[0].SpecID != "SPEC-PIX-ICON-PARITY" {
		t.Fatalf("expected 1 SPEC-PIX-ICON-PARITY for undersized icon, got:\n%s", FormatViolations(underVs))
	}
}

func TestHoverLayoutShiftAndPixelDriftDetection(t *testing.T) {
	laws, _, _ := validBaseSpec()
	ctx := EvalContext{
		Scene:    "audit:perf",
		Theme:    "light",
		Locale:   "zh-CN",
		Viewport: Viewport{Name: "default", Width: 400, Height: 260},
		Scale:    1,
	}
	target := ui.AccessInfo{
		Role:   ui.RoleButton,
		Name:   "09:31 · 最近完整时段",
		Bounds: ui.Rect{X: 20, Y: 50, W: 160, H: 22},
	}
	idleNodes := []ui.AccessInfo{
		{Role: ui.RoleRegion, Name: "无 GUI 时的后台性能", Bounds: ui.Rect{X: 10, Y: 10, W: 380, H: 180}},
		target,
		{Role: ui.RoleText, Name: "09:31", Bounds: ui.Rect{X: 20, Y: 90, W: 40, H: 14}},
		{Role: ui.RoleText, Name: "10:31", Bounds: ui.Rect{X: 330, Y: 90, W: 40, H: 14}},
		{Role: ui.RoleButton, Name: "最近时段", Bounds: ui.Rect{X: 280, Y: 140, W: 90, H: 26}},
	}
	idleImg := image.NewRGBA(image.Rect(0, 0, 400, 260))
	fillRect(idleImg, image.Rect(0, 0, 400, 260), color.RGBA{255, 255, 255, 255})
	fillRect(idleImg, image.Rect(20, 50, 180, 72), color.RGBA{43, 127, 255, 255})
	fillRect(idleImg, image.Rect(20, 90, 60, 104), color.RGBA{120, 120, 130, 255})

	t.Run("inline_hover_tip_expands_page_downward", func(t *testing.T) {
		// Exact negative example: hovering the blue timeline bar inserts an inline
		// summary row, expanding the region by +36 dip and shifting ticks and
		// downstream controls downward.
		shiftedNodes := []ui.AccessInfo{
			{Role: ui.RoleRegion, Name: "无 GUI 时的后台性能", Bounds: ui.Rect{X: 10, Y: 10, W: 380, H: 216}},
			target,
			{Role: ui.RoleText, Name: "09:31–09:56 · 最近完整时段", Bounds: ui.Rect{X: 20, Y: 82, W: 280, H: 26}},
			{Role: ui.RoleText, Name: "09:31", Bounds: ui.Rect{X: 20, Y: 126, W: 40, H: 14}},
			{Role: ui.RoleText, Name: "10:31", Bounds: ui.Rect{X: 330, Y: 126, W: 40, H: 14}},
			{Role: ui.RoleButton, Name: "最近时段", Bounds: ui.Rect{X: 280, Y: 176, W: 90, H: 26}},
		}
		hoverImg := image.NewRGBA(image.Rect(0, 0, 400, 260))
		copy(hoverImg.Pix, idleImg.Pix)
		// Tick moved down from y=90 to y=126 and inline summary box appeared at y=82.
		fillRect(hoverImg, image.Rect(20, 90, 60, 104), color.RGBA{255, 255, 255, 255})
		fillRect(hoverImg, image.Rect(20, 82, 300, 108), color.RGBA{245, 245, 248, 255})
		fillRect(hoverImg, image.Rect(20, 126, 60, 140), color.RGBA{120, 120, 130, 255})

		vs := EvaluateHoverStability(HoverStabilityInput{
			SpecID:                "SPEC-STAB-AUDIT-PERF-TIMELINE-HOVER",
			HoverLaws:             laws.Hover,
			Context:               ctx,
			Target:                target,
			IdleImg:               idleImg,
			HoverImg:              hoverImg,
			RestoredImg:           idleImg,
			IdleNodes:             idleNodes,
			HoverNodes:            shiftedNodes,
			RestoredNodes:         idleNodes,
			CheckPixelIsolation:   true,
			RequireHoverOverlay:   true,
			ExpectedOverlayRole:   ui.RoleTooltip,
			RequireUnhoverRestore: true,
		})
		formatted := FormatViolations(vs)
		for _, want := range []string{
			"did not show expected floating tooltip overlay",
			"无 GUI 时的后台性能",
			"Δh=+36.0",
			"最近时段",
			"Δy=+36.0",
			"Unexpected pixel drift outside target/overlay",
		} {
			if !strings.Contains(formatted, want) {
				t.Fatalf("expected %q in hover violations, got:\n%s", want, formatted)
			}
		}
	})

	t.Run("floating_tooltip_overlay_passes_with_zero_shift", func(t *testing.T) {
		overlayRect := ui.Rect{X: 20, Y: 16, W: 240, H: 28}
		hoverNodes := append(append([]ui.AccessInfo(nil), idleNodes...),
			ui.AccessInfo{Role: ui.RoleTooltip, Name: "09:31–09:56 · 最近完整时段", Bounds: overlayRect},
			ui.AccessInfo{Role: ui.RoleText, Name: "09:31–09:56 · 最近完整时段", Bounds: ui.Rect{X: 30, Y: 22, W: 220, H: 14}},
		)
		hoverImg := image.NewRGBA(image.Rect(0, 0, 400, 260))
		copy(hoverImg.Pix, idleImg.Pix)
		fillRect(hoverImg, image.Rect(20, 16, 260, 44), color.RGBA{250, 250, 252, 255})

		vs := EvaluateHoverStability(HoverStabilityInput{
			SpecID:                "SPEC-STAB-AUDIT-PERF-TIMELINE-HOVER",
			HoverLaws:             laws.Hover,
			Context:               ctx,
			Target:                target,
			IdleImg:               idleImg,
			HoverImg:              hoverImg,
			RestoredImg:           idleImg,
			IdleNodes:             idleNodes,
			HoverNodes:            hoverNodes,
			RestoredNodes:         idleNodes,
			CheckPixelIsolation:   true,
			RequireHoverOverlay:   true,
			ExpectedOverlayRole:   ui.RoleTooltip,
			RequireUnhoverRestore: true,
		})
		if len(vs) != 0 {
			t.Fatalf("expected 0 violations for floating tooltip overlay, got:\n%s", FormatViolations(vs))
		}
	})

	t.Run("sticky_unhover_pixels_caught", func(t *testing.T) {
		overlayRect := ui.Rect{X: 20, Y: 16, W: 240, H: 28}
		hoverNodes := append(append([]ui.AccessInfo(nil), idleNodes...),
			ui.AccessInfo{Role: ui.RoleTooltip, Name: "09:31–09:56 · 最近完整时段", Bounds: overlayRect},
		)
		hoverImg := image.NewRGBA(image.Rect(0, 0, 400, 260))
		copy(hoverImg.Pix, idleImg.Pix)
		fillRect(hoverImg, image.Rect(20, 16, 260, 44), color.RGBA{250, 250, 252, 255})

		// Simulate unhover leaving the tooltip pixels stuck on screen.
		vs := EvaluateHoverStability(HoverStabilityInput{
			SpecID:                "SPEC-STAB-AUDIT-PERF-TIMELINE-HOVER",
			HoverLaws:             laws.Hover,
			Context:               ctx,
			Target:                target,
			IdleImg:               idleImg,
			HoverImg:              hoverImg,
			RestoredImg:           hoverImg,
			IdleNodes:             idleNodes,
			HoverNodes:            hoverNodes,
			RestoredNodes:         idleNodes,
			CheckPixelIsolation:   true,
			RequireHoverOverlay:   true,
			ExpectedOverlayRole:   ui.RoleTooltip,
			RequireUnhoverRestore: true,
		})
		formatted := FormatViolations(vs)
		if !strings.Contains(formatted, "did not restore idle pixels") {
			t.Fatalf("expected unhover pixel restore violation, got:\n%s", formatted)
		}
	})
}

func TestSelectionMediaContinuityDetection(t *testing.T) {
	_, interactions, _ := validBaseSpec()
	contract := interactions.SelectionMediaInteractions[0]
	ctx := EvalContext{
		Scene:    "quick-panel:image-grid",
		Theme:    "light",
		Locale:   "zh-CN",
		Viewport: Viewport{Name: "default", Width: 300, Height: 120},
		Scale:    2,
	}
	surface := color.RGBA{255, 255, 255, 255}
	shimmer := color.RGBA{229, 231, 235, 255}
	red := color.RGBA{220, 48, 48, 255}
	blue := color.RGBA{36, 108, 230, 255}

	makeFrame := func(leftColor, rightColor color.RGBA) *image.RGBA {
		img := image.NewRGBA(image.Rect(0, 0, 600, 240)) // 2x physical pixels
		fillRect(img, img.Bounds(), surface)
		fillRect(img, image.Rect(20, 20, 260, 200), leftColor)
		fillRect(img, image.Rect(300, 20, 540, 200), rightColor)
		return img
	}

	targets := []SelectionMediaTarget{
		{
			Role:        "previous_selected",
			Label:       "图片：Red",
			ControlRect: ui.Rect{X: 10, Y: 10, W: 120, H: 90},
			SampleRect:  ui.Rect{X: 30, Y: 25, W: 80, H: 55},
		},
		{
			Role:        "new_selected",
			Label:       "图片：Blue",
			ControlRect: ui.Rect{X: 150, Y: 10, W: 120, H: 90},
			SampleRect:  ui.Rect{X: 170, Y: 25, W: 80, H: 55},
		},
	}
	before := makeFrame(red, blue)

	t.Run("continuous_thumbnails_pass", func(t *testing.T) {
		vs := EvaluateSelectionMediaContinuity(SelectionMediaInput{
			Contract:   contract,
			Context:    ctx,
			BeforeImg:  before,
			SurfaceRGB: surface,
			Targets:    targets,
			Frames: []SelectionMediaFrame{
				{Name: "switch-immediate", Img: makeFrame(red, blue)},
				{Name: "switch-inflight", Img: makeFrame(red, blue)},
				{Name: "switch-settled", Img: makeFrame(red, blue)},
			},
		})
		if len(vs) != 0 {
			t.Fatalf("expected 0 violations for continuous thumbnails, got:\n%s", FormatViolations(vs))
		}
	})

	t.Run("shimmer_flicker_detected_for_both_items", func(t *testing.T) {
		vs := EvaluateSelectionMediaContinuity(SelectionMediaInput{
			Contract:   contract,
			Context:    ctx,
			BeforeImg:  before,
			SurfaceRGB: surface,
			Targets:    targets,
			Frames: []SelectionMediaFrame{
				{Name: "switch-immediate", Img: makeFrame(shimmer, shimmer)},
				{Name: "switch-inflight", Img: makeFrame(red, shimmer)},
				{Name: "switch-settled", Img: makeFrame(red, blue)},
			},
		})
		formatted := FormatViolations(vs)
		for _, want := range []string{"SPEC-STAB-MEDIA-FLICKER", "previous_selected", "new_selected", "switch-immediate"} {
			if !strings.Contains(formatted, want) {
				t.Fatalf("expected %q in violations, got:\n%s", want, formatted)
			}
		}
	})

	t.Run("blank_baseline_rejected", func(t *testing.T) {
		blank := makeFrame(surface, blue)
		vs := EvaluateSelectionMediaContinuity(SelectionMediaInput{
			Contract:   contract,
			Context:    ctx,
			BeforeImg:  blank,
			SurfaceRGB: surface,
			Targets:    targets,
			Frames: []SelectionMediaFrame{
				{Name: "f1", Img: blank},
				{Name: "f2", Img: blank},
				{Name: "f3", Img: blank},
			},
		})
		if !strings.Contains(FormatViolations(vs), "SPEC-STAB-MEDIA-BASELINE") {
			t.Fatalf("expected SPEC-STAB-MEDIA-BASELINE, got:\n%s", FormatViolations(vs))
		}
	})
}

func TestPrematureWrapDetection(t *testing.T) {
	laws, interactions, scenes := validBaseSpec()
	spec, err := Compile(laws, interactions, scenes)
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	ctx := EvalContext{
		Scene:    "settings:shortcuts",
		Theme:    "light",
		Locale:   "zh-CN",
		Viewport: Viewport{Name: "default", Width: 1120, Height: 688},
		Scale:    1,
	}

	t.Run("single_line_passes", func(t *testing.T) {
		nodes := []ui.AccessInfo{
			{Role: ui.RoleText, Name: "打开快捷面板并筛选已收藏", Bounds: ui.Rect{X: 340, Y: 240, W: 160, H: 18}},
			{Role: ui.RoleButton, Name: "录制快捷键 Ctrl+`", Bounds: ui.Rect{X: 915, Y: 233, W: 60, H: 32}},
			{Role: ui.RoleButton, Name: "录制快捷键 +", Bounds: ui.Rect{X: 981, Y: 233, W: 31, H: 32}},
			{Role: ui.RoleMenuButton, Name: "更多操作", Bounds: ui.Rect{X: 1020, Y: 235, W: 28, H: 28}},
		}
		vs := EvaluateGeometry(spec, ctx, nodes, nil)
		if len(vs) != 0 {
			t.Fatalf("expected 0 violations for single-line shortcut chips, got:\n%s", FormatViolations(vs))
		}
	})

	t.Run("single_chip_plus_wrapped_detected", func(t *testing.T) {
		nodes := []ui.AccessInfo{
			{Role: ui.RoleText, Name: "打开快捷面板并筛选已收藏", Bounds: ui.Rect{X: 340, Y: 256, W: 160, H: 18}},
			{Role: ui.RoleButton, Name: "录制快捷键 Ctrl+`", Bounds: ui.Rect{X: 915, Y: 232, W: 60, H: 32}},
			{Role: ui.RoleButton, Name: "录制快捷键 +", Bounds: ui.Rect{X: 915, Y: 270, W: 31, H: 32}},
			{Role: ui.RoleMenuButton, Name: "更多操作", Bounds: ui.Rect{X: 1020, Y: 253, W: 28, H: 28}},
		}
		vs := EvaluateGeometry(spec, ctx, nodes, nil)
		formatted := FormatViolations(vs)
		if !strings.Contains(formatted, "SPEC-GEO-PREMATURE-WRAP") || !strings.Contains(formatted, "录制快捷键 +") {
			t.Fatalf("expected SPEC-GEO-PREMATURE-WRAP for stranded +, got:\n%s", formatted)
		}
		if vs[0].Highlight == nil || vs[0].Highlight.Y != 270 {
			t.Fatalf("expected Highlight on wrapped + button, got %+v", vs[0].Highlight)
		}
	})

	t.Run("two_chips_plus_wrapped_detected", func(t *testing.T) {
		nodes := []ui.AccessInfo{
			{Role: ui.RoleText, Name: "下一张", Bounds: ui.Rect{X: 340, Y: 512, W: 45, H: 18}},
			{Role: ui.RoleButton, Name: "录制快捷键 Shift+right", Bounds: ui.Rect{X: 778, Y: 488, W: 96, H: 32}},
			{Role: ui.RoleButton, Name: "录制快捷键 Shift+down", Bounds: ui.Rect{X: 880, Y: 488, W: 95, H: 32}},
			{Role: ui.RoleButton, Name: "录制快捷键 +", Bounds: ui.Rect{X: 778, Y: 526, W: 31, H: 32}},
			{Role: ui.RoleMenuButton, Name: "更多操作", Bounds: ui.Rect{X: 1020, Y: 509, W: 28, H: 28}},
		}
		vs := EvaluateGeometry(spec, ctx, nodes, nil)
		formatted := FormatViolations(vs)
		if !strings.Contains(formatted, "SPEC-GEO-PREMATURE-WRAP") || !strings.Contains(formatted, "录制快捷键 +") {
			t.Fatalf("expected SPEC-GEO-PREMATURE-WRAP for stranded +, got:\n%s", formatted)
		}
	})

	t.Run("legitimate_multi_line_tag_cloud_passes", func(t *testing.T) {
		nodes := []ui.AccessInfo{
			{Role: ui.RoleText, Name: "清理时保留标签", Bounds: ui.Rect{X: 340, Y: 515, W: 100, H: 18}},
		}
		// 10 wide pills across 2 lines (total single-line width ~900 dip > available row width ~680 dip).
		for i := range 5 {
			nodes = append(nodes, ui.AccessInfo{
				Role:   ui.RoleButton,
				Name:   "tag-row1",
				Bounds: ui.Rect{X: 620 + float32(i)*86, Y: 500, W: 80, H: 26},
			})
		}
		for i := range 5 {
			nodes = append(nodes, ui.AccessInfo{
				Role:   ui.RoleButton,
				Name:   "tag-row2",
				Bounds: ui.Rect{X: 620 + float32(i)*86, Y: 532, W: 80, H: 26},
			})
		}
		vs := EvaluateGeometry(spec, ctx, nodes, nil)
		if len(vs) != 0 {
			t.Fatalf("expected 0 violations for legitimate multi-line tag cloud, got:\n%s", FormatViolations(vs))
		}
	})

	t.Run("legitimate_narrow_row_wrap_passes", func(t *testing.T) {
		nodes := []ui.AccessInfo{
			{Role: ui.RoleText, Name: "Very long localized shortcut label", Bounds: ui.Rect{X: 340, Y: 512, W: 410, H: 18}},
			{Role: ui.RoleButton, Name: "录制快捷键 Shift+right", Bounds: ui.Rect{X: 778, Y: 488, W: 96, H: 32}},
			{Role: ui.RoleButton, Name: "录制快捷键 Shift+down", Bounds: ui.Rect{X: 880, Y: 488, W: 95, H: 32}},
			{Role: ui.RoleButton, Name: "录制快捷键 +", Bounds: ui.Rect{X: 778, Y: 526, W: 31, H: 32}},
			{Role: ui.RoleMenuButton, Name: "更多操作", Bounds: ui.Rect{X: 983, Y: 509, W: 28, H: 28}},
		}
		vs := EvaluateGeometry(spec, ctx, nodes, nil)
		if len(vs) != 0 {
			t.Fatalf("expected 0 violations when row has no spare horizontal room, got:\n%s", FormatViolations(vs))
		}
	})
}

func TestStateStabilityAntiTamper(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*LawsFile, *InteractionsFile)
	}{
		{
			name: "disable_state_stability",
			mutate: func(l *LawsFile, _ *InteractionsFile) {
				l.StateStability.Enabled = false
			},
		},
		{
			name: "disable_forbid_conditional_row_growth",
			mutate: func(l *LawsFile, _ *InteractionsFile) {
				l.StateStability.ForbidConditionalRowGrowth = false
			},
		},
		{
			name: "loosen_height_shift_tolerance",
			mutate: func(l *LawsFile, _ *InteractionsFile) {
				l.StateStability.HeightShiftTolDIP = 2.0
			},
		},
		{
			name: "loosen_position_shift_tolerance",
			mutate: func(l *LawsFile, _ *InteractionsFile) {
				l.StateStability.PositionShiftTolDIP = 2.0
			},
		},
		{
			name:   "remove_merge_separator_contract",
			mutate: func(_ *LawsFile, it *InteractionsFile) { it.StateInteractions = it.StateInteractions[:1] },
		}, {
			name: "clear_state_interactions",
			mutate: func(_ *LawsFile, it *InteractionsFile) {
				it.StateInteractions = nil
			},
		},
		{
			name: "disable_zero_height_shift_on_contract",
			mutate: func(_ *LawsFile, it *InteractionsFile) {
				it.StateInteractions[0].ZeroHeightShift = false
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			laws, interactions, scenes := validBaseSpec()
			tc.mutate(&laws, &interactions)
			_, err := Compile(laws, interactions, scenes)
			if err == nil || !strings.Contains(err.Error(), "SPEC_TAMPERED") {
				t.Fatalf("expected SPEC_TAMPERED error, got %v", err)
			}
		})
	}
}

func TestEvaluateStateHeightStability(t *testing.T) {
	laws, _, _ := validBaseSpec()
	ctx := EvalContext{
		Scene:    "devices",
		Theme:    "light",
		Locale:   "zh-CN",
		Viewport: Viewport{Name: "default", Width: 1120, Height: 688},
		Scale:    1,
	}

	baseline := []ui.AccessInfo{
		{Role: ui.RoleButton, Name: "MacBook Pro", Bounds: ui.Rect{X: 60, Y: 140, W: 196, H: 42}},
		{Role: ui.RoleButton, Name: "测试手机", Bounds: ui.Rect{X: 60, Y: 184, W: 196, H: 42}},
		{Role: ui.RoleHeading, Name: "外部渠道", Bounds: ui.Rect{X: 60, Y: 242, W: 196, H: 24}},
		{Role: ui.RoleHeading, Name: "同步路径 (1)", Bounds: ui.Rect{X: 300, Y: 210, W: 120, H: 22}},
		{Role: ui.RoleButton, Name: "检测连接", Bounds: ui.Rect{X: 860, Y: 210, W: 84, H: 28}},
	}

	t.Run("inline_badge_zero_height_shift_passes", func(t *testing.T) {
		stateful := append([]ui.AccessInfo(nil), baseline...)
		// Adding an inline badge inside existing row height without shifting any bounds.
		stateful = append(stateful, ui.AccessInfo{
			Role:   ui.RoleButton,
			Name:   "建议更新",
			Bounds: ui.Rect{X: 520, Y: 100, W: 76, H: 22},
		})
		vs := EvaluateStateHeightStability(StateStabilityInput{
			SpecID:        "SPEC-STAB-DEVICES-PEER-UPDATE-NOTICE",
			StateLaws:     laws.StateStability,
			Context:       ctx,
			Transition:    "devices_peer_update_notice",
			BaselineNodes: baseline,
			StatefulNodes: stateful,
		})
		if len(vs) != 0 {
			t.Fatalf("expected 0 violations for zero-height-shift inline badge, got:\n%s", FormatViolations(vs))
		}
	})

	t.Run("conditional_sidebar_row_growth_fails", func(t *testing.T) {
		stateful := []ui.AccessInfo{
			{Role: ui.RoleButton, Name: "MacBook Pro", Bounds: ui.Rect{X: 60, Y: 140, W: 196, H: 42}},
			{Role: ui.RoleButton, Name: "测试手机", Bounds: ui.Rect{X: 60, Y: 184, W: 196, H: 58}},
			{Role: ui.RoleText, Name: "请在对端检查更新", Bounds: ui.Rect{X: 102, Y: 222, W: 110, H: 14}},
			{Role: ui.RoleHeading, Name: "外部渠道", Bounds: ui.Rect{X: 60, Y: 258, W: 196, H: 24}},
			{Role: ui.RoleHeading, Name: "同步路径 (1)", Bounds: ui.Rect{X: 300, Y: 230, W: 120, H: 22}},
			{Role: ui.RoleButton, Name: "检测连接", Bounds: ui.Rect{X: 860, Y: 230, W: 84, H: 28}},
		}
		vs := EvaluateStateHeightStability(StateStabilityInput{
			SpecID:        "SPEC-STAB-DEVICES-PEER-UPDATE-NOTICE",
			StateLaws:     laws.StateStability,
			Context:       ctx,
			Transition:    "devices_peer_update_notice",
			BaselineNodes: baseline,
			StatefulNodes: stateful,
		})
		formatted := FormatViolations(vs)
		if len(vs) < 2 || !strings.Contains(formatted, "changed height") || !strings.Contains(formatted, "changed vertical position") {
			t.Fatalf("expected both height and vertical position shift violations, got:\n%s", formatted)
		}
		if !strings.Contains(formatted, "请在对端检查更新") {
			t.Fatalf("expected inserted conditional row to be identified, got:\n%s", formatted)
		}
	})
}

func TestPopupStabilityAntiTamper(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*LawsFile, *InteractionsFile)
	}{
		{
			name: "disable_popup_stability",
			mutate: func(l *LawsFile, _ *InteractionsFile) {
				l.PopupStability.Enabled = false
			},
		},
		{
			name: "disable_dismiss_on_scroll",
			mutate: func(l *LawsFile, _ *InteractionsFile) {
				l.PopupStability.DismissOnScroll = false
			},
		},
		{
			name: "disable_forbid_origin_teleport",
			mutate: func(l *LawsFile, _ *InteractionsFile) {
				l.PopupStability.ForbidOriginTeleport = false
			},
		},
		{
			name: "loosen_origin_teleport_threshold",
			mutate: func(l *LawsFile, _ *InteractionsFile) {
				l.PopupStability.OriginTeleportThresholdDIP = 48.0
			},
		},
		{
			name: "zero_origin_teleport_threshold",
			mutate: func(l *LawsFile, _ *InteractionsFile) {
				l.PopupStability.OriginTeleportThresholdDIP = 0
			},
		},
		{
			name: "allow_outside_diff_pixels",
			mutate: func(l *LawsFile, _ *InteractionsFile) {
				l.PopupStability.MaxOutsideDiffPixels = 5
			},
		},
		{
			name: "clear_popup_interactions",
			mutate: func(_ *LawsFile, it *InteractionsFile) {
				it.PopupInteractions = nil
			},
		},
		{
			name: "invalid_popup_role",
			mutate: func(_ *LawsFile, it *InteractionsFile) {
				it.PopupInteractions[0].PopupRole = "button"
			},
		},
		{
			name: "disable_rebuild_stability",
			mutate: func(_ *LawsFile, it *InteractionsFile) {
				it.PopupInteractions[0].TestRebuildStability = false
			},
		},
		{
			name: "remove_select_reclick",
			mutate: func(_ *LawsFile, it *InteractionsFile) {
				it.PopupInteractions = it.PopupInteractions[:1]
			},
		},
		{
			name: "disable_select_reclick",
			mutate: func(_ *LawsFile, it *InteractionsFile) {
				it.PopupInteractions[1].DismissOnReclick = false
			},
		},
		{
			name: "replace_nested_select_with_plain_select",
			mutate: func(_ *LawsFile, it *InteractionsFile) {
				it.PopupInteractions[1].Scene = "settings"
			},
		},
		{
			name: "replace_listbox_with_menu",
			mutate: func(_ *LawsFile, it *InteractionsFile) {
				it.PopupInteractions[2].PopupRole = "menu"
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			laws, interactions, scenes := validBaseSpec()
			tc.mutate(&laws, &interactions)
			_, err := Compile(laws, interactions, scenes)
			if err == nil || !strings.Contains(err.Error(), "SPEC_TAMPERED") {
				t.Fatalf("expected SPEC_TAMPERED error, got %v", err)
			}
		})
	}
}

func TestSelectReclickPixels(t *testing.T) {
	_, interactions, _ := validBaseSpec()
	contract := interactions.PopupInteractions[1]
	ctx := EvalContext{Scene: contract.Scene, Scale: 2}
	bounds := ui.Rect{X: 4, Y: 3, W: 4, H: 5}
	base := image.NewRGBA(image.Rect(0, 0, 20, 20))
	open := image.NewRGBA(base.Bounds())
	fillRect(open, image.Rect(8, 6, 16, 16), color.RGBA{A: 255})
	edge := image.NewRGBA(base.Bounds())
	edge.SetRGBA(15, 15, color.RGBA{A: 255})
	for _, tc := range []struct {
		name           string
		opened, closed *image.RGBA
		wantFailure    bool
	}{
		{"restored", open, base, false},
		{"never_painted", base, base, true},
		{"reopened", open, open, true},
		{"one_pixel_left_at_2x", open, edge, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vs := EvaluateSelectReclickPixels(contract, ctx, bounds, base, tc.opened, tc.closed)
			if (len(vs) > 0) != tc.wantFailure {
				t.Fatalf("unexpected select result: %v", vs)
			}
		})
	}
}

func TestEvaluatePopupScrollStability(t *testing.T) {
	laws, interactions, _ := validBaseSpec()
	contract := interactions.PopupInteractions[0]
	ctx := EvalContext{
		Scene:    "history",
		Theme:    "light",
		Locale:   "zh-CN",
		Viewport: Viewport{Name: "default", Width: 600, Height: 400},
		Scale:    1,
	}
	listRect := ui.Rect{X: 200, Y: 50, W: 220, H: 320}
	anchor := ui.Point{X: 300, Y: 120}
	menuBounds := ui.Rect{X: 300, Y: 120, W: 140, H: 150}

	bg := color.RGBA{R: 245, G: 246, B: 248, A: 255}
	menuFill := color.RGBA{R: 255, G: 255, B: 255, A: 255}
	rowFill := color.RGBA{R: 220, G: 230, B: 245, A: 255}

	makeFrame := func() *image.RGBA {
		img := image.NewRGBA(image.Rect(0, 0, 600, 400))
		fillRect(img, image.Rect(0, 0, 600, 400), bg)
		return img
	}

	baseline := makeFrame()
	opened := makeFrame()
	fillRect(opened, image.Rect(int(menuBounds.X), int(menuBounds.Y), int(menuBounds.X+menuBounds.W), int(menuBounds.Y+menuBounds.H)), menuFill)
	openedNodes := []ui.AccessInfo{{Role: ui.RoleMenu, Name: "", Bounds: menuBounds}}

	t.Run("clean_scroll_dismiss_and_rebuild_dismiss_passes", func(t *testing.T) {
		afterScroll := makeFrame()
		// Pixels inside list viewport changed due to scrolling; chrome outside is untouched.
		fillRect(afterScroll, image.Rect(210, 80, 390, 120), rowFill)
		afterRebuild := makeFrame()

		vs := EvaluatePopupScrollStability(PopupScrollStabilityInput{
			Contract:           contract,
			Laws:               laws.PopupStability,
			Context:            ctx,
			AnchorPoint:        anchor,
			BaselineImg:        baseline,
			OpenedImg:          opened,
			OpenedNodes:        openedNodes,
			AfterScrollImg:     afterScroll,
			AfterScrollNodes:   nil,
			AllowedScrollRects: []ui.Rect{listRect},
			AfterRebuildImg:    afterRebuild,
			AfterRebuildNodes:  nil,
		})
		if len(vs) != 0 {
			t.Fatalf("expected 0 violations, got:\n%s", FormatViolations(vs))
		}
	})

	t.Run("origin_teleport_on_scroll_fails_both_geometry_and_pixel_gates", func(t *testing.T) {
		afterScroll := makeFrame()
		// Counterexample: menu teleported to (0, 0) over top-left window chrome.
		rogue := ui.Rect{X: 0, Y: 0, W: 140, H: 150}
		fillRect(afterScroll, image.Rect(0, 0, 140, 150), menuFill)

		vs := EvaluatePopupScrollStability(PopupScrollStabilityInput{
			Contract:           contract,
			Laws:               laws.PopupStability,
			Context:            ctx,
			AnchorPoint:        anchor,
			BaselineImg:        baseline,
			OpenedImg:          opened,
			OpenedNodes:        openedNodes,
			AfterScrollImg:     afterScroll,
			AfterScrollNodes:   []ui.AccessInfo{{Role: ui.RoleMenu, Bounds: rogue}},
			AllowedScrollRects: []ui.Rect{listRect},
		})
		formatted := FormatViolations(vs)
		if !strings.Contains(formatted, "SPEC-POPUP-ORIGIN-TELEPORT") {
			t.Fatalf("expected SPEC-POPUP-ORIGIN-TELEPORT violation, got:\n%s", formatted)
		}
		if !strings.Contains(formatted, "SPEC-PIX-POPUP-SCROLL-LEAK") {
			t.Fatalf("expected SPEC-PIX-POPUP-SCROLL-LEAK violation, got:\n%s", formatted)
		}
	})

	t.Run("stale_menu_remaining_after_scroll_fails", func(t *testing.T) {
		vs := EvaluatePopupScrollStability(PopupScrollStabilityInput{
			Contract:           contract,
			Laws:               laws.PopupStability,
			Context:            ctx,
			AnchorPoint:        anchor,
			BaselineImg:        baseline,
			OpenedImg:          opened,
			OpenedNodes:        openedNodes,
			AfterScrollImg:     opened,
			AfterScrollNodes:   openedNodes,
			AllowedScrollRects: []ui.Rect{listRect},
		})
		formatted := FormatViolations(vs)
		if !strings.Contains(formatted, "SPEC-POPUP-SCROLL-STALE") {
			t.Fatalf("expected SPEC-POPUP-SCROLL-STALE violation, got:\n%s", formatted)
		}
	})

	t.Run("origin_teleport_on_rebuild_fails", func(t *testing.T) {
		afterScroll := makeFrame()
		afterRebuild := makeFrame()
		rogue := ui.Rect{X: 0, Y: 0, W: 140, H: 150}
		fillRect(afterRebuild, image.Rect(0, 0, 140, 150), menuFill)

		vs := EvaluatePopupScrollStability(PopupScrollStabilityInput{
			Contract:           contract,
			Laws:               laws.PopupStability,
			Context:            ctx,
			AnchorPoint:        anchor,
			BaselineImg:        baseline,
			OpenedImg:          opened,
			OpenedNodes:        openedNodes,
			AfterScrollImg:     afterScroll,
			AfterScrollNodes:   nil,
			AllowedScrollRects: []ui.Rect{listRect},
			AfterRebuildImg:    afterRebuild,
			AfterRebuildNodes:  []ui.AccessInfo{{Role: ui.RoleMenu, Bounds: rogue}},
		})
		formatted := FormatViolations(vs)
		if !strings.Contains(formatted, "SPEC-POPUP-REBUILD-TELEPORT") {
			t.Fatalf("expected SPEC-POPUP-REBUILD-TELEPORT violation, got:\n%s", formatted)
		}
	})
}

func TestWorkspaceEdges(t *testing.T) {
	laws, _, _ := validBaseSpec()
	for _, tc := range []struct {
		width, left, right float32
		valid              bool
	}{{828, 24, 24, true}, {828, 18, 18, false}, {828, 44, 44, false}, {828, 24, 25, false}, {1168, 214, 214, false}, {702, 24, 24, true}, {702, 23, 24, false}} {
		nodes := []ui.AccessInfo{{Role: ui.RoleRegion, Name: "插件市场", Bounds: ui.Rect{X: 272, W: tc.width, H: 600}}, {Role: ui.RoleGroup, Name: "官方推荐", Bounds: ui.Rect{X: 272 + tc.left, W: tc.width - tc.left - tc.right, H: 160}}}
		for _, scale := range []float32{1, 2} {
			vs := checkWorkspaceEdges(laws.Geometry, EvalContext{Scene: "plugins:market", Scale: scale}, nodes, func(s string) string { return s })
			if (len(vs) == 0) != tc.valid {
				t.Errorf("%+v scale=%v: %v", tc, scale, vs)
			}
		}
	}
}

func TestInputWidthAndNoTextBleedConstraint(t *testing.T) {
	laws, interactions, scenes := validBaseSpec()
	scenes.Scenes = append(scenes.Scenes, SceneSpec{
		ID:                     "settings",
		MinInteractiveControls: 1,
		Anchors: []AnchorSpec{
			{ID: "device_name_input", Role: "text_field", NameKey: "设备名称"},
		},
		Constraints: []ConstraintSpec{
			{ID: "SPEC-SETTINGS-DEVICE-NAME-BLEED", Rule: "no_text_bleed", Target: "device_name_input"},
		},
	})
	spec, err := Compile(laws, interactions, scenes)
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	ctx := EvalContext{
		Scene:    "settings",
		Theme:    "light",
		Locale:   "en",
		Viewport: Viewport{Name: "default", Width: 1120, Height: 688},
		Scale:    1,
	}
	translate := func(s string) string {
		if s == "设备名称" {
			return "Device name"
		}
		return s
	}

	t.Run("collapsed_input_fails_geometry_and_pixel_bleed", func(t *testing.T) {
		collapsed := ui.Rect{X: 100, Y: 40, W: 20, H: 36}
		nodes := []ui.AccessInfo{{Role: ui.RoleTextField, Name: "Device name", Bounds: collapsed}}
		geoVS := EvaluateGeometry(spec, ctx, nodes, translate)
		if !strings.Contains(FormatViolations(geoVS), "SPEC-GEO-INPUT-WIDTH") {
			t.Fatalf("expected SPEC-GEO-INPUT-WIDTH violation, got:\n%s", FormatViolations(geoVS))
		}

		img := image.NewRGBA(image.Rect(0, 0, 200, 120))
		bg := color.RGBA{R: 235, G: 235, B: 235, A: 255}
		fillRectRGBA(img, collapsed, bg)
		// Simulate glyph pixels colliding with the right inner edge of the 20 DIP capsule.
		ink := color.RGBA{R: 20, G: 20, B: 20, A: 255}
		for y := int(collapsed.Y + collapsed.H*0.42); y <= int(collapsed.Y+collapsed.H*0.58); y++ {
			img.SetRGBA(int(collapsed.X+collapsed.W-2), y, ink)
			img.SetRGBA(int(collapsed.X+collapsed.W-3), y, ink)
		}
		pixVS := EvaluateColorConstraints(spec, ctx, img, nodes, translate)
		if !strings.Contains(FormatViolations(pixVS), "SPEC-SETTINGS-DEVICE-NAME-BLEED") {
			t.Fatalf("expected SPEC-SETTINGS-DEVICE-NAME-BLEED violation, got:\n%s", FormatViolations(pixVS))
		}
	})

	t.Run("usable_width_input_passes", func(t *testing.T) {
		usable := ui.Rect{X: 100, Y: 40, W: 220, H: 36}
		nodes := []ui.AccessInfo{{Role: ui.RoleTextField, Name: "Device name", Bounds: usable}}
		if geoVS := EvaluateGeometry(spec, ctx, nodes, translate); len(geoVS) > 0 {
			t.Fatalf("unexpected geometry violations:\n%s", FormatViolations(geoVS))
		}

		img := image.NewRGBA(image.Rect(0, 0, 400, 120))
		bg := color.RGBA{R: 235, G: 235, B: 235, A: 255}
		fillRectRGBA(img, usable, bg)
		// Render glyph ink safely inside the padded interior away from left/right edges.
		ink := color.RGBA{R: 20, G: 20, B: 20, A: 255}
		for x := int(usable.X + 14); x <= int(usable.X+120); x++ {
			img.SetRGBA(x, int(usable.Y+usable.H/2), ink)
		}
		if pixVS := EvaluateColorConstraints(spec, ctx, img, nodes, translate); len(pixVS) > 0 {
			t.Fatalf("unexpected pixel violations:\n%s", FormatViolations(pixVS))
		}
	})
}

func fillRectRGBA(img *image.RGBA, r ui.Rect, c color.RGBA) {
	for y := int(r.Y); y < int(r.Y+r.H); y++ {
		for x := int(r.X); x < int(r.X+r.W); x++ {
			img.SetRGBA(x, y, c)
		}
	}
}
