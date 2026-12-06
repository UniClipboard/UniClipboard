// Package imagepreview decodes local, bounded previews of original image parts.
package imagepreview

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"os"

	"golang.org/x/image/draw"
	"golang.org/x/image/tiff"
)

const (
	MaxSourceBytes = 128 << 20
	MaxPixels      = 20_000_000
	MaxDimension   = 8192
	MaxEdge        = 1024
)

// Decode reads a staged TIFF or JPEG from disk and returns a small raster. The
// Go codecs allocate a full source raster. Keep this in the preview consumer,
// and call it with serialized decode work and a deadline.
func Decode(ctx context.Context, source *os.File, mediaType string, edge int) (*image.RGBA, image.Point, error) {
	if edge <= 0 || edge > MaxEdge {
		return nil, image.Point{}, errors.New("invalid image preview edge")
	}
	info, err := source.Stat()
	if err != nil {
		return nil, image.Point{}, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > MaxSourceBytes {
		return nil, image.Point{}, errors.New("invalid image preview source")
	}
	decodeConfig, decode := jpeg.DecodeConfig, jpeg.Decode
	switch mediaType {
	case "image/tiff":
		decodeConfig, decode = tiff.DecodeConfig, tiff.Decode
	case "image/jpeg":
	default:
		return nil, image.Point{}, errors.New("unsupported image preview format")
	}
	// A TIFF decoder can follow several offsets back to the same encoded data.
	// Bound aggregate reads while retaining ReaderAt so the source stays on disk.
	reader := &sourceReader{ctx: ctx, reader: source, remaining: 2*info.Size() + 1<<20}
	section := io.NewSectionReader(reader, 0, info.Size())
	cfg, err := decodeConfig(section)
	if err != nil {
		return nil, image.Point{}, err
	}
	if cfg.Width <= 0 || cfg.Width > MaxDimension || cfg.Height <= 0 || cfg.Height > MaxDimension ||
		cfg.Width > MaxPixels/cfg.Height {
		return nil, image.Point{}, errors.New("image dimensions exceed preview limits")
	}
	// The 8-bit TIFF modes allocate at most four bytes per source pixel.
	if mediaType == "image/tiff" {
		switch cfg.ColorModel {
		case color.RGBA64Model, color.NRGBA64Model, color.Gray16Model:
			return nil, image.Point{}, errors.New("unsupported TIFF preview color depth")
		}
	}
	if _, err := section.Seek(0, io.SeekStart); err != nil {
		return nil, image.Point{}, err
	}
	img, err := decode(section)
	if err != nil {
		return nil, image.Point{}, err
	}
	if err := ctx.Err(); err != nil {
		return nil, image.Point{}, err
	}
	dimensions := image.Pt(cfg.Width, cfg.Height)
	size := dimensions
	if longest := max(size.X, size.Y); longest > edge {
		size.X = max(1, size.X*edge/longest)
		size.Y = max(1, size.Y*edge/longest)
	}
	preview := image.NewRGBA(image.Rectangle{Max: size})
	draw.ApproxBiLinear.Scale(preview, preview.Bounds(), img, img.Bounds(), draw.Src, nil)
	return preview, dimensions, nil
}

type sourceReader struct {
	ctx       context.Context
	reader    io.ReaderAt
	remaining int64
}

func (r *sourceReader) ReadAt(p []byte, off int64) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if int64(len(p)) > r.remaining {
		return 0, errors.New("image preview read budget exceeded")
	}
	n, err := r.reader.ReadAt(p, off)
	r.remaining -= int64(n)
	return n, err
}
