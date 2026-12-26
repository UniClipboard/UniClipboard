package desktopkit

import (
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
)

type ButtonProps struct {
	Variant        ButtonVariant
	Size           ControlSize
	Icon           IconName
	Label, Tooltip string
	Disabled, Busy bool
	Content        func()
}

func (k Kit) Button(label string, p ButtonProps) ui.Element {
	return k.dressButton(ui.ButtonBase(), label, p, false)
}

// dressButton retains toggle/menu behavior while reusing the public Button paint.
// Subtle buttons use the shared quiet neutral presentation (transparent at rest) rather
// than BoardUI's accent-tinted ghost variant.
func (k Kit) dressButton(e ui.Element, label string, p ButtonProps, on bool) ui.Element {
	if p.Variant == Subtle && !on {
		return k.dressQuietButton(e, label, quietButtonProps{
			Size:     p.Size,
			Content:  p.Content,
			Icon:     p.Icon,
			Label:    p.Label,
			Tooltip:  p.Tooltip,
			Disabled: p.Disabled,
			Busy:     p.Busy,
		})
	}
	size := "medium"
	if p.Size == SizeSmall {
		size = "small"
	}
	variant := "secondary"
	switch p.Variant {
	case Primary:
		variant = "primary"
	case Destructive:
		variant = "danger"
	}
	if on {
		variant = "primary"
	}
	bp := boardui.ButtonProps{Variant: variant, Size: size, Label: p.Label, Disabled: p.Disabled, Busy: p.Busy, IconOnly: label == ""}
	if p.Icon != "" {
		bp.Leading = func(size float32) {
			k.Icon(p.Icon, size).AccessHidden(true)
		}
	}
	if p.Variant == Link {
		e = k.native().DressLinkButton(e, label, bp)
	} else {
		e = k.native().DressButton(e, label, bp)
	}
	tip := p.Tooltip
	if tip == "" && label == "" {
		tip = p.Label
	}
	if tip != "" {
		e.Tooltip(tip)
	}
	return e
}
