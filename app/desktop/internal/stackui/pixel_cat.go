// Package stackui renders the ephemeral Floating Stack overlay: cursor-following
// click-through stacked cards, the 20x14 perched pixel cat micro-interaction,
// and the clickable bottom control bar fallback.
package stackui

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/stackhelper"
)

const (
	// CatGridW and CatGridH define the 20x14 pixel-art bitmap for the perched cat.
	CatGridW = 20
	CatGridH = 14
	// CatPixelDIP is the default DIP size per bitmap pixel (40x28 DIP total).
	CatPixelDIP = 2
)

// CatMood describes the current micro-interaction phase of the perched pixel cat.
type CatMood uint8

const (
	CatIdle CatMood = iota
	CatCatch
	CatChew
	CatHappy
	CatConfused
	CatPat
)

// CatFrame is the pure, renderable frame state of the 20x14 pixel cat.
type CatFrame struct {
	Mood    CatMood
	SubStep int
	Blink   bool
	TailUp  bool
}

// CatAnimator drives the pixel cat micro-interaction timeline in pure Go.
type CatAnimator struct {
	activeEvent stackhelper.EventKind
	eventAt     time.Time
}

// Trigger starts the micro-interaction corresponding to a Floating Stack event.
func (a *CatAnimator) Trigger(ev stackhelper.EventKind, now time.Time) {
	switch ev {
	case stackhelper.EventEnqueued,
		stackhelper.EventDuplicateIgnored,
		stackhelper.EventFull,
		stackhelper.EventPasted:
		a.activeEvent = ev
		a.eventAt = now
	}
}

// Frame computes the current pixel-cat frame at now, respecting reduced motion.
func (a *CatAnimator) Frame(now time.Time, reducedMotion bool) CatFrame {
	if reducedMotion {
		return a.reducedFrame(now)
	}
	elapsed := now.Sub(a.eventAt)
	if !a.eventAt.IsZero() && elapsed >= 0 {
		switch a.activeEvent {
		case stackhelper.EventEnqueued:
			switch {
			case elapsed < 180*time.Millisecond:
				return CatFrame{Mood: CatCatch, SubStep: int(elapsed / (60 * time.Millisecond))}
			case elapsed < 540*time.Millisecond:
				return CatFrame{Mood: CatChew, SubStep: int(elapsed/(120*time.Millisecond)) % 2}
			case elapsed < 1050*time.Millisecond:
				return CatFrame{Mood: CatHappy, SubStep: int(elapsed/(200*time.Millisecond)) % 2, TailUp: true}
			}
		case stackhelper.EventDuplicateIgnored, stackhelper.EventFull:
			if elapsed < 850*time.Millisecond {
				return CatFrame{Mood: CatConfused, SubStep: int(elapsed/(220*time.Millisecond)) % 2}
			}
		case stackhelper.EventPasted:
			if elapsed < 420*time.Millisecond {
				return CatFrame{Mood: CatPat, SubStep: int(elapsed/(140*time.Millisecond)) % 2}
			}
		}
	}
	ms := now.UnixMilli()
	return CatFrame{
		Mood:   CatIdle,
		Blink:  ms%3400 >= 3250,
		TailUp: (ms/650)%2 == 0,
	}
}

func (a *CatAnimator) reducedFrame(now time.Time) CatFrame {
	elapsed := now.Sub(a.eventAt)
	if !a.eventAt.IsZero() && elapsed >= 0 && elapsed < 700*time.Millisecond {
		switch a.activeEvent {
		case stackhelper.EventEnqueued:
			return CatFrame{Mood: CatHappy}
		case stackhelper.EventDuplicateIgnored, stackhelper.EventFull:
			return CatFrame{Mood: CatConfused}
		case stackhelper.EventPasted:
			return CatFrame{Mood: CatPat}
		}
	}
	return CatFrame{Mood: CatIdle}
}

// NeedsFastTick reports whether the cat is currently playing a transient event
// animation that benefits from ~30fps updates.
func (a *CatAnimator) NeedsFastTick(now time.Time, reducedMotion bool) bool {
	if reducedMotion || a.eventAt.IsZero() {
		return false
	}
	elapsed := now.Sub(a.eventAt)
	if elapsed < 0 {
		return false
	}
	switch a.activeEvent {
	case stackhelper.EventEnqueued:
		return elapsed < 1100*time.Millisecond
	case stackhelper.EventDuplicateIgnored, stackhelper.EventFull:
		return elapsed < 900*time.Millisecond
	case stackhelper.EventPasted:
		return elapsed < 460*time.Millisecond
	default:
		return false
	}
}

type catPalette struct {
	outline s.Color
	fur     s.Color
	belly   s.Color
	ear     s.Color
	eye     s.Color
	cheek   s.Color
	heart   s.Color
	mark    s.Color
	block   s.Color
}

func pixelCatPalette(dark bool) catPalette {
	if dark {
		return catPalette{
			outline: s.RGB(20, 22, 28),
			fur:     s.RGB(238, 240, 246),
			belly:   s.RGB(255, 255, 255),
			ear:     s.RGB(247, 168, 184),
			eye:     s.RGB(30, 34, 44),
			cheek:   s.RGB(249, 152, 168),
			heart:   s.RGB(251, 113, 133),
			mark:    s.RGB(250, 204, 21),
			block:   s.RGB(56, 152, 255),
		}
	}
	return catPalette{
		outline: s.RGB(38, 42, 54),
		fur:     s.RGB(74, 82, 102),
		belly:   s.RGB(246, 247, 251),
		ear:     s.RGB(244, 154, 174),
		eye:     s.RGB(248, 250, 252),
		cheek:   s.RGB(244, 140, 164),
		heart:   s.RGB(225, 29, 72),
		mark:    s.RGB(217, 119, 6),
		block:   s.RGB(37, 99, 235),
	}
}

// DrawPixelCat paints the 20x14 pixel cat directly via ui.Painter.Fill so edges
// stay razor-sharp at any DPI without external image or video assets.
func DrawPixelCat(pt *ui.Painter, origin ui.Point, px float32, frame CatFrame, dark bool) {
	pal := pixelCatPalette(dark)
	dot := func(x, y int, c s.Color) {
		if x < 0 || x >= CatGridW || y < 0 || y >= CatGridH {
			return
		}
		pt.Fill(ui.Rect{
			X: origin.X + float32(x)*px,
			Y: origin.Y + float32(y)*px,
			W: px,
			H: px,
		}, c, 0)
	}
	span := func(x0, x1, y int, c s.Color) {
		for x := x0; x <= x1; x++ {
			dot(x, y, c)
		}
	}

	// Ears (rows 2-4): tilt right ear slightly when confused.
	dot(5, 2, pal.outline)
	dot(6, 3, pal.ear)
	dot(5, 3, pal.fur)
	if frame.Mood == CatConfused {
		dot(13, 2, pal.outline)
		dot(12, 3, pal.ear)
		dot(13, 3, pal.fur)
	} else {
		dot(12, 2, pal.outline)
		dot(11, 3, pal.ear)
		dot(12, 3, pal.fur)
	}

	// Head & upper body silhouette (rows 4-11).
	span(5, 12, 4, pal.outline)
	span(4, 13, 5, pal.fur)
	span(4, 13, 6, pal.fur)
	span(4, 13, 7, pal.fur)
	span(4, 13, 8, pal.fur)
	span(5, 12, 9, pal.fur)
	span(5, 12, 10, pal.fur)
	span(6, 11, 11, pal.belly)
	// Side outlines.
	for y := 5; y <= 8; y++ {
		dot(3, y, pal.outline)
		dot(14, y, pal.outline)
	}
	dot(4, 9, pal.outline)
	dot(13, 9, pal.outline)
	dot(4, 10, pal.outline)
	dot(13, 10, pal.outline)

	// Perched front paws resting on the top edge of the card (rows 12-13).
	pawY := 12
	if frame.Mood == CatPat && frame.SubStep == 0 {
		pawY = 13
	}
	span(5, 6, 12, pal.belly)
	span(11, 12, pawY, pal.belly)
	dot(5, 13, pal.outline)
	dot(6, 13, pal.outline)
	dot(11, 13, pal.outline)
	dot(12, 13, pal.outline)

	// Tail on right side (wagging gently).
	dot(14, 10, pal.fur)
	dot(15, 9, pal.fur)
	if frame.TailUp {
		dot(16, 8, pal.fur)
		dot(16, 7, pal.outline)
	} else {
		dot(16, 9, pal.fur)
		dot(17, 9, pal.outline)
	}

	// Eyes, cheeks, mouth, and floating micro-interaction icons.
	switch frame.Mood {
	case CatCatch:
		dot(6, 6, pal.eye)
		dot(11, 6, pal.eye)
		// Open mouth catching flying pixel block.
		span(8, 9, 8, pal.ear)
		dot(8, 7, pal.outline)
		dot(9, 7, pal.outline)
		blockX := max(1, 3-frame.SubStep)
		dot(blockX, 6, pal.block)
		dot(blockX+1, 6, pal.block)
	case CatChew:
		dot(6, 6, pal.eye)
		dot(11, 6, pal.eye)
		// Puffed cheeks alternating chew step.
		dot(5, 7+frame.SubStep, pal.cheek)
		dot(12, 7+frame.SubStep, pal.cheek)
		span(8, 9, 8, pal.outline)
	case CatHappy:
		// Squinting ^ ^ eyes + floating heart.
		dot(5, 6, pal.eye)
		dot(6, 5, pal.eye)
		dot(7, 6, pal.eye)
		dot(10, 6, pal.eye)
		dot(11, 5, pal.eye)
		dot(12, 6, pal.eye)
		dot(5, 7, pal.cheek)
		dot(12, 7, pal.cheek)
		// Tiny 3x2 pixel heart at top-right.
		hy := 0
		if frame.SubStep == 1 {
			hy = 1
		}
		dot(16, hy, pal.heart)
		dot(18, hy, pal.heart)
		span(16, 18, hy+1, pal.heart)
		dot(17, hy+2, pal.heart)
	case CatConfused:
		dot(6, 6, pal.eye)
		dot(11, 6, pal.eye)
		dot(8, 8, pal.outline)
		// Tiny '?' pixel mark at top-right.
		dot(16, 0, pal.mark)
		dot(17, 0, pal.mark)
		dot(17, 1, pal.mark)
		dot(16, 2, pal.mark)
		dot(16, 4, pal.mark)
	case CatPat:
		dot(6, 6, pal.eye)
		dot(11, 6, pal.eye)
		dot(8, 8, pal.ear)
		dot(9, 8, pal.ear)
	default: // CatIdle
		if frame.Blink {
			span(5, 7, 6, pal.eye)
			span(10, 12, 6, pal.eye)
		} else {
			dot(6, 6, pal.eye)
			dot(11, 6, pal.eye)
		}
		dot(8, 8, pal.ear)
		dot(9, 8, pal.ear)
	}
}
