package nativeboard

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"os"
	"testing"
	"unsafe"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/imagecapture"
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

// Three 4K monitors make a screenshot of about 25 megapixels.
func largePNG(t *testing.T) []byte {
	t.Helper()
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, image.NewGray(image.Rect(0, 0, 11520, 2160))); err != nil {
		t.Fatal(err)
	}
	return encoded.Bytes()
}

// Most programs paste the bitmap, so a large image needs it too.
func TestRetryFormatsOfLargeImage(t *testing.T) {
	data := largePNG(t)
	items, err := clipboardItems(clip.Snapshot{Parts: []clip.Part{{Format: clip.PNG, Data: data}}}, clip.PNG)
	if err != nil {
		t.Fatal(err)
	}
	defer freeClipboardItems(items)
	if len(items) != 2 || items[1].format != 17 {
		t.Fatalf("got %d formats, want a PNG and a bitmap", len(items))
	}
	if n, _, _ := globalSize.Call(items[1].mem); n < 124+4*11520*2160 {
		t.Fatalf("the bitmap has only %d bytes", n)
	}

	// The size in the header decides how much memory the bitmap takes.
	binary.BigEndian.PutUint32(data[16:], 1<<20)
	binary.BigEndian.PutUint32(data[29:], crc32.ChecksumIEEE(data[12:29]))
	_, err = clipboardItems(clip.Snapshot{Parts: []clip.Part{{Format: clip.PNG, Data: data}}}, clip.PNG)
	if failure, ok := errors.AsType[*imagecapture.Error](err); !ok || failure.Code != imagecapture.LimitExceeded {
		t.Fatalf("an image of 2 gigapixels: %v", err)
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
		"large": {Parts: []clip.Part{{Format: clip.PNG, Data: largePNG(t)}}},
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
