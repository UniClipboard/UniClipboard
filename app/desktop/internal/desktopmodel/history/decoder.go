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
	Bitmap  func([]byte, func()) (image.Point, error)
	HTML    func(string) string
	Favicon func([]byte) bool
	Originals
}

// Originals holds optional native capabilities for a single read. The host
// binds these independently of the bitmap and rich text decoders.
type Originals struct {
	MapOriginal    func(io.Reader) ([]byte, func(), error)
	RenderOriginal func(context.Context, *os.File, int64, string, int) ([]byte, image.Point, error)
}

func (d Decoder) Decode(raw []byte, release func()) (image.Point, error) {
	if d.Bitmap == nil {
		return image.Point{}, errors.New("missing image decoder")
	}
	return d.Bitmap(raw, release)
}

// FileImageCopy records which local operation the decoded file supports.
type FileImageCopy uint8

const (
	NoImageCopy FileImageCopy = iota
	CopyImage
	CopyFirstFrame
)

// Picture describes an accepted resolution. A promoted original may reuse
// the previous thumbnail when the selection moves.
type Picture struct {
	Width, Height, Edge int
	MediaType           string
	FileCopy            FileImageCopy
	Reduced             bool
	Thumbnail           *Picture
}

var ErrPreviewInputTooLarge = errors.New("encoded preview exceeds size limit")
