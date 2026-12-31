package content

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/jpeg"
	"strings"
	"testing"

	"github.com/uniclipboard/unic/internal/imagecapture"
)

func TestImageHeader(t *testing.T) {
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, image.NewGray(image.Rect(0, 0, 13, 7)), nil); err != nil {
		t.Fatal(err)
	}
	box := func(name, payload string) string {
		return string(binary.BigEndian.AppendUint32(nil, uint32(8+len(payload)))) + name + payload
	}
	heic := func(n int) string {
		size := box("ispe", "\x00\x00\x00\x00\x00\x00\x00\r\x00\x00\x00\x07")
		return box("ftyp", "heic0000") + box("meta", "0000"+box("iprp", box("ipco", strings.Repeat(size, n))))
	}
	for name, data := range map[string]string{
		"jpeg": jpg.String(),
		"gif":  "GIF89a\r\x00\x07\x00",
		"png":  "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\r\x00\x00\x00\x07",
		"tiff": "II*\x00\x08\x00\x00\x00\x02\x00\x00\x01\x03\x00\x01\x00\x00\x00\r\x00\x00\x00\x01\x01\x04\x00\x01\x00\x00\x00\x07\x00\x00\x00",
		"heic": heic(1),
	} {
		t.Run(name, func(t *testing.T) {
			var h ImageHeader
			for i := range len(data) {
				_, _ = h.Write([]byte{data[i]})
				_, _ = h.Dimensions(int64(len(data)))
			}
			if w, height := h.Dimensions(int64(len(data))); w != 13 || height != 7 {
				t.Fatalf("dimensions %d x %d", w, height)
			}
		})
	}
	var h ImageHeader
	data := append([]byte(heic(2)), make([]byte, imagecapture.HeaderBytes*2)...)
	if n, err := h.Write(data); n != len(data) || err != nil || len(h) != imagecapture.HeaderBytes {
		t.Fatal("prefix capture changed the stream or exceeded its bound")
	}
	if w, height := h.Dimensions(int64(len(data))); w != 0 || height != 0 {
		t.Fatal("ambiguous properties should be ignored")
	}
}
