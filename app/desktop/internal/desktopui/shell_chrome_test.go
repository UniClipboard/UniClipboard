package desktopui

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/designspec"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func TestShellChromeDesignSpecAndGeometry(t *testing.T) {
	spec := loadDesktopDesignSpec(t)
	chrome := desktopkit.DefaultShellChrome()
	shotDir := os.Getenv("UNIC_SHELL_CHROME_SHOT_DIR")

	scenes := []struct {
		id         string
		toolbarKey string
	}{
		{id: "history", toolbarKey: "工具栏"},
		{id: "devices", toolbarKey: "设备管理"},
		{id: "plugins", toolbarKey: "插件市场"},
		{id: "audit", toolbarKey: "审计日志"},
		{id: "settings", toolbarKey: "通用"},
	}

	locales := []string{"zh-CN", "en", "ru", "de"}
	viewports := []designspec.Viewport{
		{Name: "default", Width: 1120, Height: 688},
		{Name: "narrow", Width: 760, Height: 600},
	}

	saveShot := func(t *testing.T, name string, tt *ui.Tester) {
		t.Helper()
		if shotDir == "" {
			return
		}
		if err := os.MkdirAll(shotDir, 0o755); err != nil {
			t.Fatal(err)
		}
		outPath := filepath.Join(shotDir, name+".png")
		f, err := os.Create(outPath)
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

	type chromeMode struct {
		name            string
		windowsControls bool
		titleBar        ui.TitleBar
		cornerRadius    float32
	}
	modes := []chromeMode{
		{
			name:            "windows-host-chrome",
			windowsControls: true,
			cornerRadius:    desktopkit.DefaultWorkspaceCornerRadius("windows"),
		},
	}
	if runtime.GOOS == "darwin" {
		modes = append(modes, chromeMode{
			name:         "macos-integrated-chrome",
			titleBar:     ui.TitleBar{Height: chrome.TitleBarHeight, Left: 80},
			cornerRadius: desktopkit.DefaultWorkspaceCornerRadius("darwin"),
		})
	}

	for _, mode := range modes {
		for _, sc := range scenes {
			for _, theme := range []string{"light", "dark"} {
				for _, locale := range locales {
					for _, vp := range viewports {
						name := fmt.Sprintf("%s/%s/%s/%s/%s", mode.name, sc.id, theme, locale, vp.Name)
						t.Run(name, func(t *testing.T) {
							d := newDesignSpecDesktopFixture(t, sc.id, theme)
							setFixtureLanguage(&d.historyView, locale)
							d.windowCornerRadius = func() float32 { return mode.cornerRadius }
							if mode.windowsControls {
								attachWindowsControls(d)
							}

							scale := float32(2)
							tt := ui.NewTesterWith(func() { d.view() }, float32(vp.Width), float32(vp.Height), ui.TesterOptions{
								Dark:        theme == "dark",
								Preferences: ui.Preferences{ReduceMotion: true},
							})
							t.Cleanup(tt.Close)
							if mode.titleBar != (ui.TitleBar{}) {
								tt.SetTitleBar(mode.titleBar)
							}
							tt.SetScale(scale)
							tt.Frame()

							tr := func(key string) string { return i18n.Translate(locale, key) }
							toolbarName := tr(sc.toolbarKey)
							bar, ok := tt.AccessByRole(ui.RoleToolbar, toolbarName)
							if !ok {
								t.Fatalf("missing toolbar %q", toolbarName)
							}
							if bar.Bounds.H < chrome.TitleBarHeight-0.2 || bar.Bounds.H > chrome.TitleBarHeight+0.2 {
								t.Fatalf("toolbar height = %.2f, want %.2f", bar.Bounds.H, chrome.TitleBarHeight)
							}

							if vp.Width >= desktopkit.SidebarOverlayWidth {
								railBtn, ok := tt.AccessByRole(ui.RoleButton, tr("历史"))
								if !ok {
									t.Fatalf("missing ActivityRail history button")
								}
								wantBtnX := (chrome.ActivityRailWidth - chrome.ActivityButtonSize) / 2
								if railBtn.Bounds.X != wantBtnX || railBtn.Bounds.W != chrome.ActivityButtonSize || railBtn.Bounds.H != chrome.ActivityButtonSize {
									t.Fatalf("rail button = %+v, want X=%.0f %.0fx%.0f", railBtn.Bounds, wantBtnX, chrome.ActivityButtonSize, chrome.ActivityButtonSize)
								}
								if railBtn.Bounds.Y < chrome.TitleBarHeight {
									t.Fatalf("rail button overlaps 44-DIP titlebar: %+v", railBtn.Bounds)
								}
							}

							ctx := designspec.EvalContext{
								Scene:    sc.id,
								Theme:    theme,
								Locale:   locale,
								Viewport: vp,
								Scale:    scale,
							}
							nodes := tt.AccessAll()
							geometryNodes := designSpecLayoutBounds(t, tt, nodes)
							img := tt.Image()

							vs := designspec.EvaluateGeometry(spec, ctx, geometryNodes, tr)
							vs = append(vs, designspec.EvaluateTextBleed(spec, ctx, img, geometryNodes)...)
							vs = append(vs, designspec.EvaluateVerticalTextBleed(spec, ctx, img, geometryNodes)...)
							vs = append(vs, designspec.EvaluateControlTextFit(designspec.ControlTextFitInput{
								Spec:        spec,
								Context:     ctx,
								Nodes:       nodes,
								Translate:   tr,
								Texts:       tt.Texts(),
								FindText:    tt.Find,
								MeasureText: measureSingleLineTextWidth,
							})...)
							vs = append(vs, designspec.EvaluateContrast(spec, ctx, img, nodes)...)
							vs = append(vs, designspec.EvaluateIconSize(spec, ctx, img, nodes)...)
							if len(vs) > 0 {
								t.Fatalf("DesignSpec violations (%s):\n%s", name, designspec.FormatViolations(vs))
							}

							if shotDir != "" && vp.Name == "default" && locale == "zh-CN" {
								saveShot(t, fmt.Sprintf("%s-%s-%s", mode.name, sc.id, theme), tt)
							}
						})
					}
				}
			}
		}
	}
}

func TestPluginSidebarClickSurvivesMarketplaceLoadBetweenPressAndRelease(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			d := newFixtureDesktop(t, "plugins", theme)
			d.live.Events.Close()
			d.live.Market.Catalog.Plugins = nil
			d.live.Market.Installed = []api.PluginInfo{
				{
					ID:           "e2e.tcp",
					Name:         "e2e.tcp",
					Capabilities: []string{"sync_backend"},
				},
			}
			tt := ui.NewTesterWith(func() { d.view() }, 1120, 688, ui.TesterOptions{
				Dark:        theme == "dark",
				Preferences: ui.Preferences{ReduceMotion: true},
			})
			t.Cleanup(tt.Close)
			tt.Frame()

			row, ok := tt.AccessByRole(ui.RoleListItem, "e2e.tcp")
			if !ok {
				t.Fatal("missing external plugin row e2e.tcp")
			}
			pt := row.Bounds.Center()
			tt.Press(pt, 0)

			// Simulate async marketplace catalog arrival while the pointer is pressed.
			d.live.Market.Catalog.Plugins = []api.MarketplaceEntry{
				{ID: "demo.one", Name: "Demo One", Version: "1.0.0"},
				{ID: "demo.two", Name: "Demo Two", Version: "1.0.0"},
			}
			d.publishView()
			tt.Frame()

			tt.Release(pt)
			tt.Frame()

			if d.pluginSettings.id != "e2e.tcp" {
				t.Fatalf("plugin click lost across marketplace refresh: pluginSettings.id=%q, want %q", d.pluginSettings.id, "e2e.tcp")
			}
		})
	}
}
