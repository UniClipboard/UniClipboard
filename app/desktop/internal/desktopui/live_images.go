package desktopui

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"image"
	"image/draw"
	"image/gif"
	"image/png"
	"io"
	"runtime"
	"time"

	"github.com/disintegration/imaging"
	"github.com/egoist/mygo/ui"
	_ "golang.org/x/image/bmp" // Register BMP for image.DecodeConfig and mygo's bitmap reconstruction.
	"golang.org/x/image/webp"

	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
)

const (
	thumbnailMemoryBudget = 32 << 20
	streamPreviewBytes    = 32 << 20
)

var errPreviewInputTooLarge = errors.New("encoded preview exceeds size limit")

// The darwin implementation can back large originals with a private file.
// A nil slice and nil error means no source bytes were consumed.
var mapPreviewOriginal func(io.Reader) ([]byte, func(), error)

// One shared owner follows an image through cache, projections and selection.
// An edge of zero denotes the selected preview tier.
type historyImage struct {
	bitmap        *ui.Bitmap
	width, height int
	edge          int
	mediaType     string
	reduced       bool
	firstFrame    time.Time
	released      bool
	thumbnail     *historyImage
}

type bitmapPreview struct {
	source  ui.ImageSource
	history *historyImage
}

func (preview bitmapPreview) showsOriginalSize() bool {
	return preview.history == nil || !preview.history.reduced
}

func (e entry) bitmapPreview() bitmapPreview {
	if e.picture != nil {
		return bitmapPreview{source: e.picture.bitmap, history: e.picture}
	}
	return bitmapPreview{source: e.image}
}

func (image bitmapPreview) drawOver() func(*ui.Painter, ui.Rect) {
	if image.history != nil && !image.history.released {
		return image.history.afterAcceleratedPaint
	}
	return nil
}

func (preview bitmapPreview) element() *ui.ImageElement {
	var element *ui.ImageElement
	switch source := preview.source.(type) {
	case nil:
		element = ui.Image((*ui.Bitmap)(nil))
	case *ui.Bitmap:
		element = ui.Image(source)
	case *ui.SVG:
		element = ui.Image(source)
	default:
		element = ui.Image(func() ui.ImageSource { return source })
	}
	if drawOver := preview.drawOver(); drawOver != nil {
		element.DrawOver(drawOver)
	}
	return element
}

// Release on a later accelerated frame so the preceding frame can upload the
// pixels. The redraw belongs to the mounted element and does not rerun the
// view. mygo retains the encoded data for texture recovery.
func (p *historyImage) afterAcceleratedPaint(paint *ui.Painter, _ ui.Rect) {
	if p.released {
		return
	}
	if !paint.Accelerated() {
		// Software drawing still needs the pixels. Releasing them here would
		// cause mygo to decode the same image again.
		p.firstFrame = time.Time{}
		return
	}
	now := paint.Now()
	if p.firstFrame.IsZero() {
		p.firstFrame = now
		paint.RepaintAfter(time.Millisecond)
	} else if !p.firstFrame.Equal(now) {
		p.bitmap.ReleasePixels()
		p.released = true
	}
}

func thumbnailEdge(count int) int {
	edge := 256
	// CPU base/mips and a reconstructed PNG fit within three RGBA rasters,
	// with an additional per-image allowance for the small-image headers.
	for edge > 16 && (12*edge*edge+1024)*max(1, count) > thumbnailMemoryBudget {
		edge /= 2
	}
	return edge
}

func (p *historyImage) matches(edge int) bool {
	return (p.edge == 0 && edge == 0) || (p.edge > 0 && edge > 0 && p.edge <= edge)
}

func imageDimensions(v entry) (float32, float32) {
	if v.picture != nil {
		return float32(v.picture.width), float32(v.picture.height)
	}
	return ui.ImageSize(v.image)
}

// Preserve oriented dimensions. Encode thumbnails and composed GIF frames
// as PNG. Other selected streaming previews keep their original encoding.
func readPreviewImage(ctx context.Context, r io.Reader, edge int) (*historyImage, string) {
	if ctx.Err() != nil {
		return nil, "读取内容失败。"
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
	var err error
	var cfg image.Config
	var format string
	var raster image.Image
	var releaseInput func()
	p := &historyImage{edge: edge}
	if edge > 0 {
		// Do not let a hostile dimension header grow its replay buffer past
		// the existing encoded-input budget. The extra overflow byte is only
		// enabled after DecodeConfig has finished retaining the header.
		limited := &io.LimitedReader{R: r, N: streamPreviewBytes}
		// Keep codec-sized reads from becoming separate local-socket reads.
		// The shared limit stays beneath this buffer, including replay/drain.
		buffered := bufio.NewReaderSize(limited, 64<<10)
		var header bytes.Buffer
		cfg, format, err = decodeConfig(io.TeeReader(buffered, &header))
		if err != nil || format == "heic" || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width) > 16_000_000/int64(cfg.Height) {
			return nil, "图片无法预览。"
		}
		limited.N++
		decoded, err := decodeStreamingRaster(io.MultiReader(bytes.NewReader(header.Bytes()), buffered), cfg, format)
		if err != nil {
			return nil, "图片无法预览。"
		}
		if _, err := io.Copy(io.Discard, buffered); err != nil {
			return nil, "读取内容失败。"
		}
		if limited.N <= 0 {
			return nil, "内容超过预览大小限制。"
		}
		header = bytes.Buffer{}
		if ctx.Err() != nil {
			return nil, "读取内容失败。"
		}
		p.width, p.height = decoded.Bounds().Dx(), decoded.Bounds().Dy()
		raster = imaging.Fit(decoded, edge, edge, imaging.Lanczos)
		if ctx.Err() != nil {
			return nil, "读取内容失败。"
		}
	} else {
		raw, releaseInput, err = readOriginalPreviewInput(r, sizeHint, mapOriginal)
		defer func() {
			if releaseInput != nil {
				releaseInput()
			}
		}()
		if errors.Is(err, errPreviewInputTooLarge) {
			return nil, "内容超过预览大小限制。"
		}
		if err != nil {
			return nil, "读取内容失败。"
		}
		cfg, format, err = decodeConfig(bytes.NewReader(raw))
		if err != nil || format == "heic" || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width) > 16_000_000/int64(cfg.Height) {
			return nil, "图片无法预览。"
		}
		switch format {
		case "gif":
			var composed bool
			raster, composed, err = firstGIFFrame(bytes.NewReader(raw), cfg)
			if err != nil {
				return nil, "图片无法预览。"
			}
			if !composed {
				raster = nil
			}
		case "webp":
			if !stillWebPFrameMatches(bytes.NewReader(raw), cfg) {
				return nil, "图片无法预览。"
			}
		}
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
			return nil, "图片无法预览。"
		}
		if encoded.Len() > streamPreviewBytes {
			return nil, "内容超过预览大小限制。"
		}
		raw = encoded.Bytes()
	}
	p.bitmap, err = ui.DecodeBitmap(raw)
	if err != nil {
		return nil, "图片无法预览。"
	}
	if releaseInput != nil {
		// Bitmap keeps the byte slice for texture reconstruction. It owns the
		// mapping until neither the view nor the renderer can use the bitmap.
		runtime.AddCleanup(p.bitmap, func(release func()) { release() }, releaseInput)
		releaseInput = nil
	}
	if edge == 0 {
		p.width, p.height = p.bitmap.Size()
	}
	if ctx.Err() != nil {
		return nil, "读取内容失败。"
	}
	return p, ""
}

func readOriginalPreviewInput(r io.Reader, sizeHint int64, mapOriginal bool) ([]byte, func(), error) {
	limited := io.LimitReader(r, streamPreviewBytes+1)
	if mapOriginal && mapPreviewOriginal != nil && sizeHint >= 2<<20 && sizeHint <= streamPreviewBytes {
		data, release, err := mapPreviewOriginal(limited)
		if data != nil || err != nil {
			return data, release, err
		}
	}
	var raw []byte
	var err error
	if sizeHint > 0 && sizeHint <= streamPreviewBytes {
		// Reserve once. Expose only Write so CopyBuffer uses its fixed-size
		// socket reads instead of delegating to Buffer.ReadFrom.
		var encoded bytes.Buffer
		encoded.Grow(int(sizeHint))
		_, err = io.CopyBuffer(struct{ io.Writer }{&encoded}, limited, make([]byte, 64<<10))
		raw = encoded.Bytes()
	} else {
		raw, err = io.ReadAll(limited)
	}
	if err == nil && len(raw) > streamPreviewBytes {
		err = errPreviewInputTooLarge
	}
	return raw, nil, err
}

func decodeStreamingRaster(r io.Reader, cfg image.Config, format string) (image.Image, error) {
	switch format {
	case "gif":
		first, _, err := firstGIFFrame(r, cfg)
		return first, err
	case "webp":
		return webp.Decode(r)
	default:
		return imaging.Decode(r, imaging.AutoOrientation(true))
	}
}

func firstGIFFrame(r io.Reader, cfg image.Config) (image.Image, bool, error) {
	first, err := gif.Decode(r)
	canvas := image.Rect(0, 0, cfg.Width, cfg.Height)
	if err != nil || first.Bounds() == canvas {
		return first, false, err
	}
	preview := image.NewRGBA(canvas)
	draw.Draw(preview, first.Bounds(), first, first.Bounds().Min, draw.Src)
	return preview, true, nil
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
