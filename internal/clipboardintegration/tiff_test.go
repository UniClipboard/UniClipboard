package clipboardintegration

import (
	"bytes"
	"context"
	"errors"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"golang.org/x/image/tiff"

	"github.com/uniclipboard/unic/internal/clip"
)

func TestTIFFDerivedCapability(t *testing.T) {
	caps := remoteHostCapabilities(nil, true)
	if caps.TIFFToPNG != (runtime.GOOS == "windows") || !slices.Contains(caps.WriteFormats, clip.PNG) || slices.Contains(caps.WriteFormats, clip.TIFF) {
		t.Fatal("derived PNG must be separate from original TIFF support")
	}
	if remoteHostCapabilities(nil, false).TIFFToPNG {
		t.Fatal("conversion requires the built-in adapter")
	}
}

func TestTIFFClipboardRejectsInvalidSources(t *testing.T) {
	for _, tc := range []struct {
		name   string
		pixels image.Image
	}{
		{"invalid", nil},
		{"too wide", image.NewGray(image.Rect(0, 0, 8193, 1))},
		{"16 bit", image.NewGray16(image.Rect(0, 0, 2, 2))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			if tc.pixels == nil {
				buf.WriteString("broken")
			} else if err := tiff.Encode(&buf, tc.pixels, nil); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "source.tiff")
			if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
				t.Fatal(err)
			}
			s, err := tiffClipboardPNG(t.Context(), path)
			if err == nil || !s.Empty() {
				t.Fatal("invalid image produced a clipboard snapshot")
			}
		})
	}
}

func TestClipboardPNGWriterCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	w := &clipboardPNGWriter{ctx: ctx}
	if n, err := w.Write([]byte{1}); n != 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("write = %d, %v", n, err)
	}
}
