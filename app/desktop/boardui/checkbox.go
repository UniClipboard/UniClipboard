package boardui

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// CheckboxProps selects the source md/sm checkbox. Label can remain accessible
// without a visible duplicate. Mixed values use CheckboxState.
type CheckboxProps struct {
	Label, Size           string
	LabelHidden, Disabled bool
}

func (k Kit) Checkbox(value *ui.Signal[bool], p CheckboxProps) ui.Element {
	if value == nil {
		panic("boardui: Checkbox requires Value")
	}
	state := func() ui.CheckState {
		if value.Get() {
			return ui.CheckOn
		}
		return ui.CheckOff
	}
	return k.dressCheckbox(ui.CheckboxBase(value), state, p)
}

// CheckboxState reuses mygo's three-state toggle model and mixed accessibility.
func (k Kit) CheckboxState(value *ui.Signal[ui.CheckState], p CheckboxProps) ui.Element {
	if value == nil {
		panic("boardui: CheckboxState requires Value")
	}
	return k.dressCheckbox(ui.CheckboxStateBase(value), value.Get, p)
}

func (k Kit) dressCheckbox(e ui.Element, state func() ui.CheckState, p CheckboxProps) ui.Element {
	size, gap, typeName := float32(16), float32(8), "body-medium"
	switch p.Size {
	case "", "md", "medium":
	case "sm", "small":
		size, gap, typeName = 14, 6, "body-2-medium"
	default:
		panic("boardui: unsupported Checkbox size")
	}
	e.Label(p.Label).Disabled(p.Disabled).DimDisabled(false).FocusRing(false).Style(s.Align(s.Center), s.Gap(gap))
	ctx := ui.Current()
	hovered := ui.NewSignal(false)
	e.OnHover(hovered.Set)
	e.Children(func() {
		box := ui.Box().Key("box").Style(controlSize(size, size), s.NoShrink(true), s.Radius(4), s.Dynamic(func() s.Attr {
			if state() != ui.CheckOff {
				from, to := "accent-500", "accent-600"
				if hovered.Get() && !p.Disabled {
					from, to = "accent-400", "accent-500"
				}
				return s.Of(gradient(k.Color(from), k.Color(to), 180),
					s.Shadow(s.BoxShadow{Y: 2, Color: k.Color("control-highlight"), Inset: true},
						s.BoxShadow{Spread: 1, Color: k.Color("accent-500"), Inset: true}))
			}
			edge := "border-checkbox-default"
			if hovered.Get() && !p.Disabled {
				edge = "border-checkbox-hover"
			}
			return s.Of(s.Background(k.Color("background-primary-default")), border(1, k.Color(edge)), k.shadowStyle("xs"))
		}))
		if p.Disabled {
			box.Style(s.Opacity(.5))
		}
		box.DrawOver(func(pt *ui.Painter, r ui.Rect) {
			if e.FocusVisible() {
				pt.FocusRing(r, 4)
			}
		})
		ui.Effect(func() { e.FocusVisible(); box.Repaint() })
		box.Children(func() {
			ui.Show(func() bool { return state() != ui.CheckOff }, func() {
				glyph := ui.Box().Key("glyph").Style(s.Position(s.Absolute), s.Left(0), s.Top(0), controlSize(size, size)).AccessHidden(true)
				current := ui.NewMemo(state)
				target := ui.NewSignal(float32(0))
				progress := ui.AnimateTo(target.Get, ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.CubicBezier(.65, 0, .35, 1)})
				cancel := ctx.After(0, func() { target.Set(1) })
				ui.OnCleanup(cancel)
				ui.Effect(func() { current.Get(); progress.Get(); glyph.Repaint() })
				glyph.Draw(func(pt *ui.Painter, r ui.Rect) {
					scale := size / 16
					x := func(v float32) float32 { return r.X + v*scale }
					y := func(v float32) float32 { return r.Y + v*scale }
					path := (&ui.Path{}).Cap(ui.RoundCap).Join(ui.RoundJoin)
					if current.Peek() == ui.CheckMixed {
						path.MoveTo(x(4.5), y(8)).LineTo(x(8), y(8)).LineTo(x(11.5), y(8))
					} else {
						path.MoveTo(x(4), y(7.7002)).LineTo(x(6.64645), y(10.3466)).CubeTo(x(6.84171), y(10.5419), x(7.15829), y(10.5419), x(7.35355), y(10.3466)).LineTo(x(12), y(5.7002)).Trim(0, progress.Peek())
					}
					pt.StrokePath(path, 2*scale, k.Color("checkbox-check"))
				})
			})
		})
		if !p.LabelHidden && p.Label != "" {
			k.Text(p.Label, typeName).Key("label")
		}
	})
	return e
}
