package desktopkit

import (
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"
)

// TransferDirection classifies active or individual transfer direction.
type TransferDirection uint8

const (
	TransferDirSend TransferDirection = iota
	TransferDirReceive
	TransferDirBoth
)

// TransferTaskKind identifies the content icon shown on a transfer card.
type TransferTaskKind uint8

const (
	TransferKindFile TransferTaskKind = iota
	TransferKindFolder
	TransferKindImage
	TransferKindText
)

// TransferTaskState classifies a task's lifecycle state in the transfer popover.
type TransferTaskState uint8

const (
	TransferStateActive TransferTaskState = iota
	TransferStateDone
	TransferStateFailed
)

const (
	transferPopoverWidth  = 382
	transferPopoverHeight = 432
)

// TransferTargetRow is one per-device or per-channel delivery row inside a send task card.
type TransferTargetRow struct {
	ID       string
	Name     string
	Status   string
	Tone     StatusTone
	Progress float64 // 0..100, or < 0 for indeterminate
	Reason   string
	Muted    bool
	Queued   bool
}

// TransferTaskItem is one unified send or receive task rendered inside the transfer popover.
type TransferTaskItem struct {
	ID          string
	Direction   TransferDirection
	Kind        TransferTaskKind
	State       TransferTaskState
	Title       string
	StatusText  string
	StatusTone  StatusTone
	Subtitle    string
	Progress    *float64 // 0..100; nil means indeterminate
	MetaLeft    string   // receive bottom-left meta (bytes or saved summary)
	MetaRight   string   // receive bottom-right meta (speed or finished time)
	Targets     []TransferTargetRow
	CanCancel   bool
	CancelLabel string
	CanRetry    bool
	RetryLabel  string
	CanRemove   bool
	RemoveLabel string
}

// TransferCenterProps configures the sidebar transfer trigger widget and its
// floating management popover.
type TransferCenterProps struct {
	Visible      bool
	Open         *bool
	Filter       *string // "all", "active", "done"
	CompactStrip bool

	TriggerLabel string
	Tooltip      string
	Title        string
	CountLabel   string

	ActiveCount int
	TotalCount  int
	DoneCount   int
	FailedCount int

	Direction TransferDirection
	Tone      StatusTone
	Progress  *float64 // 0..100; nil means indeterminate
	Badge     string
	BadgeTone StatusTone

	Tasks []TransferTaskItem

	ClearFinishedLabel string
	CloseLabel         string
	TabAllLabel        string
	TabActiveLabel     string
	TabDoneLabel       string
	EmptyLabel         string
	FooterLeft         string
	FooterLeftTone     StatusTone
	FooterRight        string
	CancelAllLabel     string
	AutoHidePill       string

	OnCancelTask    func(id string)
	OnRetryTask     func(id string)
	OnRemoveTask    func(id string)
	OnClearFinished func()
	OnCancelAll     func()
}

func (k Kit) transferReceiveAccent() ui.Color {
	if k.Dark {
		return ui.RGB(34, 211, 238) // #22D3EE
	}
	return ui.RGB(6, 182, 212) // #06B6D4
}

func (k Kit) transferReceiveText() ui.Color {
	if k.Dark {
		return ui.RGB(34, 211, 238)
	}
	return ui.RGB(0, 132, 168) // #0084A8
}

func (k Kit) transferReceiveTint() ui.Color {
	if k.Dark {
		return ui.RGBA(5, 52, 68, 0.72)
	}
	return ui.RGB(224, 247, 252) // #E0F7FC
}

func (k Kit) transferSendTint() ui.Color {
	if k.Dark {
		return ui.RGBA(22, 37, 86, 0.72)
	}
	return k.Color("accent-50")
}

func (k Kit) transferAccentFor(dir TransferDirection, tone StatusTone) ui.Color {
	switch tone {
	case StatusPositive:
		return k.Color("status-lime-text")
	case StatusCritical:
		return k.Color("foreground-icon-error")
	case StatusWarning:
		return k.layStatusColor(StatusWarning)
	case StatusNeutral:
		return k.Color("text-secondary")
	default:
		if dir == TransferDirReceive {
			return k.transferReceiveAccent()
		}
		return k.Color("accent-500")
	}
}

// TransferCenter renders the sidebar transfer trigger button (directly above
// Settings in ActivityRail) and its anchored floating task management popover.
// When Visible is false, it renders nothing so the rail slot collapses cleanly.
func (k Kit) TransferCenter(c *ui.Context, p TransferCenterProps) {
	if !p.Visible {
		if p.Open != nil {
			*p.Open = false
		}
		return
	}

	open := false
	if p.Open != nil {
		open = *p.Open
	}

	size := float32(44)
	radius := float32(10)
	if p.CompactStrip {
		size = 40
		radius = 8
	}

	accLabel := p.TriggerLabel
	if accLabel == "" {
		accLabel = p.Title
	}
	if accLabel == "" {
		accLabel = "Transfers"
	}

	trigger := ui.ButtonBase(c.Key("trigger")).Size(size, size).Radius(radius).Shrink(0).
		AlignItems(ui.Center).Justify(ui.Center).
		Label(accLabel).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2)
	trigger.AccessSelected(open)

	if open {
		trigger.Background(k.navSelectedFill())
		if !k.Dark {
			trigger.Border(1, k.Color("separator-border")).Shadow(0, 1, 2, 0, k.Color("sidebar-selection-shadow"))
		} else {
			trigger.Border(1, ui.RGBA(255, 255, 255, 0.08))
		}
	} else if trigger.Hovered() {
		trigger.Background(k.navHoverFill())
	}

	if !c.Preferences().ReduceMotion {
		pressScale := float32(1)
		if trigger.Pressed() {
			pressScale = 0.93
		}
		trigger.AnimatePose(ui.Pose{Scale: pressScale}, ui.Animation{Duration: 90 * time.Millisecond, Ease: ui.EaseOut})
	}

	if !open && p.Tooltip != "" {
		if p.CompactStrip {
			trigger.Tooltip(p.Tooltip)
		} else {
			k.WithRightTooltip(c.Key("tip"), trigger, p.Tooltip)
		}
	}

	if trigger.Clicked() && p.Open != nil {
		*p.Open = !*p.Open
	}

	k.renderTransferTriggerContent(c, trigger, p)

	if p.Open == nil {
		return
	}

	ui.PopoverBase(c.Key("popover"), trigger, p.Open, func(panel ui.Element) {
		if p.CompactStrip {
			panel.AttachTo(trigger, ui.AnchorBottomStart, ui.AnchorTopStart).Margin(8, 0, 0, 0)
		} else {
			panel.AttachTo(trigger, ui.AnchorBottomRight, ui.AnchorBottomLeft).MarginStart(10)
		}
		title := p.Title
		if title == "" {
			title = accLabel
		}
		panel.Width(transferPopoverWidth).MaxWidthPercent(92).
			Height(transferPopoverHeight).MaxHeightPercent(84).
			Radius(13).Clip().
			Role(ui.RoleDialog).Label(title).
			Background(k.Color("background-popover")).
			Border(1, k.Color("separator-border"))
		k.shadowed(panel, "dropdown")

		ui.Column(c.Key("shell")).Grow(1).MinHeight(0).Children(func() {
			k.transferPopoverHeader(c.Key("hdr"), p, title)
			k.transferPopoverFilterBar(c.Key("filter"), p)
			k.transferPopoverBody(c.Key("body"), p)
			k.transferPopoverFooter(c.Key("ftr"), p)
		})
	})
}

func (k Kit) renderTransferTriggerContent(c *ui.Context, trigger ui.Element, p TransferCenterProps) {
	ringColor := k.transferAccentFor(p.Direction, p.Tone)
	recvColor := k.transferReceiveText()
	isActive := p.Tone == StatusInfo

	boxSize := float32(22)
	if p.CompactStrip {
		boxSize = 20
	}

	trigger.Children(func() {
		ui.Box(c.Key("ring")).Size(boxSize, boxSize).AccessHidden(true).Draw(func(pt *ui.Painter, r ui.Rect) {
			drawTransferRing(pt, r, p, ringColor, recvColor, isActive)
		})

		if p.Badge != "" {
			badgeBg := k.navStatusColor(p.BadgeTone)
			if p.BadgeTone == StatusInfo && p.Direction == TransferDirReceive {
				badgeBg = k.transferReceiveAccent()
			}
			ui.Row(c.Key("badge")).Absolute().Top(2).Right(2).MinWidth(15).Height(15).Padding(0, 4).Radius(7.5).ZIndex(2).
				Justify(ui.Center).AlignItems(ui.Center).Background(badgeBg).AccessHidden(true).Children(func() {
				ui.Text(c.Key("bt"), p.Badge).FontSize(9.5).FontWeight(700).FontFeatures("tnum").
					TextColor(ui.RGB(255, 255, 255)).SingleLine()
			})
		}
	})
}

func drawTransferRing(pt *ui.Painter, r ui.Rect, p TransferCenterProps, ringColor, recvColor ui.Color, isActive bool) {
	reduce := pt.Preferences().ReduceMotion
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	rad := float32(8.0)
	stroke := float32(1.8)
	if p.CompactStrip {
		rad = 7.0
		stroke = 1.6
	}
	nowNs := pt.Now().UnixNano()

	if isActive {
		drawTransferAmbientGlow(pt, cx, cy, rad, nowNs, reduce, ringColor)
	}
	pt.Stroke(ui.Rect{X: cx - rad, Y: cy - rad, W: 2 * rad, H: 2 * rad}, ringColor.Alpha(0.18), rad, stroke)
	drawTransferRingArc(pt, cx, cy, rad, stroke, nowNs, reduce, isActive, p.Progress, ringColor)
	drawTransferCenterGlyph(pt, cx, cy, rad, nowNs, reduce, isActive, p.Direction, p.Tone, ringColor, recvColor)
}

func drawTransferAmbientGlow(pt *ui.Painter, cx, cy, rad float32, nowNs int64, reduce bool, ringColor ui.Color) {
	glowAlpha := float32(0.14)
	glowRad := rad + 1.8
	if !reduce {
		const glowPeriod = 2000 * time.Millisecond
		ph := float64(nowNs%glowPeriod.Nanoseconds()) / float64(glowPeriod.Nanoseconds())
		wave := 0.5 - 0.5*math.Cos(2*math.Pi*ph)
		glowAlpha = float32(0.08 + 0.12*wave)
		glowRad = rad + float32(1.1+1.3*wave)
	}
	pt.Fill(ui.Rect{X: cx - glowRad, Y: cy - glowRad, W: 2 * glowRad, H: 2 * glowRad}, ringColor.Alpha(glowAlpha), glowRad)
}

func drawTransferRingArc(pt *ui.Painter, cx, cy, rad, stroke float32, nowNs int64, reduce, isActive bool, progress *float64, ringColor ui.Color) {
	startA := -math.Pi / 2
	sweepA := 2 * math.Pi
	if isActive && progress == nil {
		sweepA = 2 * math.Pi * 0.28
		if !reduce {
			const spinPeriod = 1150 * time.Millisecond
			ph := float64(nowNs%spinPeriod.Nanoseconds()) / float64(spinPeriod.Nanoseconds())
			startA += 2 * math.Pi * ph
		}
	} else if isActive && progress != nil {
		pct := math.Max(0, math.Min(100, *progress))
		sweepA = 2 * math.Pi * (pct / 100)
	}
	if sweepA <= 0.01 {
		return
	}
	arc := &ui.Path{}
	steps := int(math.Max(6, sweepA*10))
	for i := 0; i <= steps; i++ {
		a := startA + sweepA*float64(i)/float64(steps)
		x, y := cx+rad*float32(math.Cos(a)), cy+rad*float32(math.Sin(a))
		if i == 0 {
			arc.MoveTo(x, y)
		} else {
			arc.LineTo(x, y)
		}
	}
	pt.StrokePath(arc.Cap(ui.RoundCap), stroke, ringColor)
}

func drawTransferCenterGlyph(pt *ui.Painter, cx, cy, rad float32, nowNs int64, reduce, isActive bool, dir TransferDirection, tone StatusTone, ringColor, recvColor ui.Color) {
	k := rad / 8.0
	if isActive {
		var dy float32
		alpha := float32(1)
		if !reduce {
			const glyphPeriod = 1250 * time.Millisecond
			ph := float64(nowNs%glyphPeriod.Nanoseconds()) / float64(glyphPeriod.Nanoseconds())
			wave := math.Sin(2 * math.Pi * ph)
			dy = float32(-1.2*wave) * k
			alpha = float32(0.75 + 0.25*math.Abs(wave))
		}
		switch dir {
		case TransferDirSend:
			drawUpArrow(pt, cx, cy+dy, 3.1*k, 1.55*k, ringColor.Alpha(alpha))
		case TransferDirReceive:
			drawDownArrow(pt, cx, cy-dy, 3.1*k, 1.55*k, ringColor.Alpha(alpha))
		case TransferDirBoth:
			drawUpArrow(pt, cx-1.9*k, cy+dy*0.75, 2.6*k, 1.4*k, ringColor.Alpha(alpha))
			drawDownArrow(pt, cx+1.9*k, cy-dy*0.75, 2.6*k, 1.4*k, recvColor.Alpha(alpha))
		}
		if !reduce {
			pt.AnimationFrame()
		}
		return
	}
	if tone == StatusPositive {
		check := &ui.Path{}
		check.MoveTo(cx-2.9*k, cy+0.2*k).LineTo(cx-0.8*k, cy+2.3*k).LineTo(cx+3.1*k, cy-2.2*k)
		pt.StrokePath(check.Cap(ui.RoundCap).Join(ui.RoundJoin), 1.65*k, ringColor)
		return
	}
	excl := &ui.Path{}
	excl.MoveTo(cx, cy-3.0*k).LineTo(cx, cy+0.5*k).MoveTo(cx, cy+2.5*k).LineTo(cx, cy+2.6*k)
	pt.StrokePath(excl.Cap(ui.RoundCap), 1.65*k, ringColor)
}

func drawUpArrow(pt *ui.Painter, cx, cy, half, stroke float32, col ui.Color) {
	path := &ui.Path{}
	path.MoveTo(cx, cy+half).LineTo(cx, cy-half)
	path.MoveTo(cx-half*0.72, cy-half*0.22).LineTo(cx, cy-half).LineTo(cx+half*0.72, cy-half*0.22)
	pt.StrokePath(path.Cap(ui.RoundCap).Join(ui.RoundJoin), stroke, col)
}

func drawDownArrow(pt *ui.Painter, cx, cy, half, stroke float32, col ui.Color) {
	path := &ui.Path{}
	path.MoveTo(cx, cy-half).LineTo(cx, cy+half)
	path.MoveTo(cx-half*0.72, cy+half*0.22).LineTo(cx, cy+half).LineTo(cx+half*0.72, cy+half*0.22)
	pt.StrokePath(path.Cap(ui.RoundCap).Join(ui.RoundJoin), stroke, col)
}

func (k Kit) transferPopoverHeader(c *ui.Context, p TransferCenterProps, title string) {
	ui.Row(c).Padding(12, 14, 10, 14).Gap(8).AlignItems(ui.Center).Shrink(0).
		InsetShadow(0, -1, 0, 0, k.Color("separator-border")).Children(func() {
		ui.Row(c.Key("left")).Grow(1).MinWidth(0).Gap(7).AlignItems(ui.Center).Children(func() {
			ui.Text(c.Key("title"), title).FontSize(13.5).FontWeight(650).
				TextColor(k.Color("text-primary")).SingleLine()
			if p.CountLabel != "" {
				pillBg := k.Color("background-secondary-default")
				pillFg := k.Color("text-secondary")
				if p.ActiveCount > 0 {
					pillBg = k.transferSendTint()
					pillFg = k.Color("accent-600")
					if k.Dark {
						pillFg = k.Color("accent-400")
					}
				}
				ui.Box(c.Key("count")).Padding(2, 7).Radius(999).Background(pillBg).Shrink(0).Children(func() {
					ui.Text(c.Key("ct"), p.CountLabel).FontSize(11).FontWeight(600).FontFeatures("tnum").
						TextColor(pillFg).SingleLine()
				})
			}
		})

		// Always mounted (disabled when DoneCount == 0) to prevent header shift.
		k.transferHeaderClearButton(c.Key("clear"), p)
		k.transferHeaderCloseButton(c.Key("close"), p)
	})
}

func (k Kit) transferHeaderClearButton(c *ui.Context, p TransferCenterProps) {
	clearLabel := p.ClearFinishedLabel
	if clearLabel == "" {
		clearLabel = "Clear"
	}
	clearDisabled := p.DoneCount == 0 || p.OnClearFinished == nil
	clearBtn := ui.ButtonBase(c).Size(24, 24).Radius(6).Shrink(0).
		AlignItems(ui.Center).Justify(ui.Center).Label(clearLabel).AccessDisabled(clearDisabled)
	clearFg := k.Color("text-secondary")
	if clearDisabled {
		clearFg = k.Color("text-disabled")
	} else if clearBtn.Hovered() {
		clearBtn.Background(k.Color("background-secondary-hover"))
		clearFg = k.Color("text-primary")
	}
	clearBtn.Children(func() {
		k.Icon(c.Key("ic"), IconDelete, 14).TextColor(clearFg)
	})
	if clearBtn.Clicked() && !clearDisabled {
		p.OnClearFinished()
	}
}

func (k Kit) transferHeaderCloseButton(c *ui.Context, p TransferCenterProps) {
	closeLabel := p.CloseLabel
	if closeLabel == "" {
		closeLabel = "Close"
	}
	closeBtn := ui.ButtonBase(c).Size(24, 24).Radius(6).Shrink(0).
		AlignItems(ui.Center).Justify(ui.Center).Label(closeLabel)
	closeFg := k.Color("foreground-icon-secondary")
	if closeBtn.Hovered() {
		closeBtn.Background(k.Color("background-secondary-hover"))
		closeFg = k.Color("foreground-icon-primary")
	}
	closeBtn.Children(func() {
		k.Icon(c.Key("ic"), IconDismiss, 13).TextColor(closeFg)
	})
	if closeBtn.Clicked() && p.Open != nil {
		*p.Open = false
	}
}

func (k Kit) transferPopoverFilterBar(c *ui.Context, p TransferCenterProps) {
	cur := "all"
	if p.Filter != nil && *p.Filter != "" {
		cur = *p.Filter
	}
	tabs := []struct {
		id    string
		label string
		count int
	}{
		{"all", p.TabAllLabel, p.TotalCount},
		{"active", p.TabActiveLabel, p.ActiveCount},
		{"done", p.TabDoneLabel, p.DoneCount},
	}
	ui.Row(c).Height(36).Padding(0, 12).Gap(4).AlignItems(ui.Center).Shrink(0).
		InsetShadow(0, -1, 0, 0, k.Color("separator-border")).Children(func() {
		for _, tb := range tabs {
			active := cur == tb.id
			lbl := tb.label
			if lbl == "" {
				lbl = tb.id
			}
			btn := ui.ButtonBase(c.Key(tb.id)).Height(24).Padding(0, 9).Radius(7).Shrink(0).
				AlignItems(ui.Center).Gap(5).Label(fmt.Sprintf("%s %d", lbl, tb.count))
			btn.AccessSelected(active)
			fg := k.Color("text-secondary")
			fw := 550
			if active {
				btn.Background(k.Color("background-secondary-default"))
				fg = k.Color("text-primary")
				fw = 650
			} else if btn.Hovered() {
				btn.Background(k.Color("background-secondary-hover"))
				fg = k.Color("text-primary")
			}
			btn.Children(func() {
				ui.Text(c.Key("t"), lbl).FontSize(11.5).FontWeight(fw).TextColor(fg).SingleLine()
				ui.Text(c.Key("n"), strconv.Itoa(tb.count)).FontSize(10.5).FontWeight(500).
					FontFeatures("tnum").TextColor(k.Color("text-tertiary")).SingleLine()
			})
			if btn.Clicked() && p.Filter != nil {
				*p.Filter = tb.id
			}
		}
	})
}

func (k Kit) transferPopoverBody(c *ui.Context, p TransferCenterProps) {
	k.Scroll(c).Grow(1).MinHeight(0).Padding(8, 10, 10, 10).Children(func() {
		if len(p.Tasks) == 0 {
			empty := p.EmptyLabel
			if empty == "" {
				empty = "No transfer tasks"
			}
			ui.Column(c.Key("empty")).Grow(1).Padding(48, 20).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				ui.Text(c.Key("msg"), empty).FontSize(12).TextColor(k.Color("text-tertiary"))
			})
			return
		}
		ui.Column(c.Key("list")).Gap(6).Role(ui.RoleList).Label(p.Title).Children(func() {
			for _, task := range p.Tasks {
				k.transferTaskCard(c.Key(task.ID), task, p)
			}
		})
	})
}

func (k Kit) transferTaskCard(c *ui.Context, task TransferTaskItem, p TransferCenterProps) {
	cardBg := k.Color("background-primary-default")
	if task.State == TransferStateActive {
		cardBg = k.Color("background-secondary-default")
	}
	cardBorder := k.Color("separator-border")
	if task.State == TransferStateFailed {
		cardBorder = k.Color("border-error-default").Alpha(0.32)
	}
	label := task.Title
	if task.StatusText != "" {
		label += ", " + task.StatusText
	}

	ui.Column(c).Padding(10, 11).Radius(10).Gap(8).
		Background(cardBg).Border(1, cardBorder).
		Role(ui.RoleListItem).Label(label).
		Children(func() {
			// Top row: icon badge + title/subtitle + actions.
			ui.Row(c.Key("top")).Gap(9).AlignItems(ui.Start).Children(func() {
				k.transferTaskIconBox(c.Key("icon"), task)

				ui.Column(c.Key("main")).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Row(c.Key("trow")).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Row(c.Key("tw")).Grow(1).MinWidth(0).Children(func() {
							ui.Text(c.Key("title"), task.Title).FontSize(12.5).FontWeight(600).
								TextColor(k.Color("text-primary")).SingleLine().Ellipsis("…").Tooltip(task.Title)
						})
						if task.StatusText != "" {
							ui.Text(c.Key("st"), task.StatusText).FontSize(11).FontWeight(600).
								FontFeatures("tnum").TextColor(k.transferStatusTextColor(task.Direction, task.StatusTone)).
								SingleLine().Shrink(0)
						}
					})
					if task.Subtitle != "" {
						ui.Text(c.Key("sub"), task.Subtitle).FontSize(11).
							FontFeatures("tnum").TextColor(k.Color("text-secondary")).SingleLine().Ellipsis("…")
					}
				})

				k.transferTaskActions(c.Key("acts"), task, p)
			})

			// Receive progress bar: always mounted on receive cards (0px jump on completion).
			if task.Direction == TransferDirReceive {
				k.transferReceiveProgressBlock(c.Key("prog"), task)
			}

			// Send target breakdown: never auto-collapsed on completion (0px jump).
			if task.Direction == TransferDirSend && len(task.Targets) > 0 {
				k.transferSendTargetsBlock(c.Key("targets"), task)
			}
		})
}

func (k Kit) transferTaskActions(c *ui.Context, task TransferTaskItem, p TransferCenterProps) {
	ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
		if task.CanCancel && p.OnCancelTask != nil {
			k.transferIconAction(c.Key("cancel"), task.CancelLabel, "Cancel", IconDismiss, 12, true, func() {
				p.OnCancelTask(task.ID)
			})
		}
		if task.CanRetry && p.OnRetryTask != nil {
			k.transferRetryAction(c.Key("retry"), task.RetryLabel, func() {
				p.OnRetryTask(task.ID)
			})
		}
		if task.CanRemove && p.OnRemoveTask != nil {
			k.transferIconAction(c.Key("remove"), task.RemoveLabel, "Remove", IconDismiss, 11, false, func() {
				p.OnRemoveTask(task.ID)
			})
		}
	})
}

func (k Kit) transferIconAction(c *ui.Context, label, fallback string, icon IconName, iconSize float32, danger bool, onClick func()) {
	if label == "" {
		label = fallback
	}
	btn := ui.ButtonBase(c).Size(24, 24).Radius(6).
		AlignItems(ui.Center).Justify(ui.Center).Label(label).Tooltip(label)
	fg := k.Color("foreground-icon-secondary")
	if btn.Hovered() {
		if danger {
			btn.Background(k.Color("notification-error-background"))
			fg = k.Color("foreground-icon-error")
		} else {
			btn.Background(k.Color("background-secondary-hover"))
			fg = k.Color("foreground-icon-primary")
		}
	}
	btn.Children(func() { k.Icon(c.Key("ic"), icon, iconSize).TextColor(fg) })
	if btn.Clicked() {
		onClick()
	}
}

func (k Kit) transferRetryAction(c *ui.Context, label string, onClick func()) {
	if label == "" {
		label = "Retry"
	}
	btn := ui.ButtonBase(c).Height(22).Padding(0, 8).Radius(6).
		AlignItems(ui.Center).Justify(ui.Center).
		Background(k.Color("background-primary-default")).
		Border(1, k.Color("border-button-default")).Label(label)
	if btn.Hovered() {
		btn.Background(k.Color("background-secondary-hover"))
	}
	btn.Children(func() {
		ui.Text(c.Key("t"), label).FontSize(11).FontWeight(550).
			TextColor(k.Color("text-primary")).SingleLine()
	})
	if btn.Clicked() {
		onClick()
	}
}

func (k Kit) transferStatusTextColor(dir TransferDirection, tone StatusTone) ui.Color {
	switch tone {
	case StatusPositive:
		return k.Color("notification-success-foreground")
	case StatusCritical:
		return k.Color("foreground-icon-error")
	case StatusWarning:
		return k.layStatusColor(StatusWarning)
	case StatusInfo:
		if dir == TransferDirReceive {
			return k.transferReceiveText()
		}
		if k.Dark {
			return k.Color("accent-400")
		}
		return k.Color("accent-600")
	default:
		return k.Color("text-secondary")
	}
}

func (k Kit) transferTaskIconBox(c *ui.Context, task TransferTaskItem) {
	boxBg := k.transferSendTint()
	iconFg := k.Color("accent-600")
	if k.Dark {
		iconFg = k.Color("accent-400")
	}
	if task.Direction == TransferDirReceive {
		boxBg = k.transferReceiveTint()
		iconFg = k.transferReceiveText()
	}
	switch task.State {
	case TransferStateDone:
		boxBg = k.Color("notification-success-background")
		iconFg = k.Color("notification-success-foreground")
	case TransferStateFailed:
		boxBg = k.Color("notification-error-background")
		iconFg = k.Color("foreground-icon-error")
	}

	iconName := IconFile
	switch task.Kind {
	case TransferKindFolder:
		iconName = IconFolder
	case TransferKindImage:
		iconName = IconImage
	case TransferKindText:
		iconName = IconText
	}

	dirCol := k.Color("accent-600")
	if k.Dark {
		dirCol = k.Color("accent-400")
	}
	if task.Direction == TransferDirReceive {
		dirCol = k.transferReceiveText()
	}

	ui.Box(c).Size(30, 30).Radius(8).Shrink(0).Background(boxBg).
		AlignItems(ui.Center).Justify(ui.Center).AccessHidden(true).Children(func() {
		k.Icon(c.Key("kind"), iconName, 15).TextColor(iconFg)
		ui.Box(c.Key("dir")).Absolute().Right(-3).Bottom(-3).Size(14, 14).Radius(7).
			Background(k.Color("background-popover")).Border(1, k.Color("separator-border")).
			Draw(func(pt *ui.Painter, r ui.Rect) {
				cx, cy := r.X+r.W/2, r.Y+r.H/2
				if task.Direction == TransferDirReceive {
					drawDownArrow(pt, cx, cy, 3.0, 1.4, dirCol)
				} else {
					drawUpArrow(pt, cx, cy, 3.0, 1.4, dirCol)
				}
			})
	})
}

func (k Kit) transferReceiveProgressBlock(c *ui.Context, task TransferTaskItem) {
	fillCol := k.transferReceiveAccent()
	pct := 100.0
	indeterminate := false
	switch task.State {
	case TransferStateDone:
		fillCol = k.Color("notification-success-foreground").Alpha(0.72)
	case TransferStateFailed:
		fillCol = k.Color("foreground-icon-error").Alpha(0.75)
		if task.Progress != nil {
			pct = math.Max(12, math.Min(100, *task.Progress))
		}
	default:
		if task.Progress == nil {
			indeterminate = true
		} else {
			pct = math.Max(0, math.Min(100, *task.Progress))
		}
	}

	ui.Column(c).Padding(0, 0, 0, 39).Gap(4).Children(func() {
		k.transferProgressBar(c.Key("bar"), 4, pct, indeterminate, fillCol)
		ui.Row(c.Key("meta")).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
			ui.Text(c.Key("l"), task.MetaLeft).FontSize(10.5).FontFeatures("tnum").
				TextColor(k.Color("text-tertiary")).SingleLine().Ellipsis("…")
			if task.MetaRight != "" {
				ui.Text(c.Key("r"), task.MetaRight).FontSize(10.5).FontFeatures("tnum").
					TextColor(k.Color("text-tertiary")).SingleLine().Shrink(0)
			}
		})
	})
}

func (k Kit) transferSendTargetsBlock(c *ui.Context, task TransferTaskItem) {
	ui.Column(c).Margin(0, 0, 0, 39).Padding(6, 0, 0, 0).Gap(5).
		InsetShadow(0, 1, 0, 0, k.Color("separator-border")).Children(func() {
		for _, tg := range task.Targets {
			k.transferTargetRow(c.Key(tg.ID), tg)
		}
	})
}

func (k Kit) transferTargetRow(c *ui.Context, tg TransferTargetRow) {
	dotCol := k.Color("text-tertiary")
	barCol := k.Color("accent-500")
	stCol := k.Color("text-secondary")
	indeterminate := tg.Progress < 0
	pct := math.Max(0, math.Min(100, tg.Progress))

	switch tg.Tone {
	case StatusInfo:
		dotCol = k.Color("accent-500")
		barCol = k.Color("accent-500")
	case StatusPositive:
		dotCol = k.Color("notification-success-foreground")
		barCol = k.Color("notification-success-foreground").Alpha(0.65)
		stCol = k.Color("notification-success-foreground")
		pct = 100
		indeterminate = false
	case StatusWarning:
		dotCol = k.layStatusColor(StatusWarning)
		barCol = k.layStatusColor(StatusWarning).Alpha(0.75)
		stCol = k.layStatusColor(StatusWarning)
		pct = 100
		indeterminate = false
	case StatusCritical:
		dotCol = k.Color("foreground-icon-error")
		barCol = k.Color("foreground-icon-error").Alpha(0.75)
		stCol = k.Color("foreground-icon-error")
		if pct < 12 {
			pct = 12
		}
		indeterminate = false
	default:
		if tg.Queued {
			barCol = k.Color("text-tertiary").Alpha(0.35)
			pct = 8
			indeterminate = false
		}
	}

	nameCol := k.Color("text-primary")
	nameWeight := 500
	if tg.Muted {
		nameCol = k.Color("text-secondary")
		nameWeight = 400
	}

	ui.Column(c).Gap(3).Children(func() {
		ui.Row(c.Key("head")).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Box(c.Key("dot")).Size(6, 6).Radius(3).Shrink(0).Background(dotCol).AccessHidden(true)
			ui.Row(c.Key("nw")).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c.Key("name"), tg.Name).FontSize(11.5).FontWeight(nameWeight).
					TextColor(nameCol).SingleLine().Ellipsis("…").Tooltip(tg.Name)
			})
			if tg.Status != "" {
				ui.Text(c.Key("st"), tg.Status).FontSize(11).FontFeatures("tnum").
					TextColor(stCol).SingleLine().Shrink(0)
			}
		})
		ui.Box(c.Key("bar-wrap")).Padding(0, 0, 0, 12).Children(func() {
			k.transferProgressBar(c.Key("bar"), 3, pct, indeterminate, barCol)
		})
		if tg.Reason != "" {
			ui.Box(c.Key("reason")).Padding(0, 0, 0, 12).Children(func() {
				ui.Text(c.Key("rt"), tg.Reason).FontSize(10.5).TextColor(k.Color("foreground-icon-error"))
			})
		}
	})
}

func (k Kit) transferProgressBar(c *ui.Context, height float32, pct float64, indeterminate bool, fill ui.Color) {
	track := k.Color("separator-border")
	rad := height / 2
	ui.Box(c).Height(height).Radius(rad).Background(track).Clip().AccessHidden(true).
		Draw(func(pt *ui.Painter, r ui.Rect) {
			if r.W <= 0 || r.H <= 0 {
				return
			}
			if indeterminate {
				if pt.Preferences().ReduceMotion {
					pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * 0.42, H: r.H}, fill.Alpha(0.7), rad)
					return
				}
				const period = 1250 * time.Millisecond
				ph := float32(pt.Now().UnixNano()%period.Nanoseconds()) / float32(period.Nanoseconds())
				segW := r.W * 0.38
				x := r.X - segW + (r.W+segW)*ph
				pt.Clip(r, rad, func() {
					pt.Fill(ui.Rect{X: x, Y: r.Y, W: segW, H: r.H}, fill, rad)
				})
				pt.AnimationFrame()
				return
			}
			w := r.W * float32(math.Max(0, math.Min(100, pct))/100)
			if w > 0 {
				pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: w, H: r.H}, fill, rad)
			}
		})
}

func (k Kit) transferPopoverFooter(c *ui.Context, p TransferCenterProps) {
	leftCol := k.Color("text-secondary")
	leftWeight := 400
	switch p.FooterLeftTone {
	case StatusPositive:
		leftCol = k.Color("notification-success-foreground")
		leftWeight = 600
	case StatusCritical:
		leftCol = k.Color("foreground-icon-error")
		leftWeight = 600
	case StatusWarning:
		leftCol = k.layStatusColor(StatusWarning)
		leftWeight = 600
	}

	ui.Row(c).Height(38).Padding(0, 14).Gap(10).AlignItems(ui.Center).Justify(ui.SpaceBetween).Shrink(0).
		Background(k.Color("background-secondary-default")).
		InsetShadow(0, 1, 0, 0, k.Color("separator-border")).Children(func() {
		ui.Text(c.Key("left"), p.FooterLeft).FontSize(11).FontWeight(leftWeight).
			FontFeatures("tnum").TextColor(leftCol).SingleLine()

		switch {
		case p.CancelAllLabel != "" && p.OnCancelAll != nil:
			btn := ui.ButtonBase(c.Key("cancel-all")).Height(24).Padding(0, 7).Radius(6).Shrink(0).
				AlignItems(ui.Center).Justify(ui.Center).Label(p.CancelAllLabel)
			if btn.Hovered() {
				btn.Background(k.Color("notification-error-background"))
			}
			btn.Children(func() {
				ui.Text(c.Key("t"), p.CancelAllLabel).FontSize(11.5).FontWeight(550).
					TextColor(k.Color("foreground-icon-error")).SingleLine()
			})
			if btn.Clicked() {
				p.OnCancelAll()
			}
		case p.AutoHidePill != "":
			ui.Box(c.Key("autohide")).Padding(2, 7).Radius(999).Shrink(0).
				Background(k.Color("notification-success-background")).Children(func() {
				ui.Text(c.Key("t"), p.AutoHidePill).FontSize(10.5).FontWeight(600).FontFeatures("tnum").
					TextColor(k.Color("notification-success-foreground")).SingleLine()
			})
		case p.FooterRight != "":
			ui.Text(c.Key("right"), p.FooterRight).FontSize(11).
				TextColor(k.Color("text-secondary")).SingleLine()
		}
	})
}
