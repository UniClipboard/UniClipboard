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

	"github.com/gen2brain/h265/heic"
	animatedwebp "github.com/gen2brain/vpx/webp"
	"golang.org/x/image/draw"
	"golang.org/x/image/riff"
	"golang.org/x/image/tiff"
	"golang.org/x/image/vp8"
	"golang.org/x/image/vp8l"
	"golang.org/x/image/webp"

	"github.com/uniclipboard/unic/internal/clip"
)

const (
	MaxSourceBytes = 128 << 20
	MaxPixels      = 20_000_000
	MaxDimension   = 8192
	MaxEdge        = 1024
)

type ReadMode uint8

const (
	Unsupported ReadMode = iota
	Stream
	Stage
)

// Mode gives the read strategy for a history representation or a detected
// single-file format. A nil prefix can be used to check support.
func Mode(mime string, file bool, prefix []byte) ReadMode {
	return formatFor(mime, file, prefix).mode
}

type previewFormat struct {
	mode   ReadMode
	config func(io.Reader) (image.Config, error)
	decode func(io.Reader) (image.Image, error)
}

func formatFor(mime string, file bool, prefix []byte) previewFormat {
	fileMode := Stage
	if file {
		fileMode = Stream
	}
	switch mime {
	case clip.PNG, clip.GIF, "image/bmp":
		return previewFormat{mode: Stream}
	case clip.JPEG:
		return previewFormat{fileMode, jpeg.DecodeConfig, jpeg.Decode}
	case clip.TIFF:
		return previewFormat{fileMode, tiff.DecodeConfig, tiff.Decode}
	case clip.HEIC, clip.HEIF:
		return previewFormat{Stage, heic.DecodeConfig, func(r io.Reader) (image.Image, error) {
			return heic.Decode(r, heic.Options{AutoRotate: true, FrameSizeLimit: MaxPixels, Threads: 1})
		}}
	case clip.WebP:
		// The animation flag is bit 1 of the VP8X feature byte.
		if len(prefix) >= 21 && string(prefix[12:16]) == "VP8X" && prefix[20]&0x02 != 0 {
			return previewFormat{Stage, animatedwebp.DecodeConfig, func(r io.Reader) (image.Image, error) {
				return animatedwebp.Decode(r, animatedwebp.Options{AutoRotate: true, FrameSizeLimit: MaxPixels, Threads: 1})
			}}
		}
		return previewFormat{fileMode, webp.DecodeConfig, webp.Decode}
	default:
		return previewFormat{}
	}
}

// Decode reads a staged original from disk and returns a small raster and its
// original display dimensions. The Go codecs may allocate a full source
// raster. Call Decode with serialized work and a deadline.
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
	// Container decoders can revisit encoded offsets. Keep the staged source
	// seekable and cap the total number of bytes read across both passes.
	reader := &sourceReader{ctx: ctx, reader: source, remaining: 2*info.Size() + 1<<20}
	section := io.NewSectionReader(reader, 0, info.Size())
	var prefix [21]byte
	var header []byte
	if mediaType == clip.WebP {
		if _, err := section.ReadAt(prefix[:], 0); err == nil {
			header = prefix[:]
		}
	}
	format := formatFor(mediaType, false, header)
	if format.mode != Stage {
		return nil, image.Point{}, errors.New("unsupported image preview format")
	}
	cfg, err := format.config(section)
	if err != nil {
		return nil, image.Point{}, err
	}
	if !validDimensions(cfg.Width, cfg.Height) {
		return nil, image.Point{}, errors.New("image dimensions exceed preview limits")
	}
	// The 8-bit TIFF modes allocate at most four bytes per source pixel.
	if mediaType == clip.TIFF {
		switch cfg.ColorModel {
		case color.RGBA64Model, color.NRGBA64Model, color.Gray16Model:
			return nil, image.Point{}, errors.New("unsupported TIFF preview color depth")
		}
	}
	if _, err := section.Seek(0, io.SeekStart); err != nil {
		return nil, image.Point{}, err
	}
	img, err := format.decode(section)
	if err != nil {
		return nil, image.Point{}, err
	}
	if err := ctx.Err(); err != nil {
		return nil, image.Point{}, err
	}
	dimensions := img.Bounds().Size()
	if !validDimensions(dimensions.X, dimensions.Y) {
		return nil, image.Point{}, errors.New("decoded image dimensions exceed preview limits")
	}
	size := dimensions
	if longest := max(size.X, size.Y); longest > edge {
		size.X = max(1, size.X*edge/longest)
		size.Y = max(1, size.Y*edge/longest)
	}
	preview := image.NewRGBA(image.Rectangle{Max: size})
	draw.ApproxBiLinear.Scale(preview, preview.Bounds(), img, img.Bounds(), draw.Src, nil)
	return preview, dimensions, nil
}

func validDimensions(width, height int) bool {
	return width > 0 && width <= MaxDimension && height > 0 && height <= MaxDimension && width <= MaxPixels/height
}

// StillWebPFrameMatches checks the coded frame before a bitmap keeps the
// original WebP for reconstruction. DecodeConfig can return the VP8X canvas
// dimensions without inspecting the VP8 or VP8L frame header.
func StillWebPFrameMatches(r io.Reader, canvas image.Config) bool {
	form, chunks, err := riff.NewReader(r)
	if err != nil || string(form[:]) != "WEBP" {
		return false
	}
	for {
		id, size, payload, err := chunks.Next()
		if err != nil {
			return false
		}
		switch string(id[:]) {
		case "VP8 ":
			decoder := vp8.NewDecoder()
			decoder.Init(payload, int(size))
			frame, err := decoder.DecodeFrameHeader()
			return err == nil && frame.KeyFrame && frame.Width == canvas.Width && frame.Height == canvas.Height
		case "VP8L":
			frame, err := vp8l.DecodeConfig(payload)
			return err == nil && frame.Width == canvas.Width && frame.Height == canvas.Height
		case "ANIM", "ANMF":
			return false
		}
	}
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
