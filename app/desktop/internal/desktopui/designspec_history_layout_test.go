package desktopui

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/designspec"
)

func runHistoryLayoutSpec(t *testing.T, spec *designspec.CompiledSpec, contract designspec.InteractionSpec) {
	matrix := spec.Laws.Matrix
	if os.Getenv("UNIC_DESIGNSPEC_FULL") == "1" {
		matrix = spec.Laws.FullMatrix
	}
	for _, theme := range matrix.Themes {
		for _, locale := range matrix.Locales {
			for _, vp := range matrix.Viewports {
				for _, scale := range matrix.Scales {
					ctx := designspec.EvalContext{Scene: contract.Scene, Theme: theme, Locale: locale, Viewport: vp, Scale: scale}
					t.Run(fmt.Sprintf("%s/%s/%s/%.0fx", theme, locale, vp.Name, scale), func(t *testing.T) {
						checkHistoryLayoutSwitch(t, contract, ctx)
					})
				}
			}
		}
	}
}

func checkHistoryLayoutSwitch(t *testing.T, contract designspec.InteractionSpec, ctx designspec.EvalContext) {
	t.Helper()
	d := newScrollableHistory(t, "list", ctx.Theme, ctx.Locale)
	d.live.Browse.Rows[1].Kind = desktopkit.KindImage
	d.live.Browse.Rows[1].Image = testBitmap(160, 100)
	vp := ctx.Viewport
	// Keep motion enabled so an unintended entry fade or slide is visible.
	tt := ui.NewTesterWith(func() { d.view() }, float32(vp.Width), float32(vp.Height), ui.TesterOptions{Dark: ctx.Theme == "dark"})
	defer tt.Close()
	tt.SetScale(ctx.Scale)
	tt.Advance(500 * time.Millisecond)
	bar, ok := tt.AccessByRole(ui.RoleToolbar, d.tr("工具栏"))
	if !ok {
		t.Fatal("missing history toolbar")
	}
	for _, target := range []struct{ mode, label string }{{"grid", "网格"}, {"list", "列表"}} {
		button, ok := tt.AccessByRole(ui.RoleToggleButton, d.tr(target.label))
		if !ok {
			t.Fatalf("missing %s toggle", target.mode)
		}
		tt.ClickAt(button.Bounds.Center())
		if d.live.Browse.Layout != target.mode {
			t.Fatalf("click did not switch to %s", target.mode)
		}
		capture := func() designspec.LayoutFrame {
			var bounds ui.Rect
			for _, n := range tt.AccessAll() {
				if !n.Offscreen && strings.Contains(n.Name, "Clipboard item 01") {
					bounds = n.Bounds
					break
				}
			}
			return designspec.LayoutFrame{Image: tt.Image(), Item: bounds}
		}
		// ClickAt has painted exactly one frame. Do not settle before sampling it.
		first := capture()
		tt.Frame()
		next := capture()
		tt.Advance(64 * time.Millisecond)
		mid := capture()
		tt.Advance(350 * time.Millisecond)
		settled := capture()
		if settled.Item.W <= 0 || settled.Item.H <= 0 {
			t.Fatalf("missing settled %s result", target.mode)
		}
		for i, frame := range []designspec.LayoutFrame{first, next, mid} {
			vs := designspec.EvaluateLayoutFrame(contract, ctx, bar.Bounds, frame, settled)
			if dir := os.Getenv("UNIC_DESIGNSPEC_SHOT_DIR"); designspec.ShouldSaveShot(dir, len(vs) > 0) {
				name := fmt.Sprintf("%s-%s-%s-%s-%.0fx", target.mode, ctx.Theme, ctx.Locale, vp.Name, ctx.Scale)
				designspec.SaveShot(t, dir, fmt.Sprintf("%s-%d.png", name, i), frame.Image)
				if i == 0 {
					designspec.SaveShot(t, dir, name+"-settled.png", settled.Image)
				}
			}
			if len(vs) > 0 {
				t.Fatalf("%s sample %d: %s", target.mode, i, designspec.FormatViolations(vs))
			}
		}
	}
}
