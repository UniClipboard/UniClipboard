package desktopui

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"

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
			d.settings.Value = "shortcuts"
			view := ui.NewTesterWith(func() { d.view() }, tc.width, 600, ui.TesterOptions{
				Dark: tc.theme == "dark", Preferences: ui.Preferences{ReduceMotion: true},
			})
			view.SetScale(2)
			view.Frame()
			proof.Capture(t, view)
			captureLiveFrame(t, view, "bindings-"+tc.locale)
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
				waitFixtureView(t, view, func() bool { return !d.live.busy && d.shortcutEditor.id == "" })
				state, err := d.live.client.Config(t.Context())
				if err != nil || !slices.Equal(state.Config.Desktop.Shortcuts[desktopkeys.TogglePanel], expected) {
					t.Fatalf("unexpected saved alternatives %v, error %v", state.Config.Desktop.Shortcuts[desktopkeys.TogglePanel], err)
				}
			}
			chip := func(label string) { click(ui.RoleButton, d.tr("录制快捷键")+" "+label) }
			mode := d.tr("长按")
			key, seconds := d.tr("按键"), d.tr("时长（秒）")
			preset := data.Config.Desktop.QuickPanelShortcutForPlatform()
			revision := d.live.config.Revision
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
				if node(ui.RolePopUpButton, key).Value != name || node(ui.RoleTextField, seconds).Value != "0.5" || d.live.config.Revision != revision {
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
			if !view.HasExactText("此快捷键与现有绑定冲突。") || d.live.busy {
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
			revision = d.live.config.Revision
			edit("1,5")
			if node(ui.RoleButton, "确认").Disabled {
				t.Fatal("comma decimal separator was rejected")
			}
			view.Key(0, ui.KeyEscape)
			view.Frame()
			if d.shortcutEditor.id != "" || d.live.config.Revision != revision {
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
			waitFixtureView(t, view, func() bool { return !d.live.busy && d.shortcutEditor.id == "" })
			state, err := d.live.client.Config(t.Context())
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
			waitFixtureView(t, view, func() bool { return !d.live.busy && d.shortcutEditor.id == "" })
			if !slices.Equal(d.live.config.Config.Desktop.Shortcuts[desktopkeys.TogglePanel], []string{preset, "ctrl+alt+j"}) {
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
				if d.shortcutEditor.id != desktopkeys.TogglePanel || d.shortcutEditor.index != 1 {
					t.Fatal("second shortcut did not open its own editor")
				}
				click(ui.RoleButton, "取消")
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
			if _, found := view.AccessByRole(ui.RoleToggleButton, mode); d.shortcutEditor.id != desktopkeys.StackPrev || found {
				t.Fatal("a local action offered a hold")
			}
			view.Key(0, ui.KeyEscape)
			view.Frame()
			d.shortcuts.wayland.forceShow = true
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
}
