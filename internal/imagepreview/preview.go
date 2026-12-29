// Package imagepreview decodes local, bounded previews of original image parts.
package imagepreview

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"os"

	"golang.org/x/image/draw"
	"golang.org/x/image/tiff"

	"github.com/uniclipboard/unic/internal/clip"
)

const (
	MaxSourceBytes = 128 << 20
	MaxPixels      = 20_000_000
	MaxDimension   = 8192
	MaxEdge        = 1024
)

// Decode reads a staged PNG, JPEG or TIFF and returns a bounded preview.
func Decode(ctx context.Context, source *os.File, mediaType string, edge int) (*image.RGBA, image.Point, error) {
	switch mediaType {
	case clip.PNG:
		return DecodeWith(ctx, source, edge, png.DecodeConfig, png.Decode)
	case clip.JPEG:
		return DecodeWith(ctx, source, edge, jpeg.DecodeConfig, jpeg.Decode)
	case clip.TIFF:
		return DecodeWith(ctx, source, edge, TIFFConfig, tiff.Decode)
	default:
		return nil, image.Point{}, errors.New("unsupported image preview format")
	}
}

func TIFFConfig(r io.Reader) (image.Config, error) {
	cfg, err := tiff.DecodeConfig(r)
	if err != nil {
		return image.Config{}, err
	}
	// The 8-bit TIFF modes allocate at most four bytes per source pixel.
	switch cfg.ColorModel {
	case color.RGBA64Model, color.NRGBA64Model, color.Gray16Model:
		return image.Config{}, errors.New("unsupported TIFF preview color depth")
	}
	return cfg, nil
}

// DecodeWith checks source and raster dimensions, then scales the decoded
// image. The codec receives a seekable reader with a shared read budget.
func DecodeWith(ctx context.Context, source *os.File, edge int, decodeConfig func(io.Reader) (image.Config, error), decode func(io.Reader) (image.Image, error)) (*image.RGBA, image.Point, error) {
	if edge <= 0 || edge > MaxEdge {
		return nil, image.Point{}, errors.New("invalid image preview edge")
	}
	img, err := DecodeBounded(ctx, source, decodeConfig, decode)
	if err != nil {
		return nil, image.Point{}, err
	}
	return downsample(img, edge)
}

func downsample(img image.Image, edge int) (*image.RGBA, image.Point, error) {
	dimensions := img.Bounds().Size()
	size := dimensions
	if longest := max(size.X, size.Y); longest > edge {
		size.X = max(1, size.X*edge/longest)
		size.Y = max(1, size.Y*edge/longest)
	}
	preview := image.NewRGBA(image.Rectangle{Max: size})
	draw.ApproxBiLinear.Scale(preview, preview.Bounds(), img, img.Bounds(), draw.Src, nil)
	return preview, dimensions, nil
}

// DecodeBounded checks byte and raster limits before decoding at full resolution.
func DecodeBounded(ctx context.Context, source *os.File, decodeConfig func(io.Reader) (image.Config, error), decode func(io.Reader) (image.Image, error)) (image.Image, error) {
	info, err := source.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > MaxSourceBytes {
		return nil, errors.New("invalid image preview source")
	}
	return decodeReader(ctx, source, info.Size(), decodeConfig, decode)
}

// DecodeSnapshot applies the same limits to a memory-backed clipboard part.
func DecodeSnapshot(ctx context.Context, data []byte, format string, edge int) (*image.RGBA, image.Point, error) {
	if edge <= 0 || edge > MaxEdge || len(data) == 0 || len(data) > MaxSourceBytes {
		return nil, image.Point{}, errors.New("invalid image preview")
	}
	config, decode := png.DecodeConfig, png.Decode
	switch format {
	case clip.PNG:
	case clip.JPEG:
		config, decode = jpeg.DecodeConfig, jpeg.Decode
	case clip.TIFF:
		config, decode = TIFFConfig, tiff.Decode
	default:
		return nil, image.Point{}, errors.New("unsupported image preview format")
	}
	img, err := decodeReader(ctx, bytes.NewReader(data), int64(len(data)), config, decode)
	if err != nil {
		return nil, image.Point{}, err
	}
	return downsample(img, edge)
}

func decodeReader(ctx context.Context, source io.ReaderAt, size int64, decodeConfig func(io.Reader) (image.Config, error), decode func(io.Reader) (image.Image, error)) (image.Image, error) {
	// Container decoders can revisit encoded offsets. Keep the staged source
	// seekable and cap the total number of bytes read across both passes.
	reader := &sourceReader{ctx: ctx, reader: source, remaining: 2*size + 1<<20}
	section := io.NewSectionReader(reader, 0, size)
	cfg, err := decodeConfig(section)
	if err != nil {
		return nil, err
	}
	if !validDimensions(cfg.Width, cfg.Height) {
		return nil, errors.New("image dimensions exceed preview limits")
	}
	if _, err := section.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	img, err := decode(section)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dimensions := img.Bounds().Size()
	if !validDimensions(dimensions.X, dimensions.Y) {
		return nil, errors.New("decoded image dimensions exceed preview limits")
	}
	return img, nil
}

func validDimensions(width, height int) bool {
	return width > 0 && width <= MaxDimension && height > 0 && height <= MaxDimension && width <= MaxPixels/height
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
