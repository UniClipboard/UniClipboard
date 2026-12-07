package stackui

import (
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/cue"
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
	tt := ui.NewTester(func(c *ui.Context) {
		Render(c, DisplayCursorStack, emptySnap, CatFrame{Mood: CatIdle, TailUp: true}, "zh", Callbacks{})
	}, w, h)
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
	barTester := ui.NewTester(func(c *ui.Context) {
		Render(c, DisplayControlBar, filledSnap, CatFrame{Mood: CatHappy}, "zh", Callbacks{
			OnPaste: func() { pasted = true },
			OnSkip:  func() { skipped = true },
			OnExit:  func() { exited = true },
		})
	}, bw, bh)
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

func TestStackUICueDesignLanguageAndPixelAlignment(t *testing.T) {
	scenarios := []struct {
		name         string
		snap         stackhelper.Snapshot
		wantControls []string // expected left-to-right interactive button labels (zh)
		hasActiveBtn bool
		wantWash     string // "", "ok", "err"
	}{
		{
			name: "empty",
			snap: stackhelper.Snapshot{
				Active:               true,
				Mode:                 stackhelper.ModeEmptyCollect,
				Capacity:             50,
				PasteInterceptActive: true,
			},
			wantControls: []string{"粘贴", "跳过", "退出"},
		},
		{
			name: "active_single",
			snap: stackhelper.Snapshot{
				Active:               true,
				Mode:                 stackhelper.ModeMultiSelect,
				Items:                []stackhelper.Entry{{HistoryID: "h1", Kind: "text", Title: "alice@example.com"}},
				Index:                0,
				Capacity:             50,
				PasteInterceptActive: true,
			},
			wantControls: []string{"粘贴", "跳过", "退出"},
			hasActiveBtn: true,
		},
		{
			name: "active_multi",
			snap: stackhelper.Snapshot{
				Active: true,
				Mode:   stackhelper.ModeMultiSelect,
				Items: []stackhelper.Entry{
					{HistoryID: "h1", Kind: "text", Title: "alice@example.com"},
					{HistoryID: "h2", Kind: "link", Title: "https://unic.app"},
					{HistoryID: "h3", Kind: "text", Title: "third item"},
				},
				Index:                0,
				Capacity:             50,
				PasteInterceptActive: true,
			},
			wantControls: []string{"上一张", "下一张", "粘贴", "跳过", "退出"},
			hasActiveBtn: true,
		},
		{
			name: "full",
			snap: stackhelper.Snapshot{
				Active: true,
				Mode:   stackhelper.ModeMultiSelect,
				Items: []stackhelper.Entry{
					{HistoryID: "h1", Kind: "text", Title: "alice@example.com"},
					{HistoryID: "h2", Kind: "link", Title: "https://unic.app"},
				},
				Index:                0,
				Capacity:             2,
				Full:                 true,
				PasteInterceptActive: true,
			},
			wantControls: []string{"上一张", "下一张", "粘贴", "跳过", "退出"},
			hasActiveBtn: true,
		},
		{
			name: "error",
			snap: stackhelper.Snapshot{
				Active:               true,
				Mode:                 stackhelper.ModeMultiSelect,
				Items:                []stackhelper.Entry{{HistoryID: "h1", Kind: "text", Title: "alice@example.com"}},
				Index:                0,
				Capacity:             50,
				Error:                "自动粘贴失败",
				PasteInterceptActive: true,
			},
			wantControls: []string{"粘贴", "跳过", "退出"},
			hasActiveBtn: true,
			wantWash:     "err",
		},
		{
			name: "completed",
			snap: stackhelper.Snapshot{
				Active:    false,
				LastEvent: stackhelper.EventCompleted,
				Capacity:  50,
			},
			wantControls: []string{"退出"},
			wantWash:     "ok",
		},
	}

	for _, sc := range scenarios {
		for _, dark := range []bool{false, true} {
			themeName := "light"
			if dark {
				themeName = "dark"
			}
			t.Run(sc.name+"/"+themeName, func(t *testing.T) {
				w, h := WindowSize(DisplayControlBar, sc.snap)
				opts := ui.TesterOptions{
					Dark:        dark,
					Preferences: ui.Preferences{ReduceMotion: true},
				}

				// 1. Raw transparent-stage render: verify geometry, radius, transparency, and alignment.
				tt := ui.NewTesterWith(func(c *ui.Context) {
					Render(c, DisplayControlBar, sc.snap, CatFrame{Mood: CatIdle, TailUp: true}, "zh", Callbacks{})
				}, w, h, opts)
				tt.Frame()
				raw := tt.Image()

				// Transparent outer stage: top corners must be strictly A == 0; bottom corners
				// may only carry a faint downward Gaussian shadow tail (R=G=B=0, A <= 2).
				for _, pt := range [][2]int{{0, 0}, {w - 1, 0}} {
					if c := raw.RGBAAt(pt[0], pt[1]); c.A != 0 {
						t.Fatalf("top outer corner (%d,%d) expected transparent A=0, got %+v", pt[0], pt[1], c)
					}
				}
				for _, pt := range [][2]int{{0, h - 1}, {w - 1, h - 1}} {
					if c := raw.RGBAAt(pt[0], pt[1]); c.R != 0 || c.G != 0 || c.B != 0 || c.A > 2 {
						t.Fatalf("bottom outer corner (%d,%d) expected transparent stage (or faint shadow tail), got %+v", pt[0], pt[1], c)
					}
				}

				// Capsule toolbar must match exact Action Cue 44 DIP height and 540 DIP width.
				pill, ok := tt.AccessByRole(ui.RoleToolbar, "悬浮模式")
				if !ok {
					t.Fatal("missing RoleToolbar for Floating Stack Cue capsule")
				}
				if math.Abs(float64(pill.Bounds.H-cue.PillHeight)) > 0.5 {
					t.Fatalf("capsule height = %.2f, want %d", pill.Bounds.H, cue.PillHeight)
				}
				if math.Abs(float64(pill.Bounds.W-controlBarWidth)) > 0.5 {
					t.Fatalf("capsule width = %.2f, want %d", pill.Bounds.W, controlBarWidth)
				}

				// Full-pill radius (22 DIP): outer bounding-box corner pixel must NOT be opaque capsule fill.
				cornerPx := raw.RGBAAt(int(pill.Bounds.X)+1, int(pill.Bounds.Y)+1)
				if cornerPx.A >= 180 {
					t.Fatalf("expected rounded full-pill corner at (%d,%d), got opaque pixel %+v",
						int(pill.Bounds.X)+1, int(pill.Bounds.Y)+1, cornerPx)
				}

				// Verify vertical center alignment, Action Cue button dimensions, containment, and horizontal order.
				pillCY := pill.Bounds.Y + pill.Bounds.H/2
				var prevBounds *ui.Rect
				var pasteBounds ui.Rect
				var exitBounds ui.Rect
				for _, label := range sc.wantControls {
					btn, found := tt.AccessByRole(ui.RoleButton, label)
					if !found {
						t.Fatalf("missing button %q", label)
					}
					b := btn.Bounds
					// Vertical center alignment within 0.5 DIP.
					if dy := math.Abs(float64((b.Y + b.H/2) - pillCY)); dy > 0.5 {
						t.Fatalf("button %q vertical center %.2f misaligned with pill center %.2f (Δ=%.2f > 0.5)",
							label, b.Y+b.H/2, pillCY, dy)
					}
					// Strict containment inside the 44 DIP capsule.
					if b.X < pill.Bounds.X-0.5 || b.Y < pill.Bounds.Y-0.5 ||
						b.X+b.W > pill.Bounds.X+pill.Bounds.W+0.5 || b.Y+b.H > pill.Bounds.Y+pill.Bounds.H+0.5 {
						t.Fatalf("button %q bounds %+v overflow capsule %+v", label, b, pill.Bounds)
					}
					// Exact Action Cue control heights/sizes.
					switch label {
					case "粘贴", "跳过":
						if math.Abs(float64(b.H-cue.PrimaryButtonHeight)) > 0.5 {
							t.Fatalf("button %q height = %.2f, want %d", label, b.H, cue.PrimaryButtonHeight)
						}
					case "上一张", "下一张", "退出":
						if math.Abs(float64(b.W-cue.CircularButtonSize)) > 0.5 || math.Abs(float64(b.H-cue.CircularButtonSize)) > 0.5 {
							t.Fatalf("circular button %q size = %.2fx%.2f, want %dx%d", label, b.W, b.H, cue.CircularButtonSize, cue.CircularButtonSize)
						}
					}
					// Strict left-to-right horizontal ordering with zero overlap.
					if prevBounds != nil {
						gap := b.X - (prevBounds.X + prevBounds.W)
						if gap < 4.0 {
							t.Fatalf("button %q gap from previous control = %.2f < 4.0 DIP", label, gap)
						}
					}
					cur := b
					prevBounds = &cur
					if label == "粘贴" {
						pasteBounds = b
					}
					if label == "退出" {
						exitBounds = b
					}
				}

				// 2. Light/Dark interior color token sampling (ΔRGB <= 2) over a known backdrop.
				backdrop := ui.RGB(0xe3, 0xe8, 0xf2)
				if dark {
					backdrop = ui.RGB(0x16, 0x19, 0x22)
				}
				pal := cue.PaletteFor(dark)
				compImg := ui.Render(func(c *ui.Context) {
					th := *c.Theme()
					th.Dark = dark
					c.SetTheme(&th)
					ui.Box(c.Key("test-backdrop")).Fill().Background(backdrop).Children(func() {
						Render(c, DisplayControlBar, sc.snap, CatFrame{Mood: CatIdle, TailUp: true}, "zh", Callbacks{})
					})
				}, w, h, 1)

				// Sample flat capsule interior just left of the dismiss button (inside pill, clear of text/dividers/icons).
				sampleX := int(exitBounds.X) - 2
				sampleY := int(pill.Bounds.Y + 4)
				wantPillCol := pal.CueBg.Over(backdrop)
				switch sc.wantWash {
				case "ok":
					wantPillCol = pal.OkWash.Over(wantPillCol)
				case "err":
					wantPillCol = pal.ErrBg.Over(wantPillCol)
				}
				gotPillPx := compImg.RGBAAt(sampleX, sampleY)
				if diff := maxRGBDelta(gotPillPx, color.RGBA{R: wantPillCol.R, G: wantPillCol.G, B: wantPillCol.B, A: 255}); diff > 2 {
					t.Fatalf("capsule interior at (%d,%d) rgb(%d,%d,%d) deviates from Action Cue token rgb(%d,%d,%d) by %d > 2",
						sampleX, sampleY, gotPillPx.R, gotPillPx.G, gotPillPx.B, wantPillCol.R, wantPillCol.G, wantPillCol.B, diff)
				}

				// Sample Primary Accent Paste button interior in active states (ΔRGB <= 2).
				if sc.hasActiveBtn {
					px := int(pasteBounds.X + pasteBounds.W/2)
					py := int(pasteBounds.Y + 3)
					gotBtnPx := compImg.RGBAAt(px, py)
					wantAccent := color.RGBA{R: pal.Accent500.R, G: pal.Accent500.G, B: pal.Accent500.B, A: 255}
					if diff := maxRGBDelta(gotBtnPx, wantAccent); diff > 2 {
						t.Fatalf("paste button interior at (%d,%d) rgb(%d,%d,%d) deviates from Action Cue Accent500 rgb(%d,%d,%d) by %d > 2",
							px, py, gotBtnPx.R, gotBtnPx.G, gotBtnPx.B, wantAccent.R, wantAccent.G, wantAccent.B, diff)
					}
				}
			})
		}
	}
}

func TestStackUICueZeroDiffOutsideChangedRegions(t *testing.T) {
	items := []stackhelper.Entry{
		{HistoryID: "h1", Kind: "text", Title: "alice@example.com"},
		{HistoryID: "h2", Kind: "link", Title: "https://unic.app"},
		{HistoryID: "h3", Kind: "text", Title: "third item"},
	}
	snap := stackhelper.Snapshot{
		Active:               true,
		Mode:                 stackhelper.ModeMultiSelect,
		Items:                items,
		Index:                0,
		Capacity:             50,
		PasteInterceptActive: true,
	}
	catFrame := CatFrame{Mood: CatIdle, TailUp: true}
	w, h := WindowSize(DisplayControlBar, snap)

	for _, dark := range []bool{false, true} {
		tt := ui.NewTesterWith(func(c *ui.Context) {
			Render(c, DisplayControlBar, snap, catFrame, "zh", Callbacks{})
		}, w, h, ui.TesterOptions{
			Dark:        dark,
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		tt.Frame()
		beforeImg := cloneRGBA(tt.Image())
		prevBtn, ok := tt.AccessByRole(ui.RoleButton, "上一张")
		if !ok {
			t.Fatal("missing prev button")
		}
		pill, ok := tt.AccessByRole(ui.RoleToolbar, "悬浮模式")
		if !ok {
			t.Fatal("missing pill toolbar")
		}

		// Record all right-side button bounds before index change.
		rightLabels := []string{"上一张", "下一张", "粘贴", "跳过", "退出"}
		beforeBounds := make(map[string]ui.Rect, len(rightLabels))
		for _, lbl := range rightLabels {
			n, found := tt.AccessByRole(ui.RoleButton, lbl)
			if !found {
				t.Fatalf("missing button %q", lbl)
			}
			beforeBounds[lbl] = n.Bounds
		}

		// 1. Advance index 0 -> 1: right-side controls must have zero bounds shift and zero pixel diff.
		snap.Index = 1
		tt.Frame()
		afterImg := cloneRGBA(tt.Image())

		for _, lbl := range rightLabels {
			n, found := tt.AccessByRole(ui.RoleButton, lbl)
			if !found {
				t.Fatalf("button %q disappeared after index change", lbl)
			}
			if n.Bounds != beforeBounds[lbl] {
				t.Fatalf("button %q shifted bounds on index change: %+v -> %+v", lbl, beforeBounds[lbl], n.Bounds)
			}
		}
		rightRegionX := int(prevBtn.Bounds.X) - 2
		if changed := countDiffPixelsInRect(beforeImg, afterImg, image.Rect(rightRegionX, 0, w, h)); changed != 0 {
			t.Fatalf("dark=%v: expected 0 changed pixels in right-side controls region x>=%d on index change, got %d",
				dark, rightRegionX, changed)
		}

		// 2. Animate cat mood (CatIdle -> CatHappy): capsule interior below cat overlap must have zero pixel diff.
		catFrame = CatFrame{Mood: CatHappy, TailUp: false}
		tt.Frame()
		afterCatImg := cloneRGBA(tt.Image())
		belowCatY := int(pill.Bounds.Y) + catOverlapDIP + 1
		if changed := countDiffPixelsInRect(afterImg, afterCatImg, image.Rect(0, belowCatY, w, h)); changed != 0 {
			t.Fatalf("dark=%v: expected 0 changed pixels inside capsule below cat overlap (y>=%d), got %d",
				dark, belowCatY, changed)
		}
		// Reset for next theme iteration.
		snap.Index = 0
		catFrame = CatFrame{Mood: CatIdle, TailUp: true}
	}
}

func maxRGBDelta(a, b color.RGBA) int {
	dr := int(a.R) - int(b.R)
	if dr < 0 {
		dr = -dr
	}
	dg := int(a.G) - int(b.G)
	if dg < 0 {
		dg = -dg
	}
	db := int(a.B) - int(b.B)
	if db < 0 {
		db = -db
	}
	return max(dr, max(dg, db))
}

func cloneRGBA(src *image.RGBA) *image.RGBA {
	dst := image.NewRGBA(src.Bounds())
	copy(dst.Pix, src.Pix)
	return dst
}

func countDiffPixelsInRect(a, b *image.RGBA, r image.Rectangle) int {
	r = r.Intersect(a.Bounds()).Intersect(b.Bounds())
	changed := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if a.RGBAAt(x, y) != b.RGBAAt(x, y) {
				changed++
			}
		}
	}
	return changed
}
