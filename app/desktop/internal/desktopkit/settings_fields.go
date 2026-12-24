package desktopkit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// SubtleInfoCard renders a quiet contextual card for static documentation notes
// (such as plugin privacy details or package-manager update ownership).
func SubtleInfoCard(k Kit, title, text string) {
	fg := k.Color("text-secondary")

	ui.Row().Style(s.Padding(10, 14), s.Radius(12), s.Gap(10), s.Align(s.Start), s.Background(k.SubtleCardSurface()), s.BorderWidth(1), s.BorderColor(k.Color("separator-border")), s.MinWidth(0)).Children(func() {
		k.Icon(IconInfo, 15).Key("icon").Style(s.TextColor(fg)).Style(s.Margin(2, 0, 0)).Style(s.Shrink(0))
		ui.Column().Key("body").Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			if title != "" {
				k.Text(title, TextProps{Role: RoleCallout, Emphasized: true}).Key("title")
			}
			if text != "" {
				k.Text(text, TextProps{Role: RoleCaption, Tone: ToneSecondary}).Key("text")
			}
		})
	})
}

// SettingValue invokes onChange after a retained control changes its value.
func SettingValue[T comparable](initial T, onChange func(T)) *ui.Signal[T] {
	value := ui.NewSignal(initial)
	previous := initial
	ui.Watch(value.Get, func(next, _ T) {
		if next != previous {
			previous = next
			onChange(next)
		}
	})
	return value
}

// SettingDraft keeps a text field's draft in a signal while its editor is mounted.
func SettingDraft(value *string, props TextFieldProps) TextFieldProps {
	props.Value = ui.NewSignal(*value)
	edit := props.OnEdit
	props.OnEdit = func(text string) {
		*value = text
		if edit != nil {
			edit(text)
		}
	}
	return props
}
