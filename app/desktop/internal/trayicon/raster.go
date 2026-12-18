package trayicon

import (
	"bytes"
	"errors"
	"image"
	"image/draw"
	"image/png"

	"github.com/egoist/mygo/ui"
	xdraw "golang.org/x/image/draw"

	"github.com/uniclipboard/unic/app/desktop/internal/appicons"
)

var glyph = ui.MustParseSVG(appicons.TrayGlyphSVG)

// Render returns a PNG in the platform's tray geometry and current palette.
func Render(style string) ([]byte, bool, error) {
	s := platformSpec()
	img := image.NewNRGBA(image.Rect(0, 0, s.size, s.size))
	template := s.template
	if style == "glyph" {
		source := glyph.Image(s.glyph, s.glyph, s.foreground)
		offset := (s.size - s.glyph) / 2
		draw.Draw(img, source.Bounds().Add(image.Pt(offset, offset)), source, image.Point{}, draw.Src)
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
