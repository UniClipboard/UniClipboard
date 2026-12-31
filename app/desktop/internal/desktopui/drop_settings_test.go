package desktopui

import (
	"os"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/designspec"
)

func TestDropSettingsOpen(t *testing.T) {
	runPreviewMatrix(t, func(t *testing.T, name, theme, locale string, scale float32) {
		d := newDesignSpecDesktopFixture(t, "settings:quickPanel", theme, locale)
		(&Desktop{d: d}).OpenFromPanel("settings:drop")
		opens := 0
		d.nativeSettings.OpenDrop = func() { opens++ }
		view := ui.NewTesterWith(func() { d.view() }, 960, 688, ui.TesterOptions{Dark: theme == "dark", Preferences: ui.Preferences{ReduceMotion: true}})
		defer view.Close()
		view.SetScale(scale)
		for i, width := range []float32{960, 600} {
			view.Resize(width, 688)
			el, ok := view.AccessByRole(ui.RoleButton, d.tr("打开闪传"))
			if !ok || el.Disabled || el.Bounds.W < 24 || el.Bounds.X+el.Bounds.W > width || el.Bounds.Y+el.Bounds.H > 688 {
				t.Fatal("Drop control missing or clipped")
			}
			if dir := os.Getenv("UNIC_DESIGNSPEC_SHOT_DIR"); dir != "" && width == 960 {
				designspec.SaveShot(t, dir, "drop-"+name+".png", view.Image())
			}
			view.ClickAt(el.Bounds.Center())
			if opens != i+1 {
				t.Fatal("Drop action unreachable")
			}
		}
	})
}
