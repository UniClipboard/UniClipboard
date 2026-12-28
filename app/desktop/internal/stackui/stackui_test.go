package stackui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/stack"
)

func TestCatAnimatorTimelineAndReducedMotion(t *testing.T) {
	base := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	var anim CatAnimator

	// Enqueue plays Catch -> Chew -> Happy -> Idle.
	anim.Trigger(stack.EventEnqueued, base)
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
	anim.Trigger(stack.EventDuplicateIgnored, base)
	if f := anim.Frame(base.Add(100*time.Millisecond), false); f.Mood != CatConfused {
		t.Fatalf("duplicate mood=%v, want CatConfused", f.Mood)
	}
	anim.Trigger(stack.EventPasted, base)
	if f := anim.Frame(base.Add(100*time.Millisecond), false); f.Mood != CatPat {
		t.Fatalf("paste mood=%v, want CatPat", f.Mood)
	}
}

func TestStackUIRenderCursorCardsAndControlBar(t *testing.T) {
	emptySnap := stack.Snapshot{
		Active:          true,
		Mode:            stack.ModeEmptyCollect,
		Capacity:        50,
		ShortcutsActive: true,
	}
	w, h := WindowSize(stack.DisplayCursorStack, emptySnap)
	tt := ui.NewTester(func() {
		Render(stack.DisplayCursorStack, emptySnap, CatFrame{Mood: CatIdle, TailUp: true}, "zh", Callbacks{})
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

	filledSnap := stack.Snapshot{
		Active: true,
		Mode:   stack.ModeMultiSelect,
		Items: []stack.Entry{
			{HistoryID: "h1", Kind: "text", Title: "alice@example.com"},
			{HistoryID: "h2", Kind: "link", Title: "https://unic.app"},
			{HistoryID: "h3", Kind: "text", Title: "third item"},
		},
		Index:           0,
		Capacity:        50,
		ShortcutsActive: false,
	}
	var pasted, skipped, exited bool
	bw, bh := WindowSize(stack.DisplayControlBar, filledSnap)
	barTester := ui.NewTester(func() {
		Render(stack.DisplayControlBar, filledSnap, CatFrame{Mood: CatHappy}, "zh", Callbacks{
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
