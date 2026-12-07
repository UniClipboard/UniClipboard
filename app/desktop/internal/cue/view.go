package cue

import (
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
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
	OnHover         func(hovered bool)
	onLayout        func(cueID string, bounds ui.Rect)
}

// Palette holds the exact Light/Dark Action Cue design tokens from
// prototype/cue.html and prototype/cue-receive-progress.html so all floating
// Cue pills (Action Cue, Receive Progress, Floating Stack Cue) share a single
// source of truth.
type Palette struct {
	CueBg           ui.Color
	CueBorder       ui.Color
	CueHighlight    ui.Color
	ShadowFar       ui.Color
	ShadowFarY      float32
	ShadowFarBlur   float32
	ShadowNear      ui.Color
	ShadowNearY     float32
	ShadowNearBlur  float32
	Border          ui.Color
	BorderStrong    ui.Color
	TextPrimary     ui.Color
	TextSecondary   ui.Color
	SubtleHover     ui.Color
	Accent500       ui.Color
	Accent600       ui.Color
	AccentSoft      ui.Color
	AccentWashStart ui.Color
	AccentWashEnd   ui.Color
	TrackBg         ui.Color
	OkBg            ui.Color
	OkFg            ui.Color
	OkWash          ui.Color
	ErrBg           ui.Color
	ErrFg           ui.Color
	KeycapBg        ui.Color
	KeycapBorder    ui.Color
}

// PaletteFor returns the exact Light/Dark Action Cue design tokens mirroring
// prototype/cue.html and prototype/cue-receive-progress.html.
func PaletteFor(dark bool) Palette {
	keycapBg := ui.RGBA(255, 255, 255, 0.20)
	keycapBorder := ui.RGBA(255, 255, 255, 0.26)
	if dark {
		return Palette{
			CueBg:           ui.RGBA(30, 30, 35, 0.88),
			CueBorder:       ui.RGBA(255, 255, 255, 0.11),
			CueHighlight:    ui.RGBA(255, 255, 255, 0.07),
			ShadowFar:       ui.RGBA(0, 0, 0, 0.60),
			ShadowFarY:      16,
			ShadowFarBlur:   40,
			ShadowNear:      ui.RGBA(0, 0, 0, 0.36),
			ShadowNearY:     2,
			ShadowNearBlur:  8,
			Border:          ui.RGBA(255, 255, 255, 0.08),
			BorderStrong:    ui.RGBA(255, 255, 255, 0.14),
			TextPrimary:     ui.RGB(244, 244, 246),
			TextSecondary:   ui.RGB(155, 155, 166),
			SubtleHover:     ui.RGB(48, 48, 55),
			Accent500:       ui.RGB(51, 146, 255),
			Accent600:       ui.RGB(31, 116, 245),
			AccentSoft:      ui.RGBA(51, 146, 255, 0.16),
			AccentWashStart: ui.RGBA(51, 146, 255, 0.05),
			AccentWashEnd:   ui.RGBA(51, 146, 255, 0.14),
			TrackBg:         ui.RGBA(255, 255, 255, 0.12),
			OkBg:            ui.RGBA(52, 211, 153, 0.16),
			OkFg:            ui.RGB(52, 211, 153),
			OkWash:          ui.RGBA(52, 211, 153, 0.12),
			ErrBg:           ui.RGBA(248, 113, 113, 0.16),
			ErrFg:           ui.RGB(248, 113, 113),
			KeycapBg:        keycapBg,
			KeycapBorder:    keycapBorder,
		}
	}
	return Palette{
		CueBg:           ui.RGBA(255, 255, 255, 0.90),
		CueBorder:       ui.RGBA(10, 10, 14, 0.10),
		CueHighlight:    ui.RGBA(255, 255, 255, 0.95),
		ShadowFar:       ui.RGBA(0, 0, 0, 0.11),
		ShadowFarY:      12,
		ShadowFarBlur:   32,
		ShadowNear:      ui.RGBA(0, 0, 0, 0.06),
		ShadowNearY:     2,
		ShadowNearBlur:  6,
		Border:          ui.RGBA(10, 10, 14, 0.08),
		BorderStrong:    ui.RGBA(10, 10, 14, 0.14),
		TextPrimary:     ui.RGB(17, 17, 21),
		TextSecondary:   ui.RGB(98, 98, 110),
		SubtleHover:     ui.RGB(233, 233, 239),
		Accent500:       ui.RGB(43, 127, 255),
		Accent600:       ui.RGB(21, 93, 252),
		AccentSoft:      ui.RGBA(43, 127, 255, 0.12),
		AccentWashStart: ui.RGBA(43, 127, 255, 0.04),
		AccentWashEnd:   ui.RGBA(43, 127, 255, 0.11),
		TrackBg:         ui.RGBA(10, 10, 14, 0.09),
		OkBg:            ui.RGBA(22, 163, 74, 0.13),
		OkFg:            ui.RGB(21, 128, 61),
		OkWash:          ui.RGBA(22, 163, 74, 0.10),
		ErrBg:           ui.RGBA(220, 38, 38, 0.12),
		ErrFg:           ui.RGB(220, 38, 38),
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
func CompositeColorToken(dark bool, name string, backdrop ui.Color) (ui.Color, bool) {
	pal := PaletteFor(dark)
	over := func(fg ui.Color) ui.Color {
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
		return ui.Color{}, false
	}
}

// RenderPill renders the 44 DIP full-radius Floating Pill 1:1 with
// prototype/cue.html and prototype/cue-receive-progress.html on a transparent
// shadow-padded window surface. It never renders clipboard text, filenames, or URLs.
func RenderPill(c *ui.Context, state PillState, cb PillCallbacks) {
	// Keep the window root genuinely transparent (c.root.bg = ui.Transparent) so
	// only the capsule and its soft drop shadow paint over the OS desktop.
	th := *c.Theme()
	th.Background = ui.Transparent
	c.SetTheme(&th)

	hasAction := state.Slot != nil && len(state.Slot.Actions) > 0
	hasRecv := state.Receive != nil
	if !hasAction && !hasRecv {
		return
	}
	pal := PaletteFor(th.Dark)

	var pillHovered, childHovered bool
	morphing := hasAction && state.PrevRecv != nil && state.MorphT < 1
	layoutID := ""
	if hasAction {
		layoutID = state.Slot.CueID
	}

	// Transparent stage centers the capsule and leaves room for its dual-layer
	// drop shadow without clipping.
	ui.Row(c.Key("cue-stage")).
		Fill().
		AlignItems(ui.Start).
		Justify(ui.Center).
		Padding(ShadowPadTop, ShadowPadX, ShadowPadBottom, ShadowPadX).
		Children(func() {
			pillKey := "cue-pill"
			if hasAction && !morphing {
				pillKey = "cue-pill-" + state.Slot.CueID
			} else if hasRecv {
				pillKey = "cue-pill-recv-" + state.Receive.OperationID
			}
			pill := ui.Row(c.Key(pillKey)).
				Role(ui.RoleToolbar).
				Label(i18n.Translate(state.Language, "快捷操作")).
				Height(PillHeight).
				Padding(5, 6, 5, 6).
				Gap(6).
				AlignItems(ui.Center).
				Shrink(0).
				Radius(PillHeight/2).
				Background(pal.CueBg).
				Border(1, pal.CueBorder).
				InsetShadow(0, 1, 0, 0, pal.CueHighlight).
				Shadow(0, pal.ShadowFarY, pal.ShadowFarBlur, 0, pal.ShadowFar).
				Shadow(0, pal.ShadowNearY, pal.ShadowNearBlur, 0, pal.ShadowNear)

			// Smoothly interpolate outer pill width during receive -> action morph.
			if morphing {
				ease := easeOutMorph(state.MorphT)
				fromW := float32(estimateReceivePillWidth(state.Language, state.PrevRecv))
				toW := float32(estimateActionPillWidth(state.Slot, state.Shortcut))
				pill.Width(fromW + (toW-fromW)*ease)
			}

			// Ambient left-to-right progress wash clipped inside the 44px pill.
			if hasRecv || morphing {
				washRecv := state.Receive
				washAlpha := float32(1)
				if morphing {
					washRecv = state.PrevRecv
					washAlpha = 1 - easeOutMorph(clamp01(state.MorphT/0.78))
				}
				animTime := state.AnimTime
				pill.Draw(func(p *ui.Painter, r ui.Rect) {
					drawAmbientWash(p, r, washRecv, washAlpha, animTime, pal)
				})
			}

			pill.Children(func() {
				switch {
				case morphing:
					// Cross-fade + micro vertical slide inside clipped body slot.
					outT := easeOutMorph(clamp01(state.MorphT / 0.68))
					inT := easeOutMorph(clamp01((state.MorphT - 0.12) / 0.88))
					ui.Box(c.Key("cue-morph-body")).
						Grow(1).
						Height(32).
						Clip().
						Children(func() {
							if outT < 0.99 {
								ui.Row(c.Key("cue-morph-out")).
									Absolute().
									Height(32).
									AlignItems(ui.Center).
									Opacity(1-outT).
									Translate(0, -6*outT).
									Scale(1-0.02*outT, 1-0.02*outT).
									Children(func() {
										renderReceiveLayer(c, state.Language, state.PrevRecv, state.AnimTime, pal)
									})
							}
							if inT > 0.01 {
								ui.Row(c.Key("cue-morph-in")).
									Absolute().
									Height(32).
									AlignItems(ui.Center).
									Opacity(inT).
									Translate(0, 7*(1-inT)).
									Scale(0.98+0.02*inT, 0.98+0.02*inT).
									Children(func() {
										if renderActionLayer(c, state.Slot, state.Shortcut, pal, cb) {
											childHovered = true
										}
									})
							}
						})
				case hasAction:
					if renderActionLayer(c, state.Slot, state.Shortcut, pal, cb) {
						childHovered = true
					}
				case hasRecv:
					renderReceiveLayer(c, state.Language, state.Receive, state.AnimTime, pal)
				}

				// Persistent 30x30 right close / cancel / countdown ring button.
				cancelMode := !hasAction && hasRecv && state.Receive.Phase == ReceivePhaseReceiving
				ringAlpha := float32(0)
				if hasAction {
					if morphing {
						ringAlpha = easeOutMorph(clamp01((state.MorphT - 0.1) / 0.7))
					} else {
						ringAlpha = 1
					}
				}
				closeLabel := i18n.Translate(state.Language, "关闭")
				if cancelMode {
					closeLabel = i18n.Translate(state.Language, "放弃接收")
				}
				dismissBtn := ui.ButtonBase(c.Key("cue-dismiss")).
					Label(closeLabel).
					Size(CircularButtonSize, CircularButtonSize).
					Radius(CircularButtonSize / 2).
					AlignItems(ui.Center).
					Justify(ui.Center).
					Shrink(0).
					Cursor(ui.CursorPointer)
				closeInk := pal.TextSecondary
				if dismissBtn.Hovered() {
					childHovered = true
					if cancelMode {
						dismissBtn.Background(pal.ErrBg)
						closeInk = pal.ErrFg
					} else {
						dismissBtn.Background(pal.SubtleHover)
						closeInk = pal.TextPrimary
					}
				}
				if dismissBtn.Pressed() {
					dismissBtn.Scale(0.95, 0.95)
				}
				if ringAlpha > 0.01 {
					progress := state.Progress
					trackCol := withAlphaMul(pal.Border, ringAlpha)
					progCol := withAlphaMul(pal.Accent500, ringAlpha)
					dismissBtn.DrawOver(func(p *ui.Painter, r ui.Rect) {
						drawCountdownRing(p, r, progress, trackCol, progCol)
					})
				}
				dismissBtn.Children(func() {
					ui.Icon(c.Key("cue-dismiss-x"), closeIconSVG()).
						Size(12, 12).
						TextColor(closeInk).
						Shrink(0).
						AccessHidden(true)
				})
				if dismissBtn.Clicked() {
					switch {
					case cancelMode && cb.OnCancelReceive != nil:
						cb.OnCancelReceive(state.Receive.OperationID)
					case hasAction && cb.OnDismiss != nil:
						cb.OnDismiss(state.Slot.CueID)
					case !hasAction && cb.OnDismiss != nil:
						cb.OnDismiss("")
					}
				}
			})
			pillHovered = pill.Hovered()
			if cb.onLayout != nil {
				bounds := pill.LayoutBounds()
				if bounds.W > 0 && bounds.H > 0 {
					cb.onLayout(layoutID, bounds)
				} else {
					// LayoutBounds reports the previous frame.
					c.After(time.Millisecond)
				}
			}
		})

	if cb.OnHover != nil {
		cb.OnHover(pillHovered || childHovered)
	}
}

func renderActionLayer(c *ui.Context, slot *api.CueSlot, shortcut string, pal Palette, cb PillCallbacks) (hovered bool) {
	primary := slot.Actions[0]
	white := ui.RGB(255, 255, 255)

	// 1. Primary Accent Pill Button (.btn-primary)
	rightPad := float32(12)
	if shortcut != "" {
		rightPad = 11
	}
	primaryBtn := ui.ButtonBase(c.Key("cue-primary-"+primary.Key)).
		Label(primary.Title).
		Height(PrimaryButtonHeight).
		Padding(0, rightPad, 0, 12).
		Gap(7).
		Radius(PrimaryButtonHeight / 2).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Shrink(0).
		Cursor(ui.CursorPointer)
	if primaryBtn.Hovered() {
		hovered = true
		primaryBtn.Background(pal.Accent600)
	} else {
		primaryBtn.Background(pal.Accent500)
	}
	if primaryBtn.Pressed() {
		primaryBtn.Scale(0.98, 0.98)
	}
	primaryBtn.Children(func() {
		ui.Icon(c.Key("ico"), actionIconSVG(primary.Icon)).
			Size(14, 14).
			TextColor(white).
			Shrink(0).
			AccessHidden(true)
		ui.Text(c.Key("lbl"), primary.Title).
			FontSize(12.5).
			FontWeight(500).
			TextColor(white).
			SingleLine()
		if badge := formatShortcutBadge(shortcut); badge != "" {
			ui.Row(c.Key("keycap")).
				Padding(2, 6, 2, 6).
				Radius(999).
				Background(pal.KeycapBg).
				Border(1, pal.KeycapBorder).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Shrink(0).
				Children(func() {
					ui.Text(c.Key("keycap-txt"), badge).
						Font("monospace").
						FontSize(10.5).
						FontWeight(500).
						TextColor(white).
						SingleLine()
				})
		}
	})
	if primaryBtn.Clicked() && cb.OnTrigger != nil {
		cb.OnTrigger(slot.CueID, primary.Key)
	}

	// 2. Hairline Vertical Divider (.sep) + up to 2 Ghost Secondary Buttons (.btn-sec)
	if len(slot.Actions) > 1 {
		ui.Box(c.Key("cue-divider")).
			Size(1, DividerHeight).
			Margin(0, 2, 0, 2).
			Shrink(0).
			Background(pal.BorderStrong)

		limit := min(len(slot.Actions), 3)
		for _, act := range slot.Actions[1:limit] {
			secBtn := ui.ButtonBase(c.Key("cue-sec-"+act.Key)).
				Label(act.Title).
				Height(PrimaryButtonHeight).
				Padding(0, 10, 0, 10).
				Gap(5).
				Radius(PrimaryButtonHeight / 2).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Shrink(0).
				Cursor(ui.CursorPointer)
			if secBtn.Hovered() {
				hovered = true
				secBtn.Background(pal.SubtleHover)
			}
			if secBtn.Pressed() {
				secBtn.Scale(0.98, 0.98)
			}
			secBtn.Children(func() {
				ui.Icon(c.Key("ico"), actionIconSVG(act.Icon)).
					Size(14, 14).
					TextColor(pal.TextPrimary).
					Shrink(0).
					AccessHidden(true)
				ui.Text(c.Key("lbl"), act.Title).
					FontSize(12.5).
					FontWeight(400).
					TextColor(pal.TextPrimary).
					SingleLine()
			})
			if secBtn.Clicked() && cb.OnTrigger != nil {
				cb.OnTrigger(slot.CueID, act.Key)
			}
		}
	}
	return hovered
}

func renderReceiveLayer(c *ui.Context, lang string, recv *ReceiveSnapshot, animTime float64, pal Palette) {
	if recv == nil {
		return
	}
	badgeBg, badgeFg := pal.AccentSoft, pal.Accent500
	pctFg := pal.Accent500
	barFg := pal.Accent500
	switch recv.Phase {
	case ReceivePhaseCompleted:
		badgeBg, badgeFg = pal.OkBg, pal.OkFg
		pctFg = pal.OkFg
		barFg = pal.OkFg
	case ReceivePhaseFailed:
		badgeBg, badgeFg = pal.ErrBg, pal.ErrFg
		pctFg = pal.ErrFg
		barFg = pal.ErrFg
	}

	title := formatReceiveTitle(lang, recv)
	pctText := formatReceiveBadgeText(lang, recv)
	bytesText := formatReceiveBytesText(lang, recv)

	ui.Row(c.Key("cue-recv-layer")).
		Height(PrimaryButtonHeight).
		Gap(9).
		Padding(0, 4, 0, 0).
		AlignItems(ui.Center).
		Shrink(0).
		Children(func() {
			// Left 30x30 circular status badge (.recv-badge)
			badge := ui.Row(c.Key("cue-recv-badge")).
				Size(CircularButtonSize, CircularButtonSize).
				Radius(CircularButtonSize / 2).
				Background(badgeBg).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Shrink(0)
			if recv.Phase == ReceivePhaseCompleted {
				badge.Scale(1.04, 1.04)
			}
			badge.Children(func() {
				ico := ui.Icon(c.Key("cue-recv-ico"), receiveStatusIconSVG(recv.Phase)).
					Size(15, 15).
					TextColor(badgeFg).
					Shrink(0).
					AccessHidden(true)
				if recv.Phase == ReceivePhaseReceiving {
					// Subtle downward nudge matching @keyframes arrowNudge (1.35s).
					wave := float32(0.5 * (1 - math.Cos(2*math.Pi*animTime/1.35)))
					ico.Translate(0, -1+2.5*wave)
				}
			})

			// 2-line compact info stack (.recv-info)
			ui.Column(c.Key("cue-recv-info")).
				MinWidth(196).
				Gap(4).
				Justify(ui.Center).
				Shrink(0).
				Children(func() {
					// Top row: Title + tabular percentage / status
					ui.Row(c.Key("cue-recv-top")).
						FillWidth().
						Gap(12).
						AlignItems(ui.Center).
						Justify(ui.SpaceBetween).
						Children(func() {
							ui.Text(c.Key("cue-recv-title"), title).
								FontSize(12.5).
								FontWeight(500).
								TextColor(pal.TextPrimary).
								SingleLine()
							ui.Text(c.Key("cue-recv-pct"), pctText).
								Font("monospace").
								FontSize(11).
								FontWeight(600).
								TextColor(pctFg).
								SingleLine()
						})

					// Bottom row: 3.5px rounded progress track + byte detail
					ui.Row(c.Key("cue-recv-bottom")).
						FillWidth().
						Height(11).
						Gap(8).
						AlignItems(ui.Center).
						Children(func() {
							frac := recv.Fraction
							indet := recv.Indeterminate && recv.Phase == ReceivePhaseReceiving
							receiving := recv.Phase == ReceivePhaseReceiving
							ui.Box(c.Key("cue-recv-track")).
								MinWidth(96).
								Grow(1).
								Height(3.5).
								Radius(2).
								Background(pal.TrackBg).
								Draw(func(p *ui.Painter, r ui.Rect) {
									drawProgressBar(p, r, frac, indet, receiving, animTime, barFg)
								})
							if bytesText != "" {
								ui.Text(c.Key("cue-recv-bytes"), bytesText).
									Font("monospace").
									FontSize(10.5).
									TextColor(pal.TextSecondary).
									SingleLine()
							}
						})
				})
		})
}

func drawAmbientWash(p *ui.Painter, r ui.Rect, recv *ReceiveSnapshot, alpha float32, animTime float64, pal Palette) {
	if recv == nil || alpha <= 0.01 {
		return
	}
	p.Clip(r, PillHeight/2, func() {
		switch recv.Phase {
		case ReceivePhaseCompleted:
			p.Fill(r, withAlphaMul(pal.OkWash, alpha), 0)
		case ReceivePhaseFailed:
			p.Fill(r, withAlphaMul(pal.ErrBg, alpha), 0)
		default:
			if recv.Indeterminate {
				// Gliding 45% soft highlight band matching @keyframes washGlide (1.5s).
				cycle := float32(math.Mod(animTime/1.5, 1.0))
				bandW := r.W * 0.45
				x := r.X - bandW + (r.W+bandW)*cycle
				band := ui.Rect{X: x, Y: r.Y, W: bandW, H: r.H}
				mid := withAlphaMul(pal.AccentWashEnd, alpha)
				p.FillGradient(band, ui.LinearGradient{
					Angle: 90,
					Stops: []ui.GradientStop{
						{Color: ui.Transparent, At: 0},
						{Color: mid, At: 0.5},
						{Color: ui.Transparent, At: 1},
					},
				}, 0)
				return
			}
			w := r.W * clamp01(recv.Fraction)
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

func drawProgressBar(p *ui.Painter, r ui.Rect, frac float32, indeterminate, receiving bool, animTime float64, barColor ui.Color) {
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
						{Color: ui.Transparent, At: 0},
						{Color: ui.RGBA(255, 255, 255, 0.45), At: 0.5},
						{Color: ui.Transparent, At: 1},
					},
				}, 0)
			})
		}
	})
}

// drawCountdownRing paints the 30x30 SVG-equivalent countdown ring from
// prototype/cue.html: cx=15 cy=15 r=13 stroke-width=1.75, starting at 12 o'clock
// clockwise and draining smoothly as ratio approaches 0.
func drawCountdownRing(p *ui.Painter, r ui.Rect, ratio float32, trackColor, progColor ui.Color) {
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

func withAlphaMul(c ui.Color, mul float32) ui.Color {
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
	return s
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

func estimateActionPillWidth(slot *api.CueSlot, shortcut string) int {
	if slot == nil || len(slot.Actions) == 0 {
		return 180
	}
	// outer padding (12) + gap before close (6) + 30px close ring + font margin (20)
	w := 68
	for i, a := range slot.Actions {
		if i >= 3 {
			break
		}
		textW := estimateTextWidth(a.Title, 14, 8)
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
// active state (Action Cue, Receive Progress, or the wider of the two while
// morphing so the native window does not jump during the width animation).
func EstimatePillWidth(state PillState) int {
	hasAction := state.Slot != nil && len(state.Slot.Actions) > 0
	if hasAction && state.PrevRecv != nil && state.MorphT < 1 {
		return max(
			estimateReceivePillWidth(state.Language, state.PrevRecv),
			estimateActionPillWidth(state.Slot, state.Shortcut),
		)
	}
	if hasAction {
		return estimateActionPillWidth(state.Slot, state.Shortcut)
	}
	if state.Receive != nil {
		return estimateReceivePillWidth(state.Language, state.Receive)
	}
	return 180
}

// WindowSize returns the shadow-padded transparent window dimensions in DIPs.
func WindowSize(state PillState) (width, height int) {
	return EstimatePillWidth(state) + 2*ShadowPadX, PillHeight + ShadowPadTop + ShadowPadBottom
}
