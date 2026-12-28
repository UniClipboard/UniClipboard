package desktopui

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

	"github.com/egoist/mygo/ui"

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

func readHistoryImagePreview(ctx context.Context, content api.HistoryContent, edge int, file bool) (picture *historyImage, contentError, previewError string) {
	maxBytes := int64(imagepreview.MaxSourceBytes)
	var prefix []byte
	if file {
		maxBytes = streamPreviewBytes
		if content.Size > maxBytes {
			return nil, "", "内容超过预览大小限制。"
		}
		buffer := bufio.NewReaderSize(previewContextReader{ctx: ctx, reader: content}, imagecapture.HeaderBytes)
		var err error
		prefix, err = buffer.Peek(imagecapture.HeaderBytes)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, "读取内容失败。", ""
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
	switch formatFor(content.MIME, file, prefix).mode {
	case previewStream:
		picture, message := readPreviewImage(ctx, content, edge)
		if picture != nil {
			picture.mediaType = content.MIME
		}
		return picture, message, ""
	case previewStage:
		picture, message := readStagedImagePreview(ctx, content, edge, maxBytes)
		if picture != nil && file && content.MIME == clip.WebP {
			// Only animated WebP files use the staged preview decoder.
			picture.animatedWebP = true
		}
		return picture, "", message
	default:
		return nil, "此内容没有可显示的预览。", ""
	}
}

func readStagedImagePreview(ctx context.Context, content api.HistoryContent, edge int, maxBytes int64) (*historyImage, string) {
	if content.Size > maxBytes {
		return nil, "内容超过预览大小限制。"
	}
	if ctx.Err() != nil {
		return nil, "读取内容失败。"
	}
	source, err := os.CreateTemp("", "unic-image-preview-*")
	if err != nil {
		return nil, "图片无法预览。"
	}
	defer func() {
		_ = source.Close()
		_ = os.Remove(source.Name())
	}()
	r := previewContextReader{ctx: ctx, reader: content}
	size, err := io.Copy(source, io.LimitReader(r, maxBytes+1))
	if size > maxBytes {
		return nil, "内容超过预览大小限制。"
	}
	if err != nil || size == 0 || (content.Size > 0 && size != content.Size) {
		return nil, "读取内容失败。"
	}
	if ctx.Err() != nil {
		return nil, "读取内容失败。"
	}
	maxEdge := edge
	if maxEdge == 0 {
		maxEdge = imagepreview.MaxEdge
	}
	raw, original, err := renderOriginalImagePreview(ctx, source, size, content.MIME, maxEdge)
	if err != nil || ctx.Err() != nil {
		return nil, "图片无法预览。"
	}
	bitmap, err := ui.DecodeBitmap(raw)
	if err != nil {
		return nil, "图片无法预览。"
	}
	w, h := bitmap.Size()
	return &historyImage{
		bitmap: bitmap, width: original.X, height: original.Y, edge: edge,
		mediaType: content.MIME, reduced: w != original.X || h != original.Y,
	}, ""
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
