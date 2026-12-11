package boardui

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// DialogProps describes a bounded settings form shell, derived from the pinned
// Settings Modal surface.
type DialogProps struct {
	Open               *ui.Signal[bool]
	Title, Description string
	Width              float32
}

// Dialog uses mygo's modal focus scope and restores focus to its opener on close.
func (k Kit) Dialog(p DialogProps, body func()) {
	if p.Open == nil {
		panic("boardui: Dialog requires Open")
	}
	c := ui.Current()
	width := p.Width
	if width == 0 {
		width = 480
	}
	ui.DialogBase(p.Open, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(k.Color("dialog-backdrop")))
		panel.Label(p.Title).Description(p.Description).TabStop(false).FocusRing(false).Style(
			s.Direction(s.Vertical), s.Width(func() float32 { return max(0, min(width, c.Size().Get().Width-32)) }),
			s.MaxHeight(func() float32 { return max(0, c.Size().Get().Height-32) }), s.Padding(Number("dialog-padding")), s.Gap(Number("dialog-header-body-gap")),
			s.Radius(Number("dialog-radius")), s.Background(k.Color("background-dialog")), k.shadowStyle("xs"),
			ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: time.Duration(Number("dialog-ms")) * time.Millisecond, Ease: ui.CubicBezier(.32, .72, 0, 1)}, Pose: true, Opacity: true}),
			s.Enter(s.Opacity(0), s.Scale(.85), s.Blur(4)), s.Exit(s.Opacity(0), s.Scale(.85), s.Blur(4)),
		)
		panel.AutoFocus().Children(func() {
			ui.Column().Key("heading").Style(s.Gap(4)).Children(func() {
				k.Text(p.Title, "title-2-medium").Key("title").Role(ui.RoleHeading).Level(2)
				if p.Description != "" {
					k.Text(p.Description, "body-regular").Key("description").Style(s.TextColor(k.Color("text-secondary")))
				}
			})
			if body != nil {
				body()
			}
		})
	})
}
