package boardui

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// SwitchProps implements the pinned source md track. Shape is pill or rectangle.
// LabelHidden keeps Label accessible while the application owns visible copy.
type SwitchProps struct {
	Label, Shape          string
	LabelHidden, Disabled bool
}

// Switch uses SwitchBase for pointer, Space, focus and checked accessibility.
func (k Kit) Switch(value *ui.Signal[bool], p SwitchProps) ui.Element {
	if value == nil {
		panic("boardui: Switch requires Value")
	}
	if p.Shape != "" && p.Shape != "pill" && p.Shape != "rectangle" {
		panic("boardui: unsupported Switch shape")
	}
	e := ui.SwitchBase(value).Label(p.Label).Disabled(p.Disabled).DimDisabled(false).FocusRing(false).
		Style(s.Align(s.Center), s.Gap(8))
	e.Children(func() {
		// Exact md dimensions from switch.tsx at ec5c5eb3.
		trackRadius, thumbRadius, chipRadius := float32(12), float32(9), float32(3.75)
		if p.Shape == "rectangle" {
			trackRadius, thumbRadius, chipRadius = 4.5, 1.5, .75
		}
		track := ui.Box().Key("track").Style(controlSize(42, 24), s.NoShrink(true), s.Radius(trackRadius),
			s.Dynamic(func() s.Attr {
				if value.Get() {
					return s.Of(gradient(k.Color("accent-500"), k.Color("accent-600"), 180),
						s.Shadow(s.BoxShadow{Y: 1.5, Color: k.Color("control-highlight"), Inset: true},
							s.BoxShadow{Spread: .75, Color: k.Color("accent-500"), Inset: true}))
				}
				return s.Background(k.Color("background-tertiary-default"))
			}))
		if p.Disabled {
			track.Style(s.Opacity(.5))
		}
		track.DrawOver(func(p *ui.Painter, r ui.Rect) {
			if e.FocusVisible() {
				p.FocusRing(r, trackRadius)
			}
		})
		ui.Effect(func() { e.FocusVisible(); track.Repaint() })
		x := ui.AnimateTo(func() float32 {
			if value.Get() {
				return 21
			}
			return 3
		}, ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.CubicBezier(.25, .1, .25, 1)})
		track.Children(func() {
			ui.Box().Key("thumb").Style(s.Position(s.Absolute), s.Left(x.Get), s.Top(3), controlSize(18, 18),
				s.Radius(thumbRadius), s.Align(s.Center), s.Justify(s.Center),
				ui.GradientFill(ui.LinearGradient{From: k.Color("control-indicator-background"), To: k.Color("control-indicator-background-subtle"), Start: .43837, End: 1, Angle: 180, Oklab: true}),
				s.Shadow(s.BoxShadow{Y: 3, Blur: 3, Color: k.Color("switch-thumb-shadow")}, s.BoxShadow{Y: .75, Color: k.Color("switch-thumb-edge")})).Children(func() {
				ui.Box().Key("chip").Style(controlSize(7.5, 7.5), s.Radius(chipRadius),
					s.Shadow(s.BoxShadow{Y: 3, Blur: 3, Color: k.Color("switch-thumb-shadow")}),
					s.Dynamic(func() s.Attr {
						start, end, edge := "switch-off-chip-start", "switch-off-chip-end", k.Color("border-button-default").Alpha(.5)
						if value.Get() {
							start, end, edge = "switch-on-chip-start", "switch-on-chip-end", k.Color("accent-600")
						}
						return s.Of(border(.375, edge), ui.GradientFill(ui.LinearGradient{From: k.Color(start), To: k.Color(end), Start: .43837, End: 1, Oklab: true}))
					})).AccessHidden(true)
			})
		})
		if !p.LabelHidden && p.Label != "" {
			k.Text(p.Label, "body-medium").Key("label")
		}
	})
	return e
}
