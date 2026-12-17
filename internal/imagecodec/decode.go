// Package imagecodec shares bounded image codecs between previews and clipboard writes.
package imagecodec

import (
	"context"
	"errors"
	"image"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"io"
	"os"

	"github.com/gen2brain/h265/heic"
	"github.com/gen2brain/vpx/webp"
	"golang.org/x/image/tiff"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/imagepreview"
)

// DecodeFull returns the first display image at its original resolution.
// It shares the preview admission limits but never scales the clipboard.
func DecodeFull(ctx context.Context, source *os.File, mime string) (image.Image, error) {
	switch mime {
	case clip.JPEG, clip.TIFF:
		config, decode, readOrientation := jpeg.DecodeConfig, jpeg.Decode, jpegOrientation
		if mime == clip.TIFF {
			config, decode, readOrientation = imagepreview.TIFFConfig, tiff.Decode, tiffOrientation
		}
		var orientation int
		return imagepreview.DecodeBounded(ctx, source, func(r io.Reader) (image.Config, error) {
			// ReadAt shares the bounded reader without moving the decoder cursor.
			reader, ok := r.(io.ReaderAt)
			if !ok {
				return image.Config{}, errOrientation
			}
			var err error
			orientation, err = readOrientation(reader)
			if err != nil {
				return image.Config{}, err
			}
			return config(r)
		}, func(r io.Reader) (image.Image, error) {
			img, err := decode(r)
			if err != nil || orientation == 1 {
				return img, err
			}
			return orientedImage{img, orientation}, nil
		})
	case clip.GIF:
		var cfg image.Config
		return imagepreview.DecodeBounded(ctx, source, func(r io.Reader) (image.Config, error) {
			var err error
			cfg, err = gif.DecodeConfig(r)
			return cfg, err
		}, func(r io.Reader) (image.Image, error) {
			first, _, err := FirstGIFFrame(r, cfg)
			return first, err
		})
	case clip.WebP:
		return imagepreview.DecodeBounded(ctx, source, webp.DecodeConfig, DecodeWebP)
	case clip.HEIC, clip.HEIF:
		return imagepreview.DecodeBounded(ctx, source, heic.DecodeConfig, DecodeHEIC)
	default:
		return nil, errors.New("unsupported original image")
	}
}

func DecodeHEIC(r io.Reader) (image.Image, error) {
	return heic.Decode(r, heic.Options{AutoRotate: true, FrameSizeLimit: imagepreview.MaxPixels, Threads: 1})
}

func DecodeWebP(r io.Reader) (image.Image, error) {
	return webp.Decode(r, webp.Options{AutoRotate: true, FrameSizeLimit: imagepreview.MaxPixels, Threads: 1})
}

// FirstGIFFrame preserves the canvas when the first frame is a subrectangle.
func FirstGIFFrame(r io.Reader, cfg image.Config) (image.Image, bool, error) {
	first, err := gif.Decode(r)
	canvas := image.Rect(0, 0, cfg.Width, cfg.Height)
	if err != nil || first.Bounds() == canvas {
		return first, false, err
	}
	preview := image.NewRGBA(canvas)
	draw.Draw(preview, first.Bounds(), first, first.Bounds().Min, draw.Src)
	return preview, true, nil
}
