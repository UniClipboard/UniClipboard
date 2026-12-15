package designspec

import (
	"fmt"
	"math"
	"slices"

	"github.com/egoist/mygo/ui"
)

// TranslateFunc maps a Chinese source key to the active locale's text.
type TranslateFunc func(source string) string

type indexedLeaf struct {
	idx  int
	node ui.AccessInfo
}

type indexedOverlay struct {
	idx    int
	bounds ui.Rect
}

// EvaluateGeometry runs all compiled geometric and scene-anchor invariants on
// a flat mygo AccessAll() snapshot.
func EvaluateGeometry(spec *CompiledSpec, ctx EvalContext, nodes []ui.AccessInfo, translate TranslateFunc) []Violation {
	var vs []Violation
	indexed := visibleIndexedLeaves(nodes)
	leaves := make([]ui.AccessInfo, len(indexed))
	for i, item := range indexed {
		leaves[i] = item.node
	}
	overlays := visibleOverlays(nodes)
	scrolls := visibleScrollAreas(nodes)
	sc, hasScene := spec.SceneByID(ctx.Scene)
	allowVerticalFold := hasScene && sc.VerticalScroll

	geom := spec.Laws.Geometry
	if hasScene && sc.MinHitHeightDIP > 0 {
		geom.MinHitHeightDIP = sc.MinHitHeightDIP
	}

	vs = append(vs, checkWorkspaceEdges(geom, ctx, nodes, translate)...)
	vs = append(vs, checkViewportContainment(geom, ctx, leaves, scrolls, allowVerticalFold)...)
	vs = append(vs, checkToolbarContainment(geom, ctx, nodes, indexed, overlays)...)
	vs = append(vs, checkHitTargets(geom, ctx, leaves)...)
	vs = append(vs, checkInputWidths(spec, ctx, leaves)...)
	vs = append(vs, checkControlHeights(spec, ctx, leaves)...)
	vs = append(vs, checkSiblingOverlap(geom, ctx, indexed, overlays, allowVerticalFold)...)
	vs = append(vs, checkPrematureWrap(geom, ctx, nodes, overlays)...)

	if hasScene {
		vs = append(vs, checkSceneContract(sc, ctx, nodes, leaves, translate)...)
	}
	return vs
}

func visibleLeafControls(nodes []ui.AccessInfo) []ui.AccessInfo {
	out := make([]ui.AccessInfo, 0, len(nodes))
	for _, n := range nodes {
		if n.Offscreen || n.Bounds.W <= 1 || n.Bounds.H <= 1 {
			continue
		}
		if IsLeafInteractive(n.Role) {
			out = append(out, n)
		}
	}
	return out
}

func visibleIndexedLeaves(nodes []ui.AccessInfo) []indexedLeaf {
	out := make([]indexedLeaf, 0, len(nodes))
	for i, n := range nodes {
		if n.Offscreen || n.Bounds.W <= 1 || n.Bounds.H <= 1 {
			continue
		}
		if IsLeafInteractive(n.Role) {
			out = append(out, indexedLeaf{idx: i, node: n})
		}
	}
	return out
}

func visibleOverlays(nodes []ui.AccessInfo) []indexedOverlay {
	var overlays []indexedOverlay
	for i, n := range nodes {
		if n.Offscreen || n.Bounds.W <= 1 || n.Bounds.H <= 1 {
			continue
		}
		if IsOverlayContainer(n.Role) {
			overlays = append(overlays, indexedOverlay{idx: i, bounds: n.Bounds})
		}
	}
	return overlays
}

func visibleScrollAreas(nodes []ui.AccessInfo) []ui.Rect {
	var scrolls []ui.Rect
	for _, n := range nodes {
		if n.Offscreen || n.Bounds.W <= 1 || n.Bounds.H <= 1 {
			continue
		}
		if n.Role == ui.RoleScroll {
			scrolls = append(scrolls, n.Bounds)
		}
	}
	return scrolls
}

func insideScrollHorizontally(b ui.Rect, scrolls []ui.Rect, tol float32) bool {
	for _, s := range scrolls {
		if b.X >= s.X-tol && b.X+b.W <= s.X+s.W+tol && b.Y < s.Y+s.H+tol && b.Y+b.H > s.Y-tol {
			return true
		}
	}
	return false
}

func checkViewportContainment(g GeometrySpec, ctx EvalContext, leaves []ui.AccessInfo, scrolls []ui.Rect, allowVerticalFold bool) []Violation {
	var vs []Violation
	maxW := float32(ctx.Viewport.Width)
	maxH := float32(ctx.Viewport.Height)
	tol := g.ViewportToleranceDIP

	for _, n := range leaves {
		b := n.Bounds
		right := b.X + b.W
		bottom := b.Y + b.H
		horizOK := b.X >= -tol && right <= maxW+tol
		vertOK := b.Y >= -tol && bottom <= maxH+tol
		if !vertOK && horizOK {
			partialFold := b.Y < maxH+tol && bottom > -tol
			if (allowVerticalFold && partialFold) || insideScrollHorizontally(b, scrolls, tol) {
				vertOK = true
			}
		}
		if horizOK && vertOK {
			continue
		}
		rect := b
		vs = append(vs, Violation{
			SpecID:  "SPEC-GEO-VIEWPORT",
			Context: ctx,
			Summary: fmt.Sprintf("Control %s %q overflows viewport [0..%.0f, 0..%.0f]", RoleName(n.Role), n.Name, maxW, maxH),
			Details: []string{
				fmt.Sprintf("bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f} (right=%.1f, bottom=%.1f)", b.X, b.Y, b.W, b.H, right, bottom),
			},
			Hint:      "Allow flex shrink, wrap the row, or constrain text width/ellipsis so the control stays inside the viewport.",
			Highlight: &rect,
		})
	}
	return vs
}

func checkToolbarContainment(g GeometrySpec, ctx EvalContext, nodes []ui.AccessInfo, leaves []indexedLeaf, overlays []indexedOverlay) []Violation {
	var vs []Violation
	tol := g.ContainerToleranceDIP
	for i, tb := range nodes {
		if tb.Offscreen || tb.Role != ui.RoleToolbar || tb.Bounds.W <= 1 || tb.Bounds.H <= 1 {
			continue
		}
		tbScope := overlayScope(indexedLeaf{idx: i, node: tb}, overlays)
		for _, leaf := range leaves {
			if leaf.idx <= i || overlayScope(leaf, overlays) != tbScope {
				continue
			}
			// Match leaf controls rendered in the same horizontal band as the toolbar.
			b := leaf.node.Bounds
			if b.Y+b.H <= tb.Bounds.Y-tol || b.Y >= tb.Bounds.Y+tb.Bounds.H+tol {
				continue
			}
			if rectContainsRect(tb.Bounds, b, tol) {
				continue
			}
			vs = append(vs, Violation{
				SpecID:  "SPEC-GEO-CONTAINER-CONTAINMENT",
				Context: ctx,
				Summary: fmt.Sprintf("Control %s %q overflows its toolbar container %q", RoleName(leaf.node.Role), leaf.node.Name, tb.Name),
				Details: []string{
					fmt.Sprintf("container: bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", tb.Bounds.X, tb.Bounds.Y, tb.Bounds.W, tb.Bounds.H),
					fmt.Sprintf("control  : bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", b.X, b.Y, b.W, b.H),
				},
				Hint: "Do not clamp container Width smaller than its children without enabling child flex shrink/ellipsis; children must stay inside the toolbar background.",
			})
		}
	}
	return vs
}

func checkHitTargets(g GeometrySpec, ctx EvalContext, leaves []ui.AccessInfo) []Violation {
	var vs []Violation
	for _, n := range leaves {
		if n.Bounds.W+0.5 >= g.MinHitWidthDIP && n.Bounds.H+0.5 >= g.MinHitHeightDIP {
			continue
		}
		vs = append(vs, Violation{
			SpecID:  "SPEC-GEO-HIT-TARGET",
			Context: ctx,
			Summary: fmt.Sprintf("Control %s %q is smaller than minimum hit target %.0fx%.0f dip", RoleName(n.Role), n.Name, g.MinHitWidthDIP, g.MinHitHeightDIP),
			Details: []string{
				fmt.Sprintf("bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", n.Bounds.X, n.Bounds.Y, n.Bounds.W, n.Bounds.H),
			},
			Hint: "Ensure the control uses a standard boardui size token or keeps minimum clickable dimensions.",
		})
	}
	return vs
}

func checkInputWidths(spec *CompiledSpec, ctx EvalContext, leaves []ui.AccessInfo) []Violation {
	minW := spec.Laws.Geometry.MinInputWidthDIP
	if minW <= 0 || len(spec.MinInputWidthRoles) == 0 {
		return nil
	}
	var vs []Violation
	for _, n := range leaves {
		if !spec.MinInputWidthRoles[n.Role] {
			continue
		}
		if n.Bounds.W+0.5 >= minW {
			continue
		}
		rect := n.Bounds
		vs = append(vs, Violation{
			SpecID:  "SPEC-GEO-INPUT-WIDTH",
			Context: ctx,
			Summary: fmt.Sprintf("Control %s %q width %.1f dip is narrower than minimum usable input width %.0f dip",
				RoleName(n.Role), n.Name, n.Bounds.W, minW),
			Details: []string{
				fmt.Sprintf("bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", n.Bounds.X, n.Bounds.Y, n.Bounds.W, n.Bounds.H),
			},
			Hint:      "Give text inputs an explicit usable width or minimum width (e.g. inside SettingsRow) so flex siblings with Grow(1) never collapse them into an unreadable sliver.",
			Highlight: &rect,
		})
	}
	return vs
}

func checkControlHeights(spec *CompiledSpec, ctx EvalContext, leaves []ui.AccessInfo) []Violation {
	if len(spec.ControlHeightRoles) == 0 || len(spec.Laws.Geometry.AllowedControlHeightsDIP) == 0 {
		return nil
	}
	tol := spec.Laws.Geometry.ControlHeightToleranceDIP
	allowed := spec.Laws.Geometry.AllowedControlHeightsDIP
	var vs []Violation
	for _, n := range leaves {
		if !spec.ControlHeightRoles[n.Role] || n.Multiline {
			continue
		}
		if heightMatchesAllowed(n.Bounds.H, allowed, tol) {
			continue
		}
		rect := n.Bounds
		vs = append(vs, Violation{
			SpecID:  "SPEC-GEO-CONTROL-HEIGHT",
			Context: ctx,
			Summary: fmt.Sprintf("Control %s %q height %.1f dip is not in allowed boardui height tokens %v (±%.1f)",
				RoleName(n.Role), n.Name, n.Bounds.H, allowed, tol),
			Details: []string{
				fmt.Sprintf("bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", n.Bounds.X, n.Bounds.Y, n.Bounds.W, n.Bounds.H),
			},
			Hint:      "Use standard boardui control height tokens so single-line inputs/selects do not stretch or squish.",
			Highlight: &rect,
		})
	}
	return vs
}

func heightMatchesAllowed(h float32, allowed []float32, tol float32) bool {
	for _, target := range allowed {
		if float32(math.Abs(float64(h-target))) <= tol {
			return true
		}
	}
	return false
}

func checkSiblingOverlap(g GeometrySpec, ctx EvalContext, leaves []indexedLeaf, overlays []indexedOverlay, allowVerticalFold bool) []Violation {
	var vs []Violation
	tol := g.OverlapToleranceDIP

	for i := range leaves {
		for j := i + 1; j < len(leaves); j++ {
			a, b := leaves[i].node, leaves[j].node
			if overlayScope(leaves[i], overlays) != overlayScope(leaves[j], overlays) {
				continue
			}
			if rectContainsRect(a.Bounds, b.Bounds, tol) || rectContainsRect(b.Bounds, a.Bounds, tol) {
				continue
			}
			if allowVerticalFold && isScrolledRowUnderFooter(a.Bounds, b.Bounds, float32(ctx.Viewport.Width), float32(ctx.Viewport.Height)) {
				continue
			}
			ox, oy := rectIntersection(a.Bounds, b.Bounds)
			if ox <= tol || oy <= tol {
				continue
			}
			vs = append(vs, Violation{
				SpecID:  "SPEC-GEO-OVERLAP",
				Context: ctx,
				Summary: fmt.Sprintf("Sibling controls overlap by %.1f x %.1f dip", ox, oy),
				Details: []string{
					fmt.Sprintf("A: role=%s name=%q bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", RoleName(a.Role), a.Name, a.Bounds.X, a.Bounds.Y, a.Bounds.W, a.Bounds.H),
					fmt.Sprintf("B: role=%s name=%q bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", RoleName(b.Role), b.Name, b.Bounds.X, b.Bounds.Y, b.Bounds.W, b.Bounds.H),
				},
				Hint: "Row or toolbar overflowed (often under expanded locale text). Enable flex wrapping, ellipsis truncation, or adjust spacing.",
			})
		}
	}
	return vs
}

func isScrolledRowUnderFooter(a, b ui.Rect, vpW, vpH float32) bool {
	// A full-width scrollable list row partially clipped at the bottom footer bar
	// is rendered behind the footer, not colliding with a sibling in the same row.
	rowIsA := a.W >= vpW*0.8 && b.W < vpW*0.5 && b.Y >= vpH-36
	rowIsB := b.W >= vpW*0.8 && a.W < vpW*0.5 && a.Y >= vpH-36
	return rowIsA || rowIsB
}

func checkSceneContract(sc SceneSpec, ctx EvalContext, nodes, leaves []ui.AccessInfo, translate TranslateFunc) []Violation {
	var vs []Violation
	if len(leaves) < sc.MinInteractiveControls {
		vs = append(vs, Violation{
			SpecID:  "SPEC-ANCHOR-MISSING",
			Context: ctx,
			Summary: fmt.Sprintf("Scene %q rendered only %d interactive controls (minimum required: %d)", sc.ID, len(leaves), sc.MinInteractiveControls),
			Hint:    "Do not strip accessible roles/names or unmount required controls.",
		})
	}
	resolved := make(map[string]ui.AccessInfo, len(sc.Anchors))
	for _, a := range sc.Anchors {
		role, _ := ParseRole(a.Role)
		wantName := a.NameKey
		if wantName != "" && translate != nil {
			wantName = translate(wantName)
		}
		node, ok := findAnchor(nodes, role, wantName)
		if !ok {
			vs = append(vs, Violation{
				SpecID:  "SPEC-ANCHOR-MISSING",
				Context: ctx,
				Summary: fmt.Sprintf("Required scene anchor %q (role=%s name=%q) not found", a.ID, a.Role, wantName),
				Hint:    "Keep required semantic controls mounted with their expected Role and localized accessible Name.",
			})
			continue
		}
		resolved[a.ID] = node
	}
	for _, c := range sc.Constraints {
		vs = append(vs, evaluateConstraint(c, ctx, resolved)...)
	}
	return vs
}

func evaluateConstraint(c ConstraintSpec, ctx EvalContext, anchors map[string]ui.AccessInfo) []Violation {
	switch c.Rule {
	case "align_center_y":
		return checkAlignCenterY(c, ctx, anchors)
	case "horizontal_order":
		return checkHorizontalOrder(c, ctx, anchors)
	default:
		return nil
	}
}

func checkAlignCenterY(c ConstraintSpec, ctx EvalContext, anchors map[string]ui.AccessInfo) []Violation {
	if len(c.Targets) < 2 {
		return nil
	}
	first, ok := anchors[c.Targets[0]]
	if !ok {
		return nil
	}
	baseCY := first.Bounds.Y + first.Bounds.H/2
	var vs []Violation
	for _, id := range c.Targets[1:] {
		other, ok := anchors[id]
		if !ok {
			continue
		}
		cy := other.Bounds.Y + other.Bounds.H/2
		if delta := float32(math.Abs(float64(cy - baseCY))); delta > c.ToleranceDIP {
			vs = append(vs, Violation{
				SpecID:  c.ID,
				Context: ctx,
				Summary: fmt.Sprintf("Anchors %q and %q vertical center misaligned by %.1f dip (max %.1f)", c.Targets[0], id, delta, c.ToleranceDIP),
				Hint:    "Align sibling controls vertically using cross-axis center alignment.",
			})
		}
	}
	return vs
}

func checkHorizontalOrder(c ConstraintSpec, ctx EvalContext, anchors map[string]ui.AccessInfo) []Violation {
	left, okL := anchors[c.Left]
	right, okR := anchors[c.Right]
	if !okL || !okR {
		return nil
	}
	gap := right.Bounds.X - (left.Bounds.X + left.Bounds.W)
	if gap+c.ToleranceDIP >= c.MinGapDIP {
		return nil
	}
	return []Violation{{
		SpecID:  c.ID,
		Context: ctx,
		Summary: fmt.Sprintf("Anchor %q must sit right of %q with gap >= %.1f dip (actual %.1f dip)", c.Right, c.Left, c.MinGapDIP, gap),
		Hint:    "Preserve horizontal ordering and spacing between adjacent controls.",
	}}
}

func findAnchor(nodes []ui.AccessInfo, role ui.AccessRole, name string) (ui.AccessInfo, bool) {
	for _, n := range nodes {
		if n.Offscreen || n.Role != role {
			continue
		}
		if name == "" || n.Name == name {
			return n, true
		}
	}
	return ui.AccessInfo{}, false
}

func overlayScope(leaf indexedLeaf, overlays []indexedOverlay) int {
	cx := leaf.node.Bounds.X + leaf.node.Bounds.W/2
	cy := leaf.node.Bounds.Y + leaf.node.Bounds.H/2
	for i, ov := range slices.Backward(overlays) {
		if leaf.idx > ov.idx && ov.bounds.Contains(ui.Point{X: cx, Y: cy}) {
			return i + 1
		}
	}
	return 0
}

func rectContainsRect(outer, inner ui.Rect, tol float32) bool {
	return inner.X >= outer.X-tol &&
		inner.Y >= outer.Y-tol &&
		inner.X+inner.W <= outer.X+outer.W+tol &&
		inner.Y+inner.H <= outer.Y+outer.H+tol
}

func rectIntersection(a, b ui.Rect) (float32, float32) {
	left := max(a.X, b.X)
	top := max(a.Y, b.Y)
	right := min(a.X+a.W, b.X+b.W)
	bottom := min(a.Y+a.H, b.Y+b.H)
	return right - left, bottom - top
}

var workspaceEdges = map[string]struct{ pane, card string }{
	"devices:local":   {"设备详情", "本机"},
	"plugins:market":  {"插件市场", "官方推荐"},
	"plugins:preview": {"智能预览", "智能预览"},
}

func checkWorkspaceEdges(g GeometrySpec, ctx EvalContext, nodes []ui.AccessInfo, tr TranslateFunc) []Violation {
	keys, ok := workspaceEdges[ctx.Scene]
	if !ok {
		return nil
	}
	var pane, card ui.Rect
	for _, n := range nodes {
		if n.Role == ui.RoleRegion && n.Name == tr(keys.pane) {
			pane = n.Bounds
		}
		if n.Role == ui.RoleGroup && n.Name == tr(keys.card) {
			card = n.Bounds
		}
	}
	v := Violation{SpecID: "SPEC-GEO-WORKSPACE-EDGES", Context: ctx, Highlight: &card, Hint: "Use the shared centered workspace column."}
	if pane.W <= 0 || card.W <= 0 {
		v.Summary = fmt.Sprintf("missing workspace anchors: %s %+v, %s %+v", keys.pane, pane, keys.card, card)
		return []Violation{v}
	}
	inset := g.WorkspaceInsetDIP
	left, right := card.X-pane.X, pane.X+pane.W-card.X-card.W
	if math.Round(float64(left*ctx.Scale)) == math.Round(float64(inset*ctx.Scale)) && math.Round(float64(right*ctx.Scale)) == math.Round(float64(inset*ctx.Scale)) {
		return nil
	}
	v.Summary = fmt.Sprintf("workspace margins %.2f / %.2f DIP, expected %.2f DIP on both sides", left, right, inset)
	return []Violation{v}
}
