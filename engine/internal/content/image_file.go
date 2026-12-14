package content

import (
	"bytes"
	"context"
	"image"

	// Register JPEG decoder for image-file PNG projection.
	_ "image/jpeg"
	"image/png"
	"io"

	// Register WebP decoder for image-file PNG projection.
	_ "golang.org/x/image/webp"

	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/directory"
	"github.com/uniclipboard/unic/plugin/rpc"
)

const (
	maxImageFileBytes  = rpc.MaxSyncBytes
	maxImageFilePixels = 16 << 20
)

// ImageFilePNG projects a single image file into a PNG representation part and
// clipboard hash for backends that deliver image files as images. Returns nil
// part when the object is not a single eligible image file.
func ImageFilePNG(ctx context.Context, c *Object) (*Part, string, *fault.Error) {
	var file *Part
	for _, part := range c.Parts {
		if part.Desc.MIME == directory.MIME || part.Desc.MIME == directory.ReferenceMIME {
			return nil, "", nil
		}
		if part.Desc.Kind == PartFile {
			if file != nil {
				return nil, "", nil
			}
			file = part
		}
	}
	if file == nil {
		return nil, "", nil
	}
	pngBytes := NormalizeImageFilePNG(c.FileImagePNG)
	if pngBytes == nil {
		if file.Desc.Size <= 0 || file.Desc.Size > maxImageFileBytes {
			return nil, "", nil
		}
		r, err := OpenPart(ctx, file)
		if err != nil {
			return nil, "", err
		}
		defer func() { _ = r.Close() }()
		data, readErr := io.ReadAll(io.LimitReader(ContextReader{Context: ctx, Reader: r}, file.Desc.Size+1))
		if readErr != nil {
			return nil, "", SourceErr(ctx, readErr)
		}
		if int64(len(data)) != file.Desc.Size {
			return nil, "", fault.New(fault.SourceChanged, "the image file changed during reading")
		}
		pngBytes = NormalizeImageFilePNG(data)
		if pngBytes == nil {
			return nil, "", nil
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, "", fault.Context(err)
	}
	imagePart := &Part{Data: pngBytes, Desc: PartDescriptor{
		Kind: PartRepresentation, MIME: MimePNG, Size: int64(len(pngBytes)),
	}}
	snapshot := clip.Snapshot{Parts: []clip.Part{{Format: MimePNG, Data: pngBytes}}}
	return imagePart, snapshot.Hash(), nil
}

// NormalizeImageFilePNG validates and normalizes PNG/JPEG/WebP bytes to bounded PNG.
func NormalizeImageFilePNG(data []byte) []byte {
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
