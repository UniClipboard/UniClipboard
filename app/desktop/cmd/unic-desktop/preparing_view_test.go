package main

import (
	"image"
	"image/color"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

func TestPreparingSpritesDimensions(t *testing.T) {
	if len(preparingCatHead) != 11 {
		t.Fatalf("preparingCatHead height = %d, want 11", len(preparingCatHead))
	}
	for i, row := range preparingCatHead {
		if len(row) != 15 {
			t.Fatalf("preparingCatHead[%d] width = %d, want 15", i, len(row))
		}
	}
	if len(preparingWordmark) != 10 {
		t.Fatalf("preparingWordmark height = %d, want 10", len(preparingWordmark))
	}
	for i, row := range preparingWordmark {
		if len(row) != 29 {
			t.Fatalf("preparingWordmark[%d] width = %d, want 29", i, len(row))
		}
	}
}

func TestPreparingViewLoadingSlowAndError(t *testing.T) {
	for _, dark := range []bool{true, false} {
		name := "light"
		if dark {
			name = "dark"
		}
		t.Run(name, func(t *testing.T) {
			var retried, exported int
			st := &preparingViewState{originAt: time.Now().Add(-2 * time.Second)}
			props := preparingViewProps{
				Lang:      "zh-CN",
				Phase:     "tray_request",
				StartedAt: time.Now().Add(-time.Second),
				OnRetry:   func() { retried++ },
				OnExport:  func() { exported++ },
			}

			revision := ui.NewSignal(0)
			tt := ui.NewTesterWith(func() {
				k := desktopkit.For(dark)
				k.UiRoot(func() {
					ui.DynamicOn(revision.Get, func(_ int) { renderPreparingView(k, st, props) })
				})
			}, 920, 600, ui.TesterOptions{Dark: dark})

			// 1. Loading state renders title, phase description, diagnostics button, and pixel matrix.
			if !tt.HasText("正在准备应用…") {
				t.Fatalf("missing preparing title: %v", tt.Texts())
			}
			if !tt.HasText("正在唤醒后台服务…") {
				t.Fatalf("missing phase description: %v", tt.Texts())
			}
			if !tt.HasText("导出诊断日志") {
				t.Fatalf("missing export diagnostics button: %v", tt.Texts())
			}

			img := tt.Image()
			if countDistinctPixels(img) < 5 {
				t.Fatal("expected full-screen pixel matrix and lockup to render distinct colors")
			}

			// 2. Slow (>5s) state surfaces waiting copy and keeps export button active.
			props.Slow = true
			revision.Set(1)
			tt.Frame()
			if !tt.HasText("WAITING > 5S") {
				t.Fatalf("missing slow phase code: %v", tt.Texts())
			}

			// 3. Error state shows error title, retry button, and pixel arrow pointing to export button.
			props.Slow = false
			props.ErrorMessage = "无法启动应用。请检查数据目录和后台服务，然后重试。"
			revision.Set(2)
			tt.Frame()
			// Second frame uses captured diagBtnBounds to stamp the diagonal pixel arrow.
			tt.Frame()

			if !tt.HasText("无法启动应用") || !tt.HasText("重试") {
				t.Fatalf("missing error state controls: %v", tt.Texts())
			}
			if st.diagBtnBounds.W <= 0 || st.diagBtnBounds.H <= 0 {
				t.Fatalf("diagBtnBounds not captured: %+v", st.diagBtnBounds)
			}

			if err := tt.Click("重试"); err != nil {
				t.Fatalf("click retry: %v", err)
			}
			if retried != 1 {
				t.Fatalf("retried = %d, want 1", retried)
			}

			if err := tt.Click("导出诊断日志"); err != nil {
				t.Fatalf("click export diagnostics: %v", err)
			}
			if exported != 1 {
				t.Fatalf("exported = %d, want 1", exported)
			}
		})
	}
}

func TestPreparingViewReducedMotion(t *testing.T) {
	st := &preparingViewState{originAt: time.Now()}
	props := preparingViewProps{
		Lang:      "en",
		Phase:     "gui_profile",
		StartedAt: time.Now(),
	}
	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		k := desktopkit.For(c.Theme().Dark)
		k.UiRoot(func() {
			renderPreparingView(k, st, props)
		})
	}, 780, 540, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.SetDark(true)
	tt.Frame()

	if !tt.HasText("Preparing the app…") {
		t.Fatalf("missing English preparing title: %v", tt.Texts())
	}
	if !tt.HasText("GUI_PROFILE") {
		t.Fatalf("missing GUI_PROFILE phase tag: %v", tt.Texts())
	}
}

func TestPreparingMinDurationBudget(t *testing.T) {
	base := time.Date(2026, 12, 7, 23, 30, 0, 0, time.UTC)
	if got := preparingRemaining(time.Time{}, base); got != time.Second {
		t.Fatalf("zero shownAt remaining = %v, want 1s", got)
	}
	if got := preparingRemaining(base, base.Add(350*time.Millisecond)); got != 650*time.Millisecond {
		t.Fatalf("mid-budget remaining = %v, want 650ms", got)
	}
	if got := preparingRemaining(base, base.Add(time.Second)); got != 0 {
		t.Fatalf("at 1s remaining = %v, want 0", got)
	}
	if got := preparingRemaining(base, base.Add(2*time.Second)); got != 0 {
		t.Fatalf("after 1s remaining = %v, want 0", got)
	}

	code, _, progress := preparingPhaseInfo(preparingViewProps{
		Ready:   true,
		ShownAt: base,
	}, base.Add(time.Second))
	if code != "HISTORY_LOAD" || progress < 0.99 {
		t.Fatalf("ready at 1s = (%q, %.2f), want (HISTORY_LOAD, 1.00)", code, progress)
	}
}

func countDistinctPixels(img image.Image) int {
	b := img.Bounds()
	seen := make(map[color.RGBA]struct{})
	for y := b.Min.Y; y < b.Max.Y; y += 3 {
		for x := b.Min.X; x < b.Max.X; x += 3 {
			c := color.RGBAModel.Convert(img.At(x, y)).(color.RGBA)
			seen[c] = struct{}{}
			if len(seen) >= 16 {
				return len(seen)
			}
		}
	}
	return len(seen)
}
