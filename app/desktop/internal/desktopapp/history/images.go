package history

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"

	"github.com/disintegration/imaging"
	_ "golang.org/x/image/bmp" // Register BMP for image.DecodeConfig and bitmap reconstruction.
	"golang.org/x/image/webp"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/imagecodec"
	api "github.com/uniclipboard/unic/internal/localapi"
)

const (
	thumbnailMemoryBudget = 32 << 20
)

func thumbnailEdge(count int) int {
	edge := 256
	// CPU base/mips and a reconstructed PNG fit within three RGBA rasters,
	// with an additional per-image allowance for the small-image headers.
	for edge > 16 && (12*edge*edge+1024)*max(1, count) > thumbnailMemoryBudget {
		edge /= 2
	}
	return edge
}

func matches(p *model.Picture, edge int) bool {
	return (p.Edge == 0 && edge == 0) || (p.Edge > 0 && edge > 0 && p.Edge <= edge)
}

// Preserve oriented dimensions. Encode thumbnails and composed GIF frames
// as PNG. Other selected streaming previews keep their original encoding.
func ReadPreviewImage(ctx context.Context, r io.Reader, edge int, decoder model.Decoder) (*model.Picture, model.Problem) {
	if ctx.Err() != nil {
		return nil, model.ReadFailed
	}
	var sizeHint int64
	var mapOriginal bool
	decodeConfig := image.DecodeConfig
	if content, ok := r.(api.HistoryContent); ok {
		sizeHint = content.Size
		mapOriginal = content.MIME == clip.PNG
		if content.MIME == clip.WebP {
			decodeConfig = func(r io.Reader) (image.Config, string, error) {
				cfg, err := webp.DecodeConfig(r)
				return cfg, "webp", err
			}
		}
	}
	r = previewContextReader{ctx: ctx, reader: r}
	var raw []byte
	var raster image.Image
	var problem model.Problem
	var releaseInput func()
	p := &model.Picture{Edge: edge}
	if edge > 0 {
		raster, problem = thumbnail(ctx, p, r, decodeConfig)
	} else {
		var err error
		raw, releaseInput, err = readOriginalPreviewInput(r, sizeHint, mapOriginal, decoder)
		defer func() {
			if releaseInput != nil {
				releaseInput()
			}
		}()
		if errors.Is(err, model.ErrPreviewInputTooLarge) {
			return nil, model.TooLarge
		}
		if err != nil {
			return nil, model.ReadFailed
		}
		raster, problem = originalRaster(raw, decodeConfig)
	}
	if problem != model.ContentOK {
		return nil, problem
	}
	if raster != nil {
		if releaseInput != nil {
			releaseInput()
			releaseInput = nil
		}
		// Keep encoded reconstruction data so accelerated painting can release
		// the decoded pixels, including for a composed GIF preview.
		var encoded bytes.Buffer
		encoder := png.Encoder{CompressionLevel: png.BestSpeed}
		if err := encoder.Encode(&encoded, raster); err != nil {
			return nil, model.InvalidImage
		}
		if encoded.Len() > model.StreamPreviewBytes {
			return nil, model.TooLarge
		}
		raw = encoded.Bytes()
	}
	size, err := decoder.Decode(raw, releaseInput)
	if err != nil {
		return nil, model.InvalidImage
	}
	releaseInput = nil // The renderer now owns the backing store.
	if edge == 0 {
		p.Width, p.Height = size.X, size.Y
	}
	if ctx.Err() != nil {
		return nil, model.ReadFailed
	}
	return p, model.ContentOK
}

// GIF may need the first frame composed onto its logical canvas.
// A nil raster lets the renderer keep the original encoding.
func originalRaster(raw []byte, decodeConfig func(io.Reader) (image.Config, string, error)) (image.Image, model.Problem) {
	cfg, format, err := decodeConfig(bytes.NewReader(raw))
	if err != nil || format == "heic" || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width) > 16_000_000/int64(cfg.Height) {
		return nil, model.InvalidImage
	}
	switch format {
	case "gif":
		raster, composed, err := imagecodec.FirstGIFFrame(bytes.NewReader(raw), cfg)
		if err != nil {
			return nil, model.InvalidImage
		}
		if composed {
			return raster, model.ContentOK
		}
	case "webp":
		if !stillWebPFrameMatches(bytes.NewReader(raw), cfg) {
			return nil, model.InvalidImage
		}
	}
	return nil, model.ContentOK
}

func thumbnail(ctx context.Context, p *model.Picture, r io.Reader, decodeConfig func(io.Reader) (image.Config, string, error)) (image.Image, model.Problem) {
	// Do not let a hostile dimension header grow its replay buffer past
	// the existing encoded-input budget. The extra overflow byte is only
	// enabled after DecodeConfig has finished retaining the header.
	limited := &io.LimitedReader{R: r, N: model.StreamPreviewBytes}
	// Keep codec-sized reads from becoming separate local-socket reads.
	// The shared limit stays beneath this buffer, including replay/drain.
	buffered := bufio.NewReaderSize(limited, 64<<10)
	var header bytes.Buffer
	cfg, format, err := decodeConfig(io.TeeReader(buffered, &header))
	if err != nil || format == "heic" || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width) > 16_000_000/int64(cfg.Height) {
		return nil, model.InvalidImage
	}
	limited.N++
	decoded, err := decodeStreamingRaster(io.MultiReader(bytes.NewReader(header.Bytes()), buffered), cfg, format)
	if err != nil {
		return nil, model.InvalidImage
	}
	if _, err := io.Copy(io.Discard, buffered); err != nil {
		return nil, model.ReadFailed
	}
	if limited.N <= 0 {
		return nil, model.TooLarge
	}
	header = bytes.Buffer{}
	if ctx.Err() != nil {
		return nil, model.ReadFailed
	}
	p.Width, p.Height = decoded.Bounds().Dx(), decoded.Bounds().Dy()
	raster := imaging.Fit(decoded, p.Edge, p.Edge, imaging.Lanczos)
	if ctx.Err() != nil {
		return nil, model.ReadFailed
	}
	return raster, model.ContentOK
}

func readOriginalPreviewInput(r io.Reader, sizeHint int64, mapOriginal bool, decoder model.Decoder) ([]byte, func(), error) {
	limited := io.LimitReader(r, model.StreamPreviewBytes+1)
	if mapOriginal && decoder.MapOriginal != nil && sizeHint >= 2<<20 && sizeHint <= model.StreamPreviewBytes {
		data, release, err := decoder.MapOriginal(limited)
		if data != nil || err != nil {
			return data, release, err
		}
	}
	var raw []byte
	var err error
	if sizeHint > 0 && sizeHint <= model.StreamPreviewBytes {
		// Reserve once. Expose only Write so CopyBuffer uses its fixed-size
		// socket reads instead of delegating to Buffer.ReadFrom.
		var encoded bytes.Buffer
		encoded.Grow(int(sizeHint))
		_, err = io.CopyBuffer(struct{ io.Writer }{&encoded}, limited, make([]byte, 64<<10))
		raw = encoded.Bytes()
	} else {
		raw, err = io.ReadAll(limited)
	}
	if err == nil && len(raw) > model.StreamPreviewBytes {
		err = model.ErrPreviewInputTooLarge
	}
	return raw, nil, err
}

func decodeStreamingRaster(r io.Reader, cfg image.Config, format string) (image.Image, error) {
	switch format {
	case "gif":
		first, _, err := imagecodec.FirstGIFFrame(r, cfg)
		return first, err
	case "webp":
		return webp.Decode(r)
	default:
		return imaging.Decode(r, imaging.AutoOrientation(true))
	}
}

// Codec reads observe cancellation even when their source is already buffered.
// Full decode/resize calls remain bounded by the existing pixel limit.
type previewContextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r previewContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}
