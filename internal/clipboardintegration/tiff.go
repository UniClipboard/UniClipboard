package clipboardintegration

import (
	"bytes"
	"context"
	"image/png"
	"os"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/imagepreview"
)

// DeriveTIFFSnapshot serves the Windows adapter and the Quick Panel under
// an Engine-authorized TIFFToPNG ticket. The caller retains the source lease.
func DeriveTIFFSnapshot(ctx context.Context, e Engine, h engine.ContentHandle) (clip.Snapshot, error) {
	if len(h.Content.Parts) != 1 || h.Content.Parts[0].Kind != engine.PartRepresentation || h.Content.Parts[0].MIME != clip.TIFF {
		return clip.Snapshot{}, &engine.Error{Code: engine.CodeUnsupported, Message: "expected a single TIFF representation"}
	}
	part, err := readOriginalImage(ctx, e, h.LeaseID, h.Content.Parts[0])
	if err != nil {
		return clip.Snapshot{}, err
	}
	defer func() { _ = os.Remove(part.Path) }()
	return tiffClipboardPNG(ctx, part.Path)
}

// Derive only the local clipboard snapshot. Read-back and echo suppression
// must compare the PNG, while history and subsequent sends retain the TIFF.
func tiffClipboardPNG(ctx context.Context, path string) (clip.Snapshot, error) {
	file, err := os.Open(path)
	if err != nil {
		return clip.Snapshot{}, &engine.Error{Code: engine.CodeUnavailable, Message: "cannot open staged TIFF"}
	}
	defer func() { _ = file.Close() }()
	pixels, err := imagepreview.DecodeTIFF(ctx, file)
	if err != nil {
		if ctx.Err() != nil {
			return clip.Snapshot{}, ctx.Err()
		}
		return clip.Snapshot{}, &engine.Error{Code: engine.CodeUnsupported, Message: "cannot decode TIFF within clipboard limits"}
	}
	dst := &clipboardPNGWriter{ctx: ctx}
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(dst, pixels); err != nil {
		return clip.Snapshot{}, err
	}
	return clip.Snapshot{Parts: []clip.Part{{Format: clip.PNG, Data: dst.buf.Bytes()}}}, nil
}

type clipboardPNGWriter struct {
	ctx context.Context
	buf bytes.Buffer
}

func (w *clipboardPNGWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	if len(p) > (64<<20)-w.buf.Len() {
		return 0, &engine.Error{Code: engine.CodeLimitExceeded, Message: "derived PNG exceeds clipboard limit"}
	}
	return w.buf.Write(p)
}
