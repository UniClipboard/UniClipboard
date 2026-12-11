package desktopkit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type ContentUnavailableProps struct {
	Icon        IconName // optional
	Title       string
	Description string // optional
}

func (k Kit) ContentUnavailable(p ContentUnavailableProps, actions func()) ui.Element {
	t := k.layTok()
	iconSize := float32(48)
	e := ui.Column().Role(ui.RoleStatus).Label(p.Title).Style(s.Grow(1), s.Padding(24), s.Gap(6), s.Align(s.Center), s.Justify(s.Center))
	return e.Children(func() {
		if p.Icon != "" {
			ui.Box().Key("icon").Style(s.Margin(0, 0, 8)).Style(s.TextColor(t.Fg3)).AccessHidden(true).Children(func() {
				k.Icon(p.Icon, iconSize)
			})
		}
		k.Text(p.Title, TextProps{Role: RoleTitle, Emphasized: true}).Style(s.TextAlign(s.Center))

		if p.Description != "" {
			ui.Box().Key("desc").Style(s.MaxWidth(360)).Children(func() {
				k.Text(p.Description, TextProps{Role: RoleCallout, Tone: ToneSecondary}).Style(s.TextAlign(s.Center))
			})
		}
		if actions != nil {
			ui.Column().Key("actions").Style(s.Margin(14, 0, 0)).Style(s.Gap(8), s.MinWidth(280), s.Align(s.Stretch)).Children(actions)
		}
	})
}
