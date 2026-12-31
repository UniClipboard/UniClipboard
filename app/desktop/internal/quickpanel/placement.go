package quickpanel

import (
	"math"

	panelmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/panel"
)

const (
	PositionCenter = panelmodel.PositionCenter
	PositionCursor = panelmodel.PositionCursor
	PositionCaret  = panelmodel.PositionCaret
)

// NormalizePosition returns a supported placement mode, defaulting to center.
func NormalizePosition(mode string) string {
	switch mode {
	case PositionCursor, PositionCaret:
		return mode
	default:
		return PositionCenter
	}
}

// Point is an integer 2D coordinate.
type Point struct {
	X, Y int
}

// Rect is an integer rectangle with origin (X, Y) and non-negative size.
type Rect struct {
	X, Y, Width, Height int
}

// Display mirrors a screen display in mygo's unified DIP space.
type Display struct {
	ID          int64
	Bounds      Rect
	WorkArea    Rect
	ScaleFactor float64
	Primary     bool
}

// PhysicalMonitor records a monitor's Win32 physical pixel bounds keyed by HMONITOR.
type PhysicalMonitor struct {
	ID     int64
	Bounds Rect
}

// AnchorKind classifies the captured placement anchor.
type AnchorKind uint8

const (
	AnchorNone AnchorKind = iota
	// AnchorCaret is an exact text insertion caret rectangle.
	AnchorCaret
	// AnchorInputControl is a compact single-line input box (e.g. search/address bar)
	// used when an exact caret range is unavailable.
	AnchorInputControl
)

// PlacementAnchor is ephemeral screen geometry captured before the Quick Panel
// takes foreground focus. Logical geometry is already in mygo's screen
// coordinates. Never log or persist it.
type PlacementAnchor struct {
	HasCursor bool
	Cursor    Point
	Logical   bool
	HasWindow bool
	Window    Rect
	Kind      AnchorKind
	Rect      Rect
	Monitors  []PhysicalMonitor
}

// PositionResolver is optionally implemented by platforms that capture native
// cursor, window, and caret geometry before showing the Quick Panel.
type PositionResolver interface {
	CapturePlacement(mode string, target Target) (PlacementAnchor, bool)
}

const (
	placementMarginDIP = 8
	cursorOffsetXDIP   = 8
	cursorOffsetYDIP   = 10
	caretGapYDIP       = 6
)

// PlacementResult holds the resolved Quick Panel top-left position in mygo's
// unified DIP space and whether the panel was flipped above its cursor/caret anchor.
type PlacementResult struct {
	X, Y        int
	AboveAnchor bool
}

// ResolvePlacement computes the Quick Panel's top-left corner in mygo's unified
// DIP space for the requested mode.
func ResolvePlacement(mode string, panelW, panelH int, anchor PlacementAnchor, displays []Display) (x, y int, ok bool) {
	res, ok := ResolvePlacementResult(mode, panelW, panelH, anchor, displays)
	return res.X, res.Y, ok
}

// ResolvePlacementResult computes the Quick Panel's position and whether it was
// placed above its cursor/caret anchor due to limited space below.
func ResolvePlacementResult(mode string, panelW, panelH int, anchor PlacementAnchor, displays []Display) (PlacementResult, bool) {
	if len(displays) == 0 || panelW <= 0 || panelH <= 0 {
		return PlacementResult{}, false
	}
	switch NormalizePosition(mode) {
	case PositionCaret:
		if (anchor.Kind == AnchorCaret || anchor.Kind == AnchorInputControl) && anchor.Rect.Height > 0 {
			if r, disp, matched := placementRectToDIP(anchor, displays); matched {
				x, y, above := placeAtCaret(r, panelW, panelH, effectiveWorkArea(disp))
				return PlacementResult{X: x, Y: y, AboveAnchor: above}, true
			}
		}
		return resolveCursorPlacement(panelW, panelH, anchor, displays)
	case PositionCursor:
		return resolveCursorPlacement(panelW, panelH, anchor, displays)
	default:
		return resolveCenterPlacement(panelW, panelH, anchor, displays)
	}
}

func resolveCenterPlacement(panelW, panelH int, anchor PlacementAnchor, displays []Display) (PlacementResult, bool) {
	disp, ok := selectCenterDisplay(anchor, displays)
	if !ok {
		return PlacementResult{}, false
	}
	work := effectiveWorkArea(disp)
	x := work.X + (work.Width-panelW)/2
	y := work.Y + (work.Height-panelH)/2
	x, y = clampToWorkArea(x, y, panelW, panelH, work, placementMarginDIP)
	return PlacementResult{X: x, Y: y}, true
}

func resolveCursorPlacement(panelW, panelH int, anchor PlacementAnchor, displays []Display) (PlacementResult, bool) {
	if anchor.HasCursor {
		if pt, disp, ok := cursorPointToDIP(anchor, displays); ok {
			x, y, above := placeAtCursor(pt, panelW, panelH, effectiveWorkArea(disp))
			return PlacementResult{X: x, Y: y, AboveAnchor: above}, true
		}
	}
	return resolveCenterPlacement(panelW, panelH, anchor, displays)
}

func placementRectToDIP(anchor PlacementAnchor, displays []Display) (Rect, Display, bool) {
	if !anchor.Logical {
		return PhysicalRectToDIP(anchor.Rect, anchor.Monitors, displays)
	}
	// Reject an off-screen anchor instead of snapping it to a nearby display.
	r := anchor.Rect
	display, ok := displayContainingPoint(Point{X: r.X, Y: r.Y}, displays)
	return r, display, ok
}

func cursorPointToDIP(anchor PlacementAnchor, displays []Display) (Point, Display, bool) {
	if anchor.Logical {
		if disp, ok := logicalPointDisplay(anchor.Cursor, displays); ok {
			return anchor.Cursor, disp, true
		}
		return Point{}, Display{}, false
	}
	return PhysicalPointToDIP(anchor.Cursor, anchor.Monitors, displays)
}

func logicalPointDisplay(pt Point, displays []Display) (Display, bool) {
	if len(displays) == 0 {
		return Display{}, false
	}
	if d, ok := displayContainingPoint(pt, displays); ok {
		return d, true
	}
	best := displays[0]
	bestDist := rectPointDistSq(best.Bounds, pt)
	for _, d := range displays[1:] {
		if dist := rectPointDistSq(d.Bounds, pt); dist < bestDist {
			best = d
			bestDist = dist
		}
	}
	return best, true
}

func displayContainingPoint(pt Point, displays []Display) (Display, bool) {
	for _, d := range displays {
		if pt.X >= d.Bounds.X && pt.X < d.Bounds.X+d.Bounds.Width &&
			pt.Y >= d.Bounds.Y && pt.Y < d.Bounds.Y+d.Bounds.Height {
			return d, true
		}
	}
	return Display{}, false
}

func rectPointDistSq(r Rect, pt Point) int64 {
	var dx, dy int64
	if pt.X < r.X {
		dx = int64(r.X - pt.X)
	} else if maxX := r.X + max(r.Width-1, 0); pt.X > maxX {
		dx = int64(pt.X - maxX)
	}
	if pt.Y < r.Y {
		dy = int64(r.Y - pt.Y)
	} else if maxY := r.Y + max(r.Height-1, 0); pt.Y > maxY {
		dy = int64(pt.Y - maxY)
	}
	return dx*dx + dy*dy
}

func selectCenterDisplay(anchor PlacementAnchor, displays []Display) (Display, bool) {
	if len(displays) == 0 {
		return Display{}, false
	}
	if anchor.HasWindow && anchor.Window.Width > 0 && anchor.Window.Height > 0 {
		if _, disp, ok := PhysicalRectToDIP(anchor.Window, anchor.Monitors, displays); ok {
			return disp, true
		}
	}
	if anchor.HasCursor {
		if _, disp, ok := cursorPointToDIP(anchor, displays); ok {
			return disp, true
		}
	}
	for _, d := range displays {
		if d.Primary {
			return d, true
		}
	}
	return displays[0], true
}

// PlaceBesideCursor flips each overflowing axis before clamping to the
// inset work area. All dimensions use the same logical coordinate space.
func PlaceBesideCursor(cursor Point, work Rect, width, height int, gap Point, margin int) Point {
	axis := func(at, start, span, extent, offset int) int {
		pos := at + offset
		if pos+extent+margin > start+span {
			pos = at - offset - extent
		}
		return max(start+margin, min(pos, start+span-margin-extent))
	}
	return Point{axis(cursor.X, work.X, work.Width, width, gap.X), axis(cursor.Y, work.Y, work.Height, height, gap.Y)}
}

func placeAtCursor(cursor Point, panelW, panelH int, work Rect) (int, int, bool) {
	rightLimit := work.X + work.Width - placementMarginDIP
	bottomLimit := work.Y + work.Height - placementMarginDIP
	leftLimit := work.X + placementMarginDIP
	topLimit := work.Y + placementMarginDIP

	x := cursor.X + cursorOffsetXDIP
	if x+panelW > rightLimit {
		altX := cursor.X - cursorOffsetXDIP - panelW
		if altX >= leftLimit || (rightLimit-x) < (altX+panelW-leftLimit) {
			x = altX
		}
	}

	above := false
	y := cursor.Y + cursorOffsetYDIP
	if y+panelH > bottomLimit {
		altY := cursor.Y - cursorOffsetYDIP - panelH
		if altY >= topLimit || (bottomLimit-y) < (altY+panelH-topLimit) {
			y = altY
			above = true
		}
	}

	cx, cy := clampToWorkArea(x, y, panelW, panelH, work, placementMarginDIP)
	return cx, cy, above
}

func placeAtCaret(anchor Rect, panelW, panelH int, work Rect) (int, int, bool) {
	bottomLimit := work.Y + work.Height - placementMarginDIP
	topLimit := work.Y + placementMarginDIP

	x := anchor.X
	belowY := anchor.Y + anchor.Height + caretGapYDIP
	y := belowY
	above := false
	if belowY+panelH > bottomLimit {
		aboveY := anchor.Y - caretGapYDIP - panelH
		spaceBelow := bottomLimit - (anchor.Y + anchor.Height + caretGapYDIP)
		spaceAbove := (anchor.Y - caretGapYDIP) - topLimit
		if aboveY >= topLimit || spaceAbove > spaceBelow {
			y = aboveY
			above = true
		}
	}
	cx, cy := clampToWorkArea(x, y, panelW, panelH, work, placementMarginDIP)
	return cx, cy, above
}

func clampToWorkArea(x, y, panelW, panelH int, work Rect, margin int) (int, int) {
	mx := margin
	if work.Width <= panelW+2*mx {
		mx = max(0, (work.Width-panelW)/2)
	}
	my := margin
	if work.Height <= panelH+2*my {
		my = max(0, (work.Height-panelH)/2)
	}

	minX := work.X + mx
	maxX := work.X + work.Width - panelW - mx
	if maxX < minX {
		x = work.X
	} else {
		x = max(minX, min(x, maxX))
	}

	minY := work.Y + my
	maxY := work.Y + work.Height - panelH - my
	if maxY < minY {
		y = work.Y
	} else {
		y = max(minY, min(y, maxY))
	}
	return x, y
}

func effectiveWorkArea(d Display) Rect {
	if d.WorkArea.Width > 0 && d.WorkArea.Height > 0 {
		return d.WorkArea
	}
	return d.Bounds
}

// PhysicalPointToDIP converts a physical pixel point into mygo's unified DIP space
// using the matching monitor's physical origin and DIP origin/scale factor.
func PhysicalPointToDIP(pt Point, monitors []PhysicalMonitor, displays []Display) (Point, Display, bool) {
	if len(displays) == 0 || len(monitors) == 0 {
		return Point{}, Display{}, false
	}
	mon, ok := bestPhysicalMonitor(Rect{X: pt.X, Y: pt.Y, Width: 1, Height: 1}, monitors)
	if !ok {
		return Point{}, Display{}, false
	}
	disp, ok := findDisplayByID(mon.ID, displays)
	if !ok {
		return Point{}, Display{}, false
	}
	dpi := displayDPI(disp)
	return Point{
		X: disp.Bounds.X + floorDiv((pt.X-mon.Bounds.X)*96, dpi),
		Y: disp.Bounds.Y + floorDiv((pt.Y-mon.Bounds.Y)*96, dpi),
	}, disp, true
}

// PhysicalRectToDIP converts a physical pixel rectangle into mygo's unified DIP
// space on the monitor that overlaps it the most (or nearest).
func PhysicalRectToDIP(r Rect, monitors []PhysicalMonitor, displays []Display) (Rect, Display, bool) {
	if len(displays) == 0 || len(monitors) == 0 {
		return Rect{}, Display{}, false
	}
	mon, ok := bestPhysicalMonitor(r, monitors)
	if !ok {
		return Rect{}, Display{}, false
	}
	disp, ok := findDisplayByID(mon.ID, displays)
	if !ok {
		return Rect{}, Display{}, false
	}
	dpi := displayDPI(disp)
	return Rect{
		X:      disp.Bounds.X + floorDiv((r.X-mon.Bounds.X)*96, dpi),
		Y:      disp.Bounds.Y + floorDiv((r.Y-mon.Bounds.Y)*96, dpi),
		Width:  scaledInt(r.Width, 96, dpi),
		Height: scaledInt(r.Height, 96, dpi),
	}, disp, true
}

func displayDPI(d Display) int {
	if d.ScaleFactor <= 0 {
		return 96
	}
	dpi := int(math.Round(d.ScaleFactor * 96))
	if dpi <= 0 {
		return 96
	}
	return dpi
}

func findDisplayByID(id int64, displays []Display) (Display, bool) {
	for _, d := range displays {
		if d.ID == id {
			return d, true
		}
	}
	return Display{}, false
}

func bestPhysicalMonitor(r Rect, monitors []PhysicalMonitor) (PhysicalMonitor, bool) {
	if len(monitors) == 0 {
		return PhysicalMonitor{}, false
	}
	rw, rh := max(r.Width, 1), max(r.Height, 1)
	bestIdx := 0
	bestArea := int64(-1)
	bestDist := int64(math.MaxInt64)
	for i, m := range monitors {
		b := m.Bounds
		ow := min(r.X+rw, b.X+b.Width) - max(r.X, b.X)
		oh := min(r.Y+rh, b.Y+b.Height) - max(r.Y, b.Y)
		var area int64
		if ow > 0 && oh > 0 {
			area = int64(ow) * int64(oh)
		}
		dist := rectRectDistSq(r, b)
		if area > bestArea || (area == bestArea && dist < bestDist) {
			bestIdx, bestArea, bestDist = i, area, dist
		}
	}
	return monitors[bestIdx], true
}

func rectRectDistSq(a, b Rect) int64 {
	aw, ah := max(a.Width, 1), max(a.Height, 1)
	var dx, dy int64
	if a.X+aw <= b.X {
		dx = int64(b.X - (a.X + aw))
	} else if b.X+b.Width <= a.X {
		dx = int64(a.X - (b.X + b.Width))
	}
	if a.Y+ah <= b.Y {
		dy = int64(b.Y - (a.Y + ah))
	} else if b.Y+b.Height <= a.Y {
		dy = int64(a.Y - (b.Y + b.Height))
	}
	return dx*dx + dy*dy
}

// floorDiv returns a / b rounded down toward -infinity, for b > 0.
func floorDiv(a, b int) int {
	q := a / b
	if a%b != 0 && a < 0 {
		q--
	}
	return q
}

// scaledInt matches mygo's dipSpace rounding (halves up, negative-safe).
func scaledInt(v, num, den int) int {
	return floorDiv(2*v*num+den, 2*den)
}

// caretRectPlausible checks whether a raw caret rectangle looks like an actual
// text caret rather than an empty, zeroed, or full-window artifact.
func caretRectPlausible(caret Rect, hasWindow bool, window Rect) bool {
	if caret.Height <= 0 || caret.Height > 400 || caret.Width < 0 || caret.Width > 400 {
		return false
	}
	if caret.X == 0 && caret.Y == 0 && caret.Width == 0 && caret.Height == 0 {
		return false
	}
	if hasWindow && window.Width > 0 && window.Height > 0 {
		const tol = 32
		expanded := Rect{
			X:      window.X - tol,
			Y:      window.Y - tol,
			Width:  window.Width + 2*tol,
			Height: window.Height + 2*tol,
		}
		if !rectsIntersect(caret, expanded) {
			return false
		}
	}
	return true
}

// inputControlRectPlausible checks whether a focused UIA Edit/ComboBox bounding
// rectangle is a compact single-line input control suitable as a fallback anchor.
func inputControlRectPlausible(ctrl Rect, dpi int, hasWindow bool, window Rect) bool {
	if dpi <= 0 {
		dpi = 96
	}
	minW := scaledInt(20, dpi, 96)
	minH := scaledInt(10, dpi, 96)
	maxH := scaledInt(80, dpi, 96)
	if ctrl.Width < minW || ctrl.Height < minH || ctrl.Height > maxH {
		return false
	}
	if hasWindow && window.Width > 0 && window.Height > 0 {
		if ctrl.Height >= window.Height/2 {
			return false
		}
		const tol = 32
		expanded := Rect{
			X:      window.X - tol,
			Y:      window.Y - tol,
			Width:  window.Width + 2*tol,
			Height: window.Height + 2*tol,
		}
		if !rectsIntersect(ctrl, expanded) {
			return false
		}
	}
	return true
}

func rectsIntersect(a, b Rect) bool {
	aw, ah := max(a.Width, 1), max(a.Height, 1)
	bw, bh := max(b.Width, 1), max(b.Height, 1)
	return a.X < b.X+bw && a.X+aw > b.X && a.Y < b.Y+bh && a.Y+ah > b.Y
}

// ResolveDropPlacement leaves the pointer on the plane or outside the
// radar. Clamping a centered window alone can put a peer under the cursor.
func ResolveDropPlacement(_ string, w, h int, a PlacementAnchor, displays []Display) (PlacementResult, bool) {
	if len(displays) == 0 || w <= 0 || h <= 0 {
		return PlacementResult{}, false
	}
	pt, d, ok := cursorPointToDIP(a, displays)
	if !a.HasCursor || !ok {
		return PlacementResult{}, false
	}
	work := effectiveWorkArea(d)
	cx, cy := pt.X-w/2, pt.Y-h/2
	x, y := clampToWorkArea(cx, cy, w, h, work, placementMarginDIP)
	if x == cx && y == cy {
		return PlacementResult{X: x, Y: y}, true
	}
	const gap = placementMarginDIP
	for _, candidate := range [...]Point{{pt.X + gap, y}, {pt.X - w - gap, y}, {x, pt.Y + gap}, {x, pt.Y - h - gap}} {
		left, top := clampToWorkArea(candidate.X, candidate.Y, w, h, work, placementMarginDIP)
		if pt.X < left || pt.X >= left+w || pt.Y < top || pt.Y >= top+h {
			return PlacementResult{X: left, Y: top}, true
		}
	}
	return PlacementResult{}, false
}
