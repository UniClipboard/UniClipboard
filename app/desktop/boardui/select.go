package boardui

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// SelectItem has stable identity independent of its visible label.
type SelectItem struct {
	Value, Label string
	Disabled     bool
}

// SelectProps keeps the choice and open signal in the caller. A nil Open
// creates state scoped to the mounted control. Value is required.
type SelectProps struct {
	Value                                        *ui.Signal[string]
	Open                                         *ui.Signal[bool]
	Items                                        []SelectItem
	Label, Description, Error, Placeholder, Size string
	Disabled                                     bool
	// HideLabel keeps the accessible name without painting a duplicate label.
	HideLabel bool
	// RenderValue paints both the current choice and its list option.
	RenderValue func(value, label string, option bool)
}

// Select renders a non-modal native listbox. Keyboard focus stays separate from
// the value until an option is activated.
func (k Kit) Select(p SelectProps) ui.Element {
	if p.Value == nil {
		panic("boardui: Select requires Value")
	}
	size := p.Size
	if size == "" || size == "medium" {
		size = "md"
	}
	if size == "small" {
		size = "sm"
	}
	m := Geometry("select", size)
	typeName := "body-medium"
	if size == "sm" {
		typeName = "body-2-medium"
	}
	c := ui.Current()
	open := p.Open
	if open == nil || p.Disabled {
		open = ui.NewSignal(false)
	}
	text := func() string {
		selected := p.Value.Get()
		for _, item := range p.Items {
			if item.Value == selected {
				return item.Label
			}
		}
		return p.Placeholder
	}
	var trigger ui.Element
	ui.Column().Style(s.MinWidth(0), s.Gap(Number("select-popup-gap"))).Children(func() {
		var label ui.Element
		if p.Label != "" && !p.HideLabel {
			label = k.Text(p.Label, "body-medium").Key("label")
		}
		trigger = ui.ButtonBase().Key("select").Role(ui.RolePopUpButton).HasPopup(ui.PopupListBox).Label(p.Label).
			Disabled(p.Disabled).DimDisabled(false).Expanded(open).Invalid(p.Error != "").Value(text).
			FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2).
			Style(s.Height(m.Height), s.Padding(m.PaddingY, m.PaddingX), s.Radius(m.Radius), s.Gap(m.Gap),
				s.MinWidth(0), typeStyle(typeName), border(m.BorderWidth, k.Color("border-button-default")))
		if label.Valid() {
			trigger.LabelledBy(label)
		}
		if p.Disabled {
			trigger.Style(s.Background(k.Color("background-primary-disabled")), s.TextColor(k.Color("text-tertiary")))
		} else {
			trigger.Style(s.Background(k.Color("background-primary-default")), s.TextColor(k.Color("text-primary")), k.shadowStyle("xs"),
				s.Hover(s.Background(k.Color("background-primary-hover")), s.BorderColor(k.Color("border-button-hover"))))
			trigger.OnClick(func() { open.Set(!open.Peek()) })
			// The trigger's focus scope includes its popover. Returning from an
			// option to the trigger on press must leave the toggle to OnClick.
			trigger.OnFocusLeave(func() { open.Set(false) })
			trigger.OnKey(func(event ui.KeyEvent) bool { return handleSelectKey(open, event) })
		}
		trigger.Children(func() {
			if p.RenderValue != nil {
				ui.DynamicOn(p.Value.Get, func(value string) { p.RenderValue(value, text(), false) })
			} else {
				ui.Text(text).Key("value").Style(s.NoWrap(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
			}
			ui.Icon(IconSVG("chevron-down")).Key("chevron").
				Style(controlSize(m.IconSize, m.IconSize), s.NoShrink(true), s.TextColor(k.Color("text-primary")),
					s.Rotate(func() float32 {
						if open.Get() {
							return 180
						}
						return 0
					}), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: time.Duration(Number("select-chevron-ms")) * time.Millisecond,
						Ease: ui.CubicBezier(Number("select-chevron-ease-x1"), Number("select-chevron-ease-y1"), Number("select-chevron-ease-x2"), Number("select-chevron-ease-y2"))}, Pose: true})).
				AccessHidden(true)
		})
		if p.Description != "" {
			description := k.Text(p.Description, "caption-1-medium").Key("description").Style(s.TextColor(k.Color("text-secondary")))
			trigger.DescribedBy(description)
		}
		if p.Error != "" {
			message := k.Text(p.Error, "caption-1-medium").Key("error").Style(s.TextColor(k.Color("text-error-primary")))
			trigger.ErrorMessage(message)
		}
		ui.PopoverBase(trigger, open, func(panel ui.Element) {
			k.selectOptions(c, panel, trigger, open, p, typeName, size)
		}, ui.Placement{Offset: Number("select-popup-offset")})
	})
	return trigger
}

func handleSelectKey(open *ui.Signal[bool], event ui.KeyEvent) bool {
	if !open.Peek() && (event.Key == ui.KeyDown || event.Key == ui.KeyUp) {
		open.Set(true)
		return true
	}
	return false
}

func (k Kit) selectOptions(c *ui.Context, panel, trigger ui.Element, open *ui.Signal[bool], p SelectProps, typeName, size string) {
	panel.Role(ui.RoleListBox).KeepFocus().Label(p.Label).Style(
		s.MinWidth(0), s.Width(func() float32 { return max(0, min(Number("select-popup-width"), c.Size().Get().Width-32)) }),
		s.MaxHeight(func() float32 { return max(32, c.Size().Get().Height-32) }),
		s.Padding(Number("select-popup-padding")), s.Gap(Number("select-popup-gap")), s.Radius(Number("select-popup-radius")),
		border(1, k.Color("border-button-default")), s.Background(k.Color("background-popover")), k.shadowStyle("dropdown"),
		s.Enter(s.Opacity(0), s.Scale(.95), s.Blur(2)), s.Exit(s.Opacity(0), s.Scale(.95), s.Blur(2)),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: time.Duration(Number("popover-ms")) * time.Millisecond,
			Ease: ui.CubicBezier(Number("popover-ease-x1"), Number("popover-ease-y1"), Number("popover-ease-x2"), Number("popover-ease-y2"))}, Pose: true, Opacity: true}),
	)
	var initialFocus ui.Element
	panel.Children(func() {
		ui.ScrollView().Key("options").Style(s.MaxHeight(Number("select-popup-max-height"))).
			Children(func() {
				ui.Column().Key("rows").FocusGroup(ui.Vertical).Style(s.Gap(Number("select-popup-gap"))).Children(func() {
					k.selectOptionRows(p, typeName, size, &initialFocus, open, trigger)
				})
			})
	})
	initialFocus.AutoFocus()
}

func (k Kit) selectOptionRows(p SelectProps, typeName, size string, initialFocus *ui.Element, open *ui.Signal[bool], trigger ui.Element) {
	for i, item := range p.Items {
		rowInk := "text-primary"
		if item.Disabled {
			rowInk = "text-disabled"
		}
		highlight := s.Background(k.Color("dropdown-item-hover-background"))
		row := ui.ButtonBase().Key(item.Value).Role(ui.RoleOption).Label(item.Label).
			Checked(func() bool { return p.Value.Get() == item.Value }).
			PositionInSet(i+1, len(p.Items)).TabStop(false).FocusRing(false).Disabled(item.Disabled).DimDisabled(false).
			Style(s.Padding(Number("select-popup-row-padding")), s.Radius(Number("select-popup-row-radius")),
				s.Justify(s.Start), s.MinWidth(0), typeStyle(typeName), s.TextColor(k.Color(rowInk)),
				s.Focused(highlight), s.Hover(highlight), s.Checked(highlight))
		if size == "sm" {
			row.Style(s.Padding(Number("select-popup-row-padding-sm-y"), Number("select-popup-row-padding-sm-x")))
		}
		if !item.Disabled {
			if !initialFocus.Valid() || item.Value == p.Value.Peek() {
				(*initialFocus) = row
			}
			row.OnPointerMove(func(_, _ float32) { row.Focus() })
			row.OnClick(func() {
				changed := p.Value.Peek() != item.Value
				p.Value.Set(item.Value)
				open.Set(false)
				trigger.Focus()
				if changed {
					trigger.SetChanged()
				}
			})
		}
		row.Children(func() {
			if p.RenderValue != nil {
				p.RenderValue(item.Value, item.Label, true)
			} else {
				ui.Text(item.Label).Style(s.NoWrap(true), s.Ellipsis("…"), s.MinWidth(0))
			}
		})
	}
}
