package trayicon

import (
	"bytes"
	_ "embed"
	"errors"
	"image"
	"image/draw"
	"image/png"

	xdraw "golang.org/x/image/draw"

	"github.com/uniclipboard/unic/app/desktop/internal/appicons"
)

//go:generate go run generate.go
//go:embed glyph-mask.png
var glyphMask []byte

// Render returns a PNG in the platform's tray geometry and current palette.
func Render(style string) ([]byte, bool, error) {
	s := platformSpec()
	img := image.NewNRGBA(image.Rect(0, 0, s.size, s.size))
	template := s.template
	if style == "glyph" {
		mask, err := png.Decode(bytes.NewReader(glyphMask))
		if err != nil {
			return nil, false, err
		}
		alpha := image.NewAlpha(image.Rect(0, 0, s.glyph, s.glyph))
		xdraw.CatmullRom.Scale(alpha, alpha.Bounds(), mask, mask.Bounds(), draw.Src, nil)
		offset := (s.size - s.glyph) / 2
		draw.DrawMask(img, alpha.Bounds().Add(image.Pt(offset, offset)), image.NewUniform(s.foreground), image.Point{}, alpha, image.Point{}, draw.Src)
	} else if raw, ok := appicons.TrayCatPNG(style); ok {
		source, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			return nil, false, err
		}
		offset := (s.size - s.cat) / 2
		xdraw.CatmullRom.Scale(img, image.Rect(offset, offset, offset+s.cat, offset+s.cat), source, source.Bounds(), xdraw.Src, nil)
		template = false
	} else {
		return nil, false, errors.New("invalid tray icon style")
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, false, err
	}
	return out.Bytes(), template, nil
}
