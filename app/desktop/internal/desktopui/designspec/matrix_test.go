package designspec

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestLayoutBoundsPreservesVisibleBounds(t *testing.T) {
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(80), s.Height(30), s.Overflow(s.Clip)).Children(func() {
			for _, name := range []string{"full", "partial", "hidden"} {
				ui.Box().Role(ui.RoleButton).Label(name).Style(s.Width(80), s.Height(20), s.NoShrink(true))
			}
		})
	}, 160, 120)
	defer tt.Close()
	visible := tt.AccessAll()
	layout := LayoutBounds(visible)
	contrast := contrastNodes(visible, Viewport{Height: 30})
	if len(layout) != 3 {
		t.Fatalf("got %d nodes, want 3 buttons", len(layout))
	}
	for i, height := range []float32{20, 10, 0} {
		want := ui.Rect{Y: float32(i * 20), W: 80, H: 20}
		if layout[i].Bounds != want || layout[i].Offscreen != (height == 0) {
			t.Errorf("layout %s = %v, offscreen %v", layout[i].Name, layout[i].Bounds, layout[i].Offscreen)
		}
		if visible[i].Bounds.H != height || visible[i].Offscreen != (height == 0) {
			t.Errorf("visible %s = %v, offscreen %v", visible[i].Name, visible[i].Bounds, visible[i].Offscreen)
		}
		if contrast[i].Bounds != visible[i].Bounds || contrast[i].Offscreen != (i > 0) {
			t.Errorf("contrast %s = %v, offscreen %v", contrast[i].Name, contrast[i].Bounds, contrast[i].Offscreen)
		}
	}
}
