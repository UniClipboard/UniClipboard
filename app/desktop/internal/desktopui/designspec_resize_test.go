package desktopui

import (
	"context"
	"fmt"
	"math"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/designspec"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/plugins/builtinpreview"
)

func runPreviewMatrix(t *testing.T, check func(*testing.T, string, string, string, float32)) {
	t.Helper()
	laws := loadDesktopDesignSpec(t).Laws
	matrix := laws.Matrix
	if os.Getenv("UNIC_DESIGNSPEC_FULL") == "1" {
		matrix = laws.FullMatrix
	}
	for _, theme := range matrix.Themes {
		for _, locale := range matrix.Locales {
			for _, scale := range matrix.Scales {
				name := fmt.Sprintf("%s-%s-%.0fx", theme, locale, scale)
				t.Run(name, func(t *testing.T) { check(t, name, theme, locale, scale) })
			}
		}
	}
}

func TestDesignSpecPreviewReflow(t *testing.T) {
	runPreviewMatrix(t, func(t *testing.T, name, theme, locale string, scale float32) {
		desktop := newDesignSpecDesktopFixture(t, "settings:copyFeedback", theme, locale)
		desktop.nativeSettings.PreviewCopy = func(context.Context, desktopmodel.FeedbackSample) error { return nil }
		view := ui.NewTesterWith(func() { desktop.view() }, 960, 720, ui.TesterOptions{
			Dark: theme == "dark", Preferences: ui.Preferences{ReduceMotion: true},
		})
		t.Cleanup(view.Close)
		view.SetScale(scale)
		files, ok := view.AccessByRole(ui.RoleToggleButton, desktop.tr("文件"))
		if !ok {
			t.Fatal("missing Files tab")
		}
		initial, ok := view.AccessByRole(ui.RoleButton, desktop.tr("体验效果"))
		if !ok {
			t.Fatal("missing preview action")
		}
		view.ClickAt(files.Bounds.Center())
		if err := view.Focus(files.Name); err != nil {
			t.Fatal(err)
		}
		for _, width := range []float32{918, 917, 722, 721, 600} {
			view.Resize(width, 720)
			sample := readPreview(t, view, desktop, width)
			action, found := view.AccessByRole(ui.RoleButton, desktop.tr("体验效果"))
			clipped := action.Bounds.W+.01 < sample.Action.W || action.Bounds.H+.01 < sample.Action.H
			if !found || clipped || action.Bounds.H < 28 || action.Disabled || !sample.Focused || sample.Stacked != (width < 722) {
				t.Errorf("unreachable preview controls at %g: %+v, visible %+v", width, sample, action.Bounds)
			}
			if !sample.Stacked && sample.Action.Y != initial.Bounds.Y {
				t.Errorf("action shifted from %g to %g at %g", initial.Bounds.Y, sample.Action.Y, width)
			}
			checkFeedbackPixels(t, view, sample.Media, scale)
			if dir := os.Getenv("UNIC_DESIGNSPEC_SHOT_DIR"); designspec.ShouldSaveShot(dir, t.Failed()) {
				designspec.SaveShot(t, dir, fmt.Sprintf("feedback-%s-%.0f.png", name, width), view.Image())
			}
		}
	})
}

func checkFeedbackPixels(t *testing.T, view *ui.Tester, media ui.Rect, scale float32) {
	t.Helper()
	if media.W < 329 || media.H < 123 || math.Abs(float64(media.W-media.H*8/3)) > 1 {
		t.Errorf("unexpected media dimensions: %+v", media)
	}
	image := view.Image()
	blue, green := 0, 0
	for row := media.Y + 8; row < media.Y+media.H-8; row += 2 {
		for column := media.X + 8; column < media.X+media.W-8; column += 2 {
			pixel := image.RGBAAt(int(column*scale), int(row*scale))
			if int(pixel.B)-int(pixel.R) > 70 {
				blue++
			}
			if int(pixel.G)-int(pixel.R) > 90 && pixel.G > pixel.B {
				green++
			}
		}
	}
	if blue < 40 || green < 4 {
		t.Errorf("missing folders or success mark in Files example: blue=%d green=%d", blue, green)
	}
}

func TestFloatingStackGridReflow(t *testing.T) {
	runPreviewMatrix(t, func(t *testing.T, name, theme, locale string, scale float32) {
		desktop := newDesignSpecDesktopFixture(t, "settings:quickPanel", theme, locale)
		view := ui.NewTesterWith(func() { desktop.view() }, 930, 720, ui.TesterOptions{
			Dark: theme == "dark", Preferences: ui.Preferences{ReduceMotion: true},
		})
		t.Cleanup(view.Close)
		view.SetScale(scale)
		view.Scroll(ui.Point{X: 500, Y: 510}, 0, 600)
		view.Advance(350 * time.Millisecond)
		first := desktop.tr("跟随光标")
		second := desktop.tr("底部固定胶囊")
		if err := view.Focus(first); err != nil {
			t.Fatal(err)
		}
		selected, ok := view.AccessByRole(ui.RoleToggleButton, first)
		if !ok {
			t.Fatal("missing Floating Stack selector")
		}
		for index, width := range []float32{901, 900, 899, 623, 622, 621, 600, 621, 622, 623, 899, 900, 901} {
			view.Resize(width, 720)
			var cursor, cue ui.AccessInfo
			for _, node := range designspec.LayoutBounds(t, view, view.AccessAll()) {
				if node.Role == ui.RoleToggleButton && node.Name == first {
					cursor = node
				}
				if node.Role == ui.RoleToggleButton && node.Name == second {
					cue = node
				}
			}
			if cursor.Bounds.W < 240 || cue.Bounds.W < 240 || !cursor.Focused || cursor.Checked != selected.Checked || cursor.Checked == cue.Checked || (cursor.Bounds.Y != cue.Bounds.Y) != (width < 622) {
				t.Errorf("stack cards at %g: %+v %+v", width, cursor, cue)
			}
			if index == 4 || index == 5 {
				view.Scroll(ui.Point{X: 380, Y: 365}, 0, cursor.Bounds.Y-80)
				view.Advance(350 * time.Millisecond)
				for _, card := range []ui.AccessInfo{cursor, cue} {
					visible, found := view.AccessByRole(ui.RoleToggleButton, card.Name)
					if !found || visible.Disabled || visible.Bounds.H+.01 < card.Bounds.H || visible.Bounds.W+.01 < card.Bounds.W {
						t.Errorf("unreachable stack card at %g: %+v, visible %+v", width, card.Bounds, visible.Bounds)
					}
				}
			}
			if dir := os.Getenv("UNIC_DESIGNSPEC_SHOT_DIR"); (index == 4 || index == 5 || t.Failed()) && designspec.ShouldSaveShot(dir, t.Failed()) {
				designspec.SaveShot(t, dir, fmt.Sprintf("stack-%s-%02d.png", name, index), view.Image())
			}
		}
	})
}

func TestFeedbackPlayerSurvivesResize(t *testing.T) {
	run := func(resize bool) []byte {
		desktop := newDesignSpecDesktopFixture(t, "settings:copyFeedback", "light", "zh-CN")
		view := ui.NewTester(func() { desktop.view() }, 960, 720)
		defer view.Close()
		files, ok := view.AccessByRole(ui.RoleToggleButton, "文件")
		if !ok {
			t.Fatal("no Files example")
		}
		view.ClickAt(files.Bounds.Center())
		pixels := func() []byte {
			media, ok := view.AccessByRole(ui.RoleImage, "复制反馈")
			if !ok || media.Bounds.W < 330 {
				t.Fatal("missing preview")
			}
			image := view.Image()
			var data []byte
			for row := int(media.Bounds.Y) + 8; row < int(media.Bounds.Y+media.Bounds.H)-8; row++ {
				start := image.PixOffset(int(media.Bounds.X)+8, row)
				end := image.PixOffset(int(media.Bounds.X+media.Bounds.W)-8, row)
				data = append(data, image.Pix[start:end]...)
			}
			return data
		}
		initial := pixels()
		view.Advance(400 * time.Millisecond)
		for _, width := range []float32{917, 721, 600, 722, 918, 960} {
			if !resize {
				width = 960
			}
			view.Resize(width, 720)
		}
		current := pixels()
		if slices.Equal(initial, current) {
			t.Fatal("Files animation did not advance")
		}
		return current
	}
	if !slices.Equal(run(false), run(true)) {
		t.Fatal("resize restarted or changed the Files animation")
	}
}

func TestSettingsResizeWithZoomAndCaption(t *testing.T) {
	desktop := newDesignSpecDesktopFixture(t, "settings:copyFeedback", "dark", "zh-CN")
	desktop.zoomStep = 5
	attachWindowsControls(desktop)
	view := ui.NewTesterWith(func() { desktop.view() }, 1440, 1080, ui.TesterOptions{
		Dark: true, Preferences: ui.Preferences{ReduceMotion: true},
	})
	t.Cleanup(view.Close)
	view.SetScale(2)
	for _, width := range []float32{919, 918, 917, 723, 722, 721, 540, 539, 540, 722, 918} {
		view.Resize(width*1.5, 1080)
		media, hasMedia := view.AccessByRole(ui.RoleImage, "复制反馈")
		files, hasFiles := view.AccessByRole(ui.RoleToggleButton, "文件")
		if !hasMedia || !hasFiles || desktop.compact != (width < 918) || desktop.ultraNarrow != (width < 540) || (files.Bounds.Y > media.Bounds.Y+media.Bounds.H) != (width < 722) {
			t.Fatalf("at %g DIP: overlay=%v merged=%v media=%+v files=%+v", width, desktop.compact, desktop.ultraNarrow, media.Bounds, files.Bounds)
		}
		assertToolbarNoOverlapScaled(t, view, "复制反馈", width*1.5, 1.5)
	}
}

func TestAuditFilterOverflow(t *testing.T) {
	for _, scene := range []string{"audit", "audit:perf"} {
		t.Run(scene, func(t *testing.T) {
			desktop := newDesignSpecDesktopFixture(t, scene, "light", "zh-CN")
			attachWindowsControls(desktop)
			view := ui.NewTesterWith(func() { desktop.view() }, 1120, 688, ui.TesterOptions{
				Preferences: ui.Preferences{ReduceMotion: true},
			})
			t.Cleanup(view.Close)
			filter := "按涉及设备筛选"
			if scene == "audit:perf" {
				filter = "按运行类型筛选"
			}
			if err := view.Focus(filter); err != nil {
				t.Fatal(err)
			}
			for _, width := range []float32{1120, 953, 952, 951, 600, 951, 952, 953, 1120} {
				view.Resize(width, 480)
				for _, label := range []string{filter, "时间范围", "刷新"} {
					count := 0
					for _, node := range view.AccessAll() {
						if node.Name != label || node.Offscreen {
							continue
						}
						count++
						if label == filter && !node.Focused {
							t.Errorf("%s lost focus at %.0f", label, width)
						}
						if node.Bounds.H < 28 || node.Bounds.W < 28 || (node.Bounds.Y >= 44) != (label != "刷新" && width < 952) {
							t.Errorf("unexpected %s placement at %.0f: %+v", label, width, node.Bounds)
						}
					}
					if count != 1 {
						t.Errorf("expected one visible %s at %.0f, got %d", label, width, count)
					}
				}
			}
		})
	}
}

func TestMarketplaceRouteReflow(t *testing.T) {
	for _, entry := range []string{"direct", "instance"} {
		t.Run(entry, func(t *testing.T) {
			desktop := newDesignSpecDesktopFixture(t, "plugins:market", "light", "zh-CN")
			desktop.live.Market.Catalog.Plugins = []api.MarketplaceEntry{
				{ID: "fixture.cards", Name: "Cards", Category: "share", Version: "1.0"},
				{ID: "fixture.notes", Name: "Notes", Category: "text", Version: "1.0"},
			}
			if entry == "instance" {
				desktop.plugins.Open(builtinpreview.ID)
			}
			view := ui.NewTesterWith(func() { desktop.view() }, 1040, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
			t.Cleanup(view.Close)
			if entry == "instance" {
				pluginWorkspaceClick(t, view, "插件市场")
			}
			if err := view.Focus("Cards"); err != nil {
				t.Fatal(err)
			}
			for _, width := range []float32{907, 906, 905, 711, 710, 709, 600, 709, 710, 711, 905, 906, 907} {
				view.Resize(width, 720)
				cards, hasCards := view.AccessByRole(ui.RoleButton, "Cards")
				notes, hasNotes := view.AccessByRole(ui.RoleButton, "Notes")
				if !hasCards || !hasNotes || !cards.Focused || desktop.compact != (width < 906) || (cards.Bounds.Y != notes.Bounds.Y) != (width < 710) {
					t.Fatalf("unexpected card layout at %g, overlay=%t, focus=%t: %+v %+v", width, desktop.compact, cards.Focused, cards.Bounds, notes.Bounds)
				}
			}
		})
	}
}

func TestAuditListResizeRetainsPosition(t *testing.T) {
	desktop := newDesignSpecDesktopFixture(t, "audit", "light", "zh-CN")
	page := desktopmodel.AuditPage{Loaded: true}
	trace := fixtures.AuditTraces()[0].Trace
	for index := range 18 {
		trace.TraceID = fmt.Sprintf("row-%02d", index)
		trace.SourceAppName = trace.TraceID
		page.Traces = append(page.Traces, trace)
	}
	desktop.live.Events.Close()
	fixtureAudit(desktop.live).Page = page
	view := ui.NewTesterWith(func() { desktop.view() }, 960, 480, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	t.Cleanup(view.Close)
	view.Frame()
	desktop.audit.Observe(page)
	desktop.audit.Publish()
	view.Frame()
	label := desktop.audit.TraceTitle(page.Traces[4])
	row := func() ui.AccessInfo {
		t.Helper()
		for _, node := range designspec.LayoutBounds(t, view, view.AccessAll()) {
			if node.Role != ui.RoleText && node.Name == label {
				return node
			}
		}
		t.Fatalf("missing trace row %q", label)
		return ui.AccessInfo{}
	}
	initial := row()
	view.Scroll(ui.Point{X: 380, Y: 245}, 0, 180)
	view.Advance(350 * time.Millisecond)
	if err := view.Focus(label); err != nil {
		t.Fatal(err)
	}
	scrolled := row()
	if scrolled.Bounds.Y >= initial.Bounds.Y {
		t.Fatal("list did not scroll")
	}
	for _, width := range []float32{945, 944, 943, 900, 899, 600, 899, 900, 943, 944, 945, 960} {
		view.Resize(width, 480)
		current := row()
		if !current.Focused || width == 960 && current.Bounds.Y != scrolled.Bounds.Y {
			t.Fatalf("list lost state at %.0f, focus=%t: %+v -> %+v", width, current.Focused, scrolled.Bounds, current.Bounds)
		}
	}
}
