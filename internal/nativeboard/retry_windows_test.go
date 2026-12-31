package nativeboard

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"os"
	"testing"
	"unsafe"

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
	mixed := clip.Snapshot{Parts: []clip.Part{{Format: clip.Text, Data: []byte("fixture")}, {Format: clip.HTML, Data: []byte("<b>fixture</b>")}, {Format: clip.PNG, Data: encoded.Bytes()}}, WriteMarker: "1234567890123456"}
	items, err := clipboardItems(mixed, clip.PNG)
	if err != nil {
		t.Fatal(err)
	}
	defer freeClipboardItems(items)
	want := []uintptr{13, fileClipboardFormat("HTML Format"), fileClipboardFormat(clip.PNG), 17, fileClipboardFormat(writeMarkerFormat)}
	if len(items) != len(want) {
		t.Fatalf("got %d formats", len(items))
	}
	for i, id := range want {
		if items[i].format != id || items[i].mem == 0 {
			t.Fatalf("missing format at %d", i)
		}
	}
	checkBitmapHandle(t, items[3].mem)
	ordinary, err := clipboardItems(clip.Snapshot{Parts: mixed.Parts[2:], WriteMarker: mixed.WriteMarker}, "PNG")
	if err != nil {
		t.Fatal(err)
	}
	defer freeClipboardItems(ordinary)
	if len(ordinary) != 3 || ordinary[0].format != fileClipboardFormat("PNG") || ordinary[1].format != 17 || ordinary[2].format != fileClipboardFormat(writeMarkerFormat) {
		t.Fatal("missing native PNG, bitmap or marker")
	}
	checkBitmapHandle(t, ordinary[1].mem)
	files, err := clipboardItems(clip.Snapshot{Files: []clip.File{{Path: "C:/fixture.txt"}}}, clip.PNG)
	if err != nil {
		t.Fatal(err)
	}
	defer freeClipboardItems(files)
	if len(files) != 1 || files[0].format != cfHDrop || files[0].mem == 0 {
		t.Fatal("missing file drop")
	}
}

// The caller compares the returned generation with the clipboard afterwards, and
// Windows changes it once more when it adds its own formats.
func TestNativeRetryWriteReturnsFinalGeneration(t *testing.T) {
	if os.Getenv("UNIC_DISPOSABLE_CLIPBOARD") != "1" {
		t.Skip("requires a disposable desktop session")
	}
	board, err := New()
	if err != nil {
		t.Fatal(err)
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, image.NewNRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	text := clip.Part{Format: clip.Text, Data: []byte("fixture")}
	for name, snapshot := range map[string]clip.Snapshot{
		"text":  {Parts: []clip.Part{text}},
		"HTML":  {Parts: []clip.Part{text, {Format: clip.HTML, Data: []byte("<b>fixture</b>")}}},
		"image": {Parts: []clip.Part{{Format: clip.PNG, Data: encoded.Bytes()}}},
		"files": {Files: []clip.File{{Path: "C:/fixture.txt"}}},
	} {
		t.Run(name, func(t *testing.T) {
			before := board.ClipboardGeneration()
			got, err := board.RetryWrite(t.Context(), snapshot, before)
			if err != nil {
				t.Fatal(err)
			}
			if now := board.ClipboardGeneration(); got != now {
				t.Fatalf("returned generation %s, but the clipboard is at %s (it was at %s)", got, now, before)
			}
			if _, err := board.RetryWrite(t.Context(), snapshot, before); err == nil {
				t.Fatal("replaced a newer copy")
			}
		})
	}
}

func checkBitmapHandle(t *testing.T, mem uintptr) {
	t.Helper()
	var dib [132]byte
	if n, _, _ := globalSize.Call(mem); n < uintptr(len(dib)) {
		t.Fatalf("bitmap allocation too small: %d", n)
	}
	ptr, _, err := globalLock.Call(mem)
	if ptr == 0 {
		t.Fatal(err)
	}
	_, _, _ = moveMemory.Call(uintptr(unsafe.Pointer(&dib[0])), ptr, uintptr(len(dib)))
	_, _, _ = globalUnlock.Call(mem)
	if binary.LittleEndian.Uint32(dib[:]) != 124 || !bytes.Equal(dib[124:], []byte{70, 80, 90, 255, 60, 40, 20, 128}) {
		t.Fatal("unexpected DIBV5 layout or alpha")
	}
}
