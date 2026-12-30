package nativeboard

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/uniclipboard/unic/internal/clip"
)

// Prepare native handles without opening or changing the desktop clipboard.
func TestRetryFormats(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 1, 2))
	img.SetNRGBA(0, 0, color.NRGBA{R: 20, G: 40, B: 60, A: 128})
	img.SetNRGBA(0, 1, color.NRGBA{R: 90, G: 80, B: 70, A: 255})
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		t.Fatal(err)
	}
	dib, err := retryBitmap(encoded.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if len(dib) != 132 || binary.LittleEndian.Uint32(dib) != 124 || !bytes.Equal(dib[124:], []byte{70, 80, 90, 255, 60, 40, 20, 128}) {
		t.Fatal("unexpected DIBV5 layout or alpha")
	}
	mixed := clip.Snapshot{Parts: []clip.Part{{Format: clip.Text, Data: []byte("fixture")}, {Format: clip.HTML, Data: []byte("<b>fixture</b>")}, {Format: clip.PNG, Data: encoded.Bytes()}}, WriteMarker: "1234567890123456"}
	items, err := retryItems(mixed)
	if err != nil {
		t.Fatal(err)
	}
	defer freeClipboardItems(items)
	want := []uintptr{13, fileClipboardFormat("HTML Format"), fileClipboardFormat("PNG"), 17, fileClipboardFormat(writeMarkerFormat)}
	if len(items) != len(want) {
		t.Fatalf("got %d formats", len(items))
	}
	for i, id := range want {
		if items[i].format != id || items[i].mem == 0 {
			t.Fatalf("missing format at %d", i)
		}
	}
	files, err := retryItems(clip.Snapshot{Files: []clip.File{{Path: "C:/fixture.png", Name: "fixture.png"}}, WriteMarker: mixed.WriteMarker})
	if err != nil {
		t.Fatal(err)
	}
	defer freeClipboardItems(files)
	if len(files) != 2 || files[0].format != cfHDrop || files[0].mem == 0 || files[1].format != fileClipboardFormat(writeMarkerFormat) || files[1].mem == 0 {
		t.Fatal("missing file drop or image marker")
	}
}

func TestRetryLargePNGPreservesEncodedFormat(t *testing.T) {
	var encoded bytes.Buffer
	img := image.NewGray(image.Rect(0, 0, 4097, 4096))
	if err := png.Encode(&encoded, img); err != nil {
		t.Fatal(err)
	}
	items, err := retryItems(clip.Snapshot{Parts: []clip.Part{{Format: clip.PNG, Data: encoded.Bytes()}}})
	if err != nil {
		t.Fatal(err)
	}
	defer freeClipboardItems(items)
	if len(items) != 1 || items[0].format != fileClipboardFormat("PNG") || items[0].mem == 0 {
		t.Fatal("expected only the encoded PNG above the bitmap budget")
	}
}
