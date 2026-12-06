//go:build !darwin || !cgo

package desktopui

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"os"

	"github.com/uniclipboard/unic/internal/imagepreview"
)

func renderOriginalImagePreview(ctx context.Context, source *os.File, _ int64, mediaType string, maxEdge int) ([]byte, image.Point, error) {
	preview, dimensions, err := imagepreview.Decode(ctx, source, mediaType, maxEdge)
	if err != nil {
		return nil, image.Point{}, err
	}
	var encoded bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := encoder.Encode(&encoded, preview); err != nil {
		return nil, image.Point{}, err
	}
	return encoded.Bytes(), dimensions, nil
}
