package browse

import (
	"strings"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/plugin"
)

type Relaxation struct {
	ID, Label string
	Count     int
}

func Truncate(s string, maxLen int) string {
	r := []rune(s)
	if len(r) <= maxLen {
		return s
	}
	return string(r[:maxLen-1]) + "…"
}

func (d *View) CurrentLanguage() string {
	language := d.Language
	if d.Loaded {
		language = d.Settings.View().Config.Desktop.Language
	}
	return i18n.ResolveLanguage(language, d.PreferredLanguages)
}

func (d *View) Tr(source string) string { return i18n.Translate(d.CurrentLanguage(), source) }

// historyOriginLabel localizes built-in source IDs, not catalogue text.
// Device names and all other catalogue labels pass through verbatim.
func (d *View) OriginLabel(id, fallback string) string {
	switch id {
	case "local":
		return d.Tr("本机")
	case "apple_handoff":
		return "Apple Handoff"
	case "migration":
		return d.Tr("从旧版导入")
	default:
		return fallback
	}
}

func (d *View) CandidateLabel(c Candidate) string {
	if c.Dimension == "favorite" {
		return "★ " + d.Tr("已收藏")
	}
	if c.Dimension == "tag" {
		return d.TagLabel(c.Value)
	}
	if c.Dimension == "source" {
		if c.Label == "" {
			return d.SourceName(c.Value)
		}
		return d.OriginLabel(c.Value, c.Label)
	}
	if c.Dimension == "type" || c.Dimension == "time" {
		return d.Tr(c.Label)
	}
	return c.Label
}

func (d *View) DisplayDate(value string) string {
	for _, prefix := range []string{"今天", "昨天"} {
		if rest, ok := strings.CutPrefix(value, prefix); ok {
			return d.Tr(prefix) + rest
		}
	}
	return value
}

func (d *View) EntryTitle(v Entry) string {
	if v.generatedTitle {
		return d.Tr(v.Title)
	}
	return v.Title
}

type Tag struct {
	ID, Name         string
	Color            desktopkit.TagColor
	Builtin, Sidebar bool
}

func BuiltinTags() []Tag {
	return []Tag{
		{ID: plugin.TagText, Name: "文本", Color: "blue", Builtin: true, Sidebar: true},
		{ID: plugin.TagImage, Name: "图片", Color: "green", Builtin: true, Sidebar: true},
		{ID: plugin.TagFiles, Name: "文件", Color: "orange", Builtin: true, Sidebar: true},
		{ID: plugin.TagFolder, Name: "文件夹", Color: "gray", Builtin: true, Sidebar: false},
		{ID: plugin.TagCode, Name: "代码", Color: "purple", Builtin: true, Sidebar: false},
		{ID: plugin.TagLink, Name: "链接", Color: "blue", Builtin: true, Sidebar: false},
		{ID: plugin.TagEmail, Name: "邮箱地址", Color: "gray", Builtin: true, Sidebar: false},
		{ID: plugin.TagJSON, Name: "JSON", Color: "gray", Builtin: true, Sidebar: false},
		{ID: plugin.TagTableText, Name: "表格文本", Color: "gray", Builtin: true, Sidebar: false},
		{ID: plugin.TagIPv6, Name: "IPv6 地址", Color: "gray", Builtin: true, Sidebar: false},
		{ID: plugin.TagDate, Name: "日期", Color: "gray", Builtin: true, Sidebar: false},
		{ID: plugin.TagColor, Name: "颜色", Color: "gray", Builtin: true},
		{ID: plugin.TagVersion, Name: "版本号", Color: "gray", Builtin: true},
		{ID: plugin.TagUUID, Name: "UUID", Color: "gray", Builtin: true},
		{ID: plugin.TagIPv4, Name: "IPv4 地址", Color: "gray", Builtin: true},
		{ID: plugin.TagPath, Name: "文件路径", Color: "gray", Builtin: true},
	}
}

func (d *View) projectTags(ids []string) {
	sidebar := func(id string, fallback bool) bool {
		if saved, ok := d.Settings.View().Config.Desktop.TagSidebar[form.TagKey(id)]; ok {
			return saved
		}
		return fallback
	}
	builtins := BuiltinTags()
	for i := range builtins {
		if saved := d.Settings.View().Config.Desktop.TagColors[form.TagKey(builtins[i].ID)]; saved != "" {
			builtins[i].Color = desktopkit.TagColor(saved)
		}

		builtins[i].Sidebar = sidebar(builtins[i].ID, builtins[i].Sidebar)
	}
	d.Tags = builtins
	for _, id := range ids {
		if d.TagByID(id) == nil {
			color := desktopkit.TagColor("gray")

			if saved := d.Settings.View().Config.Desktop.TagColors[form.TagKey(id)]; saved != "" {
				color = desktopkit.TagColor(saved)
			}

			d.Tags = append(d.Tags, Tag{ID: id, Name: id, Color: color, Sidebar: sidebar(id, true)})
		}
	}
}

func (d *View) TagByID(id string) *Tag {
	for i := range d.Tags {
		if d.Tags[i].ID == id {
			return &d.Tags[i]
		}
	}
	return nil
}

func (d *View) TagLabel(id string) string {
	if t := d.TagByID(id); t != nil {
		if t.Builtin {
			return d.Tr(t.Name)
		}
		return t.Name
	}
	return id
}

func (d *View) TagColor(id string) desktopkit.TagColor {
	if t := d.TagByID(id); t != nil {
		return t.Color
	}
	return "gray"
}

func (d *View) SetTagSidebar(id string, visible bool) {
	if tag := d.TagByID(id); tag != nil {
		tag.Sidebar = visible
	}
}
func (d *View) RefreshTagColor(id string) {
	if tag := d.TagByID(id); tag != nil {
		tag.Color = desktopkit.TagColor(d.Settings.View().Config.Desktop.TagColors[form.TagKey(id)])
	}
}
