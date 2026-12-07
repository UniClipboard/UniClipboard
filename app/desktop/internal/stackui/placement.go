package stackui

import (
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/app/desktop/internal/stackhelper"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

// DisplayMode chooses between the primary click-through cursor-following
// stacked cards and the clickable bottom control bar fallback.
type DisplayMode uint8

const (
	DisplayCursorStack DisplayMode = iota
	DisplayControlBar
)

const (
	cursorStackOffsetX = 14
	cursorStackOffsetY = 16
	edgeMarginDIP      = 10
	controlBarBottomY  = 44
)

// SelectDisplayMode returns DisplayControlBar when the user explicitly selects
// the fixed bottom Cue mode ("cue"), or when session shortcuts are unavailable
// (including Wayland first version), cursor coordinates cannot be read, or the
// platform cannot position floating windows explicitly.
func SelectDisplayMode(snap stackhelper.Snapshot, hasCursor, canPosition bool) DisplayMode {
	if snap.DisplayModePref == config.StackDisplayCue {
		return DisplayControlBar
	}
	if !snap.ShortcutsActive || !hasCursor || !canPosition {
		return DisplayControlBar
	}
	return DisplayCursorStack
}

// ResolveCursorStackPosition places the cursor-following card near the pointer
// while staying inside the current display's work area.
func ResolveCursorStackPosition(cursor quickpanel.Point, winW, winH int, displays []quickpanel.Display) (x, y int, ok bool) {
	if winW <= 0 || winH <= 0 || len(displays) == 0 {
		return 0, 0, false
	}
	disp := displayContainingPoint(cursor, displays)
	work := effectiveWorkArea(disp)
	if work.Width <= 0 || work.Height <= 0 {
		return 0, 0, false
	}
	x = cursor.X + cursorStackOffsetX
	y = cursor.Y + cursorStackOffsetY
	if x+winW+edgeMarginDIP > work.X+work.Width {
		x = cursor.X - winW - cursorStackOffsetX
	}
	if y+winH+edgeMarginDIP > work.Y+work.Height {
		y = cursor.Y - winH - cursorStackOffsetY
	}
	x = clampInt(x, work.X+edgeMarginDIP, max(work.X+edgeMarginDIP, work.X+work.Width-winW-edgeMarginDIP))
	y = clampInt(y, work.Y+edgeMarginDIP, max(work.Y+edgeMarginDIP, work.Y+work.Height-winH-edgeMarginDIP))
	return x, y, true
}

// ResolveControlBarPosition computes the 3-tier fallback bottom-center position
// per decision 0053 §5:
//  1. Target window display work-area bottom center
//  2. Last Quick Panel display work-area bottom center
//  3. Primary display work-area bottom center (or ok=false for compositor placement)
func ResolveControlBarPosition(winW, winH int, targetRect *quickpanel.Rect, lastPanelDisplayID int64, displays []quickpanel.Display) (x, y int, ok bool) {
	if winW <= 0 || winH <= 0 || len(displays) == 0 {
		return 0, 0, false
	}
	var chosen *quickpanel.Display
	// Tier 1: target input window display.
	if targetRect != nil && targetRect.Width > 0 && targetRect.Height > 0 {
		center := quickpanel.Point{
			X: targetRect.X + targetRect.Width/2,
			Y: targetRect.Y + targetRect.Height/2,
		}
		d := displayContainingPoint(center, displays)
		chosen = &d
	}
	// Tier 2: last Quick Panel display.
	if chosen == nil && lastPanelDisplayID != 0 {
		for i := range displays {
			if displays[i].ID == lastPanelDisplayID {
				chosen = &displays[i]
				break
			}
		}
	}
	// Tier 3: primary display (fallback to first).
	if chosen == nil {
		for i := range displays {
			if displays[i].Primary {
				chosen = &displays[i]
				break
			}
		}
		if chosen == nil {
			chosen = &displays[0]
		}
	}

	work := effectiveWorkArea(*chosen)
	if work.Width <= 0 || work.Height <= 0 {
		return 0, 0, false
	}
	x = work.X + (work.Width-winW)/2
	y = work.Y + work.Height - winH - controlBarBottomY
	x = clampInt(x, work.X+edgeMarginDIP, max(work.X+edgeMarginDIP, work.X+work.Width-winW-edgeMarginDIP))
	y = clampInt(y, work.Y+edgeMarginDIP, max(work.Y+edgeMarginDIP, work.Y+work.Height-winH-edgeMarginDIP))
	return x, y, true
}

func displayContainingPoint(pt quickpanel.Point, displays []quickpanel.Display) quickpanel.Display {
	for _, d := range displays {
		b := d.Bounds
		if b.Width <= 0 || b.Height <= 0 {
			b = d.WorkArea
		}
		if pt.X >= b.X && pt.X < b.X+b.Width && pt.Y >= b.Y && pt.Y < b.Y+b.Height {
			return d
		}
	}
	for _, d := range displays {
		if d.Primary {
			return d
		}
	}
	return displays[0]
}

func effectiveWorkArea(d quickpanel.Display) quickpanel.Rect {
	if d.WorkArea.Width > 0 && d.WorkArea.Height > 0 {
		return d.WorkArea
	}
	return d.Bounds
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
