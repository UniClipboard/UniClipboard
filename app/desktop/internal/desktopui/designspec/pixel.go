package designspec

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
)

// EvaluateTextBleed probes the inner right margin of labeled controls to catch
// text that is clipped or colliding with the control edge under expanded locales.
func EvaluateTextBleed(spec *CompiledSpec, ctx EvalContext, img *image.RGBA, nodes []ui.AccessInfo) []Violation {
	if !spec.Laws.Pixel.TextBleedEnabled || img == nil {
		return nil
	}
	var vs []Violation
	scale := ctx.Scale
	if scale <= 0 {
		scale = 1
	}
	inset := spec.Laws.Pixel.TextBleedInsetDIP
	thresh := spec.Laws.Pixel.TextBleedRGBThreshold

	maxH := float32(ctx.Viewport.Height)
	overlays := visibleOverlays(nodes)
	scrolls := visibleScrollAreas(nodes)
	for i, n := range nodes {
		if n.Offscreen || n.Name == "" || !spec.TextBleedRoles[n.Role] {
			continue
		}
		// Skip borderless compact inline links (<24dip), partially scrolled items,
		// and background controls occluded by an open overlay popup/dialog.
		if n.Bounds.W < 40 || n.Bounds.H < 24 || n.Bounds.Y < 0 || n.Bounds.Y+n.Bounds.H > maxH {
			continue
		}
		if isOccludedByLaterOverlay(i, n.Bounds, overlays) || isPartiallyScrollClipped(n.Bounds, scrolls) {
			continue
		}
		if bleedPixels, maxDiff := probeRightInnerEdge(img, n.Bounds, scale, inset, thresh); bleedPixels > 0 {
			rect := n.Bounds
			vs = append(vs, Violation{
				SpecID:  "SPEC-PIX-TEXT-BLEED",
				Context: ctx,
				Summary: fmt.Sprintf("Control %s %q has %d glyph pixels colliding with its right inner edge (maxRGBDiff=%d > %d)",
					RoleName(n.Role), n.Name, bleedPixels, maxDiff, thresh),
				Details: []string{
					fmt.Sprintf("bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", n.Bounds.X, n.Bounds.Y, n.Bounds.W, n.Bounds.H),
				},
				Hint:      "Text is clipped or pressed against the control border. Widen the control, enable ellipsis with padding, or shorten the localized label.",
				Highlight: &rect,
			})
		}
		if bleedPixels, maxDiff := probeLeftInnerEdge(img, n.Bounds, scale, inset, thresh); bleedPixels > 0 {
			rect := n.Bounds
			vs = append(vs, Violation{
				SpecID:  "SPEC-PIX-TEXT-BLEED",
				Context: ctx,
				Summary: fmt.Sprintf("Control %s %q has %d glyph pixels colliding with its left inner edge (maxRGBDiff=%d > %d)",
					RoleName(n.Role), n.Name, bleedPixels, maxDiff, thresh),
				Details: []string{
					fmt.Sprintf("bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", n.Bounds.X, n.Bounds.Y, n.Bounds.W, n.Bounds.H),
				},
				Hint:      "Centered or overflowing text is colliding with the left control border. Widen the control or prevent overflow.",
				Highlight: &rect,
			})
		}
	}
	return vs
}

func probeRightInnerEdge(img *image.RGBA, b ui.Rect, scale, insetDIP float32, threshold int) (int, int) {
	return probeHorizontalInnerEdge(img, b, scale, b.X+b.W-insetDIP-1.5, threshold)
}

func probeLeftInnerEdge(img *image.RGBA, b ui.Rect, scale, insetDIP float32, threshold int) (int, int) {
	return probeHorizontalInnerEdge(img, b, scale, b.X+insetDIP+1.5, threshold)
}

func probeHorizontalInnerEdge(img *image.RGBA, b ui.Rect, scale, probeXDIP float32, threshold int) (int, int) {
	rect := img.Bounds()
	bg := sampleControlBackground(img, b, scale)

	// Probe a 1px vertical line just inside the border along the vertical
	// center band [0.42h..0.58h], which stays strictly inside full-pill corners.
	probeX := clampInt(int(math.Round(float64(probeXDIP*scale))), rect.Min.X, rect.Max.X-1)
	yStart := clampInt(int(math.Round(float64((b.Y+b.H*0.42)*scale))), rect.Min.Y, rect.Max.Y-1)
	yEnd := clampInt(int(math.Round(float64((b.Y+b.H*0.58)*scale))), rect.Min.Y, rect.Max.Y-1)

	bleedCount := 0
	maxDiff := 0
	for y := yStart; y <= yEnd; y++ {
		px := img.RGBAAt(probeX, y)
		d := maxRGBDiff(bg, px)
		if d > maxDiff {
			maxDiff = d
		}
		if d > threshold {
			bleedCount++
		}
	}
	return bleedCount, maxDiff
}

// sampleControlBackground samples 5 corner-safe interior points and returns
// their RGB medoid so that a single glyph colliding with top-center cannot
// corrupt the reference background color.
func sampleControlBackground(img *image.RGBA, b ui.Rect, scale float32) color.RGBA {
	rect := img.Bounds()
	cornerX := min(b.H*0.5, b.W*0.3)
	pts := [5][2]float32{
		{b.X + b.W/2, b.Y + 2.5},
		{b.X + cornerX, b.Y + 2.5},
		{b.X + b.W - cornerX, b.Y + 2.5},
		{b.X + cornerX, b.Y + b.H - 2.5},
		{b.X + b.W - cornerX, b.Y + b.H - 2.5},
	}
	var samples [5]color.RGBA
	for i, pt := range pts {
		x := clampInt(int(math.Round(float64(pt[0]*scale))), rect.Min.X, rect.Max.X-1)
		y := clampInt(int(math.Round(float64(pt[1]*scale))), rect.Min.Y, rect.Max.Y-1)
		samples[i] = img.RGBAAt(x, y)
	}
	bestIdx := 0
	bestDist := math.MaxInt
	for i := range samples {
		dist := 0
		for j := range samples {
			dist += maxRGBDiff(samples[i], samples[j])
		}
		if dist < bestDist {
			bestDist = dist
			bestIdx = i
		}
	}
	return samples[bestIdx]
}

// EvaluateVerticalTextBleed probes top/bottom inner edges and vertical ink span
// inside compact single-line controls to catch unintended multi-line wrapping
// (such as a squeezed shortcut keycap wrapping "Ctrl+C" onto two lines) and
// vertical glyph overflow.
func EvaluateVerticalTextBleed(spec *CompiledSpec, ctx EvalContext, img *image.RGBA, nodes []ui.AccessInfo) []Violation {
	if !spec.Laws.Pixel.VerticalBleedEnabled || img == nil {
		return nil
	}
	var vs []Violation
	scale := ctx.Scale
	if scale <= 0 {
		scale = 1
	}
	inset := spec.Laws.Pixel.VerticalBleedInsetDIP
	thresh := spec.Laws.Pixel.TextBleedRGBThreshold
	maxSingleLineH := spec.Laws.Pixel.MaxSingleLineHeightDIP
	if maxSingleLineH <= 0 {
		maxSingleLineH = 36
	}
	maxInkRatio := spec.Laws.Pixel.MaxSingleLineInkRatio
	maxH := float32(ctx.Viewport.Height)
	overlays := visibleOverlays(nodes)
	scrolls := visibleScrollAreas(nodes)

	for i, n := range nodes {
		if n.Offscreen || n.Multiline || n.Name == "" || !spec.TextBleedRoles[n.Role] {
			continue
		}
		if n.Bounds.W < 36 || n.Bounds.H < 24 || n.Bounds.H > maxSingleLineH || n.Bounds.Y < 0 || n.Bounds.Y+n.Bounds.H > maxH {
			continue
		}
		if isOccludedByLaterOverlay(i, n.Bounds, overlays) || isPartiallyScrollClipped(n.Bounds, scrolls) {
			continue
		}
		topBleed, botBleed, maxDiff, inkSpanDIP := probeVerticalIntegrity(img, n.Bounds, scale, inset, thresh)
		if topBleed > 0 || botBleed > 0 {
			rect := n.Bounds
			vs = append(vs, Violation{
				SpecID:  "SPEC-PIX-VERTICAL-BLEED",
				Context: ctx,
				Summary: fmt.Sprintf("Control %s %q has glyph pixels colliding with its vertical inner edges (top=%d, bottom=%d, maxRGBDiff=%d > %d)",
					RoleName(n.Role), n.Name, topBleed, botBleed, maxDiff, thresh),
				Details: []string{
					fmt.Sprintf("bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f} ink_span=%.1fdip", n.Bounds.X, n.Bounds.Y, n.Bounds.W, n.Bounds.H, inkSpanDIP),
				},
				Hint:      "Prevent multi-line wrapping inside single-line buttons and keycaps (add Shrink(0) and SingleLine() on badges, or widen/wrap the button row).",
				Highlight: &rect,
			})
			continue
		}
		if maxInkRatio > 0 && inkSpanDIP > 0 && inkSpanDIP/n.Bounds.H > maxInkRatio {
			rect := n.Bounds
			vs = append(vs, Violation{
				SpecID:  "SPEC-PIX-VERTICAL-BLEED",
				Context: ctx,
				Summary: fmt.Sprintf("Control %s %q vertical ink span %.1f dip (%.0f%% of %.1f dip height) exceeds single-line limit %.0f%%",
					RoleName(n.Role), n.Name, inkSpanDIP, (inkSpanDIP/n.Bounds.H)*100, n.Bounds.H, maxInkRatio*100),
				Details: []string{
					fmt.Sprintf("bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", n.Bounds.X, n.Bounds.Y, n.Bounds.W, n.Bounds.H),
				},
				Hint:      "Text or a child shortcut badge wrapped onto multiple lines inside a single-line control. Enforce SingleLine() and Shrink(0) on badges and give action buttons enough width.",
				Highlight: &rect,
			})
		}
	}
	return vs
}

func probeVerticalIntegrity(img *image.RGBA, b ui.Rect, scale, insetDIP float32, threshold int) (topBleed, botBleed, maxDiff int, inkSpanDIP float32) {
	rect := img.Bounds()
	bg := sampleControlBackground(img, b, scale)

	// Inset horizontally by H/2 (capped at 30% of width) so the horizontal
	// probe stays strictly inside the flat top/bottom segment of any rounded
	// control up to a full pill (radius = H/2).
	cornerX := min(b.H*0.5, b.W*0.3)
	xStart := clampInt(int(math.Round(float64((b.X+cornerX)*scale))), rect.Min.X, rect.Max.X-1)
	xEnd := clampInt(int(math.Round(float64((b.X+b.W-cornerX)*scale))), rect.Min.X, rect.Max.X-1)
	if xEnd < xStart {
		return 0, 0, 0, 0
	}

	topY := clampInt(int(math.Round(float64((b.Y+insetDIP+1.0)*scale))), rect.Min.Y, rect.Max.Y-1)
	botY := clampInt(int(math.Round(float64((b.Y+b.H-insetDIP-1.0)*scale))), rect.Min.Y, rect.Max.Y-1)
	for x := xStart; x <= xEnd; x++ {
		if d := maxRGBDiff(bg, img.RGBAAt(x, topY)); d > threshold {
			topBleed++
			if d > maxDiff {
				maxDiff = d
			}
		}
		if d := maxRGBDiff(bg, img.RGBAAt(x, botY)); d > threshold {
			botBleed++
			if d > maxDiff {
				maxDiff = d
			}
		}
	}

	yMin := clampInt(int(math.Round(float64((b.Y+2.0)*scale))), rect.Min.Y, rect.Max.Y-1)
	yMax := clampInt(int(math.Round(float64((b.Y+b.H-2.0)*scale))), rect.Min.Y, rect.Max.Y-1)
	minRowInk := max(2, int(math.Round(float64(scale))))
	firstY, lastY := -1, -1
	for y := yMin; y <= yMax; y++ {
		rowInk := 0
		for x := xStart; x <= xEnd; x++ {
			if maxRGBDiff(bg, img.RGBAAt(x, y)) > threshold {
				rowInk++
			}
		}
		if rowInk >= minRowInk {
			if firstY < 0 {
				firstY = y
			}
			lastY = y
		}
	}
	if firstY >= 0 && lastY >= firstY {
		inkSpanDIP = float32(lastY-firstY+1) / scale
	}
	return topBleed, botBleed, maxDiff, inkSpanDIP
}

// ControlTextFitInput supplies rendered text boxes and a text measurer to
// verify that shortcut keycaps never wrap onto multiple lines and that
// registered action buttons display their full localized label without ellipsis
// truncation.
type ControlTextFitInput struct {
	Spec        *CompiledSpec
	Context     EvalContext
	Nodes       []ui.AccessInfo
	Translate   TranslateFunc
	Texts       []string
	FindText    func(string) (ui.Rect, bool)
	MeasureText func(text string, fontSize float32, weight int) float32
}

const maxSingleLineKeycapHeightDIP = 22.0

// EvaluateControlTextFit checks that rendered shortcut keycaps remain single-line
// and inside their parent controls, and enforces scene-level no_label_truncation
// constraints so action buttons never truncate like "Merge & C...".
func EvaluateControlTextFit(in ControlTextFitInput) []Violation {
	var vs []Violation
	if in.FindText != nil {
		seen := make(map[string]bool)
		for _, txt := range in.Texts {
			if seen[txt] || !isShortcutKeycapText(txt) {
				continue
			}
			seen[txt] = true
			if r, ok := in.FindText(txt); ok && r.H > maxSingleLineKeycapHeightDIP {
				rect := r
				vs = append(vs, Violation{
					SpecID:  "SPEC-GEO-KEYCAP-WRAP",
					Context: in.Context,
					Summary: fmt.Sprintf("Shortcut keycap %q wrapped onto multiple lines (height %.1f dip > %.1f dip)", txt, r.H, maxSingleLineKeycapHeightDIP),
					Details: []string{
						fmt.Sprintf("bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", r.X, r.Y, r.W, r.H),
					},
					Hint:      "Add Shrink(0) on the keycap container and SingleLine() on the keycap text so shortcut hints never wrap.",
					Highlight: &rect,
				})
			}
		}
	}

	sc, ok := in.Spec.SceneByID(in.Context.Scene)
	if !ok {
		return vs
	}
	anchors := resolveSceneAnchors(sc, in.Nodes, in.Translate)
	for _, c := range sc.Constraints {
		if c.Rule != "no_label_truncation" {
			continue
		}
		target, found := anchors[c.Target]
		if !found {
			continue
		}
		vs = append(vs, checkNoLabelTruncation(c, in, target)...)
	}
	return vs
}

func resolveSceneAnchors(sc SceneSpec, nodes []ui.AccessInfo, translate TranslateFunc) map[string]ui.AccessInfo {
	anchors := make(map[string]ui.AccessInfo, len(sc.Anchors))
	for _, a := range sc.Anchors {
		role, _ := ParseRole(a.Role)
		wantName := a.NameKey
		if wantName != "" && translate != nil {
			wantName = translate(wantName)
		}
		if node, found := findAnchor(nodes, role, wantName); found {
			anchors[a.ID] = node
		}
	}
	return anchors
}

func checkNoLabelTruncation(c ConstraintSpec, in ControlTextFitInput, target ui.AccessInfo) []Violation {
	var vs []Violation
	tol := c.ToleranceDIP
	if tol <= 0 {
		tol = 1.0
	}
	padX := c.PaddingXDIP
	if padX <= 0 {
		padX = 8.0
	}
	gap := c.GapDIP
	if gap <= 0 {
		gap = 6.0
	}
	fontSize := c.FontSizeDIP
	if fontSize <= 0 {
		fontSize = 12.0
	}
	fontWeight := c.FontWeight
	if fontWeight <= 0 {
		fontWeight = 500
	}

	availW := target.Bounds.W - 2*padX
	if c.Keycap != "" && in.FindText != nil {
		keycapVs, reducedAvail := checkButtonKeycap(c, in, target, padX, gap, tol, availW)
		vs = append(vs, keycapVs...)
		availW = reducedAvail
	}

	if in.MeasureText != nil && target.Name != "" {
		natW := in.MeasureText(target.Name, fontSize, fontWeight)
		if natW > availW+tol {
			rect := target.Bounds
			vs = append(vs, Violation{
				SpecID:  c.ID,
				Context: in.Context,
				Summary: fmt.Sprintf("Action button %q label is truncated (natural width %.1f dip > available %.1f dip)", target.Name, natW, availW),
				Details: []string{
					fmt.Sprintf("button={x:%.1f, y:%.1f, w:%.1f, h:%.1f} keycap=%q", target.Bounds.X, target.Bounds.Y, target.Bounds.W, target.Bounds.H, c.Keycap),
				},
				Hint:      "Allow the action row to wrap, give the primary/secondary actions dedicated rows, or widen the container so action labels never truncate with ellipsis.",
				Highlight: &rect,
			})
		}
	}
	return vs
}

func checkButtonKeycap(c ConstraintSpec, in ControlTextFitInput, target ui.AccessInfo, padX, gap, tol, availW float32) ([]Violation, float32) {
	kr, ok := in.FindText(c.Keycap)
	if !ok {
		return nil, availW
	}
	var vs []Violation
	if kr.H > maxSingleLineKeycapHeightDIP {
		rect := kr
		vs = append(vs, Violation{
			SpecID:  "SPEC-GEO-KEYCAP-WRAP",
			Context: in.Context,
			Summary: fmt.Sprintf("Keycap %q inside anchor %q wrapped onto multiple lines (height %.1f dip > %.1f dip)", c.Keycap, c.Target, kr.H, maxSingleLineKeycapHeightDIP),
			Details: []string{
				fmt.Sprintf("keycap={x:%.1f, y:%.1f, w:%.1f, h:%.1f} button={x:%.1f, y:%.1f, w:%.1f, h:%.1f}",
					kr.X, kr.Y, kr.W, kr.H, target.Bounds.X, target.Bounds.Y, target.Bounds.W, target.Bounds.H),
			},
			Hint:      "Add Shrink(0) on the keycap container and SingleLine() on the keycap text.",
			Highlight: &rect,
		})
	}
	if !rectContainsRect(target.Bounds, kr, tol) {
		rect := target.Bounds
		vs = append(vs, Violation{
			SpecID:  "SPEC-GEO-KEYCAP-OVERFLOW",
			Context: in.Context,
			Summary: fmt.Sprintf("Keycap %q overflows its parent button %q", c.Keycap, target.Name),
			Details: []string{
				fmt.Sprintf("keycap={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", kr.X, kr.Y, kr.W, kr.H),
				fmt.Sprintf("button={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", target.Bounds.X, target.Bounds.Y, target.Bounds.W, target.Bounds.H),
			},
			Hint:      "Give the button row enough width or wrap secondary buttons onto a second row so keycaps never spill out.",
			Highlight: &rect,
		})
	}
	// Reserve keycap box width (min 18dip or text width + 10dip padding) + gap.
	keycapW := max(float32(18), kr.W+10.0)
	keycapLeft := kr.X + kr.W/2 - keycapW/2
	if leftSpace := keycapLeft - target.Bounds.X - padX - gap; leftSpace < availW {
		availW = leftSpace
	}
	return vs, availW
}

func isShortcutKeycapText(s string) bool {
	if s == "" || len(s) > 16 || strings.Contains(s, " ") {
		return false
	}
	return s == "Esc" || s == "⇧⏎" ||
		strings.HasPrefix(s, "Ctrl+") ||
		strings.HasPrefix(s, "⌘") ||
		strings.HasPrefix(s, "⌃") ||
		strings.HasPrefix(s, "⌥")
}

// EvaluateContrast checks WCAG 2.1 luminance contrast between background and
// peak foreground glyph pixels on enabled labeled controls to catch dark-mode
// or hardcoded-color legibility drift.
func EvaluateContrast(spec *CompiledSpec, ctx EvalContext, img *image.RGBA, nodes []ui.AccessInfo) []Violation {
	return EvaluateTargetContrast(spec, ctx, img, nodes, -1)
}

// EvaluateTargetContrast retains overlay order even when checking just the
// control under the pointer. A negative target checks the entire frame.
func EvaluateTargetContrast(spec *CompiledSpec, ctx EvalContext, img *image.RGBA, nodes []ui.AccessInfo, target int) []Violation {
	if !spec.Laws.Pixel.ContrastEnabled || img == nil {
		return nil
	}
	var vs []Violation
	scale := ctx.Scale
	if scale <= 0 {
		scale = 1
	}
	minRatio := spec.Laws.Pixel.MinContrastRatio
	maxH := float32(ctx.Viewport.Height)
	overlays := visibleOverlays(nodes)

	for i, n := range nodes {
		if target >= 0 && i != target {
			continue
		}
		if n.Role == ui.RoleComboBox && n.Value == "" && n.Placeholder == "" {
			continue // An accessible label alone does not paint an empty editor.
		}
		if n.Offscreen || n.Disabled || n.Name == "" || !spec.ContrastRoles[n.Role] {
			continue
		}
		if n.Bounds.W < 20 || n.Bounds.H < 20 || n.Bounds.Y < 0 || n.Bounds.Y+n.Bounds.H > maxH {
			continue
		}
		if isOccludedByLaterOverlay(i, n.Bounds, overlays) {
			continue
		}
		bg, peakFG, ratio := measureControlContrast(img, n.Bounds, scale)
		if ratio >= minRatio {
			continue
		}
		vs = append(vs, Violation{
			SpecID:    "SPEC-PIX-CONTRAST",
			Highlight: &n.Bounds,
			Context:   ctx,
			Summary: fmt.Sprintf("Control %s %q contrast ratio %.2f:1 is below minimum %.2f:1",
				RoleName(n.Role), n.Name, ratio, minRatio),
			Details: []string{
				fmt.Sprintf("bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f} bg=rgb(%d,%d,%d) fg=rgb(%d,%d,%d)",
					n.Bounds.X, n.Bounds.Y, n.Bounds.W, n.Bounds.H, bg.R, bg.G, bg.B, peakFG.R, peakFG.G, peakFG.B),
			},
			Hint: "Use semantic boardui theme tokens instead of hardcoded light/dark colors so foreground text stays legible in both themes.",
		})
	}
	return vs
}

func isPartiallyScrollClipped(b ui.Rect, scrolls []ui.Rect) bool {
	for _, s := range scrolls {
		if b.X >= s.X-1 && b.X+b.W <= s.X+s.W+1 && b.Y < s.Y+s.H && b.Y+b.H > s.Y {
			if b.Y < s.Y-0.5 || b.Y+b.H > s.Y+s.H+0.5 {
				return true
			}
		}
	}
	return false
}

func isOccludedByLaterOverlay(idx int, b ui.Rect, overlays []indexedOverlay) bool {
	cx := b.X + b.W/2
	cy := b.Y + b.H/2
	for _, ov := range overlays {
		if ov.idx > idx && ov.bounds.Contains(ui.Point{X: cx, Y: cy}) {
			return true
		}
	}
	return false
}

func measureControlContrast(img *image.RGBA, b ui.Rect, scale float32) (color.RGBA, color.RGBA, float64) {
	rect := img.Bounds()
	// Sample background from a safe top-interior point inside the control.
	bgX := clampInt(int(math.Round(float64((b.X+b.W/2)*scale))), rect.Min.X, rect.Max.X-1)
	bgY := clampInt(int(math.Round(float64((b.Y+2.5)*scale))), rect.Min.Y, rect.Max.Y-1)
	bg := img.RGBAAt(bgX, bgY)
	bgLum := relativeLuminance(bg)

	// Scan the inner glyph area for the highest-contrast foreground pixel.
	x0 := clampInt(int(math.Round(float64((b.X+4)*scale))), rect.Min.X, rect.Max.X-1)
	x1 := clampInt(int(math.Round(float64((b.X+b.W-4)*scale))), rect.Min.X, rect.Max.X-1)
	y0 := clampInt(int(math.Round(float64((b.Y+4)*scale))), rect.Min.Y, rect.Max.Y-1)
	y1 := clampInt(int(math.Round(float64((b.Y+b.H-4)*scale))), rect.Min.Y, rect.Max.Y-1)

	// Split ink at whitespace between an icon, its label and trailing
	// actions. A high-contrast glyph must not hide a dim neighboring run.
	bestFG, runFG := bg, bg
	bestRatio, runRatio := 1.0, 1.0
	weakest := math.Inf(1)
	start, last := x0, x0-1
	interior := false
	top, bottom, pixels := y1, y0, 0
	finish := func() {
		w, h := last-start+1, bottom-top+1
		// Filled circular swatches and avatar tiles are not glyphs.
		solidTile := max(w, h)-min(w, h) <= int(scale) && pixels*100 >= 65*w*h
		// A solid field running into the probe edge is a fill or a
		// partially clipped border, not an independent glyph.
		edgeFill := (start == x0 || last == x1) && (top == y0 || bottom == y1)
		if interior && !edgeFill && !solidTile && float32(w) >= 5*scale && float32(h) >= 5*scale && runRatio < weakest {
			weakest, bestFG = runRatio, runFG
		}
		interior = false
		top, bottom, runRatio, pixels = y1, y0, 1, 0
	}
	for x := x0; x <= x1; x++ {
		for y := y0; y <= y1; y++ {
			px := img.RGBAAt(x, y)
			if maxRGBDiff(px, bg) < 8 {
				continue
			}
			if float32(x-last-1) >= 3*scale {
				finish()
				start = x
			}
			// Rounded ends can leave two disconnected slivers in a column.
			if y > y0+(y1-y0)/5 && y < y1-(y1-y0)/5 {
				interior = true
			}
			pixels++
			last, top, bottom = x, min(top, y), max(bottom, y)
			r := contrastRatio(bgLum, relativeLuminance(px))
			if r > runRatio {
				runRatio, runFG = r, px
			}
			if r > bestRatio {
				bestRatio = r
				if math.IsInf(weakest, 1) {
					bestFG = px
				}
			}
		}
	}
	finish()
	return bg, bestFG, min(weakest, bestRatio)
}

func relativeLuminance(c color.RGBA) float64 {
	return 0.2126*linearizeChannel(c.R) + 0.7152*linearizeChannel(c.G) + 0.0722*linearizeChannel(c.B)
}

func linearizeChannel(v uint8) float64 {
	s := float64(v) / 255.0
	if s <= 0.03928 {
		return s / 12.92
	}
	return math.Pow((s+0.055)/1.055, 2.4)
}

func contrastRatio(l1, l2 float64) float64 {
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05)
}

// EvaluateColorConstraints verifies scene-level interior_color_matches_token
// rules against live boardui theme tokens (light/dark).
func EvaluateColorConstraints(spec *CompiledSpec, ctx EvalContext, img *image.RGBA, nodes []ui.AccessInfo, translate TranslateFunc) []Violation {
	sc, ok := spec.SceneByID(ctx.Scene)
	if !ok || img == nil {
		return nil
	}
	scale := ctx.Scale
	if scale <= 0 {
		scale = 1
	}
	dark := ctx.Theme == "dark"
	kit := boardui.Kit{Dark: dark}
	base := kit.Color("background-full")

	anchors := make(map[string]ui.AccessInfo, len(sc.Anchors))
	for _, a := range sc.Anchors {
		role, _ := ParseRole(a.Role)
		wantName := a.NameKey
		if wantName != "" && translate != nil {
			wantName = translate(wantName)
		}
		if node, found := findAnchor(nodes, role, wantName); found {
			anchors[a.ID] = node
		}
	}

	var vs []Violation
	for _, c := range sc.Constraints {
		target, found := anchors[c.Target]
		if !found {
			continue
		}
		switch c.Rule {
		case "rounded_corners":
			vs = append(vs, checkRoundedCorners(c.ID, ctx, img, target.Bounds, scale)...)
		case "interior_color_matches_token":
			if v, failed := evaluateTokenColorConstraint(c, ctx, img, target, scale, kit, base); failed {
				vs = append(vs, v)
			}
		case "no_text_bleed":
			vs = append(vs, evaluateNoTextBleedConstraint(spec.Laws.Pixel, c, ctx, img, target, scale)...)
		}
	}
	return vs
}

func evaluateTokenColorConstraint(c ConstraintSpec, ctx EvalContext, img *image.RGBA, target ui.AccessInfo, scale float32, kit boardui.Kit, base style.Color) (Violation, bool) {
	want := kit.Color(c.Token)
	if want.A < 255 {
		want = want.Over(base)
	}
	wantRGBA := color.RGBA{R: want.R, G: want.G, B: want.B, A: 255}
	got := sampleLeadingInterior(img, target.Bounds, scale)
	diff := maxRGBDiff(wantRGBA, got)
	if diff <= c.ToleranceRGB {
		return Violation{}, false
	}
	rect := target.Bounds
	return Violation{
		SpecID:  c.ID,
		Context: ctx,
		Summary: fmt.Sprintf("Anchor %q interior color rgb(%d,%d,%d) deviates from boardui token %q rgb(%d,%d,%d) by %d > %d",
			c.Target, got.R, got.G, got.B, c.Token, wantRGBA.R, wantRGBA.G, wantRGBA.B, diff, c.ToleranceRGB),
		Details: []string{
			fmt.Sprintf("bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", target.Bounds.X, target.Bounds.Y, target.Bounds.W, target.Bounds.H),
		},
		Hint:      "Bind control background to the semantic boardui color token instead of hardcoded RGB values.",
		Highlight: &rect,
	}, true
}

func evaluateNoTextBleedConstraint(px PixelSpec, c ConstraintSpec, ctx EvalContext, img *image.RGBA, target ui.AccessInfo, scale float32) []Violation {
	if target.Bounds.W < 8 || target.Bounds.H < 16 {
		return nil
	}
	inset := px.TextBleedInsetDIP
	thresh := px.TextBleedRGBThreshold
	var vs []Violation
	if bleedPixels, maxDiff := probeRightInnerEdge(img, target.Bounds, scale, inset, thresh); bleedPixels > 0 {
		rect := target.Bounds
		vs = append(vs, Violation{
			SpecID:  c.ID,
			Context: ctx,
			Summary: fmt.Sprintf("Anchor %q (%s %q) has %d glyph pixels colliding with its right inner edge (maxRGBDiff=%d > %d)",
				c.Target, RoleName(target.Role), target.Name, bleedPixels, maxDiff, thresh),
			Details: []string{
				fmt.Sprintf("bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", target.Bounds.X, target.Bounds.Y, target.Bounds.W, target.Bounds.H),
			},
			Hint:      "Widen the control or provide an explicit width so rendered text never clips against the right inner border.",
			Highlight: &rect,
		})
	}
	if bleedPixels, maxDiff := probeLeftInnerEdge(img, target.Bounds, scale, inset, thresh); bleedPixels > 0 {
		rect := target.Bounds
		vs = append(vs, Violation{
			SpecID:  c.ID,
			Context: ctx,
			Summary: fmt.Sprintf("Anchor %q (%s %q) has %d glyph pixels colliding with its left inner edge (maxRGBDiff=%d > %d)",
				c.Target, RoleName(target.Role), target.Name, bleedPixels, maxDiff, thresh),
			Details: []string{
				fmt.Sprintf("bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", target.Bounds.X, target.Bounds.Y, target.Bounds.W, target.Bounds.H),
			},
			Hint:      "Widen the control or preserve inner horizontal padding so rendered text never clips against the left inner border.",
			Highlight: &rect,
		})
	}
	return vs
}

func sampleLeadingInterior(img *image.RGBA, b ui.Rect, scale float32) color.RGBA {
	rect := img.Bounds()
	x := clampInt(int(math.Round(float64((b.X+4)*scale))), rect.Min.X, rect.Max.X-1)
	y := clampInt(int(math.Round(float64((b.Y+b.H/2)*scale))), rect.Min.Y, rect.Max.Y-1)
	return img.RGBAAt(x, y)
}

// LayoutFrame captures the same visible result throughout a layout switch.
type LayoutFrame struct {
	Image *image.RGBA
	Item  ui.Rect
}

// EvaluateLayoutFrame compares a transition frame to the settled destination.
func EvaluateLayoutFrame(contract InteractionSpec, ctx EvalContext, toolbar ui.Rect, frame, settled LayoutFrame) []Violation {
	vs := checkOutsidePixelDiff(contract.ID, ctx, settled.Image, frame.Image, nil, nil, []ui.Rect{toolbar},
		"layout switch", "Use the measured content width on first paint and keep results at full opacity.")
	if frame.Item != settled.Item {
		vs = append(vs, Violation{
			SpecID: contract.ID, Context: ctx, Highlight: &frame.Item,
			Summary: fmt.Sprintf("Result moved during layout switch: frame=%+v settled=%+v", frame.Item, settled.Item),
		})
	}
	return vs
}

// FastWindowInput holds the before/after frames and semantic snapshots for a
// fast-window (<120ms) stability evaluation.
type FastWindowInput struct {
	Contract     InteractionSpec
	Context      EvalContext
	BeforeImg    *image.RGBA
	AfterImg     *image.RGBA
	BeforeNodes  []ui.AccessInfo
	AfterNodes   []ui.AccessInfo
	AfterTexts   []string
	AllowedRects []ui.Rect
	TargetRole   ui.AccessRole
	TargetName   string
	TargetBounds ui.Rect
}

// EvaluateFastWindowStability checks fast-path (<120ms) anti-flicker,
// zero-bounds-shift, disabled-unchanged, and forbidden-text invariants, and
// attributes any unexpected pixel diff back to the offending semantic control.
func EvaluateFastWindowStability(in FastWindowInput) []Violation {
	var vs []Violation
	vs = append(vs, checkForbiddenTexts(in)...)
	vs = append(vs, checkNodeStability(in)...)
	if in.Contract.ZeroPixelDiffOutside {
		vs = append(vs, checkOutsidePixelFlicker(in)...)
	}
	return vs
}

// EvaluateSlowWindowStability verifies that once a mutation crosses the >=120ms
// visual busy threshold, no controls unmount or shift Bounds.
func EvaluateSlowWindowStability(contract InteractionSpec, ctx EvalContext, beforeNodes, slowNodes []ui.AccessInfo) []Violation {
	if !contract.SlowWindowZeroBoundsShift {
		return nil
	}
	var vs []Violation
	slowMap := indexLeafNodes(slowNodes)
	for _, entry := range indexedLeafList(beforeNodes) {
		before := entry.node
		after, ok := slowMap[entry.key]
		if !ok {
			rect := before.Bounds
			vs = append(vs, Violation{
				SpecID:    contract.ID,
				Context:   ctx,
				Summary:   fmt.Sprintf("Control %s %q unmounted during slow-window (>=%dms)", RoleName(before.Role), before.Name, contract.FastWindowMS),
				Hint:      "Never skip rendering controls under if !busy; keep placeholders mounted during slow busy states.",
				Highlight: &rect,
			})
			continue
		}
		if before.Bounds != after.Bounds {
			rect := after.Bounds
			vs = append(vs, Violation{
				SpecID:  contract.ID,
				Context: ctx,
				Summary: fmt.Sprintf("Control %s %q shifted bounds during slow-window (>=%dms)", RoleName(before.Role), before.Name, contract.FastWindowMS),
				Details: []string{
					fmt.Sprintf("before={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", before.Bounds.X, before.Bounds.Y, before.Bounds.W, before.Bounds.H),
					fmt.Sprintf("after ={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", after.Bounds.X, after.Bounds.Y, after.Bounds.W, after.Bounds.H),
				},
				Hint:      "Keep control geometry fixed when visual busy cues appear after 120ms.",
				Highlight: &rect,
			})
		}
	}
	return vs
}

// EvaluateLocalizedSlowWindowStability enforces that a localized mutation crossing
// the >=120ms threshold does not disable, spin, or repaint unrelated controls
// outside AllowedRects.
func EvaluateLocalizedSlowWindowStability(in FastWindowInput) []Violation {
	vs := EvaluateSlowWindowStability(in.Contract, in.Context, in.BeforeNodes, in.AfterNodes)
	if in.Contract.SlowWindowDisabledUnchanged {
		afterMap := indexLeafNodes(in.AfterNodes)
		for _, entry := range indexedLeafList(in.BeforeNodes) {
			before := entry.node
			after, ok := afterMap[entry.key]
			if !ok {
				continue
			}
			if !isTargetNode(before, in) && before.Disabled != after.Disabled {
				rect := after.Bounds
				vs = append(vs, Violation{
					SpecID:  in.Contract.ID,
					Context: in.Context,
					Summary: fmt.Sprintf("Unrelated control %s %q flipped Disabled (%v -> %v) during slow-window (>=%dms)",
						RoleName(before.Role), before.Name, before.Disabled, after.Disabled, in.Contract.FastWindowMS),
					Hint:      "Scope busy/disabled state to the triggered control; never disable unrelated controls across the page.",
					Highlight: &rect,
				})
			}
		}
	}
	if in.Contract.SlowWindowZeroPixelDiffOutside {
		vs = append(vs, checkOutsidePixelDiff(
			in.Contract.ID,
			in.Context,
			in.BeforeImg,
			in.AfterImg,
			in.BeforeNodes,
			in.AfterNodes,
			in.AllowedRects,
			fmt.Sprintf("slow-window (>=%dms)", in.Contract.FastWindowMS),
			"Scope busy spinners and disabled styling to the triggered control; unrelated controls must not repaint.",
		)...)
	}
	return vs
}

// EvaluateResolvedPixelIsolation verifies that once a localized mutation resolves,
// no pixels outside AllowedRects (the affected row/region) repainted or started a
// cascading refresh spinner.
func EvaluateResolvedPixelIsolation(in FastWindowInput) []Violation {
	if !in.Contract.ResolvedZeroPixelDiffOutside {
		return nil
	}
	return checkOutsidePixelDiff(
		in.Contract.ID,
		in.Context,
		in.BeforeImg,
		in.AfterImg,
		in.BeforeNodes,
		in.AfterNodes,
		in.AllowedRects,
		"resolved frame",
		"Apply localized mutation responses in-place without triggering a whole-page reload or unrelated refresh spinner.",
	)
}

// EvaluateResolvedFrame verifies that the first frame after a mutation resolves
// immediately reflects the expected state with no stale-value gap and no lingering
// forbidden busy text.
func EvaluateResolvedFrame(contract InteractionSpec, ctx EvalContext, resolvedTexts []string, stateApplied bool, stateDesc string) []Violation {
	if !contract.ResolvedImmediateState {
		return nil
	}
	var vs []Violation
	for _, forbidden := range contract.ForbiddenTexts {
		if slices.Contains(resolvedTexts, forbidden) {
			vs = append(vs, Violation{
				SpecID:  contract.ID,
				Context: ctx,
				Summary: fmt.Sprintf("Resolved first frame still shows lingering busy text %q", forbidden),
				Hint:    "Clear l.busy and apply write-back state atomically before rendering the resolved frame.",
			})
		}
	}
	if !stateApplied {
		vs = append(vs, Violation{
			SpecID:  contract.ID,
			Context: ctx,
			Summary: fmt.Sprintf("Resolved first frame did not immediately reflect updated state (%s)", stateDesc),
			Hint:    "Write back the mutation response in-place before clearing l.busy; never wait for a full background reload.",
		})
	}
	return vs
}

func checkForbiddenTexts(in FastWindowInput) []Violation {
	var vs []Violation
	for _, forbidden := range in.Contract.ForbiddenTexts {
		if slices.Contains(in.AfterTexts, forbidden) {
			vs = append(vs, Violation{
				SpecID:  in.Contract.ID,
				Context: in.Context,
				Summary: fmt.Sprintf("Fast-window (<%dms) flashed forbidden busy text %q", in.Contract.FastWindowMS, forbidden),
				Hint:    "Gate transient busy labels behind l.showBusy() (>=120ms), never raw l.busy.",
			})
		}
	}
	return vs
}

func checkNodeStability(in FastWindowInput) []Violation {
	var vs []Violation
	afterMap := indexLeafNodes(in.AfterNodes)
	for _, entry := range indexedLeafList(in.BeforeNodes) {
		before := entry.node
		after, ok := afterMap[entry.key]
		if !ok {
			if in.Contract.ZeroBoundsShift {
				vs = append(vs, Violation{
					SpecID:  in.Contract.ID,
					Context: in.Context,
					Summary: fmt.Sprintf("Control %s %q unmounted during fast-window (<%dms)", RoleName(before.Role), before.Name, in.Contract.FastWindowMS),
					Hint:    "Never skip rendering controls under if !busy; keep them mounted so layout does not jump.",
				})
			}
			continue
		}
		if in.Contract.ZeroBoundsShift && before.Bounds != after.Bounds {
			vs = append(vs, Violation{
				SpecID:  in.Contract.ID,
				Context: in.Context,
				Summary: fmt.Sprintf("Control %s %q shifted bounds during fast-window (<%dms)", RoleName(before.Role), before.Name, in.Contract.FastWindowMS),
				Details: []string{
					fmt.Sprintf("before={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", before.Bounds.X, before.Bounds.Y, before.Bounds.W, before.Bounds.H),
					fmt.Sprintf("after ={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", after.Bounds.X, after.Bounds.Y, after.Bounds.W, after.Bounds.H),
				},
				Hint: "Keep placeholder geometry fixed during busy/loading states.",
			})
		}
		if in.Contract.DisabledUnchanged && !isTargetNode(before, in) && before.Disabled != after.Disabled {
			rect := after.Bounds
			vs = append(vs, Violation{
				SpecID:  in.Contract.ID,
				Context: in.Context,
				Summary: fmt.Sprintf("Unrelated control %s %q flipped Disabled (%v -> %v) during fast-window (<%dms)",
					RoleName(before.Role), before.Name, before.Disabled, after.Disabled, in.Contract.FastWindowMS),
				Hint:      "Do not bind Disabled/Opacity directly to raw l.busy; use l.showBusy() (>=120ms).",
				Highlight: &rect,
			})
		}
	}
	return vs
}

func isTargetNode(node ui.AccessInfo, in FastWindowInput) bool {
	if node.Role != in.TargetRole || node.Name != in.TargetName {
		return false
	}
	if in.TargetBounds.W > 0 && in.TargetBounds.H > 0 {
		return node.Bounds == in.TargetBounds
	}
	return true
}

func checkOutsidePixelFlicker(in FastWindowInput) []Violation {
	return checkOutsidePixelDiff(
		in.Contract.ID,
		in.Context,
		in.BeforeImg,
		in.AfterImg,
		in.BeforeNodes,
		in.AfterNodes,
		in.AllowedRects,
		fmt.Sprintf("fast-window (<%dms)", in.Contract.FastWindowMS),
		"Isolate local mutations so unrelated controls do not repaint or flash disabled during <120ms RPCs.",
	)
}

func checkOutsidePixelDiff(
	specID string,
	ctx EvalContext,
	beforeImg, afterImg *image.RGBA,
	beforeNodes, afterNodes []ui.AccessInfo,
	allowedRects []ui.Rect,
	phase string,
	hint string,
) []Violation {
	if beforeImg == nil || afterImg == nil {
		return nil
	}
	scale := ctx.Scale
	if scale <= 0 {
		scale = 1
	}
	changed, diffBox := diffPixelsOutside(beforeImg, afterImg, allowedRects, scale)
	if changed == 0 {
		return nil
	}
	details := []string{
		fmt.Sprintf("diff_bbox={x:%.1f, y:%.1f, w:%.1f, h:%.1f} (%d changed pixels)", diffBox.X, diffBox.Y, diffBox.W, diffBox.H, changed),
	}
	if blamed, ok := attributeDiffToControl(diffBox, beforeNodes, afterNodes); ok {
		details = append(details, blamed)
	}
	return []Violation{{
		SpecID:    specID,
		Context:   ctx,
		Summary:   fmt.Sprintf("Unexpected pixel flicker outside allowed regions during %s: %d pixels changed", phase, changed),
		Details:   details,
		Hint:      hint,
		Highlight: &diffBox,
	}}
}

func diffPixelsOutside(before, after *image.RGBA, allowed []ui.Rect, scale float32) (int, ui.Rect) {
	b := before.Bounds().Intersect(after.Bounds())
	changed := 0
	minX, minY := b.Max.X, b.Max.Y
	maxX, maxY := b.Min.X, b.Min.Y

	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if pointInAllowed(float32(x)/scale, float32(y)/scale, allowed) {
				continue
			}
			if before.RGBAAt(x, y) != after.RGBAAt(x, y) {
				changed++
				minX = min(minX, x)
				minY = min(minY, y)
				maxX = max(maxX, x)
				maxY = max(maxY, y)
			}
		}
	}
	if changed == 0 {
		return 0, ui.Rect{}
	}
	return changed, ui.Rect{
		X: float32(minX) / scale,
		Y: float32(minY) / scale,
		W: float32(maxX-minX+1) / scale,
		H: float32(maxY-minY+1) / scale,
	}
}

func attributeDiffToControl(diffBox ui.Rect, beforeNodes, afterNodes []ui.AccessInfo) (string, bool) {
	afterMap := indexLeafNodes(afterNodes)
	var best keyedLeaf
	bestArea := float32(0)
	for _, entry := range indexedLeafList(beforeNodes) {
		ox, oy := rectIntersection(diffBox, entry.node.Bounds)
		if ox > 0 && oy > 0 && ox*oy > bestArea {
			bestArea = ox * oy
			best = entry
		}
	}
	if bestArea == 0 {
		return "", false
	}
	after, hasAfter := afterMap[best.key]
	if hasAfter && best.node.Disabled != after.Disabled {
		return fmt.Sprintf("blamed_control: role=%s name=%q (Disabled: %v -> %v)", RoleName(best.node.Role), best.node.Name, best.node.Disabled, after.Disabled), true
	}
	return fmt.Sprintf("blamed_control: role=%s name=%q bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f}",
		RoleName(best.node.Role), best.node.Name, best.node.Bounds.X, best.node.Bounds.Y, best.node.Bounds.W, best.node.Bounds.H), true
}

func pointInAllowed(x, y float32, allowed []ui.Rect) bool {
	for _, r := range allowed {
		if r.Contains(ui.Point{X: x, Y: y}) {
			return true
		}
	}
	return false
}

type keyedLeaf struct {
	key  string
	node ui.AccessInfo
}

func indexedLeafList(nodes []ui.AccessInfo) []keyedLeaf {
	visible := visibleLeafControls(nodes)
	out := make([]keyedLeaf, 0, len(visible))
	seen := make(map[string]int, len(visible))
	for _, n := range visible {
		base := nodeKey(n)
		idx := seen[base]
		seen[base] = idx + 1
		out = append(out, keyedLeaf{
			key:  fmt.Sprintf("%s#%d", base, idx),
			node: n,
		})
	}
	return out
}

func indexLeafNodes(nodes []ui.AccessInfo) map[string]ui.AccessInfo {
	list := indexedLeafList(nodes)
	m := make(map[string]ui.AccessInfo, len(list))
	for _, entry := range list {
		m[entry.key] = entry.node
	}
	return m
}

func nodeKey(n ui.AccessInfo) string {
	return fmt.Sprintf("%d:%s", n.Role, n.Name)
}

func maxRGBDiff(a, b color.RGBA) int {
	dr := absInt(int(a.R) - int(b.R))
	dg := absInt(int(a.G) - int(b.G))
	db := absInt(int(a.B) - int(b.B))
	return max(dr, max(dg, db))
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func clampInt(v, lo, hi int) int {
	return min(max(v, lo), hi)
}

// The outer 2 DIP square at each corner lies outside a 10 DIP arc.
// Compare with the adjacent canvas on the same scanline to avoid theme assumptions.
func checkRoundedCorners(id string, ctx EvalContext, img *image.RGBA, b ui.Rect, scale float32) []Violation {
	px := func(v float32) int { return int(math.Round(float64(v * scale))) }
	size := px(2)
	left, right := px(b.X), px(b.X+b.W)-size
	top, bottom := px(b.Y), px(b.Y+b.H)-size
	var vs []Violation
	for _, corner := range []struct{ x, y, ref int }{
		{left, top, left - size}, {right, top, right + size},
		{left, bottom, left - size}, {right, bottom, right + size},
	} {
		delta := 0
		for dy := range size {
			y := corner.y + dy
			canvas := img.RGBAAt(corner.ref, y)
			for dx := range size {
				delta = max(delta, maxRGBDiff(img.RGBAAt(corner.x+dx, y), canvas))
			}
		}
		if delta > 2 {
			box := ui.Rect{X: float32(corner.x) / scale, Y: float32(corner.y) / scale, W: 2, H: 2}
			vs = append(vs, Violation{SpecID: id, Context: ctx,
				Summary: fmt.Sprintf("corner at (%.1f, %.1f) differs from canvas by %d RGB levels", box.X, box.Y, delta), Highlight: &box})
		}
	}
	return vs
}
