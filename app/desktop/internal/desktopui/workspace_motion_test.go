package desktopui

import (
	"testing"
	"time"

	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"

	"github.com/egoist/mygo/ui"
)

func TestWorkspaceMotion(t *testing.T) {
	d := newFixtureDesktop(t, "history", "light")
	tt := ui.NewTesterWith(func() { d.view() }, 1100, 720, ui.TesterOptions{})
	t.Cleanup(tt.Close)
	waitFixtureHistoryPreviews(t, tt, d)
	tt.Advance(time.Second)
	button := func(name string) ui.Rect {
		n, ok := tt.AccessByRole(ui.RoleButton, d.tr(name))
		if !ok {
			t.Fatalf("missing %q", name)
		}
		return n.Bounds
	}
	h, b := button("历史"), button("设备")
	p := ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}
	tt.MoveTo(p)
	x, y := int(b.X+7), int(p.Y)
	mid := int((h.Y + h.H + b.Y) / 2)
	gap := tt.Image().RGBAAt(x, mid)
	hover := tt.Image().RGBAAt(x, y)
	tt.PressButton(p, 0, 1)
	if tt.Image().RGBAAt(x, y) != hover || button("设备") != b || d.page != "history" {
		t.Error("press must preserve the hover background and target until navigation")
	}
	saveOptionalCapture(t, tt, "press")
	tt.ReleaseButton(p, 0)
	if d.page != "devices" {
		t.Fatal("navigation did not commit")
	}

	saveOptionalCapture(t, tt, "start")
	tt.Advance(32 * time.Millisecond)
	saveOptionalCapture(t, tt, "moving")
	if tt.Image().RGBAAt(x, mid) == gap {
		t.Error("selection skipped the gap on workspace remount")
	}
	tt.Advance(180 * time.Millisecond)
	saveOptionalCapture(t, tt, "settled")
	if button("设备") != b || tt.Image().RGBAAt(x, mid) != gap {
		t.Error("rail did not settle at fixed bounds")
	}
}

func TestFavoriteReleaseSurvivesWriteback(t *testing.T) {
	d := newFixtureDesktop(t, "history", "dark")
	tt := ui.NewTesterWith(func() { d.view() }, 1100, 720, ui.TesterOptions{Dark: true})
	t.Cleanup(tt.Close)
	waitFixtureHistoryPreviews(t, tt, d)
	before, after := "收藏", "取消收藏"
	if d.live.Browse.Current().Pinned {
		before, after = after, before
	}
	btn, ok := tt.AccessByRole(ui.RoleButton, before)
	if !ok {
		t.Fatal("missing favorite button")
	}
	p := btn.Bounds.Center()
	tt.Press(p, 0)
	tt.Advance(220 * time.Millisecond)
	down, _ := tt.AccessByRole(ui.RoleButton, before)
	tt.Release(p)
	tt.Advance(40 * time.Millisecond)
	returning, ok := tt.AccessByRole(ui.RoleButton, after)
	if !ok {
		returning, _ = tt.AccessByRole(ui.RoleButton, before)
	}
	if returning.Bounds.W <= down.Bounds.W || returning.Bounds.W >= btn.Bounds.W {
		t.Fatalf("release snapped: %v -> %v -> %v", btn.Bounds, down.Bounds, returning.Bounds)
	}
	proof.WaitView(t, tt, func() bool { _, ok := tt.AccessByRole(ui.RoleButton, after); return ok && !d.live.Busy })
	tt.Advance(200 * time.Millisecond)
	settled, _ := tt.AccessByRole(ui.RoleButton, after)
	if settled.Bounds != btn.Bounds {
		t.Fatalf("favorite moved: %v -> %v", btn.Bounds, settled.Bounds)
	}
}
