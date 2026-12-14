package usecase

import (
	"bytes"
	"context"
	"image"

	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"

	_ "image/jpeg"
	"image/png"
	"io"

	_ "golang.org/x/image/webp"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/directory"
	"github.com/uniclipboard/unic/plugin/rpc"
)

const (
	maxImageFileBytes  = rpc.MaxSyncBytes
	maxImageFilePixels = 16 << 20
)

// WantsClipboardFileImage reports whether an automatic clipboard copy can use
// an optional PNG alternative for a file. The host calls it before reading
// the additional image data.
func (e *Node) WantsClipboardFileImage(ctx context.Context) (bool, error) {
	release, err := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if err != nil {
		return false, err
	}
	defer release()
	return e.wantsClipboardFileImage(), nil
}

func (e *Node) wantsClipboardFileImage() bool {
	e.lifetime.Lock()
	if !e.lifetime.Active() ||
		!e.settings.Sync.Enabled || !e.settings.Sync.Automatic {
		e.lifetime.Unlock()
		return false
	}
	var eligible []*pluginBackend
	for _, b := range e.syncBackends {
		if p, ok := b.(*pluginBackend); ok && p.imageFilesAsImages &&
			!p.preparing.Load() && e.policyLocked(p.id).Images {
			eligible = append(eligible, p)
		}
	}
	e.lifetime.Unlock()
	for _, p := range eligible {
		if !p.preparing.Load() && len(p.enabledChannels()) > 0 {
			return true
		}
	}
	return false
}

// imageFileSendSet projects a single image file into a backend send view.
func (e *Node) imageFileSendSet(ctx context.Context, c *content.Object) (sendSet, *fault.Error) {
	var file *content.Part
	for _, part := range c.Parts {
		if part.Desc.MIME == directory.MIME || part.Desc.MIME == directory.ReferenceMIME {
			return sendSet{}, nil
		}
		if part.Desc.Kind == content.PartFile {
			if file != nil {
				return sendSet{}, nil
			}
			file = part
		}
	}
	if file == nil {
		return sendSet{}, nil
	}
	pngBytes := normalizeImageFilePNG(c.FileImagePNG)
	if pngBytes == nil {
		if file.Desc.Size <= 0 || file.Desc.Size > maxImageFileBytes {
			return sendSet{}, nil
		}
		r, err := content.OpenPart(ctx, file)
		if err != nil {
			return sendSet{}, err
		}
		defer func() { _ = r.Close() }()
		data, readErr := io.ReadAll(io.LimitReader(content.ContextReader{Context: ctx, Reader: r}, file.Desc.Size+1))
		if readErr != nil {
			return sendSet{}, content.SourceErr(ctx, readErr)
		}
		if int64(len(data)) != file.Desc.Size {
			return sendSet{}, fault.New(fault.SourceChanged, "the image file changed during reading")
		}
		pngBytes = normalizeImageFilePNG(data)
		if pngBytes == nil {
			return sendSet{}, nil
		}
	}
	if err := ctx.Err(); err != nil {
		return sendSet{}, fault.Context(err)
	}
	imagePart := &content.Part{Data: pngBytes, Desc: content.PartDescriptor{
		Kind: content.PartRepresentation, MIME: content.MimePNG, Size: int64(len(pngBytes)),
	}}
	snapshot := clip.Snapshot{Parts: []clip.Part{{Format: content.MimePNG, Data: pngBytes}}}
	return sendSet{c: c, parts: []*content.Part{imagePart}, hash: snapshot.Hash(), total: imagePart.Desc.Size}, nil
}

func normalizeImageFilePNG(data []byte) []byte {
	if len(data) == 0 || len(data) > maxImageFileBytes {
		return nil
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxImageFilePixels/cfg.Height {
		return nil
	}
	switch format {
	case "png", "jpeg", "webp":
	default:
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil || img.Bounds().Dx() != cfg.Width || img.Bounds().Dy() != cfg.Height {
		return nil
	}
	if format == "png" {
		return data
	}
	var out imageFilePNGBuffer
	if err := png.Encode(&out, img); err != nil {
		return nil
	}
	return out.Bytes()
}

type imageFilePNGBuffer struct{ bytes.Buffer }

func (out *imageFilePNGBuffer) Write(data []byte) (int, error) {
	if len(data) > maxImageFileBytes-out.Len() {
		return 0, io.ErrShortWrite
	}
	return out.Buffer.Write(data)
}
