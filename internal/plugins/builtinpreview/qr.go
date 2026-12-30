//go:build !unic_client

package builtinpreview

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"

	"github.com/uniclipboard/unic/plugin"
)

const (
	QRAnnotation    = "qr_preview.v1"
	MaxQRImageBytes = 8 << 20
	maxQRPixels     = 12 << 20
)

type qrPreviewProvider struct{}

func (qrPreviewProvider) AnnotationType() string          { return QRAnnotation }
func (qrPreviewProvider) RequiredTags() []string          { return nil }
func (qrPreviewProvider) Enabled(s resolvedSettings) bool { return s.qrPreview }

func (qrPreviewProvider) Enrich(ctx context.Context, item plugin.Item, source plugin.ActionSource, _ resolvedSettings, _ bool) (providerOutput, bool, error) {
	if item.Type != "image" {
		return providerOutput{}, false, nil
	}
	for i, part := range source.Parts() {
		if part.MIME != "image/png" || part.File || part.Size <= 0 || part.Size > MaxQRImageBytes {
			continue
		}
		r, err := source.OpenPart(ctx, i)
		if err != nil {
			return providerOutput{}, false, err
		}
		img, readErr := decodeQRImage(r)
		_ = r.Close()
		if readErr != nil {
			return providerOutput{}, false, readErr
		}
		if img == nil || ctx.Err() != nil {
			break
		}
		if text := decodeQRFromImage(img); ValidQRText(text) {
			return previewAnnotation(QRAnnotation, text)
		}
		break
	}
	return providerOutput{}, false, nil
}

func ValidQRText(text string) bool {
	return len(text) <= 4096 && utf8.ValidString(text) && strings.TrimSpace(text) != "" &&
		!strings.ContainsFunc(text, func(r rune) bool {
			return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t'
		})
}

type errCaptureReader struct {
	r   io.Reader
	err error
}

func (e *errCaptureReader) Read(p []byte) (int, error) {
	n, err := e.r.Read(p)
	if err != nil && err != io.EOF && e.err == nil {
		e.err = err
	}
	return n, err
}

func decodeQRImage(r io.Reader) (image.Image, error) {
	rec := &errCaptureReader{r: r}
	limited := &io.LimitedReader{R: rec, N: MaxQRImageBytes + 1}
	var header bytes.Buffer
	cfg, err := png.DecodeConfig(io.TeeReader(limited, &header))
	if rec.err != nil {
		return nil, rec.err
	}
	if err != nil || limited.N == 0 ||
		cfg.Width < 21 || cfg.Height < 21 || cfg.Width > 8192 || cfg.Height > 8192 ||
		int64(cfg.Width)*int64(cfg.Height) > maxQRPixels {
		return nil, nil
	}
	img, err := png.Decode(io.MultiReader(&header, limited))
	if rec.err != nil {
		return nil, rec.err
	}
	if err != nil || limited.N == 0 {
		return nil, nil
	}
	return img, nil
}

// Avoid boxing a color.Color for every pixel. Match gozxing's green-weighted
// luminance and white alpha background, including its integer rounding.
func qrLuminance(img image.RGBA64Image) (gozxing.LuminanceSource, error) {
	rect := img.Bounds()
	w, h := rect.Dx(), rect.Dy()
	plane := make([]byte, w*h)
	i := 0
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		for x := rect.Min.X; x < rect.Max.X; x++ {
			r, g, b, a := img.RGBA64At(x, y).RGBA()
			lum := (r + 2*g + b) * 255 / (4 * 65535)
			plane[i] = byte((lum*a + (65535-a)*255) / 65535)
			i++
		}
	}
	return gozxing.NewPlanarYUVLuminanceSource(plane, w, h, 0, 0, w, h, false)
}

func qrBitmap(img image.Image) (*gozxing.BinaryBitmap, error) {
	pixels, ok := img.(image.RGBA64Image)
	if !ok {
		return gozxing.NewBinaryBitmapFromImage(img)
	}
	src, err := qrLuminance(pixels)
	if err != nil {
		return nil, err
	}
	return gozxing.NewBinaryBitmap(gozxing.NewHybridBinarizer(src))
}

func decodeQRFromImage(img image.Image) string {
	bitmap, err := qrBitmap(img)
	if err != nil {
		return ""
	}
	result, err := qrcode.NewQRCodeReader().Decode(bitmap, map[gozxing.DecodeHintType]any{
		gozxing.DecodeHintType_TRY_HARDER: true,
	})
	if err != nil {
		return ""
	}
	return result.GetText()
}
