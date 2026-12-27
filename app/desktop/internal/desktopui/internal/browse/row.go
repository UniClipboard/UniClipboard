package browse

import (
	"mime"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/localdata"
	"github.com/uniclipboard/unic/sourceapp"
)

func isImageFilename(name string) bool {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(name)))
	if ext == "" {
		return false
	}
	if strings.HasPrefix(mime.TypeByExtension(ext), "image/") {
		return true
	}
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".tif", ".tiff", ".heic", ".heif":
		return true
	default:
		return false
	}
}

func (d *View) ExpectImagePreview(v Entry) bool {
	if v.Kind == desktopkit.KindImage || v.Image != nil {
		return true
	}
	if v.Kind != desktopkit.KindFile {
		return false
	}

	if it, ok := d.Items[v.ID]; ok {
		fileCount := 0
		var size int64
		for _, p := range it.Parts {
			if p.Kind == "file" {
				fileCount++
				size = p.Size
			}
		}
		if fileCount != 1 || size > history.StreamPreviewBytes {
			return false
		}
	}

	name := strings.TrimSpace(BodyText(v))
	if name == "" {
		name = strings.TrimSpace(v.Title)
	}
	if name == "" || strings.Contains(name, "\n") {
		return false
	}
	return isImageFilename(name)
}

func BodyText(v Entry) string {
	if v.Text != "" {
		return v.Text
	}
	return v.Preview
}

func (d *View) RowTerms(v Entry) []string {
	out := []string{}
	seen := map[string]bool{}
	add := func(term string) {
		t := strings.TrimSpace(term)
		if t == "" {
			return
		}
		low := strings.ToLower(t)
		if seen[low] {
			return
		}
		seen[low] = true
		out = append(out, t)
	}
	if len(v.Highlights) > 0 {
		src := v.Preview
		if src == "" {
			src = v.Title
		}
		r := []rune(src)
		for _, span := range v.Highlights {
			start, end := max(0, span.Start), min(len(r), span.End)
			if start < end {
				add(string(r[start:end]))
			}
		}
	}
	if len(out) == 0 && d.Search.Query != "" {
		for _, term := range HighlightTerms(d.Search.Query) {
			add(term)
		}
	}
	return out
}

func DeviceKindIcon(info *engineapi.DeviceInfo) desktopkit.IconName {
	if info == nil {
		return desktopkit.IconDesktop
	}
	switch info.Kind {
	case engineapi.DeviceKindComputer:
		return desktopkit.IconDesktop
	case engineapi.DeviceKindPhone:
		return desktopkit.IconPhone
	case engineapi.DeviceKindTablet:
		return desktopkit.IconTablet
	default:
		return desktopkit.IconDevices
	}
}

func ProjectHistory(it localdata.HistoryItem) Entry {
	v := ProjectRow(history.Row(it, engineapi.HistorySearchPreview{}))
	attachHistoryMetadata(&v, it)
	return v
}

func ProjectRow(it desktopmodel.HistoryRow) Entry {
	kind := desktopkit.KindText
	title := "文本"
	switch it.Kind {
	case "image":
		kind = desktopkit.KindImage
		title = "图片"
	case "directory", "directory_reference":
		kind = desktopkit.KindFolder
		title = "目录快照"
		if it.Kind == "directory_reference" {
			title = "源目录引用"
		}
	case "files":
		kind = desktopkit.KindFile
		title = "文件"
	}
	v := Entry{generatedTitle: true, ID: it.ID, Title: title, Source: it.Source, Date: FormatDate(it.LastSeenAt), Size: desktopkit.FormatBytes(it.TotalBytes), Kind: kind, Tags: history.VisibleTags(it.Tags), Pinned: history.IsFavorite(it.Tags), LastSeenAt: it.LastSeenAt, LastUsedAt: it.LastUsedAt, SourceBackendID: it.SourceBackendID, Preview: it.Preview.Text, Highlights: it.Preview.Highlights}
	if v.Preview != "" {
		v.Title = ShortText(v.Preview, 90)
	}
	return v
}

func attachHistoryMetadata(v *Entry, it localdata.HistoryItem) {
	v.SyncState = it.SyncState
	v.SyncBackends = it.Backends
	v.SyncTargets = it.SyncTargets
	if app := it.SourceApplication; app != nil {
		v.SourceAppName, v.SourceAppID = strings.TrimSpace(app.Name), app.Identifier
		if v.SourceAppName == "" {
			v.SourceAppName = app.Identifier
		}
		if len(app.IconPNG) > 0 && sourceapp.ValidIcon(app.IconPNG) {
			v.SourceAppIcon, _ = ui.DecodeImage(app.IconPNG)
		}
	}
}

func FormatDate(ms int64) string {
	t := time.UnixMilli(ms)
	now := time.Now()
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	if !t.Before(day) {
		return "今天 " + t.Format("15:04")
	}
	if !t.Before(day.AddDate(0, 0, -1)) {
		return "昨天 " + t.Format("15:04")
	}
	return t.Format("2006-01-02 15:04")
}

func ShortText(s string, n int) string {
	if utf8.RuneCountInString(s) > n {
		return string([]rune(s)[:n]) + "…"
	}
	return s
}
