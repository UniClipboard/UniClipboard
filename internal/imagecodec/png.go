package imagecodec

import (
	"context"
	"image/png"
	"io"
	"os"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/wire"
)

func PNGSources() []string {
	return []string{clip.TIFF, clip.JPEG, clip.WebP, clip.GIF, clip.HEIC, clip.HEIF}
}

// WritePNG renders a staged original at full resolution. Callers publish the
// result only after the entire bounded stream has been written successfully.
func WritePNG(ctx context.Context, path, mime string, dst io.Writer) error {
	file, err := os.Open(path)
	if err != nil {
		return &engine.Error{Code: api.CodeUnavailable, Message: "cannot open staged image"}
	}
	defer func() { _ = file.Close() }()
	img, err := DecodeFull(ctx, file, mime)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &engine.Error{Code: api.CodeUnsupported, Message: "cannot decode clipboard image within limits"}
	}
	encoder := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := encoder.Encode(&pngWriter{ctx: ctx, dst: dst, remaining: wire.MaxPartBytes}, img); err != nil {
		return err
	}
	return ctx.Err()
}

type pngWriter struct {
	ctx       context.Context
	dst       io.Writer
	remaining int
}

func (w *pngWriter) Write(data []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	if len(data) > w.remaining {
		return 0, &engine.Error{Code: api.CodeLimitExceeded, Message: "derived clipboard PNG exceeds the size limit"}
	}
	n, err := w.dst.Write(data)
	w.remaining -= n
	return n, err
}
