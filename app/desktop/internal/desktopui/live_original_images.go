package desktopui

import (
	"context"
	"io"
	"os"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/internal/imagepreview"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func readOriginalImagePreview(ctx context.Context, content api.HistoryContent, edge int) (*historyImage, string) {
	if content.Size > imagepreview.MaxSourceBytes {
		return nil, "内容超过预览大小限制。"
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
	size, err := io.Copy(source, io.LimitReader(r, imagepreview.MaxSourceBytes+1))
	if err != nil || size == 0 || (content.Size > 0 && size != content.Size) {
		return nil, "读取内容失败。"
	}
	if size > imagepreview.MaxSourceBytes {
		return nil, "内容超过预览大小限制。"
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
