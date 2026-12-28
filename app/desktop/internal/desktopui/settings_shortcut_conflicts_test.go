package desktopui

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	localconfig "github.com/uniclipboard/unic/internal/localconfig"
)

func TestGlobalShortcutConflictScopedToOpeningActionsInQuickPanel(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	cfg := localconfig.Default()
	cfg.Desktop.Shortcuts = map[string][]string{
		desktopkeys.TogglePanel: {"ctrl+alt+v"},
		desktopkeys.ToggleStack: {"ctrl+alt+c"},
	}

	conflicts := []desktopmodel.ShortcutConflict{
		{ActionID: desktopkeys.ToggleStack, Binding: "ctrl+alt+c"},
	}
	retried := 0

	d := newFixtureDesktop(t, "settings", "light")
	snapshot := *fixtureSession(d.live).Settings.Current()
	snapshot.Config = cfg
	fixtureSession(d.live).Settings.Observe(snapshot)
	d.live.ShortcutPermission.Status = "granted"
	d.live.ShortcutPermission.Loaded = true
	(&Desktop{d: d}).SetExternalShortcut(func() []desktopmodel.ShortcutConflict { return conflicts }, func() { retried++ })

	// Activity rail "settings" icon also shows StatusCritical.
	_, bottom := d.activityRailItems()
	if len(bottom) == 0 || bottom[0].Indicator == nil || *bottom[0].Indicator != desktopkit.StatusCritical {
		t.Fatalf("activity rail settings indicator = %+v, want StatusCritical", bottom)
	}

	// 2. Settings -> Shortcuts displays conflict count, row conflict pill, and retry button.
	d.settings.Select("shortcuts")
	tt := ui.NewTesterWith(func() { d.view() }, 1200, 920, ui.TesterOptions{Dark: false})
	t.Cleanup(tt.Close)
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

	// 3. Settings -> Quick Panel skips unrelated registration failures.
	d.settings.Select("quickPanel")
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

	conflicts = append(conflicts, desktopmodel.ShortcutConflict{ActionID: desktopkeys.TogglePanel, Binding: "ctrl+alt+v"})
	d.publishView()
	tt.Frame()
	retry, ok := tt.AccessByRole(ui.RoleButton, "重试注册快捷键")
	if !ok || retry.Offscreen || !tt.HasText("1 个全局快捷键注册冲突") {
		t.Fatalf("Quick Panel did not isolate the panel conflict: %v", tt.Texts())
	}
	tt.ClickAt(retry.Bounds.Center())
	tt.Frame()
	if retried != 2 {
		t.Fatalf("Quick Panel retry count = %d", retried)
	}

	// 4. Clearing conflicts removes the red dot and conflict UI.
	conflicts = nil
	d.publishView()
	tt.Frame()
	if _, found := tt.AccessByRole(ui.RoleButton, "重试注册快捷键"); found {
		t.Fatal("retry remained after the panel conflict cleared")
	}
	_, bottom = d.activityRailItems()
	if len(bottom) == 0 || bottom[0].Indicator != nil {
		t.Fatalf("activity rail settings indicator after clearing conflicts = %+v, want nil", bottom)
	}

	d.settings.Select("shortcuts")
	d.publishView()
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
