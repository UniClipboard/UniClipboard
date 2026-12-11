package desktopkit

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
)

// AnnouncementProps configures an application card backed by BoardUI.
type AnnouncementProps struct {
	Open               *ui.Signal[bool]
	Title, Description string
	// Icon overrides the leading 20x20 glyph. An empty Icon keeps BoardUI's shield-star-fill.
	Icon                          IconName
	ActionLabel, CloseLabel       string
	IntroDelay                    time.Duration
	Dismissible, Floating         bool
	OnAction, OnDismiss, OnClosed func()
}

func (k Kit) Announcement(p AnnouncementProps) {
	bp := boardui.AnnouncementProps{
		Open: p.Open, Title: p.Title, Description: p.Description, ActionLabel: p.ActionLabel,
		Dismissible: p.Dismissible, CloseLabel: p.CloseLabel, IntroDelay: p.IntroDelay, Floating: p.Floating,
		OnAction: p.OnAction, OnDismiss: p.OnDismiss, OnClosed: p.OnClosed,
	}
	if p.Icon != "" {
		bp.Leading = func(size float32) {
			k.Icon(p.Icon, size).Key("icon").Style(s.TextColor(k.Color("foreground-icon-secondary"))).AccessHidden(true)
		}
	}
	k.native().Announcement(bp)
}
