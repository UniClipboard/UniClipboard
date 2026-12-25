package cue

import (
	"math"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/app/desktop/internal/shortcutkey"
	api "github.com/uniclipboard/unic/internal/localapi"
)

const (
	// PillHeight is the exact 44 DIP Floating Pill height from prototype/cue.html
	// and prototype/cue-receive-progress.html.
	PillHeight = 44

	// PrimaryButtonHeight is the 32 DIP full-pill action button height.
	PrimaryButtonHeight = 32

	// CircularButtonSize is the 30x30 DIP circular badge / dismiss button size.
	CircularButtonSize = 30

	// DividerHeight is the 1x16 DIP hairline vertical divider height.
	DividerHeight = 16

	// Transparent stage padding around the pill inside the frameless window so
	// the dual-layer drop shadow renders smoothly on all OSes without window-edge
	// clipping or macOS continuous-squircle corner distortion.
	ShadowPadX      = 32
	ShadowPadTop    = 14
	ShadowPadBottom = 42
)

// PillCallbacks receives user interactions from the Floating Pill UI.
type PillCallbacks struct {
	OnTrigger       func(cueID, actionKey string)
	OnDismiss       func(cueID string)
	OnCancelReceive func(opID string)
	OnCancelSend    func(opID, reqID string)
	OnHover         func(hovered bool)
	onLayout        func(cueID string, bounds ui.Rect)
}

// Palette holds the exact Light/Dark Action Cue design tokens from
// prototype/cue.html and prototype/cue-receive-progress.html so all floating
// Cue pills (Action Cue, Receive Progress, Floating Stack Cue) share a single
// source of truth.
type Palette struct {
	CueBg           style.Color
	CueBorder       style.Color
	CueHighlight    style.Color
	ShadowFar       style.Color
	ShadowFarY      float32
	ShadowFarBlur   float32
	ShadowNear      style.Color
	ShadowNearY     float32
	ShadowNearBlur  float32
	Border          style.Color
	BorderStrong    style.Color
	TextPrimary     style.Color
	TextSecondary   style.Color
	SubtleHover     style.Color
	Accent500       style.Color
	Accent600       style.Color
	AccentSoft      style.Color
	AccentWashStart style.Color
	AccentWashEnd   style.Color
	TrackBg         style.Color
	OkBg            style.Color
	OkFg            style.Color
	OkWash          style.Color
	ErrBg           style.Color
	ErrFg           style.Color
	KeycapBg        style.Color
	KeycapBorder    style.Color
}

// PaletteFor returns the exact Light/Dark Action Cue design tokens mirroring
// prototype/cue.html and prototype/cue-receive-progress.html.
func PaletteFor(dark bool) Palette {
	keycapBg := style.RGBA(255, 255, 255, 0.20)
	keycapBorder := style.RGBA(255, 255, 255, 0.26)
	if dark {
		return Palette{
			CueBg:           style.RGBA(30, 30, 35, 0.88),
			CueBorder:       style.RGBA(255, 255, 255, 0.11),
			CueHighlight:    style.RGBA(255, 255, 255, 0.07),
			ShadowFar:       style.RGBA(0, 0, 0, 0.60),
			ShadowFarY:      16,
			ShadowFarBlur:   40,
			ShadowNear:      style.RGBA(0, 0, 0, 0.36),
			ShadowNearY:     2,
			ShadowNearBlur:  8,
			Border:          style.RGBA(255, 255, 255, 0.08),
			BorderStrong:    style.RGBA(255, 255, 255, 0.14),
			TextPrimary:     style.RGB(244, 244, 246),
			TextSecondary:   style.RGB(155, 155, 166),
			SubtleHover:     style.RGB(48, 48, 55),
			Accent500:       style.RGB(51, 146, 255),
			Accent600:       style.RGB(31, 116, 245),
			AccentSoft:      style.RGBA(51, 146, 255, 0.16),
			AccentWashStart: style.RGBA(51, 146, 255, 0.05),
			AccentWashEnd:   style.RGBA(51, 146, 255, 0.14),
			TrackBg:         style.RGBA(255, 255, 255, 0.12),
			OkBg:            style.RGBA(52, 211, 153, 0.16),
			OkFg:            style.RGB(52, 211, 153),
			OkWash:          style.RGBA(52, 211, 153, 0.12),
			ErrBg:           style.RGBA(248, 113, 113, 0.16),
			ErrFg:           style.RGB(248, 113, 113),
			KeycapBg:        keycapBg,
			KeycapBorder:    keycapBorder,
		}
	}
	return Palette{
		CueBg:           style.RGBA(255, 255, 255, 0.90),
		CueBorder:       style.RGBA(10, 10, 14, 0.10),
		CueHighlight:    style.RGBA(255, 255, 255, 0.95),
		ShadowFar:       style.RGBA(0, 0, 0, 0.11),
		ShadowFarY:      12,
		ShadowFarBlur:   32,
		ShadowNear:      style.RGBA(0, 0, 0, 0.06),
		ShadowNearY:     2,
		ShadowNearBlur:  6,
		Border:          style.RGBA(10, 10, 14, 0.08),
		BorderStrong:    style.RGBA(10, 10, 14, 0.14),
		TextPrimary:     style.RGB(17, 17, 21),
		TextSecondary:   style.RGB(98, 98, 110),
		SubtleHover:     style.RGB(233, 233, 239),
		Accent500:       style.RGB(43, 127, 255),
		Accent600:       style.RGB(21, 93, 252),
		AccentSoft:      style.RGBA(43, 127, 255, 0.12),
		AccentWashStart: style.RGBA(43, 127, 255, 0.04),
		AccentWashEnd:   style.RGBA(43, 127, 255, 0.11),
		TrackBg:         style.RGBA(10, 10, 14, 0.09),
		OkBg:            style.RGBA(22, 163, 74, 0.13),
		OkFg:            style.RGB(21, 128, 61),
		OkWash:          style.RGBA(22, 163, 74, 0.10),
		ErrBg:           style.RGBA(220, 38, 38, 0.12),
		ErrFg:           style.RGB(220, 38, 38),
		KeycapBg:        keycapBg,
		KeycapBorder:    keycapBorder,
	}
}

var cueColorTokenNames = []string{
	"cue.bg",
	"cue.bg+ok_wash",
	"cue.bg+err_bg",
	"cue.border",
	"cue.border_strong",
	"cue.accent_500",
	"cue.accent_600",
	"cue.subtle_hover",
	"cue.ok_bg",
	"cue.err_bg",
	"cue.text_primary",
	"cue.text_secondary",
	"cue.ok_fg",
	"cue.err_fg",
}

// ColorTokenNames returns all canonical cue.* design token names exported by
// PaletteFor for declarative designspec validation.
func ColorTokenNames() []string {
	out := make([]string, len(cueColorTokenNames))
	copy(out, cueColorTokenNames)
	return out
}

// CompositeColorToken resolves a canonical cue.* token over backdrop for the
// given theme, including multi-layer status washes (cue.bg+ok_wash, cue.bg+err_bg).
func CompositeColorToken(dark bool, name string, backdrop style.Color) (style.Color, bool) {
	pal := PaletteFor(dark)
	over := func(fg style.Color) style.Color {
		if fg.A < 255 {
			return fg.Over(backdrop)
		}
		return fg
	}
	switch name {
	case "cue.bg":
		return over(pal.CueBg), true
	case "cue.bg+ok_wash":
		return pal.OkWash.Over(over(pal.CueBg)), true
	case "cue.bg+err_bg":
		return pal.ErrBg.Over(over(pal.CueBg)), true
	case "cue.border":
		return over(pal.CueBorder), true
	case "cue.border_strong":
		return pal.BorderStrong.Over(over(pal.CueBg)), true
	case "cue.accent_500":
		return over(pal.Accent500), true
	case "cue.accent_600":
		return over(pal.Accent600), true
	case "cue.subtle_hover":
		return over(pal.SubtleHover), true
	case "cue.ok_bg":
		return pal.OkBg.Over(over(pal.CueBg)), true
	case "cue.err_bg":
		return pal.ErrBg.Over(over(pal.CueBg)), true
	case "cue.text_primary":
		return over(pal.TextPrimary), true
	case "cue.text_secondary":
		return over(pal.TextSecondary), true
	case "cue.ok_fg":
		return over(pal.OkFg), true
	case "cue.err_fg":
		return over(pal.ErrFg), true
	default:
		return style.Color{}, false
	}
}

// RenderPill renders the shadow-padded Floating Pill for a fixed snapshot.
func RenderPill(state PillState, cb PillCallbacks) {
	RenderLivePill(ui.NewSignal(state), cb)
}

// RenderLivePill binds the mounted capsule to Action and Receive snapshots.
func RenderLivePill(state *ui.Signal[PillState], cb PillCallbacks) {
	c := ui.Current()
	th := *c.Theme()
	th.Background = style.Transparent
	c.SetTheme(&th)
	pal := PaletteFor(th.Dark)

	ui.Row().Key("cue-stage").
		Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Start), style.Justify(style.Center), style.Padding(ShadowPadTop, ShadowPadX, ShadowPadBottom, ShadowPadX)).
		Children(func() {
			ui.Show(func() bool {
				snap := state.Get()
				return actionVisible(snap) || snap.Receive != nil || snap.Send != nil
			}, func() {
				renderCapsule(state, pal, cb)
			})
		})
}

func actionVisible(state PillState) bool {
	return state.Slot != nil && len(state.Slot.Actions) > 0
}

func renderCapsule(state *ui.Signal[PillState], pal Palette, cb PillCallbacks) {
	pill := ui.Row().Key("cue-pill").
		Role(ui.RoleToolbar).
		Label(func() string { return i18n.Translate(state.Get().Language, "快捷操作") }).
		Style(style.Height(PillHeight), style.Padding(5, 6, 5, 6), style.Gap(6), style.Align(style.Center), style.NoShrink(true), style.Radius(PillHeight/2),
			style.Background(pal.CueBg), style.BorderWidth(1), style.BorderColor(pal.CueBorder),
			style.Shadow(
				style.BoxShadow{Y: 1, Color: pal.CueHighlight, Inset: true},
				style.BoxShadow{Y: pal.ShadowFarY, Blur: pal.ShadowFarBlur, Color: pal.ShadowFar},
				style.BoxShadow{Y: pal.ShadowNearY, Blur: pal.ShadowNearBlur, Color: pal.ShadowNear},
			),
			style.Width(func() style.Length {
				snap := state.Get()
				if !actionVisible(snap) || !snap.IsMorphing() {
					return style.Auto
				}
				from := float32(estimateReceivePillWidth(snap.Language, snap.PrevRecv))
				to := float32(estimateActionPillWidth(snap.Language, snap.Slot, snap.Shortcut))
				return style.Px(from + (to-from)*easeOutMorph(snap.MorphT))
			}),
		).
		OnHover(cb.OnHover)

	wash := ui.NewMemo(func() pillWashState {
		snap := state.Get()
		if actionVisible(snap) && snap.IsMorphing() && snap.PrevRecv != nil {
			alpha := 1 - easeOutMorph(clamp01(snap.MorphT/0.78))
			return washStateFromReceive(snap.PrevRecv, alpha, snap.AnimTime)
		}
		if !actionVisible(snap) && snap.Receive != nil {
			return washStateFromReceive(snap.Receive, 1, snap.AnimTime)
		}
		if !actionVisible(snap) && snap.Send != nil {
			return washStateFromSend(snap.Send, 1, snap.AnimTime)
		}
		return pillWashState{}
	})
	pill.Draw(func(p *ui.Painter, r ui.Rect) {
		w := wash.Peek()
		drawTransferWash(p, r, w.kind, w.fraction, w.indeterminate, w.alpha, w.time, pal)
	})
	ui.Watch(wash.Get, func(_, _ pillWashState) { pill.Repaint() })

	if cb.onLayout != nil {
		c := ui.Current()
		id := func() string {
			snap := state.Get()
			if actionVisible(snap) {
				return snap.Slot.CueID
			}
			return ""
		}
		var posted bool
		var bounds ui.Rect
		var layoutID string
		pill.DrawOver(func(*ui.Painter, ui.Rect) {
			nextBounds, nextID := pill.LayoutBounds(), ui.Untrack(id)
			if nextBounds.W <= 0 || nextBounds.H <= 0 || (nextBounds == bounds && nextID == layoutID) {
				return
			}
			bounds, layoutID = nextBounds, nextID
			if posted {
				return
			}
			posted = true
			c.Post(func() {
				posted = false
				cb.onLayout(layoutID, bounds)
			})
		})
		// A new action can occupy the same rectangle as its predecessor.
		ui.Watch(id, func(_, _ string) { pill.Repaint() })
	}

	pill.Children(func() {
		ui.DynamicOn(func() int {
			snap := state.Get()
			switch {
			case actionVisible(snap) && snap.IsMorphing():
				return 2
			case actionVisible(snap):
				return 1
			case snap.Receive == nil && snap.Send != nil:
				return 3
			default:
				return 0
			}
		}, func(mode int) {
			switch mode {
			case 2:
				renderPillMorph(state, pal, cb)
			case 1:
				renderPillActions(state, pal, cb)
			case 3:
				renderPillSend(state, pal)
			default:
				renderPillReceive(state, func(s PillState) *ReceiveSnapshot { return s.Receive }, pal)
			}
		})
		renderPillDismiss(state, pal, cb)
	})
}

func renderPillMorph(state *ui.Signal[PillState], pal Palette, cb PillCallbacks) {
	out := func() float32 { return easeOutMorph(clamp01(state.Get().MorphT / 0.68)) }
	in := func() float32 { return easeOutMorph(clamp01((state.Get().MorphT - 0.12) / 0.88)) }
	ui.Box().Key("cue-morph-body").
		Style(style.Grow(1), style.Height(32), style.Overflow(style.Clip)).
		Children(func() {
			ui.Show(func() bool { return out() < 0.99 }, func() {
				ui.Row().Key("cue-morph-out").
					Style(style.Position(style.Absolute), style.Height(32), style.Align(style.Center),
						style.Opacity(func() float32 { return 1 - out() }),
						style.Y(func() float32 { return -6 * out() }),
						style.Scale(func() float32 { return 1 - 0.02*out() })).
					Children(func() {
						renderPillReceive(state, func(s PillState) *ReceiveSnapshot { return s.PrevRecv }, pal)
					})
			})
			ui.Show(func() bool { return in() > 0.01 }, func() {
				ui.Row().Key("cue-morph-in").
					Style(style.Position(style.Absolute), style.Height(32), style.Align(style.Center),
						style.Opacity(in),
						style.Y(func() float32 { return 7 * (1 - in()) }),
						style.Scale(func() float32 { return 0.98 + 0.02*in() })).
					Children(func() { renderPillActions(state, pal, cb) })
			})
		})
}

func renderPillDismiss(state *ui.Signal[PillState], pal Palette, cb PillCallbacks) {
	cancelReceive := func() bool {
		snap := state.Get()
		return !actionVisible(snap) && snap.Receive != nil && snap.Receive.Phase == ReceivePhaseReceiving
	}
	cancelSend := func() bool {
		snap := state.Get()
		return !actionVisible(snap) && snap.Receive == nil && snap.Send != nil && snap.Send.Phase == SendPhaseSending
	}
	cancel := func() bool { return cancelReceive() || cancelSend() }
	closeHover := ui.NewSignal(false)
	closeBtn := ui.ButtonBase().Key("cue-dismiss").
		Label(func() string {
			snap := state.Get()
			if cancelReceive() {
				return i18n.Translate(snap.Language, "放弃接收")
			}
			if cancelSend() {
				return i18n.Translate(snap.Language, "取消发送")
			}
			return i18n.Translate(snap.Language, "关闭")
		}).
		Style(style.Width(CircularButtonSize), style.Height(CircularButtonSize), style.Radius(CircularButtonSize/2),
			style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Cursor(style.CursorPointer),
			style.Background(func() style.Color {
				if !closeHover.Get() {
					return style.Transparent
				}
				if cancel() {
					return pal.ErrBg
				}
				return pal.SubtleHover
			}),
			style.Pressed(style.Scale(0.95))).
		OnHover(closeHover.Set).
		OnClick(func() { dismissPill(state, cb) })
	type ringState struct {
		progress float32
		alpha    float32
	}
	ring := ui.NewMemo(func() ringState {
		snap := state.Get()
		if !actionVisible(snap) {
			return ringState{}
		}
		alpha := float32(1)
		if snap.IsMorphing() {
			alpha = easeOutMorph(clamp01((snap.MorphT - 0.1) / 0.7))
		}
		return ringState{progress: snap.Progress, alpha: alpha}
	})
	closeBtn.DrawOver(func(p *ui.Painter, r ui.Rect) {
		data := ring.Peek()
		if data.alpha > 0.01 {
			drawCountdownRing(p, r, data.progress, withAlphaMul(pal.Border, data.alpha), withAlphaMul(pal.Accent500, data.alpha))
		}
	})
	ui.Watch(ring.Get, func(_, _ ringState) { closeBtn.Repaint() })
	closeBtn.Children(func() {
		ui.Icon(closeIconSVG()).Key("cue-dismiss-x").
			Style(style.Width(12), style.Height(12), style.NoShrink(true),
				style.TextColor(func() style.Color {
					if !closeHover.Get() {
						return pal.TextSecondary
					}
					if cancel() {
						return pal.ErrFg
					}
					return pal.TextPrimary
				})).
			AccessHidden(true)
	})
}

func dismissPill(state *ui.Signal[PillState], cb PillCallbacks) {
	snap := state.Peek()
	switch {
	case (snap.Receive != nil && snap.Receive.Phase == ReceivePhaseReceiving) && !actionVisible(snap):
		if cb.OnCancelReceive != nil {
			cb.OnCancelReceive(snap.Receive.OperationID)
		} else if cb.OnDismiss != nil {
			cb.OnDismiss("")
		}
	case (snap.Receive == nil && snap.Send != nil && snap.Send.Phase == SendPhaseSending) && !actionVisible(snap):
		if cb.OnCancelSend != nil {
			cb.OnCancelSend(snap.Send.OperationID, snap.Send.RequestID)
		} else if cb.OnDismiss != nil {
			cb.OnDismiss("")
		}
	case actionVisible(snap):
		if cb.OnDismiss != nil {
			cb.OnDismiss(snap.Slot.CueID)
		}
	default:
		if cb.OnDismiss != nil {
			cb.OnDismiss("")
		}
	}
}

// actionTitle leaves plugin titles untouched: they are not catalogue IDs.
func actionTitle(lang string, action api.CueActionItem) string {
	if action.Kind != api.CueActionKindHostOpen {
		return action.Title
	}
	return i18n.Translate(lang, action.Title)
}

func renderPillActions(state *ui.Signal[PillState], pal Palette, cb PillCallbacks) {
	type actionContent struct {
		id       string
		shortcut string
		count    int
		actions  [3]api.CueActionItem
	}
	ui.DynamicOn(func() actionContent {
		snap := state.Get()
		if !actionVisible(snap) {
			return actionContent{}
		}
		content := actionContent{id: snap.Slot.CueID, shortcut: snap.Shortcut}
		content.count = copy(content.actions[:], snap.Slot.Actions)
		for i := range content.actions[:content.count] {
			content.actions[i].Title = actionTitle(snap.Language, content.actions[i])
		}
		return content
	}, func(content actionContent) {
		if content.count == 0 {
			return
		}
		trigger := func(key string) {
			if cb.OnTrigger != nil {
				cb.OnTrigger(content.id, key)
			}
		}
		renderPrimaryAction(content.actions[0], content.shortcut, pal, trigger)
		if content.count > 1 {
			ui.Box().Key("cue-divider").
				Style(style.Width(1), style.Height(DividerHeight), style.Margin(0, 2, 0, 2), style.NoShrink(true), style.Background(pal.BorderStrong))
			for _, action := range content.actions[1:content.count] {
				ui.ButtonBase().Key("cue-sec-"+action.Key).
					Label(action.Title).
					Style(style.Height(PrimaryButtonHeight), style.Padding(0, 10, 0, 10), style.Gap(5), style.Radius(PrimaryButtonHeight/2),
						style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Cursor(style.CursorPointer),
						style.Hover(style.Background(pal.SubtleHover)), style.Pressed(style.Scale(0.98))).
					OnClick(func() { trigger(action.Key) }).
					Children(func() { renderActionLabel(action, pal.TextPrimary, 400) })
			}
		}
	})
}

func renderPrimaryAction(primary api.CueActionItem, shortcut string, pal Palette, trigger func(string)) {
	white := style.RGB(255, 255, 255)
	rightPad := float32(12)
	if shortcut != "" {
		rightPad = 11
	}
	ui.ButtonBase().Key("cue-primary-"+primary.Key).
		Label(primary.Title).
		Style(style.Height(PrimaryButtonHeight), style.Padding(0, rightPad, 0, 12), style.Gap(7), style.Radius(PrimaryButtonHeight/2),
			style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Cursor(style.CursorPointer),
			style.Background(pal.Accent500), style.Hover(style.Background(pal.Accent600)), style.Pressed(style.Scale(0.98))).
		OnClick(func() { trigger(primary.Key) }).
		Children(func() {
			renderActionLabel(primary, white, 500)
			if badge := formatShortcutBadge(shortcut); badge != "" {
				ui.Row().Key("keycap").
					Style(style.Padding(2, 6, 2, 6), style.Radius(999), style.Background(pal.KeycapBg), style.BorderWidth(1),
						style.BorderColor(pal.KeycapBorder), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
					Children(func() {
						ui.Text(badge).Key("keycap-txt").
							Style(style.Font("monospace"), style.FontSize(10.5), style.FontWeight(500), style.TextColor(white), style.SingleLine(true))
					})
			}
		})
}

func renderActionLabel(action api.CueActionItem, ink style.Color, weight int) {
	ui.Icon(actionIconSVG(action.Icon)).Key("ico").
		Style(style.Width(14), style.Height(14), style.TextColor(ink), style.NoShrink(true)).
		AccessHidden(true)
	ui.Text(action.Title).Key("lbl").
		Style(style.FontSize(12.5), style.FontWeight(weight), style.TextColor(ink), style.SingleLine(true))
}

func renderPillReceive(state *ui.Signal[PillState], receive func(PillState) *ReceiveSnapshot, pal Palette) {
	ui.DynamicOn(func() ReceivePhase {
		if recv := receive(state.Get()); recv != nil {
			return recv.Phase
		}
		return 0
	}, func(phase ReceivePhase) {
		badge, ink := pal.AccentSoft, pal.Accent500
		switch phase {
		case ReceivePhaseCompleted:
			badge, ink = pal.OkBg, pal.OkFg
		case ReceivePhaseFailed:
			badge, ink = pal.ErrBg, pal.ErrFg
		}
		renderReceiveLayer(state, receive, phase, badge, ink, pal)
	})
}

func renderReceiveLayer(state *ui.Signal[PillState], receive func(PillState) *ReceiveSnapshot, phase ReceivePhase, badgeBG, ink style.Color, pal Palette) {
	snapshot := ui.NewMemo(func() ReceiveSnapshot {
		if recv := receive(state.Get()); recv != nil {
			return *recv
		}
		return ReceiveSnapshot{}
	})
	receiving := phase == ReceivePhaseReceiving
	ui.Row().Key("cue-recv-layer").
		Style(style.Height(PrimaryButtonHeight), style.Gap(9), style.Padding(0, 4, 0, 0), style.Align(style.Center), style.NoShrink(true)).
		Children(func() {
			badge := ui.Row().Key("cue-recv-badge").
				Style(style.Width(CircularButtonSize), style.Height(CircularButtonSize), style.Radius(CircularButtonSize/2),
					style.Background(badgeBG), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true))
			if phase == ReceivePhaseCompleted {
				badge.Style(style.Scale(1.04))
			}
			badge.Children(func() {
				icon := ui.Icon(receiveStatusIconSVG(phase)).Key("cue-recv-ico").
					Style(style.Width(15), style.Height(15), style.TextColor(ink), style.NoShrink(true)).
					AccessHidden(true)
				if receiving {
					icon.Style(style.Y(func() float32 {
						wave := float32(0.5 * (1 - math.Cos(2*math.Pi*state.Get().AnimTime/1.35)))
						return -1 + 2.5*wave
					}))
				}
			})
			language := ui.NewMemo(func() string { return state.Get().Language })
			ui.Column().Key("cue-recv-info").
				Style(style.MinWidth(196), style.Gap(4), style.Justify(style.Center), style.NoShrink(true)).
				Children(func() {
					ui.Row().Key("cue-recv-top").
						Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Center), style.Justify(style.SpaceBetween)).
						Children(func() {
							ui.Text(func() string {
								r := snapshot.Get()
								return formatReceiveTitle(language.Get(), &r)
							}).Key("cue-recv-title").
								Style(style.FontSize(12.5), style.FontWeight(500), style.TextColor(pal.TextPrimary), style.SingleLine(true))
							ui.Text(func() string {
								r := snapshot.Get()
								return formatReceiveBadgeText(language.Get(), &r)
							}).Key("cue-recv-pct").
								Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(600), style.TextColor(ink), style.SingleLine(true))
						})

					ui.Row().Key("cue-recv-bottom").
						Style(style.Width(style.Fill), style.Height(11), style.Gap(8), style.Align(style.Center)).
						Children(func() {
							type progressState struct {
								fraction      float32
								indeterminate bool
								time          float64
							}
							progress := ui.NewMemo(func() progressState {
								recv := snapshot.Get()
								data := progressState{fraction: recv.Fraction, indeterminate: recv.Indeterminate && receiving}
								if receiving {
									data.time = state.Get().AnimTime
								}
								return data
							})
							track := ui.Box().Key("cue-recv-track").
								Style(style.MinWidth(96), style.Grow(1), style.Height(3.5), style.Radius(2), style.Background(pal.TrackBg)).
								Draw(func(p *ui.Painter, r ui.Rect) {
									data := progress.Peek()
									drawProgressBar(p, r, data.fraction, data.indeterminate, receiving, data.time, ink)
								})
							ui.Watch(progress.Get, func(_, _ progressState) { track.Repaint() })
							bytes := ui.NewMemo(func() string {
								r := snapshot.Get()
								return formatReceiveBytesText(language.Get(), &r)
							})
							ui.Show(func() bool { return bytes.Get() != "" }, func() {
								ui.Text(bytes).Key("cue-recv-bytes").
									Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.TextSecondary), style.SingleLine(true))
							})
						})
				})
		})
}

func renderPillSend(state *ui.Signal[PillState], pal Palette) {
	ui.DynamicOn(func() SendPhase {
		if send := state.Get().Send; send != nil {
			return send.Phase
		}
		return 0
	}, func(phase SendPhase) {
		badge, ink := pal.AccentSoft, pal.Accent500
		switch phase {
		case SendPhaseCompleted:
			badge, ink = pal.OkBg, pal.OkFg
		case SendPhasePartial, SendPhaseFailed:
			badge, ink = pal.ErrBg, pal.ErrFg
		}
		renderSendLayer(state, phase, badge, ink, pal)
	})
}

func renderSendLayer(state *ui.Signal[PillState], phase SendPhase, badgeBG, ink style.Color, pal Palette) {
	snapshot := ui.NewMemo(func() SendSnapshot {
		if send := state.Get().Send; send != nil {
			return *send
		}
		return SendSnapshot{}
	})
	sending := phase == SendPhaseSending
	ui.Row().Key("cue-send-layer").
		Style(style.Height(PrimaryButtonHeight), style.Gap(9), style.Padding(0, 4, 0, 0), style.Align(style.Center), style.NoShrink(true)).
		Children(func() {
			badge := ui.Row().Key("cue-send-badge").
				Style(style.Width(CircularButtonSize), style.Height(CircularButtonSize), style.Radius(CircularButtonSize/2),
					style.Background(badgeBG), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true))
			if phase == SendPhaseCompleted {
				badge.Style(style.Scale(1.04))
			}
			badge.Children(func() {
				icon := ui.Icon(sendStatusIconSVG(phase)).Key("cue-send-ico").
					Style(style.Width(15), style.Height(15), style.TextColor(ink), style.NoShrink(true)).
					AccessHidden(true)
				if sending {
					icon.Style(style.Y(func() float32 {
						wave := float32(0.5 * (1 - math.Cos(2*math.Pi*state.Get().AnimTime/1.35)))
						return 1 - 2.5*wave
					}))
				}
			})
			language := ui.NewMemo(func() string { return state.Get().Language })
			ui.Column().Key("cue-send-info").
				Style(style.MinWidth(196), style.Gap(4), style.Justify(style.Center), style.NoShrink(true)).
				Children(func() {
					ui.Row().Key("cue-send-top").
						Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Center), style.Justify(style.SpaceBetween)).
						Children(func() {
							ui.Text(func() string {
								s := snapshot.Get()
								return formatSendTitle(language.Get(), &s)
							}).Key("cue-send-title").
								Style(style.FontSize(12.5), style.FontWeight(500), style.TextColor(pal.TextPrimary), style.SingleLine(true))
							ui.Text(func() string {
								s := snapshot.Get()
								return formatSendBadgeText(language.Get(), &s)
							}).Key("cue-send-pct").
								Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(600), style.TextColor(ink), style.SingleLine(true))
						})

					ui.Row().Key("cue-send-bottom").
						Style(style.Width(style.Fill), style.Height(11), style.Gap(8), style.Align(style.Center)).
						Children(func() {
							type progressState struct {
								fraction      float32
								indeterminate bool
								time          float64
							}
							progress := ui.NewMemo(func() progressState {
								s := snapshot.Get()
								data := progressState{fraction: s.Fraction, indeterminate: s.Indeterminate && sending}
								if sending {
									data.time = state.Get().AnimTime
								}
								return data
							})
							track := ui.Box().Key("cue-send-track").
								Style(style.MinWidth(96), style.Grow(1), style.Height(3.5), style.Radius(2), style.Background(pal.TrackBg)).
								Draw(func(p *ui.Painter, r ui.Rect) {
									data := progress.Peek()
									drawProgressBar(p, r, data.fraction, data.indeterminate, sending, data.time, ink)
								})
							ui.Watch(progress.Get, func(_, _ progressState) { track.Repaint() })
							bytes := ui.NewMemo(func() string {
								s := snapshot.Get()
								return formatSendBytesText(language.Get(), &s)
							})
							ui.Show(func() bool { return bytes.Get() != "" }, func() {
								ui.Text(bytes).Key("cue-send-bytes").
									Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.TextSecondary), style.SingleLine(true))
							})
						})
				})
		})
}

type pillWashKind uint8

const (
	pillWashNone pillWashKind = iota
	pillWashProgress
	pillWashCompleted
	pillWashFailed
)

type pillWashState struct {
	kind          pillWashKind
	fraction      float32
	indeterminate bool
	alpha         float32
	time          float64
}

func washStateFromReceive(recv *ReceiveSnapshot, alpha float32, animTime float64) pillWashState {
	if recv == nil {
		return pillWashState{}
	}
	w := pillWashState{fraction: recv.Fraction, indeterminate: recv.Indeterminate, alpha: alpha}
	switch recv.Phase {
	case ReceivePhaseCompleted:
		w.kind = pillWashCompleted
	case ReceivePhaseFailed:
		w.kind = pillWashFailed
	default:
		w.kind = pillWashProgress
		if recv.Indeterminate {
			w.time = animTime
		}
	}
	return w
}

func washStateFromSend(send *SendSnapshot, alpha float32, animTime float64) pillWashState {
	if send == nil {
		return pillWashState{}
	}
	w := pillWashState{fraction: send.Fraction, indeterminate: send.Indeterminate, alpha: alpha}
	switch send.Phase {
	case SendPhaseCompleted:
		w.kind = pillWashCompleted
	case SendPhasePartial, SendPhaseFailed:
		w.kind = pillWashFailed
	default:
		w.kind = pillWashProgress
		if send.Indeterminate {
			w.time = animTime
		}
	}
	return w
}

func drawTransferWash(p *ui.Painter, r ui.Rect, kind pillWashKind, frac float32, indeterminate bool, alpha float32, animTime float64, pal Palette) {
	if kind == pillWashNone || alpha <= 0.01 {
		return
	}
	p.Clip(r, PillHeight/2, func() {
		switch kind {
		case pillWashCompleted:
			p.Fill(r, withAlphaMul(pal.OkWash, alpha), 0)
		case pillWashFailed:
			p.Fill(r, withAlphaMul(pal.ErrBg, alpha), 0)
		default:
			if indeterminate {
				// Gliding 45% soft highlight band matching @keyframes washGlide (1.5s).
				cycle := float32(math.Mod(animTime/1.5, 1.0))
				bandW := r.W * 0.45
				x := r.X - bandW + (r.W+bandW)*cycle
				band := ui.Rect{X: x, Y: r.Y, W: bandW, H: r.H}
				mid := withAlphaMul(pal.AccentWashEnd, alpha)
				p.FillGradient(band, ui.LinearGradient{
					Angle: 90,
					Stops: []ui.GradientStop{
						{Color: style.Transparent, At: 0},
						{Color: mid, At: 0.5},
						{Color: style.Transparent, At: 1},
					},
				}, 0)
				return
			}
			w := r.W * clamp01(frac)
			if w <= 0.5 {
				return
			}
			fill := ui.Rect{X: r.X, Y: r.Y, W: w, H: r.H}
			p.FillGradient(fill, ui.LinearGradient{
				Angle: 90,
				From:  withAlphaMul(pal.AccentWashStart, alpha),
				To:    withAlphaMul(pal.AccentWashEnd, alpha),
			}, 0)
		}
	})
}

func drawProgressBar(p *ui.Painter, r ui.Rect, frac float32, indeterminate, receiving bool, animTime float64, barColor style.Color) {
	rad := r.H / 2
	p.Clip(r, rad, func() {
		if indeterminate {
			// Matches @keyframes barIndeterminate (1.25s).
			cycle := float32(math.Mod(animTime/1.25, 1.0))
			w := r.W * (0.34 + 0.08*float32(math.Sin(float64(cycle)*math.Pi)))
			x := r.X - w + (r.W+w)*cycle
			p.Fill(ui.Rect{X: x, Y: r.Y, W: w, H: r.H}, barColor, rad)
			return
		}
		w := r.W * clamp01(frac)
		if w <= 0.5 {
			return
		}
		bar := ui.Rect{X: r.X, Y: r.Y, W: w, H: r.H}
		p.Fill(bar, barColor, rad)
		if receiving && w > 12 {
			// Subtle bright sheen sweeping left-to-right every 1.4s.
			cycle := float32(math.Mod(animTime/1.4, 1.0))
			sheenW := min(w*0.55, 48)
			sx := bar.X - sheenW + (bar.W+sheenW)*cycle
			sheen := ui.Rect{X: sx, Y: bar.Y, W: sheenW, H: bar.H}
			p.Clip(bar, rad, func() {
				p.FillGradient(sheen, ui.LinearGradient{
					Angle: 90,
					Stops: []ui.GradientStop{
						{Color: style.Transparent, At: 0},
						{Color: style.RGBA(255, 255, 255, 0.45), At: 0.5},
						{Color: style.Transparent, At: 1},
					},
				}, 0)
			})
		}
	})
}

// drawCountdownRing paints the 30x30 SVG-equivalent countdown ring from
// prototype/cue.html: cx=15 cy=15 r=13 stroke-width=1.75, starting at 12 o'clock
// clockwise and draining smoothly as ratio approaches 0.
func drawCountdownRing(p *ui.Painter, r ui.Rect, ratio float32, trackColor, progColor style.Color) {
	cx := r.X + r.W/2
	cy := r.Y + r.H/2
	rad := float32(13)
	if minHalf := min(r.W, r.H)/2 - 2; minHalf > 0 && minHalf < rad {
		rad = minHalf
	}
	const strokeW = float32(1.75)

	track := circlePathFromTop(cx, cy, rad)
	p.StrokePath(track, strokeW, trackColor)

	if ratio <= 0.001 {
		return
	}
	if ratio > 1 {
		ratio = 1
	}
	prog := circlePathFromTop(cx, cy, rad).Cap(ui.RoundCap)
	if ratio < 0.999 {
		prog.Trim(0, ratio)
	}
	p.StrokePath(prog, strokeW, progColor)
}

// circlePathFromTop builds a clockwise circular path starting at 12 o'clock
// (cx, cy-r) using standard 4-segment cubic Beziers.
func circlePathFromTop(cx, cy, r float32) *ui.Path {
	const k = float32(0.5522847498)
	kr := k * r
	var path ui.Path
	path.MoveTo(cx, cy-r)
	path.CubeTo(cx+kr, cy-r, cx+r, cy-kr, cx+r, cy)
	path.CubeTo(cx+r, cy+kr, cx+kr, cy+r, cx, cy+r)
	path.CubeTo(cx-kr, cy+r, cx-r, cy+kr, cx-r, cy)
	path.CubeTo(cx-r, cy-kr, cx-kr, cy-r, cx, cy-r)
	path.Close()
	return &path
}

// easeOutMorph approximates cubic-bezier(0.22, 1, 0.36, 1) smoothly on [0, 1].
func easeOutMorph(t float32) float32 {
	t = clamp01(t)
	inv := 1 - t
	return 1 - inv*inv*inv*inv
}

func clamp01(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func withAlphaMul(c style.Color, mul float32) style.Color {
	c.A = uint8(math.Round(float64(c.A) * float64(clamp01(mul))))
	return c
}

func formatShortcutBadge(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.EqualFold(s, "space") {
		return "Space"
	}
	return shortcutkey.DisplayLabel(s)
}

func estimateTextWidth(s string, cjkPx, asciiPx int) int {
	w := 0
	for _, r := range s {
		if r > 0x7f {
			w += cjkPx
		} else {
			w += asciiPx
		}
	}
	return w
}

func estimateActionPillWidth(lang string, slot *api.CueSlot, shortcut string) int {
	if slot == nil || len(slot.Actions) == 0 {
		return 180
	}
	// outer padding (12) + gap before close (6) + 30px close ring + font margin (20)
	w := 68
	for i, a := range slot.Actions {
		if i >= 3 {
			break
		}
		textW := estimateTextWidth(actionTitle(lang, a), 14, 8)
		if i == 0 {
			w += textW + 44 // 12+11 padding + 14 icon + 7 gap
			if badge := formatShortcutBadge(shortcut); badge != "" {
				w += len(badge)*7 + 22 // 7 gap + 12 padding + 2 border + mono text
			}
		} else {
			if i == 1 {
				w += 17 // 6 gap + 2+1+2 sep + 6 gap
			} else {
				w += 6 // gap between secondary buttons
			}
			w += textW + 40 // 10+10 padding + 14 icon + 5 gap
		}
	}
	return clampPillWidth(w)
}

func estimateReceivePillWidth(lang string, recv *ReceiveSnapshot) int {
	if recv == nil {
		return 280
	}
	titleW := estimateTextWidth(formatReceiveTitle(lang, recv), 13, 8)
	pctW := estimateTextWidth(formatReceiveBadgeText(lang, recv), 12, 7)
	topW := titleW + 12 + pctW

	bytesW := estimateTextWidth(formatReceiveBytesText(lang, recv), 11, 7)
	bottomW := 96 + 8 + bytesW
	infoW := max(196, max(topW, bottomW))

	// outer padding(12) + badge(30) + gap(9) + infoW + padRight(4) + gap(6) + close(30) + font margin(16)
	return clampPillWidth(infoW + 107)
}

func estimateSendPillWidth(lang string, send *SendSnapshot) int {
	if send == nil {
		return 280
	}
	titleW := estimateTextWidth(formatSendTitle(lang, send), 13, 8)
	pctW := estimateTextWidth(formatSendBadgeText(lang, send), 12, 7)
	topW := titleW + 12 + pctW

	bytesW := estimateTextWidth(formatSendBytesText(lang, send), 11, 7)
	bottomW := 96 + 8 + bytesW
	infoW := max(196, max(topW, bottomW))

	// outer padding(12) + badge(30) + gap(9) + infoW + padRight(4) + gap(6) + close(30) + font margin(16)
	return clampPillWidth(infoW + 107)
}

func clampPillWidth(w int) int {
	if w < 180 {
		return 180
	}
	if w > 640 {
		return 640
	}
	return w
}

// EstimatePillWidth estimates a conservative capsule width in DIPs for the
// active state (Action Cue, Receive Progress, Send Progress, or the wider of
// the two while morphing so the native window does not jump during the width
// animation).
func EstimatePillWidth(state PillState) int {
	hasAction := state.Slot != nil && len(state.Slot.Actions) > 0
	if hasAction && state.PrevRecv != nil && state.MorphT < 1 {
		return max(
			estimateReceivePillWidth(state.Language, state.PrevRecv),
			estimateActionPillWidth(state.Language, state.Slot, state.Shortcut),
		)
	}
	if hasAction {
		return estimateActionPillWidth(state.Language, state.Slot, state.Shortcut)
	}
	if state.Receive != nil {
		return estimateReceivePillWidth(state.Language, state.Receive)
	}
	if state.Send != nil {
		return estimateSendPillWidth(state.Language, state.Send)
	}
	return 180
}

// WindowSize returns the shadow-padded transparent window dimensions in DIPs.
func WindowSize(state PillState) (width, height int) {
	return EstimatePillWidth(state) + 2*ShadowPadX, PillHeight + ShadowPadTop + ShadowPadBottom
}
