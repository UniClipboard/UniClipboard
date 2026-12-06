package designspec

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"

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
	for i, n := range nodes {
		if n.Offscreen || n.Name == "" || !spec.TextBleedRoles[n.Role] {
			continue
		}
		// Skip borderless compact inline links (<24dip), partially scrolled items,
		// and background controls occluded by an open overlay popup/dialog.
		if n.Bounds.W < 40 || n.Bounds.H < 24 || n.Bounds.Y < 0 || n.Bounds.Y+n.Bounds.H > maxH {
			continue
		}
		if isOccludedByLaterOverlay(i, n.Bounds, overlays) {
			continue
		}
		if bleedPixels, maxDiff := probeRightInnerEdge(img, n.Bounds, scale, inset, thresh); bleedPixels > 0 {
			vs = append(vs, Violation{
				SpecID:  "SPEC-PIX-TEXT-BLEED",
				Context: ctx,
				Summary: fmt.Sprintf("Control %s %q has %d glyph pixels colliding with its right inner edge (maxRGBDiff=%d > %d)",
					RoleName(n.Role), n.Name, bleedPixels, maxDiff, thresh),
				Details: []string{
					fmt.Sprintf("bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", n.Bounds.X, n.Bounds.Y, n.Bounds.W, n.Bounds.H),
				},
				Hint: "Text is clipped or pressed against the control border. Widen the control, enable ellipsis with padding, or shorten the localized label.",
			})
		}
	}
	return vs
}

func probeRightInnerEdge(img *image.RGBA, b ui.Rect, scale, insetDIP float32, threshold int) (int, int) {
	rect := img.Bounds()
	// Sample background from a safe top-interior pixel (just below top border).
	bgX := clampInt(int(math.Round(float64((b.X+b.W/2)*scale))), rect.Min.X, rect.Max.X-1)
	bgY := clampInt(int(math.Round(float64((b.Y+2.5)*scale))), rect.Min.Y, rect.Max.Y-1)
	bg := img.RGBAAt(bgX, bgY)

	// Probe a 1px vertical line just inside the right border along the vertical
	// center band [0.42h..0.58h], which stays strictly inside full-pill corners.
	probeX := clampInt(int(math.Round(float64((b.X+b.W-insetDIP-1.5)*scale))), rect.Min.X, rect.Max.X-1)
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

// EvaluateContrast checks WCAG 2.1 luminance contrast between background and
// peak foreground glyph pixels on enabled labeled controls to catch dark-mode
// or hardcoded-color legibility drift.
func EvaluateContrast(spec *CompiledSpec, ctx EvalContext, img *image.RGBA, nodes []ui.AccessInfo) []Violation {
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
		if n.Offscreen || n.Disabled || n.Name == "" || !spec.ContrastRoles[n.Role] {
			continue
		}
		if n.Bounds.W < 36 || n.Bounds.H < 20 || n.Bounds.Y < 0 || n.Bounds.Y+n.Bounds.H > maxH {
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
			SpecID:  "SPEC-PIX-CONTRAST",
			Context: ctx,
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

func isOccludedByLaterOverlay(idx int, b ui.Rect, overlays []indexedOverlay) bool {
	cx := b.X + b.W/2
	cy := b.Y + b.H/2
	for _, ov := range overlays {
		if ov.idx > idx && ov.bounds.Contains(cx, cy) {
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
		if c.Rule != "interior_color_matches_token" {
			continue
		}
		target, found := anchors[c.Target]
		if !found {
			continue
		}
		want := kit.Color(c.Token)
		if want.A < 255 {
			want = want.Over(base)
		}
		wantRGBA := color.RGBA{R: want.R, G: want.G, B: want.B, A: 255}
		got := sampleLeadingInterior(img, target.Bounds, scale)
		diff := maxRGBDiff(wantRGBA, got)
		if diff <= c.ToleranceRGB {
			continue
		}
		rect := target.Bounds
		vs = append(vs, Violation{
			SpecID:  c.ID,
			Context: ctx,
			Summary: fmt.Sprintf("Anchor %q interior color rgb(%d,%d,%d) deviates from boardui token %q rgb(%d,%d,%d) by %d > %d",
				c.Target, got.R, got.G, got.B, c.Token, wantRGBA.R, wantRGBA.G, wantRGBA.B, diff, c.ToleranceRGB),
			Details: []string{
				fmt.Sprintf("bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", target.Bounds.X, target.Bounds.Y, target.Bounds.W, target.Bounds.H),
			},
			Hint:      "Bind control background to the semantic boardui color token instead of hardcoded RGB values.",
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
	TargetRole   ui.Role
	TargetName   string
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
	for _, before := range visibleLeafControls(beforeNodes) {
		after, ok := slowMap[nodeKey(before)]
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
	for _, before := range visibleLeafControls(in.BeforeNodes) {
		key := nodeKey(before)
		after, ok := afterMap[key]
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
		isTarget := before.Role == in.TargetRole && before.Name == in.TargetName
		if in.Contract.DisabledUnchanged && !isTarget && before.Disabled != after.Disabled {
			vs = append(vs, Violation{
				SpecID:  in.Contract.ID,
				Context: in.Context,
				Summary: fmt.Sprintf("Unrelated control %s %q flipped Disabled (%v -> %v) during fast-window (<%dms)",
					RoleName(before.Role), before.Name, before.Disabled, after.Disabled, in.Contract.FastWindowMS),
				Hint: "Do not bind Disabled/Opacity directly to raw l.busy; use l.showBusy() (>=120ms).",
			})
		}
	}
	return vs
}

func checkOutsidePixelFlicker(in FastWindowInput) []Violation {
	if in.BeforeImg == nil || in.AfterImg == nil {
		return nil
	}
	scale := in.Context.Scale
	if scale <= 0 {
		scale = 1
	}
	changed, diffBox := diffPixelsOutside(in.BeforeImg, in.AfterImg, in.AllowedRects, scale)
	if changed == 0 {
		return nil
	}
	details := []string{
		fmt.Sprintf("diff_bbox={x:%.1f, y:%.1f, w:%.1f, h:%.1f} (%d changed pixels)", diffBox.X, diffBox.Y, diffBox.W, diffBox.H, changed),
	}
	if blamed, ok := attributeDiffToControl(diffBox, in.BeforeNodes, in.AfterNodes); ok {
		details = append(details, blamed)
	}
	return []Violation{{
		SpecID:  in.Contract.ID,
		Context: in.Context,
		Summary: fmt.Sprintf("Unexpected pixel flicker outside allowed regions during fast-window (<%dms): %d pixels changed", in.Contract.FastWindowMS, changed),
		Details: details,
		Hint:    "Isolate local mutations so unrelated controls do not repaint or flash disabled during <120ms RPCs.",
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
	var best ui.AccessInfo
	bestArea := float32(0)
	for _, n := range visibleLeafControls(beforeNodes) {
		ox, oy := rectIntersection(diffBox, n.Bounds)
		if ox > 0 && oy > 0 && ox*oy > bestArea {
			bestArea = ox * oy
			best = n
		}
	}
	if bestArea == 0 {
		return "", false
	}
	after, hasAfter := afterMap[nodeKey(best)]
	if hasAfter && best.Disabled != after.Disabled {
		return fmt.Sprintf("blamed_control: role=%s name=%q (Disabled: %v -> %v)", RoleName(best.Role), best.Name, best.Disabled, after.Disabled), true
	}
	return fmt.Sprintf("blamed_control: role=%s name=%q bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f}",
		RoleName(best.Role), best.Name, best.Bounds.X, best.Bounds.Y, best.Bounds.W, best.Bounds.H), true
}

func pointInAllowed(x, y float32, allowed []ui.Rect) bool {
	for _, r := range allowed {
		if r.Contains(x, y) {
			return true
		}
	}
	return false
}

func indexLeafNodes(nodes []ui.AccessInfo) map[string]ui.AccessInfo {
	m := make(map[string]ui.AccessInfo, len(nodes))
	for _, n := range visibleLeafControls(nodes) {
		key := nodeKey(n)
		if _, exists := m[key]; !exists {
			m[key] = n
		}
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
