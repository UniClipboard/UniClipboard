package desktopui

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/plugin"
)

func (d *historyView) currentLanguage() string {
	language := d.language
	if d.live.loaded {
		language = d.live.config.Current().Config.Desktop.Language
	}
	return i18n.ResolveLanguage(language, d.preferredLanguages)
}
func (d *historyView) tr(source string) string { return i18n.Translate(d.currentLanguage(), source) }
func (p *quickPanelState) tr(source string) string {
	return p.live.history.tr(source)
}

func (d *viewState) languageRow(k desktopkit.Kit) {
	value := d.currentLanguage()
	if value == "" {
		value = "zh-CN"
	}
	k.SettingsRow(desktopkit.SettingsRowProps{Label: d.tr("界面语言"), Description: d.tr("立即生效，并保存到本机。")}, nil, func() {
		items := make([]desktopkit.SelectItem, 0, len(i18n.Languages))
		for _, language := range i18n.Languages {
			items = append(items, desktopkit.SelectItem{Value: language.Code, Label: language.NativeName})
		}
		selected := ui.NewSignal(value)
		k.Select(desktopkit.SelectProps{Label: d.tr("界面语言"), Value: selected, Items: items, Disabled: d.live.showBusy()}).OnChange(func() {
			if d.live.busy {
				selected.Set(value)
				return
			}
			d.editSettings(settings.Language(selected.Peek()))
		})
	}).Key("language-choice")
}

// historyOriginLabel localizes built-in source IDs, not catalogue text.
// Device names and all other catalogue labels pass through verbatim.
func (d *historyView) historyOriginLabel(id, fallback string) string {
	switch id {
	case "local":
		return d.tr("本机")
	case "migration":
		return d.tr("从旧版导入")
	default:
		return fallback
	}
}

func (d *historyView) searchCandidateLabel(c searchCandidate) string {
	if c.dimension == "favorite" {
		return "★ " + d.tr("已收藏")
	}
	if c.dimension == "tag" {
		return d.tagLabel(c.value)
	}
	if c.dimension == "source" {
		if c.label == "" {
			return d.sourceName(c.value)
		}
		return d.historyOriginLabel(c.value, c.label)
	}
	if c.dimension == "type" || c.dimension == "time" {
		return d.tr(c.label)
	}
	return c.label
}
func (p *quickPanelState) filterLabel(f searchCandidate) string {
	if f.dimension == "favorite" || (f.dimension == "tag" && f.value == plugin.TagFavorite) {
		return "★ " + p.tr("已收藏")
	}
	if f.dimension == "tag" {
		return "#" + p.live.history.tagLabel(f.value)
	}
	if f.dimension == "source" {
		return "@" + p.live.history.sourceName(f.value)
	}
	if f.dimension == "type" {
		return "/" + p.tr(searchChoiceLabel(searchTypes, f.value))
	}
	if f.dimension == "time" {
		return p.tr(searchChoiceLabel(searchTimes, f.value))
	}
	if f.dimension == "extension" {
		return "." + strings.TrimPrefix(f.value, ".")
	}
	return f.label
}
func (p *quickPanelState) actionLabel(a qpAction) string {
	if a.verbatim {
		return a.label
	}
	return p.tr(a.label)
}

func (d *historyView) displayDate(value string) string {
	for _, prefix := range []string{"今天", "昨天"} {
		if strings.HasPrefix(value, prefix) {
			return d.tr(prefix) + strings.TrimPrefix(value, prefix)
		}
	}
	return value
}

func (d *historyView) displayRelativeTime(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if value == "刚刚" {
		return d.tr("刚刚")
	}
	for _, prefix := range []string{"今天 ", "昨天 "} {
		if strings.HasPrefix(value, prefix) {
			return d.tr(strings.TrimSpace(prefix)) + " " + strings.TrimPrefix(value, prefix)
		}
	}
	if strings.HasSuffix(value, " 分钟前") {
		n := strings.TrimSuffix(value, " 分钟前")
		return strings.Replace(d.tr("%s 分钟前"), "%s", n, 1)
	}
	if strings.HasSuffix(value, " 小时前") {
		n := strings.TrimSuffix(value, " 小时前")
		return strings.Replace(d.tr("%s 小时前"), "%s", n, 1)
	}
	if strings.HasSuffix(value, " 天前") {
		n := strings.TrimSuffix(value, " 天前")
		return strings.Replace(d.tr("%s 天前"), "%s", n, 1)
	}
	return value
}

func (d *historyView) entryTitle(v entry) string {
	if v.generatedTitle {
		return d.tr(v.title)
	}
	return v.title
}
