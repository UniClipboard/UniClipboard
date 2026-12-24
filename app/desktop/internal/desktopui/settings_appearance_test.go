package desktopui

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

func TestTrayIconPickerAllOptionsAndStability(t *testing.T) {
	if len(trayIconOptions) != 10 {
		t.Fatalf("trayIconOptions count = %d, want 10 pixel cats", len(trayIconOptions))
	}
	for _, opt := range trayIconOptions {
		if opt.id == "glyph" {
			t.Fatal("glyph should not appear in the tray icon picker")
		}
		if !config.IsValidTrayIcon(opt.id) {
			t.Fatalf("trayIconOptions entry %q is not in config.ValidTrayIcons", opt.id)
		}
	}

	d := fixtureView(&viewState{page: "settings", live: fixtureBinding(&fixtureOptions{})})
	cfg := settings.Fields(config.Default())
	dark := false

	render := func() {
		k := desktopkit.Kit{Dark: dark}
		k.UiRoot(func() {

			k.SettingsContent(desktopkit.SettingsContentProps{Label: d.tr("外观")}, func() {

				ui.DynamicOn(d.updates.settings.Signal().Get, func(_ uint64) {
					d.liveAppearanceContent(k, &cfg, d.publishView)
				})
			})
		})
	}

	tt := ui.NewTesterWith(render, 860, 760, ui.TesterOptions{})

	// Verify all 10 options are visible and accessible as toggle buttons, with "cat" initially selected.
	baselineBounds := map[string]ui.Rect{}
	for _, opt := range trayIconOptions {
		node, ok := tt.AccessByRole(ui.RoleToggleButton, d.tr(opt.label))
		if !ok {
			t.Fatalf("tray icon option %q (%s) not found", opt.id, opt.label)
		}
		if want := opt.id == "cat"; node.Checked != want {
			t.Fatalf("initial Checked(%s) = %v, want %v", opt.id, node.Checked, want)
		}
		if node.Bounds.W < 80 || node.Bounds.H < 60 {
			t.Fatalf("unexpected tile bounds for %s: %+v", opt.id, node.Bounds)
		}
		baselineBounds[opt.id] = node.Bounds
	}

	// Capture optional light/dark preview screenshots for visual inspection.
	if outDir := os.Getenv("UNIC_TRAY_PREVIEW_DIR"); outDir != "" {
		if err := os.MkdirAll(outDir, 0755); err != nil {
			t.Fatal(err)
		}
		save := func(name string, tester *ui.Tester) {
			f, err := os.Create(filepath.Join(outDir, name))
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := f.Close(); err != nil {
					t.Error(err)
				}
			}()
			if err := png.Encode(f, tester.Image()); err != nil {
				t.Fatal(err)
			}
		}
		save("tray-picker-light.png", tt)
		dark = true
		darkTester := ui.NewTesterWith(render, 860, 760, ui.TesterOptions{})
		save("tray-picker-dark.png", darkTester)
		dark = false
	}

	// Click each option and confirm selection updates without shifting tile bounds.
	for _, opt := range trayIconOptions {
		if opt.id == cfg.Desktop.TrayIcon {
			continue
		}
		tt.Advance(500 * time.Millisecond)
		node, ok := tt.AccessByRole(ui.RoleToggleButton, d.tr(opt.label))
		if !ok {
			t.Fatalf("missing option %s", opt.id)
		}
		x, y := node.Bounds.X+node.Bounds.W/2, node.Bounds.Y+node.Bounds.H/2
		tt.Press(ui.Point{X: x, Y: y}, 0)
		tt.Release(ui.Point{X: x, Y: y})
		tt.Advance(20 * time.Millisecond)

		if cfg.Desktop.TrayIcon != opt.id {
			t.Fatalf("clicking %s left TrayIcon = %q", opt.id, cfg.Desktop.TrayIcon)
		}
		after, ok := tt.AccessByRole(ui.RoleToggleButton, d.tr(opt.label))
		if !ok || !after.Checked {
			t.Fatalf("option %s not checked after click", opt.id)
		}
		if after.Bounds != baselineBounds[opt.id] {
			t.Fatalf("tile %s shifted bounds: before=%+v after=%+v", opt.id, baselineBounds[opt.id], after.Bounds)
		}
	}
}
