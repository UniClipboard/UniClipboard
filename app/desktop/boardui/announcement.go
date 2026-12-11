// Derived from official BoardUI components/base/announcement/announcement.tsx
// (commit ec5c5eb3e29c2441be63b9422cd54f411ef23466). MIT; see assets/BOARDUI-MIT.txt.
// Default icon RiShieldStarFill is from Remix Icon v4.9.0; see assets/REMIX-LICENSE.txt.
package boardui

import (
	"fmt"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Exact SVG from Remix Icon v4.9.0 (icons/System/shield-star-fill.svg / RiShieldStarFill).
const shieldStarFillSVG = `<svg viewBox="0 0 24 24" fill="currentColor" xmlns="http://www.w3.org/2000/svg"><path d="M3.78307 2.82598L12 1L20.2169 2.82598C20.6745 2.92766 21 3.33347 21 3.80217V13.7889C21 15.795 19.9974 17.6684 18.3282 18.7812L12 23L5.6718 18.7812C4.00261 17.6684 3 15.795 3 13.7889V3.80217C3 3.33347 3.32553 2.92766 3.78307 2.82598ZM12 13.5L14.9389 15.0451L14.3776 11.7725L16.7553 9.45492L13.4695 8.97746L12 6L10.5305 8.97746L7.24472 9.45492L9.62236 11.7725L9.06107 15.0451L12 13.5Z"/></svg>`

var (
	shieldStarOnce sync.Once
	shieldStarIcon *ui.SVG
)

func defaultAnnouncementIcon() *ui.SVG {
	shieldStarOnce.Do(func() {
		svg, err := ui.ParseSVG([]byte(shieldStarFillSVG))
		if err != nil {
			panic(fmt.Sprintf("boardui: announcement default icon: %v", err))
		}
		shieldStarIcon = svg
	})
	return shieldStarIcon
}

// AnnouncementProps configures the compact BoardUI announcement / onboarding card.
//
// When Open is non-nil, the caller owns visibility; clicking the close button
// clears Open and runs the 250ms blur/scale/fade exit animation before
// unmounting. When Open is nil, the card stays open until dismissed locally.
type AnnouncementProps struct {
	Open        *ui.Signal[bool]
	Title       string
	Description string
	// Icon selects a named boardui glyph; empty defaults to shield-star-fill.
	Icon string
	// Leading overrides the 20x20 leading icon slot with a caller-supplied glyph.
	Leading func(size float32)
	// ActionLabel renders a full-width secondary small CTA button when non-empty.
	ActionLabel string
	// Dismissible renders a top-right xs CloseButton when true.
	Dismissible bool
	// CloseLabel sets the accessible name of the dismiss button (default "Dismiss").
	CloseLabel string
	// IntroDelay opts into the blur/fade/rise/scale-up entrance after the delay.
	// Zero skips the entrance animation (card appears immediately).
	IntroDelay time.Duration
	// Floating styles the card for a top-level overlay (elevated dropdown shadow,
	// 16px padding, and 16px corner radius matching Notification cards).
	Floating bool
	// OnAction receives a committed CTA activation.
	OnAction func()
	// OnDismiss is called after the host-owned open signal is cleared.
	OnDismiss func()
	// OnClosed follows the exit transition.
	OnClosed func()
}

const announcementMotionDuration = 250 * time.Millisecond

// Announcement mounts its card for the lifetime of the open signal.
func (k Kit) Announcement(p AnnouncementProps) {
	c := ui.Current()
	open := p.Open
	if open == nil {
		open = ui.NewSignal(true)
	}
	reduceMotion := c.Preferences().ReduceMotion
	exitDuration := announcementMotionDuration
	if reduceMotion {
		exitDuration = 0
	}
	if p.OnClosed != nil {
		ui.Watch(open.Get, func(isOpen, wasOpen bool) {
			if !isOpen && wasOpen {
				cancel := c.After(exitDuration, func() {
					if !open.Peek() {
						p.OnClosed()
					}
				})
				ui.OnCleanup(cancel)
			}
		})
	}
	ui.Show(open, func() {
		k.announcementCard(c, open, p, reduceMotion)
	})
}

func (k Kit) announcementCard(c *ui.Context, open *ui.Signal[bool], p AnnouncementProps, reduceMotion bool) {
	padH := float32(12)
	if p.Floating {
		padH = 14
	}
	card := ui.Column().Key("card").Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(10), s.Padding(12, padH),
		s.Radius(12), border(1, k.Color("border-button-default")), s.Background(k.Color("background-primary-default"))).
		Role(ui.RoleRegion).Label(p.Title)
	if p.Floating {
		card.Style(k.shadowStyle("dropdown"))
	}
	if !reduceMotion {
		card.Style(ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: announcementMotionDuration, Ease: ui.EaseOut},
			ExitEase: ui.EaseInOut, Pose: true, Opacity: true}),
			s.Exit(s.Opacity(0), s.Scale(.85), s.Blur(6)))
		if p.IntroDelay > 0 {
			entered := ui.NewSignal(false)
			card.Style(s.Dynamic(func() s.Attr {
				if entered.Get() {
					return s.Of(s.Opacity(1), s.Scale(1), s.Blur(0), s.Y(0))
				}
				return s.Of(s.Opacity(0), s.Scale(.85), s.Blur(6), s.Y(15))
			})).PassThrough(func() bool { return !entered.Get() })
			ui.OnCleanup(c.After(p.IntroDelay, func() { entered.Set(true) }))
		}
	}
	card.Children(func() { k.announcementCardContents(p, open) })
}

func (k Kit) announcementCardContents(p AnnouncementProps, open *ui.Signal[bool]) {
	ui.Column().Key("content").Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(4)).Children(func() {
		if p.Leading != nil {
			p.Leading(20)
		} else {
			icon := defaultAnnouncementIcon()
			if p.Icon != "" {
				icon = IconSVG(p.Icon)
			}
			ui.Icon(icon).Key("icon").Style(controlSize(20, 20), s.NoShrink(true),
				s.TextColor(k.Color("foreground-icon-secondary"))).AccessHidden(true)
		}
		ui.Column().Key("text").Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(2)).Children(func() {
			k.Text(p.Title, "body-medium").Key("title").Style(s.Width(s.Fill))
			if p.Description != "" {
				k.Text(p.Description, "body-2-medium").Key("description").
					Style(s.Width(s.Fill), s.TextColor(k.Color("text-secondary")))
			}
		})
	})
	if p.ActionLabel != "" {
		k.Button(p.ActionLabel, ButtonProps{Variant: "secondary", Size: "small"}).Key("action").
			Style(s.Width(s.Fill), s.Justify(s.Center)).OnClick(p.OnAction)
	}
	if p.Dismissible {
		closeLabel := p.CloseLabel
		if closeLabel == "" {
			closeLabel = "Dismiss"
		}
		k.CloseButton(CloseButtonProps{Size: "xs", Label: closeLabel}).Key("close").
			Style(s.Position(s.Absolute), s.Right(12), s.Top(12)).OnClick(func() {
			open.Set(false)
			if p.OnDismiss != nil {
				p.OnDismiss()
			}
		})
	}
}
