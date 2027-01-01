package imagecodec

import (
	"context"
	"image/png"
	"io"
	"os"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/imagecapture"
	"github.com/uniclipboard/unic/internal/imagepreview"
)

// WriteFilePNG identifies a staged file by its bytes, validates it and
// preserves an existing PNG. Callers publish only a complete result.
func WriteFilePNG(ctx context.Context, path string, size int64, dst io.Writer) error {
	unsupported := &engine.Error{Code: api.CodeUnsupported, Message: "file is not a supported clipboard image"}
	f, err := os.Open(path)
	if err != nil {
		return &engine.Error{Code: api.CodeUnavailable, Message: "cannot read staged image"}
	}
	defer func() { _ = f.Close() }()
	header := make([]byte, min(size, imagecapture.HeaderBytes))
	if _, err = f.ReadAt(header, 0); err != nil {
		return unsupported
	}
	mime := imagecapture.HeaderMIME(header, size)
	switch imagecapture.ValidateComplete(mime, f, size) {
	case imagecapture.LimitExceeded:
		return &engine.Error{Code: api.CodeLimitExceeded, Message: "clipboard image exceeds the size limit"}
	case "":
		// The container is complete. Decode it before publishing any bytes.
	default:
		return unsupported
	}
	if mime != clip.PNG {
		return WritePNG(ctx, path, mime, dst)
	}
	if _, err = imagepreview.DecodeBounded(ctx, f, png.DecodeConfig, png.Decode); err != nil {
		return unsupported
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err = io.CopyN(dst, io.NewSectionReader(f, 0, size), size)
	return err
}
