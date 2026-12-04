package desktopkit

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestSnappyMorphBoxSpringAndReducedMotion(t *testing.T) {
	t.Run("spring-interpolates-2d", func(t *testing.T) {
		target := MorphBox{Width: 320, Height: 44, Radius: 22}
		var got MorphBox
		view := func(c *ui.Context) {
			box := ui.Box(c.Key("morph"))
			got = SnappyMorphBox(box, "test.morph", target, c.Preferences().ReduceMotion)
		}
		tt := ui.NewTesterWith(view, 500, 400, ui.TesterOptions{})
		if got != target {
			t.Fatalf("first frame should jump to target: got=%+v want=%+v", got, target)
		}

		// Expand to 2D sheet geometry.
		target = MorphBox{Width: 368, Height: 296, Radius: 18}
		tt.Frame()
		tt.Advance(60 * time.Millisecond)
		if got.Width <= 320 || got.Height <= 44 || got.Radius >= 22 {
			t.Fatalf("expected spring progression at 60ms, got=%+v", got)
		}

		// Settle after spring completes.
		tt.Advance(800 * time.Millisecond)
		if got.Width < 367 || got.Width > 369 || got.Height < 295 || got.Height > 297 {
			t.Fatalf("expected settled target, got=%+v want=%+v", got, target)
		}
	})

	t.Run("reduce-motion-jumps-immediately", func(t *testing.T) {
		target := MorphBox{Width: 320, Height: 44, Radius: 22}
		var got MorphBox
		view := func(c *ui.Context) {
			box := ui.Box(c.Key("morph"))
			got = SnappyMorphBox(box, "test.morph", target, c.Preferences().ReduceMotion)
		}
		tt := ui.NewTesterWith(view, 500, 400, ui.TesterOptions{
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		target = MorphBox{Width: 368, Height: 296, Radius: 18}
		tt.Frame()
		if got != target {
			t.Fatalf("reduce-motion should jump immediately: got=%+v want=%+v", got, target)
		}
	})
}

func TestSnappyErrorShake(t *testing.T) {
	seq := 0
	builds := 0
	var offset float32
	view := func(c *ui.Context) {
		builds++
		box := ui.Box(c.Key("shake"))
		offset = SnappyErrorShake(box, "err", seq, c.Preferences().ReduceMotion)
	}
	tt := ui.NewTesterWith(view, 300, 200, ui.TesterOptions{})
	if offset != 0 {
		t.Fatalf("initial shake offset=%v, want 0", offset)
	}
	buildsAtRest := builds
	tt.Advance(500 * time.Millisecond)
	if builds != buildsAtRest {
		t.Fatalf("expected 0 view builds while shake is idle, got %d extra builds", builds-buildsAtRest)
	}
	seq = 1
	tt.Frame()
	if offset == 0 {
		t.Fatalf("expected non-zero shake offset on error seq increment")
	}
	tt.Advance(800 * time.Millisecond)
	if offset != 0 {
		t.Fatalf("expected shake to settle back to 0, got %v", offset)
	}
}

func TestDetailSwitchProgressAndReducedMotion(t *testing.T) {
	t.Run("animates-on-key-change", func(t *testing.T) {
		active := "trace-a"
		var got float32
		view := func(c *ui.Context) {
			stage := ui.Column(c.Key("stage")).Grow(1)
			got = DetailSwitchProgress(stage, "detail", active, c.Preferences().ReduceMotion)
			stage.Children(func() {
				content := ui.Box(c.Key(active)).Size(100, 40)
				ApplyDetailSwitchMotion(content, got)
			})
		}
		tt := ui.NewTesterWith(view, 400, 300, ui.TesterOptions{})
		if got != 1 {
			t.Fatalf("first frame should start settled at 1, got %v", got)
		}

		active = "trace-b"
		tt.Frame()
		if got >= 0.999 {
			t.Fatalf("expected switch to reset progress below 1, got %v", got)
		}
		tt.Advance(60 * time.Millisecond)
		mid := got
		if mid <= 0 || mid >= 1 {
			t.Fatalf("expected mid-flight progress in (0,1), got %v", mid)
		}
		tt.Advance(300 * time.Millisecond)
		if got < 0.999 {
			t.Fatalf("expected progress to settle at 1, got %v", got)
		}
	})

	t.Run("reduce-motion-jumps-immediately", func(t *testing.T) {
		active := "trace-a"
		var got float32
		view := func(c *ui.Context) {
			stage := ui.Column(c.Key("stage")).Grow(1)
			got = DetailSwitchProgress(stage, "detail", active, c.Preferences().ReduceMotion)
		}
		tt := ui.NewTesterWith(view, 400, 300, ui.TesterOptions{
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		active = "trace-b"
		tt.Frame()
		if got != 1 {
			t.Fatalf("reduce-motion should jump immediately to 1, got %v", got)
		}
	})
}
