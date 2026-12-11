package desktopkit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// EntryTone colours the status line of an EntryPage.
type EntryTone int

const (
	EntryNeutral EntryTone = iota
	EntryPositive
	EntryCritical
)

// EntryPageStatus is the status line above the title.
type EntryPageStatus struct {
	Text string // empty hides the line
	Tone EntryTone
	Icon IconName
	// Busy: work is in progress, a spinner replaces the icon.
	Busy bool
}

type EntryPageProps struct {
	// AppIcon is the app icon above the title (nil draws none).
	AppIcon     ui.ImageSource
	Status      EntryPageStatus
	Title       string
	Description string
	// BackLabel is the footer's leading Back button; empty hides it.
	BackLabel    string
	BackDisabled bool
	OnBack       func()
}

// EntryPage is a full-window page shown before the main window content (first-run setup,
// startup, recovery, unlock): app icon, status line, title and description above the content
// (body), a footer with Back at the leading and actions (the primary one last) at the trailing
func (k Kit) EntryPage(p EntryPageProps, body, actions func()) ui.Element {
	t := k.layTok()
	root := ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(t.Window)).Role(ui.RoleRegion).Label(p.Title)
	maxW, iconSize := float32(420), float32(64)
	pad := []float32{0, 32}

	root.Children(func() {
		k.Scroll().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Column().Key("align").Style(s.Padding(s.Pad(pad...))).Style(s.Align(s.Center), s.Justify(s.Center), s.MinHeight(0)).Children(func() {
				ui.Column().Key("column").Style(s.Width(maxW), s.MaxWidth(s.Percent(100))).Style(s.Padding(24, 0, 28)).Children(func() {
					align := s.Center

					ui.Column().Key("header").Style(s.Align(align)).Children(func() { k.entryPageText(p, iconSize, align) })
					if body != nil {
						ui.Column().Key("body").Style(s.Margin(26, 0, 0)).Style(s.Gap(16), s.Align(s.Stretch)).Children(body)
					}
				})
			})
		})
		k.entryPageFooter(p, actions)
	})
	return root
}

func (k Kit) entryPageText(p EntryPageProps, iconSize float32, align s.Alignment) {
	if p.AppIcon != nil {
		imageElement(p.AppIcon).Key("icon").Style(s.Width(iconSize), s.Height(iconSize)).Style(s.Margin(0, 0, 16)).AccessHidden(true)
	}
	if p.Status.Text != "" {
		tone := ToneSecondary
		switch p.Status.Tone {
		case EntryPositive:
			tone = TonePositive
		case EntryCritical:
			tone = ToneCritical
		}
		ui.Row().Key("status").Style(s.Gap(5), s.Align(s.Center)).Style(s.Margin(0, 0, 6)).Role(ui.RoleStatus).Children(func() {
			if p.Status.Busy {
				ui.Spinner().Key("spin").Style(s.Width(13), s.Height(13))
			} else if p.Status.Icon != "" {
				k.Icon(p.Status.Icon, 14)
			}
			k.Text(p.Status.Text, TextProps{Role: RoleCaption, Tone: tone, Emphasized: true})
		})
	}
	k.Text(p.Title, TextProps{Role: RoleTitle, Emphasized: true}).
		Level(1).Style(s.TextAlign(align))
	if p.Description != "" {
		ui.Box().Key("desc").Style(s.MaxWidth(380)).Style(s.Margin(6, 0, 0)).Children(func() {
			k.Text(p.Description, TextProps{Role: RoleCallout, Tone: ToneSecondary}).Style(s.TextAlign(align))
		})
	}
}

func (k Kit) entryPageFooter(p EntryPageProps, actions func()) {
	if p.BackLabel != "" || actions != nil {
		ui.Row().Key("footer").Style(s.NoShrink(true), s.MinHeight(64), s.Padding(0, 24), s.Gap(8), s.Align(s.Center)).Children(func() {
			if p.BackLabel != "" {
				b := k.Button(p.BackLabel, ButtonProps{Size: SizeLarge, Icon: IconBack, Disabled: p.BackDisabled})
				if p.OnBack != nil {
					b.OnClick(p.OnBack)
				}
			}
			ui.Spacer()
			if actions != nil {
				actions()
			}
		})
	}
}
