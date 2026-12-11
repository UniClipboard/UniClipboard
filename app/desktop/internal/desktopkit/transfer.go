package desktopkit

import (
	"maps"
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
	TransferStateSkipped
)

const (
	transferPopoverWidth     = 360
	transferPopoverMaxHeight = 472
)

// TransferTargetRow is one per-device or per-channel delivery row inside a send task card.
type TransferTargetRow struct {
	ID          string
	Name        string
	Status      string
	Tone        StatusTone
	Progress    float64 // 0..100, or < 0 for indeterminate
	Reason      string
	Muted       bool
	Queued      bool
	RetryTarget string
	RetryLabel  string
}

// TransferTaskItem is one unified send or receive task rendered inside the transfer popover.
type TransferTaskItem struct {
	ID                   string
	Direction            TransferDirection
	Kind                 TransferTaskKind
	State                TransferTaskState
	Title                string
	TimeText             string
	StatusText           string
	StatusTone           StatusTone
	Subtitle             string
	SummaryPrefix        string
	SummaryHighlight     string
	SummaryHighlightTone StatusTone
	Progress             *float64 // 0..100; nil means indeterminate
	MetaLeft             string   // receive meta (bytes or saved summary)
	MetaRight            string   // receive meta (speed or finished time)
	Targets              []TransferTargetRow
	CanCancel            bool
	CancelLabel          string
	CanRetry             bool
	RetryLabel           string
	CanRemove            bool
	RemoveLabel          string
	ExpandLabel          string
}

// TransferCenterProps configures the sidebar transfer trigger widget and its
// floating activity popover.
type TransferCenterProps struct {
	Visible      bool
	Open         *ui.Signal[bool]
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
	SectionActiveLabel string
	SectionRecentLabel string
	EmptyLabel         string
	FooterLeft         string
	FooterHint         string
	CancelAllLabel     string

	OnCancelTask    func(id string)
	OnRetryTask     func(id string)
	OnRetryTarget   func(taskID, targetID string)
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

func (k Kit) transferAmberDot() s.Color {
	if k.Dark {
		return s.RGB(245, 158, 11) // #F59E0B
	}
	return s.RGB(217, 119, 6) // #D97706
}

func (k Kit) transferAmberText() s.Color {
	if k.Dark {
		return s.RGB(251, 191, 36) // #FBBF24
	}
	return s.RGB(180, 83, 9) // #B45309
}

func (k Kit) transferOkDot() s.Color {
	if k.Dark {
		return s.RGB(132, 204, 22) // #84CC16
	}
	return s.RGB(94, 165, 0) // #5EA500
}

func (k Kit) transferOkText() s.Color {
	if k.Dark {
		return s.RGB(163, 230, 53) // #A3E635
	}
	return s.RGB(77, 124, 15) // #4D7C0F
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
		expanded := ui.NewSignalFunc(map[string]bool{}, nil)
		enterPose := s.Of(s.Opacity(0), s.Scale(.95))
		exitPose := s.Of(s.Opacity(0), s.Scale(.97))
		panel.Key("popover").Role(ui.RoleDialog).Label(title).
			Style(s.Width(transferPopoverWidth), s.MaxWidth(s.Percent(92)), s.MaxHeight(transferPopoverMaxHeight), s.Radius(14), s.Overflow(s.Clip),
				s.Background(k.Color("background-popover")), s.BorderWidth(1), s.BorderColor(k.Color("separator-border")),
				s.Enter(enterPose), s.Exit(exitPose),
				ui.Animate(&ui.Transition{Animation: SnappySpring, Opacity: true, Pose: true}))
		k.shadowed(panel, "dropdown")
		panel.Children(func() {
			ui.Column().Key("shell").Style(s.Grow(1), s.MinHeight(0)).Children(func() {
				k.transferPopoverHeader(p.Open, read, title)
				k.transferPopoverBody(read, expanded)
				type footerState struct {
					activeCount int
					left, hint  string
					cancel      string
				}
				ui.DynamicOn(func() footerState {
					q := read()
					return footerState{q.ActiveCount, q.FooterLeft, q.FooterHint, q.CancelAllLabel}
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
	ui.Row().Style(s.Padding(12, 12, 10, 15), s.Gap(8), s.Align(s.Center), s.NoShrink(true), s.Shadow(s.BoxShadow{Y: -1, Color: k.Color("separator-border"), Inset: true})).Children(func() {
		ui.Row().Key("left").Style(s.Grow(1), s.MinWidth(0), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(title).Key("title").Style(s.FontSize(13), s.FontWeight(650), s.TextColor(k.Color("text-primary")), s.SingleLine(true))
			ui.Show(func() bool {
				p := read()
				return p.ActiveCount > 0 && p.CountLabel != ""
			}, func() { k.renderTransferActiveChip(read) })
		})
		canClear := func() bool {
			p := read()
			return p.DoneCount > 0 && p.OnClearFinished != nil
		}
		clearText := func() string {
			if text := read().ClearFinishedLabel; text != "" {
				return text
			}
			return "Clear"
		}
		clearButton := ui.ButtonBase().Key("clear-finished").Label(clearText).Disabled(func() bool { return !canClear() }).
			Style(s.Height(24), s.Padding(0, 8), s.Radius(6), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
				s.Hover(s.Background(k.Color("background-secondary-hover"))),
				s.Disabled(s.Opacity(0.4)))
		clearButton.Children(func() {
			ui.Text(clearText).Key("t").Style(s.FontSize(11.5), s.FontWeight(500), s.SingleLine(true),
				s.TextColor(k.Color("text-secondary")), s.GroupHover(s.TextColor(k.Color("text-primary"))))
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
			k.Icon(IconDismiss, 12).Style(s.TextColor(k.Color("foreground-icon-secondary")), s.GroupHover(s.TextColor(k.Color("foreground-icon-primary"))))
		})
		closeButton.OnClick(func() { open.Set(false) })
	})
}

func (k Kit) renderTransferActiveChip(read func() TransferCenterProps) {
	fg := k.Color("accent-600")
	if k.Dark {
		fg = k.Color("accent-400")
	}
	pose := s.Of(s.Opacity(0), s.Scale(.88))
	ui.Box().Key("count").Style(s.Padding(2, 7.5), s.Radius(999), s.NoShrink(true), s.Background(k.transferSendTint()),
		s.Enter(pose), s.Exit(pose),
		ui.Animate(&ui.Transition{Animation: SnappySpring, Opacity: true, Pose: true})).Children(func() {
		ui.Text(func() string { return read().CountLabel }).Key("ct").Style(s.FontSize(11), s.FontWeight(560), s.FontFeatures("tnum"), s.SingleLine(true), s.TextColor(fg))
	})
}

func (k Kit) transferPopoverBody(read func() TransferCenterProps, expanded *ui.Signal[map[string]bool]) {
	activeTasks := func() []TransferTaskItem {
		var out []TransferTaskItem
		for _, t := range read().Tasks {
			if t.State == TransferStateActive {
				out = append(out, t)
			}
		}
		return out
	}
	recentTasks := func() []TransferTaskItem {
		var out []TransferTaskItem
		for _, t := range read().Tasks {
			if t.State != TransferStateActive {
				out = append(out, t)
			}
		}
		return out
	}

	k.Scroll().Style(s.Grow(1), s.MinHeight(0), s.Padding(8, 8, 10, 8)).Children(func() {
		ui.Show(func() bool { return len(read().Tasks) > 0 }, func() {
			ui.Column().Key("list").Style(s.Gap(3)).Role(ui.RoleList).Label(func() string { return read().Title }).Children(func() {
				ui.Show(func() bool { return len(activeTasks()) > 0 }, func() {
					k.transferSectionLabel(func() string {
						if lbl := read().SectionActiveLabel; lbl != "" {
							return lbl
						}
						return "Active"
					})
					ui.Column().Key("active-list").Style(s.Gap(6)).Children(func() {
						ui.For(activeTasks, func(task TransferTaskItem) string { return task.ID }, func(task TransferTaskItem) {
							k.transferActiveCard(task, ui.Untrack(read))
						})
					})
				})

				ui.Show(func() bool { return len(recentTasks()) > 0 }, func() {
					ui.Show(func() bool { return len(activeTasks()) > 0 }, func() {
						k.transferSectionLabel(func() string {
							if lbl := read().SectionRecentLabel; lbl != "" {
								return lbl
							}
							return "Recent"
						})
					})
					ui.Column().Key("recent-list").Style(s.Gap(2)).Children(func() {
						ui.For(recentTasks, func(task TransferTaskItem) string { return task.ID }, func(task TransferTaskItem) {
							k.transferRecentRow(task, ui.Untrack(read), expanded)
						})
					})
				})
			})
		}, func() {
			ui.Column().Key("empty").Style(s.Grow(1), s.Padding(40, 20), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Text(func() string {
					if text := read().EmptyLabel; text != "" {
						return text
					}
					return "No recent transfers"
				}).Key("msg").Style(s.FontSize(12), s.TextColor(k.Color("text-tertiary")))
			})
		})
	})
}

func (k Kit) transferSectionLabel(text func() string) {
	ui.Box().Style(s.Padding(6, 8, 3, 8)).Children(func() {
		ui.Text(text).Style(s.FontSize(10.5), s.FontWeight(600), s.TextColor(k.Color("text-tertiary")), s.SingleLine(true))
	})
}

func (k Kit) transferActiveCard(task TransferTaskItem, p TransferCenterProps) {
	label := task.Title
	if task.StatusText != "" {
		label += ", " + task.StatusText
	}
	enterPose := s.Of(s.Opacity(0), s.Y(6), s.Scale(.985))
	exitPose := s.Of(s.Opacity(0), s.X(12), s.Scale(.97))
	ui.Column().Style(s.Padding(10, 11), s.Radius(10), s.Gap(8),
		s.Background(k.Color("background-secondary-default")), s.BorderWidth(1), s.BorderColor(k.Color("separator-border")),
		s.Enter(enterPose), s.Exit(exitPose),
		ui.Animate(&ui.Transition{Animation: SnappySpring, Opacity: true, Pose: true, Size: true})).
		Role(ui.RoleListItem).Label(label).
		Children(func() {
			ui.Row().Key("top").Style(s.Gap(9), s.Align(s.Center)).Children(func() {
				k.transferActiveIconBox(task)
				ui.Column().Key("main").Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Row().Key("trow").Style(s.Gap(6), s.Align(s.Center)).Children(func() {
						ui.Row().Key("tw").Style(s.Grow(1), s.MinWidth(0)).Children(func() {
							ui.Text(task.Title).Key("title").Style(s.FontSize(12.5), s.FontWeight(560), s.TextColor(k.Color("text-primary")), s.SingleLine(true), s.Ellipsis("…")).Tooltip(task.Title)
						})
						if task.StatusText != "" {
							ui.Text(task.StatusText).Key("st").Style(s.FontSize(11), s.FontWeight(600), s.FontFeatures("tnum"), s.TextColor(k.transferActiveStatusColor(task.Direction)), s.SingleLine(true), s.NoShrink(true))
						}
					})
					if sub := transferActiveSubtitle(task); sub != "" {
						ui.Text(sub).Key("sub").Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(k.Color("text-secondary")), s.SingleLine(true), s.Ellipsis("…"))
					}
				})
				if task.CanCancel && p.OnCancelTask != nil {
					k.transferIconAction(task.CancelLabel, "Cancel", IconDismiss, 12, false, func() {
						p.OnCancelTask(task.ID)
					})
				}
			})

			k.transferActiveProgressBlock(task)

			if task.Direction == TransferDirSend && len(task.Targets) > 0 {
				k.transferActiveTargetChips(task.Targets)
			}
		})
}

func transferActiveSubtitle(task TransferTaskItem) string {
	if task.Direction == TransferDirReceive {
		if task.MetaLeft != "" && task.MetaRight != "" {
			return task.MetaLeft + " · " + task.MetaRight
		}
		if task.MetaLeft != "" && task.Subtitle != "" {
			return task.Subtitle + " · " + task.MetaLeft
		}
		if task.MetaRight != "" && task.Subtitle != "" {
			return task.Subtitle + " · " + task.MetaRight
		}
	}
	return task.Subtitle
}

func (k Kit) transferActiveStatusColor(dir TransferDirection) s.Color {
	if dir == TransferDirReceive {
		return k.transferReceiveText()
	}
	if k.Dark {
		return k.Color("accent-400")
	}
	return k.Color("accent-600")
}

func (k Kit) transferActiveIconBox(task TransferTaskItem) {
	boxBg := k.transferSendTint()
	iconFg := k.Color("accent-600")
	if k.Dark {
		iconFg = k.Color("accent-400")
	}
	if task.Direction == TransferDirReceive {
		boxBg = k.transferReceiveTint()
		iconFg = k.transferReceiveText()
	}
	dirCol := iconFg

	ui.Box().Style(s.Width(30), s.Height(30), s.Radius(8), s.NoShrink(true), s.Background(boxBg), s.Align(s.Center), s.Justify(s.Center)).AccessHidden(true).Children(func() {
		k.Icon(transferKindIcon(task.Kind), 15).Style(s.TextColor(iconFg))
		ui.Box().Key("dir").Style(s.Position(s.Absolute), s.Right(-3), s.Bottom(-3), s.Width(13), s.Height(13), s.Radius(6.5), s.Background(k.Color("background-popover")), s.BorderWidth(1), s.BorderColor(k.Color("separator-border"))).
			Draw(func(pt *ui.Painter, r ui.Rect) {
				cx, cy := r.X+r.W/2, r.Y+r.H/2
				if task.Direction == TransferDirReceive {
					drawDownArrow(pt, cx, cy, 2.8, 1.35, dirCol)
				} else {
					drawUpArrow(pt, cx, cy, 2.8, 1.35, dirCol)
				}
			})
	})
}

func (k Kit) transferActiveProgressBlock(task TransferTaskItem) {
	fillCol := k.Color("accent-500")
	if task.Direction == TransferDirReceive {
		fillCol = k.transferReceiveAccent()
	}
	indeterminate := task.Progress == nil
	pct := 0.0
	if task.Progress != nil {
		pct = math.Max(0, math.Min(100, *task.Progress))
	}
	ui.Box().Key("prog").Style(s.Padding(0, 0, 0, 39)).Children(func() {
		k.transferProgressBar(3.5, pct, indeterminate, fillCol)
	})
}

func (k Kit) transferActiveTargetChips(targets []TransferTargetRow) {
	ui.Row().Key("chips").Style(s.Padding(0, 0, 0, 39), s.Wrap(true), s.Gap(5)).Children(func() {
		for _, tg := range targets {
			dotCol := k.Color("text-tertiary")
			switch tg.Tone {
			case StatusInfo:
				dotCol = k.Color("accent-500")
			case StatusPositive:
				dotCol = k.transferOkDot()
			case StatusWarning, StatusCritical:
				dotCol = k.transferAmberDot()
			}
			chipText := tg.Name
			if tg.Status != "" {
				chipText += " · " + tg.Status
			}
			ui.Row().Key(tg.ID).Style(s.Padding(2, 7), s.Radius(6), s.Gap(4.5), s.Align(s.Center),
				s.Background(k.Color("background-popover")), s.BorderWidth(1), s.BorderColor(k.Color("separator-border"))).Children(func() {
				ui.Box().Key("dot").Style(s.Width(5), s.Height(5), s.Radius(2.5), s.NoShrink(true), s.Background(dotCol)).AccessHidden(true)
				ui.Text(chipText).Key("lbl").Style(s.FontSize(10.5), s.FontFeatures("tnum"), s.TextColor(k.Color("text-secondary")), s.SingleLine(true))
			})
		}
	})
}

func (k Kit) transferRecentRow(task TransferTaskItem, p TransferCenterProps, expanded *ui.Signal[map[string]bool]) {
	hasTargets := task.Direction == TransferDirSend && len(task.Targets) > 0
	isExpanded := func() bool {
		if !hasTargets || expanded == nil {
			return false
		}
		return expanded.Get()[task.ID]
	}
	toggle := func() {
		if !hasTargets || expanded == nil {
			return
		}
		cur := expanded.Peek()
		next := make(map[string]bool, len(cur)+1)
		maps.Copy(next, cur)
		next[task.ID] = !cur[task.ID]
		expanded.Set(next)
	}

	label := task.Title
	if task.SummaryHighlight != "" {
		label += ", " + task.SummaryPrefix + task.SummaryHighlight
	} else if task.Subtitle != "" {
		label += ", " + task.Subtitle
	}

	enterPose := s.Of(s.Opacity(0), s.Y(5), s.Scale(.985))
	exitPose := s.Of(s.Opacity(0), s.X(12), s.Scale(.97))
	wrap := ui.Column().Style(s.Radius(9),
		s.Enter(enterPose), s.Exit(exitPose),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: snappyFadeEase}, Opacity: true, Pose: true}),
		s.Dynamic(func() s.Attr {
			if isExpanded() {
				return s.Background(k.Color("background-secondary-default"))
			}
			return s.Hover(s.Background(k.Color("background-secondary-hover")))
		})).Role(ui.RoleListItem).Label(label)

	wrap.Children(func() {
		row := ui.Row().Key("row").Style(s.Padding(7, 8), s.Gap(9), s.Align(s.Center))
		if hasTargets {
			row.OnClick(toggle)
		}
		row.Children(func() {
			k.transferRecentIconBox(task)
			k.transferRecentMain(task)
			k.transferRecentActions(task, p, hasTargets, isExpanded, toggle)
		})

		if hasTargets {
			ui.Show(isExpanded, func() {
				k.transferRecentDetails(task, p)
			})
		}
	})
}

func (k Kit) transferRecentIconBox(task TransferTaskItem) {
	ui.Box().Style(s.Width(28), s.Height(28), s.Radius(7), s.NoShrink(true),
		s.Background(k.Color("background-secondary-default")), s.Align(s.Center), s.Justify(s.Center)).
		AccessHidden(true).Children(func() {
		k.Icon(transferKindIcon(task.Kind), 14).Style(s.TextColor(k.Color("foreground-icon-secondary")))
		switch task.State {
		case TransferStateFailed:
			ui.Box().Key("dot").Style(s.Position(s.Absolute), s.Right(-2), s.Bottom(-2), s.Width(8), s.Height(8), s.Radius(4),
				s.Background(k.transferAmberDot()), s.BorderWidth(1.5), s.BorderColor(k.Color("background-popover"))).AccessHidden(true)
		case TransferStateDone:
			ui.Box().Key("dot").Style(s.Position(s.Absolute), s.Right(-2), s.Bottom(-2), s.Width(8), s.Height(8), s.Radius(4),
				s.Background(k.transferOkDot()), s.BorderWidth(1.5), s.BorderColor(k.Color("background-popover"))).AccessHidden(true)
		}
	})
}

func (k Kit) transferRecentMain(task TransferTaskItem) {
	ui.Column().Key("main").Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
		ui.Row().Key("trow").Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Row().Key("tw").Style(s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Text(task.Title).Key("title").Style(s.FontSize(12.5), s.FontWeight(560), s.TextColor(k.Color("text-primary")), s.SingleLine(true), s.Ellipsis("…")).Tooltip(task.Title)
			})
			if task.TimeText != "" {
				ui.Text(task.TimeText).Key("time").Style(s.FontSize(10.5), s.FontFeatures("tnum"), s.TextColor(k.Color("text-tertiary")), s.SingleLine(true), s.NoShrink(true))
			}
		})
		if task.SummaryHighlight != "" {
			hlCol := k.Color("text-tertiary")
			hlWeight := s.Weight(400)
			if task.SummaryHighlightTone == StatusWarning || task.SummaryHighlightTone == StatusCritical {
				hlCol = k.transferAmberText()
				hlWeight = 500
			}
			ui.Row().Key("sub-row").Style(s.MinWidth(0), s.Align(s.Center)).Children(func() {
				if task.SummaryPrefix != "" {
					ui.Text(task.SummaryPrefix).Key("pre").Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(k.Color("text-secondary")), s.SingleLine(true), s.NoShrink(true))
				}
				ui.Text(task.SummaryHighlight).Key("hl").Style(s.FontSize(11), s.FontWeight(hlWeight), s.FontFeatures("tnum"), s.TextColor(hlCol), s.SingleLine(true), s.Ellipsis("…"))
			})
		} else if task.Subtitle != "" {
			ui.Text(task.Subtitle).Key("sub").Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(k.Color("text-secondary")), s.SingleLine(true), s.Ellipsis("…"))
		}
	})
}

func (k Kit) transferRecentActions(task TransferTaskItem, p TransferCenterProps, hasTargets bool, isExpanded func() bool, toggle func()) {
	ui.Row().Key("acts").Style(s.Gap(3), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		if task.CanRetry && p.OnRetryTask != nil {
			k.transferRetryAction(task.RetryLabel, func() {
				p.OnRetryTask(task.ID)
			})
		}
		if hasTargets {
			expandLabel := task.ExpandLabel
			if expandLabel == "" {
				expandLabel = "Toggle details"
			}
			chevBtn := ui.ButtonBase().Key("chev").Label(expandLabel).
				Style(s.Width(18), s.Height(18), s.Radius(4), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true))
			chevBtn.Children(func() {
				ui.DynamicOn(isExpanded, func(open bool) {
					ic := IconChevronRight
					col := k.Color("text-tertiary")
					if open {
						ic = IconChevronDown
						col = k.Color("text-secondary")
					}
					k.Icon(ic, 12).Style(s.TextColor(col))
				})
			})
			chevBtn.OnClick(toggle)
		}
		if task.CanRemove && p.OnRemoveTask != nil {
			k.transferHoverDismissAction(task.RemoveLabel, isExpanded, func() {
				p.OnRemoveTask(task.ID)
			})
		}
	})
}

func (k Kit) transferRecentDetails(task TransferTaskItem, p TransferCenterProps) {
	pose := s.Of(s.Opacity(0), s.Y(-4))
	ui.Column().Key("details").Style(s.Padding(2, 10, 9, 45), s.Gap(5),
		s.Enter(pose), s.Exit(pose),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 190 * time.Millisecond, Ease: snappyFadeEase}, Opacity: true, Pose: true})).
		Children(func() {
			for _, tg := range task.Targets {
				k.transferDetailDeviceRow(task.ID, tg, p)
			}
		})
}

func (k Kit) transferDetailDeviceRow(taskID string, tg TransferTargetRow, p TransferCenterProps) {
	dotCol := k.Color("text-tertiary")
	stCol := k.Color("text-tertiary")
	switch tg.Tone {
	case StatusPositive:
		dotCol = k.transferOkDot()
		stCol = k.transferOkText()
	case StatusWarning, StatusCritical:
		dotCol = k.transferAmberDot()
		stCol = k.transferAmberText()
	case StatusInfo:
		dotCol = k.Color("accent-500")
		stCol = k.Color("text-secondary")
	}

	nameCol := k.Color("text-primary")
	nameWeight := s.Weight(500)
	if tg.Muted || tg.Tone == StatusPositive || tg.Tone == StatusNeutral {
		nameCol = k.Color("text-secondary")
		nameWeight = 400
	}

	statusText := tg.Status
	if tg.Reason != "" {
		statusText = tg.Reason
	}

	ui.Row().Key(tg.ID).Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8), s.MinHeight(20)).Children(func() {
		ui.Row().Key("left").Style(s.Grow(1), s.MinWidth(0), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Box().Key("dot").Style(s.Width(5.5), s.Height(5.5), s.Radius(2.75), s.NoShrink(true), s.Background(dotCol)).AccessHidden(true)
			ui.Text(tg.Name).Key("name").Style(s.FontSize(11), s.FontWeight(nameWeight), s.TextColor(nameCol), s.SingleLine(true), s.Ellipsis("…")).Tooltip(tg.Name)
		})
		ui.Row().Key("right").Style(s.Gap(7), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			if statusText != "" {
				ui.Text(statusText).Key("st").Style(s.FontSize(10.5), s.FontFeatures("tnum"), s.TextColor(stCol), s.SingleLine(true), s.NoShrink(true))
			}
			if tg.RetryTarget != "" && p.OnRetryTarget != nil {
				lbl := tg.RetryLabel
				if lbl == "" {
					lbl = "Retry"
				}
				fg := k.Color("accent-600")
				if k.Dark {
					fg = k.Color("accent-400")
				}
				btn := ui.ButtonBase().Key("retry-target").Label(lbl).
					Style(s.Padding(1.5, 5), s.Radius(4), s.Align(s.Center), s.Justify(s.Center),
						s.Hover(s.Background(k.transferSendTint())))
				snappyPressScale(btn)
				btn.Children(func() {
					ui.Text(lbl).Key("t").Style(s.FontSize(10.5), s.FontWeight(560), s.TextColor(fg), s.SingleLine(true))
				})
				targetID := tg.RetryTarget
				btn.OnClick(func() { p.OnRetryTarget(taskID, targetID) })
			}
		})
	})
}

func (k Kit) transferHoverDismissAction(label string, isExpanded func() bool, onClick func()) {
	if label == "" {
		label = "Remove"
	}
	btn := ui.ButtonBase().Key("remove").Label(label).Tooltip(label).
		Style(s.Width(24), s.Height(24), s.Radius(6), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
			s.Hover(s.Background(k.Color("background-tertiary-default"))),
			s.Dynamic(func() s.Attr {
				if isExpanded() {
					return s.Opacity(1)
				}
				return s.Of(s.Opacity(0), s.GroupHover(s.Opacity(1)))
			}),
			ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 140 * time.Millisecond, Ease: ui.EaseOut}, Opacity: true}))
	btn.Children(func() {
		k.Icon(IconDismiss, 11).Style(s.TextColor(k.Color("foreground-icon-secondary")), s.GroupHover(s.TextColor(k.Color("foreground-icon-primary"))))
	})
	btn.OnClick(onClick)
}

func (k Kit) transferIconAction(label, fallback string, icon IconName, iconSize float32, danger bool, onClick func()) {
	if label == "" {
		label = fallback
	}
	btn := ui.ButtonBase().Style(s.Width(24), s.Height(24), s.Radius(6), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Label(label).Tooltip(label)
	hoverBg, hoverFg := k.Color("background-secondary-hover"), k.Color("foreground-icon-primary")
	if danger {
		hoverBg, hoverFg = k.Color("notification-error-background"), k.Color("foreground-icon-error")
	}
	btn.Style(s.Hover(s.Background(hoverBg)))
	snappyPressScale(btn)
	btn.Children(func() {
		k.Icon(icon, iconSize).Style(s.TextColor(k.Color("foreground-icon-secondary")), s.GroupHover(s.TextColor(hoverFg)))
	})
	btn.OnClick(onClick)
}

func (k Kit) transferRetryAction(label string, onClick func()) {
	if label == "" {
		label = "Retry"
	}
	hoverFg := k.Color("accent-600")
	if k.Dark {
		hoverFg = k.Color("accent-400")
	}
	btn := ui.ButtonBase().Style(s.Height(22), s.Padding(0, 8.5), s.Radius(6), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Background(k.Color("background-popover")), s.BorderWidth(1), s.BorderColor(k.Color("border-button-default")),
		s.Hover(s.Background(k.transferSendTint()), s.BorderColor(k.Color("accent-500")))).Label(label)
	snappyPressScale(btn)
	btn.Children(func() {
		ui.Text(label).Key("t").Style(s.FontSize(11), s.FontWeight(520), s.TextColor(k.Color("text-primary")), s.GroupHover(s.TextColor(hoverFg)), s.SingleLine(true))
	})
	btn.OnClick(onClick)
}

func transferKindIcon(kind TransferTaskKind) IconName {
	switch kind {
	case TransferKindFolder:
		return IconFolder
	case TransferKindImage:
		return IconImage
	case TransferKindText:
		return IconText
	default:
		return IconFile
	}
}

func (k Kit) transferProgressBar(height float32, pct float64, indeterminate bool, fill s.Color) {
	track := k.Color("separator-border")
	rad := height / 2
	ui.Box().Style(s.Height(height), s.Radius(rad), s.Background(track), s.Overflow(s.Clip)).AccessHidden(true).
		Draw(func(pt *ui.Painter, r ui.Rect) {
			if r.W <= 0 || r.H <= 0 {
				return
			}
			reduce := pt.Preferences().ReduceMotion
			if indeterminate {
				if reduce {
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
			if w <= 0 {
				return
			}
			barRect := ui.Rect{X: r.X, Y: r.Y, W: w, H: r.H}
			pt.Fill(barRect, fill, rad)
			if !reduce && pct > 0 && pct < 100 {
				const shimmerPeriod = 1550 * time.Millisecond
				ph := float32(pt.Now().UnixNano()%shimmerPeriod.Nanoseconds()) / float32(shimmerPeriod.Nanoseconds())
				shimW := float32(math.Max(18, float64(w)*0.34))
				sx := r.X - shimW + (w+shimW)*ph
				pt.Clip(barRect, rad, func() {
					pt.Fill(ui.Rect{X: sx, Y: r.Y, W: shimW, H: r.H}, s.RGBA(255, 255, 255, 0.36), rad)
				})
				pt.AnimationFrame()
			}
		})
}

func (k Kit) transferPopoverFooter(p TransferCenterProps) {
	showCancelAll := p.ActiveCount > 1 && p.CancelAllLabel != "" && p.OnCancelAll != nil
	showHint := p.ActiveCount == 0 && p.FooterHint != ""
	if !showCancelAll && !showHint {
		return
	}
	ui.Row().Style(s.Padding(8, 14), s.Gap(10), s.Align(s.Center), s.Justify(s.SpaceBetween), s.NoShrink(true),
		s.Background(k.Color("background-secondary-default")),
		s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: k.Color("separator-border"), Inset: true})).Children(func() {
		if showCancelAll {
			leftText := p.FooterLeft
			if leftText == "" {
				leftText = strconv.Itoa(p.ActiveCount)
			}
			ui.Text(leftText).Key("left").Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(k.Color("text-tertiary")), s.SingleLine(true))
			btn := ui.ButtonBase().Key("cancel-all").Style(s.Height(22), s.Padding(0, 7), s.Radius(6), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
				s.Hover(s.Background(k.Color("background-secondary-hover")))).Label(p.CancelAllLabel)
			btn.Children(func() {
				ui.Text(p.CancelAllLabel).Key("t").Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(k.Color("text-secondary")), s.GroupHover(s.TextColor(k.Color("text-primary"))), s.SingleLine(true))
			})
			btn.OnClick(p.OnCancelAll)
			return
		}
		ui.Text(p.FooterHint).Key("hint").Style(s.FontSize(11), s.TextColor(k.Color("text-tertiary")), s.SingleLine(true), s.Ellipsis("…"))
	})
}
