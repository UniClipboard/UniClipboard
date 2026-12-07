//go:build darwin

package nativeboard

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"unsafe"

	"github.com/ebitengine/purego/objc"
)

func BenchmarkNamedPasteboardCaptureTIFF128MiB(b *testing.B) {
	data := make([]byte, 128<<20)
	for i := range data {
		data[i] = byte(i)
	}
	copy(data, []byte{'I', 'I', 42, 0, 8, 0, 0, 0})
	benchmarkNamedPasteboardCapture(b, "public.tiff", "image/tiff", data)
}

func BenchmarkNamedPasteboardCaptureHEIC128MiB(b *testing.B) {
	original, err := os.ReadFile(filepath.Join("..", "..", "engine", "testdata", "original-image-v2", "still.heic"))
	if err != nil {
		b.Fatal(err)
	}
	data := make([]byte, 128<<20)
	for i := range data {
		data[i] = byte(i)
	}
	copy(data, original)
	box := data[len(original):]
	binary.BigEndian.PutUint32(box[:4], uint32(len(box)))
	copy(box[4:8], "free")
	benchmarkNamedPasteboardCapture(b, "public.heic", "image/heic", data)
}

func benchmarkNamedPasteboardCapture(b *testing.B, uti, mime string, data []byte) {
	b.Helper()
	board, err := New()
	if err != nil {
		b.Skipf("named pasteboard unavailable: %v", err)
	}
	board.name = "org.uniclipboard.bench." + rand.Text()
	b.Cleanup(func() {
		if err := board.use(func(id objc.ID) error {
			send(id, "releaseGlobally")
			return nil
		}); err != nil {
			b.Error(err)
		}
	})
	if err := board.use(func(id objc.ID) error {
		item := send(send(objc.ID(objc.GetClass("NSPasteboardItem")), "alloc"), "init")
		defer send(item, "release")
		payload := send(objc.ID(objc.GetClass("NSData")), "dataWithBytes:length:", unsafe.Pointer(unsafe.SliceData(data)), uint64(len(data)))
		runtime.KeepAlive(data)
		if payload == 0 || !objc.Send[bool](item, objc.RegisterName("setData:forType:"), payload, nsString(uti)) {
			return errors.New("cannot place benchmark image on named pasteboard")
		}
		items := send(objc.ID(objc.GetClass("NSArray")), "arrayWithObject:", item)
		send(id, "clearContents")
		if !objc.Send[bool](id, objc.RegisterName("writeObjects:"), items) {
			return errors.New("cannot write benchmark named pasteboard")
		}
		return nil
	}); err != nil {
		b.Fatal(err)
	}
	digest := sha256.Sum256(data)
	wantHash := hex.EncodeToString(digest[:])
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		snapshot, _, err := board.ReadForCapture()
		if err != nil {
			b.Fatal(err)
		}
		valid := len(snapshot.Parts) == 1 && snapshot.Parts[0].Format == mime &&
			snapshot.Parts[0].Size == int64(len(data)) && snapshot.Parts[0].SHA256 == wantHash
		snapshot.ReleaseOriginalImages()
		if !valid {
			b.Fatal("named pasteboard capture changed MIME, size, or bytes")
		}
	}
	b.StopTimer()
}
