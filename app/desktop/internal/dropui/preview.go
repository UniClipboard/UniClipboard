package dropui

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	eng "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/identity/fingerprint"
)

const PreviewSeconds = 4.4

// Preview demonstrates a drop with synthetic devices and no native drag handlers.
func Preview(k desktopkit.Kit, strength string, now func() float64) {
	amplitude := map[string]float64{"light": 12, "medium": 18, "strong": 27}[strength]
	// Without a shake trigger, start with the radar already open.
	reveal := func() float32 {
		if amplitude == 0 {
			return 1
		}
		return min(ramp(now(), 1.1, .3), 1-ramp(now(), 3.52, .44))
	}
	accent := k.Color("accent-500")
	ui.Row().Key("drop-preview").AccessHidden(true).PassThrough(true).Style(s.Height(108), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		ui.Box().Style(s.Width(252), s.Height(108)).Children(func() {
			ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(252), s.Height(108),
				s.Opacity(reveal), s.Scale(func() float32 { return .8 + .2*reveal() })).Children(func() {
				for _, size := range []float32{100, 72, 44} {
					ui.Box().Style(s.Position(s.Absolute), s.Left(126-size/2), s.Top(54-size/2), s.Width(size), s.Height(size), s.Radius(size/2),
						s.BorderWidth(1), s.BorderColor(accent.Alpha(.21)), s.Background(accent.Alpha(.05)))
				}
				previewDevice(k, eng.DeviceKindComputer, 0, fingerprint.CatFeatures{Coat: 4}, now)
				previewDevice(k, eng.DeviceKindPhone, 176, fingerprint.CatFeatures{Coat: 1, Eyes: 2}, now)
			})
			previewDrag(k, amplitude, now)
		})
	})
}

// ramp eases a transition from zero to one in seconds.
func ramp(t, start, duration float64) float32 {
	u := float32(max(0, min(1, (t-start)/duration)))
	return u * u * (3 - 2*u)
}

func previewDevice(k desktopkit.Kit, kind eng.DeviceKind, left int, cat fingerprint.CatFeatures, now func() float64) {
	target := kind == eng.DeviceKindPhone
	ui.Box().Style(s.Position(s.Absolute), s.Left(left), s.Top(16), s.Width(76), s.Height(76), s.Scale(.84)).Children(func() {
		ui.Box().Style(s.Width(76), s.Height(76), s.Opacity(func() float32 {
			if !target {
				return 1
			}
			return 1 - ramp(now(), 2.95, .18) + ramp(now(), 3.58, .36)
		})).Draw(func(p *ui.Painter, r ui.Rect) { portrait(p, r, cat) }).Children(func() { deviceBadge(k, kind) })
		if target {
			ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(76), s.Height(76), s.Opacity(func() float32 {
				return ramp(now(), 2.25, .16) - ramp(now(), 2.95, .15)
			})).Draw(func(p *ui.Painter, r ui.Rect) { progressRing(p, r, k.Color("accent-500"), 1) })
			ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(76), s.Height(76), s.Scale(func() float32 {
				return ramp(now(), 3, .25) - ramp(now(), 3.58, .36)
			})).Draw(func(p *ui.Painter, r ui.Rect) { drawComplete(p, r, 1, 1) })
		}
	})
}

func previewDrag(k desktopkit.Kit, amplitude float64, now func() float64) {
	origin := float32(0)
	if amplitude != 0 {
		origin = -78
	}
	// Return empty-handed, then pick up the next file before the loop wraps.
	back := func() float32 { return ramp(now(), 3.04, .98) }
	x := func() float32 {
		t := now()
		if amplitude != 0 && t >= .6 && t < 1.2 {
			return float32(amplitude * math.Sin((t-.6)/.6*4*math.Pi))
		}
		return origin*(1-ramp(t, 0, .6)) + 88*ramp(t, 1.7, .82) + (origin-88)*back()
	}
	y := func() float32 {
		u := back()
		return 48 * u * (1 - u)
	}
	file := func() float32 { return 1 - ramp(now(), 2.65, .32) + ramp(now(), 4.02, .30) }
	ui.Box().Style(s.Position(s.Absolute), s.Left(109), s.Top(37), s.Width(34), s.Height(34), s.X(x), s.Y(y)).Children(func() {
		ui.Box().Style(s.Width(34), s.Height(34), s.Radius(9), s.Background(k.Color("accent-500")), s.Align(s.Center), s.Justify(s.Center),
			s.Scale(file), s.Opacity(file)).Children(func() {
			k.Icon(desktopkit.IconFile, 23).Style(s.TextColor(s.RGB(255, 255, 255)))
		})
		ui.Box().Style(s.Position(s.Absolute), s.Left(23), s.Top(22), s.Width(20), s.Height(24)).Draw(func(p *ui.Painter, r ui.Rect) {
			var arrow ui.Path
			x, y := r.X+2, r.Y+2
			arrow.MoveTo(x, y).LineTo(x+14, y+11).LineTo(x+8, y+12).LineTo(x+11, y+19).LineTo(x+7, y+21).LineTo(x+4, y+14).LineTo(x, y+18).Close()
			p.StrokePath(arrow.Join(ui.RoundJoin), 3, s.RGB(255, 255, 255))
			p.FillPath(&arrow, s.RGB(26, 32, 45))
		})
	})
}
