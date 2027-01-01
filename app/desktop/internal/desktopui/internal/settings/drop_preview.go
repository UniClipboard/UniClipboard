package settings

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

func (d *Page) dropPreview(k desktopkit.Kit, strength string) {
	amplitude := map[string]float64{"light": 12, "medium": 18, "strong": 27}[strength]
	c := ui.Current()
	phase := ui.NewSignal(1.5)
	ui.Watch(func() bool { return !c.Preferences().ReduceMotion && d.host.Active() }, func(play, _ bool) {
		if !play {
			phase.Set(1.5)
			return
		}
		start := c.Now()
		var cancel func()
		var tick func()
		tick = func() {
			phase.Set(math.Mod(c.Now().Sub(start).Seconds(), 3))
			cancel = c.After(time.Second/30, tick)
		}
		tick()
		ui.OnCleanup(func() { cancel() })
	})
	reveal := func() float32 {
		t := phase.Get()
		return float32(max(0, min(1, (t-1.1)*5, (2.9-t)*5)))
	}
	accent := k.Color("accent-500")
	ui.Row().Key("drop-preview").AccessHidden(true).Style(s.Height(80), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		ui.Box().Style(s.Width(120), s.Height(76), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Box().Key("radar").Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(120), s.Height(76), s.Opacity(reveal), s.Scale(func() float32 { return .6 + .4*reveal() })).Children(func() {
				for _, size := range []float32{42, 68} {
					ui.Box().Style(s.Position(s.Absolute), s.Width(size), s.Height(size), s.Left(60-size/2), s.Top(38-size/2), s.Radius(size/2), s.BorderWidth(1), s.BorderColor(accent.Alpha(.28)), s.Background(accent.Alpha(.055)))
				}
				for i, icon := range []desktopkit.IconName{desktopkit.IconDesktop, desktopkit.IconPhone} {
					ui.Box().Style(s.Position(s.Absolute), s.Left(5+i*84), s.Top(25), s.Width(26), s.Height(26), s.Radius(13), s.Align(s.Center), s.Justify(s.Center), s.Background(accent)).Children(func() {
						k.Icon(icon, 16).Style(s.TextColor(s.RGB(255, 255, 255)))
					})
				}
			})
			k.Icon(desktopkit.IconFile, 22).Style(s.TextColor(k.Color("text-primary")), s.X(func() float32 {
				t := phase.Get()
				switch {
				case t < .6:
					return float32(-48 + 80*t)
				case t < 1.2:
					return float32(amplitude * math.Sin((t-.6)/.6*4*math.Pi))
				default:
					return 0
				}
			}))
		})
	})
}
