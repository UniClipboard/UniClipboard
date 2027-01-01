package clipboardintegration

import (
	"bytes"
	"context"
	"os"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/imagecodec"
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
	var out bytes.Buffer
	if parts[0].Kind == api.PartFile {
		err = imagecodec.WriteFilePNG(ctx, part.Path, part.Size, &out)
	} else {
		err = imagecodec.WritePNG(ctx, part.Path, part.Format, &out)
	}
	if err != nil {
		return clip.Snapshot{}, err
	}
	return clip.Snapshot{Parts: []clip.Part{{Format: clip.PNG, Data: out.Bytes()}}}, nil
}
