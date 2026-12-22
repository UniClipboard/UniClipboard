package desktopkit

import (
	"image/color"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestActivityRailMatchedTransitionAndSwitch(t *testing.T) {
	for _, layout := range []struct {
		name    string
		compact bool
	}{{"docked", false}, {"compact", true}} {
		t.Run(layout.name, func(t *testing.T) {
			active := ui.NewSignal("History")
			kit := Kit{Dark: true}
			view := func() {
				kit.Apply()
				var root ui.Element
				if layout.compact {
					root = ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill))
				} else {
					root = ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill))
				}
				root.Children(func() {
					kit.ActivityRail(ActivityRailProps{
						ReadItems: func() (top, bottom []ActivityRailItem) {
							return []ActivityRailItem{
								{ID: "history", Label: "History", Icon: IconHistory, Active: active.Get() == "History"},
								{ID: "devices", Label: "Devices", Icon: IconDevices, Active: active.Get() == "Devices"},
								{ID: "plugins", Label: "Plugins", Icon: IconPlugins, Active: active.Get() == "Plugins"},
								{ID: "audit", Label: "Audit Log", Icon: IconShield, Active: active.Get() == "Audit Log"},
							}, []ActivityRailItem{
								{ID: "settings", Label: "Settings", Icon: IconGear, Active: active.Get() == "Settings"},
							}
						},
						CompactStrip: layout.compact,
					})
				})
			}
			tester := ui.NewTesterWith(view, 320, 480, ui.TesterOptions{Dark: true})
			tester.Frame()
			pixel := func(label string) color.RGBA {
				t.Helper()
				button, ok := tester.AccessByRole(ui.RoleButton, label)
				if !ok {
					t.Fatalf("missing %s button", label)
				}
				bounds := button.Bounds
				return tester.Image().RGBAAt(int(bounds.X)+9, int(bounds.Y+bounds.H/2))
			}
			selected, idle := pixel("History"), pixel("Devices")
			if selected == idle {
				t.Fatal("initial selection is missing")
			}
			active.Set("Devices")
			tester.Frame()
			if pixel("Devices") != idle {
				t.Fatal("top selection should start at its previous position")
			}
			tester.Advance(220 * time.Millisecond)
			if pixel("Devices") != selected {
				t.Fatal("top selection did not reach Devices")
			}
			for _, workspace := range []string{"Devices", "History", "Plugins", "Audit Log"} {
				active.Set(workspace)
				tester.Frame()
				tester.Advance(220 * time.Millisecond)
				active.Set("Settings")
				tester.Frame()
				if pixel("Settings") != selected || pixel(workspace) != idle {
					t.Fatalf("Settings selection should appear immediately from %s", workspace)
				}
				active.Set(workspace)
				tester.Frame()
				if pixel(workspace) != selected || pixel("Settings") != idle {
					t.Fatalf("%s selection should appear immediately from Settings", workspace)
				}
			}
		})
	}
}

func TestActivityRailSwitchDoesNotRebuildViewDuringSlide(t *testing.T) {
	active := ui.NewSignal("history")
	builds := 0
	k := Kit{Dark: false}
	view := func() {
		builds++
		k.Apply()
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			k.ActivityRail(ActivityRailProps{
				Label: "工作区",
				ReadItems: func() (top, bottom []ActivityRailItem) {
					return []ActivityRailItem{
						{ID: "history", Label: "历史", Icon: IconHistory, Active: active.Get() == "history"},
						{ID: "devices", Label: "设备", Icon: IconDevices, Active: active.Get() == "devices"},
						{ID: "plugins", Label: "插件", Icon: IconPlugins, Active: active.Get() == "plugins"},
					}, []ActivityRailItem{
						{ID: "settings", Label: "设置", Icon: IconGear, Active: active.Get() == "settings"},
					}
				},
				OnSelect: active.Set,
			})
		})
	}

	tt := ui.NewTesterWith(view, 320, 480, ui.TesterOptions{})
	deviceBtn, ok := tt.AccessByRole(ui.RoleButton, "设备")
	if !ok {
		t.Fatal("设备 button missing")
	}
	tt.ClickAt(ui.Point{X: deviceBtn.Bounds.X + deviceBtn.Bounds.W/2, Y: deviceBtn.Bounds.Y + deviceBtn.Bounds.H/2})
	if active.Peek() != "devices" {
		t.Fatalf("expected active=devices, got %q", active.Peek())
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
		view := func() {
			k.Apply()
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				k.ActivityRail(ActivityRailProps{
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
		iconSize := k.ShellChrome().ActivityIconSize
		if compact {
			iconSize = 16
		}
		bottomStart := int(b.Y + (b.H+iconSize)/2 + 2)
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
			tt.MoveTo(ui.Point{X: sb.X + sb.W/2, Y: sb.Y + sb.H/2})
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
