package cue

import (
	"math"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/cuehelper"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/app/desktop/internal/keycap"
	api "github.com/uniclipboard/unic/internal/localapi"
)

const (
	PillHeight          = cuehelper.PillHeight
	PrimaryButtonHeight = cuehelper.PrimaryButtonHeight
	CircularButtonSize  = cuehelper.CircularButtonSize
	DividerHeight       = cuehelper.DividerHeight
	ShadowPadX          = cuehelper.ShadowPadX
	ShadowPadTop        = cuehelper.ShadowPadTop
	ShadowPadBottom     = cuehelper.ShadowPadBottom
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

// Palette uses the same tokens for native, standalone and preview surfaces.
type Palette = cuehelper.Palette[style.Color]

func PaletteFor(dark bool) Palette {
	return cuehelper.PaletteFor(dark, style.RGBA)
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
func RenderPill(state cuehelper.PillState, cb PillCallbacks) {
	RenderLivePill(ui.NewSignal(state), cb)
}

// RenderLivePill binds the mounted capsule to Action and Receive snapshots.
func RenderLivePill(state *ui.Signal[cuehelper.PillState], cb PillCallbacks) {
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

func actionVisible(state cuehelper.PillState) bool {
	return state.Slot != nil && len(state.Slot.Actions) > 0
}

func paintedActionID(state cuehelper.PillState) string {
	if state.ActionOpacity() > 0 {
		return state.Slot.CueID
	}
	return ""
}

func activeWash(snap cuehelper.PillState) pillWashState {
	if snap.IsMorphing() {
		alpha := 1 - cuehelper.EaseOutMorph(clamp01(snap.MorphT/0.78))
		return washStateFromReceive(snap.PrevRecv, alpha, snap.AnimTime)
	}
	if !actionVisible(snap) && snap.Receive != nil {
		return washStateFromReceive(snap.Receive, 1, snap.AnimTime)
	}
	if !actionVisible(snap) && snap.Send != nil {
		return washStateFromSend(snap.Send, 1, snap.AnimTime)
	}
	return pillWashState{}
}

func renderCapsule(state *ui.Signal[cuehelper.PillState], pal Palette, cb PillCallbacks) {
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
				return style.Px(float32(state.Get().Width()))
			}),
		).
		OnHover(cb.OnHover)

	wash := ui.NewMemo(func() pillWashState {
		return activeWash(state.Get())
	})
	pill.Draw(func(p *ui.Painter, r ui.Rect) {
		w := wash.Peek()
		drawTransferWash(p, r, w.kind, w.fraction, w.indeterminate, w.alpha, w.time, pal)
	})
	ui.Watch(wash.Get, func(_, _ pillWashState) { pill.Repaint() })

	if cb.onLayout != nil {
		c := ui.Current()
		id := func() string { return paintedActionID(state.Get()) }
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
				ui.Box().Key("cue-action-body").
					Style(style.Grow(1), style.MinWidth(0), style.Height(PrimaryButtonHeight), style.Overflow(style.Clip)).
					Children(func() {
						ui.Row().Key("cue-actions").
							Style(style.Width(actionLayerWidth(state)), style.Height(PrimaryButtonHeight), style.Gap(6), style.Align(style.Center), style.NoShrink(true)).
							Children(func() { renderPillActions(state, pal, cb) })
					})
			case 3:
				renderPillSend(state, pal)
			default:
				renderPillReceive(state, func(s cuehelper.PillState) *cuehelper.ReceiveSnapshot { return s.Receive }, pal)
			}
		})
		renderPillDismiss(state, pal, cb)
	})
}

// Keep the entering controls at their final width inside the moving clip.
func actionLayerWidth(state *ui.Signal[cuehelper.PillState]) func() style.Length {
	const chrome = 2*(6+1) + 6 + CircularButtonSize // padding, border, gap and close button
	return func() style.Length {
		return style.Px(float32(state.Get().TargetWidth() - chrome))
	}
}

func renderPillMorph(state *ui.Signal[cuehelper.PillState], pal Palette, cb PillCallbacks) {
	out := func() float32 { return cuehelper.EaseOutMorph(clamp01(state.Get().MorphT / 0.68)) }
	in := func() float32 { return state.Get().ActionOpacity() }
	ui.Box().Key("cue-morph-body").
		Style(style.Grow(1), style.Height(32), style.Overflow(style.Clip)).
		Children(func() {
			ui.Show(func() bool { return out() < 0.99 }, func() {
				ui.Row().Key("cue-morph-out").
					Style(style.Position(style.Absolute), style.Width(style.Fill), style.Height(32), style.Align(style.Center),
						style.Opacity(func() float32 { return 1 - out() }),
						style.Y(func() float32 { return -6 * out() }),
						style.Scale(func() float32 { return 1 - 0.02*out() })).
					Children(func() {
						renderPillReceive(state, func(s cuehelper.PillState) *cuehelper.ReceiveSnapshot { return s.PrevRecv }, pal)
					})
			})
			ui.Show(func() bool { return in() > 0 }, func() {
				ui.Row().Key("cue-morph-in").
					Style(style.Position(style.Absolute), style.Width(actionLayerWidth(state)), style.Height(32), style.Gap(6), style.Align(style.Center),
						style.Opacity(in),
						style.Y(func() float32 { return 7 * (1 - in()) }),
						style.Scale(func() float32 { return 0.98 + 0.02*in() })).
					Children(func() { renderPillActions(state, pal, cb) })
			})
		})
}

func renderPillDismiss(state *ui.Signal[cuehelper.PillState], pal Palette, cb PillCallbacks) {
	cancelReceive := func() bool {
		snap := state.Get()
		return !actionVisible(snap) && snap.Receive != nil && snap.Receive.Phase == cuehelper.ReceivePhaseReceiving
	}
	cancelSend := func() bool {
		snap := state.Get()
		return !actionVisible(snap) && snap.Receive == nil && snap.Send != nil && snap.Send.Phase == cuehelper.SendPhaseSending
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
			alpha = cuehelper.EaseOutMorph(clamp01((snap.MorphT - 0.1) / 0.7))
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

func dismissPill(state *ui.Signal[cuehelper.PillState], cb PillCallbacks) {
	snap := state.Peek()
	switch {
	case (snap.Receive != nil && snap.Receive.Phase == cuehelper.ReceivePhaseReceiving) && !actionVisible(snap):
		if cb.OnCancelReceive != nil {
			cb.OnCancelReceive(snap.Receive.OperationID)
		} else if cb.OnDismiss != nil {
			cb.OnDismiss("")
		}
	case (snap.Receive == nil && snap.Send != nil && snap.Send.Phase == cuehelper.SendPhaseSending) && !actionVisible(snap):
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

func renderPillActions(state *ui.Signal[cuehelper.PillState], pal Palette, cb PillCallbacks) {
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
			content.actions[i].Title = cuehelper.ActionTitle(snap.Language, content.actions[i])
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
						style.Align(style.Center), style.Justify(style.Center), style.MinWidth(0), style.Cursor(style.CursorPointer),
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
			style.Align(style.Center), style.Justify(style.Center), style.Grow(1), style.MinWidth(0), style.Cursor(style.CursorPointer),
			style.Background(pal.Accent500), style.Hover(style.Background(pal.Accent600)), style.Pressed(style.Scale(0.98))).
		OnClick(func() { trigger(primary.Key) }).
		Children(func() {
			renderActionLabel(primary, white, 500)
			if badge := cuehelper.FormatShortcutBadge(shortcut); badge != "" {
				if keycap.Mac {
					ui.Text(badge).Key("keycap-txt").Style(style.FontSize(11), style.TextColor(white.Alpha(.88)), style.SingleLine(true))
				} else {
					ui.Row().Key("keycap").
						Style(style.Padding(2, 6, 2, 6), style.Radius(999), style.Background(pal.KeycapBg), style.BorderWidth(1),
							style.BorderColor(pal.KeycapBorder), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
						Children(func() {
							ui.Text(badge).Key("keycap-txt").
								Style(style.Font("monospace"), style.FontSize(10.5), style.FontWeight(500), style.TextColor(white), style.SingleLine(true))
						})
				}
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

func renderPillReceive(state *ui.Signal[cuehelper.PillState], receive func(cuehelper.PillState) *cuehelper.ReceiveSnapshot, pal Palette) {
	ui.DynamicOn(func() cuehelper.ReceivePhase {
		if recv := receive(state.Get()); recv != nil {
			return recv.Phase
		}
		return 0
	}, func(phase cuehelper.ReceivePhase) {
		badge, ink := pal.AccentSoft, pal.Accent500
		switch phase {
		case cuehelper.ReceivePhaseCompleted:
			badge, ink = pal.OkBg, pal.OkFg
		case cuehelper.ReceivePhaseFailed:
			badge, ink = pal.ErrBg, pal.ErrFg
		}
		renderReceiveLayer(state, receive, phase, badge, ink, pal)
	})
}

func renderReceiveLayer(state *ui.Signal[cuehelper.PillState], receive func(cuehelper.PillState) *cuehelper.ReceiveSnapshot, phase cuehelper.ReceivePhase, badgeBG, ink style.Color, pal Palette) {
	snapshot := ui.NewMemo(func() cuehelper.ReceiveSnapshot {
		if recv := receive(state.Get()); recv != nil {
			return *recv
		}
		return cuehelper.ReceiveSnapshot{}
	})
	receiving := phase == cuehelper.ReceivePhaseReceiving
	ui.Row().Key("cue-recv-layer").
		Style(style.Height(PrimaryButtonHeight), style.Gap(9), style.Padding(0, 4, 0, 0), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).
		Children(func() {
			badge := ui.Row().Key("cue-recv-badge").
				Style(style.Width(CircularButtonSize), style.Height(CircularButtonSize), style.Radius(CircularButtonSize/2),
					style.Background(badgeBG), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true))
			if phase == cuehelper.ReceivePhaseCompleted {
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
				Style(style.Grow(1), style.MinWidth(0), style.Gap(4), style.Justify(style.Center)).
				Children(func() {
					ui.Row().Key("cue-recv-top").
						Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Center), style.Justify(style.SpaceBetween)).
						Children(func() {
							ui.Text(func() string {
								r := snapshot.Get()
								return cuehelper.FormatReceiveTitle(language.Get(), &r)
							}).Key("cue-recv-title").
								Style(style.FontSize(12.5), style.FontWeight(500), style.TextColor(pal.TextPrimary), style.SingleLine(true), style.MinWidth(0))
							ui.Text(func() string {
								r := snapshot.Get()
								return cuehelper.FormatReceiveBadgeText(language.Get(), &r)
							}).Key("cue-recv-pct").
								Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(600), style.TextColor(ink), style.SingleLine(true), style.NoShrink(true))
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
								Style(style.Width(96), style.Height(3.5), style.Radius(2), style.Background(pal.TrackBg)).
								Draw(func(p *ui.Painter, r ui.Rect) {
									data := progress.Peek()
									drawProgressBar(p, r, data.fraction, data.indeterminate, receiving, data.time, ink)
								})
							ui.Watch(progress.Get, func(_, _ progressState) { track.Repaint() })
							bytes := ui.NewMemo(func() string {
								r := snapshot.Get()
								return cuehelper.FormatReceiveBytesText(language.Get(), &r)
							})
							ui.Show(func() bool { return bytes.Get() != "" }, func() {
								ui.Text(bytes).Key("cue-recv-bytes").
									Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.TextSecondary), style.SingleLine(true))
							})
						})
				})
		})
}

func renderPillSend(state *ui.Signal[cuehelper.PillState], pal Palette) {
	ui.DynamicOn(func() cuehelper.SendPhase {
		if send := state.Get().Send; send != nil {
			return send.Phase
		}
		return 0
	}, func(phase cuehelper.SendPhase) {
		badge, ink := pal.AccentSoft, pal.Accent500
		switch phase {
		case cuehelper.SendPhaseCompleted:
			badge, ink = pal.OkBg, pal.OkFg
		case cuehelper.SendPhasePartial, cuehelper.SendPhaseFailed:
			badge, ink = pal.ErrBg, pal.ErrFg
		}
		renderSendLayer(state, phase, badge, ink, pal)
	})
}

func renderSendLayer(state *ui.Signal[cuehelper.PillState], phase cuehelper.SendPhase, badgeBG, ink style.Color, pal Palette) {
	snapshot := ui.NewMemo(func() cuehelper.SendSnapshot {
		if send := state.Get().Send; send != nil {
			return *send
		}
		return cuehelper.SendSnapshot{}
	})
	sending := phase == cuehelper.SendPhaseSending
	ui.Row().Key("cue-send-layer").
		Style(style.Height(PrimaryButtonHeight), style.Gap(9), style.Padding(0, 4, 0, 0), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).
		Children(func() {
			badge := ui.Row().Key("cue-send-badge").
				Style(style.Width(CircularButtonSize), style.Height(CircularButtonSize), style.Radius(CircularButtonSize/2),
					style.Background(badgeBG), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true))
			if phase == cuehelper.SendPhaseCompleted {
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
				Style(style.Grow(1), style.MinWidth(0), style.Gap(4), style.Justify(style.Center)).
				Children(func() {
					ui.Row().Key("cue-send-top").
						Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Center), style.Justify(style.SpaceBetween)).
						Children(func() {
							ui.Text(func() string {
								s := snapshot.Get()
								return cuehelper.FormatSendTitle(language.Get(), &s)
							}).Key("cue-send-title").
								Style(style.FontSize(12.5), style.FontWeight(500), style.TextColor(pal.TextPrimary), style.SingleLine(true), style.MinWidth(0))
							ui.Text(func() string {
								s := snapshot.Get()
								return cuehelper.FormatSendBadgeText(language.Get(), &s)
							}).Key("cue-send-pct").
								Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(600), style.TextColor(ink), style.SingleLine(true), style.NoShrink(true))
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
								Style(style.Width(96), style.Height(3.5), style.Radius(2), style.Background(pal.TrackBg)).
								Draw(func(p *ui.Painter, r ui.Rect) {
									data := progress.Peek()
									drawProgressBar(p, r, data.fraction, data.indeterminate, sending, data.time, ink)
								})
							ui.Watch(progress.Get, func(_, _ progressState) { track.Repaint() })
							bytes := ui.NewMemo(func() string {
								s := snapshot.Get()
								return cuehelper.FormatSendBytesText(language.Get(), &s)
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

func washStateFromReceive(recv *cuehelper.ReceiveSnapshot, alpha float32, animTime float64) pillWashState {
	if recv == nil {
		return pillWashState{}
	}
	w := pillWashState{fraction: recv.Fraction, indeterminate: recv.Indeterminate, alpha: alpha}
	switch recv.Phase {
	case cuehelper.ReceivePhaseCompleted:
		w.kind = pillWashCompleted
	case cuehelper.ReceivePhaseFailed:
		w.kind = pillWashFailed
	default:
		w.kind = pillWashProgress
		if recv.Indeterminate {
			w.time = animTime
		}
	}
	return w
}

func washStateFromSend(send *cuehelper.SendSnapshot, alpha float32, animTime float64) pillWashState {
	if send == nil {
		return pillWashState{}
	}
	w := pillWashState{fraction: send.Fraction, indeterminate: send.Indeterminate, alpha: alpha}
	switch send.Phase {
	case cuehelper.SendPhaseCompleted:
		w.kind = pillWashCompleted
	case cuehelper.SendPhasePartial, cuehelper.SendPhaseFailed:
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

// WindowSize returns the shadow-padded transparent window dimensions in DIPs.
func WindowSize(state cuehelper.PillState) (width, height int) {
	return cuehelper.EstimatePillWidth(state) + 2*ShadowPadX, PillHeight + ShadowPadTop + ShadowPadBottom
}
