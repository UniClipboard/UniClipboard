package desktopkit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
)

type ToggleButtonProps struct {
	Size ControlSize
	Icon IconName
	// Label is the accessible name of an icon-only toggle.
	Label    string
	Tooltip  string
	Disabled bool
}

// ToggleButton stays pressed while on is true. An icon-only toggle uses p.Label.
func (k Kit) ToggleButton(on *ui.Signal[bool], label string, p ToggleButtonProps) ui.Element {
	size := "medium"
	if p.Size == SizeSmall {
		size = "small"
	}
	props := boardui.ButtonProps{Size: size, Label: p.Label, Disabled: p.Disabled, IconOnly: label == "",
		VariantValue: func() string {
			if on.Get() {
				return "primary"
			}
			return "secondary"
		},
	}
	if p.Icon != "" {
		props.Leading = func(size float32) { k.Icon(p.Icon, size).AccessHidden(true) }
	}
	e := k.native().DressButton(ui.ToggleBase(on), label, props)
	tip := p.Tooltip
	if tip == "" && label == "" {
		tip = p.Label
	}
	if tip != "" {
		e.Tooltip(tip)
	}
	return e
}

// CheckedControlProps configures a checkbox; its checked state is caller-owned.
type CheckedControlProps struct {
	// Label is the accessible name; shown next to the control unless LabelHidden.
	Label       string
	LabelHidden bool
	Disabled    bool
}

// SwitchProps configures an unlabeled visual switch. The enclosing row owns
// visible text. Label remains available to assistive technology.
type SwitchProps struct {
	Label    string
	Disabled bool
}

type CheckboxProps = CheckedControlProps

func (k Kit) Switch(on *ui.Signal[bool], p SwitchProps) ui.Element {
	return k.native().Switch(on, boardui.SwitchProps{Label: p.Label, LabelHidden: true, Disabled: p.Disabled})
}

func (k Kit) Checkbox(checked *ui.Signal[bool], p CheckboxProps) ui.Element {
	return k.native().Checkbox(checked, boardui.CheckboxProps{Label: p.Label, LabelHidden: p.LabelHidden, Disabled: p.Disabled})
}

type SliderProps struct {
	Label          string
	Min, Max, Step float64
	HideTooltip    bool
	// Compact draws a refined thin toolbar slider (4px track, 14px thumb, no tooltip bubble).
	Compact bool
}

func (k Kit) Slider(value *ui.Signal[float64], p SliderProps) ui.Element {
	step := p.Step
	if step <= 0 {
		step = (p.Max - p.Min) / 100
	}
	if p.Compact {
		return k.compactSlider(value, p, step)
	}
	return k.native().Slider(value, boardui.SliderProps{Label: p.Label, HideLabel: true, HideTooltip: p.HideTooltip, Min: p.Min, Max: p.Max, Step: step})
}

func (k Kit) compactSlider(value *ui.Signal[float64], p SliderProps, step float64) ui.Element {
	slider := ui.SliderBase(value, p.Min, p.Max, ui.SliderOptions{Step: step}).
		Label(p.Label).FocusRing(false).Group().Style(s.Height(28), s.Width(74), s.Padding(0))
	fraction := func() s.Length {
		if p.Max <= p.Min {
			return s.Percent(0)
		}
		return s.Percent(100 * min(max(float32((value.Get()-p.Min)/(p.Max-p.Min)), 0), 1))
	}
	slider.Children(func() {
		ui.Box().Key("track").Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(12), s.Height(4), s.Radius(2),
			s.Background(k.Color("background-tertiary-default")),
			s.GroupHover(s.Background(k.Color("background-tertiary-hover")))).AccessHidden(true)
		ui.Box().Key("fill").Style(s.Position(s.Absolute), s.Left(0), s.Top(12), s.Width(fraction), s.Height(4), s.Radius(2),
			s.Background(k.Color("accent-500"))).AccessHidden(true)
		ui.Box().Key("thumb").Style(s.Position(s.Absolute), s.Left(fraction), s.Top(7), s.Width(14), s.Height(14), s.Radius(7), s.X(-7),
			s.Background(k.Color("control-indicator-background")), s.BorderWidth(1.5), s.BorderColor(k.Color("accent-500")),
			s.Shadow(s.BoxShadow{Y: 1, Blur: 3, Color: k.Color("toggle-shadow")}),
			s.GroupPressed(s.Shadow(s.BoxShadow{Y: 2, Blur: 6, Color: k.Color("accent-500").Alpha(.32)}))).AccessHidden(true)
	})
	return slider
}
