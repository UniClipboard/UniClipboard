package designspec

import (
	"fmt"
	"image"
	"math"
	"slices"

	"github.com/egoist/mygo/ui"
)

// HoverStabilityInput holds the idle, hovered, and unhovered frames and
// semantic snapshots for a pointer-hover layout-shift and pixel-isolation check.
type HoverStabilityInput struct {
	SpecID                string
	HoverLaws             HoverSpec
	Context               EvalContext
	Target                ui.AccessInfo
	IdleImg               *image.RGBA
	HoverImg              *image.RGBA
	RestoredImg           *image.RGBA
	IdleNodes             []ui.AccessInfo
	HoverNodes            []ui.AccessInfo
	RestoredNodes         []ui.AccessInfo
	AllowedRects          []ui.Rect
	CheckPixelIsolation   bool
	RequireHoverOverlay   bool
	ExpectedOverlayRole   ui.AccessRole
	RequireUnhoverRestore bool
}

// EvaluateHoverStability enforces zero hover-induced layout shift across all
// non-overlay controls, landmarks, and text nodes, verifies pixel-level change
// isolation outside the hovered target and any floating overlay, and confirms
// full restoration after unhover.
func EvaluateHoverStability(in HoverStabilityInput) []Violation {
	specID := in.SpecID
	if specID == "" {
		specID = "SPEC-HOVER-LAYOUT-SHIFT"
	}
	tol := in.HoverLaws.LayoutShiftTolDIP

	newOverlays := findNewHoverOverlays(in.IdleNodes, in.HoverNodes)

	var vs []Violation
	if in.RequireHoverOverlay {
		vs = append(vs, checkHoverOverlayPresence(specID, in, newOverlays)...)
	}
	vs = append(vs, checkHoverLayoutShift(specID, in.Context, in.Target, in.IdleNodes, in.HoverNodes, newOverlays, tol, "hover")...)
	if in.CheckPixelIsolation {
		vs = append(vs, checkHoverPixelDrift(specID, in, newOverlays)...)
	}
	if in.RequireUnhoverRestore {
		vs = append(vs, checkHoverRestore(specID, in, tol)...)
	}
	return vs
}

func findNewHoverOverlays(idleNodes, hoverNodes []ui.AccessInfo) []indexedOverlay {
	idleKeys := make(map[string]int)
	for _, n := range idleNodes {
		if n.Offscreen || n.Bounds.W <= 1 || n.Bounds.H <= 1 || !IsOverlayContainer(n.Role) {
			continue
		}
		idleKeys[nodeKey(n)]++
	}
	var out []indexedOverlay
	for i, n := range hoverNodes {
		if n.Offscreen || n.Bounds.W <= 1 || n.Bounds.H <= 1 || !IsOverlayContainer(n.Role) {
			continue
		}
		key := nodeKey(n)
		if idleKeys[key] > 0 {
			idleKeys[key]--
			continue
		}
		out = append(out, indexedOverlay{idx: i, bounds: n.Bounds})
	}
	return out
}

func checkHoverOverlayPresence(specID string, in HoverStabilityInput, newOverlays []indexedOverlay) []Violation {
	var matched *ui.AccessInfo
	for _, ov := range newOverlays {
		node := in.HoverNodes[ov.idx]
		if in.ExpectedOverlayRole == 0 || node.Role == in.ExpectedOverlayRole {
			matched = &node
			break
		}
	}
	if matched == nil {
		wantRole := "overlay"
		if in.ExpectedOverlayRole != 0 {
			wantRole = RoleName(in.ExpectedOverlayRole)
		}
		targetRect := in.Target.Bounds
		return []Violation{{
			SpecID:  specID,
			Context: in.Context,
			Summary: fmt.Sprintf("Hovering %s %q did not show expected floating %s overlay",
				RoleName(in.Target.Role), in.Target.Name, wantRole),
			Details: []string{
				fmt.Sprintf("target: role=%s name=%q bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f}",
					RoleName(in.Target.Role), in.Target.Name, targetRect.X, targetRect.Y, targetRect.W, targetRect.H),
			},
			Hint:      "Render hover details in a floating ui.Overlay with Role(ui.RoleTooltip) attached to the target; do not delete hover feedback to silence layout-shift checks.",
			Highlight: &targetRect,
		}}
	}

	vp := ui.Rect{X: 0, Y: 0, W: float32(in.Context.Viewport.Width), H: float32(in.Context.Viewport.Height)}
	if vp.W > 0 && vp.H > 0 && !rectContainsRect(vp, matched.Bounds, 1.0) {
		r := matched.Bounds
		return []Violation{{
			SpecID:  specID,
			Context: in.Context,
			Summary: fmt.Sprintf("Hover %s overlay %q overflows viewport [0..%.0f, 0..%.0f]",
				RoleName(matched.Role), matched.Name, vp.W, vp.H),
			Details: []string{
				fmt.Sprintf("overlay: bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", r.X, r.Y, r.W, r.H),
			},
			Hint:      "Use AttachTo with AttachEdgeMargin and MaxWidthPercent so floating hover tooltips clamp inside the viewport even on narrow windows.",
			Highlight: &r,
		}}
	}
	return nil
}

type layoutShiftRecord struct {
	before ui.AccessInfo
	after  ui.AccessInfo
	mag    float32
}

func checkHoverLayoutShift(
	specID string,
	ctx EvalContext,
	target ui.AccessInfo,
	beforeNodes []ui.AccessInfo,
	afterNodes []ui.AccessInfo,
	overlays []indexedOverlay,
	tol float32,
	phase string,
) []Violation {
	beforeGroups := groupLayoutNodes(beforeNodes, nil)
	afterGroups := groupLayoutNodes(afterNodes, overlays)

	var vs []Violation
	var shifts []layoutShiftRecord

	for key, beforeList := range beforeGroups {
		afterList := afterGroups[key]
		for i, before := range beforeList {
			if i >= len(afterList) {
				if IsLeafInteractive(before.Role) || before.Role == ui.RoleRegion || before.Role == ui.RoleHeading {
					r := before.Bounds
					vs = append(vs, Violation{
						SpecID:  specID,
						Context: ctx,
						Summary: fmt.Sprintf("Node %s %q unmounted during %s of %s %q",
							RoleName(before.Role), before.Name, phase, RoleName(target.Role), target.Name),
						Details: []string{
							fmt.Sprintf("before={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", r.X, r.Y, r.W, r.H),
						},
						Hint:      "Never unmount layout controls or landmarks during pointer hover or unhover.",
						Highlight: &r,
					})
				}
				continue
			}
			after := afterList[i]
			dx := absFloat32(after.Bounds.X - before.Bounds.X)
			dy := absFloat32(after.Bounds.Y - before.Bounds.Y)
			dw := absFloat32(after.Bounds.W - before.Bounds.W)
			dh := absFloat32(after.Bounds.H - before.Bounds.H)
			if dx > tol || dy > tol || dw > tol || dh > tol {
				shifts = append(shifts, layoutShiftRecord{
					before: before,
					after:  after,
					mag:    dx + dy + dw + dh,
				})
			}
		}
	}

	sortLayoutShiftRecords(shifts)
	return append(vs, formatLayoutShiftViolations(specID, ctx, target, shifts, tol, phase)...)
}

func sortLayoutShiftRecords(shifts []layoutShiftRecord) {
	slices.SortFunc(shifts, func(a, b layoutShiftRecord) int {
		if pa, pb := layoutShiftPriority(a.before.Role), layoutShiftPriority(b.before.Role); pa != pb {
			return pa - pb
		}
		if a.mag != b.mag {
			if a.mag > b.mag {
				return -1
			}
			return 1
		}
		if a.before.Bounds.Y != b.before.Bounds.Y {
			if a.before.Bounds.Y < b.before.Bounds.Y {
				return -1
			}
			return 1
		}
		return 0
	})
}

func formatLayoutShiftViolations(
	specID string,
	ctx EvalContext,
	target ui.AccessInfo,
	shifts []layoutShiftRecord,
	tol float32,
	phase string,
) []Violation {
	const maxReportedShifts = 6
	reported := min(len(shifts), maxReportedShifts)
	vs := make([]Violation, 0, reported)
	for i := range reported {
		s := shifts[i]
		r := s.after.Bounds
		details := []string{
			fmt.Sprintf("target: role=%s name=%q bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f}",
				RoleName(target.Role), target.Name, target.Bounds.X, target.Bounds.Y, target.Bounds.W, target.Bounds.H),
			fmt.Sprintf("before={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", s.before.Bounds.X, s.before.Bounds.Y, s.before.Bounds.W, s.before.Bounds.H),
			fmt.Sprintf("after ={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", s.after.Bounds.X, s.after.Bounds.Y, s.after.Bounds.W, s.after.Bounds.H),
		}
		if i == reported-1 && len(shifts) > maxReportedShifts {
			details = append(details, fmt.Sprintf("... and %d more shifted nodes in this frame", len(shifts)-maxReportedShifts))
		}
		vs = append(vs, Violation{
			SpecID:  specID,
			Context: ctx,
			Summary: fmt.Sprintf("Layout shift on %s of %s %q: %s %q moved/resized (Δx=%+.1f, Δy=%+.1f, Δw=%+.1f, Δh=%+.1f dip > %.1f)",
				phase, RoleName(target.Role), target.Name, RoleName(s.before.Role), s.before.Name,
				s.after.Bounds.X-s.before.Bounds.X, s.after.Bounds.Y-s.before.Bounds.Y,
				s.after.Bounds.W-s.before.Bounds.W, s.after.Bounds.H-s.before.Bounds.H, tol),
			Details:   details,
			Hint:      "Never insert inline hover tips or detail blocks into normal layout flow; render hover feedback in a floating ui.Overlay (RoleTooltip) or inside a fixed pre-allocated slot.",
			Highlight: &r,
		})
	}
	return vs
}

func groupLayoutNodes(nodes []ui.AccessInfo, overlays []indexedOverlay) map[string][]ui.AccessInfo {
	groups := make(map[string][]ui.AccessInfo, len(nodes))
	for i, n := range nodes {
		if n.Offscreen || n.Bounds.W <= 1 || n.Bounds.H <= 1 || !IsLayoutTrackedRole(n.Role) {
			continue
		}
		if isInsideAnyOverlay(i, n.Bounds, overlays) {
			continue
		}
		key := nodeKey(n)
		groups[key] = append(groups[key], n)
	}
	return groups
}

func isInsideAnyOverlay(idx int, b ui.Rect, overlays []indexedOverlay) bool {
	cx := b.X + b.W/2
	cy := b.Y + b.H/2
	for _, ov := range overlays {
		if idx >= ov.idx && ov.bounds.Contains(ui.Point{X: cx, Y: cy}) {
			return true
		}
	}
	return false
}

func layoutShiftPriority(r ui.AccessRole) int {
	switch {
	case r == ui.RoleRegion || r == ui.RoleToolbar:
		return 0
	case IsLeafInteractive(r):
		return 1
	case r == ui.RoleHeading:
		return 2
	default:
		return 3
	}
}

func checkHoverPixelDrift(specID string, in HoverStabilityInput, newOverlays []indexedOverlay) []Violation {
	if in.IdleImg == nil || in.HoverImg == nil {
		return nil
	}
	scale := in.Context.Scale
	if scale <= 0 {
		scale = 1
	}
	allowed := make([]ui.Rect, 0, len(in.AllowedRects)+len(newOverlays)+1)
	if in.Target.Bounds.W > 0 && in.Target.Bounds.H > 0 {
		allowed = append(allowed, expandRect(in.Target.Bounds, in.HoverLaws.TargetHaloDIP))
	}
	for _, ov := range newOverlays {
		allowed = append(allowed, expandRect(ov.bounds, in.HoverLaws.OverlayShadowHaloDIP))
	}
	allowed = append(allowed, in.AllowedRects...)

	totalChanged, clusters := clusterDiffPixelsOutside(in.IdleImg, in.HoverImg, allowed, scale)
	if totalChanged == 0 {
		return nil
	}
	details := make([]string, 0, len(clusters)*2+1)
	details = append(details, fmt.Sprintf("target: role=%s name=%q bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f}",
		RoleName(in.Target.Role), in.Target.Name, in.Target.Bounds.X, in.Target.Bounds.Y, in.Target.Bounds.W, in.Target.Bounds.H))
	highlights := make([]ui.Rect, 0, len(clusters))
	for idx, cl := range clusters {
		highlights = append(highlights, cl.bbox)
		if idx >= 5 {
			continue
		}
		details = append(details, fmt.Sprintf("cluster#%d: bbox={x:%.1f, y:%.1f, w:%.1f, h:%.1f} (%d px)",
			idx+1, cl.bbox.X, cl.bbox.Y, cl.bbox.W, cl.bbox.H, cl.pixels))
		if blamed, ok := attributeDiffToLayoutNode(cl.bbox, in.IdleNodes, in.HoverNodes); ok {
			details = append(details, "  "+blamed)
		}
	}
	return []Violation{{
		SpecID:         specID,
		Context:        in.Context,
		Summary:        fmt.Sprintf("Unexpected pixel drift outside target/overlay during hover of %s %q: %d pixels changed across %d cluster(s)", RoleName(in.Target.Role), in.Target.Name, totalChanged, len(clusters)),
		Details:        details,
		Hint:           "Hover feedback must stay inside the hovered control or a floating ui.Overlay (RoleTooltip); surrounding layout and downstream sections must have strictly 0 pixel drift.",
		DiffHighlights: highlights,
	}}
}

func checkHoverRestore(specID string, in HoverStabilityInput, tol float32) []Violation {
	var vs []Violation
	if len(in.RestoredNodes) > 0 {
		vs = append(vs, checkHoverLayoutShift(specID, in.Context, in.Target, in.IdleNodes, in.RestoredNodes, nil, tol, "unhover")...)
	}
	if in.IdleImg == nil || in.RestoredImg == nil {
		return vs
	}
	scale := in.Context.Scale
	if scale <= 0 {
		scale = 1
	}
	totalChanged, clusters := clusterDiffPixelsOutside(in.IdleImg, in.RestoredImg, nil, scale)
	if totalChanged <= in.HoverLaws.MaxUnhoverDiffPixels {
		return vs
	}
	details := make([]string, 0, len(clusters)+1)
	highlights := make([]ui.Rect, 0, len(clusters))
	for idx, cl := range clusters {
		highlights = append(highlights, cl.bbox)
		if idx >= 5 {
			continue
		}
		details = append(details, fmt.Sprintf("cluster#%d: bbox={x:%.1f, y:%.1f, w:%.1f, h:%.1f} (%d px)",
			idx+1, cl.bbox.X, cl.bbox.Y, cl.bbox.W, cl.bbox.H, cl.pixels))
	}
	vs = append(vs, Violation{
		SpecID:         specID,
		Context:        in.Context,
		Summary:        fmt.Sprintf("Unhovering %s %q did not restore idle pixels: %d residual changed pixels across %d cluster(s)", RoleName(in.Target.Role), in.Target.Name, totalChanged, len(clusters)),
		Details:        details,
		Hint:           "Dismiss hover tooltips and highlights cleanly when the pointer leaves so the viewport returns to the exact idle frame.",
		DiffHighlights: highlights,
	})
	return vs
}

func attributeDiffToLayoutNode(diffBox ui.Rect, beforeNodes, afterNodes []ui.AccessInfo) (string, bool) {
	if blamed, ok := attributeDiffToControl(diffBox, beforeNodes, afterNodes); ok {
		return blamed, true
	}
	var best ui.AccessInfo
	bestArea := float32(0)
	for _, n := range beforeNodes {
		if n.Offscreen || n.Bounds.W <= 1 || n.Bounds.H <= 1 || !IsLayoutTrackedRole(n.Role) {
			continue
		}
		ox, oy := rectIntersection(diffBox, n.Bounds)
		if ox > 0 && oy > 0 && ox*oy > bestArea {
			bestArea = ox * oy
			best = n
		}
	}
	if bestArea == 0 {
		return "", false
	}
	return fmt.Sprintf("blamed_node: role=%s name=%q bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f}",
		RoleName(best.Role), best.Name, best.Bounds.X, best.Bounds.Y, best.Bounds.W, best.Bounds.H), true
}

func expandRect(r ui.Rect, pad float32) ui.Rect {
	if pad <= 0 {
		return r
	}
	return ui.Rect{
		X: r.X - pad,
		Y: r.Y - pad,
		W: r.W + 2*pad,
		H: r.H + 2*pad,
	}
}

func absFloat32(v float32) float32 {
	return float32(math.Abs(float64(v)))
}
