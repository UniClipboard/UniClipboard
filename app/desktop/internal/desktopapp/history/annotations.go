package history

import (
	"context"
	"encoding/json"
	"io"
	"slices"
	"strings"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/plugins/builtinpreview"
	"github.com/uniclipboard/unic/plugin"
)

func (v *Detail) canLoadPreviews(it api.HistoryItem) bool {
	if canLoadLinkPreview(it) || v.verificationCandidate.End != 0 {
		return true
	}
	if it.Kind == "files" {
		return true
	}
	if it.Kind == "image" {
		return v.Picture != nil && it.TotalBytes <= builtinpreview.MaxQRImageBytes
	}
	if it.Kind != "text" || v.HTML || len(v.Text) > 32<<10 {
		return false
	}
	raw := strings.TrimSpace(v.Text)
	return raw != "" && (strings.ContainsRune("#[{", rune(raw[0])) ||
		(len(raw) >= 4 && strings.EqualFold(raw[:4], "rgb(")))
}

func (v *Detail) refreshPreviews(ctx context.Context, client *api.Client, it api.HistoryItem, edge int, decoder model.Decoder) {
	v.PreviewRevision = it.Revision
	v.Link, v.VerificationCode = nil, ""
	v.ColorPreview, v.JSONPreview, v.QRPreview = nil, nil, ""
	v.VideoPreview, v.ArchivePreview, v.TablePreview = nil, nil, nil
	if client == nil || !v.canLoadPreviews(it) {
		return
	}
	anns, err := client.HistoryAnnotations(ctx, it.ID)
	if err != nil {
		return
	}
	if canLoadLinkPreview(it) {
		v.Link = loadLinkPreview(ctx, client, it.ID, edge, anns, decoder)
	}
	for _, ann := range anns {
		if len(ann.Assets) != 0 {
			continue
		}
		switch it.Kind {
		case "text":
			if !v.HTML {
				v.textPreview(ann)
			}
		case "files":
			v.filePreview(ann)
		case "image":
			if ann.Type != builtinpreview.QRAnnotation || v.QRPreview != "" {
				continue
			}
			var decoded string
			if json.Unmarshal(ann.Payload, &decoded) == nil && builtinpreview.ValidQRText(decoded) {
				v.QRPreview = decoded
			}

		}
	}
}

func (v *Detail) textPreview(ann engineapi.HistoryAnnotation) {
	codeRange := v.verificationCandidate
	switch ann.Type {
	case builtinpreview.VerificationCodeAnnotation:
		if codeRange.End == 0 || v.VerificationCode != "" {
			return
		}
		var stored builtinpreview.VerificationCodeRange
		if err := json.Unmarshal(ann.Payload, &stored); err == nil && stored == codeRange {
			v.VerificationCode = v.Text[stored.Start:stored.End]
		}
	case builtinpreview.ColorAnnotation:
		if v.ColorPreview != nil {
			return
		}
		var stored builtinpreview.RGBColor
		if color, ok := builtinpreview.ParseColor(v.Text); ok && json.Unmarshal(ann.Payload, &stored) == nil && stored == color {
			v.ColorPreview = &color
		}
	case builtinpreview.JSONAnnotation:
		if v.JSONPreview != nil {
			return
		}
		var stored builtinpreview.JSONSummary
		if summary, ok := builtinpreview.ReadJSONPreview(v.Text, nil); ok && json.Unmarshal(ann.Payload, &stored) == nil && stored == summary {
			v.JSONPreview = &summary
		}

	}
}

func (v *Detail) filePreview(ann engineapi.HistoryAnnotation) {
	switch ann.Type {
	case builtinpreview.VideoAnnotation:
		if v.VideoPreview != nil {
			return
		}
		var vp builtinpreview.VideoPreview
		if json.Unmarshal(ann.Payload, &vp) == nil && vp.Valid() {
			v.VideoPreview = &vp
		}
	case builtinpreview.ArchiveAnnotation:
		if v.ArchivePreview != nil {
			return
		}
		if ap, ok := builtinpreview.ParseArchivePreview(ann.Payload); ok {
			v.ArchivePreview = &ap
		}
	case builtinpreview.TableAnnotation:
		if v.TablePreview != nil {
			return
		}
		if tp, ok := builtinpreview.ParseTablePreview(ann.Payload); ok {
			v.TablePreview = &tp
		}
	}
}

func canLoadLinkPreview(it api.HistoryItem) bool {
	return it.Kind == "text" && slices.Contains(it.Tags, plugin.TagLink)
}

func loadLinkPreview(ctx context.Context, client *api.Client, id string, edge int, anns []engineapi.HistoryAnnotation, decoder model.Decoder) *model.Link {
	for _, ann := range anns {
		if ann.Type != plugin.AnnotationLinkPreviewV1 {
			continue
		}
		var lp plugin.LinkPreviewV1
		if err := json.Unmarshal(ann.Payload, &lp); err != nil {
			continue
		}
		if strings.TrimSpace(lp.Title) == "" && strings.TrimSpace(lp.Description) == "" {
			continue
		}
		info := &model.Link{
			SiteName:    lp.SiteName,
			Title:       lp.Title,
			Description: lp.Description,
			Canonical:   lp.CanonicalURL,
		}
		if lp.FaviconAsset != "" {
			if r, err := client.HistoryAnnotationAsset(ctx, id, string(ann.PluginID), ann.Type, lp.FaviconAsset); err == nil {
				info.Favicon = readLinkFavicon(r, decoder)
			}
		}
		if lp.ImageAsset != "" {
			if r, err := client.HistoryAnnotationAsset(ctx, id, string(ann.PluginID), ann.Type, lp.ImageAsset); err == nil {
				pic, _ := ReadPreviewImage(ctx, r, edge, decoder)
				_ = r.Close()
				if pic != nil {
					info.Thumbnail = pic
				}
			}
		}
		return info
	}
	return nil
}

func readLinkFavicon(r io.ReadCloser, decoder model.Decoder) bool {
	defer func() { _ = r.Close() }()
	raw, err := io.ReadAll(io.LimitReader(r, (64<<10)+1))
	return err == nil && len(raw) > 0 && len(raw) <= 64<<10 && decoder.Favicon != nil && decoder.Favicon(raw)
}

func samePreviews(a, b Detail) bool {
	if a.VerificationCode != b.VerificationCode || a.QRPreview != b.QRPreview {
		return false
	}
	if (a.ColorPreview == nil) != (b.ColorPreview == nil) || (a.ColorPreview != nil && *a.ColorPreview != *b.ColorPreview) {
		return false
	}
	if (a.JSONPreview == nil) != (b.JSONPreview == nil) || (a.JSONPreview != nil && *a.JSONPreview != *b.JSONPreview) {
		return false
	}
	if (a.VideoPreview == nil) != (b.VideoPreview == nil) || (a.VideoPreview != nil && !a.VideoPreview.Equal(*b.VideoPreview)) {
		return false
	}
	if (a.ArchivePreview == nil) != (b.ArchivePreview == nil) || (a.ArchivePreview != nil && !a.ArchivePreview.Equal(*b.ArchivePreview)) {
		return false
	}
	if (a.TablePreview == nil) != (b.TablePreview == nil) || (a.TablePreview != nil && !a.TablePreview.Equal(*b.TablePreview)) {
		return false
	}
	if (a.Link == nil) != (b.Link == nil) {
		return false
	}
	if a.Link != nil {
		al, bl := a.Link, b.Link
		if al.SiteName != bl.SiteName || al.Title != bl.Title || al.Description != bl.Description || al.Canonical != bl.Canonical ||
			al.Favicon != bl.Favicon || (al.Thumbnail == nil) != (bl.Thumbnail == nil) {
			return false
		}
	}
	return true
}
