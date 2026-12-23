package history

import (
	"context"
	"errors"
	"image"
	"io"
	"os"
)

// Decoder is allocated for one read. The binding keeps all render objects.
// Bitmap takes ownership of release on success. On error the caller releases
// the mapped bytes immediately. No encoded data enters the detail cache.
type Decoder struct {
	Bitmap         func([]byte, func()) (image.Point, error)
	HTML           func(string) string
	Favicon        func([]byte) bool
	MapOriginal    func(io.Reader) ([]byte, func(), error)
	RenderOriginal func(context.Context, *os.File, int64, string, int) ([]byte, image.Point, error)
}

func (d Decoder) decode(raw []byte, release func()) (image.Point, error) {
	if d.Bitmap == nil {
		return image.Point{}, errors.New("missing image decoder")
	}
	return d.Bitmap(raw, release)
}

// Picture describes an accepted resolution. A promoted original may reuse
// the previous thumbnail when the selection moves.
type Picture struct {
	Width, Height, Edge int
	MediaType           string
	Reduced             bool
	Thumbnail           *Picture
}
