package clipboardintegration

import (
	"bytes"
	"context"
	"image/png"
	"os"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/imagecapture"
	"github.com/uniclipboard/unic/internal/imagecodec"
	"github.com/uniclipboard/unic/internal/imagepreview"
)

// DerivePNGSnapshot prepares an authorized local copy without changing the
// lease used by history, export and restore sync. No clipboard I/O occurs here.
func DerivePNGSnapshot(ctx context.Context, e Engine, h api.ContentHandle) (clip.Snapshot, error) {
	parts := h.Content.Parts
	if len(parts) != 1 || (parts[0].Kind != api.PartFile &&
		(parts[0].Kind != api.PartRepresentation || !clip.IsOriginalImage(parts[0].MIME))) {
		return clip.Snapshot{}, &engine.Error{Code: api.CodeUnsupported, Message: "expected one original image"}
	}
	part, err := readOriginalImage(ctx, e, h.LeaseID, parts[0])
	if err != nil {
		return clip.Snapshot{}, err
	}
	defer func() { _ = os.Remove(part.Path) }()
	if parts[0].Kind == api.PartFile {
		return fileImageSnapshot(ctx, part)
	}
	return renderPNG(ctx, part)
}

// A file ticket is issued only for explicit Copy image. Detect the staged
// bytes even when the peer used application/octet-stream. Never open a path
// supplied by a GUI, or publish the preview as clipboard data.
func fileImageSnapshot(ctx context.Context, part clip.Part) (clip.Snapshot, error) {
	unsupported := &engine.Error{Code: api.CodeUnsupported, Message: "file is not a supported clipboard image"}
	f, err := os.Open(part.Path)
	if err != nil {
		return clip.Snapshot{}, &engine.Error{Code: api.CodeUnavailable, Message: "cannot read staged image"}
	}
	defer func() { _ = f.Close() }()
	header := make([]byte, min(part.Size, imagecapture.HeaderBytes))
	if _, err = f.ReadAt(header, 0); err != nil {
		return clip.Snapshot{}, unsupported
	}
	part.Format = imagecapture.HeaderMIME(header, part.Size)
	switch imagecapture.ValidateComplete(part.Format, f, part.Size) {
	case imagecapture.LimitExceeded:
		return clip.Snapshot{}, &engine.Error{Code: api.CodeLimitExceeded, Message: "clipboard image exceeds the size limit"}
	case "":
		// The container is complete. Decode it before publishing any bytes.
	default:
		return clip.Snapshot{}, unsupported
	}
	if part.Format != clip.PNG {
		return renderPNG(ctx, part)
	}
	if _, err = imagepreview.DecodeBounded(ctx, f, png.DecodeConfig, png.Decode); err != nil {
		return clip.Snapshot{}, unsupported
	}
	data := make([]byte, part.Size)
	if _, err := f.ReadAt(data, 0); err != nil {
		return clip.Snapshot{}, unsupported
	}
	return clip.Snapshot{Parts: []clip.Part{{Format: clip.PNG, Data: data}}}, nil
}

func renderPNG(ctx context.Context, part clip.Part) (clip.Snapshot, error) {
	var out bytes.Buffer
	if err := imagecodec.WritePNG(ctx, part.Path, part.Format, &out); err != nil {
		return clip.Snapshot{}, err
	}
	return clip.Snapshot{Parts: []clip.Part{{Format: clip.PNG, Data: out.Bytes()}}}, nil
}
