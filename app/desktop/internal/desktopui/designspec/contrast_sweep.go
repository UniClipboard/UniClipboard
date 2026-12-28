package designspec

import (
	"fmt"
	"image"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
)

// Use a separate fixture: even cancelled presses can move keyboard focus.
// The static law matrix covers translations and scales. Sweep every visible
// target at 2x so thin glyph strokes have full-coverage pixels.
func (spec *CompiledSpec) RunContrastSweep(t *testing.T, panel bool, render RenderScene) {
	for _, sc := range spec.Scenes {
		if PanelScene(sc.ID) != panel {
			continue
		}
		vp := spec.Laws.Matrix.Viewports[0]
		if sc.CustomViewport != nil {
			vp = *sc.CustomViewport
		}
		for _, theme := range spec.Laws.Matrix.Themes {
			t.Run(sc.ID+"/"+theme, func(t *testing.T) {
				ctx := EvalContext{Scene: sc.ID, Theme: theme, Locale: "zh-CN", Viewport: vp, Scale: 2}
				tt, _ := render(t, sc.ID, theme, ctx.Locale, vp, ctx.Scale)
				tt.MoveTo(ui.Point{X: 1, Y: 1})
				SettleIdleFrame(tt)
				sweepContrastFrame(t, spec, ctx, tt, false)
				if sc.ID == "history" {
					t.Run("menu", func(t *testing.T) {
						menu, _ := render(t, sc.ID, theme, ctx.Locale, vp, ctx.Scale)
						row, ok := menu.AccessByRole(ui.RoleListItem, "HTTP 服务示例")
						if !ok {
							t.Fatal("missing history menu target")
						}
						menu.RightClickAt(row.Bounds.Center())
						menu.Advance(200 * time.Millisecond)
						sweepContrastFrame(t, spec, ctx, menu, true)
					})
				}
			})
		}
	}
}

type contrastTarget struct {
	role   ui.AccessRole
	bounds ui.Rect
	name   string
}

func contrastID(n ui.AccessInfo) contrastTarget { return contrastTarget{n.Role, n.Bounds, n.Name} }

func (spec *CompiledSpec) checkContrast(t *testing.T, ctx EvalContext, tt *ui.Tester, state string, nodes []ui.AccessInfo, target int) {
	t.Helper()
	img := tt.Image()
	visible := contrastNodes(nodes, LayoutBounds(t, tt, nodes), ctx.Viewport)
	vs := EvaluateTargetContrast(spec, ctx, img, visible, target)
	if len(vs) == 0 {
		return
	}
	if dir := os.Getenv("UNIC_DESIGNSPEC_SHOT_DIR"); dir != "" {
		name := fmt.Sprintf("%s-%s-%s-%d.png", strings.ReplaceAll(ctx.Scene, ":", "_"), ctx.Theme, state, target)
		SaveShot(t, dir, name, AnnotateImage(img, vs, ctx.Scale))
	}
	t.Errorf("%s: %s", state, FormatViolations(vs))
}

func sweepContrastFrame(t *testing.T, spec *CompiledSpec, ctx EvalContext, tt *ui.Tester, menuOnly bool) {
	t.Helper()
	idle := tt.AccessAll()
	spec.checkContrast(t, ctx, tt, "idle-selected", idle, -1)
	known := make(map[contrastTarget]bool, len(idle))
	for _, n := range idle {
		known[contrastID(n)] = true
	}
	measure := func(state string, n ui.AccessInfo) bool {
		nodes := tt.AccessAll()
		i := slices.IndexFunc(nodes, func(candidate ui.AccessInfo) bool { return contrastID(candidate) == contrastID(n) })
		if i < 0 {
			return false
		}
		spec.checkContrast(t, ctx, tt, state, nodes, i)
		return true
	}
	visits := 0
	var visit func(ui.AccessInfo)
	visit = func(n ui.AccessInfo) {
		if n.Disabled || n.Offscreen || (!spec.ContrastRoles[n.Role] && n.Role != ui.RoleListItem) {
			return
		}
		p := n.Bounds.Center()
		tt.MoveTo(p)
		// A list row may reveal a button which was absent from the idle tree.
		for _, child := range tt.AccessAll() {
			key := contrastID(child)
			if spec.ContrastRoles[child.Role] && !known[key] && n.Bounds.Contains(child.Bounds.Center()) {
				known[key] = true
				visit(child)
				tt.MoveTo(p)
			}
		}
		if !spec.ContrastRoles[n.Role] {
			return
		}
		if !measure("hover", n) {
			return
		}
		openBefore := len(proof.PopupEntries(tt))
		tt.Press(p, 0)
		if measure("pressed", n) {
			visits++
		}
		tt.CancelPress()
		// Some menu triggers open on pointer down, before a click.
		if !menuOnly && len(proof.PopupEntries(tt)) > openBefore {
			tt.Key(0, ui.KeyEscape)
			tt.Advance(250 * time.Millisecond)
		}
	}
	for _, n := range idle {
		if menuOnly && n.Role != ui.RoleMenuItem && n.Role != ui.RoleMenuItemCheckBox && n.Role != ui.RoleMenuItemRadio {
			continue
		}
		visit(n)
	}
	if menuOnly && visits == 0 {
		t.Fatal("no active context menu items")
	}
}

// The copy button only exists after row hover. Hover it again to exercise
// the accent fill, which used to leave both glyphs in secondary gray.
func checkQuickCopyHover(t *testing.T, tt *ui.Tester, spec *CompiledSpec, ctx EvalContext, label, shotDir string) {
	t.Helper()
	center := func(b ui.Rect) ui.Point { return ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2} }
	row, ok := tt.AccessByRole(ui.RoleListItem, "HTTP 服务示例")
	if !ok {
		t.Fatal("missing history row for quick-copy hover")
	}
	tt.MoveTo(center(row.Bounds))
	find := func() (ui.AccessInfo, bool) {
		for _, n := range tt.AccessAll() {
			if n.Role == ui.RoleButton && n.Name == label && row.Bounds.Contains(center(n.Bounds)) {
				return n, true
			}
		}
		return ui.AccessInfo{}, false
	}
	proof.WaitView(t, tt, func() bool { _, found := find(); return found })
	button, _ := find()
	tt.MoveTo(center(button.Bounds))
	img := SettleIdleFrame(tt)
	button, ok = find()
	if !ok || button.Bounds.W < 36 || button.Bounds.H < 20 {
		t.Fatalf("quick-copy unavailable for contrast measurement: %+v", button.Bounds)
	}
	// Exclude the leading icon so a bright icon cannot mask a dim label.
	// RGBA subimages retain the original screen coordinates.
	labelArea := img.Bounds()
	labelArea.Min.X = int((button.Bounds.X + 6.5 + 10.5 + 3.5) * ctx.Scale)
	labelImg := img.SubImage(labelArea).(*image.RGBA)
	vs := EvaluateContrast(spec, ctx, labelImg, []ui.AccessInfo{button})
	if ShouldSaveShot(shotDir, len(vs) > 0) {
		SaveShot(t, shotDir, fmt.Sprintf("quick-copy-%s-%s-%s-%.0fx.png", ctx.Theme, ctx.Locale, ctx.Viewport.Name, ctx.Scale), img)
	}
	if len(vs) > 0 {
		t.Fatal(FormatViolations(vs))
	}
}

// Keep scroll clipping for pixel sampling. A card crossing the window edge
// may expose only its illustration, with the entire label below the fold.
func contrastNodes(visible, layout []ui.AccessInfo, vp Viewport) []ui.AccessInfo {
	nodes := append([]ui.AccessInfo(nil), visible...)
	for i, n := range layout {
		if n.Bounds.Y < 0 || n.Bounds.Y+n.Bounds.H > float32(vp.Height) {
			nodes[i].Offscreen = true
		}
	}
	return nodes
}
