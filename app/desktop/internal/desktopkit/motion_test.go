package desktopkit

import (
	"image"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestSnappySpringAndReducedMotion(t *testing.T) {
	type geometry struct {
		width, height, radius float32
	}
	initial := geometry{320, 44, 22}
	expanded := geometry{368, 296, 18}
	for _, tc := range []struct {
		name         string
		reduceMotion bool
	}{
		{name: "spring-interpolates-2d"},
		{name: "reduce-motion-jumps-immediately", reduceMotion: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := ui.NewSignal(initial)
			view := func() {
				ui.Column().Children(func() {
					ui.Box().Style(
						s.Background(s.Hex("#ff00ff")),
						s.Width(func() float32 { return target.Get().width }),
						s.Height(func() float32 { return target.Get().height }),
						snappyMorphGeometry(func() float32 { return target.Get().radius }),
					)
				})
			}
			tt := ui.NewTesterWith(view, 500, 400, ui.TesterOptions{ReduceMotion: tc.reduceMotion})
			start, startInset := springBoxShape(tt.Image())
			if start.Size() != image.Pt(320, 44) {
				t.Fatalf("initial box bounds=%v, want 320×44", start)
			}

			target.Set(expanded)
			tt.Frame()
			if tc.reduceMotion {
				if got, inset := springBoxShape(tt.Image()); got.Size() != image.Pt(368, 296) || inset >= startInset {
					t.Fatalf("reduced motion box=%v with corner inset %d, want 368×296 with a smaller corner immediately", got, inset)
				}
				return
			}

			tt.Advance(60 * time.Millisecond)
			mid, midInset := springBoxShape(tt.Image())
			if mid.Dx() <= 320 || mid.Dx() >= 368 || mid.Dy() <= 44 || mid.Dy() >= 296 {
				t.Fatalf("expected intermediate spring geometry at 60ms, got %v", mid)
			}

			tt.Advance(800 * time.Millisecond)
			end, endInset := springBoxShape(tt.Image())
			if startInset <= endInset || midInset <= endInset || midInset > startInset {
				t.Fatalf("corner inset should interpolate toward a smaller radius, got %d → %d → %d", startInset, midInset, endInset)
			}
			if end.Size() != image.Pt(368, 296) {
				t.Fatalf("settled box bounds=%v, want 368×296", end)
			}
		})
	}
}

func springBoxShape(img *image.RGBA) (image.Rectangle, int) {
	var bounds image.Rectangle
	for y := img.Rect.Min.Y; y < img.Rect.Max.Y; y++ {
		for x := img.Rect.Min.X; x < img.Rect.Max.X; x++ {
			if springBoxInk(img, x, y) {
				bounds = bounds.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	for x := bounds.Min.X; x < bounds.Max.X; x++ {
		if springBoxInk(img, x, bounds.Min.Y) {
			return bounds, x - bounds.Min.X
		}
	}
	return bounds, 0
}

func springBoxInk(img *image.RGBA, x, y int) bool {
	pixel := img.RGBAAt(x, y)
	return pixel.R > 180 && pixel.B > 180 && pixel.G < 100
}

func TestSnappyErrorShake(t *testing.T) {
	seq := ui.NewSignal(3)
	builds := 0
	var offset *ui.Animated
	tt := ui.NewTesterWith(func() {
		builds++
		offset = snappyErrorShake(seq.Get)
		ui.Box().Style(ui.LivePose(ui.AnimatedPose{X: offset}))
	}, 300, 200, ui.TesterOptions{})
	if got := offset.Peek(); got != 0 {
		t.Fatalf("initial shake offset=%v, want 0", got)
	}
	if tt.FrameRequested() {
		t.Fatal("initial sequence scheduled a shake")
	}
	seq.Set(4)
	tt.Frame()
	if got := offset.Peek(); got == 0 {
		t.Fatal("expected non-zero shake offset on error seq increment")
	}
	tt.Advance(800 * time.Millisecond)
	if got := offset.Peek(); got != 0 {
		t.Fatalf("expected shake to settle back to 0, got %v", got)
	}
	if builds != 1 || tt.FrameRequested() {
		t.Fatalf("settled shake rebuilt %d times or still requests frames", builds-1)
	}
}

func TestDetailSwitchProgressAndReducedMotion(t *testing.T) {
	for _, tc := range []struct {
		name         string
		reduceMotion bool
	}{
		{name: "animates-on-key-change"},
		{name: "reduce-motion-jumps-immediately", reduceMotion: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			active := ui.NewSignal("trace-a")
			var progress *ui.Animated
			view := func() {
				progress = DetailSwitchProgress(active.Get)
				stage := ui.Column().Key("stage").Style(s.Grow(1))
				stage.Children(func() {
					ui.DynamicOn(active.Get, func(key string) {
						content := ui.Box().Key(key).Style(s.Width(100), s.Height(40))
						ApplyDetailSwitchMotion(content, progress)
					})
				})
			}
			tt := ui.NewTesterWith(view, 400, 300, ui.TesterOptions{ReduceMotion: tc.reduceMotion})
			if got := progress.Peek(); got != 1 {
				t.Fatalf("initial progress=%v, want 1", got)
			}

			active.Set("trace-b")
			tt.Frame()
			got := progress.Peek()
			if tc.reduceMotion {
				if got != 1 {
					t.Fatalf("reduced motion progress=%v, want 1 immediately", got)
				}
				return
			}
			if got >= 0.999 {
				t.Fatalf("expected switch to reset progress below 1, got %v", got)
			}
			tt.Advance(60 * time.Millisecond)
			if mid := progress.Peek(); mid <= 0 || mid >= 1 {
				t.Fatalf("expected mid-flight progress in (0,1), got %v", mid)
			}
			tt.Advance(300 * time.Millisecond)
			if got := progress.Peek(); got < 0.999 {
				t.Fatalf("expected progress to settle at 1, got %v", got)
			}
		})
	}
}
