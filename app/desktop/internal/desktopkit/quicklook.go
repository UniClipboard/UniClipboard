package desktopkit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type QuickLookProps struct {
	// Open shows the preview; Esc, Space, the close button and a click outside set it false.
	Open                          *ui.Signal[bool]
	OnPrevious, OnNext, OnPrimary func()
	// Title is e.g. "2 of 21".
	Title string
	// CloseLabel is the accessible name of the close button.
	CloseLabel string
	// Src is the picture to show (nil draws an empty stage); Alt is its accessible name.
	Src           ui.ImageSource
	Alt           string
	ImageDrawOver func(*ui.Painter, ui.Rect)
	// PreviousLabel / NextLabel name the step buttons ("" hides one); Left / Right arrows step.
	PreviousLabel, NextLabel string
	// Return runs the primary command unless the host preserves a different shortcut.
	PrimaryLabel string
	OnEnter      func()
}

func (k Kit) QuickLook(p QuickLookProps, actions func()) {
	open := p.Open
	if open == nil {
		open = ui.NewSignal(false)
	}
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(k.scrim()))
		panel.Label(p.Title).Style(s.Overflow(s.Clip))
		fg := k.Color("text-primary")
		k.dialogSurface(panel).Style(s.Width(s.Percent(88)), s.Height(s.Percent(88)))

		panel.OnShortcut(0, ui.KeySpace, func() { open.Set(false) })
		if p.OnPrevious != nil {
			panel.OnShortcut(0, ui.KeyLeft, p.OnPrevious)
		}
		if p.OnNext != nil {
			panel.OnShortcut(0, ui.KeyRight, p.OnNext)
		}
		if p.OnEnter != nil {
			panel.OnShortcut(0, ui.KeyEnter, p.OnEnter)
		} else if p.OnPrimary != nil {
			panel.OnShortcut(0, ui.KeyEnter, p.OnPrimary)
		}

		closeBtn := func() {
			b := ui.ButtonBase().Key("close").Label(p.CloseLabel).Tooltip(p.CloseLabel)

			b.Style(s.Width(32), s.Height(32), s.Radius(k.ControlRadius()), s.Justify(s.Center), s.Align(s.Center),
				s.Hover(s.Background(k.Color("background-primary-hover"))))
			b.Children(func() {
				{
					k.Icon(IconDismiss, 16)
				}
			})
			b.OnClick(func() {
				open.Set(false)
			})
		}
		bar := ui.Row().Style(s.Align(s.Center), s.Gap(10))

		{
			bar.Style(s.Height(40)).Style(s.Padding(0, 12))
		}
		bar.Children(func() {
			ui.Text(p.Title).Style(s.FontSize(13), s.FontWeight(s.Bold), s.MinWidth(0), s.Shrink(1), s.SingleLine(true))
			ui.Spacer()
			if actions != nil {
				actions()
			}

			{
				closeBtn()
			}
		})

		stage := ui.Row().Style(s.Grow(1), s.Shrink(1), s.MinHeight(0), s.Overflow(s.Clip), s.Justify(s.Center), s.Align(s.Center), s.Padding(12, 56))

		stage.Children(func() { k.quickLookNavigation(p, fg) })

		if p.PrimaryLabel != "" {
			ui.Row().Style(s.Padding(10, 14), s.Justify(s.End)).Children(func() {
				k.Button(p.PrimaryLabel, ButtonProps{Variant: Primary}).OnClick(p.OnPrimary)
			})
		}
	})
}

func (k Kit) quickLookNavigation(p QuickLookProps, fg s.Color) {
	if p.Src != nil {
		image := imageElement(p.Src).Fit(ui.Contain).Style(s.Width(s.Percent(100)), s.Height(s.Percent(100)), s.Radius(6)).Label(p.Alt)
		if p.ImageDrawOver != nil {
			image.DrawOver(p.ImageDrawOver)
		}
	}
	step := func(label string, left bool, action func()) {
		b := ui.ButtonBase().Key(label).Label(label).Tooltip(label).Style(s.Position(s.Absolute), s.Top(s.Percent(50)), s.Width(34), s.Height(34), s.Radius(17), s.Justify(s.Center), s.Align(s.Center)).Style(s.Margin(-17, 0, 0))

		b.Style(s.Background(k.Color("background-secondary-default")))
		if left {
			b.Style(s.Left(12))
		} else {
			b.Style(s.Right(12))
		}
		b.Draw(func(pt *ui.Painter, r ui.Rect) {
			var path ui.Path
			cx, cy := r.X+r.W/2, r.Y+r.H/2
			d := float32(1)
			if left {
				d = -1
			}
			path.MoveTo(cx-2.5*d, cy-6)
			path.LineTo(cx+3.5*d, cy)
			path.LineTo(cx-2.5*d, cy+6)
			pt.StrokePath(&path, 2, fg)
		})
		b.OnClick(action)
	}
	if p.PreviousLabel != "" {
		step(p.PreviousLabel, true, p.OnPrevious)
	}
	if p.NextLabel != "" {
		step(p.NextLabel, false, p.OnNext)
	}
}
