//go:build ignore

// Rasterize the shared glyph at asset generation time, outside the resident program.
package main

import (
	"image/color"
	"image/png"
	"os"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/appicons"
)

func main() {
	glyph := ui.MustParseSVG(appicons.TrayGlyphSVG)
	f, err := os.Create("glyph-mask.png")
	if err != nil {
		panic(err)
	}
	if err = png.Encode(f, glyph.Image(144, 144, color.NRGBA{A: 255})); err != nil {
		panic(err)
	}
	if err = f.Close(); err != nil {
		panic(err)
	}
}
