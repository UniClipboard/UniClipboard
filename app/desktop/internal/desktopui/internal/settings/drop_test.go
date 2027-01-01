package settings

import (
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/preferences"
)

func TestDropSettingWrites(t *testing.T) {
	alt := "Alt"
	if runtime.GOOS == "darwin" {
		alt = "Option"
	}
	for _, tc := range []struct {
		control, option string
		want            preferences.DesktopDrop
	}{
		{"中", "轻", preferences.DesktopDrop{ShakeStrength: "light", Enabled: true, Key: "alt", HoldMS: 500}},
		{"中", "重", preferences.DesktopDrop{ShakeStrength: "strong", Enabled: true, Key: "alt", HoldMS: 500}},
		{alt, "Shift", preferences.DesktopDrop{ShakeStrength: "medium", Enabled: true, Key: "shift", HoldMS: 500}},
		{"500 ms", "750 ms", preferences.DesktopDrop{ShakeStrength: "medium", Enabled: true, Key: "alt", HoldMS: 750}},
		{"甩动光标", "", preferences.DesktopDrop{ShakeStrength: "medium", Enabled: true, Key: "alt", HoldMS: 500, DisableShake: true}},
		{"长按按键", "", preferences.DesktopDrop{ShakeStrength: "medium", Enabled: true, Key: "alt", HoldMS: 500, DisableHold: true}},
		{"启用闪传", "", preferences.DesktopDrop{ShakeStrength: "medium", Key: "alt", HoldMS: 500}},
	} {
		t.Run(tc.control, func(t *testing.T) {
			cfg := config.Default()
			d := fixturePage(t, config.State{Config: cfg}, nil)
			if d.showWaylandShortcutExport() {
				t.Skip("Drop requires X11")
			}
			d.host.Native.OpenDrop = func() { t.Fatal("opened during save") }
			var writes []preferences.DesktopDrop
			current := cfg.Desktop.Drop
			rev := ui.NewSignal(0)
			k := desktopkit.Kit{}
			tt := ui.NewTesterWith(func() {
				k.UiRoot(func() {
					ui.DynamicOn(rev.Get, func(int) {
						d.dropSettings(k, &current, func() {
							writes = append(writes, current)
							d.busy = true
							d.busySince = time.Now().Add(time.Second)
							rev.Set(1)
						})
					})
				})
			}, 600, 580, ui.TesterOptions{ReduceMotion: true})
			defer tt.Close()
			button := func() ui.Rect {
				el, ok := tt.AccessByRole(ui.RoleButton, "打开闪传")
				if !ok || el.Disabled == current.Enabled {
					t.Fatal("unexpected open button state")
				}
				return el.Bounds
			}
			before := button()
			click := func(v string) {
				if err := tt.Click(v); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
			}
			if tc.option != "" {
				click(tc.control)
				click(tc.option)
			} else {
				el, ok := tt.AccessByRole(ui.RoleSwitch, tc.control)
				if !ok {
					t.Fatal("missing switch")
				}
				tt.ClickAt(el.Bounds.Center())
				tt.Frame()
			}
			for i := range 3 {
				if current != tc.want || len(writes) != 1 || writes[0] != tc.want || button() != before {
					t.Fatalf("frame %d: writes=%v current=%v", i, writes, current)
				}
				if i == 0 {
					tt.ClickAt(before.Center())
					el, _ := tt.AccessByRole(ui.RoleSwitch, "启用闪传")
					tt.ClickAt(el.Bounds.Center())
				}
				if i == 1 {
					d.busy = false
					rev.Set(2)
				}
				tt.Frame()
			}
		})
	}
}
