package desktopkit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
)

type TextFieldProps struct {
	Label                         string
	Value                         *ui.Signal[string]
	Placeholder                   string
	MaxLength                     int
	Password, AutoFocus, Disabled bool
	Error                         string
	OnEdit                        func(string)
	OnSubmit, OnEscape            func()
}

// TextField mounts a native editor and reports actions through callbacks.
func (k Kit) TextField(p TextFieldProps) FieldResult {
	value := p.Value
	if value == nil {
		value = ui.NewSignal("")
	}
	var input ui.Element
	container := ui.Column().Style(s.MinWidth(0)).Children(func() {
		input = k.native().Input(value, boardui.InputProps{
			Label: p.Label, HideLabel: true, Placeholder: p.Placeholder,
			MaxLength: p.MaxLength, Password: p.Password, Disabled: p.Disabled, Error: p.Error,
			OnChange: notifyFieldEdit(value, p.OnEdit), OnSubmit: p.OnSubmit,
		}).Key("input")
	})
	bindFieldActions(input, p.AutoFocus, p.OnEscape)
	return FieldResult{Element: container, Input: input}
}

func notifyFieldEdit(value *ui.Signal[string], onEdit func(string)) func() {
	if onEdit == nil {
		return nil
	}
	return func() { onEdit(value.Peek()) }
}

func bindFieldActions(input ui.Element, autoFocus bool, onEscape func()) {
	if autoFocus {
		input.AutoFocus()
	}
	if onEscape != nil {
		input.OnShortcut(0, ui.KeyEscape, onEscape)
	}
}
