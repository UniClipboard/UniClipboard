package desktopkit

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
)

type SheetVariant int

const (
	SheetManagement SheetVariant = iota
	SheetTask
	SheetCompact
)

type SheetProps struct {
	Variant SheetVariant
	Width   func() float32
	Open    *ui.Signal[bool]
	Title   string
	Header  func()
	Footer  func()
	Done    string
	// OnDone runs on Done activation, before clearing Open.
	OnDone func()
	// OnClose runs when Open changes to false. The sheet stays mounted during exit.
	OnClose func()
	// OnClosed runs after the panel leaves. Clear transient content here.
	OnClosed func()
}

// Sheet keeps its native modal scope and live body through exit motion.
func (k Kit) Sheet(p SheetProps, body func()) {
	if p.Open == nil {
		p.Open = ui.NewSignal(false)
	}
	ctx := ui.Current()
	present := ui.NewSignal(false)
	target := ui.NewSignal(float32(0))
	duration := time.Duration(boardui.Number("dialog-ms")) * time.Millisecond
	progress := ui.AnimateTo(target.Get, ui.Animation{Duration: duration, Ease: easeDrawerSlide})
	scrim := ui.AnimateTo(target.Get, ui.Animation{Duration: duration, Ease: easePopoverOut})
	var cancelClosed func()
	ui.Watch(p.Open.Get, func(open, prev bool) {
		if open {
			if cancelClosed != nil {
				cancelClosed()
				cancelClosed = nil
			}
			present.Set(true)
			target.Set(1)
			return
		}
		target.Set(0)
		if !prev {
			return
		}
		// A native surface can stop delivering frames during the exit.
		// End modal ownership on the same deadline even then. Reopening
		// or unmounting the sheet cancels this watch's timer.
		ui.OnCleanup(ctx.After(duration, func() {
			progress.Jump(0)
			scrim.Jump(0)
		}))
		if p.OnClose != nil {
			p.OnClose()
		}
	})
	ui.Watch(present.Get, func(shown, wasShown bool) {
		if !shown && wasShown && p.Open.Peek() {
			present.Set(true)
			p.Open.Set(false)
		}
	})
	ui.Watch(func() bool { return present.Get() && !p.Open.Get() && progress.Get() == 0 && scrim.Get() == 0 }, func(finished, _ bool) { completeSheetResize(present, p, &cancelClosed, ctx, finished) })
	ui.OnCleanup(func() {
		if cancelClosed != nil {
			cancelClosed()
		}
	})
	width := float32(760)
	switch p.Variant {
	case SheetTask:
		width = 576
	case SheetCompact:
		width = 440
	}
	widthAttr := s.Width(width)
	if p.Width != nil {
		widthAttr = s.Width(p.Width)
	}
	ui.DialogBase(present, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(k.scrim()), s.Opacity(scrim.Get))
		panel.Label(p.Title).TabStop(false).FocusRing(false).Style(s.Direction(s.Vertical), s.TextColor(k.Color("text-primary")),
			widthAttr, s.MaxWidth(func() float32 { return max(0, ctx.Size().Get().Width-32) }),
			s.MaxHeight(func() float32 { return max(0, ctx.Size().Get().Height-32) }),
			s.Padding(boardui.Number("dialog-padding")), s.Gap(boardui.Number("dialog-header-body-gap")),
			s.Radius(boardui.Number("dialog-radius")), s.Background(k.Color("background-full")),
			s.Scale(func() float32 { return .85 + .15*progress.Get() }), s.Opacity(progress.Get),
			s.Blur(func() float32 { return 4 * (1 - progress.Get()) }),
			// The dialog layout keeps the panel centered as its size changes.
			ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: duration, Ease: easeDrawerSlide}, Size: true}))
		// Separate the sheet from cards of a similar shade without changing its bounds.
		panel.Style(s.Shadow([]s.BoxShadow{
			{Y: 2, Blur: 6, Color: k.Color("drawer-shadow-edge")},
			{Spread: 1, Inset: true, Color: k.Color("dock-border")},
		}))
		panel.AutoFocus().Children(func() {
			if p.Title != "" || p.Header != nil {
				ui.Row().Key("heading").Style(s.Gap(14), s.Align(s.Center)).Children(func() { k.sheetHeading(p) })
			}
			content := k.Scroll().Key("content").Style(s.Grow(1), s.MinHeight(0))
			if body != nil {
				content.Children(body)
			}
			if p.Footer != nil || p.Done != "" {
				ui.Row().Key("footer").Style(s.Gap(8), s.Align(s.Center), s.TextColor(k.Color("text-secondary"))).Children(func() { k.sheetFooterContent(p) })
			}
		})
	})
}

func (k Kit) sheetHeading(p SheetProps) {
	if p.Title != "" {
		k.native().Text(p.Title, "title-2-medium").Key("title").Role(ui.RoleHeading).Level(2)
	}
	if p.Header != nil {
		p.Header()
	}
}

func (k Kit) sheetFooterContent(p SheetProps) {
	if p.Footer != nil {
		p.Footer()
	}
	ui.Spacer()
	if p.Done != "" {
		k.Button(p.Done, ButtonProps{Variant: Primary}).Key("done").OnClick(func() {
			if p.OnDone != nil {
				p.OnDone()
			}
			p.Open.Set(false)
		})
	}
}

func completeSheetResize(present *ui.Signal[bool], p SheetProps, cancelClosed *func(), ctx *ui.Context, finished bool) {
	if !finished {
		return
	}
	present.Set(false)
	if p.OnClosed != nil {
		*cancelClosed = ctx.After(0, func() {
			*cancelClosed = nil
			if !p.Open.Peek() && !present.Peek() {
				p.OnClosed()
			}
		})
	}
}
