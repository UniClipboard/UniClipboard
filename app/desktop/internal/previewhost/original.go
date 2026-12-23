// Package previewhost provides optional native storage and decoding for history images.
package previewhost

import (
	"context"
	"image"
	"io"
	"os"
)

// Unsupported platforms leave these hooks nil. The application uses its
// bounded Go decoder and retains the original in memory in that case.
var (
	MapOriginal    func(io.Reader) ([]byte, func(), error)
	RenderOriginal func(context.Context, *os.File, int64, string, int) ([]byte, image.Point, error)
)
