package cuenative

import (
	"image"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/cueview"
	"github.com/uniclipboard/unic/app/desktop/internal/resident"
)

// CopyCard borrows the Cue window backend. It never owns an action slot.
type CopyCard struct {
	Title, Detail, Position, Language, Mode string
	Compact                                 bool
	tick                                    uint64
	Image                                   *image.RGBA
	Duration                                time.Duration
	Dismiss                                 func()

	view              *surface
	timer             *time.Timer
	remaining         time.Duration
	started           time.Time
	expanded, hovered bool
}

func (c *CopyCard) Open() bool {
	w := &surface{card: c, hot: outside, pressed: outside, changed: true}
	c.view = w
	w.state.Language = c.Language
	w.input.Hover = c.hover
	w.input.Activate = func(string, string) { c.zoom() }
	w.input.Dismiss = c.Dismiss
	w.input.Lost = c.Dismiss
	c.remaining = c.Duration
	c.started = time.Now()
	width := 292.
	if c.Compact {
		width = 26
		if c.Image != nil {
			width = float64(max(26, cueview.ThumbnailSize(c.Image.Bounds().Size()).X+4))
		}
	}
	if !w.present(width, c.Mode) {
		c.Close()
		return false
	}
	c.schedule()
	return true
}

func (c *CopyCard) Close() {
	c.tick++
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	if c.view != nil {
		c.view.Close()
		c.view = nil
	}
	c.Image = nil
}

func (c *CopyCard) schedule() {
	if c.view == nil || c.expanded || c.hovered {
		return
	}
	left := c.remaining - time.Since(c.started)
	if left <= 0 {
		c.Dismiss()
		return
	}
	// Derive both progress and the next deadline from elapsed time. Slow
	// frames skip ahead instead of extending the lifetime of the card.
	const frame = time.Second / 60
	delay := min(left, frame-(c.Duration-left)%frame)
	if c.Compact {
		delay = left
	}
	c.tick++
	tick := c.tick
	c.timer = time.AfterFunc(delay, func() {
		resident.Post(func() {
			if c.tick == tick && c.view != nil && !c.expanded && !c.hovered {
				if time.Since(c.started) >= c.remaining {
					c.Dismiss()
					return
				}
				c.view.invalidateProgress()
				c.schedule()
			}
		})
	})
}

func (c *CopyCard) hover(in bool) {
	if c.hovered == in {
		return
	}
	c.hovered = in
	if c.expanded {
		return
	}
	if in {
		c.remaining -= time.Since(c.started)
		c.tick++
		if c.timer != nil {
			c.timer.Stop()
			c.timer = nil
		}
	} else {
		c.started = time.Now()
		c.schedule()
	}
}

func (c *CopyCard) zoom() {
	if c.view == nil || c.Image == nil {
		return
	}
	if !c.hovered {
		c.hover(true)
	}
	c.expanded = !c.expanded
	width := 292.
	if c.expanded {
		width = 480
	}
	c.view.countdown = false
	if !c.view.present(width, c.Mode) {
		c.Dismiss()
	}
}

func (w *surface) frameHeight() int {
	if w.card != nil && w.card.Compact {
		if w.card.Image != nil {
			return max(26, cueview.ThumbnailSize(w.card.Image.Bounds().Size()).Y+4)
		}
		return 26
	}
	if w.card != nil && w.card.Image != nil {
		if w.card.expanded {
			return 344
		}
		return 218
	}
	return height
}

func (c *CopyCard) timeLeft() time.Duration {
	left := c.remaining
	if !c.hovered && !c.expanded {
		left -= time.Since(c.started)
	}
	return max(0, left)
}

func (w *surface) cardOpacity() float64 {
	if w.card == nil || w.card.hovered || w.card.expanded {
		return 1
	}
	return min(1, float64(w.card.timeLeft())/float64(180*time.Millisecond))
}

func (w *surface) paintCard(g canvas, partial bool) {
	c, p := w.card, w.colors
	h := float64(w.frameHeight())
	if c.Compact {
		x, y := 13., 13.
		if c.Image != nil {
			g.box(0, 0, w.width, h, 10, 0, p.CueBg)
			size := cueview.ThumbnailSize(c.Image.Bounds().Size())
			a, b := float64(size.X), float64(size.Y)
			g.picture(c.Image, (w.width-a)/2, (h-b)/2, a, b)
			x, y = w.width-12, h-12
		}
		g.box(x-11, y-11, 22, 22, 11, 0, ink(0x16ab6fff))
		paintIcon(g, "check", x, y, ink(0xffffffff))
		return
	}
	g.box(0, 0, w.width, h, 16, 0, p.CueBg)
	if !partial {
		g.box(6, 7, closeSize, closeSize, closeSize/2, 0, p.OkBg)
		paintIcon(g, "check", 21, 22, p.OkFg)
		center := 22.
		if c.Detail != "" {
			center = 14
			g.label(c.Detail, 44, 30, w.width-86, 11, p.TextSecondary, false)
		}
		g.label(c.Title, 44, center, w.width-86, 13, p.TextPrimary, false)
	}
	w.paintDismiss(g, 1)
	left := c.timeLeft()
	g.arc(w.width-21, 22, 13.5, max(0, float64(left)/float64(c.Duration)), p.Accent500)
	if c.Image != nil && !partial {
		size := c.Image.Rect.Size()
		factor := min((w.width-20)/float64(size.X), (h-height-10)/float64(size.Y))
		a, b := float64(size.X)*factor, float64(size.Y)*factor
		g.picture(c.Image, (w.width-a)/2, height+(h-height-10-b)/2, a, b)
	}
	g.box(.5, .5, w.width-1, h-1, 16, .9, p.CueBorder)
}
