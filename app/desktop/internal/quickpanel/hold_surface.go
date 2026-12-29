package quickpanel

import (
	"math"

	"github.com/uniclipboard/unic/app/desktop/internal/passivewindow"
)

// HoldRingSize is the diameter of the shortcut indicator in display points.
const HoldRingSize = 28

// HoldSurface adds ring drawing to a passive bitmap window.
type HoldSurface passivewindow.Surface

// Work area and pointer must share the same logical origin.
func holdPosition(cursor Point, work Rect) (int, int) {
	x, y, _ := placeAtCursor(cursor, HoldRingSize, HoldRingSize, work)
	return x, y
}

// Draw paints round caps and antialiased edges in a single pass.
// Neutral premultiplied pixels work on both RGBA and BGRA surfaces.
func (s *HoldSurface) Draw(fraction float64) {
	frame := s.Frame
	size := frame.Rect.Dx()
	scale := float64(size) / HoldRingSize
	center, radius, stroke := float64(size)/2, 10*scale, 1.35*scale
	// Allow for both round caps so the gap stays open until the threshold.
	sweep := fraction * (2*math.Pi - 2*math.Asin(stroke/radius))
	sin, cos := math.Sincos(sweep)
	coverage := func(distance float64) float64 { return min(1, max(0, 0.5-distance)) }
	for y := range size {
		dy := float64(y) + 0.5 - center
		for x := range size {
			dx := float64(x) + 0.5 - center
			dist := math.Sqrt(dx*dx + dy*dy)
			disk := coverage(dist - center + 0.5*scale)
			track := coverage(math.Abs(dist-radius) - stroke)
			arc := track
			// Clockwise from twelve o'clock. Beyond the sweep the nearer
			// endpoint supplies the round cap.
			pastEnd := dx*cos+dy*sin > 0
			outside := dx < 0 || pastEnd
			if sweep > math.Pi {
				outside = dx < 0 && pastEnd
			}
			if track > 0 && outside {
				ex, ey := dx-radius*sin, dy+radius*cos
				sy := dy + radius
				arc = coverage(math.Sqrt(min(dx*dx+sy*sy, ex*ex+ey*ey)) - stroke)
			}
			v := byte(27*disk + 51*track + 174*arc)
			i := y*frame.Stride + x*4
			frame.Pix[i], frame.Pix[i+1], frame.Pix[i+2], frame.Pix[i+3] = v, v, v, byte(224*disk+31*arc)
		}
	}
	s.Present()
}
