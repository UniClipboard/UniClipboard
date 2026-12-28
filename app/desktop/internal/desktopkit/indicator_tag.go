package desktopkit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
)

type TagProps struct {
	Color TagColor
	// Detail is secondary text after the name, e.g. "2 of 3".
	Detail string
	// Partial: only some of the selected items carry the tag (drawn dashed).
	Partial bool
	// RemoveLabel shows a remove button named by it, e.g. "Remove #finance".
	RemoveLabel string
	// ActionLabel makes the tag itself a button, e.g. "Add #docker to all 3".
	ActionLabel          string
	OnRemove, OnActivate func()
}

// Tag is a coloured tag chip, optionally removable and/or itself a button.
func (k Kit) Tag(name string, p TagProps) ui.Element {
	bg, ink := k.TagTint(p.Color)
	var h, padX, padR, r, size float32
	nameWeight := 700
	{
		h, padX, padR, r, size = 22, 9, 6, 11, 12
	}

	if p.RemoveLabel == "" {
		padR = padX
	}
	e := ui.Row().Style(s.Height(h), s.Padding(0, padR, 0, padX), s.Radius(r), s.Gap(4), s.Align(s.Center), s.Justify(s.Center), s.Background(bg), s.TextColor(ink))
	if p.Partial {
		e.DrawOver(func(pt *ui.Painter, rc ui.Rect) {
			pt.StrokeDashed(ui.Rect{X: rc.X + .5, Y: rc.Y + .5, W: rc.W - 1, H: rc.H - 1}, ink, r, 1)
		})
	}
	content := func() {
		ui.Text(name).Style(s.FontSize(size), s.FontWeight(s.Weight(nameWeight)))
		if p.Detail != "" {
			ui.Text(p.Detail).Style(s.FontSize(size), s.FontWeight(400), s.Opacity(.8))
		}
	}
	e.Children(func() {
		if p.ActionLabel != "" {
			ui.ButtonBase().Label(p.ActionLabel).Style(s.Gap(4), s.Radius(r)).Children(content).OnClick(p.OnActivate)
		} else {
			ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Justify(s.Center)).Children(content)
		}
		if p.RemoveLabel != "" {
			k.RemoveButton(p.RemoveLabel).OnClick(p.OnRemove)
		}
	})
	return e
}

// ToastStore, ToastOptions, ToastAction, ToasterProps, ToastStatus, and ToastPosition
// alias the public BoardUI Toast types for desktopkit callers.
type (
	ToastStore    = boardui.ToastStore
	ToastOptions  = boardui.ToastOptions
	ToastAction   = boardui.ToastAction
	ToasterProps  = boardui.ToasterProps
	ToastStatus   = boardui.NotificationStatus
	ToastPosition = boardui.NotificationPosition
)

const (
	ToastNeutral     = boardui.StatusNeutral
	ToastInformation = boardui.StatusInformation
	ToastSuccess     = boardui.StatusSuccess
	ToastWarning     = boardui.StatusWarning
	ToastError       = boardui.StatusError

	ToastPersistent      = boardui.ToastPersistent
	DefaultToastDuration = boardui.DefaultToastDuration
	DefaultToastLimit    = boardui.DefaultToastLimit

	ToastTopStart     = boardui.PositionTopStart
	ToastTopCenter    = boardui.PositionTopCenter
	ToastTopEnd       = boardui.PositionTopEnd
	ToastBottomStart  = boardui.PositionBottomStart
	ToastBottomCenter = boardui.PositionBottomCenter
	ToastBottomEnd    = boardui.PositionBottomEnd
)

// Toaster renders the floating BoardUI Toast stack in a top-level overlay.
func (k Kit) Toaster(store *ToastStore, p ToasterProps) {
	k.native().Toaster(store, p)
}

func (k Kit) Disclosure(label string, open *ui.Signal[bool], body func()) ui.Element {
	size := float32(13)
	fg := k.Color("text-secondary")

	return ui.Column().Style(s.Gap(8)).Children(func() {
		hd := ui.ButtonBase().Key("hd").Label(label).Expanded(open).Style(s.Gap(6), s.Padding(2, 0), s.Radius(6), s.TextColor(fg), s.AlignSelf(s.Start))
		hd.Children(func() {
			ui.DynamicOn(open.Get, func(expanded bool) {
				if expanded {
					k.glyph("chevronDown", 11)
				} else {
					k.glyph("chevronRight", 11)
				}
			})
			ui.Text(label).Style(s.FontSize(size))
		})
		hd.OnClick(func() { open.Set(!open.Peek()) })
		ui.Show(open.Get, func() { ui.Column().Key("body").Children(body) })
	})
}

// LiveMessage identifies the single replaceable service status toast.
const LiveMessage = "live-message"
