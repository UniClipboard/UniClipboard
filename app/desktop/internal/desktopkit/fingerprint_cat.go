package desktopkit

import (
	"image"
	"image/color"

	"github.com/uniclipboard/unic/internal/identity/fingerprint"
)

const (
	catGridW = 20
	catGridH = 18
	CatPadX  = 1
	CatPadY  = 1
)

var catPalette = map[byte]color.NRGBA{
	'c': {R: 0xe8, G: 0xa4, B: 0x5c, A: 0xff}, // coat
	'd': {R: 0xc9, G: 0x80, B: 0x3a, A: 0xff}, // coat shadow
	'i': {R: 0x2a, G: 0x23, B: 0x30, A: 0xff}, // ink
	'p': {R: 0xf4, G: 0xa6, B: 0xb7, A: 0xff}, // pink
	'w': {R: 0xff, G: 0xff, B: 0xff, A: 0xff}, // white
	'y': {R: 0xf5, G: 0xc5, B: 0x18, A: 0xff}, // bell gold
	'r': {R: 0xe5, G: 0x48, B: 0x4d, A: 0xff}, // red
	'b': {R: 0x3e, G: 0x7b, B: 0xfa, A: 0xff}, // blue scarf
	'v': {R: 0x8e, G: 0x4e, B: 0xc6, A: 0xff}, // violet bow
	'k': {R: 0x4f, G: 0x4a, B: 0x56, A: 0xff}, // black coat
	'l': {R: 0x39, G: 0x34, B: 0x3f, A: 0xff}, // black coat shadow
	'q': {R: 0xd9, G: 0xd6, B: 0xd2, A: 0xff}, // white coat shadow
	's': {R: 0xb9, G: 0xbd, B: 0xc8, A: 0xff}, // silver coat
	't': {R: 0x77, G: 0x7e, B: 0x8b, A: 0xff}, // silver markings
	'a': {R: 0xee, G: 0xd6, B: 0xae, A: 0xff}, // cream coat
	'h': {R: 0xb0, G: 0x8b, B: 0x63, A: 0xff}, // cream coat shadow
	'n': {R: 0x6b, G: 0x4a, B: 0x3c, A: 0xff}, // darker points
}

func CatInk(b byte) color.NRGBA { return catPalette[b] }

func renderCatGrid(f fingerprint.CatFeatures) [catGridH][catGridW]byte {
	var g [catGridH][catGridW]byte
	px := func(x, y int, c byte) {
		if x >= 0 && x < catGridW && y >= 0 && y < catGridH {
			g[y][x] = c
		}
	}
	rect := func(x, y, w, h int, c byte) {
		for j := range h {
			for i := range w {
				px(x+i, y+j, c)
			}
		}
	}
	mirror := func(x, y, w, h int, c byte) {
		rect(x, y, w, h, c)
		rect(catGridW-x-w, y, w, h, c)
	}

	// Tail (behind body)
	switch f.Tail {
	case 0: // Raised
		rect(16, 5, 2, 12, 'c')
		rect(15, 15, 1, 2, 'c')
	case 1: // Straight
		rect(15, 14, 5, 2, 'c')
	case 2: // Curled
		rect(15, 15, 4, 2, 'c')
		rect(18, 11, 2, 5, 'c')
		rect(16, 11, 3, 2, 'c')
	case 3: // Short
		rect(15, 15, 2, 2, 'c')
	}

	// Body and head
	rect(5, 12, 10, 6, 'c')
	rect(5, 17, 10, 1, 'd')
	rect(4, 4, 12, 8, 'c')

	// Ears
	switch f.Ears {
	case 0: // Pointed
		mirror(4, 3, 4, 1, 'c')
		mirror(4, 2, 3, 1, 'c')
		mirror(4, 1, 2, 1, 'c')
		mirror(4, 0, 1, 1, 'c')
		mirror(5, 2, 1, 2, 'p')
	case 1: // Round
		mirror(5, 0, 2, 1, 'c')
		mirror(4, 1, 4, 3, 'c')
		mirror(5, 2, 2, 1, 'p')
	case 2: // Folded
		mirror(4, 3, 4, 1, 'c')
		mirror(3, 2, 5, 1, 'c')
		mirror(2, 1, 3, 1, 'c')
		mirror(2, 2, 1, 1, 'c')
		mirror(5, 2, 1, 1, 'p')
	case 3: // Notched
		mirror(4, 0, 1, 1, 'c')
		mirror(6, 0, 1, 1, 'c')
		mirror(4, 1, 4, 3, 'c')
		mirror(5, 2, 2, 1, 'p')
	}

	colorCatSilhouette(&g, f.Coat)
	switch f.Coat {
	case 1: // Orange tabby
		rect(6, 4, 8, 2, 'd')
		rect(5, 14, 10, 1, 'd')
		rect(5, 16, 10, 1, 'd')
	case 2: // Black and white
		rect(4, 9, 12, 3, 'w')
		rect(6, 14, 8, 3, 'w')
	case 3: // Calico
		rect(4, 4, 5, 5, 'k')
		rect(11, 14, 4, 4, 'k')
		rect(11, 4, 5, 5, 'c')
		rect(5, 12, 4, 6, 'c')
	case 4: // Silver tabby
		rect(4, 4, 3, 2, 't')
		rect(13, 4, 3, 2, 't')
		mirror(5, 14, 3, 2, 't')
	case 6: // Tortoiseshell
		rect(4, 4, 5, 2, 'c')
		rect(13, 9, 3, 3, 'c')
		rect(5, 12, 4, 6, 'c')
		rect(12, 15, 3, 3, 'c')
	case 7: // Colorpoint face mask
		rect(5, 5, 10, 7, 'n')
	}

	leftEye, rightEye, mouth := byte('i'), byte('i'), byte('i')
	switch f.Coat {
	case 0, 6, 7:
		leftEye, rightEye, mouth = 'w', 'w', 'w'
	case 2:
		leftEye, rightEye = 'w', 'w'
	case 3:
		leftEye = 'w'
	}
	eyeOpen := func(x int, ink byte) {
		rect(x, 6, 2, 3, ink)
		glint := byte('w')
		if ink == 'w' {
			glint = 'i'
		}
		px(x, 6, glint)
	}
	eyeClosed := func(x int, ink byte) {
		px(x-1, 6, ink)
		px(x, 7, ink)
		px(x+1, 7, ink)
		px(x+2, 6, ink)
	}
	switch f.Eyes {
	case 0: // Open
		eyeOpen(6, leftEye)
		eyeOpen(12, rightEye)
	case 1: // Narrowed
		rect(5, 7, 4, 1, leftEye)
		rect(11, 7, 4, 1, rightEye)
	case 2: // Closed
		eyeClosed(6, leftEye)
		eyeClosed(12, rightEye)
	case 3: // Wink
		eyeOpen(6, leftEye)
		eyeClosed(12, rightEye)
	}

	// Nose
	rect(9, 8, 2, 1, 'p')

	// Mouth
	switch f.Mouth {
	case 0: // Smile
		px(7, 9, mouth)
		px(12, 9, mouth)
		rect(8, 10, 4, 1, mouth)
	case 1: // Open mouth
		rect(8, 9, 4, 3, mouth)
		rect(9, 11, 2, 1, 'p')
	case 2: // Tongue out
		px(7, 9, mouth)
		px(12, 9, mouth)
		rect(8, 10, 4, 1, mouth)
		rect(9, 11, 2, 1, 'p')
	case 3: // Straight mouth
		rect(8, 10, 4, 1, mouth)
	}

	// Accessory
	switch f.Accessory {
	case 1: // Bell
		rect(6, 12, 8, 1, 'r')
		rect(9, 13, 2, 2, 'y')
		px(9, 13, 'w')
	case 2: // Scarf
		rect(5, 12, 10, 2, 'b')
		rect(12, 14, 2, 3, 'b')
	case 3: // Bow tie
		rect(7, 12, 2, 2, 'v')
		rect(11, 12, 2, 2, 'v')
		rect(9, 12, 2, 2, 'r')
	}

	return g
}

// Recolor the base and shadow before adding markings, the face and accessories.
func colorCatSilhouette(g *[catGridH][catGridW]byte, coat uint8) {
	base, shadow := byte('c'), byte('d')
	switch coat {
	case 0, 2, 6:
		base, shadow = 'k', 'l'
	case 3:
		base, shadow = 'w', 'q'
	case 4:
		base, shadow = 's', 't'
	case 5, 7:
		base, shadow = 'a', 'h'
	}
	for y := range g {
		for x, pixel := range g[y] {
			if coat == 7 && (pixel == 'c' || pixel == 'd') && (y < 4 || x >= 16 || (x == 15 && y >= 12) || y >= 16) {
				g[y][x] = 'n' // Ears, tail and feet
				continue
			}
			switch pixel {
			case 'c':
				g[y][x] = base
			case 'd':
				g[y][x] = shadow
			}
		}
	}
}

func RenderFingerprintCat(f fingerprint.CatFeatures, scale int) *image.NRGBA {
	scale = max(1, scale)
	g := renderCatGrid(f)
	w := (catGridW + CatPadX*2) * scale
	h := (catGridH + CatPadY*2) * scale
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range catGridH {
		for x := range catGridW {
			col, ok := catPalette[g[y][x]]
			if !ok {
				continue
			}
			y0 := (y + CatPadY) * scale
			x0 := (x + CatPadX) * scale
			for dy := 0; dy < scale; dy++ {
				off := (y0+dy)*img.Stride + x0*4
				for dx := 0; dx < scale; dx++ {
					p := off + dx*4
					img.Pix[p] = col.R
					img.Pix[p+1] = col.G
					img.Pix[p+2] = col.B
					img.Pix[p+3] = col.A
				}
			}
		}
	}
	return img
}
