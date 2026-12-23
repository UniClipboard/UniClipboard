package desktopui

import (
	"time"

	"github.com/egoist/mygo/ui"
	_ "golang.org/x/image/bmp" // Register BMP for image.DecodeConfig and mygo's bitmap reconstruction.
)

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

func imageDimensions(v entry) (float32, float32) {
	if v.picture != nil {
		return float32(v.picture.width), float32(v.picture.height)
	}
	return ui.ImageSize(v.image)
}
