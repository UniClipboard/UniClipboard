package cue

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	// PillHeight is the exact 44 DIP Floating Pill height from prototype/cue.html.
	PillHeight = 44

	// Transparent stage padding around the pill inside the frameless window so
	// the dual-layer drop shadow renders smoothly on all OSes without window-edge
	// clipping or macOS continuous-squircle corner distortion.
	ShadowPadX      = 32
	ShadowPadTop    = 14
	ShadowPadBottom = 42
)

// PillCallbacks receives user interactions from the Floating Pill UI.
type PillCallbacks struct {
	OnTrigger func(cueID, actionKey string)
	OnDismiss func(cueID string)
	OnHover   func(hovered bool)
	onLayout  func(cueID string, bounds ui.Rect)
}

type cuePalette struct {
	cueBg         ui.Color
	cueBorder     ui.Color
	cueHighlight  ui.Color
	shadowFar     ui.Color
	shadowFarY    float32
	shadowFarBlur float32
	shadowNear    ui.Color
	shadowNearY   float32
	shadowNearBlr float32
	border        ui.Color
	borderStrong  ui.Color
	textPrimary   ui.Color
	textSecondary ui.Color
	subtleHover   ui.Color
	accent500     ui.Color
	accent600     ui.Color
}

// paletteFor mirrors the exact Light/Dark CSS variables in prototype/cue.html.
func paletteFor(dark bool) cuePalette {
	if dark {
		return cuePalette{
			cueBg:         ui.RGBA(30, 30, 35, 0.88),
			cueBorder:     ui.RGBA(255, 255, 255, 0.11),
			cueHighlight:  ui.RGBA(255, 255, 255, 0.07),
			shadowFar:     ui.RGBA(0, 0, 0, 0.60),
			shadowFarY:    16,
			shadowFarBlur: 40,
			shadowNear:    ui.RGBA(0, 0, 0, 0.36),
			shadowNearY:   2,
			shadowNearBlr: 8,
			border:        ui.RGBA(255, 255, 255, 0.08),
			borderStrong:  ui.RGBA(255, 255, 255, 0.14),
			textPrimary:   ui.RGB(244, 244, 246),
			textSecondary: ui.RGB(155, 155, 166),
			subtleHover:   ui.RGB(48, 48, 55),
			accent500:     ui.RGB(51, 146, 255),
			accent600:     ui.RGB(31, 116, 245),
		}
	}
	return cuePalette{
		cueBg:         ui.RGBA(255, 255, 255, 0.90),
		cueBorder:     ui.RGBA(10, 10, 14, 0.10),
		cueHighlight:  ui.RGBA(255, 255, 255, 0.95),
		shadowFar:     ui.RGBA(0, 0, 0, 0.11),
		shadowFarY:    12,
		shadowFarBlur: 32,
		shadowNear:    ui.RGBA(0, 0, 0, 0.06),
		shadowNearY:   2,
		shadowNearBlr: 6,
		border:        ui.RGBA(10, 10, 14, 0.08),
		borderStrong:  ui.RGBA(10, 10, 14, 0.14),
		textPrimary:   ui.RGB(17, 17, 21),
		textSecondary: ui.RGB(98, 98, 110),
		subtleHover:   ui.RGB(233, 233, 239),
		accent500:     ui.RGB(43, 127, 255),
		accent600:     ui.RGB(21, 93, 252),
	}
}

// RenderPill renders the 44 DIP full-radius Floating Pill 1:1 with
// prototype/cue.html on a transparent shadow-padded window surface.
// It displays action titles only and never renders clipboard text or URLs.
func RenderPill(c *ui.Context, state PillState, cb PillCallbacks) {
	// Keep the window root genuinely transparent (c.root.bg = ui.Transparent) so
	// only the capsule and its soft drop shadow paint over the OS desktop.
	th := *c.Theme()
	th.Background = ui.Transparent
	c.SetTheme(&th)

	if state.Slot == nil || len(state.Slot.Actions) == 0 {
		return
	}
	pal := paletteFor(th.Dark)
	slot := state.Slot
	primary := slot.Actions[0]
	white := ui.RGB(255, 255, 255)

	var pillHovered, childHovered bool

	// Transparent stage centers the intrinsic-width pill and leaves room for its
	// dual-layer drop shadow without clipping.
	ui.Row(c.Key("cue-stage")).
		Fill().
		AlignItems(ui.Start).
		Justify(ui.Center).
		Padding(ShadowPadTop, ShadowPadX, ShadowPadBottom, ShadowPadX).
		Children(func() {
			pill := ui.Row(c.Key("cue-pill-"+slot.CueID)).
				Height(PillHeight).
				Padding(5, 6, 5, 6).
				Gap(6).
				AlignItems(ui.Center).
				Shrink(0).
				Radius(PillHeight/2).
				Background(pal.cueBg).
				Border(1, pal.cueBorder).
				InsetShadow(0, 1, 0, 0, pal.cueHighlight).
				Shadow(0, pal.shadowFarY, pal.shadowFarBlur, 0, pal.shadowFar).
				Shadow(0, pal.shadowNearY, pal.shadowNearBlr, 0, pal.shadowNear).
				Children(func() {
					// 1. Primary Accent Pill Button (.btn-primary)
					rightPad := float32(12)
					if state.Shortcut != "" {
						rightPad = 11
					}
					primaryBtn := ui.ButtonBase(c.Key("cue-primary-"+primary.Key)).
						Label(primary.Title).
						Height(32).
						Padding(0, rightPad, 0, 12).
						Gap(7).
						Radius(16).
						AlignItems(ui.Center).
						Justify(ui.Center).
						Shrink(0).
						Cursor(ui.CursorPointer)
					if primaryBtn.Hovered() {
						childHovered = true
						primaryBtn.Background(pal.accent600)
					} else {
						primaryBtn.Background(pal.accent500)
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
						if badge := formatShortcutBadge(state.Shortcut); badge != "" {
							ui.Row(c.Key("keycap")).
								Padding(2, 6, 2, 6).
								Radius(999).
								Background(ui.RGBA(255, 255, 255, 0.20)).
								Border(1, ui.RGBA(255, 255, 255, 0.26)).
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
							Size(1, 16).
							Margin(0, 2, 0, 2).
							Shrink(0).
							Background(pal.borderStrong)

						limit := len(slot.Actions)
						if limit > 3 {
							limit = 3
						}
						for _, act := range slot.Actions[1:limit] {
							act := act
							secBtn := ui.ButtonBase(c.Key("cue-sec-"+act.Key)).
								Label(act.Title).
								Height(32).
								Padding(0, 10, 0, 10).
								Gap(5).
								Radius(16).
								AlignItems(ui.Center).
								Justify(ui.Center).
								Shrink(0).
								Cursor(ui.CursorPointer)
							if secBtn.Hovered() {
								childHovered = true
								secBtn.Background(pal.subtleHover)
							}
							if secBtn.Pressed() {
								secBtn.Scale(0.98, 0.98)
							}
							secBtn.Children(func() {
								ui.Icon(c.Key("ico"), actionIconSVG(act.Icon)).
									Size(14, 14).
									TextColor(pal.textPrimary).
									Shrink(0).
									AccessHidden(true)
								ui.Text(c.Key("lbl"), act.Title).
									FontSize(12.5).
									FontWeight(400).
									TextColor(pal.textPrimary).
									SingleLine()
							})
							if secBtn.Clicked() && cb.OnTrigger != nil {
								cb.OnTrigger(slot.CueID, act.Key)
							}
						}
					}

					// 3. Circular Close Button with Live Countdown Ring (.btn-close-ring)
					dismissBtn := ui.ButtonBase(c.Key("cue-dismiss")).
						Label("关闭").
						Size(30, 30).
						Radius(15).
						AlignItems(ui.Center).
						Justify(ui.Center).
						Shrink(0).
						Cursor(ui.CursorPointer)
					closeInk := pal.textSecondary
					if dismissBtn.Hovered() {
						childHovered = true
						dismissBtn.Background(pal.subtleHover)
						closeInk = pal.textPrimary
					}
					if dismissBtn.Pressed() {
						dismissBtn.Scale(0.96, 0.96)
					}
					progress := state.Progress
					dismissBtn.DrawOver(func(p *ui.Painter, r ui.Rect) {
						drawCountdownRing(p, r, progress, pal.border, pal.accent500)
					})
					dismissBtn.Children(func() {
						ui.Icon(c.Key("cue-dismiss-x"), closeIconSVG()).
							Size(12, 12).
							TextColor(closeInk).
							Shrink(0).
							AccessHidden(true)
					})
					if dismissBtn.Clicked() && cb.OnDismiss != nil {
						cb.OnDismiss(slot.CueID)
					}
				})
			pillHovered = pill.Hovered()
			if cb.onLayout != nil {
				bounds := pill.LayoutBounds()
				if bounds.W > 0 && bounds.H > 0 {
					cb.onLayout(slot.CueID, bounds)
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

// EstimatePillWidth estimates a conservative capsule width in DIPs for the
// given action list. Because RenderPill sizes the pill intrinsically inside the
// transparent shadow-padded window, slightly generous estimates never distort
// pill padding while preventing clipping across OS font metrics.
func EstimatePillWidth(state PillState) int {
	if state.Slot == nil || len(state.Slot.Actions) == 0 {
		return 180
	}
	// outer padding (12) + gap before close (6) + 30px close ring + font margin (20)
	w := 68
	for i, a := range state.Slot.Actions {
		if i >= 3 {
			break
		}
		textW := 0
		for _, r := range a.Title {
			if r > 0x7f {
				textW += 14
			} else {
				textW += 8
			}
		}
		if i == 0 {
			w += textW + 44 // 12+11 padding + 14 icon + 7 gap
			if badge := formatShortcutBadge(state.Shortcut); badge != "" {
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
	if w < 180 {
		w = 180
	}
	if w > 640 {
		w = 640
	}
	return w
}

// WindowSize returns the shadow-padded transparent window dimensions in DIPs.
func WindowSize(state PillState) (width, height int) {
	return EstimatePillWidth(state) + 2*ShadowPadX, PillHeight + ShadowPadTop + ShadowPadBottom
}
