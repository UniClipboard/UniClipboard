package desktopkit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type DetailHeaderProps struct {
	PinLabel, PinTooltip string
	DeleteLabel          string
	OnPin, OnDelete      func()
}

// DetailHeader places metadata and commands in the detail pane's header.
func (k Kit) DetailHeader(p DetailHeaderProps, body func()) ui.Element {
	return ui.Row().Style(s.Gap(8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		if body != nil {
			body()
		}
		if p.PinLabel != "" {
			k.Button("", ButtonProps{Variant: Subtle, Icon: IconPin, Label: p.PinLabel, Tooltip: p.PinTooltip}).OnClick(p.OnPin)
		}
		if p.DeleteLabel != "" {
			k.Button("", ButtonProps{Variant: Subtle, Icon: IconDelete, Label: p.DeleteLabel}).OnClick(p.OnDelete)
		}
	})
}

// EntityStatus is the status line of an EntityHeader.
type EntityStatus struct {
	Text   string
	Tone   StatusTone
	Detail string
}

type EntityHeaderProps struct {
	Icon IconName
	// Pending draws an outlined icon for something that is not an object yet, e.g. an invitation.
	Pending bool
	Title   string
	// Badge is a small label after the title, e.g. "This device".
	Badge string
	// Status is shown when Status.Text is not empty.
	Status EntityStatus
	// Description is a longer explanation under the status line.
	Description string
	// Centered stacks icon, title, status and actions in the middle (a hero, as in System
	// Settings), instead of the leading row.
	Centered bool
}

// EntityHeader is the heading of an object's detail, e.g. a device: a large icon, the name, a
// status line and the object's commands (actions) on the trailing side.
func (k Kit) EntityHeader(p EntityHeaderProps, actions func()) ui.Element {
	if p.Centered {
		return k.entityHeaderCentered(p, actions)
	}
	t := k.layTok()
	tile := float32(56)

	row := ui.Row().Style(s.Gap(16), s.Align(s.Center))
	return row.Children(func() {
		box := ui.Box().Key("tile").Style(s.Width(tile), s.Height(tile), s.NoShrink(true), s.Radius(12), s.Align(s.Center), s.Justify(s.Center)).AccessHidden(true)
		if p.Pending {
			box.Style(s.Shadow(s.BoxShadow{X: 0, Y: 0, Blur: 0, Spread: 1.5, Color: t.Border, Inset: true})).Style(s.TextColor(t.Accent))
		} else {
			box.Style(s.Background(t.Shade)).Style(s.TextColor(t.Fg))
		}
		box.Children(func() { k.Icon(p.Icon, 30) })

		ui.Column().Key("text").Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
			ui.Row().Key("title-row").Style(s.Gap(8), s.Align(s.Center), s.MinWidth(0)).Children(func() {
				k.Text(p.Title, TextProps{Role: RoleTitle, Emphasized: true, Truncate: true}).Level(2).Tooltip(p.Title)
				if p.Badge != "" {
					ui.Row().Key("badge").Style(s.Height(22), s.Padding(0, 9), s.Radius(11), s.Background(t.Shade), s.Align(s.Center), s.NoShrink(true)).Children(func() {
						k.Text(p.Badge, TextProps{Role: RoleCaption, Tone: ToneSecondary, Emphasized: true})
					})
				}
			})
			if p.Status.Text != "" {
				ui.Row().Key("status").Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Box().Key("dot").Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(k.layStatusColor(p.Status.Tone))).AccessHidden(true)
					k.Text(p.Status.Text, TextProps{Role: RoleCallout, Emphasized: true})
					if p.Status.Detail != "" {
						k.Text("·", TextProps{Role: RoleCallout, Tone: ToneSecondary})
						k.Text(p.Status.Detail, TextProps{Role: RoleCallout, Tone: ToneSecondary})
					}
				})
			}
			if p.Description != "" {
				k.Text(p.Description, TextProps{Role: RoleCallout, Tone: ToneSecondary})
			}
		})
		if actions != nil {
			ui.Row().Key("actions").Style(s.Gap(8), s.NoShrink(true), s.Align(s.Center)).Children(actions)
		}
	})
}

func (k Kit) entityHeaderCentered(p EntityHeaderProps, actions func()) ui.Element {
	t := k.layTok()
	return ui.Column().Style(s.Gap(6), s.Align(s.Center)).Style(s.Padding(4, 0, 8)).Children(func() {
		box := ui.Box().Key("tile").Style(s.Width(64), s.Height(64), s.NoShrink(true), s.Radius(16), s.Align(s.Center), s.Justify(s.Center)).AccessHidden(true)
		if p.Pending {
			box.Style(s.Shadow(s.BoxShadow{X: 0, Y: 0, Blur: 0, Spread: 1.5, Color: t.Border, Inset: true})).Style(s.TextColor(t.Accent))
		} else {
			box.Style(s.Background(t.Shade)).Style(s.TextColor(t.Fg))
		}
		box.Children(func() { k.Icon(p.Icon, 34) })
		ui.Box().Key("gap").Style(s.Width(1), s.Height(4))
		k.Text(p.Title, TextProps{Role: RoleTitle, Emphasized: true, Truncate: true}).Level(2)
		if p.Status.Text != "" {
			ui.Row().Key("status").Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Box().Key("dot").Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(k.layStatusColor(p.Status.Tone))).AccessHidden(true)
				k.Text(p.Status.Text, TextProps{Role: RoleCallout, Tone: ToneSecondary})
			})
		}
		if p.Description != "" {
			k.Text(p.Description, TextProps{Role: RoleCaption, Tone: ToneSecondary})
		}
		if actions != nil {
			ui.Row().Key("actions").Style(s.Gap(8), s.Align(s.Center)).Style(s.Padding(8, 0, 0)).Children(actions)
		}
	})
}
