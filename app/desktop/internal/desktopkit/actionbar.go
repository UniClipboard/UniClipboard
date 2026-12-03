package desktopkit

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"
)

type ActionBarProps struct {
	// Hint is an optional display-only hint when used inline.
	Hint string
	// Status displays transient action feedback in a pill above the floating dock
	// without resizing or mutating primary action buttons.
	Status string
	// Floating overlays the centered pill dock above the parent pane's bottom
	// edge with a soft content fade that clears the scrollbar lane.
	Floating bool
}

func (k Kit) dockSurface(e ui.Element, radius float32) {
	if k.Dark {
		e.Background(k.Color("dock-background")).
			Border(1, k.Color("dock-border")).
			Shadow(0, 12, 28, 0, k.Color("dock-shadow-far")).
			Shadow(0, 1, 4, 0, k.Color("dock-shadow-near")).
			Radius(radius)
		return
	}
	e.Background(k.Color("dock-background")).
		Border(1, k.Color("dock-border")).
		Shadow(0, 8, 24, 0, k.Color("dock-shadow-far")).
		Shadow(0, 1, 3, 0, k.Color("dock-shadow-near")).
		Radius(radius)
}

func (k Kit) ActionBar(c *ui.Context, p ActionBarProps, body func()) ui.Element {
	if p.Floating {
		k.dockBottomFade(c)
	}
	wrap := ui.Column(c).AlignItems(ui.Center).Gap(8).Shrink(0)
	if p.Floating {
		wrap.Absolute().Left(0).Right(0).Bottom(16).ZIndex(2).PassThrough()
	}
	wrap.Children(func() {
		if p.Status != "" {
			toast := ui.Row(c.Key("status")).Height(26).Padding(0, 11).Gap(5).AlignItems(ui.Center).Shrink(0).PassThrough()
			k.dockSurface(toast, 13)
			toast.Children(func() {
				k.glyph(c, "checkCircle", 13).TextColor(k.Color("notification-success-foreground")).Shrink(0)
				k.native().Text(c, p.Status, "caption-1-medium").TextColor(k.Color("text-primary")).
					Label(p.Status).SingleLine()
			})
		}
		dock := ui.Row(c.Key("dock")).Padding(4).Gap(4).AlignItems(ui.Center).Shrink(0)
		k.dockSurface(dock, 20)
		dock.Children(func() {
			if body != nil {
				body()
			}
			if !p.Floating && p.Hint != "" {
				k.native().Text(c, p.Hint, "caption-1-regular").TextColor(k.Color("text-secondary")).
					Padding(0, 8, 0, 4).Label(p.Hint).SingleLine()
			}
		})
	})
	return wrap
}

func (k Kit) dockBottomFade(c *ui.Context) {
	base := k.Color("background-full")
	ui.Box(c.Key("fade")).Absolute().Left(0).Right(10).Bottom(0).Height(76).ZIndex(1).PassThrough().
		LinearGradient(ui.LinearGradient{
			Angle: 180,
			Stops: []ui.GradientStop{
				{Color: base.Alpha(0), At: 0},
				{Color: base.Alpha(.90), At: .72},
				{Color: base, At: 1},
			},
		})
}

// ActionDockPrimary draws the primary capsule button inside a floating ActionBar dock.
func (k Kit) ActionDockPrimary(c *ui.Context, label string, icon IconName, shortcut string) ui.Element {
	b := ui.ButtonBase(c).Label(label).Height(32).Padding(0, 13).Radius(16).Gap(6).
		Justify(ui.Center).AlignItems(ui.Center).Shrink(0).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2)
	from, to := k.Color("accent-500"), k.Color("accent-600")
	pressed := b.Pressed() || (b.Focused() && c.KeyDown(ui.KeySpace))
	if pressed {
		from, to = k.Color("accent-600"), k.Color("accent-700")
	} else if b.Hovered() {
		from, to = k.Color("accent-400"), k.Color("accent-500")
	}
	b.Gradient(from, to, 180)
	SnappyPressScale(b, pressed, c.Preferences().ReduceMotion)
	ink := k.Color("text-on-accent")
	b.Children(func() {
		if icon != "" {
			k.Icon(c, icon, 15).TextColor(ink).Shrink(0)
		}
		k.native().Text(c, label, "body-2-medium").TextColor(ink).SingleLine()
		if shortcut != "" {
			k.native().Text(c, shortcut, "caption-2-medium").TextColor(ink.Alpha(.74)).SingleLine()
		}
	})
	return b
}

// ActionDockSeparator draws a hairline vertical divider between actions inside the floating dock.
func (k Kit) ActionDockSeparator(c *ui.Context) ui.Element {
	col := k.Color("separator-border-strong")
	if !k.Dark {
		col = k.Color("border-button-hover")
	}
	return ui.Box(c).Size(1, 16).Margin(0, 2).Shrink(0).Background(col)
}

// ActionDockMenu draws a quiet, borderless capsule menu trigger inside the floating dock.
func (k Kit) ActionDockMenu(c *ui.Context, p MenuProps) (trigger ui.Element, chosen string) {
	if p.Open == nil {
		host := ui.Row(c)
		open := ui.Local(host, "desktopkit.dockmenu.open", func() bool { return false })
		host.Children(func() {
			p.Open = open
			trigger, chosen = k.ActionDockMenu(c, p)
		})
		return trigger, chosen
	}
	m := ui.MenuBase(c, p.Open)
	trigger = m.Trigger
	trigger.Label(p.Label).Height(32).Padding(0, 12).Radius(16).Gap(6).
		Justify(ui.Center).AlignItems(ui.Center).Shrink(0).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2)
	if trigger.Pressed() || *p.Open {
		trigger.Background(k.Color("background-tertiary-default"))
	} else if trigger.Hovered() {
		trigger.Background(k.navHoverFill())
	}
	ink := k.Color("text-primary")
	trigger.Children(func() {
		if p.Icon != "" {
			k.Icon(c, p.Icon, 15).TextColor(ink).Shrink(0)
		}
		k.native().Text(c, p.Label, "body-2-medium").TextColor(ink).SingleLine()
	})
	m.Popup(func(panel ui.Element) {
		k.popupSurface(panel)
		k.menuEntriesInto(c, m, p.Items, &chosen)
	})
	return trigger, chosen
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
	Status   string

	// Primary copy button (fixed width to avoid jitter between Copy and Copied).
	CopyLabel    string
	CopiedLabel  string
	CopyShortcut string
	Copied       bool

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
	SendDisabled  bool
	PickerOpen    *bool // optional caller-owned open state

	// Compact icon actions on the right of the A2 dock.
	ShowPin     bool
	Pinned      bool
	PinLabel    string
	PinDisabled bool

	MoreLabel    string
	MoreIcon     IconName
	MoreItems    []MenuEntry
	MoreDisabled bool

	// Live transfer state (overrides idle/picker with inline morphing progress).
	Transfer ActionDockTransfer
}

// ActionDockResult reports user actions triggered in this frame.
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
	initialized bool
	morphing    bool
	seedMorph   bool
	pickerOpen  bool
	moreOpen    bool
	search      string
	activeIndex int
	lastPhase   string
	lastRowW    float32
	lastBox     MorphBox
}

const (
	actionDockPillHeight  float32 = 44
	actionDockPillRadius  float32 = 22
	actionDockSheetWidth  float32 = 368
	actionDockSheetRadius float32 = 18
	actionDockInlineLimit         = 3
)

// ActionDock renders the BoardUI A2 Accent Glass morphing command pill.
// With <= 3 remote targets it morphs horizontally (1D); with >= 4 targets it
// morphs in 2D (width + height + radius via SnappySpring) into a searchable,
// grouped, keyboard-navigable device sheet.
func (k Kit) ActionDock(c *ui.Context, p ActionDockProps) ActionDockResult {
	var res ActionDockResult
	if p.Floating {
		k.dockBottomFade(c)
	}
	reduceMotion := c.Preferences().ReduceMotion

	wrap := ui.Column(c).AlignItems(ui.Center).Gap(8).Shrink(0)
	if p.Floating {
		wrap.Absolute().Left(0).Right(0).Bottom(16).ZIndex(2).PassThrough()
	}
	st := ui.Local(wrap, "desktopkit.actiondock.state", func() actionDockState {
		return actionDockState{}
	})
	pickerOpen := &st.pickerOpen
	if p.PickerOpen != nil {
		pickerOpen = p.PickerOpen
	}

	// Determine active phase.
	phase := "idle"
	switch {
	case p.Transfer.Active:
		phase = "sending"
		*pickerOpen = false
		st.moreOpen = false
	case p.Transfer.FailedLabel != "":
		phase = "failed"
		*pickerOpen = false
		st.moreOpen = false
	case p.Transfer.SentLabel != "":
		phase = "sent"
		*pickerOpen = false
		st.moreOpen = false
	case *pickerOpen:
		phase = "pick"
		st.moreOpen = false
	}

	// Escape closes the morphing picker cleanly without sending.
	if *pickerOpen && c.KeyDown(ui.KeyEscape) {
		*pickerOpen = false
		phase = "idle"
	}

	if !st.initialized {
		st.initialized = true
		st.lastPhase = phase
	} else if phase != st.lastPhase {
		if phase == "pick" {
			st.search = ""
			st.activeIndex = 0
		}
		st.lastPhase = phase
		if !reduceMotion {
			st.morphing = true
			st.seedMorph = true
		}
	}
	if reduceMotion {
		st.morphing = false
		st.seedMorph = false
	}

	useSheet := phase == "pick" && len(p.Targets) > actionDockInlineLimit
	var filtered []ActionDockTarget
	if phase == "pick" {
		filtered = filterDockTargets(p.Targets, p.LastTargetID, st.search)
		if st.activeIndex >= len(filtered) {
			st.activeIndex = max(0, len(filtered)-1)
		}
	}

	// Keyboard shortcuts when the morphing picker is open.
	if phase == "pick" && !p.SendDisabled {
		if useSheet && len(filtered) > 0 {
			if c.KeyDown(ui.KeyDown) {
				st.activeIndex = (st.activeIndex + 1) % len(filtered)
			} else if c.KeyDown(ui.KeyUp) {
				st.activeIndex = (st.activeIndex - 1 + len(filtered)) % len(filtered)
			}
		}
		if st.search == "" {
			digitKeys := []ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5, ui.Key6}
			for i, key := range digitKeys {
				if i < len(filtered) && !filtered[i].Disabled && c.KeyDown(key) {
					res.SendTargetID = filtered[i].ID
					*pickerOpen = false
					break
				}
			}
		}
	}

	// Compute sheet width and (only while morphing) target MorphBox.
	sheetW := actionDockSheetWidth
	if availW := wrap.LayoutBounds().W; availW > 0 {
		sheetW = min(actionDockSheetWidth, max(260, availW-24))
	}

	wrap.Children(func() {
		if p.Status != "" && phase == "idle" && !p.Copied {
			toast := ui.Row(c.Key("status")).Height(26).Padding(0, 11).Gap(5).AlignItems(ui.Center).Shrink(0).PassThrough()
			k.dockSurface(toast, 13)
			toast.Children(func() {
				k.glyph(c, "checkCircle", 13).TextColor(k.Color("notification-success-foreground")).Shrink(0)
				k.native().Text(c, p.Status, "caption-1-medium").TextColor(k.Color("text-primary")).
					Label(p.Status).SingleLine()
			})
		}

		host := ui.Box(c.Key("dock-host")).Shrink(0)
		shakeX := SnappyErrorShake(host, "dock.shake", p.Transfer.FailedSeq, reduceMotion)
		if shakeX != 0 {
			host.Translate(shakeX, 0)
		}

		host.Children(func() {
			var bg ui.Element
			if st.morphing {
				if st.seedMorph {
					st.seedMorph = false
					if st.lastBox.Width > 0 && st.lastBox.Height > 0 {
						seedSnappyMorphBox(host, "dock.morph", st.lastBox)
					}
				}
				targetBox := estimateDockBox(phase, useSheet, sheetW, p, filtered, st.lastRowW)
				animBox := SnappyMorphBox(host, "dock.morph", targetBox, false)
				bg = ui.Box(c.Key("glass-bg")).Absolute().Bottom(0).ZIndex(0).
					Width(animBox.Width).Height(animBox.Height).PassThrough()
				if w := host.LayoutBounds().W; w > 0 {
					bg.Left((w - animBox.Width) / 2)
				} else {
					bg.Left(0)
				}
				k.dockSurface(bg, animBox.Radius)
				if math.Abs(float64(animBox.Width-targetBox.Width)) <= 0.3 &&
					math.Abs(float64(animBox.Height-targetBox.Height)) <= 0.3 &&
					math.Abs(float64(animBox.Radius-targetBox.Radius)) <= 0.3 {
					st.morphing = false
				}
			} else {
				radius := actionDockPillRadius
				if useSheet {
					radius = actionDockSheetRadius
				}
				bg = ui.Box(c.Key("glass-bg")).Absolute().Left(0).Top(0).Right(0).Bottom(0).ZIndex(0).PassThrough()
				k.dockSurface(bg, radius)
			}
			switch phase {
			case "sent":
				bg.Border(1, k.Color("notification-success-foreground").Alpha(.42))
			case "failed":
				bg.Border(1, k.Color("border-error-default").Alpha(.55))
			}

			// Active content layer strictly above glass-bg; only attach crossfade
			// transition while actively morphing between phases.
			layer := ui.Box(c.Key("layer-" + phase + boolTag(useSheet))).ZIndex(1)
			if st.morphing {
				layer.Transition(SnappyMorphTransition(false))
			}
			layer.Children(func() {
				switch phase {
				case "sending":
					row := k.renderDockSending(c, p.Transfer, &res)
					if w := row.LayoutBounds().W; w > 0 {
						st.lastRowW = w
						st.lastBox = MorphBox{Width: w, Height: actionDockPillHeight, Radius: actionDockPillRadius}
					}
				case "sent":
					row := k.renderDockSent(c, p.Transfer)
					if w := row.LayoutBounds().W; w > 0 {
						st.lastRowW = w
						st.lastBox = MorphBox{Width: w, Height: actionDockPillHeight, Radius: actionDockPillRadius}
					}
				case "failed":
					row := k.renderDockFailed(c, p.Transfer, &res)
					if w := row.LayoutBounds().W; w > 0 {
						st.lastRowW = w
						st.lastBox = MorphBox{Width: w, Height: actionDockPillHeight, Radius: actionDockPillRadius}
					}
				case "pick":
					if useSheet {
						k.renderDockSheetPicker(c, sheetW, p, st, pickerOpen, filtered, &res)
						if b := host.LayoutBounds(); b.W > 0 && b.H > 0 {
							st.lastBox = MorphBox{Width: b.W, Height: b.H, Radius: actionDockSheetRadius}
						}
					} else {
						row := k.renderDockInlinePicker(c, p, pickerOpen, filtered, &res)
						if w := row.LayoutBounds().W; w > 0 {
							st.lastRowW = w
							st.lastBox = MorphBox{Width: w, Height: actionDockPillHeight, Radius: actionDockPillRadius}
						}
					}
				default:
					row := k.renderDockIdle(c, p, st, pickerOpen, &res)
					if w := row.LayoutBounds().W; w > 0 {
						st.lastRowW = w
						st.lastBox = MorphBox{Width: w, Height: actionDockPillHeight, Radius: actionDockPillRadius}
					}
				}
			})
		})
	})
	return res
}

func boolTag(b bool) string {
	if b {
		return "-sheet"
	}
	return "-row"
}

func estimateDockBox(phase string, useSheet bool, sheetW float32, p ActionDockProps, filtered []ActionDockTarget, lastRowW float32) MorphBox {
	if useSheet {
		online, offline := countOnlineOffline(filtered)
		groups := 0
		if online > 0 {
			groups++
		}
		if offline > 0 {
			groups++
		}
		rows := len(filtered)
		listH := float32(rows*34 + groups*22 + 12)
		if rows == 0 {
			listH = 64
		}
		if listH > 220 {
			listH = 220
		}
		// Header (40) + list + footer (44) + borders (2)
		return MorphBox{
			Width:  sheetW,
			Height: 40 + listH + 44 + 2,
			Radius: actionDockSheetRadius,
		}
	}
	w := lastRowW
	if w < 160 {
		switch phase {
		case "sent":
			w = 210
		case "failed":
			w = 250
		case "sending":
			w = 300
		case "pick":
			w = float32(130 + len(p.Targets)*84)
		default:
			w = 320
		}
	}
	return MorphBox{Width: w, Height: actionDockPillHeight, Radius: actionDockPillRadius}
}

func (k Kit) renderDockIdle(c *ui.Context, p ActionDockProps, st *actionDockState, pickerOpen *bool, res *ActionDockResult) ui.Element {
	row := ui.Row(c.Key("idle-row")).Height(actionDockPillHeight).Padding(5, 5).Gap(4).AlignItems(ui.Center).Shrink(0)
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
		copyBtn := ui.ButtonBase(c.Key("copy")).Label(copyLabel).Height(32).MinWidth(90).Padding(0, 11).Radius(16).Gap(5).
			Justify(ui.Center).AlignItems(ui.Center).Shrink(0).
			FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2)
		pressed := copyBtn.Pressed() || (copyBtn.Focused() && c.KeyDown(ui.KeySpace))
		if p.Copied {
			copyBtn.Background(k.Color("notification-success-foreground"))
		} else {
			from, to := k.Color("gradient-button-primary-default-from"), k.Color("gradient-button-primary-default-to")
			if pressed {
				from, to = k.Color("gradient-button-primary-active-from"), k.Color("gradient-button-primary-active-to")
			} else if copyBtn.Hovered() {
				from, to = k.Color("gradient-button-primary-hover-from"), k.Color("gradient-button-primary-hover-to")
			}
			copyBtn.Gradient(from, to, 180)
		}
		SnappyPressScale(copyBtn, pressed, c.Preferences().ReduceMotion)
		ink := k.Color("text-on-accent")
		if p.Copied && k.Dark {
			ink = k.Color("background-full")
		}
		copyBtn.Children(func() {
			if p.Copied {
				k.Icon(c.Key("chk"), IconCheck, 14).TextColor(ink).Shrink(0)
				k.native().Text(c.Key("lbl"), copiedLabel, "body-2-medium").TextColor(ink).SingleLine()
			} else {
				k.Icon(c.Key("ico"), IconCopy, 14).TextColor(ink).Shrink(0)
				k.native().Text(c.Key("lbl"), copyLabel, "body-2-medium").TextColor(ink).SingleLine()
				if p.CopyShortcut != "" {
					badge := ui.Box(c.Key("kbd")).Padding(1, 5).Radius(5).Background(ink.Alpha(.18)).Shrink(0)
					badge.Children(func() {
						k.native().Text(c, p.CopyShortcut, "caption-2-medium").TextColor(ink.Alpha(.90)).SingleLine()
					})
				}
			}
		})
		if copyBtn.Clicked() {
			res.Copied = true
		}

		// 2. Secondary Send Well (A2 recessed frosted pill: Quick-Send + Picker Chevron).
		sendMenuLabel := p.SendMenuLabel
		if sendMenuLabel == "" {
			sendMenuLabel = "发送到…"
		}
		quickTarget := pickQuickTarget(p.Targets, p.LastTargetID)
		wellBg := k.Color("background-secondary-default")
		wellHover := k.Color("background-tertiary-default")
		if k.Dark {
			wellBg = k.Color("background-primary-default").Alpha(.72)
			wellHover = k.navHoverFill()
		}
		well := ui.Row(c.Key("send-well")).Height(32).Padding(2).Gap(1).Radius(16).
			AlignItems(ui.Center).Shrink(0).Background(wellBg).Border(1, k.Color("separator-border"))
		well.Children(func() {
			if quickTarget != nil {
				qBtn := ui.ButtonBase(c.Key("quick-send")).
					Label(p.QuickSendPref+quickTarget.Name).
					Disabled(p.SendDisabled || quickTarget.Disabled).
					Height(28).Padding(0, 9).Radius(14).Gap(6).
					AlignItems(ui.Center).Shrink(0).
					FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(1)
				if qBtn.Pressed() {
					qBtn.Background(k.Color("background-tertiary-hover"))
				} else if qBtn.Hovered() {
					qBtn.Background(wellHover)
				}
				qBtn.Children(func() {
					k.statusDot(c.Key("dot"), quickTarget.Online)
					short := truncateDockName(quickTarget.Name, 10)
					k.native().Text(c.Key("txt"), p.QuickSendPref+short, "body-2-medium").
						TextColor(k.Color("text-primary")).SingleLine()
				})
				if qBtn.Clicked() {
					res.SendTargetID = quickTarget.ID
				}

				// Picker chevron trigger (carries RoleMenuButton + "发送到…" for full a11y & tests).
				chev := ui.ButtonBase(c.Key("send-picker")).Role(ui.RoleMenuButton).Label(sendMenuLabel).
					Disabled(p.SendDisabled || len(p.Targets) == 0).
					Height(28).Padding(0, 7).Radius(14).Gap(3).
					Justify(ui.Center).AlignItems(ui.Center).Shrink(0).
					FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(1)
				if chev.Pressed() {
					chev.Background(k.Color("background-tertiary-hover"))
				} else if chev.Hovered() {
					chev.Background(wellHover)
				}
				chev.Children(func() {
					if len(p.Targets) > actionDockInlineLimit {
						k.native().Text(c.Key("cnt"), fmt.Sprintf("%d", len(p.Targets)), "caption-2-medium").
							TextColor(k.Color("text-secondary")).SingleLine()
					}
					k.Icon(c.Key("ico"), IconChevronDown, 13).TextColor(k.Color("text-secondary")).Shrink(0)
				})
				if chev.Clicked() {
					*pickerOpen = true
				}
			} else {
				// No remote targets yet: single disabled/empty trigger.
				trig := ui.ButtonBase(c.Key("send-picker")).Role(ui.RoleMenuButton).Label(sendMenuLabel).
					Disabled(p.SendDisabled || len(p.Targets) == 0).
					Height(28).Padding(0, 10).Radius(14).Gap(6).
					AlignItems(ui.Center).Shrink(0).
					FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(1)
				if trig.Hovered() {
					trig.Background(k.navHoverFill())
				}
				trig.Children(func() {
					k.Icon(c.Key("ico"), IconSend, 14).TextColor(k.Color("text-secondary")).Shrink(0)
					k.native().Text(c.Key("txt"), sendMenuLabel, "body-2-medium").TextColor(k.Color("text-secondary")).SingleLine()
				})
				if trig.Clicked() && len(p.Targets) > 0 {
					*pickerOpen = true
				}
			}
		})

		// 3. Compact Pin button.
		if p.ShowPin {
			pinBtn := ui.ButtonBase(c.Key("pin")).Label(p.PinLabel).Disabled(p.PinDisabled).
				Size(32, 32).Radius(16).Justify(ui.Center).AlignItems(ui.Center).Shrink(0).
				FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2)
			pinInk := k.Color("text-secondary")
			if p.Pinned {
				pinBtn.Background(k.Color("status-orange-background"))
				pinInk = k.Color("status-orange-text")
			} else if pinBtn.Pressed() {
				pinBtn.Background(k.Color("background-tertiary-default"))
				pinInk = k.Color("text-primary")
			} else if pinBtn.Hovered() {
				pinBtn.Background(k.navHoverFill())
				pinInk = k.Color("text-primary")
			}
			SnappyPressScale(pinBtn, pinBtn.Pressed(), c.Preferences().ReduceMotion)
			pinBtn.Children(func() {
				k.Icon(c.Key("ico"), IconPin, 14).TextColor(pinInk).Shrink(0)
			})
			if pinBtn.Clicked() {
				res.PinToggled = true
			}
		}

		// 4. Compact Plugin Actions / More menu.
		if len(p.MoreItems) > 0 {
			moreIcon := p.MoreIcon
			if moreIcon == "" {
				moreIcon = IconMore
			}
			m := ui.MenuBase(c.Key("more"), &st.moreOpen)
			m.Trigger.Label(p.MoreLabel).Disabled(p.MoreDisabled).
				Size(32, 32).Radius(16).Justify(ui.Center).AlignItems(ui.Center).Shrink(0).
				FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2)
			moreInk := k.Color("text-secondary")
			if st.moreOpen {
				m.Trigger.Background(k.Color("status-blue-background"))
				moreInk = k.Color("status-blue-text")
			} else if m.Trigger.Hovered() {
				m.Trigger.Background(k.navHoverFill())
				moreInk = k.Color("text-primary")
			}
			m.Trigger.Children(func() {
				k.Icon(c.Key("ico"), moreIcon, 14).TextColor(moreInk).Shrink(0)
			})
			var chosen string
			m.Popup(func(panel ui.Element) {
				k.popupSurface(panel)
				k.menuEntriesInto(c, m, p.MoreItems, &chosen)
			})
			if chosen != "" {
				res.MoreCommand = chosen
			}
		}
	})
	return row
}

func (k Kit) renderDockInlinePicker(c *ui.Context, p ActionDockProps, pickerOpen *bool, targets []ActionDockTarget, res *ActionDockResult) ui.Element {
	row := ui.Row(c.Key("pick-row")).Height(actionDockPillHeight).Padding(5, 7).Gap(4).AlignItems(ui.Center).Shrink(0)
	row.Children(func() {
		for _, t := range targets {
			chip := ui.ButtonBase(c.Key("dev-"+t.ID)).Role(ui.RoleOption).Label(t.Name).
				Disabled(p.SendDisabled || t.Disabled).
				Height(30).Padding(0, 10).Radius(15).Gap(6).
				AlignItems(ui.Center).Shrink(0).
				Background(k.Color("background-tertiary-default")).Border(1, k.Color("separator-border")).
				FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(1)
			if chip.Hovered() {
				chip.Background(k.Color("status-blue-background")).Border(1, k.Color("accent-500").Alpha(.45))
			}
			if !t.Online {
				chip.Opacity(.68)
			}
			chip.Children(func() {
				k.statusDot(c.Key("dot"), t.Online)
				k.native().Text(c.Key("name"), t.Name, "body-2-medium").TextColor(k.Color("text-primary")).SingleLine()
			})
			if chip.Clicked() {
				res.SendTargetID = t.ID
				*pickerOpen = false
			}
		}

		allLabel := p.AllLabel
		if allLabel == "" {
			allLabel = "所有设备"
		}
		allBtn := ui.ButtonBase(c.Key("dev-all")).Role(ui.RoleOption).Label(allLabel).
			Disabled(p.SendDisabled || len(targets) == 0).
			Height(30).Padding(0, 10).Radius(15).Gap(5).
			AlignItems(ui.Center).Shrink(0).
			Background(k.Color("status-blue-background")).
			FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(1)
		if allBtn.Hovered() {
			allBtn.Background(k.Color("accent-500").Alpha(.24))
		}
		allBtn.Children(func() {
			k.Icon(c.Key("ico"), IconDevices, 13).TextColor(k.Color("status-blue-text")).Shrink(0)
			k.native().Text(c.Key("lbl"), allLabel, "body-2-medium").TextColor(k.Color("status-blue-text")).SingleLine()
		})
		if allBtn.Clicked() {
			res.SendTargetID = "all"
			*pickerOpen = false
		}

		closeLbl := p.CloseLabel
		if closeLbl == "" {
			closeLbl = "关闭"
		}
		cls := ui.ButtonBase(c.Key("close-pick")).Label(closeLbl).
			Size(28, 28).Radius(14).Justify(ui.Center).AlignItems(ui.Center).Shrink(0)
		if cls.Hovered() {
			cls.Background(k.navHoverFill())
		}
		cls.Children(func() {
			k.Icon(c.Key("ico"), IconDismiss, 13).TextColor(k.Color("text-secondary")).Shrink(0)
		})
		if cls.Clicked() {
			*pickerOpen = false
		}
	})
	return row
}

func (k Kit) renderDockSheetPicker(c *ui.Context, sheetW float32, p ActionDockProps, st *actionDockState, pickerOpen *bool, filtered []ActionDockTarget, res *ActionDockResult) {
	onlineCount, _ := countOnlineOffline(p.Targets)
	sheet := ui.Column(c.Key("pick-sheet")).Width(sheetW).Shrink(0)
	sheet.Children(func() {
		// Search header
		head := ui.Row(c.Key("head")).Height(40).Padding(0, 8, 0, 12).Gap(8).
			AlignItems(ui.Center).Shrink(0)
		head.Children(func() {
			k.Icon(c.Key("s-ico"), IconSearch, 14).TextColor(k.Color("text-tertiary")).Shrink(0)
			hint := p.SearchHint
			if hint == "" {
				hint = fmt.Sprintf("搜索 %d 台设备…", len(p.Targets))
			}
			in := ui.TextInputBase(c.Key("search"), &st.search).Label(hint).Placeholder(hint).
				Grow(1).MinWidth(0).FontSize(12.5).TextColor(k.Color("text-primary"))
			if in.Submitted() && len(filtered) > 0 && st.activeIndex < len(filtered) {
				target := filtered[st.activeIndex]
				if !target.Disabled && !p.SendDisabled {
					res.SendTargetID = target.ID
					*pickerOpen = false
				}
			}
			if in.Focused() && in.Shortcut(0, ui.KeyEscape) {
				*pickerOpen = false
			}
			cnt := ui.Box(c.Key("cnt")).Padding(2, 6).Radius(9).Background(k.Color("background-tertiary-default")).Shrink(0)
			cnt.Children(func() {
				k.native().Text(c, fmt.Sprintf("%d/%d", onlineCount, len(p.Targets)), "caption-2-medium").
					TextColor(k.Color("text-secondary")).SingleLine()
			})
			closeLbl := p.CloseLabel
			if closeLbl == "" {
				closeLbl = "关闭"
			}
			cls := ui.ButtonBase(c.Key("close-sheet")).Label(closeLbl).
				Size(26, 26).Radius(13).Justify(ui.Center).AlignItems(ui.Center).Shrink(0)
			if cls.Hovered() {
				cls.Background(k.navHoverFill())
			}
			cls.Children(func() {
				k.Icon(c.Key("ico"), IconDismiss, 13).TextColor(k.Color("text-secondary")).Shrink(0)
			})
			if cls.Clicked() {
				*pickerOpen = false
			}
		})

		ui.Box(c.Key("head-sep")).Height(1).FillWidth().Background(k.Color("separator-border")).Shrink(0)

		// Scrollable grouped device list
		list := k.Scroll(c.Key("list")).MaxHeight(220).Padding(6).Gap(2)
		list.Children(func() {
			if len(filtered) == 0 {
				ui.Box(c.Key("empty")).Height(52).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
					k.native().Text(c, "无匹配设备", "caption-1-regular").TextColor(k.Color("text-tertiary")).SingleLine()
				})
				return
			}
			var onlineList, offlineList []ActionDockTarget
			for _, t := range filtered {
				if t.Online {
					onlineList = append(onlineList, t)
				} else {
					offlineList = append(offlineList, t)
				}
			}
			flatIdx := 0
			renderGroup := func(key, title string, items []ActionDockTarget) {
				if len(items) == 0 {
					return
				}
				ui.Row(c.Key("grp-"+key)).Height(22).Padding(0, 8).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
					k.native().Text(c.Key("t"), title, "caption-2-medium").TextColor(k.Color("text-tertiary")).SingleLine()
					k.native().Text(c.Key("n"), fmt.Sprintf("%d", len(items)), "caption-2-regular").TextColor(k.Color("text-tertiary")).SingleLine()
				})
				for _, t := range items {
					idx := flatIdx
					flatIdx++
					itemBtn := ui.ButtonBase(c.Key("row-"+t.ID)).Role(ui.RoleOption).Label(t.Name).
						Disabled(p.SendDisabled || t.Disabled).
						Height(32).Padding(0, 9).Radius(8).Gap(8).
						AlignItems(ui.Center).Justify(ui.SpaceBetween).FillWidth().Shrink(0)
					if idx == st.activeIndex {
						itemBtn.Background(k.Color("status-blue-background"))
					} else if itemBtn.Hovered() {
						st.activeIndex = idx
						itemBtn.Background(k.navHoverFill())
					}
					if !t.Online {
						itemBtn.Opacity(.68)
					}
					itemBtn.Children(func() {
						ui.Row(c.Key("l")).Gap(8).AlignItems(ui.Center).MinWidth(0).Grow(1).Children(func() {
							k.statusDot(c.Key("dot"), t.Online)
							k.native().Text(c.Key("name"), t.Name, "body-2-medium").
								TextColor(k.Color("text-primary")).SingleLine()
							if t.ID == p.LastTargetID && p.RecentBadge != "" {
								b := ui.Box(c.Key("rec")).Padding(1, 5).Radius(4).Background(k.Color("status-blue-background")).Shrink(0)
								b.Children(func() {
									k.native().Text(c, p.RecentBadge, "caption-2-medium").TextColor(k.Color("status-blue-text")).SingleLine()
								})
							}
						})
						ui.Row(c.Key("r")).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
							if t.LinkTag != "" {
								bgCol, fgCol := k.Color("background-tertiary-default"), k.Color("text-secondary")
								if t.Online {
									bgCol, fgCol = k.Color("notification-success-background"), k.Color("notification-success-foreground")
								}
								tag := ui.Box(c.Key("tag")).Padding(1, 6).Radius(8).Background(bgCol).Shrink(0)
								tag.Children(func() {
									k.native().Text(c, t.LinkTag, "caption-2-medium").TextColor(fgCol).SingleLine()
								})
							}
							if idx < 6 {
								k.native().Text(c.Key("k"), fmt.Sprintf("%d", idx+1), "caption-2-regular").
									TextColor(k.Color("text-tertiary")).SingleLine()
							}
						})
					})
					if itemBtn.Clicked() {
						res.SendTargetID = t.ID
						*pickerOpen = false
					}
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
			renderGroup("on", onTitle, onlineList)
			renderGroup("off", offTitle, offlineList)
		})

		ui.Box(c.Key("foot-sep")).Height(1).FillWidth().Background(k.Color("separator-border")).Shrink(0)

		// Sticky footer with "All devices" broadcast button
		allLabel := p.AllLabel
		if allLabel == "" {
			allLabel = "所有设备"
		}
		foot := ui.Row(c.Key("foot")).Height(44).Padding(6).AlignItems(ui.Center).Shrink(0)
		foot.Children(func() {
			allBtn := ui.ButtonBase(c.Key("all")).Role(ui.RoleOption).Label(allLabel).
				Disabled(p.SendDisabled || len(p.Targets) == 0).
				Height(30).Padding(0, 10).Radius(9).Gap(6).FillWidth().
				Justify(ui.Center).AlignItems(ui.Center).
				Background(k.Color("status-blue-background"))
			if allBtn.Hovered() {
				allBtn.Background(k.Color("accent-500").Alpha(.24))
			}
			allBtn.Children(func() {
				k.Icon(c.Key("ico"), IconDevices, 13).TextColor(k.Color("status-blue-text")).Shrink(0)
				k.native().Text(c.Key("lbl"), allLabel, "body-2-medium").TextColor(k.Color("status-blue-text")).SingleLine()
			})
			if allBtn.Clicked() {
				res.SendTargetID = "all"
				*pickerOpen = false
			}
		})
	})
}

func (k Kit) renderDockSending(c *ui.Context, tr ActionDockTransfer, res *ActionDockResult) ui.Element {
	row := ui.Row(c.Key("sending-row")).Height(actionDockPillHeight).Padding(5, 10).Gap(8).AlignItems(ui.Center).Shrink(0)
	row.Children(func() {
		k.Icon(c.Key("ico"), IconSend, 14).TextColor(k.Color("accent-500")).Shrink(0)
		lbl := tr.Label
		if lbl == "" {
			lbl = "正在发送…"
		}
		k.native().Text(c.Key("lbl"), lbl, "body-2-medium").TextColor(k.Color("text-primary")).SingleLine()

		// Progress track
		trackW := float32(84)
		pct := float64(0)
		if tr.Percent != nil {
			pct = math.Max(0, math.Min(100, *tr.Percent))
		}
		track := ui.Box(c.Key("track")).Size(trackW, 4).Radius(2).Background(k.Color("separator-border-strong")).Clip().Shrink(0)
		track.Children(func() {
			fillW := trackW * float32(pct/100)
			if tr.Percent == nil {
				fillW = trackW * 0.35
			}
			ui.Box(c.Key("fill")).Height(4).Width(fillW).Radius(2).Background(k.Color("accent-500"))
		})
		if tr.Percent != nil {
			k.native().Text(c.Key("pct"), fmt.Sprintf("%.0f%%", pct), "caption-2-medium").
				TextColor(k.Color("text-secondary")).SingleLine()
		}
		if tr.CanCancel {
			cLbl := tr.CancelLabel
			if cLbl == "" {
				cLbl = "取消"
			}
			cBtn := ui.ButtonBase(c.Key("cancel")).Label(cLbl).Height(26).Padding(0, 9).Radius(13).
				Justify(ui.Center).AlignItems(ui.Center).Background(k.Color("background-tertiary-default")).Shrink(0)
			if cBtn.Hovered() {
				cBtn.Background(k.Color("notification-error-background"))
			}
			cBtn.Children(func() {
				k.native().Text(c, cLbl, "caption-1-medium").TextColor(k.Color("text-secondary")).SingleLine()
			})
			if cBtn.Clicked() {
				res.Canceled = true
			}
		}
	})
	return row
}

func (k Kit) renderDockSent(c *ui.Context, tr ActionDockTransfer) ui.Element {
	row := ui.Row(c.Key("sent-row")).Height(actionDockPillHeight).Padding(5, 14).Gap(6).AlignItems(ui.Center).Shrink(0)
	row.Children(func() {
		k.Icon(c.Key("ico"), IconCheck, 14).TextColor(k.Color("notification-success-foreground")).Shrink(0)
		k.native().Text(c.Key("lbl"), tr.SentLabel, "body-2-medium").
			TextColor(k.Color("notification-success-foreground")).SingleLine()
	})
	return row
}

func (k Kit) renderDockFailed(c *ui.Context, tr ActionDockTransfer, res *ActionDockResult) ui.Element {
	row := ui.Row(c.Key("fail-row")).Height(actionDockPillHeight).Padding(5, 8, 5, 12).Gap(8).AlignItems(ui.Center).Shrink(0)
	row.Children(func() {
		k.Icon(c.Key("ico"), IconWarning, 14).TextColor(k.Color("notification-error-foreground")).Shrink(0)
		k.native().Text(c.Key("lbl"), tr.FailedLabel, "body-2-medium").
			TextColor(k.Color("notification-error-foreground")).SingleLine()
		if tr.RetryLabel != "" {
			rBtn := ui.ButtonBase(c.Key("retry")).Label(tr.RetryLabel).Height(26).Padding(0, 9).Radius(13).Gap(4).
				AlignItems(ui.Center).Background(k.Color("status-blue-background")).Shrink(0)
			rBtn.Children(func() {
				k.Icon(c.Key("r-ico"), IconRetry, 12).TextColor(k.Color("status-blue-text")).Shrink(0)
				k.native().Text(c.Key("r-lbl"), tr.RetryLabel, "caption-1-medium").TextColor(k.Color("status-blue-text")).SingleLine()
			})
			if rBtn.Clicked() {
				res.Retried = true
			}
		}
		cls := ui.ButtonBase(c.Key("dismiss")).Label("关闭").Size(26, 26).Radius(13).
			Justify(ui.Center).AlignItems(ui.Center).Shrink(0)
		if cls.Hovered() {
			cls.Background(k.navHoverFill())
		}
		cls.Children(func() {
			k.Icon(c.Key("d-ico"), IconDismiss, 12).TextColor(k.Color("text-secondary")).Shrink(0)
		})
		if cls.Clicked() {
			res.DismissedErr = true
		}
	})
	return row
}

func (k Kit) statusDot(c *ui.Context, online bool) {
	col := k.Color("text-tertiary").Alpha(.55)
	if online {
		col = k.Color("notification-success-foreground")
	}
	ui.Box(c).Size(6.5, 6.5).Radius(3.25).Background(col).Shrink(0)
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
