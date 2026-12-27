package desktopkit

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/keycap"
)

type ActionBarProps struct {
	// Hint is an optional display-only hint when used inline.
	Hint string
	// Floating overlays the centered pill dock above the parent pane's bottom edge.
	Floating bool
}

func (k Kit) dockSurface(e ui.Element, radius float32) {
	e.Style(style.Background(k.Color("dock-background"))).
		Style(style.BorderWidth(1), style.BorderColor(k.Color("dock-border"))).
		Style(style.Radius(radius))
}

func (k Kit) ActionBar(p ActionBarProps, body func()) ui.Element {
	wrap := ui.Column().Style(style.Align(style.Center), style.Gap(8), style.NoShrink(true))
	if p.Floating {
		wrap.Style(style.Position(style.Absolute)).Style(style.Left(0)).Style(style.Right(0)).Style(style.Bottom(16)).Style(style.Padding(0, 8)).Style(style.ZIndex(2)).PassThrough(true)
	}
	wrap.Children(func() {
		dock := ui.Row().Key("dock").Style(style.Padding(4), style.Gap(4), style.Align(style.Center), style.NoShrink(true))
		k.dockSurface(dock, 20)
		dock.Children(func() {
			if body != nil {
				body()
			}
			if !p.Floating && p.Hint != "" {
				k.native().Text(p.Hint, "caption-1-regular").Style(style.TextColor(k.Color("text-secondary"))).
					Style(style.Padding(0, 8, 0, 4)).Label(p.Hint).Style(style.SingleLine(true))
			}
		})
	})
	return wrap
}

// ActionDockPrimary draws the primary capsule button inside a floating ActionBar dock.
func (k Kit) ActionDockPrimary(label string, icon IconName, shortcut string) ui.Element {
	b := ui.ButtonBase().Label(label).Style(style.Height(32), style.Padding(0, 13), style.Radius(16), style.Gap(6), style.Justify(style.Center), style.Align(style.Center), style.NoShrink(true)).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2)
	b.Style(dockGradient(k.Color("accent-500"), k.Color("accent-600")),
		style.Hover(dockGradient(k.Color("accent-400"), k.Color("accent-500"))),
		style.Pressed(dockGradient(k.Color("accent-600"), k.Color("accent-700"))))
	snappyPressScale(b)
	ink := k.Color("text-on-accent")
	b.Children(func() {
		if icon != "" {
			k.Icon(icon, 15).Style(style.TextColor(ink), style.NoShrink(true))
		}
		k.native().Text(label, "body-2-medium").Style(style.TextColor(ink)).Style(style.SingleLine(true))
		if shortcut != "" {
			k.native().Text(shortcut, "caption-2-medium").Style(style.TextColor(ink.Alpha(.74))).Style(style.SingleLine(true))
		}
	})
	return b
}

// ActionDockSeparator draws a hairline vertical divider between actions inside the floating dock.
func (k Kit) ActionDockSeparator() ui.Element {
	col := k.Color("separator-border-strong")
	if !k.Dark {
		col = k.Color("border-button-hover")
	}
	return ui.Box().Style(style.Width(1), style.Height(16), style.Margin(0, 2), style.NoShrink(true), style.Background(col))
}

// ActionDockMenu draws a quiet, borderless capsule menu trigger inside the floating dock.
func (k Kit) ActionDockMenu(p MenuProps) ui.Element {
	open := p.Open
	if open == nil {
		open = ui.NewSignal(false)
	}
	m := ui.MenuBase(open)
	trigger := m.Trigger.Label(p.Label).
		Style(style.Height(32), style.Padding(0, 12), style.Radius(16), style.Gap(6),
			style.Justify(style.Center), style.Align(style.Center), style.Shrink(0),
			style.Background(func() style.Color {
				if open.Get() {
					return k.Color("background-tertiary-default")
				}
				return style.Transparent
			}), style.Hover(style.Background(k.navHoverFill())),
			style.Pressed(style.Background(k.Color("background-tertiary-default")))).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2)
	ink := k.Color("text-primary")
	trigger.Children(func() {
		if p.Icon != "" {
			k.Icon(p.Icon, 15).Style(style.TextColor(ink), style.NoShrink(true))
		}
		k.native().Text(p.Label, "body-2-medium").Style(style.TextColor(ink), style.SingleLine(true))
	})
	k.menuPopup(m, p.Items, p.ReadItems, p.OnChoose)
	return trigger
}

func dockGradient(from, to style.Color) style.Attr {
	return ui.GradientFill(ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
		{Color: from, At: 0}, {Color: to, At: 1},
	}})
}

// ActionDockTarget describes a remote peer offered in the morphing send picker.
type ActionDockTarget struct {
	ID       string
	Name     string
	Online   bool
	LinkTag  string // optional short connection hint, e.g. "P2P" / "中转"
	Disabled bool
}

// ActionDockTransfer describes live inline transfer state rendered inside the dock.
type ActionDockTransfer struct {
	Active      bool
	Label       string   // e.g. "发往 iPhone" / "正在传输…"
	Percent     *float64 // nil for indeterminate
	CanCancel   bool
	CancelLabel string
	SentLabel   string // non-empty shows brief confirmation capsule
	FailedLabel string // non-empty shows error + retry capsule
	RetryLabel  string
	FailedSeq   int // increment to trigger dampened horizontal error shake
}

// ActionDockProps configures the Proposal A2 adaptive morphing floating dock.
type ActionDockProps struct {
	Floating bool
	OnAction func(ActionDockResult)

	// Primary copy button (fixed width to avoid jitter between Copy and Copied).
	CopyLabel    string
	CopiedLabel  string
	CopyShortcut string
	Copied       bool
	ReadCopied   func() bool // optional retained source for Copied

	// Send well & adaptive 1D/2D morphing device picker.
	SendMenuLabel string // accessible label on the picker trigger, e.g. "发送到…"
	QuickSendPref string // prefix for 1-click quick send, e.g. "发给 "
	AllLabel      string // label for broadcast option, e.g. "所有设备"
	SearchHint    string // placeholder when >= 4 devices open 2D sheet
	OnlineGroup   string // section label for online peers in 2D sheet
	OfflineGroup  string // section label for offline peers in 2D sheet
	RecentBadge   string // subtle badge for last-sent device
	CloseLabel    string // accessible label for closing picker
	LastTargetID  string
	Targets       []ActionDockTarget
	SendDisabled  bool             // disables submission while keeping the device picker available
	PickerOpen    *ui.Signal[bool] // optional caller-owned open state

	// Compact icon actions on the right of the A2 dock.
	ShowPin     bool
	Pinned      bool
	ReadPinned  func() bool // optional retained source for Pinned
	PinLabel    string
	UnpinLabel  string
	PinDisabled bool

	MoreLabel    string
	MoreIcon     IconName
	MoreItems    []MenuEntry
	MoreDisabled bool

	// Live transfer state (overrides idle/picker with inline morphing progress).
	Transfer     ActionDockTransfer
	ReadTransfer func() ActionDockTransfer
}

// ActionDockResult reports one user action.
type ActionDockResult struct {
	Copied       bool
	SendTargetID string
	PinToggled   bool
	MoreCommand  string
	Canceled     bool
	Retried      bool
	DismissedErr bool
}

type actionDockState struct {
	moreOpen    *ui.Signal[bool]
	search      *ui.Signal[string]
	activeIndex *ui.Signal[int]
}

const (
	actionDockPillHeight  float32 = 44
	actionDockPillRadius  float32 = 22
	actionDockTrayGap     float32 = 8
	actionDockSheetWidth  float32 = 368
	actionDockSheetRadius float32 = 18
	actionDockInlineLimit         = 3
)

// ActionDock renders the BoardUI A2 Accent Glass floating command pill and its
// upward-unfolding device picker tray. Keeping the bottom 44 DIP dock anchored
// ensures the expand trigger transforms in-place into the close toggle at the
// exact same coordinate so rapid double-clicks never accidentally hit "All devices".
func (k Kit) ActionDock(p ActionDockProps) ui.Element {
	open := p.PickerOpen
	if open == nil {
		open = ui.NewSignal(false)
	}
	st := actionDockState{moreOpen: ui.NewSignal(false), search: ui.NewSignal(""), activeIndex: ui.NewSignal(0)}
	action := p.OnAction
	if action == nil {
		action = func(ActionDockResult) {}
	}
	transfer := p.ReadTransfer
	if transfer == nil {
		transfer = func() ActionDockTransfer { return p.Transfer }
	}
	dockPhase := func() string {
		state := transfer()
		switch {
		case state.Active:
			return "sending"
		case state.FailedLabel != "":
			return "failed"
		case state.SentLabel != "":
			return "sent"
		default:
			return "idle"
		}
	}
	pickerVisible := func() bool { return dockPhase() == "idle" && open.Get() }
	filtered := func() []ActionDockTarget { return filterDockTargets(p.Targets, p.LastTargetID, st.search.Get()) }
	send := func(id string) {
		open.Set(false)
		action(ActionDockResult{SendTargetID: id})
	}
	ui.Watch(dockPhase, func(next, _ string) {
		if next != "idle" {
			open.Set(false)
			st.moreOpen.Set(false)
		}
	})
	ui.Watch(open.Get, func(isOpen, _ bool) {
		if isOpen {
			st.moreOpen.Set(false)
			st.search.Set("")
			st.activeIndex.Set(0)
		}
	})
	ui.Watch(st.moreOpen.Get, func(isOpen, _ bool) {
		if isOpen {
			open.Set(false)
		}
	})

	wrap := ui.Column().Style(style.Align(style.Center), style.Gap(actionDockTrayGap), style.NoShrink(true))
	if p.Floating {
		// Pin Top(0)..Bottom(16) so wrap's height and origin never shift when
		// the picker tray mounts or unmounts; exiting trays stay anchored above
		// the dock instead of shifting down with a shrinking wrapper.
		wrap.Style(
			style.Position(style.Absolute),
			style.Top(0),
			style.Left(0),
			style.Right(0),
			style.Bottom(16),
			style.Padding(0, 8),
			style.Justify(style.End),
			style.ZIndex(2),
		).PassThrough(true)
	}
	width := wrap.Size()
	sheetWidth := func() float32 {
		w := width.Get().Width
		if w <= 0 {
			return actionDockSheetWidth
		}
		return min(actionDockSheetWidth, max(260, w-24))
	}
	renderTray := func() {
		ui.Show(pickerVisible, func() {
			k.renderDockPickerTray(sheetWidth, p, &st, open, filtered, send)
		})
	}
	wrap.Children(func() {
		if p.Floating {
			// Dedicated full-height anchor above the 44 DIP dock: Top(0) never
			// moves when the tray enters or exits, keeping exit motion rock-solid.
			ui.Column().Key("picker-tray-anchor").Style(
				style.Position(style.Absolute),
				style.Top(0),
				style.Left(0),
				style.Right(0),
				style.Bottom(actionDockPillHeight+actionDockTrayGap),
				style.Padding(0, 8),
				style.Justify(style.End),
				style.Align(style.Center),
				style.ZIndex(2),
			).PassThrough(true).Children(renderTray)
		} else {
			renderTray()
		}

		host := ui.Box().Key("dock-host").Role(ui.RoleToolbar).Style(
			style.Height(actionDockPillHeight),
			style.MaxWidth(style.Percent(100)),
			style.MinWidth(0),
			style.NoShrink(true),
			style.Overflow(style.Clip),
		)
		k.dockSurface(host, actionDockPillRadius)
		host.Style(
			ui.Animate(&ui.Transition{Animation: SnappySpring, Width: true}),
			style.BorderColor(func() style.Color {
				switch dockPhase() {
				case "sent":
					return k.Color("notification-success-foreground").Alpha(.42)
				case "failed":
					return k.Color("border-error-default").Alpha(.55)
				default:
					return k.Color("dock-border")
				}
			}),
			ui.LivePose(ui.AnimatedPose{X: snappyErrorShake(func() int { return transfer().FailedSeq })}),
		)
		host.Children(func() {
			ui.DynamicOn(dockPhase, func(active string) {
				layer := ui.Box().Key("layer-"+active).Style(style.MaxWidth(style.Percent(100)),
					style.MinWidth(0), style.ZIndex(1), snappyMorphTransition())
				layer.Children(func() { k.renderDockPhase(active, transfer, action, open, p, &st) })
			})
		})
	})
	return wrap
}

func (k Kit) renderDockPhase(active string, transfer func() ActionDockTransfer, action func(ActionDockResult), open *ui.Signal[bool], p ActionDockProps, st *actionDockState) {
	switch active {
	case "sending":
		ui.Dynamic(func() { k.renderDockSending(transfer(), action) })
	case "sent":
		ui.Dynamic(func() { k.renderDockSent(transfer()) })
	case "failed":
		ui.Dynamic(func() { k.renderDockFailed(transfer(), action) })
	default:
		k.renderDockIdle(p, st, open, action)
	}
}

func (k Kit) renderDockPickerTray(sheetWidth func() float32, p ActionDockProps, st *actionDockState, open *ui.Signal[bool], filtered func() []ActionDockTarget, send func(string)) {
	ui.Shortcut(0, ui.KeyEscape, func() { open.Set(false) })
	for i, key := range []ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5, ui.Key6} {
		ui.Shortcut(0, key, func() {
			targets := filtered()
			if !p.SendDisabled && st.search.Peek() == "" && i < len(targets) && !targets[i].Disabled {
				send(targets[i].ID)
			}
		})
	}
	if len(p.Targets) > actionDockInlineLimit {
		k.renderDockSheetPicker(sheetWidth, p, st, open, filtered, send)
	} else {
		k.renderDockInlinePicker(p, filtered(), send)
	}
}

func (k Kit) renderDockIdle(p ActionDockProps, st *actionDockState, pickerOpen *ui.Signal[bool], action func(ActionDockResult)) ui.Element {
	row := ui.Row().Key("idle-row").Style(style.Height(actionDockPillHeight), style.MaxWidth(style.Percent(100)), style.MinWidth(0), style.Padding(5, 5), style.Gap(4), style.Align(style.Center), style.NoShrink(true))
	row.Children(func() {
		// 1. Primary Accent Copy Button (fixed min-width to prevent Copy <-> Copied jitter).
		copyLabel := p.CopyLabel
		if copyLabel == "" {
			copyLabel = "复制"
		}
		copiedLabel := p.CopiedLabel
		if copiedLabel == "" {
			copiedLabel = "已复制"
		}
		copyBtn := ui.ButtonBase().Key("copy").Label(copyLabel).Style(style.Height(32), style.MinWidth(90), style.Padding(0, 11), style.Radius(16), style.Gap(5), style.Justify(style.Center), style.Align(style.Center), style.NoShrink(true)).
			FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2)
		copiedPaint := style.Background(k.Color("notification-success-foreground"))
		copyPaint := style.Of(dockGradient(k.Color("gradient-button-primary-default-from"), k.Color("gradient-button-primary-default-to")),
			style.Hover(dockGradient(k.Color("gradient-button-primary-hover-from"), k.Color("gradient-button-primary-hover-to"))),
			style.Pressed(dockGradient(k.Color("gradient-button-primary-active-from"), k.Color("gradient-button-primary-active-to"))))
		paint := func(copied bool) style.Attr {
			if copied {
				return copiedPaint
			}
			return copyPaint
		}
		if p.ReadCopied == nil {
			copyBtn.Style(paint(p.Copied))
		} else {
			copyBtn.Style(style.Dynamic(func() style.Attr { return paint(p.ReadCopied()) }))
		}
		snappyPressScale(copyBtn)
		copyBtn.Children(func() { k.renderDockCopyContent(copiedLabel, copyLabel, p) })
		copyBtn.OnClick(func() {
			action(ActionDockResult{Copied: true})
		})

		// 2. Secondary Send Well (A2 recessed frosted pill: Quick-Send + Picker Toggle).
		k.renderDockSendWell(p, pickerOpen, action)

		// 3. Compact Pin button.
		k.renderDockPinButton(p, action)

		// 4. Compact Plugin Actions / More menu.
		k.renderDockMoreButton(p, st, action)
	})
	return row
}

func (k Kit) renderDockSendWell(p ActionDockProps, pickerOpen *ui.Signal[bool], action func(ActionDockResult)) {
	sendMenuLabel := p.SendMenuLabel
	if sendMenuLabel == "" {
		sendMenuLabel = "发送到…"
	}
	closeLbl := p.CloseLabel
	if closeLbl == "" {
		closeLbl = "关闭"
	}
	quickTarget := pickQuickTarget(p.Targets, p.LastTargetID)
	wellBg := k.Color("background-secondary-default")
	wellHover := k.Color("background-tertiary-default")
	if k.Dark {
		wellBg = k.Color("background-primary-default").Alpha(.72)
		wellHover = k.navHoverFill()
	}
	well := ui.Row().Key("send-well").Style(
		style.Height(32), style.Padding(2), style.Gap(1), style.Radius(16),
		style.Align(style.Center), style.Shrink(1), style.MinWidth(0),
		style.Background(wellBg), style.BorderWidth(1),
		style.BorderColor(func() style.Color {
			if pickerOpen.Get() {
				return k.Color("accent-500").Alpha(.35)
			}
			return k.Color("separator-border")
		}),
	)
	well.Children(func() {
		if quickTarget == nil {
			// No remote targets yet: single disabled/empty trigger.
			trig := ui.ButtonBase().Key("send-picker").Role(ui.RoleMenuButton).Label(sendMenuLabel).
				Disabled(len(p.Targets) == 0).
				Style(style.Height(28), style.Padding(0, 10), style.Radius(14), style.Gap(6), style.Align(style.Center), style.Shrink(1), style.MinWidth(0)).
				FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(1)
			trig.Style(style.Hover(style.Background(k.navHoverFill())))
			trig.Children(func() {
				k.Icon(IconSend, 14).Style(style.TextColor(k.ControlInk()), style.NoShrink(true))
				k.native().Text(sendMenuLabel, "body-2-medium").Style(style.TextColor(k.ControlInk())).Style(style.SingleLine(true)).Style(style.Shrink(1)).Style(style.MinWidth(0))
			})
			trig.OnClick(func() { pickerOpen.Set(!pickerOpen.Peek()) })
			return
		}

		qBtn := ui.ButtonBase().Key("quick-send").
			Label(p.QuickSendPref+quickTarget.Name).
			Disabled(p.SendDisabled || quickTarget.Disabled).
			Style(style.Height(28), style.Padding(0, 9), style.Radius(14), style.Gap(6), style.Align(style.Center), style.Shrink(1), style.MinWidth(0)).
			FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(1)
		qBtn.Style(style.Hover(style.Background(wellHover)), style.Pressed(style.Background(k.Color("background-tertiary-hover"))))
		qBtn.Children(func() {
			k.statusDot(quickTarget.Online)
			short := truncateDockName(quickTarget.Name, 10)
			k.native().Text(p.QuickSendPref+short, "body-2-medium").
				Style(style.TextColor(k.Color("text-primary"))).Style(style.SingleLine(true)).Style(style.Shrink(1)).Style(style.MinWidth(0))
		})
		qBtn.OnClick(func() {
			pickerOpen.Set(false)
			action(ActionDockResult{SendTargetID: quickTarget.ID})
		})

		k.renderDockPickerToggle(p, pickerOpen, sendMenuLabel, closeLbl, wellHover)
	})
}

func (k Kit) renderDockPickerToggle(p ActionDockProps, pickerOpen *ui.Signal[bool], sendMenuLabel, closeLbl string, wellHover style.Color) {
	// Picker expand/close toggle: stays at the exact same coordinate so
	// clicking again closes the picker instead of hitting "All devices".
	chev := ui.ButtonBase().Key("send-picker").Role(ui.RoleMenuButton).
		Label(func() string {
			if pickerOpen.Get() {
				return closeLbl
			}
			return sendMenuLabel
		}).
		Style(style.Height(28), style.Padding(0, 7), style.Radius(14), style.Gap(3), style.Justify(style.Center), style.Align(style.Center), style.NoShrink(true)).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(1)
	chevOpenStyle := style.Of(
		style.Background(k.Color("status-blue-background")),
		style.Hover(style.Background(k.Color("accent-500").Alpha(.24))),
		style.Pressed(style.Background(k.Color("accent-500").Alpha(.30))),
	)
	chevIdleStyle := style.Of(
		style.Background(style.Transparent),
		style.Hover(style.Background(wellHover)),
		style.Pressed(style.Background(k.Color("background-tertiary-hover"))),
	)
	chev.Style(style.Dynamic(func() style.Attr {
		if pickerOpen.Get() {
			return chevOpenStyle
		}
		return chevIdleStyle
	}))
	chev.Children(func() {
		ink := func() style.Color {
			if pickerOpen.Get() {
				return k.Color("status-blue-text")
			}
			return k.ControlInk()
		}
		if len(p.Targets) > actionDockInlineLimit {
			k.native().Text(strconv.Itoa(len(p.Targets)), "caption-2-medium").
				Style(style.TextColor(ink)).Style(style.SingleLine(true))
		}
		ui.Show(pickerOpen.Get, func() {
			k.Icon(IconDismiss, 13).Style(style.TextColor(ink), style.NoShrink(true))
		}, func() {
			k.Icon(IconChevronDown, 13).Style(style.TextColor(ink), style.NoShrink(true))
		})
	})
	chev.OnClick(func() {
		pickerOpen.Set(!pickerOpen.Peek())
	})
}

func (k Kit) renderDockCopyContent(copiedLabel, copyLabel string, p ActionDockProps) {
	renderCopied := func() {
		ink := k.Color("text-on-accent")
		if k.Dark {
			ink = k.Color("background-full")
		}
		k.Icon(IconCheck, 14).Style(style.TextColor(ink), style.NoShrink(true))
		k.native().Text(copiedLabel, "body-2-medium").Style(style.TextColor(ink), style.SingleLine(true))
	}
	renderCopy := func() {
		ink := k.Color("text-on-accent")
		k.Icon(IconCopy, 14).Style(style.TextColor(ink), style.NoShrink(true))
		k.native().Text(copyLabel, "body-2-medium").Style(style.TextColor(ink), style.SingleLine(true))
		if p.CopyShortcut != "" {
			if keycap.Mac {
				ui.Text(keycap.Compact(p.CopyShortcut)).Style(style.FontSize(12), style.TextColor(ink.Alpha(.88)), style.SingleLine(true))
			} else {
				ui.Box().Key("kbd").Style(style.Padding(1, 5), style.Radius(5), style.Background(ink.Alpha(.18)), style.NoShrink(true)).Children(func() {
					k.native().Text(p.CopyShortcut, "caption-2-medium").Style(style.TextColor(ink.Alpha(.90)), style.SingleLine(true))
				})
			}
		}
	}
	if p.ReadCopied != nil {
		ui.Show(p.ReadCopied, renderCopied, renderCopy)
	} else {
		ui.Show(p.Copied, renderCopied, renderCopy)
	}
}

func (k Kit) renderDockPinButton(p ActionDockProps, action func(ActionDockResult)) {
	if !p.ShowPin {
		return
	}
	pinLabel := func() string {
		pinned := p.Pinned
		if p.ReadPinned != nil {
			pinned = p.ReadPinned()
		}
		if pinned && p.UnpinLabel != "" {
			return p.UnpinLabel
		}
		return p.PinLabel
	}
	pinBtn := ui.ButtonBase().Key("pin").Label(pinLabel).Disabled(p.PinDisabled).
		Style(style.Width(32), style.Height(32), style.Radius(16), style.Justify(style.Center), style.Align(style.Center), style.NoShrink(true)).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2)
	pinStyle := func(pinned bool) style.Attr {
		if pinned {
			return style.Background(k.Color("status-orange-background"))
		}
		return style.Of(style.Hover(style.Background(k.navHoverFill())),
			style.Pressed(style.Background(k.Color("background-tertiary-default"))))
	}
	if p.ReadPinned != nil {
		pinBtn.Style(style.Dynamic(func() style.Attr { return pinStyle(p.ReadPinned()) }))
	} else {
		pinBtn.Style(pinStyle(p.Pinned))
	}
	snappyPressScale(pinBtn)
	pinBtn.Children(func() {
		icon := k.Icon(IconPin, 14).Style(style.NoShrink(true))
		ink := func(pinned bool) style.Color {
			if pinned {
				return k.Color("status-orange-text")
			}
			return k.Color("text-secondary")
		}
		if p.ReadPinned != nil {
			icon.Style(style.TextColor(func() style.Color { return ink(p.ReadPinned()) }))
		} else {
			icon.Style(style.TextColor(ink(p.Pinned)))
		}
	})
	pinBtn.OnClick(func() {
		action(ActionDockResult{PinToggled: true})
	})
}

func (k Kit) renderDockMoreButton(p ActionDockProps, st *actionDockState, action func(ActionDockResult)) {
	if len(p.MoreItems) > 0 {
		moreIcon := p.MoreIcon
		if moreIcon == "" {
			moreIcon = IconMore
		}
		m := ui.MenuBase(st.moreOpen)
		m.Trigger.Key("more")
		m.Trigger.Label(p.MoreLabel).Disabled(p.MoreDisabled).
			Style(style.Width(32), style.Height(32)).Style(style.Radius(16)).Style(style.Justify(style.Center)).Style(style.Align(style.Center)).Style(style.Shrink(0)).
			FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2)
		m.Trigger.Style(style.Hover(style.Background(k.navHoverFill())),
			style.Background(func() style.Color {
				if st.moreOpen.Get() {
					return k.Color("status-blue-background")
				}
				return style.Transparent
			}))
		m.Trigger.Children(func() {
			k.Icon(moreIcon, 14).Style(style.NoShrink(true), style.TextColor(func() style.Color {
				if st.moreOpen.Get() {
					return k.Color("status-blue-text")
				}
				return k.ControlInk()
			}))
		})
		k.menuPopup(m, p.MoreItems, nil, func(id string) { action(ActionDockResult{MoreCommand: id}) })
	}
}

func (k Kit) renderDockInlinePicker(p ActionDockProps, targets []ActionDockTarget, send func(string)) ui.Element {
	row := ui.Row().Key("pick-row").Role(ui.RolePopup).Style(
		style.Height(actionDockPillHeight),
		style.MaxWidth(style.Percent(100)),
		style.MinWidth(0),
		style.Padding(5, 7),
		style.Gap(4),
		style.Align(style.Center),
		style.NoShrink(true),
		style.Overflow(style.Clip),
		snappyPickerTrayTransition(),
	)
	k.dockSurface(row, actionDockPillRadius)
	k.shadowed(row, "dropdown")
	row.Children(func() {
		for _, t := range targets {
			chip := ui.ButtonBase().Key("dev-"+t.ID).Role(ui.RoleOption).Label(t.Name).
				Disabled(p.SendDisabled || t.Disabled).
				Style(style.Height(30), style.Padding(0, 10), style.Radius(15), style.Gap(6), style.Align(style.Center), style.Shrink(1), style.MinWidth(0), style.Background(k.Color("background-tertiary-default")), style.BorderWidth(1), style.BorderColor(k.Color("separator-border"))).
				FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(1)
			chip.Style(style.Hover(style.Background(k.Color("status-blue-background")), style.BorderWidth(1), style.BorderColor(k.Color("accent-500").Alpha(.45))))
			if !t.Online {
				chip.Style(ui.LiveOpacity(.68))
			}
			chip.Children(func() {
				k.statusDot(t.Online)
				k.native().Text(t.Name, "body-2-medium").Style(style.TextColor(k.Color("text-primary")), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
			})
			chip.OnClick(func() {
				send(t.ID)
			})
		}

		allLabel := p.AllLabel
		if allLabel == "" {
			allLabel = "所有设备"
		}
		allBtn := ui.ButtonBase().Key("dev-all").Role(ui.RoleOption).Label(allLabel).
			Disabled(p.SendDisabled || len(targets) == 0).
			Style(style.Height(30), style.Padding(0, 10), style.Radius(15), style.Gap(5), style.Align(style.Center), style.NoShrink(true), style.Background(k.Color("status-blue-background"))).
			FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(1)
		allBtn.Style(style.Hover(style.Background(k.Color("accent-500").Alpha(.24))))
		allBtn.Children(func() {
			k.Icon(IconDevices, 13).Style(style.TextColor(k.Color("status-blue-text")), style.NoShrink(true))
			k.native().Text(allLabel, "body-2-medium").Style(style.TextColor(k.Color("status-blue-text"))).Style(style.SingleLine(true))
		})
		allBtn.OnClick(func() {
			send("all")
		})
	})
	return row
}

func (k Kit) renderDockSheetPicker(sheetW func() float32, p ActionDockProps, st *actionDockState, pickerOpen *ui.Signal[bool], filtered func() []ActionDockTarget, send func(string)) {
	onlineCount, _ := countOnlineOffline(p.Targets)
	sheet := ui.Column().Key("pick-sheet").Role(ui.RolePopup).Style(
		style.Width(sheetW),
		style.NoShrink(true),
		style.Overflow(style.Clip),
		snappyPickerTrayTransition(),
	)
	k.dockSurface(sheet, actionDockSheetRadius)
	k.shadowed(sheet, "dropdown")
	sheet.Children(func() {
		// Search header
		head := ui.Row().Key("head").Style(style.Height(40), style.Padding(0, 10, 0, 12), style.Gap(8), style.Align(style.Center), style.NoShrink(true))
		head.Children(func() { k.renderDockPickerHeader(p, st, filtered, send, pickerOpen, onlineCount) })

		ui.Box().Key("head-sep").Style(style.Height(1), style.Width(style.Fill), style.Background(k.Color("separator-border")), style.NoShrink(true))

		// Scrollable grouped device list
		list := k.Scroll().Style(style.MaxHeight(210), style.Padding(6), style.Gap(2))
		list.Children(func() {
			ui.Dynamic(func() {
				targets := filtered()
				if len(targets) == 0 {
					ui.Box().Key("empty").Style(style.Height(52), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
						k.native().Text("无匹配设备", "caption-1-regular").Style(style.TextColor(k.Color("text-tertiary"))).Style(style.SingleLine(true))
					})
					return
				}
				var onlineList, offlineList []ActionDockTarget
				for _, t := range targets {
					if t.Online {
						onlineList = append(onlineList, t)
					} else {
						offlineList = append(offlineList, t)
					}
				}
				onTitle := p.OnlineGroup
				if onTitle == "" {
					onTitle = "在线设备"
				}
				offTitle := p.OfflineGroup
				if offTitle == "" {
					offTitle = "离线设备"
				}
				k.renderDockTargetGroup(0, p, st, send, "on", onTitle, onlineList)
				k.renderDockTargetGroup(len(onlineList), p, st, send, "off", offTitle, offlineList)
			})
		})

		ui.Box().Key("foot-sep").Style(style.Height(1), style.Width(style.Fill), style.Background(k.Color("separator-border")), style.NoShrink(true))

		// Sticky footer with "All devices" broadcast button (sits well above the bottom dock)
		allLabel := p.AllLabel
		if allLabel == "" {
			allLabel = "所有设备"
		}
		foot := ui.Row().Key("foot").Style(style.Height(42), style.Padding(6), style.Align(style.Center), style.NoShrink(true))
		foot.Children(func() {
			allBtn := ui.ButtonBase().Key("all").Role(ui.RoleOption).Label(allLabel).
				Disabled(p.SendDisabled || len(p.Targets) == 0).
				Style(style.Height(30), style.Padding(0, 10), style.Radius(9), style.Gap(6), style.Width(style.Fill), style.Justify(style.Center), style.Align(style.Center), style.Background(k.Color("status-blue-background")))
			allBtn.Style(style.Hover(style.Background(k.Color("accent-500").Alpha(.24))))
			allBtn.Children(func() {
				k.Icon(IconDevices, 13).Style(style.TextColor(k.Color("status-blue-text")), style.NoShrink(true))
				k.native().Text(allLabel, "body-2-medium").Style(style.TextColor(k.Color("status-blue-text"))).Style(style.SingleLine(true))
			})
			allBtn.OnClick(func() {
				send("all")
			})
		})
	})
}

func (k Kit) renderDockPickerHeader(p ActionDockProps, st *actionDockState, filtered func() []ActionDockTarget, send func(string), pickerOpen *ui.Signal[bool], onlineCount int) {
	k.Icon(IconSearch, 14).Style(style.TextColor(k.Color("text-tertiary")), style.NoShrink(true))
	hint := p.SearchHint
	if hint == "" {
		hint = fmt.Sprintf("搜索 %d 台设备…", len(p.Targets))
	}
	in := ui.TextInputBase(st.search).Placeholder(hint)
	in.Element.Key("search").Label(hint).
		Style(style.Height(28), style.Grow(1), style.MinWidth(0), style.FontSize(12.5), style.TextColor(k.Color("text-primary")))
	in.OnSubmit(func() {
		idx, targets := st.activeIndex.Peek(), filtered()
		if idx >= 0 && idx < len(targets) && !p.SendDisabled && !targets[idx].Disabled {
			send(targets[idx].ID)
		}
	}).
		OnChange(func() { st.activeIndex.Set(0) })
	in.Element.OnShortcut(0, ui.KeyEscape, func() { pickerOpen.Set(false) }).
		OnKey(func(evt ui.KeyEvent) bool {
			n := len(filtered())
			if evt.Mods != 0 || n == 0 || evt.Key != ui.KeyUp && evt.Key != ui.KeyDown {
				return false
			}
			step := 1
			if evt.Key == ui.KeyUp {
				step = -1
			}
			st.activeIndex.Set((st.activeIndex.Peek() + n + step) % n)
			return true
		})
	cnt := ui.Box().Key("cnt").Style(style.Padding(2, 6), style.Radius(9), style.Background(k.Color("background-tertiary-default")), style.NoShrink(true))
	cnt.Children(func() {
		k.native().Text(fmt.Sprintf("%d/%d", onlineCount, len(p.Targets)), "caption-2-medium").
			Style(style.TextColor(k.Color("text-secondary"))).Style(style.SingleLine(true))
	})
}

func (k Kit) renderDockTargetGroup(startIndex int, p ActionDockProps, st *actionDockState, send func(string), key, title string, items []ActionDockTarget) {
	if len(items) == 0 {
		return
	}
	ui.Row().Key("grp-"+key).Style(style.Height(22), style.Padding(0, 8), style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
		k.native().Text(title, "caption-2-medium").Style(style.TextColor(k.Color("text-tertiary"))).Style(style.SingleLine(true))
		k.native().Text(strconv.Itoa(len(items)), "caption-2-regular").Style(style.TextColor(k.Color("text-tertiary"))).Style(style.SingleLine(true))
	})
	for i, t := range items {
		idx := startIndex + i
		itemBtn := ui.ButtonBase().Key("row-"+t.ID).Role(ui.RoleOption).Label(t.Name).
			Disabled(p.SendDisabled || t.Disabled).
			Style(style.Height(32), style.Padding(0, 9), style.Radius(8), style.Gap(8), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Width(style.Fill), style.NoShrink(true))
		itemBtn.Style(style.Background(func() style.Color {
			if idx == st.activeIndex.Get() {
				return k.Color("status-blue-background")
			}
			return style.Transparent
		}), style.Hover(style.Background(k.navHoverFill())))
		if !t.Online {
			itemBtn.Style(ui.LiveOpacity(.68))
		}
		itemBtn.Children(func() {
			ui.Row().Key("l").Style(style.Gap(8), style.Align(style.Center), style.MinWidth(0), style.Grow(1)).Children(func() {
				k.statusDot(t.Online)
				k.native().Text(t.Name, "body-2-medium").
					Style(style.TextColor(k.Color("text-primary"))).Style(style.SingleLine(true))
				if t.ID == p.LastTargetID && p.RecentBadge != "" {
					b := ui.Box().Key("rec").Style(style.Padding(1, 5), style.Radius(4), style.Background(k.Color("status-blue-background")), style.NoShrink(true))
					b.Children(func() {
						k.native().Text(p.RecentBadge, "caption-2-medium").Style(style.TextColor(k.Color("status-blue-text"))).Style(style.SingleLine(true))
					})
				}
			})
			ui.Row().Key("r").Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				if t.LinkTag != "" {
					bgCol, fgCol := k.Color("background-tertiary-default"), k.Color("text-secondary")
					if t.Online {
						bgCol, fgCol = k.Color("notification-success-background"), k.Color("notification-success-foreground")
					}
					tag := ui.Box().Key("tag").Style(style.Padding(1, 6), style.Radius(8), style.Background(bgCol), style.NoShrink(true))
					tag.Children(func() {
						k.native().Text(t.LinkTag, "caption-2-medium").Style(style.TextColor(fgCol)).Style(style.SingleLine(true))
					})
				}
				if idx < 6 {
					k.native().Text(strconv.Itoa(idx+1), "caption-2-regular").
						Style(style.TextColor(k.Color("text-tertiary"))).Style(style.SingleLine(true))
				}
			})
		})
		itemBtn.OnClick(func() {
			send(t.ID)
		})
	}
}

func (k Kit) renderDockSending(tr ActionDockTransfer, action func(ActionDockResult)) ui.Element {
	row := ui.Row().Key("sending-row").Style(style.Height(actionDockPillHeight), style.Padding(5, 10), style.Gap(8), style.Align(style.Center), style.NoShrink(true))
	row.Children(func() {
		k.Icon(IconSend, 14).Style(style.TextColor(k.Color("accent-500")), style.NoShrink(true))
		lbl := tr.Label
		if lbl == "" {
			lbl = "正在发送…"
		}
		k.native().Text(lbl, "body-2-medium").Style(style.TextColor(k.Color("text-primary"))).Style(style.SingleLine(true))

		// Progress track
		trackW := float32(84)
		pct := float64(0)
		if tr.Percent != nil {
			pct = math.Max(0, math.Min(100, *tr.Percent))
		}
		track := ui.Box().Key("track").Style(style.Width(trackW), style.Height(4), style.Radius(2), style.Background(k.Color("separator-border-strong")), style.Overflow(style.Clip), style.NoShrink(true))
		track.Children(func() {
			fillW := trackW * float32(pct/100)
			if tr.Percent == nil {
				fillW = trackW * 0.35
			}
			ui.Box().Key("fill").Style(style.Height(4), style.Width(fillW), style.Radius(2), style.Background(k.Color("accent-500")))
		})
		if tr.Percent != nil {
			k.native().Text(fmt.Sprintf("%.0f%%", pct), "caption-2-medium").
				Style(style.TextColor(k.Color("text-secondary"))).Style(style.SingleLine(true))
		}
		if tr.CanCancel {
			cLbl := tr.CancelLabel
			if cLbl == "" {
				cLbl = "取消"
			}
			cBtn := ui.ButtonBase().Key("cancel").Label(cLbl).Style(style.Height(26), style.Padding(0, 9), style.Radius(13), style.Justify(style.Center), style.Align(style.Center), style.Background(k.Color("background-tertiary-default")), style.NoShrink(true))
			cBtn.Style(style.Hover(style.Background(k.Color("notification-error-background"))))
			cBtn.Children(func() {
				k.native().Text(cLbl, "caption-1-medium").Style(style.TextColor(k.Color("text-secondary"))).Style(style.SingleLine(true))
			})
			cBtn.OnClick(func() {
				action(ActionDockResult{Canceled: true})
			})
		}
	})
	return row
}

func (k Kit) renderDockSent(tr ActionDockTransfer) ui.Element {
	row := ui.Row().Key("sent-row").Style(style.Height(actionDockPillHeight), style.Padding(5, 14), style.Gap(6), style.Align(style.Center), style.NoShrink(true))
	row.Children(func() {
		k.Icon(IconCheck, 14).Style(style.TextColor(k.Color("notification-success-foreground")), style.NoShrink(true))
		k.native().Text(tr.SentLabel, "body-2-medium").
			Style(style.TextColor(k.Color("notification-success-foreground"))).Style(style.SingleLine(true))
	})
	return row
}

func (k Kit) renderDockFailed(tr ActionDockTransfer, action func(ActionDockResult)) ui.Element {
	row := ui.Row().Key("fail-row").Style(style.Height(actionDockPillHeight), style.Padding(5, 8, 5, 12), style.Gap(8), style.Align(style.Center), style.NoShrink(true))
	row.Children(func() {
		k.Icon(IconWarning, 14).Style(style.TextColor(k.Color("notification-error-foreground")), style.NoShrink(true))
		k.native().Text(tr.FailedLabel, "body-2-medium").
			Style(style.TextColor(k.Color("notification-error-foreground"))).Style(style.SingleLine(true))
		if tr.RetryLabel != "" {
			rBtn := ui.ButtonBase().Key("retry").Label(tr.RetryLabel).Style(style.Height(26), style.Padding(0, 9), style.Radius(13), style.Gap(4), style.Align(style.Center), style.Background(k.Color("status-blue-background")), style.NoShrink(true))
			rBtn.Children(func() {
				k.Icon(IconRetry, 12).Style(style.TextColor(k.Color("status-blue-text")), style.NoShrink(true))
				k.native().Text(tr.RetryLabel, "caption-1-medium").Style(style.TextColor(k.Color("status-blue-text"))).Style(style.SingleLine(true))
			})
			rBtn.OnClick(func() {
				action(ActionDockResult{Retried: true})
			})
		}
		cls := ui.ButtonBase().Key("dismiss").Label("关闭").Style(style.Width(26), style.Height(26), style.Radius(13), style.Justify(style.Center), style.Align(style.Center), style.NoShrink(true))
		cls.Style(style.Hover(style.Background(k.navHoverFill())))
		cls.Children(func() {
			k.Icon(IconDismiss, 12).Style(style.TextColor(k.Color("text-secondary")), style.NoShrink(true))
		})
		cls.OnClick(func() {
			action(ActionDockResult{DismissedErr: true})
		})
	})
	return row
}

func (k Kit) statusDot(online bool) {
	col := k.Color("text-tertiary").Alpha(.55)
	if online {
		col = k.Color("notification-success-foreground")
	}
	ui.Box().Style(style.Width(6.5), style.Height(6.5), style.Radius(3.25), style.Background(col), style.NoShrink(true))
}

func pickQuickTarget(targets []ActionDockTarget, lastID string) *ActionDockTarget {
	if len(targets) == 0 {
		return nil
	}
	if lastID != "" {
		for i := range targets {
			if targets[i].ID == lastID {
				return &targets[i]
			}
		}
	}
	for i := range targets {
		if targets[i].Online {
			return &targets[i]
		}
	}
	return &targets[0]
}

func filterDockTargets(targets []ActionDockTarget, lastID, query string) []ActionDockTarget {
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]ActionDockTarget, 0, len(targets))
	for _, t := range targets {
		if q == "" || strings.Contains(strings.ToLower(t.Name), q) {
			out = append(out, t)
		}
	}
	// Stable partition: last-used (if online) first, then online, then offline.
	ordered := make([]ActionDockTarget, 0, len(out))
	for _, t := range out {
		if t.ID == lastID && t.Online {
			ordered = append(ordered, t)
		}
	}
	for _, t := range out {
		if t.Online && t.ID != lastID {
			ordered = append(ordered, t)
		}
	}
	for _, t := range out {
		if !t.Online {
			ordered = append(ordered, t)
		}
	}
	return ordered
}

func countOnlineOffline(targets []ActionDockTarget) (online, offline int) {
	for _, t := range targets {
		if t.Online {
			online++
		} else {
			offline++
		}
	}
	return
}

func truncateDockName(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes-1]) + "…"
}
