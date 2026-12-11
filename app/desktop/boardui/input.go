package boardui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// InputProps dresses mygo's mature text editor. Required displays the source
// marker; validation stays with the caller. Required is announced as an
// accessibility description.
type InputProps struct {
	Label, Description, Error, Placeholder, Size string
	Password, Disabled, ReadOnly, Required       bool
	// HideLabel keeps Label accessible without painting a duplicate label.
	HideLabel bool
	MaxLength int
	// ErrorText replaces Error when validation changes without remounting the editor.
	ErrorText func() string
	// DisabledValue overrides Disabled for a retained editor.
	DisabledValue func() bool
	// OnSubmit and OnChange receive native keyboard submission and user edits.
	OnSubmit, OnChange func()
}

// Input renders a label, editor and description/error. It returns the editor.
func (k Kit) Input(value *ui.Signal[string], p InputProps) ui.Element {
	if value == nil {
		panic("boardui: Input requires Value")
	}
	m := Geometry("input", normalizedSize(p.Size))
	name := p.Label
	if name == "" {
		name = p.Placeholder
	}
	readError := p.ErrorText
	if readError == nil {
		readError = func() string { return p.Error }
	}
	invalid := func() bool { return readError() != "" }
	disabled := p.DisabledValue
	if disabled == nil {
		disabled = func() bool { return p.Disabled }
	}
	var input ui.Element
	ui.Column().Style(s.MinWidth(0), s.Gap(Number("input-field-gap"))).Children(func() {
		var label ui.Element
		if p.Label != "" && !p.HideLabel {
			ui.Row().Key("label-row").Style(s.Gap(2)).Children(func() {
				label = k.Text(p.Label, "body-medium").Key("label")
				if p.Required {
					k.Text("*", "body-medium").Key("required").Style(s.TextColor(k.Color("text-error-primary"))).AccessHidden(true)
				}
			})
		}
		editor := ui.TextInputBase(value).Placeholder(p.Placeholder).ReadOnly(p.ReadOnly).
			Password(p.Password).OnSubmit(p.OnSubmit).OnChange(p.OnChange)
		if p.MaxLength > 0 {
			editor.MaxLength(p.MaxLength)
		}
		input = editor.Element.Key("editor").Label(name).DimDisabled(false).
			FocusRing(false).
			Style(s.Height(m.Height), s.PaddingStart(m.PaddingX+Number("input-inner-start")), s.PaddingEnd(m.PaddingX), s.Radius(m.Radius), s.MinWidth(0), typeStyle("body-regular"))
		if label.Valid() {
			input.LabelledBy(label)
		}
		if p.DisabledValue == nil {
			input.Disabled(p.Disabled)
		} else {
			input.Disabled(disabled)
		}
		if p.ErrorText == nil {
			input.Invalid(p.Error != "")
		} else {
			input.Invalid(invalid)
		}
		if p.ErrorText == nil && p.DisabledValue == nil {
			input.Style(k.inputPaint(p.Disabled, p.Error != ""))
		} else {
			input.Style(s.Dynamic(func() s.Attr { return k.inputPaint(disabled(), invalid()) }))
		}
		if p.Required {
			input.Description("Required.")
		}
		k.renderInputMessages(p, invalid, &input, &readError)
	})
	return input
}

func (k Kit) renderInputMessages(p InputProps, invalid func() bool, input *ui.Element, readError *func() string) {
	if p.Description != "" && (p.Error == "" || p.ErrorText != nil) {
		hint := k.Text(p.Description, "caption-1-medium").Key("description").Style(s.PaddingTop(Number("input-hint-padding-top")), s.TextColor(k.Color("text-secondary")))
		if p.ErrorText != nil {
			hint.Hidden(invalid)
		}
		input.DescribedBy(hint)
	}
	if p.Error != "" || p.ErrorText != nil {
		message := ui.Text((*readError)).Key("error").Style(typeStyle("caption-1-medium"),
			s.PaddingTop(Number("input-hint-padding-top")), s.TextColor(k.Color("text-error-primary")))
		if p.ErrorText != nil {
			message.Hidden(func() bool { return !invalid() })
		}
		input.ErrorMessage(message)
	}
}

func (k Kit) inputPaint(disabled, invalid bool) s.Attr {
	fill, ink, hint := "background-tertiary-default", "text-primary", "text-tertiary"
	if disabled {
		fill, ink, hint = "input-disabled-background", "input-disabled-text", "input-disabled-text"
	}
	if invalid {
		fill, hint = "background-tertiary-error", "text-error-placeholder"
	}
	paint := s.Of(s.Background(k.Color(fill)), s.TextColor(k.Color(ink)), s.PlaceholderColor(k.Color(hint)))
	if invalid || disabled {
		return paint
	}
	return s.Of(paint,
		s.Hover(s.Shadow(s.BoxShadow{Spread: 2, Color: k.Color("border-button-hover"), Inset: true})),
		s.Focused(s.PlaceholderColor(k.Color("text-primary")), s.Shadow(s.BoxShadow{Spread: 2, Color: k.Color("border-button-active"), Inset: true})))
}
