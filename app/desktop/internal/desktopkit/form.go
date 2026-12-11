package desktopkit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
)

type FormFieldProps struct {
	Label string
	Value *ui.Signal[string]
	// Password adds a reveal button named by RevealShow and RevealHide.
	Password            bool
	RevealShow          string
	RevealHide          string
	Placeholder         string
	Hint                string
	Error               string
	Disabled, AutoFocus bool
	OnEdit              func(string)
	OnSubmit, OnEscape  func()
}

// FormField mounts a labelled editor and its supporting text.
func (k Kit) FormField(p FormFieldProps) FieldResult {
	value := p.Value
	if value == nil {
		value = ui.NewSignal("")
	}
	var input ui.Element
	container := ui.Column().Style(s.Gap(boardui.Number("input-field-gap")), s.MinWidth(0))
	container.Children(func() {
		if !p.Password {
			input = k.native().Input(value, boardui.InputProps{
				Label: p.Label, Placeholder: p.Placeholder, Description: p.Hint,
				Error: p.Error, Disabled: p.Disabled,
				OnChange: notifyFieldEdit(value, p.OnEdit), OnSubmit: p.OnSubmit,
			}).Key("input")
			return
		}
		input = k.passwordFormField(value, p)
	})
	bindFieldActions(input, p.AutoFocus, p.OnEscape)
	return FieldResult{Element: container, Input: input}
}

func (k Kit) passwordFormField(value *ui.Signal[string], p FormFieldProps) ui.Element {
	palette := k.fldPal()
	shown, focused := ui.NewSignal(false), ui.NewSignal(false)
	label := k.native().Text(p.Label, "body-medium")
	revealLabel := func() string {
		if shown.Get() {
			return p.RevealHide
		}
		return p.RevealShow
	}
	control := ui.Row().Key("control").Style(s.Align(s.Center), s.Padding(0, palette.padX))
	control = k.fldStyle(control, palette, false, p.Error != "", p.Disabled)
	if !p.Disabled && p.Error == "" {
		control.Style(s.Dynamic(func() s.Attr {
			if focused.Get() {
				return s.Shadow(s.BoxShadow{Spread: 2, Color: palette.focus, Inset: true})
			}
			return s.Of()
		}))
	}
	var input ui.Element
	control.Children(func() {
		editor := ui.TextInputBase(value).Password(func() bool { return !shown.Get() })
		editor.Placeholder(p.Placeholder)
		if p.OnEdit != nil {
			editor.OnChange(notifyFieldEdit(value, p.OnEdit))
		}
		if p.OnSubmit != nil {
			editor.OnSubmit(p.OnSubmit)
		}
		input = editor.Element.Key("input").Label(p.Label).LabelledBy(label).
			Disabled(p.Disabled).DimDisabled(false).Invalid(p.Error != "").
			OnFocus(focused.Set)
		fldBareInput(input, palette, "")
		input.Style(s.PlaceholderColor(palette.hint))
		button := ui.ButtonBase().Key("reveal").Label(revealLabel).Disabled(p.Disabled).
			Tooltip(revealLabel).
			Style(s.Width(26), s.Height(26), s.Radius(6), s.NoShrink(true), s.Align(s.Center),
				s.Justify(s.Center), s.TextColor(palette.fg2), s.Hover(s.Background(palette.hover))).
			OnClick(func() { shown.Set(!shown.Peek()) })
		button.Children(func() {
			ui.Show(shown.Get, func() { k.Icon(IconUnlock, 16) }, func() { k.Icon(IconLock, 16) })
		})
	})
	if p.Error != "" {
		message := k.Text(p.Error, TextProps{Role: RoleCaption, Tone: ToneCritical}).Role(ui.RoleAlert)
		input.ErrorMessage(message)
	} else if p.Hint != "" {
		hint := k.Text(p.Hint, TextProps{Role: RoleCaption, Tone: ToneSecondary})
		input.DescribedBy(hint)
	}
	return input
}
