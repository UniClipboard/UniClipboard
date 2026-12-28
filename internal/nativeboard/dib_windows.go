package nativeboard

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image/png"
	"io"

	"golang.org/x/image/bmp"

	"github.com/uniclipboard/unic/internal/imagecapture"
)

// encodeDIB converts a CF_DIB image to PNG. Windows converts images with a
// 40-byte header to CF_DIBV5 itself, so only longer headers get here. The
// clipboard library misreads those because it assumes 40 bytes.
func encodeDIB(dib []byte) ([]byte, error) {
	if len(dib) < 40 {
		return nil, &imagecapture.Error{Code: imagecapture.InvalidArgument}
	}
	word := func(offset int) uint32 { return binary.LittleEndian.Uint32(dib[offset:]) }
	size, width, height := int64(word(0)), int64(int32(word(4))), int64(int32(word(8)))
	if size < 40 || size > int64(len(dib)) || width <= 0 || height == 0 {
		return nil, &imagecapture.Error{Code: imagecapture.InvalidArgument}
	}
	if max(height, -height) > (16<<20)/width {
		return nil, &imagecapture.Error{Code: imagecapture.LimitExceeded}
	}
	header, pixels := bytes.Clone(dib[:size]), dib[size:]
	if binary.LittleEndian.Uint16(dib[14:]) >= 24 {
		// These images can list suggested palette colors before the pixels.
		colors := 4 * int64(word(32))
		if colors > int64(len(pixels)) {
			return nil, &imagecapture.Error{Code: imagecapture.InvalidArgument}
		}
		pixels = pixels[colors:]
	}
	if size > 40 && size < 108 {
		// The decoder knows 40, 108 and 124 bytes. Shorter headers with color
		// masks start like the 108-byte one.
		header = append(header, make([]byte, 108-size)...)
		binary.LittleEndian.PutUint32(header, 108)
	}
	mask := func(i int) uint32 { return binary.LittleEndian.Uint32(header[40+4*i:]) }
	if bitCount := binary.LittleEndian.Uint16(dib[14:]); bitCount == 32 && size > 40 && mask(3) == 0 {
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
	binary.LittleEndian.PutUint32(file[10:], uint32(len(file)+len(header)))
	img, err := bmp.Decode(io.MultiReader(bytes.NewReader(file), bytes.NewReader(header), bytes.NewReader(pixels)))
	if errors.Is(err, bmp.ErrUnsupported) {
		return nil, &imagecapture.Error{Code: imagecapture.Unsupported}
	}
	if err != nil {
		return nil, &imagecapture.Error{Code: imagecapture.InvalidArgument}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, &imagecapture.Error{Code: imagecapture.InvalidArgument}
	}
	return out.Bytes(), nil
}

// dibError keeps a failed CF_DIB read retryable, because CF_DIBV5 may only be
// missing for a moment. An image that is too large is too large in both.
func dibError(err error) error {
	failure, ok := errors.AsType[*imagecapture.Error](err)
	if err == nil || ok && failure.Code == imagecapture.LimitExceeded {
		return err
	}
	return errImageUnavailable
}
