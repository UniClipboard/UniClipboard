package desktopui

import (
	"slices"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	localconfig "github.com/uniclipboard/unic/internal/localconfig"
)

func TestGlobalShortcutConflictShownInShortcutsNotQuickPanel(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	cfg := localconfig.Default()
	cfg.Desktop.Shortcuts = map[string][]string{
		desktopkeys.TogglePanel: {"ctrl+alt+v"},
		desktopkeys.ToggleStack: {"ctrl+alt+c"},
	}

	conflicts := []GlobalShortcutConflict{
		{ActionID: desktopkeys.ToggleStack, Binding: "ctrl+alt+c"},
	}
	retried := 0

	d := newFixtureDesktop(t, "settings", "light")
	snapshot := *fixtureSession(d.live).Settings.Current()
	snapshot.Config = cfg
	fixtureSession(d.live).Settings.Observe(snapshot)
	d.shortcuts.status = "granted"
	d.shortcuts.loaded = true
	d.globalShortcutConflicts = func() []GlobalShortcutConflict { return conflicts }
	d.retryGlobalShortcuts = func() { retried++ }

	// 1. Sidebar "shortcuts" entry shows a red dot (StatusCritical); "quickPanel" has no indicator.
	sections, _ := d.settingsSidebarSections()
	var shortcutsInd, quickPanelInd *desktopkit.StatusTone
	for _, sec := range sections {
		for _, it := range sec.Items {
			switch it.ID {
			case "shortcuts":
				shortcutsInd = it.Indicator
			case "quickPanel":
				quickPanelInd = it.Indicator
			}
		}
	}
	if shortcutsInd == nil || *shortcutsInd != desktopkit.StatusCritical {
		t.Fatalf("shortcuts sidebar indicator = %v, want StatusCritical", shortcutsInd)
	}
	if quickPanelInd != nil {
		t.Fatalf("quickPanel sidebar indicator = %v, want nil", quickPanelInd)
	}

	// Activity rail "settings" icon also shows StatusCritical.
	_, bottom := d.activityRailItems()
	if len(bottom) == 0 || bottom[0].Indicator == nil || *bottom[0].Indicator != desktopkit.StatusCritical {
		t.Fatalf("activity rail settings indicator = %+v, want StatusCritical", bottom)
	}

	// 2. Settings -> Shortcuts displays conflict count, row conflict pill, and retry button.
	d.settings.Value = "shortcuts"
	tt := ui.NewTesterWith(func() {
		k := desktopkit.For(false)
		k.Apply()
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {

			k.SettingsContent(desktopkit.SettingsContentProps{Label: d.tr("设置")}, func() {
				ui.DynamicOn(func() string {
					d.updates.settings.signal().Get()
					return d.settings.Value
				}, func(page string) { d.liveSettingsContent(k, page) })
			})
		})
	}, 960, 820, ui.TesterOptions{Dark: false})
	tt.Frame()
	tt.Frame()

	texts := tt.Texts()
	if !slices.Contains(texts, "1 项冲突") {
		t.Fatalf("expected group conflict count pill '1 项冲突' in Settings -> Shortcuts; texts=%v", texts)
	}
	if !slices.Contains(texts, "注册冲突") {
		t.Fatalf("expected row conflict pill '注册冲突' in Settings -> Shortcuts; texts=%v", texts)
	}
	retryBtn, ok := tt.AccessByRole(ui.RoleButton, "重试注册快捷键")
	if !ok {
		t.Fatalf("expected '重试注册快捷键' button in Settings -> Shortcuts; texts=%v", texts)
	}
	tt.ClickAt(ui.Point{X: retryBtn.Bounds.X + retryBtn.Bounds.W/2, Y: retryBtn.Bounds.Y + retryBtn.Bounds.H/2})
	tt.Frame()
	if retried != 1 {
		t.Fatalf("retried = %d, want 1", retried)
	}

	// 3. Settings -> Quick Panel no longer renders registration status / conflict / retry row.
	d.settings.Value = "quickPanel"
	d.publishView()
	tt.Frame()
	tt.Frame()
	texts = tt.Texts()
	if slices.Contains(texts, "当前注册状态") {
		t.Fatalf("Settings -> Quick Panel must not render '当前注册状态'; texts=%v", texts)
	}
	if slices.Contains(texts, "注册冲突") {
		t.Fatalf("Settings -> Quick Panel must not render '注册冲突'; texts=%v", texts)
	}
	if _, found := tt.AccessByRole(ui.RoleButton, "重试注册快捷键"); found {
		t.Fatal("Settings -> Quick Panel must not render '重试注册快捷键'")
	}

	// 4. Clearing conflicts removes the red dot and conflict UI.
	conflicts = nil
	sections, _ = d.settingsSidebarSections()
	for _, sec := range sections {
		for _, it := range sec.Items {
			if it.ID == "shortcuts" && it.Indicator != nil {
				t.Fatalf("shortcuts sidebar indicator after clearing conflicts = %v, want nil", *it.Indicator)
			}
		}
	}
	_, bottom = d.activityRailItems()
	if len(bottom) == 0 || bottom[0].Indicator != nil {
		t.Fatalf("activity rail settings indicator after clearing conflicts = %+v, want nil", bottom)
	}

	d.settings.Value = "shortcuts"
	tt.Frame()
	tt.Frame()
	texts = tt.Texts()
	if slices.Contains(texts, "注册冲突") {
		t.Fatalf("expected no conflict pill in Settings -> Shortcuts once conflicts are cleared; texts=%v", texts)
	}
	if _, found := tt.AccessByRole(ui.RoleButton, "重试注册快捷键"); found {
		t.Fatal("expected no retry button in Settings -> Shortcuts once conflicts are cleared")
	}
}
