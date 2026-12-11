package desktopkit

import (
	"math"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	deliveryHeaderHeight   float32 = 50
	deliveryRowHeight      float32 = 40
	deliveryHairlineHeight float32 = 2.5
)

// DeliveryTargetItem describes a live target or a stored backend summary.
type DeliveryTargetItem struct {
	ID            string
	Label         string
	Icon          IconName
	Image         ui.ImageSource
	External      bool
	ChannelLabel  string
	Status        string
	Tone          StatusTone
	Confirmed     bool     // true when remote receipt is confirmed (full positive segment)
	Active        bool     // true while transferring or awaiting confirmation (draws bottom hairline)
	Value         *float64 // determinate progress 0..100 when Active; nil draws indeterminate hairline
	Bytes         string   // inline byte counter shown when Active && !Compact
	Reason        string   // detailed error/discard explanation shown via hover tooltip
	Retryable     bool
	RetryDisabled bool
	RetryBusy     bool
	RetryLabel    string
	RetryTarget   string
}

// DeliveryCardProps configures the collapsible B1 delivery summary and fixed-height
// per-target list.
type DeliveryCardProps struct {
	Read           func() DeliveryCardProps
	EntryID        string
	Open           *ui.Signal[bool]
	OnRetry        func(target, itemID string)
	ListLabel      string
	Summary        string
	Tone           StatusTone
	DefaultOpen    bool
	ExpandLabel    string
	CollapseLabel  string
	Compact        bool
	InDrawer       bool
	Items          []DeliveryTargetItem
	FallbackPrefix string
	FallbackValue  string
	FallbackTone   StatusTone
}

// DeliveryCard renders a collapsible delivery summary strip with a segmented
// micro-bar and strictly fixed-height (40 DIP) target rows so state transitions
// between failed, queued, transferring, awaiting confirmation, and delivered
// never cause vertical layout shift.
func (k Kit) DeliveryCard(p DeliveryCardProps) ui.Element {
	read := func() DeliveryCardProps {
		if p.Read != nil {
			return p.Read()
		}
		return p
	}
	border := k.Color("separator-border")
	headerBg := k.SubtleCardSurface()
	if p.InDrawer {
		headerBg = k.DrawerInnerSurface()
	}
	card := ui.Column().Style(s.Radius(10), s.Overflow(s.Clip), s.Background(headerBg), s.BorderWidth(1), s.BorderColor(border))
	open := p.Open
	if open == nil {
		open = ui.NewSignal(p.DefaultOpen)
	}
	expandLabel := p.ExpandLabel
	if expandLabel == "" {
		expandLabel = "明细"
	}
	collapseLabel := p.CollapseLabel
	if collapseLabel == "" {
		collapseLabel = "收起"
	}
	card.Children(func() {
		ui.Show(func() bool { return len(read().Items) > 0 }, func() {
			summary := func() string { return read().Summary }
			trig := ui.ButtonBase().Key("trigger").
				Style(s.Height(deliveryHeaderHeight), s.NoShrink(true), s.Width(s.Fill), s.Padding(0, 12), s.Hover(s.Background(k.Color("background-secondary-hover")))).
				Label(summary).Expanded(open).OnClick(func() { open.Set(!open.Peek()) })
			trig.Children(func() {
				ui.Column().Key("inner").Style(s.Width(s.Fill), s.Justify(s.Center), s.Gap(7)).Children(func() {
					ui.Row().Key("top").Style(s.Height(20), s.Gap(7), s.Align(s.Center), s.Width(s.Fill)).Children(func() { k.deliveryStatusLabel(read, summary, open, collapseLabel, expandLabel) })
					ui.Row().Key("meter").Style(s.Height(4), s.Gap(3), s.Width(s.Fill), s.NoShrink(true)).AccessHidden(true).Children(func() {
						ui.For(func() []DeliveryTargetItem { return read().Items }, func(it DeliveryTargetItem) string { return it.ID }, func(it DeliveryTargetItem) {
							k.deliveryMeterSegment(it)
						})
					})
				})
			})

			ui.Show(open, func() {
				bodyBg := k.CardSurface()
				if k.Dark {
					bodyBg = k.workspaceCanvas()
				}
				ui.Column().Key("targets").Role(ui.RoleList).Label(func() string { return read().ListLabel }).
					Style(s.Background(bodyBg), s.Width(s.Fill)).
					DrawOver(func(pt *ui.Painter, rc ui.Rect) {
						pt.Fill(ui.Rect{X: rc.X, Y: rc.Y, W: rc.W, H: 1}, border, 0)
					}).
					Children(func() { k.deliveryRouteSelector(read, p, border) })
			})
		}, func() {
			ui.Row().Key("fallback").Style(s.Height(deliveryRowHeight-2), s.NoShrink(true), s.Padding(0, 12), s.Gap(8), s.Align(s.Center)).
				Children(func() {
					ui.Box().Key("dot").
						Style(s.Width(6.5), s.Height(6.5), s.Radius(3.25), s.NoShrink(true),
							s.Background(func() s.Color { return k.deliveryDotColor(read().FallbackTone) })).
						AccessHidden(true)
					ui.Row().Key("text").Style(s.Gap(0), s.Align(s.Center), s.Grow(1), s.MinWidth(0)).Children(func() {
						prefix := func() string { return read().FallbackPrefix }
						ui.Show(func() bool { return prefix() != "" }, func() {
							ui.Text(prefix).Key("prefix").Style(s.FontSize(12), s.TextColor(k.Color("text-secondary")), s.SingleLine(true), s.NoShrink(true))
						})
						ui.Text(func() string { return read().FallbackValue }).Key("val").
							Style(s.FontSize(12), s.FontWeight(600), s.TextColor(k.Color("text-primary")), s.SingleLine(true), s.MinWidth(0), s.Shrink(1))
					})
				})
		})
	})
	return card
}

func (k Kit) deliveryStatusLabel(read func() DeliveryCardProps, summary func() string, open *ui.Signal[bool], collapseLabel, expandLabel string) {
	ui.DynamicOn(func() StatusTone { return read().Tone }, func(tone StatusTone) { k.deliveryHeaderBadge(tone) })
	ui.Text(summary).Key("sum").Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(k.Color("text-primary")), s.SingleLine(true), s.NoShrink(true))
	ui.Text(func() string {
		if open.Get() {
			return ""
		}
		var labels []string
		for _, item := range read().Items {
			if item.Label != "" {
				labels = append(labels, item.Label)
			}
		}
		return strings.Join(labels, " · ")
	}).Key("preview").Style(s.FontSize(11.5), s.TextColor(k.Color("text-tertiary")), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
	ui.Row().Key("chev-wrap").Style(s.Gap(2), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		ui.Text(func() string {
			if open.Get() {
				return collapseLabel
			}
			return expandLabel
		}).Key("lbl").Style(s.FontSize(11), s.TextColor(k.Color("text-secondary")), s.SingleLine(true))
		ui.DynamicOn(open.Get, func(expanded bool) { k.deliveryChevron(expanded) })
	})
}

func (k Kit) deliveryRouteSelector(read func() DeliveryCardProps, p DeliveryCardProps, border s.Color) {
	type indexedTarget struct {
		index int
		item  DeliveryTargetItem
	}
	ui.For(func() []indexedTarget {
		items := read().Items
		rows := make([]indexedTarget, len(items))
		for i, item := range items {
			rows[i] = indexedTarget{i, item}
		}
		return rows
	}, func(row indexedTarget) string { return row.item.ID }, func(row indexedTarget) {
		item := row.item
		k.deliveryRow(row.index, item, p.Compact, border, func() {
			if retry := read().OnRetry; retry != nil {
				retry(item.RetryTarget, item.ID)
			}
		})
	})
}

func (k Kit) deliveryDotColor(t StatusTone) s.Color {
	switch t {
	case StatusPositive:
		return k.Color("notification-success-foreground")
	case StatusInfo:
		return k.Color("accent-500")
	case StatusWarning:
		return k.Color("status-orange-text")
	case StatusCritical:
		return k.Color("foreground-icon-error")
	default:
		return k.Color("text-tertiary")
	}
}

func (k Kit) deliveryHeaderBadge(tone StatusTone) ui.Element {
	var bg, fg s.Color
	switch tone {
	case StatusPositive:
		bg = k.Color("notification-success-background")
		fg = k.Color("notification-success-foreground")
	case StatusInfo:
		bg = k.Color("notification-information-background")
		fg = k.Color("notification-information-foreground")
	case StatusWarning:
		bg = k.Color("status-yellow-background")
		fg = k.Color("status-yellow-text")
	case StatusCritical:
		bg = k.Color("notification-error-background")
		fg = k.Color("notification-error-foreground")
	default:
		bg = k.Color("background-tertiary-default")
		fg = k.Color("text-secondary")
	}
	e := ui.Box().Style(s.Width(18), s.Height(18), s.Radius(9), s.NoShrink(true), s.Background(bg), s.Align(s.Center), s.Justify(s.Center)).AccessHidden(true)
	if tone == StatusInfo {
		return e.Children(func() {
			ui.Spinner().Key("spin").Style(s.Width(12), s.Height(12), s.TextColor(fg))
		})
	}
	return e.Draw(func(p *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		path := &ui.Path{}
		switch tone {
		case StatusPositive:
			path.MoveTo(cx-3.2, cy+0.2).LineTo(cx-0.9, cy+2.5).LineTo(cx+3.4, cy-2.4)
		default:
			path.MoveTo(cx, cy-3.6).LineTo(cx, cy+0.8).MoveTo(cx, cy+3.1).LineTo(cx, cy+3.2)
		}
		p.StrokePath(path.Cap(ui.RoundCap).Join(ui.RoundJoin), 1.7, fg)
	})
}

func (k Kit) deliveryChevron(open bool) ui.Element {
	col := k.Color("text-secondary")
	return ui.Box().Style(s.Width(12), s.Height(12), s.NoShrink(true)).AccessHidden(true).Draw(func(p *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		path := &ui.Path{}
		if open {
			path.MoveTo(cx-3.2, cy+1.5).LineTo(cx, cy-1.8).LineTo(cx+3.2, cy+1.5)
		} else {
			path.MoveTo(cx-3.2, cy-1.5).LineTo(cx, cy+1.8).LineTo(cx+3.2, cy-1.5)
		}
		p.StrokePath(path.Cap(ui.RoundCap).Join(ui.RoundJoin), 1.5, col)
	})
}

func (k Kit) deliveryMeterSegment(it DeliveryTargetItem) ui.Element {
	seg := ui.Box().Style(s.Grow(1), s.Basis(0), s.Height(4), s.Radius(2), s.Overflow(s.Clip))
	if it.Active {
		track := k.Color("notification-information-background")
		fill := k.Color("accent-500")
		frac := float32(0.88)
		if it.Value != nil {
			frac = float32(math.Max(0.06, math.Min(1, *it.Value/100)))
		}
		return seg.Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(r, track, r.H/2)
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * frac, H: r.H}, fill, r.H/2)
		})
	}
	var col s.Color
	switch {
	case it.Tone == StatusPositive && it.Confirmed:
		col = k.Color("notification-success-foreground")
	case it.Tone == StatusPositive:
		col = k.Color("notification-success-foreground").MixOklab(k.Color("separator-border-strong"), 0.45)
	case it.Tone == StatusCritical:
		col = k.Color("foreground-icon-error")
	case it.Tone == StatusWarning:
		col = k.Color("status-orange-text")
	default:
		col = k.Color("border-button-hover")
	}
	return seg.Style(s.Background(col))
}

func (k Kit) deliveryRow(index int, it DeliveryTargetItem, compact bool, border s.Color, retry func()) {
	row := ui.Row().Style(s.Height(deliveryRowHeight), s.NoShrink(true), s.Width(s.Fill), s.Padding(0, 12), s.Gap(8), s.Align(s.Center)).Role(ui.RoleListItem).Label(it.Label + ", " + it.Status)

	if it.Tone == StatusCritical {
		alpha := float32(0.045)
		if k.Dark {
			alpha = 0.075
		}
		row.Style(s.Background(k.Color("foreground-icon-error").Alpha(alpha)))
	}

	accent := k.Color("accent-500")
	ease := easeStandard
	row.DrawOver(func(pt *ui.Painter, rc ui.Rect) { drawDeliveryRowBackground(index, border, it, accent, ease, pt, rc) })

	icon := it.Icon
	if icon == "" {
		icon = IconDesktop
	}
	iconColor := k.Color("text-tertiary")
	switch it.Tone {
	case StatusCritical:
		iconColor = k.Color("foreground-icon-error")
	case StatusWarning:
		iconColor = k.Color("status-orange-text")
	case StatusInfo:
		iconColor = k.Color("accent-500")
	}

	statusColor := k.Color("text-secondary")
	statusWeight := 400
	switch it.Tone {
	case StatusPositive:
		if it.Confirmed {
			statusColor = k.Color("status-lime-text")
		}
	case StatusInfo:
		if k.Dark {
			statusColor = k.Color("accent-300")
		} else {
			statusColor = k.Color("accent-600")
		}
		statusWeight = 600
	case StatusWarning:
		statusColor = k.Color("status-orange-text")
		statusWeight = 600
	case StatusCritical:
		statusColor = k.Color("text-error-primary")
		statusWeight = 600
	}

	row.Children(func() {
		if it.Image != nil {
			imageElement(it.Image).Fit(ui.Contain).Key("icon").Style(s.Width(14), s.Height(14), s.NoShrink(true)).AccessHidden(true)
		} else {
			k.Icon(icon, 14).Style(s.TextColor(iconColor), s.NoShrink(true)).AccessHidden(true)
		}

		ui.Row().Key("name-group").Style(s.Grow(1), s.MinWidth(0), s.Gap(5), s.Align(s.Center)).Children(func() {
			ui.Text(it.Label).Key("name").Style(s.FontSize(12.5), s.FontWeight(550), s.TextColor(k.Color("text-primary")), s.SingleLine(true), s.MinWidth(0), s.Shrink(1)).Tooltip(it.Label)
			if it.External && it.ChannelLabel != "" {
				chBg := k.Color("background-tertiary-default")
				if k.Dark {
					chBg = k.Color("text-primary").Alpha(0.09)
				}
				ui.Box().Key("ch").Style(s.Padding(1, 5), s.Radius(4), s.NoShrink(true), s.Background(chBg)).Children(func() {
					ui.Text(it.ChannelLabel).Key("ch-t").Style(s.FontSize(10), s.FontWeight(600), s.TextColor(k.Color("text-tertiary")), s.SingleLine(true))
				})
			}
		})

		ui.Row().Key("trailing").Style(s.NoShrink(true), s.Gap(6), s.Align(s.Center)).Children(func() { k.deliveryRowMeta(it, compact, statusWeight, statusColor, retry) })
	})

}

func drawDeliveryRowBackground(index int, border s.Color, it DeliveryTargetItem, accent s.Color, ease ui.Easing, pt *ui.Painter, rc ui.Rect) {
	if index > 0 {
		pt.Fill(ui.Rect{X: rc.X, Y: rc.Y, W: rc.W, H: 1}, border, 0)
	}
	if !it.Active || rc.W <= 0 {
		return
	}
	barRect := ui.Rect{X: rc.X, Y: rc.Y + rc.H - deliveryHairlineHeight, W: rc.W, H: deliveryHairlineHeight}
	pt.Fill(barRect, accent.Alpha(0.16), 0)
	if it.Value != nil {
		frac := float32(math.Max(0, math.Min(1, *it.Value/100)))
		if frac > 0 {
			pt.Fill(ui.Rect{X: barRect.X, Y: barRect.Y, W: barRect.W * frac, H: barRect.H}, accent, 0)
		}
		return
	}
	if pt.Preferences().ReduceMotion {
		pt.Fill(ui.Rect{X: barRect.X, Y: barRect.Y, W: barRect.W * 0.72, H: barRect.H}, accent.Alpha(0.75), 0)
		return
	}
	const period = 1150 * time.Millisecond
	phase := float32(pt.Now().UnixNano()%period.Nanoseconds()) / float32(period.Nanoseconds())
	eased := ease(phase)
	segW := barRect.W * 0.38
	x := barRect.X - segW + (barRect.W+segW)*eased
	seg := ui.Rect{X: x, Y: barRect.Y, W: segW, H: barRect.H}
	pt.Clip(barRect, 0, func() {
		pt.FillGradient(seg, ui.LinearGradient{
			Angle: 90,
			Stops: []ui.GradientStop{
				{Color: accent.Alpha(0), At: 0},
				{Color: accent.Alpha(0.95), At: 0.45},
				{Color: accent.Alpha(0.95), At: 0.65},
				{Color: accent.Alpha(0), At: 1},
			},
		}, barRect.H/2)
	})
	pt.AnimationFrame()
}

func (k Kit) deliveryRowMeta(it DeliveryTargetItem, compact bool, statusWeight int, statusColor s.Color, retry func()) {
	if it.Active && it.Bytes != "" && !compact {
		ui.Text(it.Bytes).Key("bytes").Style(s.FontSize(11), s.TextColor(k.Color("text-tertiary")), s.SingleLine(true), s.NoShrink(true))
	}

	statusEl := ui.Box().Key("st-wrap").Style(s.Padding(1, 0), s.NoShrink(true)).Children(func() {
		ui.Text(it.Status).Key("st").Style(s.FontSize(11.5), s.FontWeight(s.Weight(statusWeight)), s.TextColor(statusColor), s.SingleLine(true))
	})
	if it.Reason != "" {
		dashCol := statusColor.Alpha(0.45)
		statusEl.DrawOver(func(pt *ui.Painter, rc ui.Rect) {
			y := rc.Y + rc.H - 0.5
			for x := rc.X; x < rc.X+rc.W; x += 4 {
				w := float32(2.2)
				if x+w > rc.X+rc.W {
					w = rc.X + rc.W - x
				}
				pt.Fill(ui.Rect{X: x, Y: y, W: w, H: 1}, dashCol, 0)
			}
		})
		k.WithTooltip(statusEl, it.Reason)
	}

	if it.Retryable {
		retryText := it.RetryLabel
		if retryText == "" {
			retryText = "重试"
		}
		disabled := it.RetryDisabled || it.RetryBusy
		btn := ui.ButtonBase().Key("retry").Style(s.Height(22), s.Padding(0, 7), s.Radius(6), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Background(k.CardSurface()), s.BorderWidth(1), s.BorderColor(k.Color("border-button-default"))).Disabled(disabled).DimDisabled(false).Busy(it.RetryBusy).
			Label(retryText + " " + it.Label)
		if !disabled {
			btn.Style(s.Hover(s.Background(k.Color("background-secondary-hover")), s.BorderColor(k.Color("border-button-hover"))))
		}
		fg := k.Color("text-primary")
		if it.RetryDisabled {
			fg = k.Color("foreground-disabled")
		}
		btn.Children(func() {
			ui.Row().Key("rb").Style(s.Gap(3), s.Align(s.Center)).Children(func() {
				if it.RetryBusy {
					ui.Spinner().Key("ric").Style(s.Width(11), s.Height(11), s.NoShrink(true), s.TextColor(k.Color("accent-500"))).AccessHidden(true)
				} else {
					k.Icon(IconRetry, 11).Style(s.TextColor(fg))
				}
				ui.Text(retryText).Key("rl").Style(s.FontSize(11), s.FontWeight(600), s.TextColor(fg), s.SingleLine(true))
			})
		})
		btn.OnClick(retry)
	}
}
