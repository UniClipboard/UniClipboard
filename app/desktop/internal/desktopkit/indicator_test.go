package desktopkit

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func scenarioCompositionIndicators(t *testing.T) {
	layEach(t, func(t *testing.T, k Kit) {
		v := 40.0
		view := func() {
			k.Apply()
			ui.Column().Style(s.Padding(20), s.Gap(8)).Children(func() {
				k.ProgressBar(ProgressBarProps{Label: "Prog", Value: &v})
				k.ProgressBar(ProgressBarProps{Label: "Indet"})
				k.Badge(BadgeProps{Count: 3, Label: "unread"})
				k.ColorDot(ColorDotProps{Color: "red", Label: "Dot"})
				for i, kd := range []ContentKind{} {
					_ = i
					_ = kd
				}
				k.KindBadge(KindBadgeProps{Label: "Kind", Variant: KindPill})
			})
		}
		tt := compositionTester(t, view, 300, 300)
		for _, n := range []string{"Prog", "Indet", "Dot"} {
			if _, ok := tt.AccessNamed(n); !ok {
				t.Errorf("%s not exposed", n)
			}
		}
		if bg, ink := k.TagTint("#336699"); bg.A == 0 || ink.A == 0 {
			t.Fatal("custom tint empty")
		}
	})
}

func scenarioCompositionIconsAndText(t *testing.T) {
	layEach(t, func(t *testing.T, k Kit) {
		view := func() {
			k.Apply()
			ui.Column().Style(s.Padding(20)).Children(func() {
				for name := range iconGlyph {
					k.Icon(name, 16)
				}
				for _, r := range []TextRole{} {
					_ = r
				}
				k.Text("Hello", TextProps{Emphasized: true})
				k.Text("Mono", TextProps{Monospace: true, Truncate: true})
			})
		}
		tt := compositionTester(t, view, 400, 400)
		if !tt.HasText("Hello") || !tt.HasText("Mono") {
			t.Fatal("text missing")
		}
		for name, g := range iconGlyph {
			if _, ok := glyphs[g]; !ok {
				t.Errorf("icon %q lacks glyph %q", name, g)
			}
		}
	})
}

func scenarioCompositionSurface(t *testing.T) {
	layEach(t, func(t *testing.T, k Kit) {
		for _, vib := range []bool{false, true} {
			view := func() {
				k.UiRoot(func() {
					ui.Row().Children(func() {
						k.Surface(RegionSidebar).Style(s.Width(100)).Children(func() { ui.Text("Side") })
						k.Surface(RegionContent).Style(s.Grow(1)).Children(func() { ui.Text("Main") })
					})
				})
			}
			tt := compositionTester(t, view, 400, 300)
			tt.SetVibrancy(vib)
			tt.Frame()
			if !tt.HasText("Side") || !tt.HasText("Main") {
				t.Fatalf("vibrancy=%v: missing text", vib)
			}
		}
	})
}
