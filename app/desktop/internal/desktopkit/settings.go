package desktopkit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// WorkspaceInset is the horizontal content margin in DIP.
const WorkspaceInset = 24

type SettingsContentProps struct {
	Label     string // accessible name of the page region
	FullWidth bool   // use the available width inside the workspace margins
}

// SettingsContent is the scrolling page body of a settings category: a centred column of
// SettingsGroups.
func (k Kit) SettingsContent(p SettingsContentProps, body func()) ui.Element {
	t := k.layTok()
	gap := float32(24)
	pad := []float32{24, WorkspaceInset}

	scroll := k.Scroll().Role(ui.RoleRegion).Label(p.Label).Style(s.Grow(1), s.MinHeight(0))
	scroll.Style(s.Background(t.Window))
	return scroll.Children(func() {
		ui.Row().Key("page").Style(s.Padding(s.Pad(pad...))).Style(s.JustifyItems(s.Center), s.Justify(s.Center)).Children(func() {
			column := ui.Column().Key("column").Style(s.Grow(1), s.MinWidth(0), s.Gap(gap))
			if !p.FullWidth {
				column.Style(s.MaxWidth(740))
			}
			column.Children(func() {
				if body != nil {
					body()
				}
			})
		})
	})
}

type SettingsGroupProps struct {
	Title    string // optional heading above the group
	Trailing func() // optional trailing controls/status aligned with the heading
	Footer   string // optional caption displayed neatly below the card
}

func (k Kit) SettingsGroup(p SettingsGroupProps, body func()) ui.Element {
	t := k.layTok()
	col := ui.Column().Role(ui.RoleGroup).Label(p.Title).Style(s.MinWidth(0))
	return col.Children(func() {
		if p.Title != "" || p.Trailing != nil {
			ui.Row().Key("head").Style(s.Padding(0, 4, 8)).Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8), s.MinWidth(0)).Children(func() {
				if p.Title != "" {
					k.Text(p.Title, TextProps{Role: RoleCaption, Tone: ToneSecondary, Emphasized: true}).Level(3)
				}
				if p.Trailing != nil {
					ui.Row().Key("trailing").Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(p.Trailing)
				}
			})
		}
		g := ui.Column().Key("body").Style(s.MinWidth(0))
		g.Style(s.Radius(12)).Style(s.Background(t.Card)).Style(s.BorderWidth(1), s.BorderColor(t.Border)).Dividers(s.Rule{Width: 1, Color: t.Border}).Style(s.Overflow(s.Clip))
		g.Children(func() {
			if body != nil {
				body()
			}
		})
		if p.Footer != "" {
			ui.Box().Key("footer").Style(s.Padding(7, 6, 0)).Children(func() {
				k.Text(p.Footer, TextProps{Role: RoleCaption, Tone: ToneTertiary})
			})
		}
	})
}

type SettingsRowProps struct {
	Label              string
	Description        string
	Dim                bool
	KeepControlsInline bool
}

// SettingsRow is one setting: label (plus labelExtra inline, e.g. a status pill) and
// optional description on the leading side, control on the trailing side. Either func may be nil.
func (k Kit) SettingsRow(p SettingsRowProps, labelExtra, control func()) ui.Element {
	hasText := p.Label != "" || p.Description != ""
	row := ui.Row().Style(s.Wrap(!p.KeepControlsInline), s.Align(s.Center), s.Justify(s.SpaceBetween), s.GapX(16), s.GapY(8), s.MinWidth(0))
	row.Style(s.MinHeight(54)).Style(s.Padding(12, 16))
	if !hasText {
		row.Style(s.MinHeight(46))
	}
	if p.Dim {
		row.Style(ui.LiveOpacity(.62))
	}

	return row.Children(func() {
		if hasText {
			ui.Column().Key("text").Style(s.Basis(224), s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				if p.Label != "" {
					ui.Row().Key("label").Style(s.Wrap(true), s.Gap(7), s.Align(s.Center)).Children(func() {
						k.Text(p.Label, TextProps{Emphasized: true})
						if labelExtra != nil {
							labelExtra()
						}
					})
				}
				if p.Description != "" {
					k.Text(p.Description, TextProps{Role: RoleCaption, Tone: ToneSecondary})
				}
			})
		}
		if control != nil {
			r := ui.Row().Key("control").Style(s.Wrap(true), s.Gap(8), s.Align(s.Center), s.Justify(s.End), s.MinWidth(0))
			if p.KeepControlsInline {
				r.Style(s.NoShrink(true))
			}
			if hasText {
				r.Style(s.MarginStart(0))
			} else {
				r.Style(s.Grow(1))
			}
			r.Children(control)
		}
	})
}
