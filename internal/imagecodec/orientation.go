package imagecodec

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"io"

	"github.com/uniclipboard/unic/internal/imagepreview"
)

var errOrientation = errors.New("invalid image orientation metadata")

// Read only IFD0. Later directories can describe thumbnails or other pages.
// Orientation is one inline SHORT in both standalone TIFF and JPEG EXIF.
func tiffOrientation(r io.ReaderAt) (int, error) {
	var header [8]byte
	if _, err := r.ReadAt(header[:], 0); err != nil {
		return 0, err
	}
	var order binary.ByteOrder
	switch string(header[:4]) {
	case "II\x2a\x00":
		order = binary.LittleEndian
	case "MM\x00\x2a":
		order = binary.BigEndian
	default:
		return 0, errOrientation
	}
	offset := int64(order.Uint32(header[4:]))
	if offset < 8 {
		return 0, errOrientation
	}
	var count [2]byte
	if _, err := r.ReadAt(count[:], offset); err != nil {
		return 0, err
	}
	entries := int(order.Uint16(count[:]))
	dir := bufio.NewReader(io.NewSectionReader(r, offset+2, int64(entries)*12))
	var entry [12]byte
	orientation := 0
	for range entries {
		if _, err := io.ReadFull(dir, entry[:]); err != nil {
			return 0, err
		}
		if order.Uint16(entry[:2]) != 274 {
			continue
		}
		if orientation != 0 || order.Uint16(entry[2:4]) != 3 || order.Uint32(entry[4:8]) != 1 {
			return 0, errOrientation
		}
		orientation = int(order.Uint16(entry[8:10]))
		if orientation < 1 || orientation > 8 {
			return 0, errOrientation
		}
	}
	if orientation == 0 {
		return 1, nil
	}
	return orientation, nil
}

// Scan the JPEG header up to the first scan. Keep each TIFF offset inside
// its APP1 segment and reject ambiguous EXIF instead of guessing a rotation.
func jpegOrientation(r io.ReaderAt) (int, error) {
	// Skip SOI. Buffer marker fill bytes and skip unrelated metadata
	// within the same read budget as configuration and raster decoding.
	reader := bufio.NewReader(io.NewSectionReader(r, 2, imagepreview.MaxSourceBytes))
	orientation := 1
	found := false
	for {
		var marker [2]byte
		if _, err := io.ReadFull(reader, marker[:]); err != nil {
			return 0, err
		}
		if marker[0] != 0xff {
			return 0, errOrientation
		}
		for marker[1] == 0xff {
			next, err := reader.ReadByte()
			if err != nil {
				return 0, err
			}
			marker[1] = next
		}
		if marker[1] == 0xda {
			return orientation, nil
		}
		var length [2]byte
		if _, err := io.ReadFull(reader, length[:]); err != nil {
			return 0, err
		}
		size := int(binary.BigEndian.Uint16(length[:])) - 2
		if size < 0 {
			return 0, errOrientation
		}
		if marker[1] != 0xe1 {
			if _, err := reader.Discard(size); err != nil {
				return 0, err
			}
			continue
		}
		// APP1 payloads are bounded by their 16-bit segment length.
		payload := make([]byte, size)
		if _, err := io.ReadFull(reader, payload); err != nil {
			return 0, err
		}
		exif, ok := bytes.CutPrefix(payload, []byte("Exif\x00\x00"))
		if !ok {
			continue
		}
		if found {
			return 0, errOrientation
		}
		found = true
		var err error
		orientation, err = tiffOrientation(bytes.NewReader(exif))
		if err != nil {
			return 0, err
		}
	}
}

// Map display coordinates back into the stored raster. PNG encoding reads
// this view directly, without allocating a second full-sized image.
type orientedImage struct {
	image.Image
	orientation int
}

// Orientation preserves alpha. Let the PNG encoder use the source's
// opacity check instead of a second traversal through At.
func (m orientedImage) Opaque() bool {
	source, ok := m.Image.(interface{ Opaque() bool })
	return ok && source.Opaque()
}

func (m orientedImage) Bounds() image.Rectangle {
	s := m.Image.Bounds().Size()
	if m.orientation >= 5 {
		s.X, s.Y = s.Y, s.X
	}
	return image.Rectangle{Max: s}
}

func (m orientedImage) At(x, y int) color.Color {
	b := m.Image.Bounds()
	if m.orientation >= 5 {
		x, y = y, x
	}
	switch m.orientation {
	case 2, 3, 7, 8:
		x = b.Dx() - 1 - x
	}
	switch m.orientation {
	case 3, 4, 6, 7:
		y = b.Dy() - 1 - y
	}
	return m.Image.At(b.Min.X+x, b.Min.Y+y)
}
