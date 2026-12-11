package desktopkit

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (k Kit) WithTooltip(anchor ui.Element, text string) ui.Element {
	if text != "" {
		ui.TooltipBase(anchor, text, func(tip ui.Element) {
			k.tooltipSurface(tip)
			tip.Children(func() { ui.Text(text).Style(s.FontSize(13)) })
		})
	}
	return anchor
}

// WithRightTooltip places a hover or keyboard focus tooltip beside the anchor.
func (k Kit) WithRightTooltip(anchor ui.Element, text string) ui.Element {
	if text == "" {
		return anchor
	}
	anchor.Description(text)
	ctx := ui.Current()
	hover, show := ui.NewSignal(false), ui.NewSignal(false)
	anchor.OnHover(hover.Set)
	ui.Watch(func() bool { return hover.Get() || anchor.FocusVisible() }, func(on, _ bool) {
		if !on {
			show.Set(false)
			return
		}
		ui.OnCleanup(ctx.After(600*time.Millisecond, func() { show.Set(true) }))
	})
	ui.Show(show, func() {
		ui.AttachTo(anchor, ui.Placement{Side: ui.SideRight, Offset: 8}, func(tip ui.Element) {
			k.tooltipSurface(tip.PassThrough(true).AccessHidden(true).OverlayShortcut(0, ui.KeyEscape, func() { show.Set(false) }))
			tip.Children(func() { ui.Text(text).Style(s.FontSize(13)) })
		})
	})
	return anchor
}

func (k Kit) WithRichTooltip(anchor ui.Element, description string, body func()) ui.Element {
	if body != nil {
		ui.TooltipBase(anchor, description, func(tip ui.Element) {
			tip.Style(s.Padding(9, 12), s.Radius(8), s.MaxWidth(400), s.Background(k.Color("background-popover")),
				s.BorderWidth(1), s.BorderColor(k.Color("separator-border")), s.TextColor(k.Color("text-primary")))
			k.shadowed(tip, "dropdown")
			tip.Children(body)
		})
	}
	return anchor
}

func (k Kit) tooltipSurface(tip ui.Element) {
	tip.Style(s.Padding(4, 9), s.Radius(6), s.Background(k.Color("background-primary-default")), s.TextColor(k.Color("text-primary")))
	k.shadowed(tip, "dropdown")
}
