package builtinpreview

import (
	"image"
	"testing"
)

func BenchmarkQRImage(b *testing.B) {
	img := image.NewRGBA(image.Rect(0, 0, 1536, 1536))
	for i := range img.Pix {
		img.Pix[i] = byte(i / 19)
	}
	b.ReportAllocs()
	for b.Loop() {
		decodeQRFromImage(img)
	}
}
