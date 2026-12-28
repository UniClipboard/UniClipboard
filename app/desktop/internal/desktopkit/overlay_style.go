package desktopkit

import (
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
)

// Application overlays share the pinned BoardUI surface and motion resources.
func (k Kit) shadowed(e ui.Element, name string) ui.Element {
	shadows := k.native().Shadows(name)
	if len(shadows) == 0 {
		return e
	}
	boxShadows := make([]style.BoxShadow, len(shadows))
	for i, shadow := range shadows {
		boxShadows[i] = style.BoxShadow{
			X: shadow.X, Y: shadow.Y, Blur: shadow.Blur, Spread: shadow.Spread,
			Color: shadow.Color, Inset: shadow.Inset,
		}
	}
	return e.Style(style.Shadow(boxShadows))
}

// Dim inactive controls without hiding the workspace. Dark surfaces need
// more separation from the panel. Share this override only across modals.
var defaultDialogColors = sync.OnceValue(func() *boardui.ColorTheme {
	colors, err := boardui.NewColorTheme(
		map[string]style.Color{"dialog-backdrop": style.RGBA(100, 108, 120, .36)},
		map[string]style.Color{"dialog-backdrop": style.RGBA(0, 0, 0, .48)},
	)
	if err != nil {
		panic(err)
	}
	return colors
})

func (k Kit) modalKit() boardui.Kit {
	if k.Colors == nil {
		k.Colors = defaultDialogColors()
	}
	return k.native()
}

func (k Kit) scrim() style.Color {
	return k.modalKit().Color("dialog-backdrop")
}
func (k Kit) fgTone() (style.Color, style.Color, style.Color) {
	return k.Color("text-primary"), k.Color("text-secondary"), k.Color("text-tertiary")
}
func (k Kit) dangerText() style.Color            { return k.Color("text-error-primary") }
func (k Kit) hoverFill() style.Color             { return k.Color("dropdown-item-hover-background") }
func (k Kit) dividerColor() style.Color          { return k.Color("separator-border") }
func (k Kit) swatchColor(t TagColor) style.Color { return k.SwatchColor(t) }
func (k Kit) popupSurface(panel ui.Element) ui.Element {
	panel.Style(style.Padding(boardui.Number("select-popup-padding"))).Style(style.Radius(boardui.Number("select-popup-radius"))).
		Style(style.Background(k.Color("background-popover"))).Style(style.BorderWidth(1), style.BorderColor(k.Color("separator-border"))).
		Style(style.MinWidth(200)).Style(style.TextColor(k.Color("text-primary")))
	panel.Style(style.Enter(style.Scale(.95), style.Opacity(0)), ui.Animate(&ui.Transition{
		Animation: ui.Animation{Duration: time.Duration(boardui.Number("popover-ms")) * time.Millisecond, Ease: easePopoverOut},
		Colors:    true, Pose: true, Opacity: true,
	}))
	return k.shadowed(panel, "dropdown")
}
func (k Kit) dialogSurface(panel ui.Element) ui.Element {
	return k.shadowed(panel.Style(style.Radius(boardui.Number("dialog-radius"))).Style(style.Background(k.Color("background-popover"))).Style(style.TextColor(k.Color("text-primary"))), "dropdown")
}
func drawCheck(e ui.Element, col style.Color, w float32) {
	e.Draw(func(p *ui.Painter, r ui.Rect) {
		var path ui.Path
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		path.MoveTo(cx-4, cy)
		path.LineTo(cx-1, cy+3)
		path.LineTo(cx+4.5, cy-3.5)
		p.StrokePath(&path, w, col)
	})
}
func itoa(n int) string { return strconv.Itoa(n) }

// parseCustomColor remains for persisted user tag colors; no theme CSS is parsed.
func parseCustomColor(s string) (style.Color, bool) {
	if !strings.HasPrefix(s, "#") {
		return style.Color{}, false
	}
	return parseColor(s)
}
