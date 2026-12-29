package cueview

import (
	"image"
	"math"
)

// ThumbnailSize fits the full copy inside the pointer preview in display points.
// The window adds its own frame, animation clearance and badge.
func ThumbnailSize(source image.Point) image.Point {
	fit := min(88/float64(source.X), 72/float64(source.Y))
	return image.Pt(max(1, int(math.Round(float64(source.X)*fit))), max(1, int(math.Round(float64(source.Y)*fit))))
}
