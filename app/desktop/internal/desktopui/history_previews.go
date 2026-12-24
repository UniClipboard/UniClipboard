package desktopui

import (
	"fmt"
	"strings"

	"github.com/uniclipboard/unic/internal/plugins/builtinpreview"
)

func (d *viewState) videoPreviewSpecLine(vp builtinpreview.VideoPreview) string {
	var parts []string
	if tier := vp.ResolutionTier(); tier != "" {
		parts = append(parts, tier)
	}
	if vp.FPS > 0 {
		parts = append(parts, fmt.Sprintf("%dfps", vp.FPS))
	}
	if vp.VideoCodec != "" {
		parts = append(parts, vp.VideoCodec)
	}
	if vp.HasAudio != nil && !*vp.HasAudio {
		parts = append(parts, d.tr("无音轨"))
	} else if vp.AudioCodec != "" {
		parts = append(parts, vp.AudioCodec)
	}
	return strings.Join(parts, " · ")
}

func (d *viewState) videoPreviewExcerpt(vp builtinpreview.VideoPreview) string {
	var parts []string
	if vp.Container != "" {
		parts = append(parts, vp.Container)
	}
	if dur := vp.FormatDuration(); dur != "" {
		parts = append(parts, dur)
	}
	if spec := d.videoPreviewSpecLine(vp); spec != "" {
		parts = append(parts, spec)
	}
	return strings.Join(parts, " · ")
}

func (d *viewState) archivePreviewExcerpt(ap builtinpreview.ArchivePreview) string {
	var parts []string
	if ap.Format != "" {
		parts = append(parts, ap.Format)
	}
	if ap.TotalFiles > 0 {
		parts = append(parts, fmt.Sprintf("%d %s", ap.TotalFiles, d.tr("个文件")))
	}
	if ap.TotalDirs > 0 {
		parts = append(parts, fmt.Sprintf("%d %s", ap.TotalDirs, d.tr("个文件夹")))
	}
	return strings.Join(parts, " · ")
}

func (d *viewState) tablePreviewExcerpt(tp builtinpreview.TablePreview) string {
	var parts []string
	if tp.Format != "" {
		parts = append(parts, tp.Format)
	}
	if tp.TotalCols > 0 {
		parts = append(parts, fmt.Sprintf("%d %s", tp.TotalCols, d.tr("列")))
	}
	if tp.TotalRows > 0 {
		prefix := ""
		if tp.EstimatedRows {
			prefix = "~"
		}
		parts = append(parts, fmt.Sprintf("%s%d %s", prefix, tp.TotalRows, d.tr("行")))
	}
	return strings.Join(parts, " · ")
}
