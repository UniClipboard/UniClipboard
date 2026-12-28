package history

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"net/http"
	"os"
	"slices"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/imagecapture"
	"github.com/uniclipboard/unic/internal/imagepreview"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func imagePreviewPart(parts []api.HistoryPart) int {
	if index := slices.IndexFunc(parts, func(part api.HistoryPart) bool { return part.MIME == clip.PNG }); index >= 0 {
		return index
	}
	return slices.IndexFunc(parts, func(part api.HistoryPart) bool {
		return formatFor(part.MIME, false, nil).mode != previewUnsupported
	})
}

func readHistoryImagePreview(ctx context.Context, content api.HistoryContent, edge int, file bool, decoder model.Decoder) (picture *model.Picture, contentError, previewError model.Problem) {
	maxBytes := int64(imagepreview.MaxSourceBytes)
	var prefix []byte
	if file {
		maxBytes = model.StreamPreviewBytes
		if content.Size > maxBytes {
			return nil, model.ContentOK, model.TooLarge
		}
		buffer := bufio.NewReaderSize(previewContextReader{ctx: ctx, reader: content}, imagecapture.HeaderBytes)
		var err error
		prefix, err = buffer.Peek(imagecapture.HeaderBytes)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, model.ReadFailed, model.ContentOK
		}
		content.ReadCloser = struct {
			io.Reader
			io.Closer
		}{buffer, content.ReadCloser}
		content.MIME = imagecapture.HeaderMIME(prefix, max(content.Size, int64(len(prefix))))
		if content.MIME == "" {
			content.MIME = http.DetectContentType(prefix)
		}
	}
	mode := formatFor(content.MIME, file, prefix).mode
	switch mode {
	case previewStream:
		picture, contentError = ReadPreviewImage(ctx, content, edge, decoder)
	case previewStage:
		picture, previewError = readStagedImagePreview(ctx, content, edge, maxBytes, decoder)
	default:
		return nil, model.NoPreview, model.ContentOK
	}
	if picture != nil {
		picture.MediaType = content.MIME
		if file {
			// Only animated WebP files require the staged decoder.
			switch {
			case content.MIME == clip.GIF || content.MIME == clip.WebP && mode == previewStage:
				picture.FileCopy = model.CopyFirstFrame
			case content.MIME == clip.PNG || clip.IsOriginalImage(content.MIME):
				picture.FileCopy = model.CopyImage
			}
		}
	}
	return picture, contentError, previewError
}

func readStagedImagePreview(ctx context.Context, content api.HistoryContent, edge int, maxBytes int64, decoder model.Decoder) (*model.Picture, model.Problem) {
	if content.Size > maxBytes {
		return nil, model.TooLarge
	}
	if ctx.Err() != nil {
		return nil, model.ReadFailed
	}
	source, err := os.CreateTemp("", "unic-image-preview-*")
	if err != nil {
		return nil, model.InvalidImage
	}
	defer func() {
		_ = source.Close()
		_ = os.Remove(source.Name())
	}()
	r := previewContextReader{ctx: ctx, reader: content}
	size, err := io.Copy(source, io.LimitReader(r, maxBytes+1))
	if size > maxBytes {
		return nil, model.TooLarge
	}
	if err != nil || size == 0 || (content.Size > 0 && size != content.Size) {
		return nil, model.ReadFailed
	}
	if ctx.Err() != nil {
		return nil, model.ReadFailed
	}
	maxEdge := edge
	if maxEdge == 0 {
		maxEdge = imagepreview.MaxEdge
	}
	var raw []byte
	var original image.Point
	if decoder.RenderOriginal != nil && (content.MIME == clip.JPEG || content.MIME == clip.TIFF) {
		raw, original, err = decoder.RenderOriginal(ctx, source, size, content.MIME, maxEdge)
	} else {
		raw, original, err = renderGoImagePreview(ctx, source, content.MIME, maxEdge)
	}
	if err != nil || ctx.Err() != nil {
		return nil, model.InvalidImage
	}
	dim, err := decoder.Decode(raw, nil)
	if err != nil {
		return nil, model.InvalidImage
	}
	return &model.Picture{Width: original.X, Height: original.Y, Edge: edge, Reduced: dim != original}, model.ContentOK
}

func renderGoImagePreview(ctx context.Context, source *os.File, mediaType string, maxEdge int) ([]byte, image.Point, error) {
	preview, dimensions, err := decodeGoImagePreview(ctx, source, mediaType, maxEdge)
	if err != nil {
		return nil, image.Point{}, err
	}
	var encoded bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := encoder.Encode(&encoded, preview); err != nil {
		return nil, image.Point{}, err
	}
	return encoded.Bytes(), dimensions, nil
}

func decodeGoImagePreview(ctx context.Context, source *os.File, mediaType string, edge int) (*image.RGBA, image.Point, error) {
	var prefix [21]byte
	var header []byte
	if mediaType == clip.WebP {
		if _, err := source.ReadAt(prefix[:], 0); err == nil {
			header = prefix[:]
		}
	}
	format := formatFor(mediaType, false, header)
	if format.decode != nil {
		return imagepreview.DecodeWith(ctx, source, edge, format.config, format.decode)
	}
	return imagepreview.Decode(ctx, source, mediaType, edge)
}
