// Package builtinexport implements the built-in export Action plugin
// ("builtin.export"). It ships enabled by default and exposes host-owned
// export actions such as saving clipboard images as image files.
package builtinexport

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/uniclipboard/unic/plugin"
)

const (
	ID                = "builtin.export"
	ActionExportImage = "export_image"
)

// Plugin implements plugin.Plugin and plugin.Actor for built-in export actions.
type Plugin struct {
	now func() time.Time
}

// New constructs the built-in export Action plugin.
func New() *Plugin {
	return &Plugin{now: time.Now}
}

func (*Plugin) Spec() plugin.Spec {
	return plugin.Spec{
		ID:           ID,
		Version:      "1.0.0",
		APIVersion:   1,
		Capabilities: []string{plugin.CapAction},
		Actions: []plugin.ActionSpec{
			{
				ID:          ActionExportImage,
				Title:       "导出图片",
				Icon:        "download",
				Accepts:     []string{"image"},
				Effect:      plugin.ActionEffectExportFile,
				Placements:  []string{plugin.ActionPlacementHistoryContextMenu, plugin.ActionPlacementHistoryActionBarMore},
				PostActions: []string{plugin.ActionPostNotify},
			},
		},
	}
}

func (*Plugin) Init(_ context.Context, _ plugin.Host, cfg plugin.Config) error {
	if len(cfg) != 0 {
		return errors.New("builtin.export takes no settings")
	}
	return nil
}

func (*Plugin) Start(context.Context) error { return nil }
func (*Plugin) Close(context.Context) error { return nil }

// Run validates the selected image item and returns a host-owned export_file
// intent with the original MIME type and a safe suggested filename.
func (p *Plugin) Run(ctx context.Context, ac plugin.ActionContext) error {
	if ac.Action() != ActionExportImage {
		return plugin.ErrInvalidArgument
	}
	src, ok := ac.(plugin.ActionSource)
	if !ok {
		return plugin.ErrInvalidArgument
	}
	parts := src.Parts()
	if len(parts) == 0 {
		return plugin.ErrInvalidArgument
	}

	partIdx := -1
	for i, part := range parts {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(part.MIME)), "image/") {
			partIdx = i
			break
		}
	}
	if partIdx < 0 {
		partIdx = 0
	}
	part := parts[partIdx]

	mediaType := normalizeImageMIME(part.MIME)
	if mediaType == "" {
		if sniffed := sniffPartMIME(ctx, src, partIdx); sniffed != "" {
			mediaType = sniffed
		} else {
			mediaType = "image/png"
		}
	}
	ext := extensionForImageMIME(mediaType)
	nowFn := p.now
	if nowFn == nil {
		nowFn = time.Now
	}
	name := suggestedImageFilename(part.Name, ext, nowFn())

	return ac.ExportFile(plugin.ExportFileSpec{
		PartIndex:     partIdx,
		SuggestedName: name,
		MIME:          mediaType,
	})
}

func normalizeImageMIME(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	parsed, _, err := mime.ParseMediaType(raw)
	if err != nil {
		return ""
	}
	parsed = strings.ToLower(parsed)
	if !strings.HasPrefix(parsed, "image/") {
		return ""
	}
	return parsed
}

func sniffPartMIME(ctx context.Context, src plugin.ActionSource, idx int) string {
	rc, err := src.OpenPart(ctx, idx)
	if err != nil {
		return ""
	}
	defer func() { _ = rc.Close() }()
	var buf [512]byte
	n, _ := io.ReadFull(rc, buf[:])
	if n == 0 {
		return ""
	}
	return normalizeImageMIME(http.DetectContentType(buf[:n]))
}

func extensionForImageMIME(mediaType string) string {
	switch strings.ToLower(strings.TrimSpace(mediaType)) {
	case "image/png":
		return ".png"
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "image/bmp", "image/x-ms-bmp":
		return ".bmp"
	case "image/tiff":
		return ".tiff"
	case "image/svg+xml":
		return ".svg"
	case "image/avif":
		return ".avif"
	case "image/heic":
		return ".heic"
	case "image/heif":
		return ".heif"
	case "image/x-icon", "image/vnd.microsoft.icon":
		return ".ico"
	}
	if exts, err := mime.ExtensionsByType(mediaType); err == nil && len(exts) > 0 {
		return exts[0]
	}
	return ".png"
}

func suggestedImageFilename(partName, ext string, now time.Time) string {
	name := strings.TrimSpace(partName)
	if isSafeFilename(name) {
		if filepath.Ext(name) == "" {
			if len(name)+len(ext) <= 255 {
				return name + ext
			}
		} else {
			return name
		}
	}
	return "image-" + now.Format("20060102-150405") + ext
}

func isSafeFilename(name string) bool {
	if name == "" || len(name) > 255 || !utf8.ValidString(name) {
		return false
	}
	if name == "." || name == ".." || filepath.Base(name) != name || strings.ContainsAny(name, "/\\\x00") {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			return false
		}
	}
	return true
}
