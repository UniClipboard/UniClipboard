package desktopui

import (
	"strings"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"

	"github.com/uniclipboard/unic/plugin"
)

func (p *quickPanelState) tr(source string) string {
	return p.live.binding.read.Tr(source)
}

func (p *quickPanelState) filterLabel(f browse.Candidate) string {
	if f.Dimension == "favorite" || (f.Dimension == "tag" && f.Value == plugin.TagFavorite) {
		return "★ " + p.tr("已收藏")
	}
	if f.Dimension == "tag" {
		return "#" + p.live.binding.read.TagLabel(f.Value)
	}
	if f.Dimension == "source" {
		return "@" + p.live.binding.read.SourceName(f.Value)
	}
	if f.Dimension == "type" {
		return "/" + p.tr(browse.SearchChoiceLabel(browse.Types, f.Value))
	}
	if f.Dimension == "time" {
		return p.tr(browse.SearchChoiceLabel(browse.Times, f.Value))
	}
	if f.Dimension == "extension" {
		return "." + strings.TrimPrefix(f.Value, ".")
	}
	return f.Label
}
func (p *quickPanelState) actionLabel(a qpAction) string {
	if a.verbatim {
		return a.label
	}
	return p.tr(a.label)
}

func (d *viewState) tr(text string) string { return d.live.read.Tr(text) }
