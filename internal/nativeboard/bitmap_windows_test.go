package nativeboard

import (
	"encoding/binary"
	"errors"
	"image/color"
	"testing"
)

func TestBitmapFormatSelection(t *testing.T) {
	data := make([]byte, 128)
	binary.LittleEndian.PutUint32(data, 124)
	binary.LittleEndian.PutUint32(data[4:], 1)
	binary.LittleEndian.PutUint32(data[8:], 1)
	binary.LittleEndian.PutUint16(data[14:], 32)
	if img, err := inspectBitmap(17, data); err != nil || img != nil {
		t.Fatal("expected library handling for 32-bit DIBV5")
	}
	if _, err := inspectBitmap(17, data[:127]); err == nil {
		t.Fatal("accepted incomplete DIBV5")
	}
	binary.LittleEndian.PutUint16(data[14:], 24)
	if _, err := inspectBitmap(17, data); !errors.Is(err, errTryDIB) {
		t.Fatal("expected CF_DIB fallback")
	}
	binary.LittleEndian.PutUint32(data[4:], 1<<25)
	if _, err := inspectBitmap(17, data); err == nil || errors.Is(err, errTryDIB) {
		t.Fatal("accepted oversized DIBV5")
	}
}

func TestDIB24ClipboardPixels(t *testing.T) {
	for _, height := range []int32{2, -2} {
		data := make([]byte, 48)
		binary.LittleEndian.PutUint32(data, 40)
		binary.LittleEndian.PutUint32(data[4:], 1)
		binary.LittleEndian.PutUint32(data[8:], uint32(height))
		binary.LittleEndian.PutUint16(data[12:], 1)
		binary.LittleEndian.PutUint16(data[14:], 24)
		// Two BGR rows, each with one padding byte.
		copy(data[40:], []byte{0, 0, 255, 77, 255, 0, 0, 88})
		if _, err := inspectBitmap(8, data[:47]); err == nil {
			t.Fatal("accepted truncated scanline")
		}
		img, err := inspectBitmap(8, data)
		if err != nil || img == nil {
			t.Fatalf("decode failed for height %d, err %v", height, err)
		}
		clear(data)
		red := 0
		if height > 0 {
			red = 1
		}
		if img.At(0, red) != (color.RGBA{R: 255, A: 255}) || img.At(0, 1-red) != (color.RGBA{B: 255, A: 255}) {
			t.Fatalf("incorrect orientation, padding or ownership for height %d", height)
		}
	}
}
