package desktopui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

// settingsPill renders a compact semantic capsule badge (matching prototype/settings.html .pill).
func settingsPill(k desktopkit.Kit, text string, tone desktopkit.StatusTone, dot, mono bool) {
	bg, fg, dotCol := k.Color("background-tertiary-default"), k.Color("text-secondary"), k.Color("text-tertiary")
	switch tone {
	case desktopkit.StatusPositive:
		bg, fg = k.Color("status-lime-background"), k.Color("status-lime-text")
		dotCol = k.Color("notification-success-foreground")
	case desktopkit.StatusWarning:
		bg, fg = k.Color("status-yellow-background"), k.Color("status-yellow-text")
		dotCol = k.Color("status-yellow-text")
	case desktopkit.StatusInfo:
		bg, fg = k.Color("status-blue-background"), k.Color("status-blue-text")
		dotCol = k.Color("accent-500")
	case desktopkit.StatusCritical:
		bg, fg = k.Color("background-tertiary-error"), k.Color("text-error-primary")
		dotCol = k.Color("text-error-primary")
	}

	ui.Row().Style(s.Height(21), s.Padding(0, 8), s.Radius(11), s.Align(s.Center), s.Gap(5), s.NoShrink(true), s.Background(bg)).Children(func() {
		if dot {
			ui.Box().Key("dot").Style(s.Width(6), s.Height(6), s.Radius(3), s.NoShrink(true), s.Background(dotCol)).AccessHidden(true)
		}

		t := ui.Text(text).Key("text").Style(s.FontSize(11), s.FontWeight(600), s.TextColor(fg), s.SingleLine(true))
		if mono {
			t.Style(s.Font("monospace"))
		}
	})
}

// settingsNoteRow renders a quiet, non-alarming contextual note inside a
// SettingsGroup card (used only for static explanatory notes, never errors or warnings).
func settingsNoteRow(k desktopkit.Kit, text string) {
	fg := k.Color("text-secondary")

	ui.Row().Style(s.Padding(9, 16), s.Gap(8), s.Align(s.Center), s.Background(k.SubtleCardSurface()), s.MinWidth(0)).Children(func() {
		k.Icon(desktopkit.IconInfo, 14).Key("icon").Style(s.TextColor(fg)).Style(s.Shrink(0))

		ui.Text(text).Key("text").Style(s.FontSize(12), s.TextColor(fg), s.Grow(1), s.MinWidth(0))
	})
}

// subtleInfoCard renders a quiet contextual card for static documentation notes
// (such as plugin privacy details or package-manager update ownership).
func subtleInfoCard(k desktopkit.Kit, title, text string) {
	fg := k.Color("text-secondary")

	ui.Row().Style(s.Padding(10, 14), s.Radius(12), s.Gap(10), s.Align(s.Start), s.Background(k.SubtleCardSurface()), s.BorderWidth(1), s.BorderColor(k.Color("separator-border")), s.MinWidth(0)).Children(func() {
		k.Icon(desktopkit.IconInfo, 15).Key("icon").Style(s.TextColor(fg)).Style(s.Margin(2, 0, 0)).Style(s.Shrink(0))
		ui.Column().Key("body").Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			if title != "" {
				k.Text(title, desktopkit.TextProps{Role: desktopkit.RoleCallout, Emphasized: true}).Key("title")
			}
			if text != "" {
				k.Text(text, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("text")
			}
		})
	})
}

// settingsFooterBar renders a subtly tinted padded footer action bar inside a SettingsGroup (.s-foot-bar).
func settingsFooterBar(k desktopkit.Kit, message string, warn bool, actions func()) {
	msgColor := k.Color("text-secondary")
	if warn {
		msgColor = k.Color("status-yellow-text")
	}

	ui.Row().Style(s.Wrap(true), s.Padding(10, 16), s.GapX(12), s.GapY(8), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Background(k.SubtleCardSurface()), s.MinWidth(0)).Children(func() {
		if message != "" {
			ui.Text(message).Key("msg").Style(s.FontSize(12), s.TextColor(msgColor), s.Basis(180), s.Grow(1), s.MinWidth(0))
		}

		if actions != nil {
			ui.Row().Key("actions").Style(s.Wrap(true), s.Gap(8), s.Align(s.Center), s.Justify(s.End), s.NoShrink(true)).Children(actions)
		}
	})
}

// settingsValue invokes onChange after a retained control changes its value.
func settingsValue[T comparable](initial T, onChange func(T)) *ui.Signal[T] {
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

// settingsDraft keeps a text field's draft in a signal while its editor is mounted.
func settingsDraft(value *string, props desktopkit.TextFieldProps) desktopkit.TextFieldProps {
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
