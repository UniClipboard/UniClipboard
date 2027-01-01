package desktopui

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/wayland"
	"github.com/uniclipboard/unic/internal/preferences"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	"github.com/uniclipboard/unic/app/desktop/internal/keycap"
	"github.com/uniclipboard/unic/internal/desktopkeys"
)

// A hold must be reachable from the existing add and edit controls. Only a
// valid, confirmed draft may replace a binding in the local configuration.
func scenarioSettingsShortcutEditor(t *testing.T) {
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("XDG_SESSION_TYPE", "x11")
	for _, tc := range []struct {
		locale, theme string
		width         float32
	}{
		{"zh-CN", "light", 1100},
		{"de", "dark", 640},
		{"en", "light", 640},
		{"ja", "dark", 640},
		{"pt-BR", "light", 640},
		{"ru", "dark", 640},
	} {
		t.Run(tc.locale, func(t *testing.T) {
			data := fixtures.Desktop(tc.theme)
			data.Config.Desktop.Language = tc.locale
			if tc.locale == "zh-CN" {
				data.Config.Desktop.Shortcuts = map[string][]string{
					desktopkeys.ShowMain:      {"f7"},
					desktopkeys.ShowFavorites: {"hold:f8:2s"},
				}
			}
			data.Status.Pending = nil
			d := openFixtureDesktop(t, "settings", data).d
			d.settings.Select("shortcuts")
			view := ui.NewTesterWith(func() { d.view() }, tc.width, 600, ui.TesterOptions{
				Dark: tc.theme == "dark", Preferences: ui.Preferences{ReduceMotion: true},
			})
			view.SetScale(2)
			view.Frame()
			proof.Capture(t, view)
			captureLiveFrame(t, view, "bindings-"+tc.locale)
			d.settings.SetWaylandExport(func(preferences.Desktop, wayland.Compositor) wayland.Export { return wayland.Export{} })
			d.publishView()
			view.Frame()
			if !view.HasText(d.tr("Wayland 不支持悬浮栈临时快捷键。请使用悬浮栈控制栏粘贴。")) || view.HasText(d.tr("粘贴当前项")) {
				t.Fatal("Wayland must explain the control bar instead of offering a temporary paste shortcut")
			}
			view.Scroll(ui.Point{X: tc.width - 160, Y: 370}, 0, 300)
			view.Frame()
			captureLiveFrame(t, view, "wayland-stack-"+tc.locale)
			d.settings.SetWaylandExport(func(preferences.Desktop, wayland.Compositor) wayland.Export {
				return wayland.Export{Compositor: wayland.CompositorHyprland, StackShortcuts: true}
			})
			d.publishView()
			view.Frame()
			if !view.HasText(d.tr("粘贴当前项")) {
				t.Fatal("Hyprland Lua must offer the stack paste shortcut editor")
			}
			captureLiveFrame(t, view, "hyprland-stack-"+tc.locale)
			view.Scroll(ui.Point{X: tc.width - 160, Y: 370}, 0, -300)
			d.settings.SetWaylandExport(nil)
			d.publishView()
			view.Frame()
			node := func(role ui.AccessRole, label string) ui.AccessInfo {
				t.Helper()
				n, ok := view.AccessByRole(role, label)
				r := n.Bounds
				if !ok || n.Offscreen || r.W <= 0 || r.H <= 0 || r.X < 0 || r.Y < 0 || r.X+r.W > tc.width || r.Y+r.H > 600 {
					t.Fatalf("expected visible %v %q, found %v at %v", role, label, ok, r)
				}
				return n
			}
			click := func(role ui.AccessRole, label string) {
				t.Helper()
				n := node(role, label)
				if n.Disabled {
					t.Fatalf("disabled %q", label)
				}
				view.ClickAt(n.Bounds.Center())
				view.Frame()
			}
			commit := func(expected ...string) {
				t.Helper()
				click(ui.RoleButton, d.tr("确认"))
				proof.WaitView(t, view, func() bool { return !d.live.Busy && !d.settings.Recording() })
				state, err := fixtureSession(d.live).Client.Config(t.Context())
				if err != nil || !slices.Equal(state.Config.Desktop.Shortcuts[desktopkeys.TogglePanel], expected) {
					t.Fatalf("unexpected saved alternatives %v, error %v", state.Config.Desktop.Shortcuts[desktopkeys.TogglePanel], err)
				}
			}
			chip := func(label string) { click(ui.RoleButton, d.tr("录制快捷键")+" "+label) }
			mode := d.tr("长按")
			key, seconds := d.tr("按键"), d.tr("时长（秒）")
			preset := data.Config.Desktop.QuickPanelShortcutForPlatform()
			revision := fixtureSession(d.live).Settings.Current().Revision
			chip("+")
			click(ui.RoleToggleButton, mode)
			if got := node(ui.RoleTextField, seconds).Value; got != "0.5" {
				t.Fatalf("new Quick Panel hold starts at %q seconds, want 0.5", got)
			}
			other, ctrl := "Alt", "Ctrl"
			if runtime.GOOS == "darwin" {
				other, ctrl = "Cmd", "⌃"
			}
			for _, name := range []string{other, ctrl} {
				click(ui.RoleButton, fmt.Sprintf(d.tr("%s · %s 秒"), name, "0.5"))
				if node(ui.RolePopUpButton, key).Value != name || node(ui.RoleTextField, seconds).Value != "0.5" || fixtureSession(d.live).Settings.Current().Revision != revision {
					t.Fatalf("recommendation %q did not update only the draft", name)
				}
			}
			edit := func(value string) {
				t.Helper()
				click(ui.RoleTextField, seconds)
				view.Key(ui.Cmd, ui.KeyA)
				view.Type(value)
				view.Frame()
			}
			before := node(ui.RoleButton, d.tr("确认")).Bounds
			// Sample the button fill inside its leading padding, away from text.
			x, y := int((before.X+6)*2), int((before.Y+before.H/2)*2)
			enabled := view.Image().RGBAAt(x, y)
			edit("0")
			if n := node(ui.RoleButton, d.tr("确认")); !n.Disabled || n.Bounds != before {
				t.Fatalf("invalid duration changed confirmation bounds from %v to %v or left it enabled (%v)", before, n.Bounds, !n.Disabled)
			}
			if view.Image().RGBAAt(x, y) == enabled {
				t.Fatal("disabled confirmation still looks enabled")
			}
			click(ui.RoleButton, fmt.Sprintf(d.tr("%s · %s 秒"), ctrl, "0.5"))
			t.Run("recommendations", func(t *testing.T) { proof.Capture(t, view) })
			commit(preset, "hold:ctrl:500ms")
			if tc.locale != "zh-CN" {
				chip(fmt.Sprintf(d.tr("长按 %s %s 秒"), ctrl, "0.5"))
				node(ui.RoleButton, d.tr("移除"))
				node(ui.RoleButton, d.tr("取消"))
				node(ui.RoleButton, d.tr("确认"))
				return
			}
			chip("+")
			click(ui.RoleToggleButton, mode)
			click(ui.RoleButton, ctrl+" · 0.5 秒")
			click(ui.RoleButton, "确认")
			if !view.HasExactText("此快捷键与现有绑定冲突。") || d.live.Busy {
				t.Fatal("duplicate recommendation did not show a conflict")
			}
			click(ui.RoleButton, "取消")
			chip("长按 " + ctrl + " 0.5 秒")
			if !node(ui.RoleToggleButton, mode).Checked || node(ui.RolePopUpButton, key).Value != ctrl || node(ui.RoleTextField, seconds).Value != "0.5" {
				t.Fatal("reopened shortcut lost its hold")
			}
			click(ui.RolePopUpButton, key)
			view.Key(0, ui.KeyEnd)
			view.Key(0, ui.KeyEnter)
			view.Frame()
			if node(ui.RolePopUpButton, key).Value != "9" {
				t.Fatal("keyboard could not reach the last key")
			}
			click(ui.RolePopUpButton, key)
			view.Key(0, ui.KeyHome)
			view.Frame()
			click(ui.RoleListItem, "Shift")
			for _, invalid := range []string{"-1", "2s", "1.2.3"} {
				edit(invalid)
				if !node(ui.RoleButton, "确认").Disabled {
					t.Fatalf("invalid duration %q enabled save", invalid)
				}
			}
			edit("0.75")
			d.publishView()
			view.Frame()
			if node(ui.RoleTextField, seconds).Value != "0.75" || node(ui.RolePopUpButton, key).Value != "Shift" {
				t.Fatal("refresh lost the draft")
			}
			commit(preset, "hold:shift:750ms")
			if strings.Contains(strings.Join(view.Texts(), " "), "hold:") {
				t.Fatal("raw hold syntax was exposed")
			}
			t.Run("saved", func(t *testing.T) { proof.Capture(t, view) })
			chip("长按 Shift 0.75 秒")
			if node(ui.RoleTextField, seconds).Value != "0.75" {
				t.Fatal("fractional seconds did not survive reopening")
			}
			revision = fixtureSession(d.live).Settings.Current().Revision
			edit("1,5")
			if node(ui.RoleButton, "确认").Disabled {
				t.Fatal("comma decimal separator was rejected")
			}
			view.Key(0, ui.KeyEscape)
			view.Frame()
			if d.settings.Recording() || fixtureSession(d.live).Settings.Current().Revision != revision {
				t.Fatal("escape failed to discard the draft")
			}
			chip("+")
			click(ui.RoleToggleButton, mode)
			click(ui.RolePopUpButton, key)
			click(ui.RoleListItem, "Shift")
			click(ui.RoleButton, "确认")
			if !view.HasText("此快捷键与现有绑定冲突。") {
				t.Fatal("duplicate hold was not rejected in the editor")
			}
			click(ui.RoleButton, "取消")
			chip("长按 Shift 0.75 秒")
			click(ui.RoleButton, "移除")
			proof.WaitView(t, view, func() bool { return !d.live.Busy && !d.settings.Recording() })
			state, err := fixtureSession(d.live).Client.Config(t.Context())
			if err != nil || !slices.Equal(state.Config.Desktop.Shortcuts[desktopkeys.TogglePanel], []string{preset}) {
				t.Fatal("removing the hold changed the original shortcut")
			}
			chip("+")
			view.Key(ui.Ctrl|ui.Alt, ui.KeyJ)
			if runtime.GOOS == "darwin" {
				captureLiveFrame(t, view, "recording")
				if !view.HasExactText("⌃") || !view.HasExactText("⌥") || !view.HasExactText("J") {
					t.Fatal("recorded chord must show separate Control, Option and J keys")
				}
			}
			view.Key(0, ui.KeyEnter)
			proof.WaitView(t, view, func() bool { return !d.live.Busy && !d.settings.Recording() })
			if !slices.Equal(fixtureSession(d.live).Settings.Current().Config.Desktop.Shortcuts[desktopkeys.TogglePanel], []string{preset, "ctrl+alt+j"}) {
				t.Fatal("ordinary recording failed")
			}
			if runtime.GOOS == "darwin" {
				captureLiveFrame(t, view, "alternatives")
				left := node(ui.RoleButton, d.tr("录制快捷键")+" "+keycap.Bindings([]string{preset})).Bounds
				right := node(ui.RoleButton, d.tr("录制快捷键")+" ⌃+⌥+J").Bounds
				slash, ok := view.Find("/")
				if !ok || slash.X < left.X+left.W || slash.X+slash.W > right.X || slash.Center().Y < right.Y || slash.Center().Y > right.Y+right.H {
					t.Fatalf("expected a slash between independent shortcuts: %v / %v / %v", left, slash, right)
				}
				chip("⌃+⌥+J")
				if !d.settings.Recording() || !view.HasText(d.tr("移除")) {
					t.Fatal("second shortcut did not open its own editor")
				}
				click(ui.RoleButton, "移除")
				proof.WaitView(t, view, func() bool { return !d.live.Busy && !d.settings.Recording() })
				after, err := fixtureSession(d.live).Client.Config(t.Context())
				if err != nil || !slices.Equal(after.Config.Desktop.Shortcuts[desktopkeys.TogglePanel], []string{preset}) {
					t.Fatal("removing the second shortcut changed the original preset")
				}
			}
			chip("长按 F8 2 秒")
			if node(ui.RoleTextField, seconds).Value != "2" {
				t.Fatal("opening the favorites shortcut replaced its saved duration")
			}
			click(ui.RoleButton, ctrl+" · 0.5 秒")
			if node(ui.RoleTextField, seconds).Value != "0.5" {
				t.Fatal("favorites did not use the Quick Panel suggestion")
			}
			click(ui.RoleButton, "取消")
			chip("F7")
			click(ui.RoleToggleButton, mode)
			node(ui.RoleButton, ctrl+" · 2 秒")
			if node(ui.RoleTextField, seconds).Value != "2" {
				t.Fatal("the main window inherited the Quick Panel duration")
			}
			click(ui.RoleButton, "取消")
			chip("Shift+←")
			if _, found := view.AccessByRole(ui.RoleToggleButton, mode); !d.settings.Recording() || found {
				t.Fatal("a local action offered a hold")
			}
			view.Key(0, ui.KeyEscape)
			view.Frame()
			d.settings.SetWaylandExport(func(preferences.Desktop, wayland.Compositor) wayland.Export { return wayland.Export{} })
			d.publishView()
			view.Frame()
			chip("+")
			click(ui.RoleToggleButton, mode)
			if !node(ui.RoleButton, "确认").Disabled || !view.HasText("Wayland 不支持长按快捷键。") {
				t.Fatal("unsupported session offered an active hold")
			}
			click(ui.RoleButton, "取消")
		})
	}

	t.Run("vim-layout", func(t *testing.T) {
		d := newFixtureDesktop(t, "settings", "light")
		d.settings.Select("shortcuts")
		tt := ui.NewTester(func() { d.view() }, 900, 650)
		t.Cleanup(tt.Close)
		tt.Frame()
		picker, ok := tt.AccessByRole(ui.RolePopUpButton, d.tr("快捷键布局"))
		if !ok || picker.Value != "Default" {
			t.Fatalf("default picker: %v %q", ok, picker.Value)
		}
		tt.ClickAt(picker.Bounds.Center())
		tt.Key(0, ui.KeyEnd)
		tt.Key(0, ui.KeyEnter)
		proof.WaitView(t, tt, func() bool {
			return !d.live.Busy && fixtureSession(d.live).Settings.Current().Config.Desktop.QuickPanelLayout == "vim"
		})
		captureLiveFrame(t, tt, "vim-settings")
		for _, mode := range []string{"INSERT", "VISUAL", "NORMAL"} {
			node, found := tt.AccessByRole(ui.RoleToggleButton, mode)
			if !found || node.Offscreen {
				t.Fatalf("missing %s", mode)
			}
			tt.ClickAt(node.Bounds.Center())
			tt.Frame()
			if active, _ := tt.AccessByRole(ui.RoleToggleButton, mode); !active.Checked || active.Bounds != node.Bounds {
				t.Fatalf("unstable mode %s", mode)
			}
		}
		label := d.tr("录制快捷键") + " " + keycap.Bindings([]string{"y"})
		for range 32 {
			if b, ok := tt.AccessByRole(ui.RoleButton, label); ok && b.Bounds.Y > 80 && b.Bounds.Y < 430 {
				break
			}
			tt.Scroll(ui.Point{X: 650, Y: 370}, 0, 200)
		}
		captureLiveFrame(t, tt, "vim-bindings")
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Key(0, ui.KeyB)
		tt.Key(0, ui.KeyEnter)
		proof.WaitView(t, tt, func() bool { return !d.live.Busy && !d.settings.Recording() })
		client := fixtureSession(d.live).Client
		saved, err := client.Config(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		cfg := saved.Config.Desktop
		if !slices.Equal(cfg.QuickPanelLayouts["vim"].Modes["normal"][desktopkeys.PanelCopy], []string{"b"}) || cfg.Shortcuts[desktopkeys.PanelCopy] != nil {
			t.Fatal("edit did not stay in Vim Normal")
		}
		panel := fixtureLiveQuick(t.Context(), client, "light")
		t.Cleanup(panel.binding.Events.Close)
		waitLiveService(t.Context(), t, "panel reads layout", func() bool {
			panel.Poll()
			return panel.binding.Browse.Loaded && panel.binding.Settings.View().Config.Desktop.QuickPanelLayout == "vim"
		})
		surface := ui.NewTester(panel.Draw, 380, 366)
		t.Cleanup(surface.Close)
		surface.Frame()
		if !surface.HasExactText("N") {
			t.Fatal("panel did not reopen in Normal")
		}
		surface.Key(ui.Shift, ui.KeySlash)
		if !surface.HasExactText(keycap.Bindings([]string{"b"})) {
			t.Fatal("help did not show the saved binding")
		}
		captureLiveFrame(t, surface, "vim-help")
		surface.Key(0, ui.KeyEscape)
		surface.Key(0, ui.KeyI)
		if !surface.HasExactText("I") {
			t.Fatal("panel did not enter Insert")
		}
		captureLiveFrame(t, surface, "vim-insert")
	})
	t.Run("vim-narrow", func(t *testing.T) {
		data := fixtures.Desktop("dark")
		data.Config.Desktop.Language = "ru"
		data.Config.Desktop.QuickPanelLayout = desktopkeys.Vim
		data.Status.Pending = nil
		d := openFixtureDesktop(t, "settings", data).d
		d.settings.Select("shortcuts")
		tt := ui.NewTesterWith(func() { d.view() }, 640, 600, ui.TesterOptions{Dark: true})
		t.Cleanup(tt.Close)
		tt.Frame()
		for _, mode := range []string{"NORMAL", "INSERT", "VISUAL"} {
			n, ok := tt.AccessByRole(ui.RoleToggleButton, mode)
			if !ok || n.Offscreen || n.Bounds.X+n.Bounds.W > 640 || n.Bounds.W <= 0 {
				t.Fatalf("unreachable %s at %v", mode, n.Bounds)
			}
			tt.ClickAt(n.Bounds.Center())
			tt.Frame()
			if active, _ := tt.AccessByRole(ui.RoleToggleButton, mode); !active.Checked || active.Bounds != n.Bounds {
				t.Fatalf("unstable or blocked %s", mode)
			}
		}
		captureLiveFrame(t, tt, "vim-narrow")
	})
	t.Run("panel-copy-sequence", func(t *testing.T) {
		d := newFixtureDesktop(t, "settings", "light")
		d.settings.Select("shortcuts")
		tt := ui.NewTester(func() { d.view() }, 900, 650)
		label := d.tr("录制快捷键") + " " + keycap.Bindings([]string{"mod+c"})
		for range 24 {
			if b, ok := tt.AccessByRole(ui.RoleButton, label); ok && b.Bounds.Y > 80 && b.Bounds.Y < 430 {
				break
			}
			tt.Scroll(ui.Point{X: 650, Y: 370}, 0, 200)
		}
		captureLiveFrame(t, tt, "view-shortcut-settings")
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Key(ui.Cmd, ui.KeyK)
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if !tt.HasText(d.tr("此快捷键与现有绑定冲突。")) {
			t.Fatal("recorder accepted the actions menu shortcut")
		}
		captureLiveFrame(t, tt, "view-shortcut-conflict")
		tt.Key(0, ui.KeyEscape)
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Key(ui.Cmd, ui.KeyJ)
		tt.Key(ui.Cmd, ui.KeyC)
		tt.Key(0, ui.KeyEnter)
		proof.WaitView(t, tt, func() bool { return !d.live.Busy && !d.settings.Recording() })
		client := fixtureSession(d.live).Client
		saved, err := client.Config(t.Context())
		keys := saved.Config.Desktop.Shortcuts[desktopkeys.PanelCopy]
		if err != nil || len(keys) != 1 || desktopkeys.Physical(keys[0]) != desktopkeys.Physical("mod+j mod+c") {
			t.Fatal("the service did not save the recorded copy sequence")
		}
		panel := fixtureLiveQuick(t.Context(), client, "light")
		t.Cleanup(panel.binding.Events.Close)
		waitLiveService(t.Context(), t, "panel reads recorded shortcut", func() bool {
			panel.Poll()
			return panel.binding.Browse.Loaded && slices.Equal(panel.binding.Settings.View().Config.Desktop.Shortcuts[desktopkeys.PanelCopy], keys)
		})
		surface := ui.NewTester(panel.Draw, 380, 366)
		defer surface.Close()
		surface.Key(ui.Cmd, ui.KeyK)
		w, h := panel.SatelliteSize()
		menu := ui.NewTester(panel.DrawSatellite, float32(w), float32(h))
		defer menu.Close()
		captureLiveFrame(t, menu, "reopened-copy-sequence")
		if runtime.GOOS == "darwin" {
			if !menu.HasExactText("J") || !menu.HasExactText("→") || !menu.HasExactText("C") {
				t.Fatal("missing recorded keys in the reopened panel")
			}
		} else if !menu.HasExactText(keycap.Bindings(keys)) {
			t.Fatal("reopened panel lost the recorded sequence")
		}
		captureLiveFrame(t, tt, "view-shortcut-saved")
	})
	t.Run("shortcut-narrow-window", func(t *testing.T) {
		d := localizedFixtureDesktop(t, "settings", "dark", "ru")
		d.settings.Select("shortcuts")
		tt := ui.NewTesterWith(func() { d.view() }, 640, 520, ui.TesterOptions{Dark: true})
		label := d.tr("录制快捷键") + " " + keycap.Bindings([]string{"mod+c"})
		for range 32 {
			if b, ok := tt.AccessByRole(ui.RoleButton, label); ok && b.Bounds.Y > 70 && b.Bounds.Y < 380 {
				captureLiveFrame(t, tt, "view-shortcut-narrow")
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if !d.settings.Recording() || !tt.HasText(d.tr("按下组合键")) {
					t.Fatal("copy recorder is unreachable in a narrow window")
				}
				return
			}
			tt.Scroll(ui.Point{X: 435, Y: 300}, 0, 195)
		}
		t.Fatal("copy shortcut missing in narrow settings")
	})
}
