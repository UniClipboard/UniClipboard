package builtinpreview

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"testing"

	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"

	"github.com/uniclipboard/unic/plugin"
)

type qrTestSource struct {
	parts  []plugin.ActionPart
	openFn func(ctx context.Context, index int) (io.ReadCloser, error)
}

func TestQRLuminanceMatchesDecoder(t *testing.T) {
	rect := image.Rect(3, 7, 259, 23)
	for _, img := range []interface {
		image.RGBA64Image
		Set(int, int, color.Color)
	}{image.NewRGBA(rect), image.NewNRGBA(rect), image.NewNRGBA64(rect), image.NewGray(rect)} {
		for y := rect.Min.Y; y < rect.Max.Y; y++ {
			for x := rect.Min.X; x < rect.Max.X; x++ {
				img.Set(x, y, color.NRGBA64{R: uint16(x * 191), G: uint16(y * 2971), B: 65535, A: uint16(x-rect.Min.X) * 257})
			}
		}
		got, err := qrLuminance(img)
		if err != nil {
			t.Fatal(err)
		}
		want := gozxing.NewLuminanceSourceFromImage(img)
		if !bytes.Equal(got.GetMatrix(), want.GetMatrix()) {
			t.Fatalf("luminance differs for %T", img)
		}
	}
}

func (s *qrTestSource) Parts() []plugin.ActionPart { return s.parts }
func (s *qrTestSource) OpenPart(ctx context.Context, index int) (io.ReadCloser, error) {
	return s.openFn(ctx, index)
}

type trackingCloser struct {
	io.Reader
	closed bool
}

func (c *trackingCloser) Close() error {
	c.closed = true
	return nil
}

type failingReader struct {
	prefix []byte
	err    error
	sent   bool
}

func (f *failingReader) Read(p []byte) (int, error) {
	if !f.sent && len(f.prefix) > 0 {
		f.sent = true
		n := copy(p, f.prefix)
		return n, nil
	}
	return 0, f.err
}

func encodeQRPNG(t *testing.T, text string) []byte {
	t.Helper()
	bm, err := qrcode.NewQRCodeWriter().Encode(text, gozxing.BarcodeFormat_QR_CODE, 256, 256, nil)
	if err != nil {
		t.Fatalf("Encode QR: %v", err)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, bm); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func TestQRPreviewProviderStreaming(t *testing.T) {
	ctx := context.Background()
	wantText := "https://uniclipboard.example/qr-streaming-test"
	qrPNG := encodeQRPNG(t, wantText)

	t.Run("decodes QR directly from reader and closes it", func(t *testing.T) {
		tc := &trackingCloser{Reader: bytes.NewReader(qrPNG)}
		src := &qrTestSource{
			parts: []plugin.ActionPart{{MIME: "image/png", Size: int64(len(qrPNG))}},
			openFn: func(context.Context, int) (io.ReadCloser, error) {
				return tc, nil
			},
		}
		out, ok, err := qrPreviewProvider{}.Enrich(ctx, plugin.Item{Type: "image"}, src, resolvedSettings{}, false)
		if err != nil {
			t.Fatalf("Enrich error: %v", err)
		}
		if !ok {
			t.Fatal("expected QR annotation to be produced")
		}
		if !tc.closed {
			t.Fatal("expected part reader to be closed")
		}
		if out.annotation.Type != QRAnnotation {
			t.Fatalf("annotation.Type = %q, want %q", out.annotation.Type, QRAnnotation)
		}
		if !bytes.Contains(out.annotation.PayloadJSON, []byte(wantText)) {
			t.Fatalf("payload %s does not contain %q", out.annotation.PayloadJSON, wantText)
		}
	})

	t.Run("skips non-QR PNG", func(t *testing.T) {
		plain := syntheticPNG(64, 64, color.RGBA{R: 10, G: 20, B: 30, A: 255})
		tc := &trackingCloser{Reader: bytes.NewReader(plain)}
		src := &qrTestSource{
			parts: []plugin.ActionPart{{MIME: "image/png", Size: int64(len(plain))}},
			openFn: func(context.Context, int) (io.ReadCloser, error) {
				return tc, nil
			},
		}
		_, ok, err := qrPreviewProvider{}.Enrich(ctx, plugin.Item{Type: "image"}, src, resolvedSettings{}, false)
		if err != nil {
			t.Fatalf("Enrich error: %v", err)
		}
		if ok {
			t.Fatal("expected no QR annotation for plain PNG")
		}
		if !tc.closed {
			t.Fatal("expected part reader to be closed")
		}
	})

	t.Run("respects MaxQRImageBytes limit", func(t *testing.T) {
		opened := false
		src := &qrTestSource{
			parts: []plugin.ActionPart{{MIME: "image/png", Size: MaxQRImageBytes + 1}},
			openFn: func(context.Context, int) (io.ReadCloser, error) {
				opened = true
				return io.NopCloser(bytes.NewReader(qrPNG)), nil
			},
		}
		_, ok, err := qrPreviewProvider{}.Enrich(ctx, plugin.Item{Type: "image"}, src, resolvedSettings{}, false)
		if err != nil || ok || opened {
			t.Fatalf("expected oversized part to be skipped without opening: ok=%v opened=%v err=%v", ok, opened, err)
		}
	})

	t.Run("propagates underlying reader error", func(t *testing.T) {
		wantErr := errors.New("disk read failed")
		tc := &trackingCloser{Reader: &failingReader{prefix: qrPNG[:16], err: wantErr}}
		src := &qrTestSource{
			parts: []plugin.ActionPart{{MIME: "image/png", Size: int64(len(qrPNG))}},
			openFn: func(context.Context, int) (io.ReadCloser, error) {
				return tc, nil
			},
		}
		_, ok, err := qrPreviewProvider{}.Enrich(ctx, plugin.Item{Type: "image"}, src, resolvedSettings{}, false)
		if !errors.Is(err, wantErr) || ok {
			t.Fatalf("expected reader error %v, got ok=%v err=%v", wantErr, ok, err)
		}
		if !tc.closed {
			t.Fatal("expected part reader to be closed on error")
		}
	})
}
