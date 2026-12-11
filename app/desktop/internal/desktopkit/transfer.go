package desktopkit

import (
	"fmt"
	"math"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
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
	Open         *ui.Signal[bool]
	Filter       *ui.Signal[string] // "all", "active", "done"
	Read         func() TransferCenterProps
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

func (k Kit) transferReceiveAccent() s.Color {
	if k.Dark {
		return s.RGB(34, 211, 238) // #22D3EE
	}
	return s.RGB(6, 182, 212) // #06B6D4
}

func (k Kit) transferReceiveText() s.Color {
	if k.Dark {
		return s.RGB(34, 211, 238)
	}
	return s.RGB(0, 132, 168) // #0084A8
}

func (k Kit) transferReceiveTint() s.Color {
	if k.Dark {
		return s.RGBA(5, 52, 68, 0.72)
	}
	return s.RGB(224, 247, 252) // #E0F7FC
}

func (k Kit) transferSendTint() s.Color {
	if k.Dark {
		return s.RGBA(22, 37, 86, 0.72)
	}
	return k.Color("accent-50")
}

func (k Kit) transferAccentFor(dir TransferDirection, tone StatusTone) s.Color {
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

// TransferCenter renders the workspace rail trigger and its anchored task popover.
func (k Kit) TransferCenter(p TransferCenterProps) {
	read := func() TransferCenterProps {
		if p.Read != nil {
			return p.Read()
		}
		return p
	}
	visible := func() bool { return read().Visible }
	if p.Open != nil {
		ui.Watch(visible, func(on, _ bool) {
			if !on {
				p.Open.Set(false)
			}
		})
	}
	ui.Show(visible, func() {
		k.transferCenterVisible(p, read)
	})
}

func (k Kit) transferCenterVisible(p TransferCenterProps, read func() TransferCenterProps) {
	open := func() bool { return p.Open != nil && p.Open.Get() }
	label := func() string {
		q := read()
		if q.TriggerLabel != "" {
			return q.TriggerLabel
		}
		if q.Title != "" {
			return q.Title
		}
		return "Transfers"
	}
	size, radius := float32(44), float32(10)
	placement := ui.Placement{Side: ui.SideRight, Align: s.End, Offset: 10}
	if p.CompactStrip {
		size, radius = 40, 8
		placement = ui.Placement{Side: ui.SideBottom, Align: s.Start, Offset: 8}
	}
	press := ui.NewSignal(false)
	scale := ui.AnimateTo(func() float32 {
		if press.Get() {
			return .93
		}
		return 1
	}, ui.Animation{Duration: 90 * time.Millisecond, Ease: ui.EaseOut})
	trigger := ui.ButtonBase().Key("trigger").Label(label).AccessSelected(open).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2).
		Style(s.Width(size), s.Height(size), s.Radius(radius), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Scale(scale.Get), s.Dynamic(func() s.Attr {
			if !open() {
				return s.Hover(s.Background(k.navHoverFill()))
			}
			attrs := s.Of(s.Background(k.navSelectedFill()), s.BorderWidth(1))
			if k.Dark {
				return s.Of(attrs, s.BorderColor(s.RGBA(255, 255, 255, .08)))
			}
			return s.Of(attrs, s.BorderColor(k.Color("separator-border")), s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: k.Color("sidebar-selection-shadow")}))
		}))
	trigger.OnPress(press.Set)
	tip := func() string {
		if open() {
			return ""
		}
		return read().Tooltip
	}
	if p.CompactStrip {
		trigger.Tooltip(tip)
	} else {
		ui.DynamicOn(tip, func(text string) { k.WithRightTooltip(trigger, text) })
	}
	if p.Open != nil {
		trigger.OnClick(func() { p.Open.Set(!p.Open.Peek()) })
	}
	k.renderTransferTriggerContent(trigger, p.CompactStrip, read)
	if p.Open == nil {
		return
	}
	ui.PopoverBase(trigger, p.Open, func(panel ui.Element) {
		title := func() string {
			if text := read().Title; text != "" {
				return text
			}
			return label()
		}
		panel.Key("popover").Role(ui.RoleDialog).Label(title).
			Style(s.Width(transferPopoverWidth), s.MaxWidth(s.Percent(92)), s.Height(transferPopoverHeight), s.MaxHeight(s.Percent(84)), s.Radius(13), s.Overflow(s.Clip),
				s.Background(k.Color("background-popover")), s.BorderWidth(1), s.BorderColor(k.Color("separator-border")))
		k.shadowed(panel, "dropdown")
		panel.Children(func() {
			ui.Column().Key("shell").Style(s.Grow(1), s.MinHeight(0)).Children(func() {
				k.transferPopoverHeader(p.Open, read, title)
				k.transferPopoverFilterBar(p.Filter, read)
				k.transferPopoverBody(read)
				type footerState struct {
					left, right, cancel, autoHide string
					tone                          StatusTone
				}
				ui.DynamicOn(func() footerState {
					q := read()
					return footerState{q.FooterLeft, q.FooterRight, q.CancelAllLabel, q.AutoHidePill, q.FooterLeftTone}
				}, func(_ footerState) { k.transferPopoverFooter(ui.Untrack(read)) })
			})
		})
	}, placement)
}

func (k Kit) renderTransferTriggerContent(trigger ui.Element, compact bool, read func() TransferCenterProps) {
	boxSize := float32(22)
	if compact {
		boxSize = 20
	}
	type ringState struct {
		direction   TransferDirection
		tone        StatusTone
		progress    float64
		hasProgress bool
	}
	ringData := func() ringState {
		props := read()
		state := ringState{direction: props.Direction, tone: props.Tone}
		if props.Progress != nil {
			state.progress, state.hasProgress = *props.Progress, true
		}
		return state
	}
	trigger.Children(func() {
		current := ui.Untrack(ringData)
		ring := ui.Box().Key("ring").Style(s.Width(boxSize), s.Height(boxSize)).AccessHidden(true).
			Draw(func(pt *ui.Painter, r ui.Rect) {
				props := TransferCenterProps{Direction: current.direction, Tone: current.tone}
				if current.hasProgress {
					props.Progress = &current.progress
				}
				drawTransferRing(pt, r, props, k.transferAccentFor(current.direction, current.tone), k.transferReceiveText(), current.tone == StatusInfo)
			})
		ui.Watch(ringData, func(state, _ ringState) {
			current = state
			ring.Repaint()
		})
		ui.Show(func() bool { return read().Badge != "" }, func() {
			ui.Row().Key("badge").Style(s.Position(s.Absolute), s.Top(2), s.Right(2), s.MinWidth(15), s.Height(15), s.Padding(0, 4), s.Radius(7.5), s.ZIndex(2), s.Justify(s.Center), s.Align(s.Center), s.Background(func() s.Color {
				props := read()
				if props.BadgeTone == StatusInfo && props.Direction == TransferDirReceive {
					return k.transferReceiveAccent()
				}
				return k.navStatusColor(props.BadgeTone)
			})).AccessHidden(true).PassThrough(true).Children(func() {
				ui.Text(func() string { return read().Badge }).Key("bt").Style(s.FontSize(9.5), s.FontWeight(700), s.FontFeatures("tnum"), s.TextColor(s.RGB(255, 255, 255)), s.SingleLine(true))
			})
		})
	})
}

func drawTransferRing(pt *ui.Painter, r ui.Rect, p TransferCenterProps, ringColor, recvColor s.Color, isActive bool) {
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
	pt.Border(ui.Rect{X: cx - rad, Y: cy - rad, W: 2 * rad, H: 2 * rad}, ringColor.Alpha(0.18), stroke, rad)
	drawTransferRingArc(pt, cx, cy, rad, stroke, nowNs, reduce, isActive, p.Progress, ringColor)
	drawTransferCenterGlyph(pt, cx, cy, rad, nowNs, reduce, isActive, p.Direction, p.Tone, ringColor, recvColor)
}

func drawTransferAmbientGlow(pt *ui.Painter, cx, cy, rad float32, nowNs int64, reduce bool, ringColor s.Color) {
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

func drawTransferRingArc(pt *ui.Painter, cx, cy, rad, stroke float32, nowNs int64, reduce, isActive bool, progress *float64, ringColor s.Color) {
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

func drawTransferCenterGlyph(pt *ui.Painter, cx, cy, rad float32, nowNs int64, reduce, isActive bool, dir TransferDirection, tone StatusTone, ringColor, recvColor s.Color) {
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

func drawUpArrow(pt *ui.Painter, cx, cy, half, stroke float32, col s.Color) {
	path := &ui.Path{}
	path.MoveTo(cx, cy+half).LineTo(cx, cy-half)
	path.MoveTo(cx-half*0.72, cy-half*0.22).LineTo(cx, cy-half).LineTo(cx+half*0.72, cy-half*0.22)
	pt.StrokePath(path.Cap(ui.RoundCap).Join(ui.RoundJoin), stroke, col)
}

func drawDownArrow(pt *ui.Painter, cx, cy, half, stroke float32, col s.Color) {
	path := &ui.Path{}
	path.MoveTo(cx, cy-half).LineTo(cx, cy+half)
	path.MoveTo(cx-half*0.72, cy+half*0.22).LineTo(cx, cy+half).LineTo(cx+half*0.72, cy+half*0.22)
	pt.StrokePath(path.Cap(ui.RoundCap).Join(ui.RoundJoin), stroke, col)
}

func (k Kit) transferPopoverHeader(open *ui.Signal[bool], read func() TransferCenterProps, title func() string) {
	ui.Row().Style(s.Padding(12, 14, 10, 14), s.Gap(8), s.Align(s.Center), s.NoShrink(true), s.Shadow(s.BoxShadow{Y: -1, Color: k.Color("separator-border"), Inset: true})).Children(func() {
		ui.Row().Key("left").Style(s.Grow(1), s.MinWidth(0), s.Gap(7), s.Align(s.Center)).Children(func() {
			ui.Text(title).Key("title").Style(s.FontSize(13.5), s.FontWeight(650), s.TextColor(k.Color("text-primary")), s.SingleLine(true))
			ui.Show(func() bool { return read().CountLabel != "" }, func() { k.renderTransferPopoverCount(read) })
		})
		canClear := func() bool {
			p := read()
			return p.DoneCount > 0 && p.OnClearFinished != nil
		}
		clearButton := ui.ButtonBase().Key("clear-finished").Label(func() string {
			if text := read().ClearFinishedLabel; text != "" {
				return text
			}
			return "Clear"
		}).Disabled(func() bool { return !canClear() }).Style(s.Width(24), s.Height(24), s.Radius(6), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Hover(s.Background(k.Color("background-secondary-hover"))))
		clearButton.Children(func() {
			k.Icon(IconDelete, 14).Style(s.TextColor(func() s.Color {
				if canClear() {
					return k.Color("text-secondary")
				}
				return k.Color("text-disabled")
			}), s.GroupHover(s.TextColor(k.Color("text-primary"))))
		})
		clearButton.OnClick(func() {
			if canClear() {
				read().OnClearFinished()
			}
		})
		closeButton := ui.ButtonBase().Key("close").Label(func() string {
			if text := read().CloseLabel; text != "" {
				return text
			}
			return "Close"
		}).Style(s.Width(24), s.Height(24), s.Radius(6), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Hover(s.Background(k.Color("background-secondary-hover"))))
		closeButton.Children(func() {
			k.Icon(IconDismiss, 13).Style(s.TextColor(k.Color("foreground-icon-secondary")), s.GroupHover(s.TextColor(k.Color("foreground-icon-primary"))))
		})
		closeButton.OnClick(func() { open.Set(false) })
	})
}

func (k Kit) renderTransferPopoverCount(read func() TransferCenterProps) {
	ui.Box().Key("count").Style(s.Padding(2, 7), s.Radius(999), s.NoShrink(true), s.Background(func() s.Color {
		if read().ActiveCount > 0 {
			return k.transferSendTint()
		}
		return k.Color("background-secondary-default")
	})).Children(func() {
		ui.Text(func() string { return read().CountLabel }).Key("ct").Style(s.FontSize(11), s.FontWeight(600), s.FontFeatures("tnum"), s.SingleLine(true), s.TextColor(func() s.Color {
			if read().ActiveCount == 0 {
				return k.Color("text-secondary")
			}
			if k.Dark {
				return k.Color("accent-400")
			}
			return k.Color("accent-600")
		}))
	})
}

func (k Kit) transferPopoverFilterBar(filter *ui.Signal[string], read func() TransferCenterProps) {
	ui.Row().Style(s.Height(36), s.Padding(0, 12), s.Gap(4), s.Align(s.Center), s.NoShrink(true), s.Shadow(s.BoxShadow{Y: -1, Color: k.Color("separator-border"), Inset: true})).Children(func() {
		for _, id := range []string{"all", "active", "done"} {
			active := func() bool {
				if filter == nil || filter.Get() == "" {
					return id == "all"
				}
				return filter.Get() == id
			}
			tab := func() (label string, count int) {
				q := read()
				switch id {
				case "active":
					label, count = q.TabActiveLabel, q.ActiveCount
				case "done":
					label, count = q.TabDoneLabel, q.DoneCount
				default:
					label, count = q.TabAllLabel, q.TotalCount
				}
				if label == "" {
					label = id
				}
				return label, count
			}
			btn := ui.ButtonBase().Key(id).AccessSelected(active).Label(func() string {
				label, count := tab()
				return fmt.Sprintf("%s %d", label, count)
			}).Style(s.Height(24), s.Padding(0, 9), s.Radius(7), s.NoShrink(true), s.Align(s.Center), s.Gap(5), s.Dynamic(func() s.Attr {
				if active() {
					return s.Of(s.Background(k.Color("background-secondary-default")), s.TextColor(k.Color("text-primary")), s.FontWeight(650))
				}
				return s.Of(s.TextColor(k.Color("text-secondary")), s.FontWeight(550), s.Hover(s.Background(k.Color("background-secondary-hover")), s.TextColor(k.Color("text-primary"))))
			}))
			btn.Children(func() {
				ui.Text(func() string { text, _ := tab(); return text }).Key("t").Style(s.FontSize(11.5), s.SingleLine(true))
				ui.Text(func() string { _, count := tab(); return strconv.Itoa(count) }).Key("n").Style(s.FontSize(10.5), s.FontWeight(500), s.FontFeatures("tnum"), s.TextColor(k.Color("text-tertiary")), s.SingleLine(true))
			})
			if filter != nil {
				btn.OnClick(func() { filter.Set(id) })
			}
		}
	})
}

func (k Kit) transferPopoverBody(read func() TransferCenterProps) {
	k.Scroll().Style(s.Grow(1), s.MinHeight(0), s.Padding(8, 10, 10, 10)).Children(func() {
		ui.Show(func() bool { return len(read().Tasks) > 0 }, func() {
			ui.Column().Key("list").Style(s.Gap(6)).Role(ui.RoleList).Label(func() string { return read().Title }).Children(func() {
				ui.For(func() []TransferTaskItem { return read().Tasks }, func(task TransferTaskItem) string { return task.ID }, func(task TransferTaskItem) {
					k.transferTaskCard(task, ui.Untrack(read))
				})
			})
		}, func() {
			ui.Column().Key("empty").Style(s.Grow(1), s.Padding(48, 20), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Text(func() string {
					if text := read().EmptyLabel; text != "" {
						return text
					}
					return "No transfer tasks"
				}).Key("msg").Style(s.FontSize(12), s.TextColor(k.Color("text-tertiary")))
			})
		})
	})
}

func (k Kit) transferTaskCard(task TransferTaskItem, p TransferCenterProps) {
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

	ui.Column().Style(s.Padding(10, 11), s.Radius(10), s.Gap(8), s.Background(cardBg), s.BorderWidth(1), s.BorderColor(cardBorder)).
		Role(ui.RoleListItem).Label(label).
		Children(func() {
			// Top row: icon badge + title/subtitle + actions.
			ui.Row().Key("top").Style(s.Gap(9), s.Align(s.Start)).Children(func() {
				k.transferTaskIconBox(task)

				ui.Column().Key("main").Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Row().Key("trow").Style(s.Gap(6), s.Align(s.Center)).Children(func() {
						ui.Row().Key("tw").Style(s.Grow(1), s.MinWidth(0)).Children(func() {
							ui.Text(task.Title).Key("title").Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(k.Color("text-primary")), s.SingleLine(true), s.Ellipsis("…")).Tooltip(task.Title)
						})
						if task.StatusText != "" {
							ui.Text(task.StatusText).Key("st").Style(s.FontSize(11), s.FontWeight(600), s.FontFeatures("tnum"), s.TextColor(k.transferStatusTextColor(task.Direction, task.StatusTone)), s.SingleLine(true), s.NoShrink(true))
						}
					})
					if task.Subtitle != "" {
						ui.Text(task.Subtitle).Key("sub").Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(k.Color("text-secondary")), s.SingleLine(true), s.Ellipsis("…"))
					}
				})

				k.transferTaskActions(task, p)
			})

			// Receive progress bar: always mounted on receive cards (0px jump on completion).
			if task.Direction == TransferDirReceive {
				k.transferReceiveProgressBlock(task)
			}

			// Send target breakdown: never auto-collapsed on completion (0px jump).
			if task.Direction == TransferDirSend && len(task.Targets) > 0 {
				k.transferSendTargetsBlock(task)
			}
		})
}

func (k Kit) transferTaskActions(task TransferTaskItem, p TransferCenterProps) {
	ui.Row().Style(s.Gap(4), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		if task.CanCancel && p.OnCancelTask != nil {
			k.transferIconAction(task.CancelLabel, "Cancel", IconDismiss, 12, true, func() {
				p.OnCancelTask(task.ID)
			})
		}
		if task.CanRetry && p.OnRetryTask != nil {
			k.transferRetryAction(task.RetryLabel, func() {
				p.OnRetryTask(task.ID)
			})
		}
		if task.CanRemove && p.OnRemoveTask != nil {
			k.transferIconAction(task.RemoveLabel, "Remove", IconDismiss, 11, false, func() {
				p.OnRemoveTask(task.ID)
			})
		}
	})
}

func (k Kit) transferIconAction(label, fallback string, icon IconName, iconSize float32, danger bool, onClick func()) {
	if label == "" {
		label = fallback
	}
	btn := ui.ButtonBase().Style(s.Width(24), s.Height(24), s.Radius(6), s.Align(s.Center), s.Justify(s.Center)).Label(label).Tooltip(label)
	hoverBg, hoverFg := k.Color("background-secondary-hover"), k.Color("foreground-icon-primary")
	if danger {
		hoverBg, hoverFg = k.Color("notification-error-background"), k.Color("foreground-icon-error")
	}
	btn.Style(s.Hover(s.Background(hoverBg)))
	btn.Children(func() {
		k.Icon(icon, iconSize).Style(s.TextColor(k.Color("foreground-icon-secondary")), s.GroupHover(s.TextColor(hoverFg)))
	})
	btn.OnClick(func() {
		onClick()
	})
}

func (k Kit) transferRetryAction(label string, onClick func()) {
	if label == "" {
		label = "Retry"
	}
	btn := ui.ButtonBase().Style(s.Height(22), s.Padding(0, 8), s.Radius(6), s.Align(s.Center), s.Justify(s.Center), s.Background(k.Color("background-primary-default")), s.BorderWidth(1), s.BorderColor(k.Color("border-button-default"))).Label(label)
	btn.Style(s.Hover(s.Background(k.Color("background-secondary-hover"))))
	btn.Children(func() {
		ui.Text(label).Key("t").Style(s.FontSize(11), s.FontWeight(550), s.TextColor(k.Color("text-primary")), s.SingleLine(true))
	})
	btn.OnClick(func() {
		onClick()
	})
}

func (k Kit) transferStatusTextColor(dir TransferDirection, tone StatusTone) s.Color {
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

func (k Kit) transferTaskIconBox(task TransferTaskItem) {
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

	ui.Box().Style(s.Width(30), s.Height(30), s.Radius(8), s.NoShrink(true), s.Background(boxBg), s.Align(s.Center), s.Justify(s.Center)).AccessHidden(true).Children(func() {
		k.Icon(iconName, 15).Style(s.TextColor(iconFg))
		ui.Box().Key("dir").Style(s.Position(s.Absolute), s.Right(-3), s.Bottom(-3), s.Width(14), s.Height(14), s.Radius(7), s.Background(k.Color("background-popover")), s.BorderWidth(1), s.BorderColor(k.Color("separator-border"))).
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

func (k Kit) transferReceiveProgressBlock(task TransferTaskItem) {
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

	ui.Column().Style(s.Padding(0, 0, 0, 39), s.Gap(4)).Children(func() {
		k.transferProgressBar(4, pct, indeterminate, fillCol)
		ui.Row().Key("meta").Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
			ui.Text(task.MetaLeft).Key("l").Style(s.FontSize(10.5), s.FontFeatures("tnum"), s.TextColor(k.Color("text-tertiary")), s.SingleLine(true), s.Ellipsis("…"))
			if task.MetaRight != "" {
				ui.Text(task.MetaRight).Key("r").Style(s.FontSize(10.5), s.FontFeatures("tnum"), s.TextColor(k.Color("text-tertiary")), s.SingleLine(true), s.NoShrink(true))
			}
		})
	})
}

func (k Kit) transferSendTargetsBlock(task TransferTaskItem) {
	ui.Column().Style(s.Margin(0, 0, 0, 39), s.Padding(6, 0, 0, 0), s.Gap(5), s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: k.Color("separator-border"), Inset: true})).Children(func() {
		for _, tg := range task.Targets {
			k.transferTargetRow(tg)
		}
	})
}

func (k Kit) transferTargetRow(tg TransferTargetRow) {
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

	ui.Column().Style(s.Gap(3)).Children(func() {
		ui.Row().Key("head").Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Box().Key("dot").Style(s.Width(6), s.Height(6), s.Radius(3), s.NoShrink(true), s.Background(dotCol)).AccessHidden(true)
			ui.Row().Key("nw").Style(s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Text(tg.Name).Key("name").Style(s.FontSize(11.5), s.FontWeight(s.Weight(nameWeight)), s.TextColor(nameCol), s.SingleLine(true), s.Ellipsis("…")).Tooltip(tg.Name)
			})
			if tg.Status != "" {
				ui.Text(tg.Status).Key("st").Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(stCol), s.SingleLine(true), s.NoShrink(true))
			}
		})
		ui.Box().Key("bar-wrap").Style(s.Padding(0, 0, 0, 12)).Children(func() {
			k.transferProgressBar(3, pct, indeterminate, barCol)
		})
		if tg.Reason != "" {
			ui.Box().Key("reason").Style(s.Padding(0, 0, 0, 12)).Children(func() {
				ui.Text(tg.Reason).Key("rt").Style(s.FontSize(10.5), s.TextColor(k.Color("foreground-icon-error")))
			})
		}
	})
}

func (k Kit) transferProgressBar(height float32, pct float64, indeterminate bool, fill s.Color) {
	track := k.Color("separator-border")
	rad := height / 2
	ui.Box().Style(s.Height(height), s.Radius(rad), s.Background(track), s.Overflow(s.Clip)).AccessHidden(true).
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

func (k Kit) transferPopoverFooter(p TransferCenterProps) {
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

	ui.Row().Style(s.Height(38), s.Padding(0, 14), s.Gap(10), s.Align(s.Center), s.Justify(s.SpaceBetween), s.NoShrink(true), s.Background(k.Color("background-secondary-default")), s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: k.Color("separator-border"), Inset: true})).Children(func() {
		ui.Text(p.FooterLeft).Key("left").Style(s.FontSize(11), s.FontWeight(s.Weight(leftWeight)), s.FontFeatures("tnum"), s.TextColor(leftCol), s.SingleLine(true))

		switch {
		case p.CancelAllLabel != "" && p.OnCancelAll != nil:
			btn := ui.ButtonBase().Key("cancel-all").Style(s.Height(24), s.Padding(0, 7), s.Radius(6), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Label(p.CancelAllLabel)
			btn.Style(s.Hover(s.Background(k.Color("notification-error-background"))))
			btn.Children(func() {
				ui.Text(p.CancelAllLabel).Key("t").Style(s.FontSize(11.5), s.FontWeight(550), s.TextColor(k.Color("foreground-icon-error")), s.SingleLine(true))
			})
			btn.OnClick(func() {
				p.OnCancelAll()
			})
		case p.AutoHidePill != "":
			ui.Box().Key("autohide").Style(s.Padding(2, 7), s.Radius(999), s.NoShrink(true), s.Background(k.Color("notification-success-background"))).Children(func() {
				ui.Text(p.AutoHidePill).Key("t").Style(s.FontSize(10.5), s.FontWeight(600), s.FontFeatures("tnum"), s.TextColor(k.Color("notification-success-foreground")), s.SingleLine(true))
			})
		case p.FooterRight != "":
			ui.Text(p.FooterRight).Key("right").Style(s.FontSize(11), s.TextColor(k.Color("text-secondary")), s.SingleLine(true))
		}
	})
}
