// Package trayicon owns v1 tray artwork, platform geometry and image updates.
package trayicon

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"runtime"

	xdraw "golang.org/x/image/draw"

	"github.com/uniclipboard/unic/app/desktop/internal/appicons"
)

// DefaultStyle is the tray artwork used when no style was published.
const DefaultStyle = "cat"

type spec struct {
	size, glyph, cat int
	foreground       color.NRGBA
	template         bool
}

// Render returns a PNG in the platform's tray geometry and current palette.
func Render(style string) ([]byte, bool, error) {
	if runtime.GOOS == "darwin" && style == DefaultStyle {
		return bytes.Clone(appicons.MacTrayPNG), false, nil
	}
	s := platformSpec()
	img := image.NewNRGBA(image.Rect(0, 0, s.size, s.size))
	template := s.template
	if style == "glyph" {
		mask, err := png.Decode(bytes.NewReader(appicons.TrayGlyphMask(s.glyph)))
		if err != nil {
			return nil, false, err
		}
		if mask.Bounds().Dx() != s.glyph {
			scaled := image.NewAlpha(image.Rect(0, 0, s.glyph, s.glyph))
			xdraw.CatmullRom.Scale(scaled, scaled.Bounds(), mask, mask.Bounds(), draw.Src, nil)
			mask = scaled
		}
		offset := (s.size - s.glyph) / 2
		draw.DrawMask(img, mask.Bounds().Add(image.Pt(offset, offset)), image.NewUniform(s.foreground),
			image.Point{}, mask, mask.Bounds().Min, draw.Src)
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
	// Tray images are small. Avoid allocating deflate tables every time a
	// platform prepares or refreshes an icon.
	encoder := png.Encoder{CompressionLevel: png.NoCompression}
	if err := encoder.Encode(&out, img); err != nil {
		return nil, false, err
	}
	return out.Bytes(), template, nil
}

// Icon serializes image preferences on its owner's thread. It never changes menus.
// The Desktop host invokes it on the mygo main thread.
type Icon struct {
	apply func([]byte, bool) error
	shown string
}

// New binds image updates to the native tray API (or an acceptance observer).
func New(apply func([]byte, bool) error) *Icon { return &Icon{apply: apply} }

// SetStyle avoids duplicate publication. Failed delivery leaves the shown style intact.
func (i *Icon) SetStyle(style string) error {
	if style == i.shown {
		return nil
	}
	return i.put(style)
}

// Refresh redraws the selected style after a platform theme change.
func (i *Icon) Refresh() error {
	style := i.shown
	if style == "" {
		style = DefaultStyle
	}
	return i.put(style)
}
func (i *Icon) put(style string) error {
	data, template, err := Render(style)
	if err != nil {
		return err
	}
	if err = i.apply(data, template); err != nil {
		return err
	}
	i.shown = style
	return nil
}

// WatchTheme observes platform-specific panel configuration. The caller marshals
// changed onto its UI thread. Cancel ctx to release polling resources.
func WatchTheme(ctx context.Context, changed func()) { watchTheme(ctx, changed) }
