package designspec

import (
	"fmt"
	"image"

	"github.com/egoist/mygo/ui"
)

// EvaluateSelectReclickPixels checks the area actually covered by the listbox.
// A hidden list must not pass just because the two closed frames are identical.
func EvaluateSelectReclickPixels(contract PopupInteractionSpec, ctx EvalContext, bounds ui.Rect, before, opened, closed *image.RGBA) []Violation {
	painted := countChangedPixelsInRect(before, opened, bounds, ctx.Scale)
	remaining := countChangedPixelsInRect(before, closed, bounds, ctx.Scale)
	if painted > 0 && remaining == 0 {
		return nil
	}
	return []Violation{{
		SpecID: contract.ID, Context: ctx, Highlight: &bounds,
		Summary: fmt.Sprintf("listbox changed %d pixels on open and left %d changed pixels after the second click", painted, remaining),
		Hint:    "Open the list on the first click and restore all covered pixels on the second click.",
	}}
}

// PopupScrollStabilityInput holds the baseline, opened, post-scroll, and
// optional post-rebuild frames and accessibility snapshots for a
// pointer-anchored popup / context-menu stability evaluation.
type PopupScrollStabilityInput struct {
	Contract            PopupInteractionSpec
	Laws                PopupStabilitySpec
	Context             EvalContext
	AnchorPoint         ui.Point
	BaselineImg         *image.RGBA
	OpenedImg           *image.RGBA
	OpenedNodes         []ui.AccessInfo
	AfterScrollImg      *image.RGBA
	AfterScrollNodes    []ui.AccessInfo
	AllowedScrollRects  []ui.Rect
	AfterRebuildImg     *image.RGBA
	AfterRebuildNodes   []ui.AccessInfo
	AllowedRebuildRects []ui.Rect
}

// EvaluatePopupScrollStability enforces that a pointer-anchored popup/context
// menu opens visibly near its anchor, dismisses cleanly when its container
// scrolls (leaving zero rogue pixels outside the scrolled container), and never
// teleports to the window origin (0, 0) on scroll or view rebuild.
func EvaluatePopupScrollStability(in PopupScrollStabilityInput) []Violation {
	role, ok := ParseRole(in.Contract.PopupRole)
	if !ok {
		role = ui.RoleMenu
	}
	thresh := in.Laws.OriginTeleportThresholdDIP
	if thresh <= 0 {
		thresh = 16.0
	}

	var vs []Violation
	openedPopup, hasOpened := findPopupNode(in.OpenedNodes, role)
	if !hasOpened {
		vs = append(vs, Violation{
			SpecID:  "SPEC-POPUP-OPEN-MISSING",
			Context: in.Context,
			Summary: fmt.Sprintf("Contract %s: expected %s overlay after opening at (%.1f, %.1f)", in.Contract.ID, RoleName(role), in.AnchorPoint.X, in.AnchorPoint.Y),
			Hint:    "Ensure right-click or context-menu trigger mounts a RoleMenu overlay before evaluating scroll/rebuild stability.",
		})
		return vs
	}

	vs = append(vs, checkOpenedPopupValidity(in, role, openedPopup, thresh)...)
	vs = append(vs, checkPopupAfterScroll(in, role, thresh)...)
	vs = append(vs, checkPopupAfterRebuild(in, role, openedPopup, thresh)...)
	return vs
}

func checkOpenedPopupValidity(in PopupScrollStabilityInput, role ui.AccessRole, opened ui.AccessInfo, thresh float32) []Violation {
	var vs []Violation
	if isOriginTeleported(opened.Bounds, in.AnchorPoint, thresh) {
		b := opened.Bounds
		vs = append(vs, Violation{
			SpecID:    "SPEC-POPUP-ORIGIN-TELEPORT",
			Context:   in.Context,
			Summary:   fmt.Sprintf("Contract %s: %s opened at window origin (%.1f, %.1f) instead of anchor (%.1f, %.1f)", in.Contract.ID, RoleName(role), b.X, b.Y, in.AnchorPoint.X, in.AnchorPoint.Y),
			Details:   []string{fmt.Sprintf("popup bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f}, anchor=(%.1f, %.1f)", b.X, b.Y, b.W, b.H, in.AnchorPoint.X, in.AnchorPoint.Y)},
			Hint:      "Preserve the pointer anchor coordinate when mounting ContextMenuBase instead of letting a fresh popup default to (0, 0).",
			Highlight: &b,
		})
	}
	if in.BaselineImg != nil && in.OpenedImg != nil {
		if changed := countChangedPixelsInRect(in.BaselineImg, in.OpenedImg, opened.Bounds, in.Context.Scale); changed == 0 {
			b := opened.Bounds
			vs = append(vs, Violation{
				SpecID:    "SPEC-PIX-POPUP-NOT-PAINTED",
				Context:   in.Context,
				Summary:   fmt.Sprintf("Contract %s: %s reported bounds {%.1f, %.1f, %.1f, %.1f} but 0 pixels changed from baseline", in.Contract.ID, RoleName(role), b.X, b.Y, b.W, b.H),
				Hint:      "Ensure the popup surface visibly paints over the baseline frame before testing scroll dismissal.",
				Highlight: &b,
			})
		}
	}
	return vs
}

func checkPopupAfterScroll(in PopupScrollStabilityInput, role ui.AccessRole, thresh float32) []Violation {
	var vs []Violation
	if afterPopup, stillOpen := findPopupNode(in.AfterScrollNodes, role); stillOpen {
		b := afterPopup.Bounds
		if in.Contract.ForbidOriginTeleport && isOriginTeleported(b, in.AnchorPoint, thresh) {
			vs = append(vs, Violation{
				SpecID:  "SPEC-POPUP-ORIGIN-TELEPORT",
				Context: in.Context,
				Summary: fmt.Sprintf("Contract %s: %s teleported to window origin (%.1f, %.1f) after scroll (anchor was %.1f, %.1f)", in.Contract.ID, RoleName(role), b.X, b.Y, in.AnchorPoint.X, in.AnchorPoint.Y),
				Details: []string{
					fmt.Sprintf("rogue popup bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", b.X, b.Y, b.W, b.H),
					fmt.Sprintf("original anchor=(%.1f, %.1f), origin_threshold=%.1f dip", in.AnchorPoint.X, in.AnchorPoint.Y, thresh),
				},
				Hint:      "Close the context menu when its scrollable container scrolls or remounts so ui.ContextMenuBase never re-opens at zeroed (0, 0) coordinates.",
				Highlight: &b,
			})
		} else if in.Contract.DismissOnScroll {
			vs = append(vs, Violation{
				SpecID:    "SPEC-POPUP-SCROLL-STALE",
				Context:   in.Context,
				Summary:   fmt.Sprintf("Contract %s: %s remained open at (%.1f, %.1f) after container scroll", in.Contract.ID, RoleName(role), b.X, b.Y),
				Details:   []string{fmt.Sprintf("stale popup bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", b.X, b.Y, b.W, b.H)},
				Hint:      "Dismiss open list/grid context menus as soon as the container scroll offset changes.",
				Highlight: &b,
			})
		}
	}

	if in.Contract.ZeroPixelDiffOutside && in.BaselineImg != nil && in.AfterScrollImg != nil {
		changed, diffBox := diffPixelsOutside(in.BaselineImg, in.AfterScrollImg, in.AllowedScrollRects, in.Context.Scale)
		if changed > in.Laws.MaxOutsideDiffPixels {
			details := []string{
				fmt.Sprintf("outside_diff_pixels=%d (max allowed=%d) diff_box={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", changed, in.Laws.MaxOutsideDiffPixels, diffBox.X, diffBox.Y, diffBox.W, diffBox.H),
			}
			if attr, ok := attributeDiffToControl(diffBox, in.OpenedNodes, in.AfterScrollNodes); ok {
				details = append(details, "attributed_control="+attr)
			}
			vs = append(vs, Violation{
				SpecID:    "SPEC-PIX-POPUP-SCROLL-LEAK",
				Context:   in.Context,
				Summary:   fmt.Sprintf("Contract %s: %d rogue pixels changed outside scrolled container after scroll (diff at x=%.1f, y=%.1f)", in.Contract.ID, changed, diffBox.X, diffBox.Y),
				Details:   details,
				Hint:      "Dismiss the context menu on scroll/remount so no teleported menu or drop-shadow pixels paint over window chrome or sidebar.",
				Highlight: &diffBox,
			})
		}
	}
	return vs
}

func checkPopupAfterRebuild(in PopupScrollStabilityInput, role ui.AccessRole, opened ui.AccessInfo, thresh float32) []Violation {
	if !in.Contract.TestRebuildStability || (in.AfterRebuildImg == nil && len(in.AfterRebuildNodes) == 0) {
		return nil
	}
	var vs []Violation
	if afterPopup, stillOpen := findPopupNode(in.AfterRebuildNodes, role); stillOpen {
		b := afterPopup.Bounds
		if in.Contract.ForbidOriginTeleport && isOriginTeleported(b, in.AnchorPoint, thresh) {
			vs = append(vs, Violation{
				SpecID:  "SPEC-POPUP-REBUILD-TELEPORT",
				Context: in.Context,
				Summary: fmt.Sprintf("Contract %s: %s teleported to window origin (%.1f, %.1f) after view rebuild", in.Contract.ID, RoleName(role), b.X, b.Y),
				Details: []string{
					fmt.Sprintf("before rebuild={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", opened.Bounds.X, opened.Bounds.Y, opened.Bounds.W, opened.Bounds.H),
					fmt.Sprintf("after rebuild={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", b.X, b.Y, b.W, b.H),
				},
				Hint:      "Never mount a fresh ui.ContextMenuBase with open=true (which resets its anchor to 0,0); dismiss or preserve anchor across view rebuilds.",
				Highlight: &b,
			})
		} else if absFloat32(b.X-opened.Bounds.X) > 2.0 || absFloat32(b.Y-opened.Bounds.Y) > 2.0 {
			vs = append(vs, Violation{
				SpecID:  "SPEC-POPUP-REBUILD-TELEPORT",
				Context: in.Context,
				Summary: fmt.Sprintf("Contract %s: %s jumped from (%.1f, %.1f) to (%.1f, %.1f) after view rebuild", in.Contract.ID, RoleName(role), opened.Bounds.X, opened.Bounds.Y, b.X, b.Y),
				Details: []string{
					fmt.Sprintf("Δx=%+.1f dip, Δy=%+.1f dip", b.X-opened.Bounds.X, b.Y-opened.Bounds.Y),
				},
				Hint:      "Dismiss or preserve popup anchor coordinates cleanly when the parent view rebuilds.",
				Highlight: &b,
			})
		}
		return vs
	}

	if in.Contract.ZeroPixelDiffOutside && in.BaselineImg != nil && in.AfterRebuildImg != nil {
		changed, diffBox := diffPixelsOutside(in.BaselineImg, in.AfterRebuildImg, in.AllowedRebuildRects, in.Context.Scale)
		if changed > in.Laws.MaxOutsideDiffPixels {
			vs = append(vs, Violation{
				SpecID:    "SPEC-PIX-POPUP-REBUILD-LEAK",
				Context:   in.Context,
				Summary:   fmt.Sprintf("Contract %s: %d stale popup pixels remained after rebuild dismissal (diff at x=%.1f, y=%.1f)", in.Contract.ID, changed, diffBox.X, diffBox.Y),
				Details:   []string{fmt.Sprintf("diff_box={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", diffBox.X, diffBox.Y, diffBox.W, diffBox.H)},
				Hint:      "Ensure dismissing the context menu on rebuild clears all overlay and shadow pixels back to baseline.",
				Highlight: &diffBox,
			})
		}
	}
	return vs
}

func findPopupNode(nodes []ui.AccessInfo, role ui.AccessRole) (ui.AccessInfo, bool) {
	for _, n := range nodes {
		if n.Offscreen || n.Bounds.W <= 1 || n.Bounds.H <= 1 {
			continue
		}
		if n.Role == role {
			return n, true
		}
	}
	return ui.AccessInfo{}, false
}

func isOriginTeleported(bounds ui.Rect, anchor ui.Point, thresh float32) bool {
	if anchor.X <= thresh*2 && anchor.Y <= thresh*2 {
		return false
	}
	return bounds.X <= thresh && bounds.Y <= thresh
}

func countChangedPixelsInRect(before, after *image.RGBA, r ui.Rect, scale float32) int {
	if scale <= 0 {
		scale = 1
	}
	b := before.Bounds().Intersect(after.Bounds())
	x0 := clampInt(int(r.X*scale), b.Min.X, b.Max.X)
	y0 := clampInt(int(r.Y*scale), b.Min.Y, b.Max.Y)
	x1 := clampInt(int((r.X+r.W)*scale), b.Min.X, b.Max.X)
	y1 := clampInt(int((r.Y+r.H)*scale), b.Min.Y, b.Max.Y)
	changed := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if before.RGBAAt(x, y) != after.RGBAAt(x, y) {
				changed++
			}
		}
	}
	return changed
}
