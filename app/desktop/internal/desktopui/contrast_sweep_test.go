package desktopui

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/designspec"
)

// Use a separate fixture: even cancelled presses can move keyboard focus.
// The static law matrix covers translations and scales. Sweep every visible
// target at 2x so thin glyph strokes have full-coverage pixels.
func runContrastSweep(t *testing.T, spec *designspec.CompiledSpec) {
	for _, sc := range spec.Scenes {
		vp := spec.Laws.Matrix.Viewports[0]
		if sc.CustomViewport != nil {
			vp = *sc.CustomViewport
		}
		for _, theme := range spec.Laws.Matrix.Themes {
			t.Run(sc.ID+"/"+theme, func(t *testing.T) {
				ctx := designspec.EvalContext{Scene: sc.ID, Theme: theme, Locale: "zh-CN", Viewport: vp, Scale: 2}
				tt, _ := renderDesignSpecScene(t, sc.ID, theme, ctx.Locale, vp, ctx.Scale)
				tt.MoveTo(ui.Point{X: 1, Y: 1})
				settleIdleFrame(tt)
				sweepContrastFrame(t, spec, ctx, tt, false)
				if sc.ID == "history" {
					t.Run("menu", func(t *testing.T) {
						menu, _ := renderDesignSpecScene(t, sc.ID, theme, ctx.Locale, vp, ctx.Scale)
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

func sweepContrastFrame(t *testing.T, spec *designspec.CompiledSpec, ctx designspec.EvalContext, tt *ui.Tester, menuOnly bool) {
	t.Helper()
	idle := tt.AccessAll()
	check := func(state string, nodes []ui.AccessInfo, target int) {
		img := tt.Image()
		visible := contrastNodes(nodes, designSpecLayoutBounds(t, tt, nodes), ctx.Viewport)
		vs := designspec.EvaluateTargetContrast(spec, ctx, img, visible, target)
		if len(vs) == 0 {
			return
		}
		if dir := os.Getenv("UNIC_DESIGNSPEC_SHOT_DIR"); dir != "" {
			name := fmt.Sprintf("%s-%s-%s-%d.png", strings.ReplaceAll(ctx.Scene, ":", "_"), ctx.Theme, state, target)
			saveDesignSpecShot(t, dir, name, designspec.AnnotateImage(img, vs, ctx.Scale))
		}
		t.Errorf("%s: %s", state, designspec.FormatViolations(vs))
	}
	check("idle-selected", idle, -1)
	known := make(map[contrastTarget]bool, len(idle))
	for _, n := range idle {
		known[contrastID(n)] = true
	}
	measure := func(state string, n ui.AccessInfo) bool {
		nodes := tt.AccessAll()
		for i, cur := range nodes {
			if contrastID(cur) == contrastID(n) {
				check(state, nodes, i)
				return true
			}
		}
		return false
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
		openBefore := len(boarduiPopupEntries(tt))
		tt.Press(p, 0)
		if measure("pressed", n) {
			visits++
		}
		tt.CancelPress()
		// Some menu triggers open on pointer down, before a click.
		if !menuOnly && len(boarduiPopupEntries(tt)) > openBefore {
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
