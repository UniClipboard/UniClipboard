package desktopkit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// WorkspaceInset is the horizontal content margin in DIP.
const WorkspaceInset = 24

const (
	settingsInset          = 16
	settingsBorder         = 1
	previewMedia           = 330
	previewControls        = 242
	previewGap             = 20
	previewHeight          = 160
	SettingsPreviewMinimum = 2*(WorkspaceInset+settingsBorder+settingsInset) + previewMedia + previewGap + previewControls
)

type SettingsPreviewProps struct {
	Label                                string
	AspectRatio                          float32
	Media, Selector, Description, Action func()
}

func (k Kit) SettingsPreview(p SettingsPreviewProps) ui.Element {
	row := ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Wrap(true), s.Padding(12, settingsInset), s.GapX(previewGap), s.GapY(12), s.Align(s.Center))
	return row.Children(func() {
		ui.Column().Key("media").Style(s.Basis(previewMedia), s.Grow(4), s.Shrink(1), s.MinWidth(0), s.MinHeight(previewHeight), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			stage := ui.Box().Role(ui.RoleImage).Label(p.Label).Style(s.Width(s.Fill), s.Radius(10), s.Overflow(s.Clip))
			if p.AspectRatio > 0 {
				stage.Style(s.MaxWidth(previewHeight*p.AspectRatio), s.AspectRatio(p.AspectRatio))
			} else {
				stage.Style(s.Height(previewHeight))
			}
			stage.Children(p.Media)
		})
		ui.Column().Key("controls").Style(s.Basis(previewControls), s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(10)).Children(func() {
			if p.Selector != nil {
				ui.Row().Key("selector").Style(s.Wrap(true), s.MinWidth(0)).Children(p.Selector)
			}
			if p.Description != nil {
				ui.Column().Key("description").Style(s.MinHeight(56), s.MinWidth(0), s.Justify(s.Center)).Children(p.Description)
			}
			if p.Action != nil {
				ui.Row().Key("actions").Style(s.Wrap(true), s.Gap(8), s.NoShrink(true)).Children(p.Action)
			}
		})
	})
}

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
		g.Style(s.Radius(12)).Style(s.Background(t.Card)).Style(s.BorderWidth(settingsBorder), s.BorderColor(t.Border)).Dividers(s.Rule{Width: 1, Color: t.Border}).Style(s.Overflow(s.Clip))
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
	Embedded           bool
}

// SettingsRow is one setting: label (plus labelExtra inline, e.g. a status pill) and
// optional description on the leading side, control on the trailing side. Either func may be nil.
func (k Kit) SettingsRow(p SettingsRowProps, labelExtra, control func()) ui.Element {
	hasText := p.Label != "" || p.Description != ""
	row := ui.Row().Style(s.Wrap(!p.KeepControlsInline), s.Align(s.Center), s.Justify(s.SpaceBetween), s.GapX(16), s.GapY(8), s.MinWidth(0))
	if !p.Embedded {
		row.Style(s.MinHeight(54), s.Padding(12, settingsInset))
		if !hasText {
			row.Style(s.MinHeight(46))
		}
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
