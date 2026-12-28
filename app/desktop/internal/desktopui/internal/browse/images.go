package browse

import (
	"time"

	"github.com/egoist/mygo/ui"
	_ "golang.org/x/image/bmp" // Register BMP for image.DecodeConfig and mygo's bitmap reconstruction.
)

// One shared owner follows an image through cache, projections and selection.
// An edge of zero denotes the selected preview tier.
type Image struct {
	Bitmap        *ui.Bitmap
	Width, Height int
	Edge          int
	MediaType     string
	Reduced       bool
	firstFrame    time.Time
	Released      bool
	Thumbnail     *Image
}

type Preview struct {
	Source  ui.ImageSource
	history *Image
}

func (preview Preview) ShowsOriginalSize() bool {
	return preview.history == nil || !preview.history.Reduced
}

func (e Entry) PreviewImage() Preview {
	if e.Picture != nil {
		return Preview{Source: e.Picture.Bitmap, history: e.Picture}
	}
	return Preview{Source: e.Image}
}

func (preview Preview) DrawOver() func(*ui.Painter, ui.Rect) {
	if preview.history != nil && !preview.history.Released {
		return preview.history.afterAcceleratedPaint
	}
	return nil
}

func (preview Preview) Element() *ui.ImageElement {
	var element *ui.ImageElement
	switch source := preview.Source.(type) {
	case nil:
		element = ui.Image((*ui.Bitmap)(nil))
	case *ui.Bitmap:
		element = ui.Image(source)
	case *ui.SVG:
		element = ui.Image(source)
	default:
		element = ui.Image(func() ui.ImageSource { return source })
	}
	if drawOver := preview.DrawOver(); drawOver != nil {
		element.DrawOver(drawOver)
	}
	return element
}

// Release on a later accelerated frame so the preceding frame can upload the
// pixels. The redraw belongs to the mounted element and does not rerun the
// view. mygo retains the encoded data for texture recovery.
func (p *Image) afterAcceleratedPaint(paint *ui.Painter, _ ui.Rect) {
	if p.Released {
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
		p.Bitmap.ReleasePixels()
		p.Released = true
	}
}

func ImageDimensions(v Entry) (float32, float32) {
	if v.Picture != nil {
		return float32(v.Picture.Width), float32(v.Picture.Height)
	}
	return ui.ImageSize(v.Image)
}

func (preview Preview) MediaType() string {
	if preview.history != nil {
		return preview.history.MediaType
	}
	return ""
}
