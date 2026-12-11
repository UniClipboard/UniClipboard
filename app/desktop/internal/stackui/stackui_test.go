package stackui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/app/desktop/internal/stackhelper"
)

func TestCatAnimatorTimelineAndReducedMotion(t *testing.T) {
	base := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	var anim CatAnimator

	// Enqueue plays Catch -> Chew -> Happy -> Idle.
	anim.Trigger(stackhelper.EventEnqueued, base)
	if f := anim.Frame(base.Add(50*time.Millisecond), false); f.Mood != CatCatch {
		t.Fatalf("at 50ms: mood=%v, want CatCatch", f.Mood)
	}
	if f := anim.Frame(base.Add(300*time.Millisecond), false); f.Mood != CatChew {
		t.Fatalf("at 300ms: mood=%v, want CatChew", f.Mood)
	}
	if f := anim.Frame(base.Add(700*time.Millisecond), false); f.Mood != CatHappy {
		t.Fatalf("at 700ms: mood=%v, want CatHappy", f.Mood)
	}
	if f := anim.Frame(base.Add(1500*time.Millisecond), false); f.Mood != CatIdle {
		t.Fatalf("at 1500ms: mood=%v, want CatIdle", f.Mood)
	}

	// Reduced motion skips fast ticks and jumps directly to calm happy pose.
	if anim.NeedsFastTick(base.Add(100*time.Millisecond), true) {
		t.Fatal("expected NeedsFastTick=false when reducedMotion=true")
	}
	if f := anim.Frame(base.Add(100*time.Millisecond), true); f.Mood != CatHappy {
		t.Fatalf("reduced motion enqueue mood=%v, want CatHappy", f.Mood)
	}

	// Duplicate triggers Confused; Paste triggers Pat.
	anim.Trigger(stackhelper.EventDuplicateIgnored, base)
	if f := anim.Frame(base.Add(100*time.Millisecond), false); f.Mood != CatConfused {
		t.Fatalf("duplicate mood=%v, want CatConfused", f.Mood)
	}
	anim.Trigger(stackhelper.EventPasted, base)
	if f := anim.Frame(base.Add(100*time.Millisecond), false); f.Mood != CatPat {
		t.Fatalf("paste mood=%v, want CatPat", f.Mood)
	}
}

func TestDisplayModeSelectionAndThreeTierFallbackPlacement(t *testing.T) {
	displays := []quickpanel.Display{
		{ID: 1, Bounds: quickpanel.Rect{X: 0, Y: 0, Width: 1440, Height: 900}, WorkArea: quickpanel.Rect{X: 0, Y: 25, Width: 1440, Height: 840}, Primary: true},
		{ID: 2, Bounds: quickpanel.Rect{X: 1440, Y: 0, Width: 1920, Height: 1080}, WorkArea: quickpanel.Rect{X: 1440, Y: 0, Width: 1920, Height: 1040}},
	}

	activeWithKeys := stackhelper.Snapshot{Active: true, ShortcutsActive: true}
	if got := SelectDisplayMode(activeWithKeys, true, true); got != DisplayCursorStack {
		t.Fatalf("mode = %v, want DisplayCursorStack", got)
	}
	cuePref := stackhelper.Snapshot{Active: true, ShortcutsActive: true, DisplayModePref: "cue"}
	if got := SelectDisplayMode(cuePref, true, true); got != DisplayControlBar {
		t.Fatalf("cue pref: mode = %v, want DisplayControlBar", got)
	}
	if got := SelectDisplayMode(stackhelper.Snapshot{Active: true, ShortcutsActive: false}, true, true); got != DisplayControlBar {
		t.Fatalf("without shortcuts: mode = %v, want DisplayControlBar", got)
	}
	if got := SelectDisplayMode(activeWithKeys, false, true); got != DisplayControlBar {
		t.Fatalf("without cursor: mode = %v, want DisplayControlBar", got)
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

func TestStackUIRenderCursorCardsAndControlBar(t *testing.T) {
	emptySnap := stackhelper.Snapshot{
		Active:          true,
		Mode:            stackhelper.ModeEmptyCollect,
		Capacity:        50,
		ShortcutsActive: true,
	}
	w, h := WindowSize(DisplayCursorStack, emptySnap)
	tt := ui.NewTester(func() {
		Render(DisplayCursorStack, emptySnap, CatFrame{Mood: CatIdle, TailUp: true}, "zh", Callbacks{})
	}, float32(w), float32(h))
	tt.Frame()
	if !tt.HasText("等待复制…") {
		t.Fatal("expected empty listening card text")
	}
	img := tt.Image()
	_, _, _, cornerAlpha := img.At(0, 0).RGBA()
	if cornerAlpha != 0 {
		t.Fatalf("expected transparent outer corner around floating card, got alpha=%d", cornerAlpha)
	}

	filledSnap := stackhelper.Snapshot{
		Active: true,
		Mode:   stackhelper.ModeMultiSelect,
		Items: []stackhelper.Entry{
			{HistoryID: "h1", Kind: "text", Title: "alice@example.com"},
			{HistoryID: "h2", Kind: "link", Title: "https://unic.app"},
			{HistoryID: "h3", Kind: "text", Title: "third item"},
		},
		Index:           0,
		Capacity:        50,
		ShortcutsActive: false,
	}
	var pasted, skipped, exited bool
	bw, bh := WindowSize(DisplayControlBar, filledSnap)
	barTester := ui.NewTester(func() {
		Render(DisplayControlBar, filledSnap, CatFrame{Mood: CatHappy}, "zh", Callbacks{
			OnPaste: func() { pasted = true },
			OnSkip:  func() { skipped = true },
			OnExit:  func() { exited = true },
		})
	}, float32(bw), float32(bh))
	barTester.Frame()
	if !barTester.HasText("alice@example.com") {
		t.Fatal("expected top card preview in bottom control bar")
	}
	if err := barTester.Click("粘贴"); err != nil {
		t.Fatalf("click paste button: %v", err)
	}
	if err := barTester.Click("跳过"); err != nil {
		t.Fatalf("click skip button: %v", err)
	}
	if err := barTester.Click("退出"); err != nil {
		t.Fatalf("click exit button: %v", err)
	}
	if !pasted || !skipped || !exited {
		t.Fatalf("control bar callbacks not fired: pasted=%v skipped=%v exited=%v", pasted, skipped, exited)
	}
}
