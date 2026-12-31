package nativeboard

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"io"

	"golang.org/x/image/bmp"

	"github.com/uniclipboard/unic/internal/imagecapture"
)

// readUnconvertedDIB reads CF_DIB when Windows lists CF_DIBV5 but has no data
// for it. The clipboard must be open.
func readUnconvertedDIB(ctx context.Context, limit int64) (image.Image, error) {
	img, err := readBitmap(ctx, 8, limit)
	if err == nil && img != nil {
		return img, nil
	}
	if failure, ok := errors.AsType[*imagecapture.Error](err); ok && failure.Code == imagecapture.LimitExceeded {
		return nil, err // An image that is too large is too large in both.
	}
	// CF_DIBV5 may only be missing for a moment, so any other failure stays
	// retryable. That includes a 40-byte header, which Windows can convert.
	return nil, errImageUnavailable
}

// decodeDIB decodes a CF_DIB image whose pixels do not start 40 bytes in, where
// the clipboard library expects them. The header is longer, or colors come
// before the pixels. inspectBitmap has checked the header size and the
// dimensions.
func decodeDIB(dib []byte) (image.Image, error) {
	word := func(offset int) uint32 { return binary.LittleEndian.Uint32(dib[offset:]) }
	size := int64(word(0))
	header, body := bytes.Clone(dib[:size]), dib[size:]
	bitCount := binary.LittleEndian.Uint16(dib[14:])
	colors := 4 * int64(word(32))
	if bitCount <= 8 && colors == 0 {
		colors = 4 << bitCount // The full palette.
	}
	// The decoder allocates the whole image before it reads any pixels.
	width, height := int64(word(4)), int64(int32(word(8)))
	if stride := (width*int64(bitCount) + 31) / 32 * 4; colors+stride*max(height, -height) > int64(len(body)) {
		return nil, &imagecapture.Error{Code: imagecapture.InvalidArgument}
	}
	if bitCount > 8 {
		body, colors = body[colors:], 0 // Only suggestions, which the decoder does not expect.
	}
	if size < 108 {
		// The decoder knows 40, 108 and 124 bytes. Shorter headers with color
		// masks start like the 108-byte one.
		header = append(header, make([]byte, 108-size)...)
		binary.LittleEndian.PutUint32(header, 108)
	}
	mask := func(i int) uint32 { return binary.LittleEndian.Uint32(header[40+4*i:]) }
	if bitCount == 32 && mask(3) == 0 {
		// Without an alpha mask the fourth byte is padding. The decoder
		// ignores it only when the header has 40 bytes.
		if word(16) == 3 && mask(0) == 0xff0000 && mask(1) == 0xff00 && mask(2) == 0xff {
			binary.LittleEndian.PutUint32(header[16:], 0) // These BI_BITFIELDS masks match BI_RGB.
		}
		header = header[:40]
		binary.LittleEndian.PutUint32(header, 40)
	}
	file := make([]byte, 14) // BMP file header
	copy(file, "BM")
	binary.LittleEndian.PutUint32(file[10:], uint32(len(file)+len(header)+int(colors)))
	img, err := bmp.Decode(io.MultiReader(bytes.NewReader(file), bytes.NewReader(header), bytes.NewReader(body)))
	if errors.Is(err, bmp.ErrUnsupported) {
		return nil, &imagecapture.Error{Code: imagecapture.Unsupported}
	}
	if err != nil {
		return nil, &imagecapture.Error{Code: imagecapture.InvalidArgument}
	}
	return img, nil
}
