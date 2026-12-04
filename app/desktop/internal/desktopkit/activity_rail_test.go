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

func TestActivityRailIconOnlyWithoutIndicatorBar(t *testing.T) {
	items := []ActivityRailItem{
		{ID: "history", Label: "历史", Icon: IconHistory, Active: true},
		{ID: "devices", Label: "设备", Icon: IconDevices},
		{ID: "plugins", Label: "插件", Icon: IconPlugins},
		{ID: "audit", Label: "审计日志", Icon: IconShield},
	}
	bottom := []ActivityRailItem{
		{ID: "settings", Label: "设置", Icon: IconGear, ShortcutHint: "⌘,"},
	}

	for _, compact := range []bool{false, true} {
		k := Kit{Dark: true}
		view := func(c *ui.Context) {
			k.Apply(c)
			ui.Row(c).Fill().Children(func() {
				k.ActivityRail(c, ActivityRailProps{
					Label:        "工作区",
					TopItems:     items,
					BottomItems:  bottom,
					CompactStrip: compact,
				})
			})
		}

		tt := ui.NewTesterWith(view, 320, 480, ui.TesterOptions{Dark: true})
		for _, want := range []string{"历史", "设备", "插件", "审计日志", "设置"} {
			if _, ok := tt.AccessByRole(ui.RoleButton, want); !ok {
				t.Fatalf("compact=%v: expected accessible button %q", compact, want)
			}
		}

		img := tt.Image()
		// Verify no visible label text is painted below the centered icon on an inactive button.
		auditBtn, _ := tt.AccessByRole(ui.RoleButton, "审计日志")
		b := auditBtn.Bounds
		railBg := img.RGBAAt(int(b.X)+2, int(b.Y)+2)
		bottomStart := int(b.Y + b.H - 10)
		bottomEnd := int(b.Y + b.H - 2)
		for y := bottomStart; y < bottomEnd; y++ {
			for x := int(b.X) + 2; x < int(b.X+b.W)-2; x++ {
				if got := img.RGBAAt(x, y); got != railBg {
					t.Fatalf("compact=%v: unexpected label pixel inside bottom strip of 审计日志 at (%d,%d): got %v, want rail bg %v", compact, x, y, got, railBg)
				}
			}
		}

		if !compact {
			histBtn, _ := tt.AccessByRole(ui.RoleButton, "历史")
			hb := histBtn.Bounds
			// Left margin outside the active 44x44 selection capsule must stay clean
			// rail background with no vertical accent indicator bar.
			for y := int(hb.Y); y < int(hb.Y+hb.H); y++ {
				for x := 0; x < int(hb.X)-1; x++ {
					if got := img.RGBAAt(x, y); got != railBg {
						t.Fatalf("unexpected indicator pixel at (%d,%d): got %v, want rail bg %v", x, y, got, railBg)
					}
				}
			}

			// Hovering a docked rail button must show its tooltip to the right, not above.
			setBtn, _ := tt.AccessByRole(ui.RoleButton, "设置")
			sb := setBtn.Bounds
			tt.Move(sb.X+sb.W/2, sb.Y+sb.H/2)
			tt.Advance(2 * time.Second)
			tipRect, ok := tt.Find("设置 (⌘,)")
			if !ok {
				t.Fatalf("expected right-side tooltip on hover, texts=%v", tt.Texts())
			}
			if tipRect.X < sb.X+sb.W {
				t.Fatalf("expected tooltip to the right of rail button: tip=%+v btn=%+v", tipRect, sb)
			}
			if tipRect.Y+tipRect.H <= sb.Y || tipRect.Y >= sb.Y+sb.H {
				t.Fatalf("expected tooltip vertically aligned beside rail button (not above/below): tip=%+v btn=%+v", tipRect, sb)
			}
		}
	}
}
