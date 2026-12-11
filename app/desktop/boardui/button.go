package boardui

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ButtonProps preserves the fixed source's named variants and sizes. An empty
// label with Icon is icon-only. Label supplies its accessible name. Busy is a
// host state: it shows a progress indicator, disables activation, and exposes
// the accessibility busy flag.
type ButtonProps struct {
	Variant, Size             string
	Icon, TrailingIcon, Label string
	IconOnly                  bool
	Disabled, Busy            bool
	// VariantValue overrides Variant for a live variant such as a pressed toggle.
	VariantValue func() string
	// Leading supplies a host-owned glyph at the source icon size.
	Leading func(size float32)
}

// Button is a native mygo button with BoardUI paint and source press motion.
func (k Kit) Button(label string, p ButtonProps) ui.Element {
	return k.DressButton(ui.ButtonBase(), label, p)
}

// DressButton preserves an existing native base control and applies Button paint.
func (k Kit) DressButton(base ui.Element, label string, p ButtonProps) ui.Element {
	return dressButton(k, base, label, p, nil)
}

// DressButtonLive applies reactive paint, label, disabled and busy states to a
// native button. Size and icon configuration are read when the button mounts.
func (k Kit) DressButtonLive(base ui.Element, label func() string, props func() ButtonProps) ui.Element {
	return dressButton(k, base, label, ui.Untrack(props), props)
}

func dressButton[L interface{ string | func() string }](k Kit, base ui.Element, label L, p ButtonProps, props func() ButtonProps) ui.Element {
	initialLabel, _ := any(label).(string)
	if read, ok := any(label).(func() string); ok {
		initialLabel = ui.Untrack(read)
	}
	ctx := ui.Current()
	size := normalizedSize(p.Size)
	m := Geometry("button", size)
	iconOnly := p.IconOnly || (initialLabel == "" && (p.Icon != "" || p.Leading != nil))
	name := initialLabel
	if p.Label != "" {
		name = p.Label
	}
	if iconOnly && name == "" {
		panic("boardui: icon-only button requires Label")
	}
	typeName := "body-medium"
	if size == "xs" {
		typeName = "caption-1-semibold"
	}
	e := base.Label(name).DimDisabled(false)
	if p.Label == "" {
		e.Label(label)
	}
	if props == nil {
		e.Disabled(p.Disabled || p.Busy).Busy(p.Busy)
	} else {
		e.Disabled(func() bool { p := props(); return p.Disabled || p.Busy }).Busy(func() bool { return props().Busy })
	}
	e.Style(s.Height(m.Height), s.Padding(m.PaddingY, m.PaddingX), s.Radius(m.Radius), s.Gap(m.Gap), typeStyle(typeName))
	if iconOnly {
		e.Style(controlSize(m.Height, m.Height), s.Padding(0))
	}
	paint := func(p ButtonProps) s.Attr { return resolveButtonPaint(k, ctx, p) }
	if props != nil {
		e.Style(s.Dynamic(func() s.Attr { return paint(props()) }))
	} else if p.VariantValue != nil {
		e.Style(s.Dynamic(func() s.Attr { return paint(p) }))
	} else {
		e.Style(paint(p))
	}
	e.FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2)
	e.Children(func() {
		busy := func() { ui.Spinner().Key("busy").Style(controlSize(m.IconSize, m.IconSize)).AccessHidden(true) }
		leading := func() {
			if p.Leading != nil {
				p.Leading(m.IconSize)
			} else if p.Icon != "" {
				ui.Icon(IconSVG(p.Icon)).Key("leading").Style(controlSize(m.IconSize, m.IconSize), s.NoShrink(true)).AccessHidden(true)
			}
		}
		switch {
		case props != nil:
			ui.Show(func() bool { return props().Busy }, busy, leading)
		case p.Busy:
			busy()
		default:
			leading()
		}
		if !iconOnly {
			labelPad := Number("button-label-padding-" + size)
			ui.Box().Key("label").Style(s.PaddingX(labelPad)).Children(func() {
				ui.Text(label).Key("text").Style(s.NoWrap(true), s.Ellipsis("…"))
			})
		}
		if !iconOnly && p.TrailingIcon != "" {
			ui.Icon(IconSVG(p.TrailingIcon)).Key("trailing").Style(controlSize(m.IconSize, m.IconSize), s.NoShrink(true)).AccessHidden(true)
		}
	})
	return e
}

func resolveButtonPaint(k Kit, ctx *ui.Context, p ButtonProps) s.Attr {
	variant := p.Variant
	if p.VariantValue != nil {
		variant = p.VariantValue()
	}
	if variant == "" {
		variant = "primary"
	}
	return k.buttonPaint(variant, p.Disabled || p.Busy, p.Busy, ctx.Preferences().ReduceMotion)
}

func (k Kit) buttonPaint(variant string, disabled, busy, reducedMotion bool) s.Attr {
	var attrs []s.Attr
	ink := "text-primary"
	switch variant {
	case "primary", "danger":
		paint := func(state string) s.Attr {
			from, to := k.Gradient("button-" + variant + "-" + state)
			return gradient(from, to, 180)
		}
		ink, disabledInk := "text-on-accent", "button-primary-disabled-foreground"
		if variant == "danger" {
			ink, disabledInk = "text-on-danger", "foreground-disabled-danger"
		}
		if disabled {
			if busy {
				disabledInk = "text-primary"
			}
			return s.Of(paint("disabled"), s.TextColor(k.Color(disabledInk)))
		}
		attrs = append(attrs, paint("default"), s.Hover(paint("hover")), s.Pressed(paint("active")),
			s.TextColor(k.Color(ink)), k.shadowStyle("xs"))
	case "secondary":
		width := Number("button-secondary-border")
		fill := func(state string) s.Attr { return s.Background(k.Color("background-primary-" + state)) }
		if disabled {
			attrs = append(attrs, fill("disabled"), border(width, k.Color("border-button-default")))
			ink = "text-tertiary"
		} else {
			attrs = append(attrs, fill("default"), border(width, k.Color("border-button-default")), k.shadowStyle("xs"),
				s.Hover(fill("hover"), s.BorderColor(k.Color("border-button-hover"))),
				s.Pressed(fill("active"), s.BorderColor(k.Color("border-button-active"))))
		}
		attrs = append(attrs, s.TextColor(k.Color(ink)))
	case "ghost":
		if disabled {
			attrs = append(attrs, s.Background(k.Color("button-ghost-disabled")), s.TextColor(k.Color("button-ghost-disabled-foreground")))
		} else {
			attrs = append(attrs, s.Background(k.Color("button-ghost-background")), s.TextColor(k.Color("button-ghost-foreground")),
				s.Hover(s.Background(k.Color("button-ghost-hover"))), s.Pressed(s.Background(k.Color("button-ghost-active"))))
		}
	default:
		panic("boardui: unknown button variant " + variant)
	}
	if busy {
		attrs = append(attrs, s.TextColor(k.Color("text-primary")))
	}
	if disabled {
		return s.Of(attrs...)
	}
	if reducedMotion {
		return s.Of(attrs...)
	}
	returnDuration := time.Duration(Number("return-ms")) * time.Millisecond
	pressDuration := time.Duration(Number("press-ms")) * time.Millisecond
	attrs = append(attrs,
		s.Scale(1), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: returnDuration, Ease: ui.CubicBezier(.4, 0, .2, 1)}, Pose: true, Colors: true, Shadow: true}),
		s.Pressed(s.Scale(Number("press-scale")), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: pressDuration, Ease: ui.CubicBezier(.4, 0, .2, 1)}, Pose: true, Colors: true, Shadow: true})))
	return s.Of(attrs...)
}
