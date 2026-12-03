package desktopkit

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestActivityRailMatchedTransitionAndSwitch(t *testing.T) {
	active := "history"
	k := Kit{Dark: true}
	view := func(c *ui.Context) {
		k.Apply(c)
		ui.Row(c).Fill().Children(func() {
			if clicked := k.ActivityRail(c, ActivityRailProps{
				Label: "工作区",
				TopItems: []ActivityRailItem{
					{ID: "history", Label: "历史", Icon: IconHistory, Active: active == "history"},
					{ID: "devices", Label: "设备", Icon: IconDevices, Badge: "2", BadgeTone: StatusCritical, Active: active == "devices"},
					{ID: "plugins", Label: "插件", Icon: IconPlugins, Active: active == "plugins"},
				},
				BottomItems: []ActivityRailItem{
					{ID: "settings", Label: "设置", Icon: IconGear, Active: active == "settings"},
				},
			}); clicked != "" {
				active = clicked
			}
		})
	}

	tt := ui.NewTesterWith(view, 320, 480, ui.TesterOptions{Dark: true})
	histBtn, ok := tt.AccessByRole(ui.RoleButton, "历史")
	if !ok || !histBtn.Checked {
		t.Fatalf("expected 历史 selected initially: ok=%v btn=%+v", ok, histBtn)
	}

	// Click bottom Settings item and step through the 220ms matched transition.
	setBtn, ok := tt.AccessByRole(ui.RoleButton, "设置")
	if !ok {
		t.Fatal("设置 button missing")
	}
	tt.ClickAt(setBtn.Bounds.X+setBtn.Bounds.W/2, setBtn.Bounds.Y+setBtn.Bounds.H/2)
	tt.Advance(80 * time.Millisecond)
	if active != "settings" {
		t.Fatalf("expected active=settings, got %q", active)
	}
	midFrame := tt.Image()
	tt.Advance(220 * time.Millisecond)
	endFrame := tt.Image()

	// Verify animation progressed between mid-flight (80ms) and settled (300ms).
	changed := 0
	b := endFrame.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y += 4 {
		for x := 0; x < ActivityRailWidth; x += 2 {
			if midFrame.RGBAAt(x, y) != endFrame.RGBAAt(x, y) {
				changed++
			}
		}
	}
	if changed == 0 {
		t.Fatal("expected ActivityRail matched transition to animate pixels between 80ms and settled frame")
	}
}

func TestActivityRailSwitchDoesNotRebuildViewDuringSlide(t *testing.T) {
	active := "history"
	builds := 0
	k := Kit{Dark: false}
	view := func(c *ui.Context) {
		builds++
		k.Apply(c)
		ui.Row(c).Fill().Children(func() {
			if clicked := k.ActivityRail(c, ActivityRailProps{
				Label: "工作区",
				TopItems: []ActivityRailItem{
					{ID: "history", Label: "历史", Icon: IconHistory, Active: active == "history"},
					{ID: "devices", Label: "设备", Icon: IconDevices, Active: active == "devices"},
					{ID: "plugins", Label: "插件", Icon: IconPlugins, Active: active == "plugins"},
				},
				BottomItems: []ActivityRailItem{
					{ID: "settings", Label: "设置", Icon: IconGear, Active: active == "settings"},
				},
			}); clicked != "" {
				active = clicked
			}
		})
	}

	tt := ui.NewTesterWith(view, 320, 480, ui.TesterOptions{})
	setBtn, ok := tt.AccessByRole(ui.RoleButton, "设置")
	if !ok {
		t.Fatal("设置 button missing")
	}
	tt.ClickAt(setBtn.Bounds.X+setBtn.Bounds.W/2, setBtn.Bounds.Y+setBtn.Bounds.H/2)
	if active != "settings" {
		t.Fatalf("expected active=settings, got %q", active)
	}
	buildsAfterClick := builds
	tt.Advance(400 * time.Millisecond)
	if builds != buildsAfterClick {
		t.Fatalf("expected paint-only rail slide with 0 extra view builds, got %d extra builds", builds-buildsAfterClick)
	}
}
