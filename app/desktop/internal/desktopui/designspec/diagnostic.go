package designspec

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"
)

// EvalContext identifies the exact matrix cell under evaluation.
type EvalContext struct {
	Scene    string
	Theme    string
	Locale   string
	Viewport Viewport
	Scale    float32
}

// Violation is a structured, compiler-style diagnostic intended to be directly
// actionable by both humans and pure-text coding models.
type Violation struct {
	SpecID         string
	Context        EvalContext
	Summary        string
	Details        []string
	Hint           string
	Highlight      *ui.Rect
	DiffHighlights []ui.Rect
}

// FormatViolations renders violations as concise compiler diagnostics.
func FormatViolations(vs []Violation) string {
	var b strings.Builder
	for i, v := range vs {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "FAIL [%s] scene=%s theme=%s locale=%s viewport=%s(%dx%d) scale=%.0fx\n",
			v.SpecID, v.Context.Scene, v.Context.Theme, v.Context.Locale,
			v.Context.Viewport.Name, v.Context.Viewport.Width, v.Context.Viewport.Height, v.Context.Scale)
		fmt.Fprintf(&b, "  %s\n", v.Summary)
		for _, d := range v.Details {
			fmt.Fprintf(&b, "    %s\n", d)
		}
		if v.Hint != "" {
			fmt.Fprintf(&b, "  Hint: %s\n", v.Hint)
		}
	}
	return b.String()
}

// AnnotateImage returns a copy of src with high-visibility red 2px bounding
// boxes drawn around every violation's Highlight region for human inspection.
func AnnotateImage(src *image.RGBA, vs []Violation, scale float32) *image.RGBA {
	if src == nil {
		return nil
	}
	if scale <= 0 {
		scale = 1
	}
	dst := image.NewRGBA(src.Bounds())
	copy(dst.Pix, src.Pix)
	red := color.RGBA{R: 239, G: 68, B: 68, A: 255}
	cyan := color.RGBA{R: 6, G: 182, B: 212, A: 255}
	for _, v := range vs {
		if v.Highlight != nil {
			drawRectOutline(dst, *v.Highlight, scale, red, 2)
		}
		for _, dr := range v.DiffHighlights {
			drawRectOutline(dst, dr, scale, cyan, 2)
		}
	}
	return dst
}

func drawRectOutline(img *image.RGBA, r ui.Rect, scale float32, c color.RGBA, thickness int) {
	b := img.Bounds()
	x0 := clampInt(int(math.Round(float64(r.X*scale))), b.Min.X, b.Max.X-1)
	y0 := clampInt(int(math.Round(float64(r.Y*scale))), b.Min.Y, b.Max.Y-1)
	x1 := clampInt(int(math.Round(float64((r.X+r.W)*scale))), b.Min.X, b.Max.X-1)
	y1 := clampInt(int(math.Round(float64((r.Y+r.H)*scale))), b.Min.Y, b.Max.Y-1)

	for t := range thickness {
		for x := x0; x <= x1; x++ {
			img.SetRGBA(x, clampInt(y0+t, b.Min.Y, b.Max.Y-1), c)
			img.SetRGBA(x, clampInt(y1-t, b.Min.Y, b.Max.Y-1), c)
		}
		for y := y0; y <= y1; y++ {
			img.SetRGBA(clampInt(x0+t, b.Min.X, b.Max.X-1), y, c)
			img.SetRGBA(clampInt(x1-t, b.Min.X, b.Max.X-1), y, c)
		}
	}
}
