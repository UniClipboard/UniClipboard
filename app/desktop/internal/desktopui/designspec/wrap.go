package designspec

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/ui"
)

const (
	wrapSameLineCenterYTolDIP = 4.0
	wrapLeadingRowGapDIP      = 24.0
	wrapTrailingGapDIP        = 8.0
)

type controlRun struct {
	controls     []ui.AccessInfo
	leadingTexts []ui.AccessInfo
}

// checkPrematureWrap detects horizontal control clusters (such as trailing
// shortcut chips + "+" in a SettingsRow) that wrap a sibling control onto a
// second line even though the first line has ample unused horizontal room.
func checkPrematureWrap(g GeometrySpec, ctx EvalContext, nodes []ui.AccessInfo, overlays []indexedOverlay) []Violation {
	if !g.PrematureWrapEnabled {
		return nil
	}
	runs := collectControlRuns(nodes, overlays)
	var vs []Violation
	for _, run := range runs {
		if v, ok := evaluatePrematureWrapRun(g, ctx, run); ok {
			vs = append(vs, v)
		}
	}
	return vs
}

func collectControlRuns(nodes []ui.AccessInfo, overlays []indexedOverlay) []controlRun {
	var runs []controlRun
	var curControls []ui.AccessInfo
	var curTexts []ui.AccessInfo
	curScope := -1

	flush := func() {
		if len(curControls) >= 2 {
			runs = append(runs, controlRun{
				controls:     append([]ui.AccessInfo(nil), curControls...),
				leadingTexts: append([]ui.AccessInfo(nil), curTexts...),
			})
		}
		curControls = curControls[:0]
	}

	for i, n := range nodes {
		if n.Offscreen || n.Bounds.W <= 1 || n.Bounds.H <= 1 {
			continue
		}
		scope := overlayScope(indexedLeaf{idx: i, node: n}, overlays)
		if scope != curScope {
			flush()
			curTexts = curTexts[:0]
			curScope = scope
		}
		if IsLeafInteractive(n.Role) {
			curControls = append(curControls, n)
			continue
		}
		if n.Role == ui.RoleText {
			if len(curControls) > 0 && rectContainsRect(curControls[len(curControls)-1].Bounds, n.Bounds, 1.0) {
				continue
			}
			if len(curControls) > 0 {
				flush()
				curTexts = curTexts[:0]
			}
			curTexts = append(curTexts, n)
			continue
		}
		if isWrapRunBoundary(n.Role) {
			flush()
			curTexts = curTexts[:0]
		}
	}
	flush()
	return runs
}

func isWrapRunBoundary(r ui.AccessRole) bool {
	switch r {
	case ui.RoleHeading,
		ui.RoleGroup,
		ui.RoleRegion,
		ui.RoleToolbar,
		ui.RoleNavigation,
		ui.RoleList,
		ui.RoleTable,
		ui.RoleDialog,
		ui.RoleAlertDialog,
		ui.RoleMenu,
		ui.RolePopup,
		ui.RoleTooltip:
		return true
	default:
		return false
	}
}

func evaluatePrematureWrapRun(g GeometrySpec, ctx EvalContext, run controlRun) (Violation, bool) {
	first := run.controls[0]
	line1Top := first.Bounds.Y
	line1Bottom := first.Bounds.Y + first.Bounds.H
	line1Left := first.Bounds.X
	line1Right := first.Bounds.X + first.Bounds.W
	line1CenterY := first.Bounds.Y + first.Bounds.H/2
	line1Count := 1

	wrapIdx := -1
	for i := 1; i < len(run.controls); i++ {
		b := run.controls[i].Bounds
		cy := b.Y + b.H/2
		if float32(math.Abs(float64(cy-line1CenterY))) <= wrapSameLineCenterYTolDIP && b.X >= line1Right-1.0 {
			line1Top = min(line1Top, b.Y)
			line1Bottom = max(line1Bottom, b.Y+b.H)
			line1Right = max(line1Right, b.X+b.W)
			line1Count++
			continue
		}
		wrapIdx = i
		break
	}
	if wrapIdx < 0 {
		return Violation{}, false
	}

	wrapped := run.controls[wrapIdx]
	wb := wrapped.Bounds
	vGap := wb.Y - line1Bottom
	if vGap < -1.0 || vGap > g.PrematureWrapMaxLineGapDIP {
		return Violation{}, false
	}
	if wb.X > line1Right-1.0 || wb.X < line1Left-wrapSameLineCenterYTolDIP {
		return Violation{}, false
	}

	clusterBottom := wb.Y + wb.H
	trailing, trailingIdx, hasTrailing := findTrailingStraddler(run.controls[wrapIdx+1:], line1Top, line1Right, line1CenterY, clusterBottom)
	leadingRight, hasLeading := findLeadingLabelRight(run.leadingTexts, line1Left, line1Top, clusterBottom)

	// Require structural evidence that this is a horizontal control cluster
	// (not an intentional vertical button stack).
	if line1Count < 2 && !hasTrailing && !hasLeading {
		return Violation{}, false
	}

	clusterEnd := len(run.controls)
	if hasTrailing {
		clusterEnd = wrapIdx + 1 + trailingIdx
	}
	cluster := run.controls[:clusterEnd]
	totalSingleLineWidth := singleLineClusterWidth(cluster)
	clusterRightEdge := maxControlRight(cluster)
	if hasTrailing {
		clusterRightEdge = trailing.Bounds.X - wrapTrailingGapDIP
	}

	var rightSlack float32
	if hasTrailing {
		rightSlack = max(0, trailing.Bounds.X-line1Right-wrapTrailingGapDIP)
	}
	fitsSingleLine := false
	var singleLineSpare float32
	if hasLeading {
		availableRowWidth := clusterRightEdge - leadingRight - wrapLeadingRowGapDIP
		singleLineSpare = availableRowWidth - totalSingleLineWidth
		fitsSingleLine = singleLineSpare >= g.PrematureWrapMinSpareMarginDIP
	}
	fitsOwnLine1 := rightSlack >= wb.W+g.PrematureWrapMinSpareMarginDIP
	if !fitsSingleLine && !fitsOwnLine1 {
		return Violation{}, false
	}

	spareWidth := max(singleLineSpare, rightSlack)
	needWidth := wb.W + g.PrematureWrapMinSpareMarginDIP
	rect := wb
	return Violation{
		SpecID:  "SPEC-GEO-PREMATURE-WRAP",
		Context: ctx,
		Summary: fmt.Sprintf("Control %s %q wrapped prematurely onto a second line despite %.1f dip spare horizontal space (needs %.1f dip)",
			RoleName(wrapped.Role), wrapped.Name, spareWidth, needWidth),
		Details: []string{
			fmt.Sprintf("line1  : count=%d x=[%.1f..%.1f] y=[%.1f..%.1f]", line1Count, line1Left, line1Right, line1Top, line1Bottom),
			fmt.Sprintf("wrapped: role=%s name=%q bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f} vGap=%.1f",
				RoleName(wrapped.Role), wrapped.Name, wb.X, wb.Y, wb.W, wb.H, vGap),
			fmt.Sprintf("cluster: items=%d singleLineW=%.1f singleLineSpare=%.1f rightSlack=%.1f (minMargin=%.1f)",
				len(cluster), totalSingleLineWidth, singleLineSpare, rightSlack, g.PrematureWrapMinSpareMarginDIP),
		},
		Hint:      "Avoid nested Wrap() rows sized to exact max-content width (where float32 rounding triggers spurious line breaks); keep sibling controls flat or give the wrap container room to fit on one line.",
		Highlight: &rect,
	}, true
}

func singleLineClusterWidth(controls []ui.AccessInfo) float32 {
	if len(controls) == 0 {
		return 0
	}
	var sum float32
	for _, c := range controls {
		sum += c.Bounds.W
	}
	const minChipGapDIP = 6.0
	return sum + minChipGapDIP*float32(len(controls)-1)
}

func maxControlRight(controls []ui.AccessInfo) float32 {
	var right float32
	for _, c := range controls {
		if r := c.Bounds.X + c.Bounds.W; r > right {
			right = r
		}
	}
	return right
}

func findTrailingStraddler(rest []ui.AccessInfo, line1Top, line1Right, line1CenterY, clusterBottom float32) (ui.AccessInfo, int, bool) {
	for i, n := range rest {
		b := n.Bounds
		if b.X < line1Right-1.0 {
			continue
		}
		if b.Y+b.H <= line1Top || b.Y >= clusterBottom {
			continue
		}
		cy := b.Y + b.H/2
		if cy > line1CenterY+1.0 {
			return n, i, true
		}
	}
	return ui.AccessInfo{}, -1, false
}

func findLeadingLabelRight(texts []ui.AccessInfo, line1Left, line1Top, clusterBottom float32) (float32, bool) {
	var maxRight float32
	found := false
	for _, t := range texts {
		b := t.Bounds
		right := b.X + b.W
		if right >= line1Left {
			continue
		}
		if b.Y+b.H <= line1Top-wrapSameLineCenterYTolDIP || b.Y >= clusterBottom+wrapSameLineCenterYTolDIP {
			continue
		}
		if !found || right > maxRight {
			maxRight = right
			found = true
		}
	}
	return maxRight, found
}
