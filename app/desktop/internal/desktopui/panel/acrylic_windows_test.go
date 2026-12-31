package panel

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestQuickPanelAcrylic(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			p := newFixtureQuick(t, theme, "history")
			opts := ui.TesterOptions{Dark: theme == "dark", ReduceMotion: true}
			tt := ui.NewTesterWith(p.Draw, qpPanelWidth, qpPanelHeight, opts)
			defer tt.Close()
			checkPanelMaterial(t, tt, true)

			checkSatellite := func() {
				t.Helper()
				w, h := p.SatelliteSize()
				sat := ui.NewTesterWith(p.DrawSatellite, float32(w), float32(h), opts)
				defer sat.Close()
				checkPanelMaterial(t, sat, false)
			}
			p.TogglePreview()
			checkSatellite()
			p.openActions()
			checkSatellite()
			p.closeMenu()
			p.enterMultiSelect()
			checkSatellite()
			p.clearMultiSelection()

			tt.Type("#")
			w, h := p.suggestionFlyoutSize()
			if h <= 0 {
				t.Fatal("missing suggestions")
			}
			suggestions := ui.NewTesterWith(p.suggestView, float32(w), float32(h), opts)
			defer suggestions.Close()
			checkPanelMaterial(t, suggestions, false)
		})
	}
}

func checkPanelMaterial(t *testing.T, tt *ui.Tester, history bool) {
	t.Helper()
	check := func(state string, translucent bool) {
		t.Helper()
		img := tt.Image()
		// Sample the upper inset outside the header text.
		if a := img.RGBAAt(24, 4).A; a == 0 || (a < 255) != translucent {
			t.Fatalf("%s: unexpected background alpha %d", state, a)
		}
		if a := img.RGBAAt(50, 69).A; history && a != 255 {
			t.Fatalf("%s: selected row alpha %d", state, a)
		}
	}
	check("unsupported", false)
	tt.SetVibrancy(true)
	check("acrylic", true)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true, ReduceTransparency: true})
	check("reduced transparency", false)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true, HighContrast: true})
	check("high contrast", false)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	check("restored", true)
	tt.SetVibrancy(false)
	check("detached", false)
}
