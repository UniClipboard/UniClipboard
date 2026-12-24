package desktopui

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/window"
	"github.com/uniclipboard/unic/app/desktop/internal/display"
	"github.com/uniclipboard/unic/app/desktop/internal/waylandbinds"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	localconfig "github.com/uniclipboard/unic/internal/localconfig"
)

func shouldShowWaylandShortcutExport(goos string, server display.Server, getenv func(string) string) bool {
	return waylandbinds.IsWaylandSession(goos, server == display.Wayland, getenv)
}

func TestWaylandShortcutExportOnlyVisibleOnLinuxWayland(t *testing.T) {
	t.Parallel()

	waylandEnv := func(k string) string {
		if k == "WAYLAND_DISPLAY" {
			return "wayland-1"
		}
		return ""
	}
	x11Env := func(k string) string {
		if k == "DISPLAY" {
			return ":0"
		}
		if k == "XDG_SESSION_TYPE" {
			return "x11"
		}
		return ""
	}

	if shouldShowWaylandShortcutExport("darwin", display.Wayland, waylandEnv) {
		t.Fatal("Wayland shortcut export must never be visible on macOS")
	}
	if shouldShowWaylandShortcutExport("windows", display.Wayland, waylandEnv) {
		t.Fatal("Wayland shortcut export must never be visible on Windows")
	}
	if shouldShowWaylandShortcutExport("linux", display.X11, x11Env) {
		t.Fatal("Wayland shortcut export must be hidden on pure Linux X11")
	}
	if !shouldShowWaylandShortcutExport("linux", display.Wayland, x11Env) {
		t.Fatal("Wayland shortcut export must be visible on Linux Wayland")
	}
	if !shouldShowWaylandShortcutExport("linux", display.X11, waylandEnv) {
		t.Fatal("Wayland shortcut export must be visible on Linux Wayland session under XWayland")
	}
}

func TestWaylandShortcutExportUICompactRowAndSheet(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)

	dir := t.TempDir()
	cfg := localconfig.Default()
	cfg.Desktop.Shortcuts = map[string][]string{
		desktopkeys.TogglePanel: {"ctrl+alt+v"},
		desktopkeys.ToggleStack: {"ctrl+alt+c"},
	}

	d := newFixtureDesktop(t, "settings", "light")
	fixtureSession(d.live).Settings.Observe(localconfig.State{Config: cfg})
	d.settings.Value = "shortcuts"
	(&Desktop{d: d}).SetWaylandExport(waylandbinds.Exporter(waylandbinds.CompositorNiri, waylandbinds.CommandSpec{Executable: "/usr/local/bin/unic-desktop"}, dir))
	var copied []string
	d.copyText = func(s string) error {
		copied = append(copied, s)
		return nil
	}

	var rowWrap ui.Element
	tt := ui.NewTesterWith(func() {
		k := desktopkit.For(false)
		k.Apply()
		ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {

			k.SettingsContent(desktopkit.SettingsContentProps{Label: d.tr("快捷键")}, func() {
				k.SettingsGroup(desktopkit.SettingsGroupProps{Title: d.tr("全局快捷键")}, func() {
					k.SettingsRow(desktopkit.SettingsRowProps{Label: d.tr("打开快捷面板")}, nil, func() {
						k.Button("Ctrl+Alt+V", desktopkit.ButtonProps{Size: desktopkit.SizeSmall})
					})
					k.SettingsRow(desktopkit.SettingsRowProps{Label: d.tr("切换悬浮栈")}, nil, func() {
						k.Button("Ctrl+Alt+C", desktopkit.ButtonProps{Size: desktopkit.SizeSmall})
					})
					rowWrap = ui.Column().Key("wayland-wrap").Style(style.Width(style.Fill))
					rowWrap.Children(func() {
						ui.DynamicOn(d.updates.settings.signal().Get, func(_ uint64) { d.waylandShortcutExportRow(k, &d.live.Settings.View().Config) })
					})
				})
			})

			d.waylandShortcutSheet(k)
		})
	}, 820, 680, ui.TesterOptions{Dark: false})
	tt.Frame()
	tt.Frame()

	// The inline row must remain compact (single settings row) and never dump the full binds block inline.
	rowBounds := rowWrap.Bounds()
	if rowBounds.H <= 0 || rowBounds.H > 96 {
		t.Fatalf("compact Wayland row height = %.1f DIP, want <= 96 DIP", rowBounds.H)
	}
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "binds {") {
			t.Fatalf("full snippet should not render inline on Settings > Shortcuts; found %q", txt)
		}
	}

	managedPath := filepath.Join(dir, "unic", "niri-binds.kdl")
	raw, err := os.ReadFile(managedPath)
	if err != nil {
		t.Fatalf("expected managed niri-binds.kdl to be auto-synced: %v", err)
	}
	if !strings.Contains(string(raw), `Ctrl+Alt+V `) || !strings.Contains(string(raw), `"--quick-panel"`) {
		t.Fatalf("unexpected managed file content:\n%s", string(raw))
	}

	// Click "复制引用行" right on the compact row and verify exact include line copied.
	incBtn, ok := tt.AccessByRole(ui.RoleButton, d.tr("复制引用行"))
	if !ok {
		t.Fatalf("missing inline copy include button; texts=%v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: incBtn.Bounds.X + incBtn.Bounds.W/2, Y: incBtn.Bounds.Y + incBtn.Bounds.H/2})
	tt.Frame()
	if len(copied) != 1 || copied[0] != `include "`+managedPath+`"` {
		t.Fatalf("copied include = %q, want %q", copied, `include "`+managedPath+`"`)
	}

	// Open the on-demand Sheet via "配置详情".
	openBtn, ok := tt.AccessByRole(ui.RoleButton, d.tr("配置详情"))
	if !ok {
		t.Fatalf("missing configure details button; texts=%v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: openBtn.Bounds.X + openBtn.Bounds.W/2, Y: openBtn.Bounds.Y + openBtn.Bounds.H/2})
	tt.Frame()
	tt.Advance(350 * time.Millisecond)
	tt.Frame()

	if _, ok := tt.AccessByRole(ui.RoleDialog, d.tr("Wayland 合成器快捷键配置")); !ok {
		t.Fatalf("expected Wayland shortcut sheet dialog to open; texts=%v", tt.Texts())
	}

	// Switch to "完整配置" inside the Sheet and click "复制完整配置".
	fullTab, ok := tt.AccessByRole(ui.RoleToggleButton, d.tr("完整配置"))
	if !ok {
		fullTab, ok = tt.AccessByRole(ui.RoleButton, d.tr("完整配置"))
	}
	if !ok {
		t.Fatalf("missing full snippet segment inside sheet; texts=%v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: fullTab.Bounds.X + fullTab.Bounds.W/2, Y: fullTab.Bounds.Y + fullTab.Bounds.H/2})
	tt.Frame()

	fullBtn, ok := tt.AccessByRole(ui.RoleButton, d.tr("复制完整配置"))
	if !ok {
		t.Fatalf("missing copy full config button inside sheet; texts=%v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: fullBtn.Bounds.X + fullBtn.Bounds.W/2, Y: fullBtn.Bounds.Y + fullBtn.Bounds.H/2})
	tt.Frame()
	if len(copied) != 2 || !strings.Contains(copied[1], "binds {") || !strings.Contains(copied[1], `"--stack"`) {
		t.Fatalf("copied full config = %v", copied)
	}

	// Close the Sheet with "完成".
	doneBtn, ok := tt.AccessByRole(ui.RoleButton, d.tr("完成"))
	if !ok {
		t.Fatalf("missing done button in sheet; texts=%v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: doneBtn.Bounds.X + doneBtn.Bounds.W/2, Y: doneBtn.Bounds.Y + doneBtn.Bounds.H/2})
	tt.Frame()
	if d.shortcuts.wayland.sheetOpen {
		t.Fatal("expected sheet to close after clicking Done")
	}

	// An accepted shortcut change updates the file before the next render.
	cfg.Desktop.Shortcuts[desktopkeys.TogglePanel] = []string{"super+v"}
	fixtureSession(d.live).Settings.Observe(localconfig.State{Revision: "new", Config: cfg})
	d.applyWorkspaceMetadata(window.Metadata{Fields: refresh.Config})
	d.publishView()
	tt.Frame()
	updated, err := os.ReadFile(managedPath)
	if err != nil {
		t.Fatalf("read updated managed file: %v", err)
	}
	if !strings.Contains(string(updated), "Super+V ") {
		t.Fatalf("expected updated Super+V binding in managed file:\n%s", string(updated))
	}
}

func TestWaylandShortcutScreenshots(t *testing.T) {
	outDir := os.Getenv("UNIC_SAVE_WAYLAND_SHOTS")
	if outDir == "" {
		t.Skip("set UNIC_SAVE_WAYLAND_SHOTS=<dir> to render visual review screenshots")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}

	saveShot := func(name string, dark bool, openSheet bool, mode string) {
		dir := t.TempDir()
		cfg := localconfig.Default()
		cfg.Desktop.Shortcuts = map[string][]string{
			desktopkeys.TogglePanel: {"ctrl+alt+v"},
			desktopkeys.ToggleStack: {"ctrl+alt+c"},
		}
		theme := "light"
		if dark {
			theme = "dark"
		}
		d := newFixtureDesktop(t, "settings", theme)
		fixtureSession(d.live).Settings.Observe(localconfig.State{Config: cfg})
		d.settings.Value = "shortcuts"
		d.shortcuts.wayland.sheetOpen, d.shortcuts.wayland.mode = openSheet, mode
		(&Desktop{d: d}).SetWaylandExport(waylandbinds.Exporter(waylandbinds.CompositorNiri, waylandbinds.CommandSpec{Executable: "/usr/local/bin/unic-desktop"}, dir))
		tt := ui.NewTesterWith(func() {
			k := desktopkit.For(dark)
			k.Apply()

			ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(k.Color("background-secondary-default"))).Children(func() {

				k.SettingsContent(desktopkit.SettingsContentProps{Label: d.tr("快捷键")}, func() {
					k.SettingsGroup(desktopkit.SettingsGroupProps{Title: d.tr("全局快捷键")}, func() {
						k.SettingsRow(desktopkit.SettingsRowProps{Label: d.tr("打开快捷面板")}, nil, func() {
							k.Button("Ctrl+Alt+V", desktopkit.ButtonProps{Size: desktopkit.SizeSmall})
						})
						k.SettingsRow(desktopkit.SettingsRowProps{Label: d.tr("切换悬浮栈")}, nil, func() {
							k.Button("Ctrl+Alt+C", desktopkit.ButtonProps{Size: desktopkit.SizeSmall})
						})
						d.waylandShortcutExportRow(k, &d.live.Settings.View().Config)
					})
					k.SettingsGroup(desktopkit.SettingsGroupProps{Title: d.tr("悬浮模式（仅悬浮时临时生效）")}, func() {
						k.SettingsRow(desktopkit.SettingsRowProps{Label: d.tr("粘贴下一项")}, nil, func() {
							k.Button("Ctrl+V", desktopkit.ButtonProps{Size: desktopkit.SizeSmall})
						})
					})
				})

				d.waylandShortcutSheet(k)
			})
		}, 820, 620, ui.TesterOptions{Dark: dark})
		tt.Frame()
		if openSheet {
			tt.Advance(350 * time.Millisecond)
			tt.Frame()
		}
		f, err := os.Create(filepath.Join(outDir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, tt.Image()); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}

	saveShot("row-light.png", false, false, "include")
	saveShot("sheet-include-light.png", false, true, "include")
	saveShot("sheet-full-light.png", false, true, "full")
	saveShot("sheet-include-dark.png", true, true, "include")
}
