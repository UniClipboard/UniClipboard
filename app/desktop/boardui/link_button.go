package boardui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// DressLinkButton applies the pinned link-button.tsx paint to a native base.
// The caller retains action ownership; this does not create a navigation URL.
func (k Kit) DressLinkButton(base ui.Element, label string, p ButtonProps) ui.Element {
	size := normalizedSize(p.Size)
	m := Geometry("button", size)
	typeName := "body-medium"
	if size == "xs" {
		typeName = "caption-1-semibold"
	}
	disabled := p.Disabled || p.Busy
	name := label
	if p.Label != "" {
		name = p.Label
	}
	e := base.Label(name).Disabled(disabled).DimDisabled(false).Busy(p.Busy).Style(s.Gap(4), s.Radius(4), s.Padding(0), typeStyle(typeName))
	if disabled {
		e.Style(s.TextColor(k.Color("text-tertiary")))
	} else {
		ink, pressedInk := k.Color("accent-600"), k.Color("accent-800")
		if k.Dark {
			ink, pressedInk = k.Color("accent-400"), k.Color("accent-500")
		}
		e.Style(s.TextColor(ink), s.Pressed(s.TextColor(pressedInk)), s.Hover(s.Underline(true)))
	}
	e.FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2)
	e.Children(func() {
		if p.Leading != nil {
			p.Leading(m.IconSize)
		} else if p.Icon != "" {
			ui.Icon(IconSVG(p.Icon)).Key("leading").Style(controlSize(m.IconSize, m.IconSize)).AccessHidden(true)
		}
		if !p.IconOnly {
			ui.Text(label).Key("label").Style(s.NoWrap(true), s.Ellipsis("…"))
		}
	})
	return e
}
