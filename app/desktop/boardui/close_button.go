// Derived from official BoardUI components/base/buttons/close-button.tsx
// (commit ec5c5eb3e29c2441be63b9422cd54f411ef23466). MIT; see assets/BOARDUI-MIT.txt.
package boardui

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// CloseButtonProps configures the compact circular dismiss button ("2xs", "xs", "sm", "md").
// Label supplies the mandatory accessible name since there is no visible text.
type CloseButtonProps struct {
	// Size selects one of "2xs", "xs" (default), "sm", or "md".
	Size string
	// Label is the required accessible name for the icon-only dismiss control.
	Label    string
	Disabled bool
}

type closeButtonMetrics struct {
	container   float32
	glyph       float32
	strokeWidth float32
	inset       float32
}

var closeButtonSizes = map[string]closeButtonMetrics{
	"2xs": {container: 16, glyph: 6.8, strokeWidth: 1.6, inset: 0.57},
	"xs":  {container: 20, glyph: 10.8, strokeWidth: 2, inset: 2},
	"sm":  {container: 24, glyph: 12.6, strokeWidth: 2, inset: 2},
	"md":  {container: 32, glyph: 16.2, strokeWidth: 2.5, inset: 2},
}

// CloseButton is a native circular dismiss button with BoardUI's per-size X glyph.
func (k Kit) CloseButton(p CloseButtonProps) ui.Element {
	size := p.Size
	if size == "" {
		size = "xs"
	}
	m, ok := closeButtonSizes[size]
	if !ok {
		panic("boardui: unknown CloseButton size " + size)
	}
	if p.Label == "" {
		panic("boardui: CloseButton requires Label")
	}
	e := ui.ButtonBase().Label(p.Label).Disabled(p.Disabled).DimDisabled(false).
		Style(controlSize(m.container, m.container), s.NoShrink(true), s.Padding(0), s.Radius(m.container/2),
			s.Align(s.Center), s.Justify(s.Center), s.Background(k.Color("background-tertiary-default"))).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2)
	if p.Disabled {
		e.Style(s.Opacity(.5))
	}
	hovered, pressed := ui.NewSignal(false), ui.NewSignal(false)
	e.OnHover(hovered.Set).OnPress(pressed.Set)
	target := func() s.Color {
		if !p.Disabled && (hovered.Get() || pressed.Get()) {
			return k.Color("text-primary")
		}
		return k.Color("foreground-icon-secondary")
	}
	color := ui.NewMemo(target)
	get, peek := color.Get, color.Peek
	if !ui.Current().Preferences().ReduceMotion {
		ink := ui.AnimateColorTo(target, ui.Animation{Duration: time.Duration(Number("color-ms")) * time.Millisecond, Ease: ui.CubicBezier(.25, .1, .25, 1)})
		get, peek = ink.Get, ink.Peek
	}
	e.Children(func() {
		glyph := ui.Box().Key("glyph").Style(controlSize(m.glyph, m.glyph), s.NoShrink(true)).AccessHidden(true)
		ui.Effect(func() { get(); glyph.Repaint() })
		glyph.Draw(func(pt *ui.Painter, r ui.Rect) {
			x0, y0 := r.X+m.inset, r.Y+m.inset
			x1, y1 := r.X+m.glyph-m.inset, r.Y+m.glyph-m.inset
			p1 := (&ui.Path{}).Cap(ui.RoundCap).MoveTo(x0, y0).LineTo(x1, y1)
			p2 := (&ui.Path{}).Cap(ui.RoundCap).MoveTo(x1, y0).LineTo(x0, y1)
			pt.StrokePath(p1, m.strokeWidth, peek())
			pt.StrokePath(p2, m.strokeWidth, peek())
		})
	})
	return e
}
