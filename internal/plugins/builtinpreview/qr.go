package builtinpreview

import (
	"bytes"
	"context"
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

func (qrPreviewProvider) AnnotationType() string        { return QRAnnotation }
func (qrPreviewProvider) RequiredTags() []string        { return nil }
func (qrPreviewProvider) Enabled(resolvedSettings) bool { return true }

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
		raw, err := io.ReadAll(io.LimitReader(r, MaxQRImageBytes+1))
		_ = r.Close()
		if err != nil {
			return providerOutput{}, false, err
		}
		if len(raw) > MaxQRImageBytes || ctx.Err() != nil {
			break
		}
		if text := decodeQR(raw); ValidQRText(text) {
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

func decodeQR(raw []byte) string {
	cfg, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width < 21 || cfg.Height < 21 || cfg.Width > 8192 || cfg.Height > 8192 ||
		int64(cfg.Width)*int64(cfg.Height) > maxQRPixels {
		return ""
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return ""
	}
	bitmap, err := gozxing.NewBinaryBitmapFromImage(img)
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
