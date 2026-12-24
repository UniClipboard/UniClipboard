package panel

import (
	"strings"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	"github.com/uniclipboard/unic/plugin"
)

func (p *View) tr(source string) string {
	return p.live.binding.Browse.Tr(source)
}

func (p *View) filterLabel(f browse.Candidate) string {
	if f.Dimension == "favorite" || (f.Dimension == "tag" && f.Value == plugin.TagFavorite) {
		return "★ " + p.tr("已收藏")
	}
	if f.Dimension == "tag" {
		return "#" + p.live.binding.Browse.TagLabel(f.Value)
	}
	if f.Dimension == "source" {
		return "@" + p.live.binding.Browse.SourceName(f.Value)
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
func (p *View) actionLabel(a qpAction) string {
	if a.verbatim {
		return a.label
	}
	return p.tr(a.label)
}
