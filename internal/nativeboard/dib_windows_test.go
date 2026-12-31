package nativeboard

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"runtime"
	"slices"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/uniclipboard/unic/internal/imagecapture"
)

// dibFixture describes a 2x2 image: red, green / blue, white.
type dibFixture struct {
	infoSize    int
	topDown     bool
	bitCount    int
	compression uint32
	redMask     uint32
	alphaMask   uint32
	alpha       byte
}

func (f dibFixture) bytes() []byte {
	le := binary.LittleEndian
	dib := make([]byte, f.infoSize)
	le.PutUint32(dib, uint32(f.infoSize))
	le.PutUint32(dib[4:], 2)
	height := int32(2)
	if f.topDown {
		height = -2
	}
	le.PutUint32(dib[8:], uint32(height))
	le.PutUint16(dib[12:], 1)
	le.PutUint16(dib[14:], uint16(f.bitCount))
	le.PutUint32(dib[16:], f.compression)
	masks := make([]byte, 16)
	le.PutUint32(masks, f.redMask)
	le.PutUint32(masks[4:], 0xff00)
	le.PutUint32(masks[8:], 0xff)
	le.PutUint32(masks[12:], f.alphaMask)
	copy(dib[40:], masks) // A 40-byte header has no masks.
	bgr := [][]byte{{0, 0, 255}, {0, 255, 0}, {255, 0, 0}, {255, 255, 255}}
	rows := []int{1, 0}
	if f.topDown {
		rows = []int{0, 1}
	}
	for _, y := range rows {
		for x := range 2 {
			dib = append(dib, bgr[y*2+x]...)
			if f.bitCount == 32 {
				dib = append(dib, f.alpha)
			}
		}
		if f.bitCount != 32 {
			dib = append(dib, 0, 0) // Rows are padded to four bytes.
		}
	}
	return dib
}

func checkFixture(t *testing.T, img image.Image, alpha byte) {
	t.Helper()
	if img.Bounds().Dx() != 2 || img.Bounds().Dy() != 2 {
		t.Fatalf("size = %v, want 2x2", img.Bounds())
	}
	want := []color.NRGBA{{R: 255, A: alpha}, {G: 255, A: alpha}, {B: 255, A: alpha}, {R: 255, G: 255, B: 255, A: alpha}}
	for i, w := range want {
		if got := color.NRGBAModel.Convert(img.At(i%2, i/2)); got != w {
			t.Errorf("pixel %d = %v, want %v", i, got, w)
		}
	}
}

func TestDecodeDIB(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		dib   dibFixture
		alpha byte
	}{
		"top-down bitfields":     {dibFixture{124, true, 32, 3, 0xff0000, 0xff000000, 255}, 255},
		"keeps alpha":            {dibFixture{124, false, 32, 3, 0xff0000, 0xff000000, 128}, 128},
		"bitfields, no alpha":    {dibFixture{124, true, 32, 3, 0xff0000, 0, 0}, 255},
		"uncompressed, no alpha": {dibFixture{124, false, 32, 0, 0, 0, 0}, 255},
		"108-byte header":        {dibFixture{108, false, 32, 3, 0xff0000, 0xff000000, 255}, 255},
		"56-byte header":         {dibFixture{56, true, 32, 3, 0xff0000, 0xff000000, 128}, 128},
		"56-byte header, 24-bit": {dibFixture{56, false, 24, 0, 0, 0, 0}, 255},
		"24-bit":                 {dibFixture{124, false, 24, 0, 0, 0, 0}, 255},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			img, err := inspectBitmap(8, tc.dib.bytes())
			if err != nil {
				t.Fatal(err)
			}
			checkFixture(t, img, tc.alpha)
		})
	}
}

// withColors adds a table of suggested palette colors before the pixels.
func (f dibFixture) withColors(count int) []byte {
	dib := f.bytes()
	binary.LittleEndian.PutUint32(dib[32:], uint32(count))
	return slices.Insert(dib, f.infoSize, bytes.Repeat([]byte{255, 0, 0, 0}, count)...)
}

func TestDecodeDIBSkipsSuggestedColors(t *testing.T) {
	t.Parallel()
	for name, dib := range map[string]dibFixture{
		"24-bit":                 {124, false, 24, 0, 0, 0, 0},
		"24-bit, 40-byte header": {40, false, 24, 0, 0, 0, 0},
		"32-bit":                 {124, true, 32, 3, 0xff0000, 0xff000000, 255},
		"32-bit, no alpha":       {124, true, 32, 3, 0xff0000, 0, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			img, err := inspectBitmap(8, dib.withColors(3))
			if err != nil {
				t.Fatal(err)
			}
			checkFixture(t, img, 255)
			if _, err := inspectBitmap(8, dib.withColors(3)[:dib.infoSize+4]); err == nil {
				t.Fatal("accepted a missing color table")
			}
		})
	}
}

// An indexed image has its palette between the header and the pixels.
func TestDecodeDIBWithPalette(t *testing.T) {
	t.Parallel()
	le := binary.LittleEndian
	for name, tc := range map[string]struct {
		infoSize, bitCount, listed int
		pixels                     []byte // two rows, bottom row first
	}{
		"8-bit":                  {124, 8, 0, []byte{2, 3, 0, 0, 0, 1, 0, 0}},
		"8-bit, four colors":     {124, 8, 4, []byte{2, 3, 0, 0, 0, 1, 0, 0}},
		"4-bit":                  {108, 4, 0, []byte{0x23, 0, 0, 0, 0x01, 0, 0, 0}},
		"8-bit, 56-byte header":  {56, 8, 0, []byte{2, 3, 0, 0, 0, 1, 0, 0}},
		"4-bit, only the colors": {124, 4, 4, []byte{0x23, 0, 0, 0, 0x01, 0, 0, 0}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dib := make([]byte, tc.infoSize)
			le.PutUint32(dib, uint32(tc.infoSize))
			le.PutUint32(dib[4:], 2)
			le.PutUint32(dib[8:], 2)
			le.PutUint16(dib[12:], 1)
			le.PutUint16(dib[14:], uint16(tc.bitCount))
			le.PutUint32(dib[32:], uint32(tc.listed))
			palette := make([]byte, 4<<tc.bitCount)
			if tc.listed > 0 {
				palette = palette[:4*tc.listed]
			}
			copy(palette, []byte{0, 0, 255, 0, 0, 255, 0, 0, 255, 0, 0, 0, 255, 255, 255, 0})
			dib = slices.Concat(dib, palette, tc.pixels)
			img, err := inspectBitmap(8, dib)
			if err != nil {
				t.Fatal(err)
			}
			checkFixture(t, img, 255)
			if _, err := inspectBitmap(8, dib[:len(dib)-1]); err == nil {
				t.Fatal("accepted missing pixels")
			}
			if _, err := inspectBitmap(8, dib[:tc.infoSize+4]); err == nil {
				t.Fatal("accepted a missing palette")
			}
		})
	}
}

func TestDecodeDIBRejectsInvalidData(t *testing.T) {
	t.Parallel()
	valid := dibFixture{124, true, 32, 3, 0xff0000, 0xff000000, 255}.bytes()
	missingColors := bytes.Clone(valid)
	binary.LittleEndian.PutUint32(missingColors[32:], 1<<31)
	oversizedHeader := bytes.Clone(valid)
	binary.LittleEndian.PutUint32(oversizedHeader, uint32(len(valid)+1))
	huge := bytes.Clone(valid)
	binary.LittleEndian.PutUint32(huge[4:], 1<<20)
	binary.LittleEndian.PutUint32(huge[8:], 1<<20)
	for name, tc := range map[string]struct {
		dib  []byte
		code imagecapture.Code
	}{
		"oversized header": {oversizedHeader, imagecapture.InvalidArgument},
		"too many pixels":  {huge, imagecapture.LimitExceeded},
		"missing colors":   {missingColors, imagecapture.InvalidArgument},
		"truncated pixels": {valid[:len(valid)-1], imagecapture.InvalidArgument},
		"other masks":      {dibFixture{124, true, 32, 3, 0xff, 0xff000000, 255}.bytes(), imagecapture.Unsupported},
		"other, no alpha":  {dibFixture{124, true, 32, 3, 0xff, 0, 0}.bytes(), imagecapture.Unsupported},
		"compressed":       {dibFixture{124, false, 32, 4, 0, 0, 0}.bytes(), imagecapture.Unsupported},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := inspectBitmap(8, tc.dib)
			failure, ok := errors.AsType[*imagecapture.Error](err)
			if !ok || failure.Code != tc.code {
				t.Fatalf("error = %v, want %s", err, tc.code)
			}
		})
	}
}

// A header can promise far more pixels than the image has.
func TestDecodeDIBChecksLengthBeforeAllocating(t *testing.T) {
	dib := dibFixture{108, false, 24, 0, 0, 0, 0}.bytes()
	binary.LittleEndian.PutUint32(dib[4:], 8192)
	binary.LittleEndian.PutUint32(dib[8:], 2048)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := inspectBitmap(8, dib)
	runtime.ReadMemStats(&after)
	if failure, ok := errors.AsType[*imagecapture.Error](err); !ok || failure.Code != imagecapture.InvalidArgument {
		t.Fatalf("error = %v, want %s", err, imagecapture.InvalidArgument)
	}
	if used := after.TotalAlloc - before.TotalAlloc; used > 1<<20 {
		t.Fatalf("allocated %d bytes for an image without its pixels", used)
	}
}

// Windows lists CF_DIBV5 for every CF_DIB image, but has no data for it when
// the CF_DIB header is longer than 40 bytes.
func TestNativeDIBWithLongHeader(t *testing.T) {
	if os.Getenv("UNIC_DISPOSABLE_CLIPBOARD") != "1" {
		t.Skip("requires a disposable desktop session")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	defer func() { // Later tests start from an empty clipboard, even after a timeout.
		cleanup, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if openClipboardUntil(cleanup, 0) == nil {
			_, _, _ = emptyClipboard.Call()
			_, _, _ = closeClipboard.Call()
		}
	}()
	copyNativeDIB(ctx, t, dibFixture{124, true, 32, 3, 0xff0000, 0xff000000, 255}.bytes())
	part, err := readDesktopImagePart(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if part == nil {
		t.Fatal("no image part")
	}
	img, err := png.Decode(bytes.NewReader(part.Data))
	if err != nil {
		t.Fatal(err)
	}
	checkFixture(t, img, 255)

	// CF_DIBV5 may come back, so an image this code cannot decode stays
	// retryable. A size over the limit is final.
	copyNativeDIB(ctx, t, dibFixture{124, false, 32, 4, 0, 0, 0}.bytes())
	if _, err := readDesktopImagePart(ctx); !errors.Is(err, errImageUnavailable) {
		t.Fatalf("unsupported image: %v, want %v", err, errImageUnavailable)
	}
	huge := dibFixture{124, true, 32, 3, 0xff0000, 0xff000000, 255}.bytes()
	binary.LittleEndian.PutUint32(huge[4:], 1<<20)
	binary.LittleEndian.PutUint32(huge[8:], 1<<20)
	copyNativeDIB(ctx, t, huge)
	_, err = readDesktopImagePart(ctx)
	if failure, ok := errors.AsType[*imagecapture.Error](err); !ok || failure.Code != imagecapture.LimitExceeded {
		t.Fatalf("huge image: %v, want %s", err, imagecapture.LimitExceeded)
	}
}

func copyNativeDIB(ctx context.Context, t *testing.T, dib []byte) {
	t.Helper()
	class, err := windows.UTF16PtrFromString("STATIC")
	if err != nil {
		t.Fatal(err)
	}
	hwnd, _, err := createClipboardWindow.Call(0, uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 0, 0, ^uintptr(2), 0, 0, 0)
	if hwnd == 0 {
		t.Fatal(err)
	}
	defer func() { _, _, _ = destroyClipboardWindow.Call(hwnd) }()

	mem, _, err := globalAlloc.Call(2, uintptr(len(dib))) // GMEM_MOVEABLE
	if mem == 0 {
		t.Fatal(err)
	}
	ptr, _, err := globalLock.Call(mem)
	if ptr == 0 {
		t.Fatal(err)
	}
	_, _, _ = moveMemory.Call(ptr, uintptr(unsafe.Pointer(&dib[0])), uintptr(len(dib)))
	_, _, _ = globalUnlock.Call(mem)
	if err := openClipboardUntil(ctx, hwnd); err != nil {
		t.Fatal(err)
	}
	_, _, _ = emptyClipboard.Call()
	stored, _, err := setClipboardData.Call(8, mem)
	_, _, _ = closeClipboard.Call()
	if stored == 0 {
		t.Fatal(err)
	}
	if ok, _, _ := isClipboardFormat.Call(17); ok == 0 {
		t.Fatal("Windows does not list CF_DIBV5")
	}
}
