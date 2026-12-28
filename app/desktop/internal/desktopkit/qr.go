package desktopkit

import (
	"image"

	"github.com/skip2/go-qrcode"
)

// EncodeQRMatrixImage renders a local, integer-scaled QR code with the standard
// four-module white quiet zone. It never performs network I/O or logs payload.
func EncodeQRMatrixImage(payload string, level qrcode.RecoveryLevel, minPixels int) *image.NRGBA {
	if payload == "" || minPixels <= 0 {
		return nil
	}
	code, err := qrcode.New(payload, level)
	if err != nil {
		return nil
	}
	matrix := code.Bitmap()
	n := len(matrix)
	if n == 0 {
		return nil
	}
	scale := max(1, (minPixels+n-1)/n)
	side := n * scale
	img := image.NewNRGBA(image.Rect(0, 0, side, side))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255
		img.Pix[i+1] = 255
		img.Pix[i+2] = 255
		img.Pix[i+3] = 255
	}
	for row, line := range matrix {
		for col, dark := range line {
			if !dark {
				continue
			}
			y0 := row * scale
			x0 := col * scale
			for dy := range scale {
				off := (y0+dy)*img.Stride + x0*4
				for dx := range scale {
					p := off + dx*4
					img.Pix[p] = 0
					img.Pix[p+1] = 0
					img.Pix[p+2] = 0
					img.Pix[p+3] = 255
				}
			}
		}
	}
	return img
}
