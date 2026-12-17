package clipboardintegration

import (
	"bytes"
	"context"
	"image/png"
	"os"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/desktopimage"
	"github.com/uniclipboard/unic/internal/wire"
)

// DerivePNGSnapshot prepares an authorized local copy without changing the
// lease used by history, export and restore sync. No clipboard I/O occurs here.
func DerivePNGSnapshot(ctx context.Context, e Engine, h api.ContentHandle) (clip.Snapshot, error) {
	parts := h.Content.Parts
	if len(parts) != 1 || parts[0].Kind != api.PartRepresentation || !clip.IsOriginalImage(parts[0].MIME) {
		return clip.Snapshot{}, &engine.Error{Code: api.CodeUnsupported, Message: "expected one original image"}
	}
	part, err := readOriginalImage(ctx, e, h.LeaseID, parts[0])
	if err != nil {
		return clip.Snapshot{}, err
	}
	defer func() { _ = os.Remove(part.Path) }()
	file, err := os.Open(part.Path)
	if err != nil {
		return clip.Snapshot{}, &engine.Error{Code: api.CodeUnavailable, Message: "cannot open staged image"}
	}
	defer func() { _ = file.Close() }()
	img, err := desktopimage.DecodeFull(ctx, file, part.Format)
	if err != nil {
		if ctx.Err() != nil {
			return clip.Snapshot{}, ctx.Err()
		}
		return clip.Snapshot{}, &engine.Error{Code: api.CodeUnsupported, Message: "cannot decode clipboard image within limits"}
	}
	out := pngBuffer{ctx: ctx}
	encoder := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := encoder.Encode(&out, img); err != nil {
		return clip.Snapshot{}, err
	}
	if err := ctx.Err(); err != nil {
		return clip.Snapshot{}, err
	}
	return clip.Snapshot{Parts: []clip.Part{{Format: clip.PNG, Data: out.buf.Bytes()}}}, nil
}

type pngBuffer struct {
	ctx context.Context
	buf bytes.Buffer
}

func (w *pngBuffer) Write(data []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	if len(data) > wire.MaxPartBytes-w.buf.Len() {
		return 0, &engine.Error{Code: api.CodeLimitExceeded, Message: "derived clipboard PNG exceeds the size limit"}
	}
	return w.buf.Write(data)
}
