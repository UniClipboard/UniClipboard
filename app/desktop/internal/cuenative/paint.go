package cuenative

import (
	"math"
	"runtime"
	"strings"

	"github.com/uniclipboard/unic/app/desktop/internal/cueview"
	cuemodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cue"
)

// Straight RGBA, independent of the native bitmap's byte order.
type ink uint32

func rgba(r, g, b uint8, a float32) ink {
	return ink(r)<<24 | ink(g)<<16 | ink(b)<<8 | ink(a*255+.5)
}
func (v ink) fade(a float32) ink {
	return v&0xffffff00 | ink(float32(v&255)*a+.5)
}

func (w *surface) paint(g canvas, countdown bool) {
	if w.card != nil {
		w.paintCard(g, countdown)
		return
	}
	s, p := w.state, w.colors
	g.box(0, 0, w.width, height, radius, 0, p.CueBg)
	action, transfer := s.ActionOpacity(), float32(1)
	recv := s.Receive
	if s.IsMorphing() {
		recv = s.PrevRecv
		transfer = 1 - cuemodel.EaseOutMorph(s.MorphT/.68)
	}
	if transfer > 0 && (recv != nil || s.Send != nil) {
		w.paintTransfer(g, recv, transfer)
	}
	if !countdown && action > 0 && s.Slot != nil {
		w.paintActions(g, action)
	}
	g.box(.5, .5, w.width-1, height-1, radius-.5, 1, p.CueBorder)
	w.paintDismiss(g, action)
}

func (w *surface) paintActions(g canvas, alpha float32) {
	p := w.colors
	if float64(cueview.TargetWidth(w.state)) > w.width {
		g.clipActions(w.controls[dismiss].x - 6)
		defer g.endClip()
	}
	for i, act := range w.state.Slot.Actions[:min(dismiss, len(w.state.Slot.Actions))] {
		r := w.controls[i]
		if r.w == 0 {
			continue
		}
		r.w = r.contentWidth
		color := p.TextPrimary
		if i == 0 {
			color = 0xffffffff
			bg := p.Accent500
			if w.hot == i {
				bg = p.Accent600
			}
			g.box(r.x, 6, r.w, button, button/2, 0, bg.fade(alpha))
			if w.hot == i && w.pressed == i {
				g.box(r.x, 6, r.w, button, button/2, 0, rgba(0, 0, 0, .12*alpha))
			}
			if key := cueview.FormatShortcutBadge(w.state.Shortcut); key != "" {
				r.w -= w.paintKey(g, r, key, alpha)
			}
		} else {
			if i == 1 {
				g.box(r.x-9, 14, 1, cueview.DividerHeight, 0, 0, p.BorderStrong.fade(alpha))
			}
			if w.hot == i {
				g.box(r.x, 6, r.w, button, button/2, 0, p.SubtleHover.fade(alpha))
				if w.pressed == i {
					g.box(r.x, 6, r.w, button, button/2, 0, p.Border.fade(alpha))
				}
			}
		}
		color = color.fade(alpha)
		title := cueview.ActionTitle(w.state.Language, act)
		labelWidth := float64(cueview.EstimateTextWidth(title, 13, 7))
		left := max(9.0, (r.w-labelWidth-20)/2)
		if r.w >= 60 {
			paintIcon(g, act.Icon, r.x+left+7, 22, color)
			g.label(title, r.x+left+20, 22, r.w-left-27, 12.5, color, false)
		} else {
			g.label(title, r.x+3, 22, r.w-6, 12, color, true)
		}
	}
}

func (w *surface) paintKey(g canvas, r control, key string, alpha float32) float64 {
	width := float64(cueview.ShortcutWidth(key))
	if r.w-width < 65 {
		return 0
	}
	x := r.x + r.w - width - 9
	if runtime.GOOS == "darwin" {
		g.label(key, x, 22, width, 11, ink(0xffffffff).fade(alpha*.88), true)
		return width + 7
	}
	g.box(x, 13, width, 18, 9, 0, w.colors.KeycapBg.fade(alpha))
	g.box(x+.5, 13.5, width-1, 17, 8.5, 1, w.colors.KeycapBorder.fade(alpha))
	g.label(key, x+3, 22, width-6, 10.5, ink(0xffffffff).fade(alpha), true)
	return width + 7
}

func (w *surface) paintDismiss(g canvas, alpha float32) {
	p, s := w.colors, w.state
	x := w.width - 21
	cross := p.TextSecondary
	if w.hot == dismiss {
		bg := p.SubtleHover
		cross = p.TextPrimary
		if (s.IsReceiveMode() && s.Receive.Phase == cuemodel.ReceivePhaseReceiving) || (s.IsSendMode() && s.Send.Phase == cuemodel.SendPhaseSending) {
			bg, cross = p.ErrBg, p.ErrFg
		}
		g.box(x-15, 7, 30, 30, 15, 0, bg)
	}
	if s.Slot != nil {
		g.arc(x, 22, 13.5, 1, p.Border.fade(alpha))
		g.arc(x, 22, 13.5, float64(s.Progress), p.Accent500.fade(alpha))
	}
	g.line(x-3.5, 18.5, x+3.5, 25.5, cross)
	g.line(x+3.5, 18.5, x-3.5, 25.5, cross)
}

type transferLabel struct {
	title, detail, badge, icon  string
	fraction                    float64
	indeterminate, done, failed bool
}

func (w *surface) transfer(recv *cuemodel.ReceiveSnapshot) transferLabel {
	lang := w.state.Language
	if recv != nil {
		return transferLabel{
			title: cueview.FormatReceiveTitle(lang, recv), detail: cueview.FormatReceiveBytesText(lang, recv), badge: cueview.FormatReceiveBadgeText(lang, recv), icon: "download",
			fraction: float64(recv.Fraction), indeterminate: recv.Indeterminate, done: recv.Phase == cuemodel.ReceivePhaseCompleted, failed: recv.Phase == cuemodel.ReceivePhaseFailed,
		}
	}
	send := w.state.Send
	return transferLabel{
		title: cueview.FormatSendTitle(lang, send), detail: cueview.FormatSendBytesText(lang, send), badge: cueview.FormatSendBadgeText(lang, send), icon: "upload",
		fraction: float64(send.Fraction), indeterminate: send.Indeterminate, done: send.Phase == cuemodel.SendPhaseCompleted, failed: send.Phase == cuemodel.SendPhaseFailed || send.Phase == cuemodel.SendPhasePartial,
	}
}

func (w *surface) paintTransfer(g canvas, recv *cuemodel.ReceiveSnapshot, alpha float32) {
	p := w.colors
	t := w.transfer(recv)
	bg, fg, wash := p.AccentSoft, p.Accent500, p.AccentWashEnd
	x, width := 0.0, w.width*t.fraction
	switch {
	case t.done:
		t.icon, bg, fg, wash, width = "check", p.OkBg, p.OkFg, p.OkWash, w.width
	case t.failed:
		t.icon, bg, fg, wash, width = "alert", p.ErrBg, p.ErrFg, p.ErrBg, w.width
	case t.indeterminate:
		width = .45 * w.width
		x = math.Mod(w.state.AnimTime/1.5, 1)*(w.width+width) - width
	}
	if width > 0 {
		g.box(x, 0, width, height, 0, 0, wash.fade(alpha))
	}
	g.box(6, 7, closeSize, closeSize, closeSize/2, 0, bg.fade(alpha))
	paintIcon(g, t.icon, 21, 22, fg.fade(alpha))
	available := w.width - 45 - 46
	badge := min(available*.45, float64(cueview.EstimateTextWidth(t.badge, 12, 7)+4))
	g.label(t.title, 45, 14, available-badge-5, 12.5, p.TextPrimary.fade(alpha), false)
	g.label(t.badge, 45+available-badge, 14, badge, 11, fg.fade(alpha), true)
	bar := min(96.0, available*.48)
	g.box(45, 29, bar, 4, 2, 0, p.TrackBg.fade(alpha))
	start, end := 0.0, bar*t.fraction
	if t.indeterminate && !t.done && !t.failed {
		step := math.Mod(w.state.AnimTime/1.25, 1)
		tail := bar * (.34 + .08*math.Sin(step*math.Pi))
		start = step*(bar+tail) - tail
		start, end = max(0, start), min(bar, start+tail)
	}
	if end > start {
		g.box(45+start, 29, end-start, 4, min(2, (end-start)/2), 0, fg.fade(alpha))
	}
	g.label(t.detail, 53+bar, 30, available-bar-8, 10.5, p.TextSecondary.fade(alpha), false)
}

// Action glyphs use only the fixed host icon vocabulary. Never parse plugin
// markup, load a font package or resolve a path supplied by an action.
func paintIcon(g canvas, name string, x, y float64, c ink) {
	path := func(points ...float64) {
		for i := 2; i < len(points); i += 2 {
			g.line(x+points[i-2], y+points[i-1], x+points[i], y+points[i+1], c)
		}
	}
	name = strings.ToLower(strings.TrimSpace(name))
	switch name {
	case "check":
		path(-5, 0, -1, 4, 6, -4)
	case "alert":
		g.box(x-6, y-6, 12, 12, 6, 1.4, c)
		path(0, -3, 0, 0)
		path(0, 3, 0, 3.1)
	case "upload", "download":
		k := 1.0
		if name == "upload" {
			k = -1
		}
		path(0, -5*k, 0, 4*k)
		path(-4, 0, 0, 4*k, 4, 0)
		path(-6, 6, 6, 6)
	case "folder", "folder-open":
		path(-6, 5, -6, -5, -2, -5, 0, -3, 6, -3, 6, 5, -6, 5)
	case "app", "app-window":
		g.box(x-6, y-5, 12, 10, 2, 1.3, c)
		path(-6, -1, 6, -1)
		path(-2, 0, -2, 5)
	case "file", "file-text":
		path(-4, 6, -4, -6, 1, -6, 5, -2, 5, 6, -4, 6)
		path(1, -6, 1, -2, 5, -2)
	case "copy":
		g.box(x-2, y-2, 8, 8, 1, 1.4, c)
		path(-5, 2, -6, 1, -6, -6, 1, -6, 2, -5)
	case "mail":
		g.box(x-6, y-5, 12, 10, 1.5, 1.4, c)
		path(-6, -4, 0, 1, 6, -4)
	case "globe":
		g.box(x-6, y-6, 12, 12, 6, 1.3, c)
		g.box(x-2, y-6, 4, 12, 2, 1.2, c)
		path(-6, 0, 6, 0)
	case "text":
		path(-5, -3, -5, -5, 5, -5, 5, -3)
		path(0, -5, 0, 5)
		path(-2, 5, 2, 5)
	case "code":
		path(-2, -4, -6, 0, -2, 4)
		path(2, -4, 6, 0, 2, 4)
	case "share":
		path(-5, 0, -5, 5, 5, 5, 5, 0)
		path(-3, -3, 0, -6, 3, -3)
		path(0, -6, 0, 2)
	case "qr":
		g.box(x-6, y-6, 4, 4, 0, 1.3, c)
		g.box(x+2, y-6, 4, 4, 0, 1.3, c)
		g.box(x-6, y+2, 4, 4, 0, 1.3, c)
		path(2, 2, 5, 2, 5, 6)
		path(2, 5, 2, 6)
	default:
		path(1, -6, 6, -6, 6, -1)
		path(-1, 1, 6, -6)
		path(-1, -4, -6, -4, -6, 6, 4, 6, 4, 1)
	}
}
