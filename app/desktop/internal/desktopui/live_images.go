package desktopui

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"os"
	"time"

	"github.com/disintegration/imaging"
	"github.com/egoist/mygo/ui"
	"github.com/gen2brain/h265/heic"
	_ "golang.org/x/image/webp"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/internal/imagepreview"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/wire"
)

const thumbnailMemoryBudget = 32 << 20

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

func (image bitmapPreview) element(c *ui.Context) ui.Element {
	element := ui.Image(c, image.source)
	if drawOver := image.drawOver(); drawOver != nil {
		return element.DrawOver(drawOver)
	}
	return element
}

// Release on a later accelerated frame so the preceding frame can upload the
// pixels. mygo retains the encoded data for texture recovery.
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
		paint.After(time.Millisecond)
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

// Preserve the original payload and oriented dimensions. Only neighbors are
// re-encoded into a bounded thumbnail; the selected image uses mygo's decoder.
func readPreviewImage(ctx context.Context, r io.Reader, edge int) (*historyImage, string) {
	if ctx.Err() != nil {
		return nil, "读取内容失败。"
	}
	var sizeHint int64
	if content, ok := r.(api.HistoryContent); ok {
		sizeHint = content.Size
	}
	r = previewContextReader{ctx: ctx, reader: r}
	const limit = 32 << 20
	var raw []byte
	var err error
	var cfg image.Config
	p := &historyImage{edge: edge}
	if edge > 0 {
		// Do not let a hostile dimension header grow its replay buffer past
		// the existing encoded-input budget. The extra overflow byte is only
		// enabled after DecodeConfig has finished retaining the header.
		limited := &io.LimitedReader{R: r, N: limit}
		// Keep codec-sized reads from becoming separate local-socket reads.
		// The shared limit stays beneath this buffer, including replay/drain.
		buffered := bufio.NewReaderSize(limited, 64<<10)
		var header bytes.Buffer
		var format string
		cfg, format, err = image.DecodeConfig(io.TeeReader(buffered, &header))
		if err != nil || format == "heic" || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width) > 16_000_000/int64(cfg.Height) {
			return nil, "图片无法预览。"
		}
		limited.N++
		decoded, err := imaging.Decode(io.MultiReader(bytes.NewReader(header.Bytes()), buffered), imaging.AutoOrientation(true))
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
		thumb := imaging.Fit(decoded, edge, edge, imaging.Lanczos)
		if ctx.Err() != nil {
			return nil, "读取内容失败。"
		}
		var encoded bytes.Buffer
		encoder := png.Encoder{CompressionLevel: png.BestSpeed}
		if err := encoder.Encode(&encoded, thumb); err != nil {
			return nil, "图片无法预览。"
		}
		raw = encoded.Bytes()
	} else {
		if sizeHint > 0 && sizeHint <= limit {
			// Reserve the known input once, with bounded socket read requests.
			// Keep the actual byte limit independent of this optional hint.
			var encoded bytes.Buffer
			encoded.Grow(int(sizeHint))
			// Expose only Write so CopyBuffer keeps its fixed read buffer instead
			// of delegating to Buffer.ReadFrom's whole-capacity read requests.
			_, err = io.CopyBuffer(struct{ io.Writer }{&encoded}, io.LimitReader(r, limit+1), make([]byte, 64<<10))
			raw = encoded.Bytes()
		} else {
			raw, err = io.ReadAll(io.LimitReader(r, limit+1))
		}
		if err != nil {
			return nil, "读取内容失败。"
		}
		if len(raw) > limit {
			return nil, "内容超过预览大小限制。"
		}
		var format string
		cfg, format, err = image.DecodeConfig(bytes.NewReader(raw))
		if err != nil || format == "heic" || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width) > 16_000_000/int64(cfg.Height) {
			return nil, "图片无法预览。"
		}
	}
	p.bitmap, err = ui.DecodeBitmap(raw)
	if err != nil {
		return nil, "图片无法预览。"
	}
	if edge == 0 {
		p.width, p.height = p.bitmap.Size()
	}
	if ctx.Err() != nil {
		return nil, "读取内容失败。"
	}
	return p, ""
}

func isHEIFPreviewMIME(mediaType string) bool {
	return mediaType == engine.MimeHEIC || mediaType == engine.MimeHEIF
}

func readHEIFImagePreview(ctx context.Context, content api.HistoryContent, edge int) (*historyImage, string) {
	if content.Size > imagepreview.MaxSourceBytes {
		return nil, "内容超过预览大小限制。"
	}
	staged, err := wire.StageOriginalImage("", content.MIME, content.Size, previewContextReader{ctx: ctx, reader: content})
	if err != nil {
		return nil, "读取内容失败。"
	}
	defer func() { _ = os.Remove(staged.Path) }()
	source, err := os.Open(staged.Path)
	if err != nil {
		return nil, "图片无法预览。"
	}
	defer func() { _ = source.Close() }()
	maxEdge := edge
	if maxEdge == 0 {
		maxEdge = imagepreview.MaxEdge
	}
	preview, dimensions, err := decodeHEIFPreview(ctx, source, staged.Size, maxEdge)
	if err != nil {
		return nil, "图片无法预览。"
	}
	var data bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := encoder.Encode(&data, preview); err != nil || ctx.Err() != nil {
		return nil, "图片无法预览。"
	}
	bitmap, err := ui.DecodeBitmap(data.Bytes())
	if err != nil {
		return nil, "图片无法预览。"
	}
	w, h := bitmap.Size()
	return &historyImage{
		bitmap: bitmap, width: dimensions.X, height: dimensions.Y, edge: edge,
		mediaType: content.MIME, reduced: w != dimensions.X || h != dimensions.Y,
	}, ""
}

func decodeHEIFPreview(ctx context.Context, source *os.File, size int64, edge int) (image.Image, image.Point, error) {
	reader := io.NewSectionReader(source, 0, size)
	cfg, err := heic.DecodeConfig(previewContextReader{ctx: ctx, reader: reader})
	if err != nil {
		return nil, image.Point{}, err
	}
	withinLimits := func(width, height int) bool {
		return width > 0 && width <= imagepreview.MaxDimension && height > 0 && height <= imagepreview.MaxDimension &&
			width <= imagepreview.MaxPixels/height
	}
	if !withinLimits(cfg.Width, cfg.Height) {
		return nil, image.Point{}, errors.New("image dimensions exceed preview limits")
	}
	if err := ctx.Err(); err != nil {
		return nil, image.Point{}, err
	}
	// A fresh, seekable view lets the decoder read only the regions it needs.
	// Apply the pixel limit to the encoded frames as well as the image header.
	decoded, err := heic.Decode(io.NewSectionReader(source, 0, size), heic.Options{
		AutoRotate:     true,
		FrameSizeLimit: imagepreview.MaxPixels,
		Threads:        1,
	})
	if err != nil {
		return nil, image.Point{}, err
	}
	if err := ctx.Err(); err != nil {
		return nil, image.Point{}, err
	}
	dimensions := decoded.Bounds().Size()
	if !withinLimits(dimensions.X, dimensions.Y) {
		return nil, image.Point{}, errors.New("decoded image dimensions exceed preview limits")
	}
	return imaging.Fit(decoded, edge, edge, imaging.Lanczos), dimensions, nil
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
