package engine_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

// These benchmarks use the public import and release path. The PNG and JPEG
// cases also compile on the pre-original-image revision for matched runs.
func BenchmarkOriginalImageImportPNG(b *testing.B) {
	benchmarkOriginalImageImport(b, "image/png", encodedBenchmarkImage(b, "image/png"))
}

func BenchmarkOriginalImageImportJPEG(b *testing.B) {
	benchmarkOriginalImageImport(b, "image/jpeg", encodedBenchmarkImage(b, "image/jpeg"))
}

func BenchmarkOriginalImageImportTIFF8MiB(b *testing.B) {
	data := make([]byte, 8<<20)
	copy(data, []byte{'I', 'I', 42, 0, 8, 0, 0, 0})
	benchmarkOriginalImageImport(b, "image/tiff", data)
}

func BenchmarkOriginalImageImportTIFF128MiB(b *testing.B) {
	data := make([]byte, 128<<20)
	for i := range data {
		data[i] = byte(i)
	}
	copy(data, []byte{'I', 'I', 42, 0, 8, 0, 0, 0})
	benchmarkOriginalImageImport(b, "image/tiff", data)
}

func BenchmarkOriginalImageImportHEIC8MiB(b *testing.B) {
	data, err := os.ReadFile(filepath.Join("testdata", "original-image-v2", "still.heic"))
	if err != nil {
		b.Fatal(err)
	}
	// A trailing ISO BMFF free box makes a large, structurally valid fixture.
	const size = 8 << 20
	box := make([]byte, size-len(data))
	binary.BigEndian.PutUint32(box[:4], uint32(len(box)))
	copy(box[4:8], "free")
	data = append(data, box...)
	benchmarkOriginalImageImport(b, "image/heic", data)
}

func BenchmarkOriginalImageImportHEIC128MiB(b *testing.B) {
	original, err := os.ReadFile(filepath.Join("testdata", "original-image-v2", "still.heic"))
	if err != nil {
		b.Fatal(err)
	}
	data := make([]byte, 128<<20)
	for i := range data {
		data[i] = byte(i)
	}
	copy(data, original)
	// Construct the large fixture in one buffer so RSS includes one input copy.
	box := data[len(original):]
	binary.BigEndian.PutUint32(box[:4], uint32(len(box)))
	copy(box[4:8], "free")
	benchmarkOriginalImageImport(b, "image/heic", data)
}

func BenchmarkOriginalImageImportV2(b *testing.B) {
	for _, fixture := range []struct{ name, mime string }{
		{"GIF", "image/gif"},
		{"WebP", "image/webp"},
		{"HEIC", "image/heic"},
		{"HEIF", "image/heif"},
	} {
		b.Run(fixture.name, func(b *testing.B) {
			name := map[string]string{
				"GIF": "animation.gif", "WebP": "animation.webp",
				"HEIC": "still.heic", "HEIF": "still.heif",
			}[fixture.name]
			data, err := os.ReadFile(filepath.Join("testdata", "original-image-v2", name))
			if err != nil {
				b.Fatal(err)
			}
			benchmarkOriginalImageImport(b, fixture.mime, data)
		})
	}
}

func encodedBenchmarkImage(b *testing.B, mime string) []byte {
	b.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 1024, 1024))
	state := uint32(1)
	for i := 0; i < len(img.Pix); i += 4 {
		state ^= state << 13
		state ^= state >> 17
		state ^= state << 5
		img.Pix[i] = byte(state)
		img.Pix[i+1] = byte(state >> 8)
		img.Pix[i+2] = byte(state >> 16)
		img.Pix[i+3] = 255
	}
	var buf bytes.Buffer
	var err error
	if mime == "image/png" {
		err = png.Encode(&buf, img)
	} else {
		err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90})
	}
	if err != nil {
		b.Fatal(err)
	}
	return buf.Bytes()
}

func benchmarkOriginalImageImport(b *testing.B, mime string, data []byte) {
	b.Helper()
	ctx := context.Background()
	e, err := engine.New(ctx, engine.Options{DataDir: b.TempDir(), Settings: engine.DefaultSettings()})
	if err != nil {
		b.Fatal(err)
	}
	defer func() {
		if err := e.Close(ctx); err != nil {
			b.Fatal(err)
		}
	}()
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		handle, err := e.ImportContent(ctx, engineapi.ContentInput{
			Representations: []engineapi.RepresentationInput{{MIME: mime, Size: int64(len(data)), Reader: bytes.NewReader(data)}},
		})
		if err != nil {
			b.Fatal(err)
		}
		if err := e.ReleaseContent(ctx, handle.LeaseID); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
}
