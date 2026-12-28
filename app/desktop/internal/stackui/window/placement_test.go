package window

import (
	"testing"

	stackapp "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/stack"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/stack"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
)

func TestDisplayModeSelectionAndThreeTierFallbackPlacement(t *testing.T) {
	displays := []quickpanel.Display{
		{ID: 1, Bounds: quickpanel.Rect{X: 0, Y: 0, Width: 1440, Height: 900}, WorkArea: quickpanel.Rect{X: 0, Y: 25, Width: 1440, Height: 840}, Primary: true},
		{ID: 2, Bounds: quickpanel.Rect{X: 1440, Y: 0, Width: 1920, Height: 1080}, WorkArea: quickpanel.Rect{X: 1440, Y: 0, Width: 1920, Height: 1040}},
	}

	activeWithKeys := stack.Snapshot{Active: true, ShortcutsActive: true}
	if got := stackapp.SelectDisplayMode(activeWithKeys, true, true); got != stack.DisplayCursorStack {
		t.Fatalf("mode = %v, want stack.DisplayCursorStack", got)
	}
	cuePref := stack.Snapshot{Active: true, ShortcutsActive: true, DisplayModePref: "cue"}
	if got := stackapp.SelectDisplayMode(cuePref, true, true); got != stack.DisplayControlBar {
		t.Fatalf("cue pref: mode = %v, want stack.DisplayControlBar", got)
	}
	if got := stackapp.SelectDisplayMode(stack.Snapshot{Active: true, ShortcutsActive: false}, true, true); got != stack.DisplayControlBar {
		t.Fatalf("without shortcuts: mode = %v, want stack.DisplayControlBar", got)
	}
	if got := stackapp.SelectDisplayMode(activeWithKeys, false, true); got != stack.DisplayControlBar {
		t.Fatalf("without cursor: mode = %v, want stack.DisplayControlBar", got)
	}

	// Cursor near right/bottom edge flips inside work area.
	x, y, ok := ResolveCursorStackPosition(quickpanel.Point{X: 1430, Y: 855}, 296, 178, displays)
	if !ok || x+296 > 1440 || y+178 > 865 {
		t.Fatalf("cursor stack overflowed display 1 work area: x=%d y=%d ok=%v", x, y, ok)
	}

	// Tier 1: target window on secondary display.
	targetOn2 := &quickpanel.Rect{X: 1600, Y: 200, Width: 800, Height: 600}
	bx, _, ok := ResolveControlBarPosition(552, 100, targetOn2, 1, displays)
	if !ok || bx < 1440 {
		t.Fatalf("tier 1 expected secondary display (x>=1440), got x=%d ok=%v", bx, ok)
	}

	// Tier 2: no target rect -> last Quick Panel display (ID 2).
	bx, _, ok = ResolveControlBarPosition(552, 100, nil, 2, displays)
	if !ok || bx < 1440 {
		t.Fatalf("tier 2 expected last panel display 2 (x>=1440), got x=%d ok=%v", bx, ok)
	}

	// Tier 3: no target, no last display -> primary display (ID 1).
	bx, _, ok = ResolveControlBarPosition(552, 100, nil, 0, displays)
	if !ok || bx >= 1440 {
		t.Fatalf("tier 3 expected primary display 1 (x<1440), got x=%d ok=%v", bx, ok)
	}
}
