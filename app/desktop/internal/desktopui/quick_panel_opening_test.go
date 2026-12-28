package desktopui

import (
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/wayland"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	"github.com/uniclipboard/unic/app/desktop/internal/keycap"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	"github.com/uniclipboard/unic/internal/preferences"
)

func TestQuickPanelOpeningMethods(t *testing.T) {
	data := fixtures.Desktop("light")
	data.Config.Desktop.Language = "zh-CN"
	data.Status.Pending = nil
	data.Config.Desktop.Shortcuts = map[string][]string{desktopkeys.ShowMain: {"f7"}}
	d := openFixtureDesktop(t, "settings", data).d
	d.settings.Select("quickPanel")
	view := ui.NewTesterWith(func() { d.view() }, 1100, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	t.Cleanup(view.Close)
	view.Frame()
	click := func(role ui.AccessRole, label string) {
		t.Helper()
		node, ok := view.AccessByRole(role, label)
		if !ok || node.Offscreen || node.Disabled || node.Bounds.W == 0 {
			t.Fatalf("unavailable %q: %v %+v", label, ok, node)
		}
		view.ClickAt(node.Bounds.Center())
		view.Frame()
	}
	check := func(doubleTap string, want ...string) {
		t.Helper()
		proof.WaitView(t, view, func() bool { return !d.live.Busy && !d.settings.Recording() })
		state, err := fixtureSession(d.live).Client.Config(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		cfg := state.Config.Desktop
		if !slices.Equal(keycap.PanelBindings(&cfg), want) || cfg.QuickPanelDoubleTap != doubleTap || !slices.Equal(cfg.Shortcuts[desktopkeys.ShowMain], []string{"f7"}) || d.settings.Section() != "quickPanel" {
			t.Fatalf("wanted bindings %v and double-tap %q, got %v and %q in %s", want, doubleTap, cfg.Shortcuts, cfg.QuickPanelDoubleTap, d.settings.Section())
		}
		view.Advance(300 * time.Millisecond)
	}
	preset := data.Config.Desktop.QuickPanelShortcutForPlatform()
	button := func(label string) { t.Helper(); click(ui.RoleButton, label) }
	toggle := func(label string) { t.Helper(); click(ui.RoleToggleButton, label) }
	combination := func(key string) string { return "组合键 " + keycap.Compact(keycap.Bindings([]string{key})) }
	button("添加长按")
	if field, ok := view.AccessByRole(ui.RoleTextField, "时长（秒）"); !ok || field.Value != "0.5" {
		t.Fatal("Add hold did not open the hold editor")
	}
	button("确认")
	check("", preset, "hold:ctrl:500ms")
	toggle("双击修饰键 " + keycap.HoldKey("alt"))
	check("alt", preset, "hold:ctrl:500ms")
	other := "Ctrl+`"
	if runtime.GOOS == "windows" {
		other = "Win+V"
	}
	toggle(combination(other))
	check("alt", preset, "hold:ctrl:500ms", other)
	toggle(combination(preset))
	check("alt", "hold:ctrl:500ms", other)
	button("自定义")
	view.Key(0, ui.KeyF7)
	view.Key(0, ui.KeyEnter)
	view.Frame()
	if !view.HasText("此快捷键与现有绑定冲突。") || d.live.Busy {
		t.Fatal("conflicting draft was accepted")
	}
	button("取消")
	check("alt", "hold:ctrl:500ms", other)
	button("自定义")
	view.Key(ui.Ctrl|ui.Alt, ui.KeyJ)
	view.Key(ui.Ctrl|ui.Alt, ui.KeyH)
	view.Key(0, ui.KeyEnter)
	const sequence = "ctrl+alt+j ctrl+alt+h"
	check("alt", "hold:ctrl:500ms", other, sequence)
	button("录制快捷键 " + keycap.Label("hold:ctrl:500ms", d.tr))
	button("移除")
	check("alt", other, sequence)
	button("录制快捷键 " + keycap.Label(sequence, d.tr))
	button("移除")
	check("alt", other)
	toggle(combination(other))
	check("alt")
	toggle("双击修饰键 关闭")
	check("")
	button("打开快捷面板并筛选已收藏 · 添加快捷键")
	button("推荐 " + keycap.Compact(keycap.Bindings([]string{preset})))
	if d.live.Busy || !d.settings.Recording() {
		t.Fatal("suggestion saved without confirmation")
	}
	button("确认")
	check("")
	if got := fixtureSession(d.live).Settings.Current().Config.Desktop.Shortcuts[desktopkeys.ShowFavorites]; !slices.Equal(got, []string{preset}) {
		t.Fatalf("favorites shortcut = %v", got)
	}
}

func TestQuickPanelOpeningWayland(t *testing.T) {
	d := newFixtureDesktop(t, "settings", "light")
	d.settings.Select("quickPanel")
	var exported []string
	d.settings.SetWaylandExport(func(cfg preferences.Desktop, _ wayland.Compositor) wayland.Export {
		exported = slices.Clone(keycap.PanelBindings(&cfg))
		return wayland.Export{}
	})
	view := ui.NewTesterWith(func() { d.view() }, 640, 600, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	t.Cleanup(view.Close)
	view.Frame()
	if view.HasText("添加长按") {
		t.Fatal("Wayland offered to add a hold")
	}
	if b, ok := view.AccessByRole(ui.RoleToggleButton, "双击修饰键 "+keycap.HoldKey("alt")); !ok || !b.Disabled {
		t.Fatal("Wayland offered to enable double tap")
	}
	exported = nil
	if err := view.Click("组合键 " + keycap.Compact(keycap.Bindings([]string{"Ctrl+`"}))); err != nil {
		t.Fatal(err)
	}
	proof.WaitView(t, view, func() bool { return !d.live.Busy })
	if !slices.Contains(exported, "Ctrl+`") {
		t.Fatalf("updated shortcuts were not exported: %v", exported)
	}
}
