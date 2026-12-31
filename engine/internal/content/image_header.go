package content

import (
	"bytes"
	"encoding/binary"
	"image"

	"github.com/uniclipboard/unic/internal/imagecapture"
)

// ImageHeader samples only bytes already flowing to storage. Never open a
// deferred source or ask a decoder for more data to complete a short header.
type ImageHeader []byte

func (h *ImageHeader) Write(b []byte) (int, error) {
	n := min(len(b), imagecapture.HeaderBytes-len(*h))
	if n > 0 {
		*h = append(*h, b[:n]...)
	}
	return len(b), nil
}

func (h ImageHeader) Dimensions(size int64) (int, int) {
	if len(h) == 0 {
		return 0, 0
	}
	h = h[:min(len(h), imagecapture.HeaderBytes)]
	switch imagecapture.HeaderMIME(h, size) {
	case "image/png":
		return int(binary.BigEndian.Uint32(h[16:])), int(binary.BigEndian.Uint32(h[20:]))
	case "image/gif":
		return int(binary.LittleEndian.Uint16(h[6:])), int(binary.LittleEndian.Uint16(h[8:]))
	case "image/tiff":
		return tiffDimensions(h)
	case "image/heic", "image/heif":
		return heifDimensions(h)
	case "image/jpeg", "image/webp":
		if cfg, _, err := image.DecodeConfig(bytes.NewReader(h)); err == nil {
			return cfg.Width, cfg.Height
		}
	}
	return 0, 0
}

// Only accept inline scalar dimensions in the first classic TIFF directory.
// HeaderMIME has checked the byte order and directory offset against file size.
func tiffDimensions(h []byte) (int, int) {
	var order binary.ByteOrder = binary.BigEndian
	if string(h[:2]) == "II" {
		order = binary.LittleEndian
	}
	pos := order.Uint32(h[4:])
	if order.Uint16(h[2:]) != 42 || pos > uint32(len(h)-2) {
		return 0, 0
	}
	count := order.Uint16(h[pos:])
	h = h[pos+2:]
	var dims [2]int
	for ; count > 0 && len(h) >= 12; count-- {
		tag := order.Uint16(h)
		if (tag == 256 || tag == 257) && order.Uint32(h[4:]) == 1 {
			switch order.Uint16(h[2:]) {
			case 3:
				dims[tag-256] = int(order.Uint16(h[8:]))
			case 4:
				dims[tag-256] = int(order.Uint32(h[8:]))
			}
		}
		h = h[12:]
	}
	return dims[0], dims[1]
}

// Look inside complete, short BMFF boxes only. Skip ambiguous sets of
// properties (e.g. a primary image and a thumbnail with different sizes).
func heifDimensions(h []byte) (int, int) {
	meta := shortBox(h, "meta")
	if len(meta) < 4 {
		return 0, 0
	}
	h = shortBox(shortBox(meta[4:], "iprp"), "ipco")
	w, height := 0, 0
	for len(h) > 0 {
		if len(h) < 8 {
			return 0, 0
		}
		size := binary.BigEndian.Uint32(h)
		if size < 8 || size > uint32(len(h)) {
			return 0, 0
		}
		if string(h[4:8]) == "ispe" {
			if size != 20 || w != 0 {
				return 0, 0
			}
			w, height = int(binary.BigEndian.Uint32(h[12:])), int(binary.BigEndian.Uint32(h[16:]))
		}
		h = h[size:]
	}
	return w, height
}

func shortBox(h []byte, name string) []byte {
	for len(h) >= 8 {
		size := binary.BigEndian.Uint32(h)
		if size < 8 || size > uint32(len(h)) {
			return nil
		}
		if string(h[4:8]) == name {
			return h[8:size]
		}
		h = h[size:]
	}
	return nil
}
