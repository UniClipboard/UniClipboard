//go:build !darwin || !cgo

package desktopui

import (
	"context"
	"image"
	"os"
)

func renderOriginalImagePreview(ctx context.Context, source *os.File, _ int64, mediaType string, maxEdge int) ([]byte, image.Point, error) {
	return renderGoImagePreview(ctx, source, mediaType, maxEdge)
}
