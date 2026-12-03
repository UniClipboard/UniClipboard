//go:build ignore

package main

import (
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"

	"github.com/egoist/mygo/ui"
	xdraw "golang.org/x/image/draw"
)

func main() {
	raw, err := os.ReadFile("tray-glyph.svg")
	if err != nil {
		panic(err)
	}
	glyph := ui.MustParseSVG(raw)
	for _, size := range []int{16, 22, 36, 96} {
		bounds := image.Rect(0, 0, size, size)
		mask := image.NewAlpha(bounds)
		draw.Draw(mask, bounds, glyph.Image(size, size, nil), image.Point{}, draw.Src)
		writePNG(fmt.Sprintf("tray-glyph-%d.png", size), mask)
	}
	cat, err := os.Open("tray-cat@2x.png")
	if err != nil {
		panic(err)
	}
	art, decodeErr := png.Decode(cat)
	closeErr := cat.Close()
	if decodeErr != nil {
		panic(decodeErr)
	}
	if closeErr != nil {
		panic(closeErr)
	}
	// The macOS status item uses a 44-pixel canvas with 38-pixel cat art.
	canvas := image.NewNRGBA(image.Rect(0, 0, 44, 44))
	xdraw.CatmullRom.Scale(canvas, image.Rect(3, 3, 41, 41), art, art.Bounds(), draw.Src, nil)
	writePNG("tray-cat-macos.png", canvas)
}

func writePNG(path string, img image.Image) {
	file, err := os.Create(path)
	if err != nil {
		panic(err)
	}
	encodeErr := png.Encode(file, img)
	closeErr := file.Close()
	if encodeErr != nil {
		panic(encodeErr)
	}
	if closeErr != nil {
		panic(closeErr)
	}
}
