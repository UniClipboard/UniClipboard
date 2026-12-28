package desktopui

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	mapPulseTravel = 1650 * time.Millisecond
	mapPulsePeriod = 2100 * time.Millisecond
)

// Keep the phase across zoom and status refreshes. Focusing a connection
// ends the initial overview, even if the pointer then leaves the map.
type mapPulseClock struct {
	start time.Time
	focus string
}

func (c *mapPulseClock) render(f *mapScene, focus string) {
	ctx := ui.Current()
	if c.focus != focus {
		c.focus, c.start = focus, ctx.Now()
		if focus == "" {
			c.start = time.Time{}
		}
	}
	start := c.start
	// One pass on entry, two on focus. A parked pointer should go idle.
	lastPass := time.Duration(0)
	if focus != "" {
		lastPass = mapPulsePeriod
	} else if f.layout.Dense || start.IsZero() {
		return
	}
	if ctx.Now().Sub(start) >= lastPass+mapPulsePeriod {
		return
	}
	active, hidden := ctx.WindowActive(), ctx.WindowHidden()
	ui.Show(func() bool {
		return active.Get() && !hidden.Get() && !ctx.Preferences().ReduceMotion
	}, func() {
		for _, l := range f.links {
			if l.gear && l.forward && l.on && !l.channel && (focus == "" || l.id == focus) {
				l.pulse(start, lastPass, f.scale)
			}
		}
	})
}

// A pulse illustrates the configured direction, independent of traffic.
// Keep its repaint bounds local to the lane and leave hit testing to the map.
func (l mapLink) pulse(start time.Time, lastPass time.Duration, scale float32) {
	dx, dy := l.b.X-l.a.X, l.b.Y-l.a.Y
	length := float32(math.Hypot(float64(dx), float64(dy)))
	if length < 1 {
		return
	}
	radius := max(2.8, min(5, 3.8*scale))
	pad := radius * 2
	left, top := min(l.a.X, l.b.X)-pad, min(l.a.Y, l.b.Y)-pad
	right, bottom := max(l.a.X, l.b.X)+pad, max(l.a.Y, l.b.Y)+pad
	// Stagger the two heads so they do not both pass under the gears at once.
	if !l.send {
		start = start.Add(360 * time.Millisecond)
	}
	ui.Box().PassThrough(true).AccessHidden(true).Style(s.Position(s.Absolute),
		s.Left(left), s.Top(top), s.Width(right-left), s.Height(bottom-top)).
		Draw(func(p *ui.Painter, r ui.Rect) {
			elapsed := p.Now().Sub(start)
			if elapsed >= lastPass+mapPulseTravel {
				return
			}
			if elapsed < 0 {
				p.RepaintAfter(-elapsed)
				return
			}
			elapsed %= mapPulsePeriod
			if elapsed >= mapPulseTravel {
				p.RepaintAfter(mapPulsePeriod - elapsed)
				return
			}
			p.AnimationFrameRate(30)
			t := float32(elapsed) / float32(mapPulseTravel)
			head := mapPoint{r.X + (l.a.X - left) + dx*t, r.Y + (l.a.Y - top) + dy*t}
			alpha := min(1, t*8, (1-t)*8)
			trail := min(t, radius*6/length)
			for i := 10; i > 0; i-- {
				u := float32(i) / 11
				point := mapPoint{head.X - dx*trail*u, head.Y - dy*trail*u}
				mapPulseDot(p, point, radius*(.85-.5*u), l.color.Alpha(alpha*(1-u)*.75))
			}
			mapPulseDot(p, head, pad, l.color.Alpha(alpha*.18))
			mapPulseDot(p, head, radius, l.color.Alpha(alpha))
			mapPulseDot(p, head, radius*.48, s.RGB(255, 255, 255).Alpha(alpha))
		})
}

func mapPulseDot(p *ui.Painter, point mapPoint, radius float32, ink s.Color) {
	p.Fill(ui.Rect{X: point.X - radius, Y: point.Y - radius, W: radius * 2, H: radius * 2}, ink, radius)
}
