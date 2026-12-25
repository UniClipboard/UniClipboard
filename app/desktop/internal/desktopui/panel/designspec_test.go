package panel

import (
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	panelmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/panel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/designspec"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	"github.com/uniclipboard/unic/plugin"
)

func loadPanelDesignSpec(t *testing.T) *designspec.CompiledSpec {
	t.Helper()
	spec, err := designspec.LoadDir(filepath.Join("..", "..", "..", "designspec"))
	if err != nil {
		t.Fatal(err)
	}
	return spec
}

func TestDesignSpecLaws(t *testing.T) {
	loadPanelDesignSpec(t).RunLaws(t, true, func(id, theme string) designspec.RenderScene {
		return func(t *testing.T, locale string, vp designspec.Viewport, scale float32) (*ui.Tester, designspec.TranslateFunc) {
			return renderPanelScene(t, id, theme, locale, vp, scale)
		}
	})
}

func TestDesignSpecHoverSweep(t *testing.T) {
	loadPanelDesignSpec(t).RunHoverSweep(t, true, func(t *testing.T, id, theme string, vp designspec.Viewport) *ui.Tester {
		tt, _ := renderPanelScene(t, id, theme, "zh-CN", vp, 1)
		return tt
	})
}

func renderPanelScene(t *testing.T, sceneID, theme, locale string, vp designspec.Viewport, scale float32) (*ui.Tester, designspec.TranslateFunc) {
	opts := ui.TesterOptions{Dark: theme == "dark", Preferences: ui.Preferences{ReduceMotion: true}}
	if sceneID == "quick-panel" {
		p := localizedHistoryPanel(t, theme, locale)
		p.live.binding.Events.Close()
		tt := ui.NewTesterWith(p.Draw, float32(vp.Width), float32(vp.Height), opts)
		t.Cleanup(tt.Close)
		if scale != 1 {
			tt.SetScale(scale)
		}
		tt.Frame()
		return tt, p.tr
	}
	if sceneID == "quick-panel:link-satellite" {
		const url = designspec.SatelliteLinkURL
		cover := designspec.SyntheticBitmap(t, 640, 360, color.RGBA{R: 70, G: 90, B: 125, A: 255})
		v := browse.Entry{ID: "link", Kind: desktopkit.KindText, Text: url, Tags: []string{plugin.TagLink, plugin.TagText}, LinkPreview: &browse.Link{
			SiteName: "Example", Title: "Verify independent desktop package delivery across supported Linux distributions and release channels",
			Description: "The original build stopped before preparing the desktop package. Verify the selected release and submit the package for each supported platform after the checks complete.",
			Thumbnail:   &browse.Image{Bitmap: cover, Width: 640, Height: 360},
		}}
		p, _, _ := newSmartPreviewQuickPanel(t, v, qpEntry{id: v.ID, kind: panelmodel.Text, text: url, sourceAppName: "Google Chrome", age: "19:34", source: "本机", tags: v.Tags})
		p.theme = theme
		setFixtureLanguage(p.live.binding, locale)
		width, height := measureDesignSpecSatellite(p, opts, scale)
		if width != vp.Width || height > vp.Height {
			t.Fatalf("satellite size %dx%d outside viewport %+v", width, height, vp)
		}
		tt := ui.NewTesterWith(p.DrawSatellite, float32(width), float32(height), opts)
		t.Cleanup(tt.Close)
		tt.SetScale(scale)
		tt.Frame()

		return tt, p.tr
	}
	if sceneID == "quick-panel:multi-satellite" {
		p := localizedHistoryPanel(t, theme, locale)
		p.commandLabelOverride = "Ctrl+"
		// The list arrives before its selected preview. Capture the same
		// loaded merge content on both fast and slow fixture responses.
		waitFixtureQuick(t, p, func() bool {
			if len(p.entries) < 2 {
				return false
			}
			detail, ok := p.live.binding.Browse.Details.Cached(p.entries[0].id)
			return ok && detail.Text != ""
		})
		p.toggleMultiSelect(p.entries[0])
		p.toggleMultiSelect(p.entries[1])
		tt := ui.NewTesterWith(p.DrawSatellite, float32(vp.Width), float32(vp.Height), opts)
		t.Cleanup(tt.Close)
		if scale != 1 {
			tt.SetScale(scale)
		}
		tt.Frame()
		return tt, func(key string) string {
			if key == "合并粘贴 (%d)" {
				return fmt.Sprintf(p.tr(key), len(p.queue.IDs()))
			}
			return p.tr(key)
		}
	}

	t.Fatalf("unknown Quick Panel scene %q", sceneID)
	return nil, nil
}

func TestDesignSpecInteractions(t *testing.T) {
	spec := loadPanelDesignSpec(t)
	for _, mediaContract := range spec.SelectionMediaInteractions {
		t.Run(mediaContract.ID, func(t *testing.T) {
			switch mediaContract.Action {
			case "quick_panel_image_grid_switch":
				runQuickPanelSelectionMediaSpec(t, spec, mediaContract, true)
			case "quick_panel_list_thumb_switch":
				runQuickPanelSelectionMediaSpec(t, spec, mediaContract, false)
			default:
				t.Fatalf("unhandled selection media interaction action %q in %s", mediaContract.Action, mediaContract.ID)
			}
		})
	}
}

func TestDesignSpecStateStability(t *testing.T) {
	spec := loadPanelDesignSpec(t)
	if !spec.Laws.StateStability.Enabled {
		t.Fatal("state_stability law must be enabled")
	}
	shotDir := os.Getenv("UNIC_DESIGNSPEC_SHOT_DIR")
	matrix := spec.Laws.Matrix
	if os.Getenv("UNIC_DESIGNSPEC_FULL") == "1" && len(spec.Laws.FullMatrix.Themes) > 0 {
		matrix = spec.Laws.FullMatrix
	}

	for _, contract := range spec.StateInteractions {
		if !designspec.PanelScene(contract.Scene) {
			continue
		}
		for _, theme := range matrix.Themes {
			for _, locale := range matrix.Locales {
				for _, vp := range matrix.Viewports {
					name := contract.ID + "/" + theme + "/" + locale + "/" + vp.Name
					t.Run(name, func(t *testing.T) {
						switch contract.Action {
						case "quick_panel_merge_separator":
							for _, scale := range matrix.Scales {
								t.Run(fmt.Sprintf("%gx", scale), func(t *testing.T) {
									runMergeSeparatorStability(t, spec, contract, designspec.EvalContext{Scene: contract.Scene, Theme: theme, Locale: locale, Viewport: vp, Scale: scale}, shotDir)
								})
							}
						default:
							t.Fatalf("unknown state stability action %q in %s", contract.Action, contract.ID)
						}
					})
				}
			}
		}
	}
}

func measureDesignSpecSatellite(p *View, opts ui.TesterOptions, scale float32) (width, height int) {

	measure := ui.NewTesterWith(func() {
		desktopkit.Kit{Dark: opts.Dark}.Apply()
		p.withPanelTextMeasure(ui.Current(), func() { width, height = p.SatelliteSize() })
	}, qpPanelWidth, qpPanelHeight, opts)
	measure.SetScale(scale)
	measure.Frame()
	measure.Close()
	return width, height
}

func runMergeSeparatorStability(t *testing.T, spec *designspec.CompiledSpec, contract designspec.StateInteractionSpec, ctx designspec.EvalContext, shotDir string) {
	p := localizedHistoryPanel(t, ctx.Theme, ctx.Locale)
	p.live.binding.Events.Close()
	// Exercise both a growing satellite and a capped, scrolling queue.
	count := 3
	if ctx.Viewport.Name == "narrow" {
		count = 10
	}
	for i := range count {
		id := fmt.Sprintf("Row %d", i+1)
		p.toggleMultiSelect(qpEntry{id: id, title: id, text: id, kind: panelmodel.Text})
	}
	opts := ui.TesterOptions{Dark: ctx.Theme == "dark", Preferences: ui.Preferences{ReduceMotion: true}}
	w, h := measureDesignSpecSatellite(p, opts, ctx.Scale)
	tt := ui.NewTesterWith(p.DrawSatellite, float32(w), float32(h), opts)
	defer tt.Close()
	tt.SetScale(ctx.Scale)
	tt.Frame()
	before := designspec.LayoutBounds(t, tt, tt.AccessAll())
	for i := range qpMergeSeparators {
		sep := qpMergeSeparators[(i+1)%len(qpMergeSeparators)]
		if err := tt.Click(p.tr(sep.label)); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if p.mergeSeparator().id != sep.id || !tt.HasExactText(p.mergedPreviewText()) {
			t.Fatalf("missing preview for %s", sep.id)
		}
		// Check the callback path before refreshing the host's text measurement.
		if sw, sh := p.SatelliteSize(); sw != w || sh != h {
			t.Errorf("%s %s: cached satellite %dx%d -> %dx%d", contract.ID, sep.id, w, h, sw, sh)
		}
		if sw, sh := measureDesignSpecSatellite(p, opts, ctx.Scale); sw != w || sh != h {
			t.Errorf("%s %s: satellite %dx%d -> %dx%d", contract.ID, sep.id, w, h, sw, sh)
		}
		vs := designspec.EvaluateStateHeightStability(designspec.StateStabilityInput{
			SpecID: contract.ID, StateLaws: spec.Laws.StateStability, Context: ctx, Transition: sep.id,
			BaselineNodes: before, StatefulNodes: designspec.LayoutBounds(t, tt, tt.AccessAll()),
		})
		if designspec.ShouldSaveShot(shotDir, len(vs) > 0) {
			designspec.SaveShot(t, shotDir, strings.ReplaceAll(t.Name(), "/", "-")+"-"+sep.id+".png", tt.Image())
		}
		if len(vs) > 0 {
			t.Errorf("%s", designspec.FormatViolations(vs))
		}
	}
}
