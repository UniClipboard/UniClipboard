//go:build linux || windows

package cuenative

import (
	"image"
	"math"
)

// Both the DIB and little-endian Cairo surface store premultiplied BGRA.
func drawPicture(data []byte, stride int, scale float64, src *image.RGBA, x, y, w, h float64) {
	left, top := int(math.Round(x*scale)), int(math.Round(y*scale))
	width, rows := int(math.Round(w*scale)), int(math.Round(h*scale))
	for dy := 0; dy < rows; dy++ {
		row := data[(top+dy)*stride+4*left:]
		sy := dy * src.Rect.Dy() / rows
		for dx := 0; dx < width; dx++ {
			c := src.RGBAAt(dx*src.Rect.Dx()/width, sy)
			i := 4 * dx
			row[i], row[i+1], row[i+2], row[i+3] = c.B, c.G, c.R, c.A
		}
	}
}
