package boardui

import (
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// SliderProps implements a source single horizontal slider. The exact-value
// bubble is visible by default. Range and RTL are outside this API.
type SliderProps struct {
	Label, ThumbLabel                string
	Min, Max, Step                   float64
	Disabled, HideLabel, HideTooltip bool
	FormatValue                      func(float64) string
}

// Slider delegates drag, keyboard and accessibility input to SliderBase.
func (k Kit) Slider(value *ui.Signal[float64], p SliderProps) ui.Element {
	if value == nil {
		panic("boardui: Slider requires Value")
	}
	if p.Max <= p.Min {
		panic("boardui: Slider requires Max > Min")
	}
	name := p.ThumbLabel
	if name == "" {
		name = p.Label
	}
	if name == "" {
		name = "Value"
	}
	step := p.Step
	if step <= 0 {
		step = 1
	}
	fraction := func() s.Length {
		return s.Percent(100 * float32(min(1, max(0, (value.Get()-p.Min)/(p.Max-p.Min)))))
	}
	var slider ui.Element
	ui.Column().Style(s.MinWidth(0), s.Gap(8)).Children(func() {
		if p.Label != "" && !p.HideLabel {
			k.Text(p.Label, "body-medium").Key("label")
		}
		dragging, hovered := ui.NewSignal(false), ui.NewSignal(false)
		slider = ui.SliderBase(value, p.Min, p.Max, ui.SliderOptions{Step: step}).Key("slider").Label(name).
			Disabled(p.Disabled).DimDisabled(false).FocusRing(false).
			OnPress(dragging.Set).OnHover(hovered.Set).
			Style(s.Height(32), s.Width(100), s.Padding(0))
		if !p.HideTooltip {
			slider.Style(s.MarginTop(32))
		}
		if p.Disabled {
			slider.Style(s.Opacity(.5))
		}
		anim := ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.CubicBezier(.25, .1, .25, 1)}, Colors: true, Shadow: true, Pose: true})
		slider.Children(func() {
			ui.Box().Key("track").Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(13), s.Height(6), s.Radius(3),
				s.Background(func() s.Color {
					if hovered.Get() {
						return k.Color("background-tertiary-hover")
					}
					return k.Color("background-tertiary-default")
				}),
				s.Shadow(s.BoxShadow{Y: 1, Blur: 1, Color: k.Color("slider-track-shadow"), Inset: true}), anim).AccessHidden(true)
			ui.Box().Key("selected").Style(s.Position(s.Absolute), s.Left(0), s.Top(13), s.Width(fraction), s.Height(6), s.Radius(3),
				gradient(k.Color("accent-500"), k.Color("accent-600"), 90),
				s.Shadow(s.BoxShadow{Y: 1, Color: k.Color("slider-highlight"), Inset: true}, s.BoxShadow{Y: 1, Blur: 2, Color: k.Color("slider-accent-shadow")})).AccessHidden(true)
			thumb := ui.Box().Key("thumb").Style(s.Position(s.Absolute), s.Left(fraction), s.Top(6), s.Translate(-10, 0), controlSize(20, 20),
				s.Radius(10), s.Align(s.Center), s.Justify(s.Center), s.Background(k.Color("control-indicator-background")), border(1, k.Color("border-button-default")), anim,
				s.Shadow(s.BoxShadow{Y: 2, Blur: 4, Color: k.Color("slider-thumb-shadow")}, s.BoxShadow{Y: 1, Color: k.Color("slider-thumb-highlight"), Inset: true})).AccessHidden(true)
			if !p.Disabled {
				thumb.Style(s.Hover(s.Scale(1.05), s.BorderColor(k.Color("border-button-hover"))),
					s.Dynamic(func() s.Attr {
						if dragging.Get() {
							return s.Of(s.Scale(1.1), s.BorderColor(k.Color("accent-500")), s.Shadow(s.BoxShadow{Y: 3, Blur: 8, Color: k.Color("accent-600").Alpha(.22)}))
						}
						return s.Of()
					}))
			}
			thumb.DrawOver(func(pt *ui.Painter, r ui.Rect) {
				if slider.FocusVisible() {
					pt.FocusRing(r, 10)
				}
			})
			ui.Effect(func() { slider.FocusVisible(); thumb.Repaint() })
			thumb.Children(func() { k.sliderThumbContents(dragging, &slider, p, value) })
		})
	})
	return slider
}

func (k Kit) sliderThumbContents(dragging *ui.Signal[bool], slider *ui.Element, p SliderProps, value *ui.Signal[float64]) {
	ui.Box().Key("dot").Style(controlSize(8, 8), s.Radius(4),
		s.Dynamic(func() s.Attr {
			from, to := k.Color("accent-500"), k.Color("accent-600")
			if dragging.Get() || slider.Focused() {
				from, to = sourceBrightness(from, 1.1), sourceBrightness(to, 1.1)
			}
			return gradient(from, to, 180)
		}), s.Shadow(s.BoxShadow{Y: 1, Color: k.Color("slider-highlight"), Inset: true}))
	if !p.HideTooltip {
		k.sliderTooltip(value, p.FormatValue, func() bool { return dragging.Get() || slider.Focused() })
	}
}

func (k Kit) sliderTooltip(value *ui.Signal[float64], format func(float64) string, active func() bool) {
	bubble := ui.Box().Key("bubble").Style(s.Position(s.Absolute), s.Bottom(29), s.Left(s.Percent(50)),
		s.TranslatePercent(-50, 0), s.Height(28), s.MinWidth(32), s.PaddingX(8), s.Radius(8), border(1, k.Color("border-button-default")),
		s.Background(k.Color("background-primary-default")), s.Align(s.Center), s.Justify(s.Center),
		s.Dynamic(func() s.Attr {
			if active() {
				return s.Of(s.Y(-2), k.shadowStyle("dropdown"))
			}
			return k.shadowStyle("xs")
		})).AccessHidden(true)
	bubble.Children(func() {
		ui.Text(func() string {
			v := value.Get()
			if format != nil {
				return format(v)
			}
			return fmt.Sprintf("%g", v)
		}).Key("value").Style(typeStyle("caption-1-medium"), s.NoWrap(true), s.Ellipsis("…"))
		ui.Box().Key("arrow").Style(s.Position(s.Absolute), s.Bottom(-4.5), s.Left(s.Percent(50)), s.TranslatePercent(-50, 0),
			s.Rotate(45), controlSize(8, 8), s.Background(k.Color("background-primary-default")),
			s.BorderWidth(0, 1, 1, 0), s.BorderColor(k.Color("border-button-default")))
	})
}

func sourceBrightness(c s.Color, scale float32) s.Color {
	adjust := func(channel uint8) uint8 { return uint8(min(float32(channel)*scale+.5, 255)) }
	return s.RGBA(adjust(c.R), adjust(c.G), adjust(c.B), float32(c.A)/255)
}
