package designspec

import (
	"fmt"
	"image"
	"image/color"
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/cue"
)

// CueEvalInput holds both the raw transparent-stage render and the
// backdrop-composited render for a single Cue scene matrix cell.
type CueEvalInput struct {
	Spec      *CompiledSpec
	Scene     CueSceneSpec
	Context   EvalContext
	RawImg    *image.RGBA
	CompImg   *image.RGBA
	Nodes     []ui.AccessInfo
	Translate TranslateFunc
}

// CueBackdropFor returns the deterministic Light/Dark backdrop color configured
// in cues.toml for interior color sampling and WCAG contrast evaluation.
func (c *CompiledSpec) CueBackdropFor(theme string) s.Color {
	if theme == "dark" {
		return c.DarkCueBackdrop
	}
	return c.LightCueBackdrop
}

// EvaluateCueCapsule runs the full unified pixel-level Cue alignment gate:
// transparent stage & shadow tail, 44 DIP capsule height & full-pill radius,
// 32/30 DIP control geometry, 1x16 hairline dividers, vertical center alignment,
// horizontal ordering, backdrop-composited token color sampling (ΔRGB <= 2),
// WCAG contrast, and inner-edge text bleed.
func EvaluateCueCapsule(in CueEvalInput) []Violation {
	var vs []Violation
	prof := in.Spec.CueProfile
	ctx := in.Context
	scale := ctx.Scale
	if scale <= 0 {
		scale = 1
	}

	if in.RawImg != nil {
		vs = append(vs, checkCueTransparentStage(prof, ctx, in.RawImg)...)
	}

	toolbarName := translateKey(in.Scene.ToolbarNameKey, in.Translate)
	pill, hasPill := findAnchor(in.Nodes, ui.RoleToolbar, toolbarName)
	if !hasPill {
		vs = append(vs, Violation{
			SpecID:  "SPEC-ANCHOR-MISSING",
			Context: ctx,
			Summary: fmt.Sprintf("Missing Cue capsule RoleToolbar %q", toolbarName),
			Hint:    "Attach .Role(ui.RoleToolbar).Label(...) to the 44 DIP Cue pill container.",
		})
		return vs
	}

	leaves := visibleLeafControls(in.Nodes)
	if len(leaves) < in.Scene.MinInteractiveControls {
		vs = append(vs, Violation{
			SpecID:  "SPEC-ANCHOR-MISSING",
			Context: ctx,
			Summary: fmt.Sprintf("Cue scene %q rendered %d interactive controls (minimum %d)", in.Scene.ID, len(leaves), in.Scene.MinInteractiveControls),
			Hint:    "Keep all required Cue controls mounted with accessible roles and labels.",
		})
	}

	vs = append(vs, checkCueCapsuleGeometry(prof, in.Scene, ctx, pill.Bounds, leaves)...)
	if in.RawImg != nil {
		vs = append(vs, checkCuePillRadius(prof, ctx, in.RawImg, pill.Bounds, scale)...)
	}

	resolved := make(map[string]ui.AccessInfo, len(in.Scene.Controls))
	ordered := make([]CueControlSpec, 0, len(in.Scene.Controls))
	for _, ctrl := range in.Scene.Controls {
		role, _ := ParseRole(ctrl.Role)
		wantName := translateKey(ctrl.NameKey, in.Translate)
		node, ok := findAnchor(in.Nodes, role, wantName)
		if !ok {
			vs = append(vs, Violation{
				SpecID:  "SPEC-ANCHOR-MISSING",
				Context: ctx,
				Summary: fmt.Sprintf("Missing Cue control %q (role=%s name=%q)", ctrl.ID, ctrl.Role, wantName),
				Hint:    "Ensure the Cue control is rendered with its expected Role and localized accessible Name.",
			})
			continue
		}
		resolved[ctrl.ID] = node
		ordered = append(ordered, ctrl)
	}

	vs = append(vs, checkCueControlsGeometry(prof, in.Scene, ctx, pill.Bounds, ordered, resolved)...)

	if in.CompImg != nil {
		dark := ctx.Theme == "dark"
		backdrop := in.Spec.CueBackdropFor(ctx.Theme)
		vs = append(vs, checkCueDividers(prof, ctx, in.CompImg, pill.Bounds, ordered, resolved, dark, backdrop, scale)...)
		vs = append(vs, checkCueColorTokens(prof, in.Scene, ctx, in.CompImg, pill.Bounds, ordered, resolved, dark, backdrop, scale)...)
		vs = append(vs, checkCueContrast(prof, ctx, in.CompImg, ordered, resolved, scale)...)
		vs = append(vs, checkCueTextBleed(in.Spec, ctx, in.CompImg, ordered, resolved, scale)...)
	}
	return vs
}

func translateKey(key string, tr TranslateFunc) string {
	if key == "" || tr == nil {
		return key
	}
	return tr(key)
}

func checkCueTransparentStage(prof CueCapsuleProfile, ctx EvalContext, raw *image.RGBA) []Violation {
	b := raw.Bounds()
	var vs []Violation
	for _, pt := range [][2]int{{b.Min.X, b.Min.Y}, {b.Max.X - 1, b.Min.Y}} {
		if c := raw.RGBAAt(pt[0], pt[1]); c.A != 0 {
			vs = append(vs, Violation{
				SpecID:  "SPEC-CUE-STAGE-TRANSPARENT",
				Context: ctx,
				Summary: fmt.Sprintf("Top outer stage corner (%d,%d) is not transparent: rgba(%d,%d,%d,%d)", pt[0], pt[1], c.R, c.G, c.B, c.A),
				Hint:    "Set c.Theme().Background = ui.Transparent so only the pill and drop shadow paint over the OS desktop.",
			})
		}
	}
	for _, pt := range [][2]int{{b.Min.X, b.Max.Y - 1}, {b.Max.X - 1, b.Max.Y - 1}} {
		c := raw.RGBAAt(pt[0], pt[1])
		if c.R != 0 || c.G != 0 || c.B != 0 || c.A > prof.BottomShadowTailMaxA {
			vs = append(vs, Violation{
				SpecID:  "SPEC-CUE-STAGE-TRANSPARENT",
				Context: ctx,
				Summary: fmt.Sprintf("Bottom outer stage corner (%d,%d) exceeded shadow tail bound (A<=%d): rgba(%d,%d,%d,%d)", pt[0], pt[1], prof.BottomShadowTailMaxA, c.R, c.G, c.B, c.A),
				Hint:    "Preserve ShadowPadX/ShadowPadBottom transparent padding so the dual-layer drop shadow does not clip.",
			})
		}
	}
	return vs
}

func checkCueCapsuleGeometry(prof CueCapsuleProfile, sc CueSceneSpec, ctx EvalContext, pill ui.Rect, leaves []ui.AccessInfo) []Violation {
	var vs []Violation
	if dh := float32(math.Abs(float64(pill.H - prof.PillHeightDIP))); dh > prof.PillHeightToleranceDIP {
		r := pill
		vs = append(vs, Violation{
			SpecID:    "SPEC-CUE-CAPSULE-GEOMETRY",
			Context:   ctx,
			Summary:   fmt.Sprintf("Cue capsule height %.2f dip deviates from %.1f dip (max ±%.1f)", pill.H, prof.PillHeightDIP, prof.PillHeightToleranceDIP),
			Hint:      "Use cue.PillHeight (44 DIP) for every floating Cue capsule.",
			Highlight: &r,
		})
	}
	if sc.ExpectedWidthDIP > 0 {
		if dw := float32(math.Abs(float64(pill.W - sc.ExpectedWidthDIP))); dw > prof.PillHeightToleranceDIP {
			r := pill
			vs = append(vs, Violation{
				SpecID:    "SPEC-CUE-CAPSULE-GEOMETRY",
				Context:   ctx,
				Summary:   fmt.Sprintf("Cue capsule width %.2f dip deviates from expected %.1f dip", pill.W, sc.ExpectedWidthDIP),
				Hint:      "Keep fixed-width Cue capsules aligned to their declared width token.",
				Highlight: &r,
			})
		}
	} else if pill.W < prof.PillMinWidthDIP-0.5 || pill.W > prof.PillMaxWidthDIP+0.5 {
		r := pill
		vs = append(vs, Violation{
			SpecID:    "SPEC-CUE-CAPSULE-GEOMETRY",
			Context:   ctx,
			Summary:   fmt.Sprintf("Cue capsule width %.2f dip outside legal bounds [%.0f, %.0f]", pill.W, prof.PillMinWidthDIP, prof.PillMaxWidthDIP),
			Hint:      "Clamp dynamic Cue capsule width within [180, 640] DIP.",
			Highlight: &r,
		})
	}

	vpRect := ui.Rect{X: 0, Y: 0, W: float32(ctx.Viewport.Width), H: float32(ctx.Viewport.Height)}
	if !rectContainsRect(vpRect, pill, 0.5) {
		r := pill
		vs = append(vs, Violation{
			SpecID:    "SPEC-CUE-CAPSULE-GEOMETRY",
			Context:   ctx,
			Summary:   fmt.Sprintf("Cue capsule %+v overflows viewport [0..%d, 0..%d]", pill, ctx.Viewport.Width, ctx.Viewport.Height),
			Hint:      "Ensure WindowSize leaves full ShadowPad margins around the rendered pill.",
			Highlight: &r,
		})
	}
	for _, leaf := range leaves {
		if !rectContainsRect(pill, leaf.Bounds, 0.5) {
			r := leaf.Bounds
			vs = append(vs, Violation{
				SpecID:  "SPEC-CUE-CAPSULE-GEOMETRY",
				Context: ctx,
				Summary: fmt.Sprintf("Control %s %q overflows 44 DIP Cue capsule", RoleName(leaf.Role), leaf.Name),
				Details: []string{
					fmt.Sprintf("pill   : {x:%.1f, y:%.1f, w:%.1f, h:%.1f}", pill.X, pill.Y, pill.W, pill.H),
					fmt.Sprintf("control: {x:%.1f, y:%.1f, w:%.1f, h:%.1f}", leaf.Bounds.X, leaf.Bounds.Y, leaf.Bounds.W, leaf.Bounds.H),
				},
				Hint:      "Keep every embedded Cue control strictly contained inside the 44 DIP capsule.",
				Highlight: &r,
			})
		}
	}
	return vs
}

func checkCuePillRadius(prof CueCapsuleProfile, ctx EvalContext, raw *image.RGBA, pill ui.Rect, scale float32) []Violation {
	rect := raw.Bounds()
	// Sample 4 DIP inside the top corners: strictly outside a 22 DIP full-pill
	// arc (dist = sqrt(18^2+18^2) = 25.5 > 22), yet strictly inside any R <= 13
	// rounded-rect regression.
	corners := [][2]float32{
		{pill.X + 4, pill.Y + 4},
		{pill.X + pill.W - 5, pill.Y + 4},
	}
	var vs []Violation
	for _, pt := range corners {
		px := clampInt(int(math.Round(float64(pt[0]*scale))), rect.Min.X, rect.Max.X-1)
		py := clampInt(int(math.Round(float64(pt[1]*scale))), rect.Min.Y, rect.Max.Y-1)
		c := raw.RGBAAt(px, py)
		if c.A > prof.CornerMaxOpaqueAlpha {
			r := ui.Rect{X: pt[0] - 2, Y: pt[1] - 2, W: 6, H: 6}
			vs = append(vs, Violation{
				SpecID:    "SPEC-CUE-PILL-RADIUS",
				Context:   ctx,
				Summary:   fmt.Sprintf("Capsule corner (%d,%d) is opaque (A=%d > %d); expected full-pill radius %.0f DIP", px, py, c.A, prof.CornerMaxOpaqueAlpha, prof.PillHeightDIP/2),
				Hint:      "Set Radius(cue.PillHeight / 2) on the Cue capsule.",
				Highlight: &r,
			})
		}
	}
	return vs
}

func checkCueControlsGeometry(prof CueCapsuleProfile, sc CueSceneSpec, ctx EvalContext, pill ui.Rect, ordered []CueControlSpec, resolved map[string]ui.AccessInfo) []Violation {
	var vs []Violation
	pillCY := pill.Y + pill.H/2
	var prevBounds *ui.Rect
	var prevID string

	for _, ctrl := range ordered {
		node := resolved[ctrl.ID]
		b := node.Bounds
		r := b

		switch ctrl.Kind {
		case "primary_pill", "ghost_pill":
			if dh := float32(math.Abs(float64(b.H - prof.PrimaryButtonHeightDIP))); dh > prof.ControlSizeToleranceDIP {
				vs = append(vs, Violation{
					SpecID:    "SPEC-CUE-CONTROL-SIZE",
					Context:   ctx,
					Summary:   fmt.Sprintf("Cue control %q (%s) height %.2f dip deviates from %.1f dip (±%.1f)", ctrl.ID, ctrl.Kind, b.H, prof.PrimaryButtonHeightDIP, prof.ControlSizeToleranceDIP),
					Hint:      "Use cue.PrimaryButtonHeight (32 DIP) for pill buttons inside Cue.",
					Highlight: &r,
				})
			}
		case "circular_30":
			dw := float32(math.Abs(float64(b.W - prof.CircularButtonSizeDIP)))
			dh := float32(math.Abs(float64(b.H - prof.CircularButtonSizeDIP)))
			if dw > prof.ControlSizeToleranceDIP || dh > prof.ControlSizeToleranceDIP {
				vs = append(vs, Violation{
					SpecID:    "SPEC-CUE-CONTROL-SIZE",
					Context:   ctx,
					Summary:   fmt.Sprintf("Circular Cue control %q size %.2fx%.2f dip deviates from %.0fx%.0f dip (±%.1f)", ctrl.ID, b.W, b.H, prof.CircularButtonSizeDIP, prof.CircularButtonSizeDIP, prof.ControlSizeToleranceDIP),
					Hint:      "Use cue.CircularButtonSize (30x30 DIP) for circular Cue buttons.",
					Highlight: &r,
				})
			}
		}

		if !sc.SkipControlAlignY {
			if dy := float32(math.Abs(float64((b.Y + b.H/2) - pillCY))); dy > prof.AlignCenterYTolerance {
				vs = append(vs, Violation{
					SpecID:    "SPEC-CUE-ALIGN-Y",
					Context:   ctx,
					Summary:   fmt.Sprintf("Cue control %q vertical center %.2f misaligned with pill center %.2f (Δ=%.2f > %.1f)", ctrl.ID, b.Y+b.H/2, pillCY, dy, prof.AlignCenterYTolerance),
					Hint:      "Use AlignItems(ui.Center) on the 44 DIP Cue row.",
					Highlight: &r,
				})
			}
		}

		if prevBounds != nil {
			gap := b.X - (prevBounds.X + prevBounds.W)
			minGap := prof.MinControlGapDIP
			if ctrl.DividerBefore && minGap < 6.0 {
				minGap = 6.0
			}
			if gap+0.5 < minGap {
				vs = append(vs, Violation{
					SpecID:    "SPEC-CUE-ORDER",
					Context:   ctx,
					Summary:   fmt.Sprintf("Cue control %q gap after %q is %.2f dip (minimum %.1f dip)", ctrl.ID, prevID, gap, minGap),
					Hint:      "Preserve left-to-right ordering and minimum Gap(6) spacing inside the Cue capsule.",
					Highlight: &r,
				})
			}
		}
		cur := b
		prevBounds = &cur
		prevID = ctrl.ID
	}
	return vs
}

func checkCueDividers(prof CueCapsuleProfile, ctx EvalContext, comp *image.RGBA, pill ui.Rect, ordered []CueControlSpec, resolved map[string]ui.AccessInfo, dark bool, backdrop s.Color, scale float32) []Violation {
	var vs []Violation
	pillBg, okBg := cue.CompositeColorToken(dark, "cue.bg", backdrop)
	if !okBg {
		return nil
	}
	bgRGBA := color.RGBA{R: pillBg.R, G: pillBg.G, B: pillBg.B, A: 255}
	imgBounds := comp.Bounds()
	pillCY := pill.Y + pill.H/2

	for i, ctrl := range ordered {
		if !ctrl.DividerBefore {
			continue
		}
		cur := resolved[ctrl.ID].Bounds
		scanLeft := cur.X - 18
		if i > 0 {
			prev := resolved[ordered[i-1].ID].Bounds
			scanLeft = prev.X + prev.W + 1
		}
		scanRight := cur.X - 1
		if scanRight <= scanLeft {
			continue
		}

		x0 := clampInt(int(math.Floor(float64(scanLeft*scale))), imgBounds.Min.X, imgBounds.Max.X-1)
		x1 := clampInt(int(math.Ceil(float64(scanRight*scale))), imgBounds.Min.X, imgBounds.Max.X-1)
		yMid := clampInt(int(math.Round(float64(pillCY*scale))), imgBounds.Min.Y, imgBounds.Max.Y-1)
		yTop := clampInt(int(math.Round(float64((pillCY-prof.DividerHeightDIP/2+2)*scale))), imgBounds.Min.Y, imgBounds.Max.Y-1)
		yBot := clampInt(int(math.Round(float64((pillCY+prof.DividerHeightDIP/2-2)*scale))), imgBounds.Min.Y, imgBounds.Max.Y-1)

		foundDivider := false
		for x := x0; x <= x1; x++ {
			midDiff := maxRGBDiff(comp.RGBAAt(x, yMid), bgRGBA)
			topDiff := maxRGBDiff(comp.RGBAAt(x, yTop), bgRGBA)
			botDiff := maxRGBDiff(comp.RGBAAt(x, yBot), bgRGBA)
			if midDiff >= 8 && topDiff >= 8 && botDiff >= 8 {
				foundDivider = true
				break
			}
		}
		if !foundDivider {
			r := ui.Rect{X: scanLeft, Y: pillCY - prof.DividerHeightDIP/2, W: scanRight - scanLeft, H: prof.DividerHeightDIP}
			vs = append(vs, Violation{
				SpecID:    "SPEC-CUE-DIVIDER",
				Context:   ctx,
				Summary:   fmt.Sprintf("Missing 1x%.0f hairline divider before Cue control %q", prof.DividerHeightDIP, ctrl.ID),
				Hint:      "Render a 1x16 DIP cue.DividerHeight Box with pal.BorderStrong between distinct Cue button groups.",
				Highlight: &r,
			})
		}
	}
	return vs
}

func checkCueColorTokens(prof CueCapsuleProfile, sc CueSceneSpec, ctx EvalContext, comp *image.RGBA, pill ui.Rect, ordered []CueControlSpec, resolved map[string]ui.AccessInfo, dark bool, backdrop s.Color, scale float32) []Violation {
	var vs []Violation
	imgBounds := comp.Bounds()

	if sc.PillColorToken != "" && len(ordered) > 0 {
		want, ok := cue.CompositeColorToken(dark, sc.PillColorToken, backdrop)
		if ok {
			last := resolved[ordered[len(ordered)-1].ID].Bounds
			// Sample flat interior 2 DIP left of the trailing dismiss/exit button
			// and 4 DIP below the pill top rim (clear of 16px dividers, text, and icons).
			sx := clampInt(int(math.Round(float64((last.X-2)*scale))), imgBounds.Min.X, imgBounds.Max.X-1)
			sy := clampInt(int(math.Round(float64((pill.Y+4)*scale))), imgBounds.Min.Y, imgBounds.Max.Y-1)
			got := comp.RGBAAt(sx, sy)
			wantRGBA := color.RGBA{R: want.R, G: want.G, B: want.B, A: 255}
			if diff := maxRGBDiff(got, wantRGBA); diff > prof.InteriorColorTolRGB {
				r := pill
				vs = append(vs, Violation{
					SpecID:  "SPEC-CUE-COLOR-TOKEN",
					Context: ctx,
					Summary: fmt.Sprintf("Cue capsule interior rgb(%d,%d,%d) deviates from token %q rgb(%d,%d,%d) by %d > %d",
						got.R, got.G, got.B, sc.PillColorToken, wantRGBA.R, wantRGBA.G, wantRGBA.B, diff, prof.InteriorColorTolRGB),
					Details: []string{
						fmt.Sprintf("sample_px=(%d,%d) backdrop=rgb(%d,%d,%d)", sx, sy, backdrop.R, backdrop.G, backdrop.B),
					},
					Hint:      "Bind Cue capsule background and status washes directly to cue.PaletteFor(dark).",
					Highlight: &r,
				})
			}
		}
	}

	for _, ctrl := range ordered {
		if ctrl.ColorToken == "" || ctrl.Disabled {
			continue
		}
		want, ok := cue.CompositeColorToken(dark, ctrl.ColorToken, backdrop)
		if !ok {
			continue
		}
		b := resolved[ctrl.ID].Bounds
		sx := clampInt(int(math.Round(float64((b.X+b.W/2)*scale))), imgBounds.Min.X, imgBounds.Max.X-1)
		sy := clampInt(int(math.Round(float64((b.Y+3)*scale))), imgBounds.Min.Y, imgBounds.Max.Y-1)
		got := comp.RGBAAt(sx, sy)
		wantRGBA := color.RGBA{R: want.R, G: want.G, B: want.B, A: 255}
		if diff := maxRGBDiff(got, wantRGBA); diff > prof.InteriorColorTolRGB {
			r := b
			vs = append(vs, Violation{
				SpecID:  "SPEC-CUE-COLOR-TOKEN",
				Context: ctx,
				Summary: fmt.Sprintf("Cue control %q interior rgb(%d,%d,%d) deviates from token %q rgb(%d,%d,%d) by %d > %d",
					ctrl.ID, got.R, got.G, got.B, ctrl.ColorToken, wantRGBA.R, wantRGBA.G, wantRGBA.B, diff, prof.InteriorColorTolRGB),
				Details: []string{
					fmt.Sprintf("bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f} sample_px=(%d,%d)", b.X, b.Y, b.W, b.H, sx, sy),
				},
				Hint:      "Bind Cue control fill to cue.PaletteFor(dark) instead of hardcoded RGB values.",
				Highlight: &r,
			})
		}
	}
	return vs
}

func checkCueContrast(prof CueCapsuleProfile, ctx EvalContext, comp *image.RGBA, ordered []CueControlSpec, resolved map[string]ui.AccessInfo, scale float32) []Violation {
	var vs []Violation
	for _, ctrl := range ordered {
		if ctrl.Disabled {
			continue
		}
		b := resolved[ctrl.ID].Bounds
		minRatio := prof.IconContrastMin
		if ctrl.Kind == "ghost_pill" {
			minRatio = prof.TextContrastMin
		}
		var bg, peakFG color.RGBA
		var ratio float64
		if ctrl.Kind == "circular_30" {
			bg, peakFG, ratio = measureCircularControlContrast(comp, b, scale)
		} else {
			bg, peakFG, ratio = measureControlContrast(comp, b, scale)
		}
		if ratio >= minRatio {
			continue
		}
		r := b
		vs = append(vs, Violation{
			SpecID:  "SPEC-CUE-CONTRAST",
			Context: ctx,
			Summary: fmt.Sprintf("Cue control %q (%s) contrast %.2f:1 is below minimum %.2f:1", ctrl.ID, ctrl.Kind, ratio, minRatio),
			Details: []string{
				fmt.Sprintf("bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f} bg=rgb(%d,%d,%d) fg=rgb(%d,%d,%d)",
					b.X, b.Y, b.W, b.H, bg.R, bg.G, bg.B, peakFG.R, peakFG.G, peakFG.B),
			},
			Hint:      "Use semantic cue.PaletteFor(dark) foreground and surface tokens so labels and icons stay legible in both Light and Dark themes.",
			Highlight: &r,
		})
	}
	return vs
}

// measureCircularControlContrast samples the interior surface of a 30x30
// circular Cue button inside any outer countdown ring (y+5.5 DIP, clear of the
// r=13 ring stroke at y+2 and the centered 12-14px icon starting at y+8) and
// scans the central icon box for the highest-contrast foreground pixel.
func measureCircularControlContrast(img *image.RGBA, b ui.Rect, scale float32) (color.RGBA, color.RGBA, float64) {
	rect := img.Bounds()
	bgX := clampInt(int(math.Round(float64((b.X+b.W/2)*scale))), rect.Min.X, rect.Max.X-1)
	bgY := clampInt(int(math.Round(float64((b.Y+5.5)*scale))), rect.Min.Y, rect.Max.Y-1)
	bg := img.RGBAAt(bgX, bgY)
	bgLum := relativeLuminance(bg)

	x0 := clampInt(int(math.Round(float64((b.X+6)*scale))), rect.Min.X, rect.Max.X-1)
	x1 := clampInt(int(math.Round(float64((b.X+b.W-6)*scale))), rect.Min.X, rect.Max.X-1)
	y0 := clampInt(int(math.Round(float64((b.Y+6)*scale))), rect.Min.Y, rect.Max.Y-1)
	y1 := clampInt(int(math.Round(float64((b.Y+b.H-6)*scale))), rect.Min.Y, rect.Max.Y-1)

	bestFG := bg
	bestRatio := 1.0
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			px := img.RGBAAt(x, y)
			if r := contrastRatio(bgLum, relativeLuminance(px)); r > bestRatio {
				bestRatio = r
				bestFG = px
			}
		}
	}
	return bg, bestFG, bestRatio
}

func checkCueTextBleed(spec *CompiledSpec, ctx EvalContext, comp *image.RGBA, ordered []CueControlSpec, resolved map[string]ui.AccessInfo, scale float32) []Violation {
	var vs []Violation
	inset := spec.Laws.Pixel.TextBleedInsetDIP
	thresh := spec.Laws.Pixel.TextBleedRGBThreshold
	for _, ctrl := range ordered {
		if ctrl.Kind == "circular_30" {
			continue
		}
		b := resolved[ctrl.ID].Bounds
		if b.W < 36 {
			continue
		}
		if bleedPx, maxDiff := probeRightInnerEdge(comp, b, scale, inset, thresh); bleedPx > 0 {
			r := b
			vs = append(vs, Violation{
				SpecID:  "SPEC-CUE-TEXT-BLEED",
				Context: ctx,
				Summary: fmt.Sprintf("Cue control %q has %d glyph pixels colliding with its right inner edge (maxRGBDiff=%d > %d)", ctrl.ID, bleedPx, maxDiff, thresh),
				Details: []string{
					fmt.Sprintf("bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", b.X, b.Y, b.W, b.H),
				},
				Hint:      "Preserve horizontal button padding or shorten localized Cue labels so text never clips against pill edges.",
				Highlight: &r,
			})
		}
	}
	return vs
}
