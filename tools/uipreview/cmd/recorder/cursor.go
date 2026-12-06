package main

import (
	"image"
	"image/color"
	"image/draw"
	"math"
)

type cursorMove struct {
	FromX, FromY float64
	ToX, ToY     float64
	Start        float64
	Duration     float64
}

type cursorClick struct {
	X, Y float64
	At   float64
}

type cursorTrack struct {
	curX, curY float64
	hasPos     bool
	moves      []cursorMove
	clicks     []cursorClick
}

func (ct *cursorTrack) initAt(x, y float64) {
	if !ct.hasPos {
		ct.curX, ct.curY = x, y
		ct.hasPos = true
	}
}

func (ct *cursorTrack) moveTo(x, y, startSec, durationSec float64) {
	if !ct.hasPos {
		ct.curX, ct.curY = x, y
		ct.hasPos = true
	}
	ct.moves = append(ct.moves, cursorMove{
		FromX:    ct.curX,
		FromY:    ct.curY,
		ToX:      x,
		ToY:      y,
		Start:    startSec,
		Duration: math.Max(0.05, durationSec),
	})
	ct.curX, ct.curY = x, y
}

func (ct *cursorTrack) clickAt(x, y, atSec float64) {
	ct.clicks = append(ct.clicks, cursorClick{X: x, Y: y, At: atSec})
}

func easeInOutCubic(t float64) float64 {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	if t < 0.5 {
		return 4 * t * t * t
	}
	f := -2*t + 2
	return 1 - (f*f*f)/2
}

// positionAt evaluates the cursor logical position at time t (seconds).
func (ct *cursorTrack) positionAt(t float64) (float64, float64, bool) {
	if !ct.hasPos && len(ct.moves) == 0 {
		return 0, 0, false
	}
	if len(ct.moves) == 0 {
		return ct.curX, ct.curY, true
	}
	x, y := ct.moves[0].FromX, ct.moves[0].FromY
	for _, m := range ct.moves {
		if t < m.Start {
			return x, y, true
		}
		if t <= m.Start+m.Duration {
			u := easeInOutCubic((t - m.Start) / m.Duration)
			return m.FromX + (m.ToX-m.FromX)*u, m.FromY + (m.ToY-m.FromY)*u, true
		}
		x, y = m.ToX, m.ToY
	}
	return x, y, true
}

func (ct *cursorTrack) renderOverlay(dst *image.RGBA, t, scale float64) {
	// 1. Draw expanding click ripples (0.45s duration).
	const rippleDur = 0.45
	for _, cl := range ct.clicks {
		age := t - cl.At
		if age < 0 || age > rippleDur {
			continue
		}
		p := age / rippleDur
		q := 1 - p
		ease := 1 - q*q*q
		cx, cy := cl.X*scale, cl.Y*scale
		radius := (8 + 26*ease) * scale
		alpha := (1 - p) * 0.65
		// Soft fill pulse
		drawFilledCircle(dst, cx, cy, radius*0.65, color.NRGBA{R: 37, G: 99, B: 235, A: uint8(alpha * 70)})
		// Crisp outer ring
		drawRing(dst, cx, cy, radius, 2.2*scale, color.NRGBA{R: 59, G: 130, B: 246, A: uint8(alpha * 255)})
	}

	// 2. Draw subtle breadcrumb trail behind moving cursor.
	for i := 4; i >= 1; i-- {
		pastT := t - float64(i)*0.032
		if pastT < 0 {
			continue
		}
		px, py, ok := ct.positionAt(pastT)
		if !ok {
			continue
		}
		curX, curY, okNow := ct.positionAt(t)
		if !okNow || math.Hypot(curX-px, curY-py) < 4 {
			continue
		}
		a := uint8(28 + (5-i)*14)
		r := (2.0 + float64(5-i)*0.45) * scale
		drawFilledCircle(dst, px*scale, py*scale, r, color.NRGBA{R: 59, G: 130, B: 246, A: a})
	}

	// 3. Draw pointer arrow at current position.
	x, y, ok := ct.positionAt(t)
	if !ok {
		return
	}
	pressScale := 1.0
	for _, cl := range ct.clicks {
		age := t - cl.At
		if age >= 0 && age < 0.14 {
			pressScale = 0.88
			break
		}
	}
	drawPointerArrow(dst, x*scale, y*scale, scale*pressScale)
}

func cloneRGBA(src image.Image) *image.RGBA {
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}

func blendPixel(dst *image.RGBA, x, y int, c color.NRGBA) {
	if c.A == 0 || !image.Pt(x, y).In(dst.Bounds()) {
		return
	}
	off := dst.PixOffset(x, y)
	sa := float64(c.A) / 255.0
	inv := 1.0 - sa
	dst.Pix[off+0] = uint8(math.Round(float64(c.R)*sa + float64(dst.Pix[off+0])*inv))
	dst.Pix[off+1] = uint8(math.Round(float64(c.G)*sa + float64(dst.Pix[off+1])*inv))
	dst.Pix[off+2] = uint8(math.Round(float64(c.B)*sa + float64(dst.Pix[off+2])*inv))
	dst.Pix[off+3] = 255
}

func drawFilledCircle(dst *image.RGBA, cx, cy, r float64, c color.NRGBA) {
	minX := int(math.Floor(cx - r - 1))
	maxX := int(math.Ceil(cx + r + 1))
	minY := int(math.Floor(cy - r - 1))
	maxY := int(math.Ceil(cy + r + 1))
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			d := math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy)
			if d <= r+0.5 {
				cov := clamp01(r + 0.5 - d)
				blendPixel(dst, x, y, color.NRGBA{R: c.R, G: c.G, B: c.B, A: uint8(float64(c.A) * cov)})
			}
		}
	}
}

func drawRing(dst *image.RGBA, cx, cy, r, thickness float64, c color.NRGBA) {
	half := thickness / 2
	outer := r + half + 1
	minX := int(math.Floor(cx - outer))
	maxX := int(math.Ceil(cx + outer))
	minY := int(math.Floor(cy - outer))
	maxY := int(math.Ceil(cy + outer))
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			d := math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy)
			dist := math.Abs(d - r)
			if dist <= half+0.5 {
				cov := clamp01(half + 0.5 - dist)
				blendPixel(dst, x, y, color.NRGBA{R: c.R, G: c.G, B: c.B, A: uint8(float64(c.A) * cov)})
			}
		}
	}
}

type pointF struct{ x, y float64 }

// Classic macOS-inspired cursor polygon in logical units (tip at 0,0).
var pointerPoly = []pointF{
	{0, 0},
	{0, 19.5},
	{4.6, 15.2},
	{7.9, 22.0},
	{10.8, 20.6},
	{7.5, 13.8},
	{13.8, 13.8},
}

func drawPointerArrow(dst *image.RGBA, ox, oy, scale float64) {
	scaled := make([]pointF, len(pointerPoly))
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for i, p := range pointerPoly {
		sx, sy := ox+p.x*scale, oy+p.y*scale
		scaled[i] = pointF{sx, sy}
		minX, minY = math.Min(minX, sx), math.Min(minY, sy)
		maxX, maxY = math.Max(maxX, sx), math.Max(maxY, sy)
	}
	pad := math.Ceil(4 * scale)
	x0, y0 := int(math.Floor(minX-pad)), int(math.Floor(minY-pad))
	x1, y1 := int(math.Ceil(maxX+pad)), int(math.Ceil(maxY+pad))

	outlineW := 1.6 * scale
	shadowOffX, shadowOffY := 1.4*scale, 2.2*scale

	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			px, py := float64(x)+0.5, float64(y)+0.5
			// Soft drop shadow
			if pointInPoly(px-shadowOffX, py-shadowOffY, scaled) {
				blendPixel(dst, x, y, color.NRGBA{R: 0, G: 0, B: 0, A: 68})
			}
			in := pointInPoly(px, py, scaled)
			edgeDist := distToPolyEdges(px, py, scaled)
			if in {
				if edgeDist < outlineW*0.45 {
					blendPixel(dst, x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 245})
				} else {
					blendPixel(dst, x, y, color.NRGBA{R: 18, G: 22, B: 30, A: 250})
				}
			} else if edgeDist <= outlineW {
				cov := clamp01(outlineW + 0.4 - edgeDist)
				blendPixel(dst, x, y, color.NRGBA{R: 255, G: 255, B: 255, A: uint8(245 * cov)})
			}
		}
	}
}

func pointInPoly(x, y float64, poly []pointF) bool {
	inside := false
	j := len(poly) - 1
	for i := range poly {
		xi, yi := poly[i].x, poly[i].y
		xj, yj := poly[j].x, poly[j].y
		if ((yi > y) != (yj > y)) && (x < (xj-xi)*(y-yi)/(yj-yi+1e-12)+xi) {
			inside = !inside
		}
		j = i
	}
	return inside
}

func distToPolyEdges(px, py float64, poly []pointF) float64 {
	best := math.Inf(1)
	for i := range poly {
		a := poly[i]
		b := poly[(i+1)%len(poly)]
		if d := distToSegment(px, py, a.x, a.y, b.x, b.y); d < best {
			best = d
		}
	}
	return best
}

func distToSegment(px, py, ax, ay, bx, by float64) float64 {
	dx, dy := bx-ax, by-ay
	l2 := dx*dx + dy*dy
	if l2 == 0 {
		return math.Hypot(px-ax, py-ay)
	}
	t := clamp01(((px-ax)*dx + (py-ay)*dy) / l2)
	return math.Hypot(px-(ax+t*dx), py-(ay+t*dy))
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
