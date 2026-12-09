package desktopui

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/plugin"
)

type historyTag struct {
	id, name         string
	color            desktopkit.TagColor
	builtin, sidebar bool
}
type tagManagerState struct {
	filter, sort string
	colorPop     string
	selected     []string
}

func builtinTags() []historyTag {
	return []historyTag{
		{id: plugin.TagText, name: "文本", color: "blue", builtin: true, sidebar: true},
		{id: plugin.TagImage, name: "图片", color: "green", builtin: true, sidebar: true},
		{id: plugin.TagFiles, name: "文件", color: "orange", builtin: true, sidebar: true},
		{id: plugin.TagFolder, name: "文件夹", color: "gray", builtin: true, sidebar: false},
		{id: plugin.TagCode, name: "代码", color: "purple", builtin: true, sidebar: false},
		{id: plugin.TagLink, name: "链接", color: "blue", builtin: true, sidebar: false},
		{id: plugin.TagEmail, name: "邮箱地址", color: "gray", builtin: true, sidebar: false},
		{id: plugin.TagJSON, name: "JSON", color: "gray", builtin: true, sidebar: false},
		{id: plugin.TagTableText, name: "表格文本", color: "gray", builtin: true, sidebar: false},
		{id: plugin.TagIPv6, name: "IPv6 地址", color: "gray", builtin: true, sidebar: false},
		{id: plugin.TagDate, name: "日期", color: "gray", builtin: true, sidebar: false},
		{id: plugin.TagColor, name: "颜色", color: "gray", builtin: true},
		{id: plugin.TagVersion, name: "版本号", color: "gray", builtin: true},
		{id: plugin.TagUUID, name: "UUID", color: "gray", builtin: true},
		{id: plugin.TagIPv4, name: "IPv4 地址", color: "gray", builtin: true},
		{id: plugin.TagPath, name: "文件路径", color: "gray", builtin: true},
	}
}
func (d *viewState) projectTags(ids []string) {
	visibility := make(map[string]bool, len(d.tags))
	for _, tag := range d.tags {
		visibility[tag.id] = tag.sidebar
	}
	sidebar := func(id string, fallback bool) bool {
		if saved, ok := d.live.config.Config.Desktop.TagSidebar[tagColorKey(id)]; ok {
			return saved
		}
		return fallback
	}
	builtins := builtinTags()
	for i := range builtins {
		if saved := d.live.config.Config.Desktop.TagColors[tagColorKey(builtins[i].id)]; saved != "" {
			builtins[i].color = desktopkit.TagColor(saved)
		}

		builtins[i].sidebar = sidebar(builtins[i].id, builtins[i].sidebar)
	}
	d.tags = builtins
	for _, id := range ids {
		if d.tagByID(id) == nil {
			color := desktopkit.TagColor("gray")

			if saved := d.live.config.Config.Desktop.TagColors[tagColorKey(id)]; saved != "" {
				color = desktopkit.TagColor(saved)
			}

			d.tags = append(d.tags, historyTag{id: id, name: id, color: color, sidebar: sidebar(id, true)})
		}
	}
}
func (d *viewState) tagByID(id string) *historyTag {
	for i := range d.tags {
		if d.tags[i].id == id {
			return &d.tags[i]
		}
	}
	return nil
}
func (d *viewState) tagLabel(id string) string {
	if t := d.tagByID(id); t != nil {
		if t.builtin {
			return d.tr(t.name)
		}
		return t.name
	}
	return id
}
func (d *viewState) tagColor(id string) desktopkit.TagColor {
	if t := d.tagByID(id); t != nil {
		return t.color
	}
	return "gray"
}
func (d *viewState) entryHasTag(e entry, id string) bool {
	return slices.Contains(e.tags, id)
}
func (d *viewState) tagCount(id string) int {
	if n, ok := d.live.countFor(tagHistoryQuery(id)); ok {
		return int(n)
	}

	n := 0
	for _, e := range d.entries {
		if d.entryHasTag(e, id) {
			n++
		}
	}
	return n
}
func (d *viewState) tagMenu(ids []string) []desktopkit.MenuEntry {
	var out []desktopkit.MenuEntry
	var single *historyTag
	if len(ids) == 1 {
		single = d.tagByID(ids[0])
	}

	if single != nil {
		out = append(out, desktopkit.MenuEntry{ID: "show", Label: d.tr("显示条目"), Icon: desktopkit.IconSearch}, desktopkit.MenuSeparator("colors"))
		for _, v := range [][2]string{{"orange", "橙色"}, {"blue", "蓝色"}, {"green", "绿色"}, {"purple", "紫色"}, {"gray", "灰色"}} {
			out = append(out, desktopkit.MenuEntry{ID: "color:" + v[0], Label: d.tr(v[1]), Swatch: desktopkit.TagColor(v[0]), Checked: single.color == desktopkit.TagColor(v[0]), Disabled: d.live.showBusy()})
		}
	}

	return out
}

func (d *viewState) tagAction(action string, ids []string) {
	if len(ids) != 1 {
		return
	}
	switch {
	case action == "show":
		d.tag = ids[0]
		d.nav.Value = "all"
		d.tagsOpen = false
	case strings.HasPrefix(action, "color:"):
		d.setTagColor(ids[0], desktopkit.TagColor(strings.TrimPrefix(action, "color:")))
	}
}

var tagColorPalette = [][2]string{{"blue", "蓝色"}, {"purple", "紫色"}, {"green", "绿色"}, {"orange", "橙色"}, {"gray", "灰色"}}

func (d *viewState) tagSheet(c *ui.Context, k desktopkit.Kit) {
	m := &d.tagManager
	foot := func() {
		sidebar, unused := 0, 0
		for _, tag := range d.tags {
			if tag.sidebar {
				sidebar++
			}
			if !tag.builtin && d.tagCount(tag.id) == 0 {
				unused++
			}
		}
		k.Text(c.Key("summary"), fmt.Sprintf(d.tr("%d 个标签 · %d 个在侧边栏 · %d 个未使用"), len(d.tags), sidebar, unused), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).MinWidth(0)
	}

	if k.Sheet(c, desktopkit.SheetProps{
		Variant: desktopkit.SheetTask,
		Open:    &d.tagsOpen,
		Title:   d.tr("管理标签"),
		Footer:  foot,
		Done:    d.tr("完成"),
		OnClosed: func() {
			m.selected = nil
			m.colorPop = ""
		},
	}, func() {
		palette := tagColorPalette
		shown := slices.Clone(d.tags)
		filter := strings.ToLower(strings.TrimSpace(m.filter))
		if filter != "" {
			shown = slices.DeleteFunc(shown, func(tag historyTag) bool {
				return !strings.Contains(strings.ToLower(d.tagLabel(tag.id)), filter)
			})
		}
		var custom, builtin []historyTag
		for _, tag := range shown {
			if tag.builtin {
				builtin = append(builtin, tag)
			} else {
				custom = append(custom, tag)
			}
		}
		slices.SortStableFunc(custom, func(a, b historyTag) int {
			switch m.sort {
			case "mostUsed":
				if n := d.tagCount(b.id) - d.tagCount(a.id); n != 0 {
					return n
				}
			case "newest":
				return slices.IndexFunc(d.tags, func(t historyTag) bool { return t.id == b.id }) - slices.IndexFunc(d.tags, func(t historyTag) bool { return t.id == a.id })
			}
			return strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name))
		})
		ui.Column(c.Key("tag-manager-body")).Gap(12).Children(func() {
			// Controls row: search and sort.
			ui.Row(c.Key("controls")).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
				k.SearchField(c.Key("filter"), desktopkit.SearchFieldProps{
					Label:       d.tr("筛选标签"),
					Value:       &m.filter,
					Placeholder: fmt.Sprintf(d.tr("在 %d 个标签中筛选"), len(d.tags)),
				}).Element.Grow(1).MinWidth(120)
				k.Select(c.Key("sort"), desktopkit.SelectProps{
					Label: d.tr("标签排序"),
					Value: &m.sort,
					Items: []desktopkit.SelectItem{
						{Value: "mostUsed", Label: d.tr("最常用")},
						{Value: "name", Label: d.tr("名称")},
						{Value: "newest", Label: d.tr("最新")},
					},
				}).Element.Shrink(0)
			})

			// Grouped tag list with inline quick actions and right-click context menu.
			list := k.Scroll(c.Key("tag-list")).Height(360).MinHeight(120).Gap(14).
				Padding(0, 12, 0, 0).Role(ui.RoleList).Label(d.tr("标签"))
			list.Children(func() {
				if len(custom) == 0 && len(builtin) == 0 {
					ui.Row(c.Key("empty")).Height(120).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
						k.Text(c, d.tr("没有匹配的标签"), desktopkit.TextProps{Tone: desktopkit.ToneSecondary})
					})
					return
				}

				renderRow := func(t historyTag) {
					id := t.id
					count := d.tagCount(id)
					isSelected := slices.Contains(m.selected, id)
					menuIDs := []string{id}
					if isSelected && len(m.selected) > 1 {
						menuIDs = slices.Clone(m.selected)
					}
					row := ui.Row(c.Key("row-"+id)).Height(40).Padding(0, 10).Radius(9).Gap(8).
						AlignItems(ui.Center).Shrink(0).Role(ui.RoleListItem).Label("#" + d.tagLabel(id))
					row.AccessSelected(isSelected)
					hovered := row.Hovered()
					if isSelected {
						if k.Dark {
							row.Background(k.Color("accent-500").Alpha(.18))
						} else {
							row.Background(k.Color("accent-500").Alpha(.10))
						}
					} else if hovered {
						if k.Dark {
							row.Background(k.Color("text-primary").Alpha(.05))
						} else {
							row.Background(k.Color("background-secondary-hover"))
						}
					}
					k.AttachContextMenu(row, func() []desktopkit.MenuEntry { return d.tagMenu(menuIDs) }, func(action string) {
						d.tagAction(action, menuIDs)
					})
					row.Children(func() {
						busy := d.live.busy
						showBusy := d.live.showBusy()
						sw := ui.ButtonBase(c.Key("swatch")).Label(d.tr("修改颜色")+" #"+d.tagLabel(id)).Disabled(showBusy).
							Size(22, 22).Radius(11).Justify(ui.Center).AlignItems(ui.Center).Shrink(0)
						if sw.Hovered() || m.colorPop == id {
							sw.Border(1.5, k.Color("border-button-hover"))
						}
						sw.Children(func() {
							ui.Box(c).Size(9, 9).Radius(4.5).Background(k.SwatchColor(t.color))
						})
						if sw.Clicked() && !busy {
							if m.colorPop == id {
								m.colorPop = ""
							} else {
								m.colorPop = id
							}
						}
						if m.colorPop == id {
							ui.Row(c.Key("color-pop")).Gap(2).Padding(2, 4).Radius(999).AlignItems(ui.Center).Shrink(0).
								Background(k.Color("background-primary-default")).
								Border(1, k.Color("separator-border")).Children(func() {
								for _, v := range palette {
									col := desktopkit.TagColor(v[0])
									cb := ui.ButtonBase(c.Key("cp-"+v[0])).Label(d.tr(v[1])).Disabled(showBusy).Size(20, 20).Radius(10).
										Justify(ui.Center).AlignItems(ui.Center)
									if t.color == col {
										cb.Border(1.5, k.Color("text-primary"))
									}
									cb.Children(func() {
										ui.Box(c).Size(9, 9).Radius(4.5).Background(k.SwatchColor(col))
									})
									if cb.Clicked() && !busy {
										d.setTagColor(id, col)
										m.colorPop = ""
									}
								}
							})
						}

						ui.Row(c.Key("name-col")).Gap(6).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
							k.Text(c.Key("name"), "#"+d.tagLabel(id), desktopkit.TextProps{Emphasized: !t.builtin, Truncate: true}).MinWidth(0)
							badge := ""
							if t.builtin {
								badge = "内置"
							} else if count == 0 {
								badge = "未使用"
							}
							if badge != "" {
								ui.Row(c.Key("badge")).Height(18).Padding(0, 6).Radius(5).
									Justify(ui.Center).AlignItems(ui.Center).Shrink(0).
									Background(k.Color("background-tertiary-default")).Children(func() {
									k.Text(c, d.tr(badge), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary})
								})
							}
						})

						// Inline quick actions revealed on hover or selection.
						if m.colorPop != id && (hovered || isSelected) {
							ui.Row(c.Key("inline-acts")).Gap(2).AlignItems(ui.Center).Shrink(0).Children(func() {
								label := d.tr("显示条目")
								button := ui.ButtonBase(c.Key("act-show")).Label(label).Tooltip(label).
									Size(24, 24).Radius(6).Justify(ui.Center).AlignItems(ui.Center)
								iconColor := k.Color("foreground-icon-secondary")
								if button.Hovered() {
									button.Background(k.Color("background-secondary-hover"))
									iconColor = k.Color("foreground-icon-primary")
								}
								button.Children(func() { k.Icon(c, desktopkit.IconSearch, 14).TextColor(iconColor).AccessHidden(true) })
								if button.Clicked() {
									d.tagAction("show", []string{id})
								}
							})
						}

						// Entry count + sidebar toggle switch.
						k.Text(c.Key("count"), fmt.Sprintf(d.tr("%d 项"), count), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Shrink(0)
						if tag := d.tagByID(id); tag != nil {
							visible := tag.sidebar
							k.Switch(c.Key("sb"), &visible, desktopkit.SwitchProps{Label: d.tr("在侧边栏显示 #") + d.tagLabel(tag.id), Disabled: d.live.showBusy()})
							if visible != tag.sidebar && (!d.live.busy) {
								d.setTagSidebar(id, visible)
							}
						}
					})

					if row.Clicked() {
						m.colorPop = ""
						if c.Modifiers()&(ui.Cmd|ui.Ctrl) != 0 {
							if isSelected {
								m.selected = slices.DeleteFunc(m.selected, func(s string) bool { return s == id })
							} else {
								m.selected = append(m.selected, id)
							}
						} else {
							m.selected = []string{id}
						}
					}
				}

				if len(custom) > 0 {
					ui.Column(c.Key("sec-custom")).Gap(2).Shrink(0).Children(func() {
						ui.Row(c.Key("head-custom")).Padding(0, 10, 4, 10).AlignItems(ui.Center).Children(func() {
							k.Text(c, fmt.Sprintf("%s · %d", d.tr("我的标签"), len(custom)), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Emphasized: true}).Grow(1)
							k.Text(c, d.tr("点击色点改色 · 悬停或右键编辑"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneTertiary})
						})
						for _, t := range custom {
							renderRow(t)
						}
					})
				}

				if len(builtin) > 0 {
					ui.Column(c.Key("sec-builtin")).Gap(2).Shrink(0).Children(func() {
						ui.Row(c.Key("head-builtin")).Padding(0, 10, 4, 10).AlignItems(ui.Center).Children(func() {
							k.Text(c, fmt.Sprintf("%s · %d", d.tr("系统类型"), len(builtin)), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Emphasized: true}).Grow(1)
							k.Text(c, d.tr("自动分类 · 可按需固定到侧边栏"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneTertiary})
						})
						for _, t := range builtin {
							renderRow(t)
						}
					})
				}
			})
		})
	}) {
		d.tagsOpen = false
	}
}

// Hash IDs so the presentation-only configuration never contains user tag names.
func tagColorKey(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:])
}

func (d *viewState) setTagSidebar(id string, visible bool) {
	cfg := d.live.config.Config
	cfg.Desktop.TagSidebar = maps.Clone(cfg.Desktop.TagSidebar)
	if cfg.Desktop.TagSidebar == nil {
		cfg.Desktop.TagSidebar = map[string]bool{}
	}
	cfg.Desktop.TagSidebar[tagColorKey(id)] = visible
	d.saveLiveConfigThen(cfg, func() {
		if tag := d.tagByID(id); tag != nil {
			tag.sidebar = visible
		}
	})
}

func (d *viewState) setTagColor(id string, color desktopkit.TagColor) {
	tag := d.tagByID(id)
	if tag == nil || d.live.busy {
		return
	}

	cfg := d.live.config.Config
	cfg.Desktop.TagColors = maps.Clone(cfg.Desktop.TagColors)
	if cfg.Desktop.TagColors == nil {
		cfg.Desktop.TagColors = map[string]string{}
	}
	cfg.Desktop.TagColors[tagColorKey(id)] = string(color)
	d.saveLiveConfigThen(cfg, func() {
		if tag := d.tagByID(id); tag != nil {
			tag.color = desktopkit.TagColor(d.live.config.Config.Desktop.TagColors[tagColorKey(id)])
		}
	})
}
