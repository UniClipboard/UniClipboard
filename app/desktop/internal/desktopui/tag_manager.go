package desktopui

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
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
	filter, sort *ui.Signal[string]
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
	if n, ok := d.live.history.ScopeCount("tag:" + id); ok {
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
		d.search.tags = []string{ids[0]}
		d.nav.Value = "all"
		d.tagsOpen = false
		d.live.wake()
	case strings.HasPrefix(action, "color:"):
		d.setTagColor(ids[0], desktopkit.TagColor(strings.TrimPrefix(action, "color:")))
		d.live.wake()
	}
	d.publishView()
}

var tagColorPalette = [][2]string{{"blue", "蓝色"}, {"purple", "紫色"}, {"green", "绿色"}, {"orange", "橙色"}, {"gray", "灰色"}}

func (d *viewState) tagSheet(k desktopkit.Kit) {
	m := &d.tagManager
	if m.filter == nil {
		m.filter = ui.NewSignal("")
		m.sort = ui.NewSignal("")
	}
	revision := d.viewRevision()
	open := ui.NewSignal(d.tagsOpen)
	ui.Watch(func() bool {
		revision.Get()
		return d.tagsOpen
	}, func(shown, _ bool) { open.Set(shown) })
	k.Sheet(desktopkit.SheetProps{
		Variant: desktopkit.SheetTask,
		Open:    open,
		Title:   d.tr("管理标签"),
		Done:    d.tr("完成"),
		Footer: func() {
			ui.DynamicOn(func() [3]int {
				revision.Get()
				total, sidebar, unused := len(d.tags), 0, 0
				for _, tag := range d.tags {
					if tag.sidebar {
						sidebar++
					}
					if !tag.builtin && d.tagCount(tag.id) == 0 {
						unused++
					}
				}
				return [3]int{total, sidebar, unused}
			}, func(counts [3]int) {
				k.Text(fmt.Sprintf(d.tr("%d 个标签 · %d 个在侧边栏 · %d 个未使用"), counts[0], counts[1], counts[2]),
					desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("summary").Style(style.MinWidth(0))
			})
		},
		OnClose: func() {
			d.tagsOpen = false
			d.publishView()
		},
		OnClosed: func() {
			m.selected = nil
			m.colorPop = ""
		},
	}, func() {
		ui.Column().Key("tag-manager-body").Style(style.Gap(12)).Children(func() {
			ui.Row().Key("controls").Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				k.SearchField(desktopkit.SearchFieldProps{
					Label: d.tr("筛选标签"), Value: m.filter,
					Placeholder: fmt.Sprintf(d.tr("在 %d 个标签中筛选"), len(d.tags)),
				}).Element.Key("filter").Style(style.Grow(1), style.MinWidth(120))
				k.Select(desktopkit.SelectProps{
					Label: d.tr("标签排序"), Value: m.sort,
					Items: []desktopkit.SelectItem{
						{Value: "mostUsed", Label: d.tr("最常用")},
						{Value: "name", Label: d.tr("名称")},
						{Value: "newest", Label: d.tr("最新")},
					},
				}).Key("sort").Style(style.NoShrink(true))
			})
			k.Scroll().Key("tag-list").Style(style.Height(360), style.MinHeight(120), style.Gap(14), style.Padding(0, 12, 0, 0)).
				Role(ui.RoleList).Label(d.tr("标签")).Children(func() {
				custom := ui.NewMemoFunc(func() []string { return d.tagSheetIDs(false) }, slices.Equal)
				builtin := ui.NewMemoFunc(func() []string { return d.tagSheetIDs(true) }, slices.Equal)
				ui.Show(func() bool { return len(custom.Get()) == 0 && len(builtin.Get()) == 0 }, func() {
					ui.Row().Key("empty").Style(style.Height(120), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
						k.Text(d.tr("没有匹配的标签"), desktopkit.TextProps{Tone: desktopkit.ToneSecondary})
					})
				})
				d.tagSheetGroup(k, "custom", d.tr("我的标签"), d.tr("点击色点改色 · 悬停或右键编辑"), custom.Get)
				d.tagSheetGroup(k, "builtin", d.tr("系统类型"), d.tr("自动分类 · 可按需固定到侧边栏"), builtin.Get)
			})
		})
	})
}

func (d *viewState) tagSheetIDs(builtin bool) []string {
	d.viewRevision().Get()
	m := &d.tagManager
	filter := strings.ToLower(strings.TrimSpace(m.filter.Get()))
	sort := m.sort.Get()
	type match struct {
		id, name     string
		index, count int
	}
	var matches []match
	for index, tag := range d.tags {
		label := strings.ToLower(d.tagLabel(tag.id))
		if tag.builtin != builtin || !strings.Contains(label, filter) {
			continue
		}
		record := match{id: tag.id, name: label, index: index}
		if !builtin && sort == "mostUsed" {
			record.count = d.tagCount(tag.id)
		}
		matches = append(matches, record)
	}
	if !builtin {
		slices.SortStableFunc(matches, func(a, b match) int {
			switch sort {
			case "mostUsed":
				if n := b.count - a.count; n != 0 {
					return n
				}
			case "newest":
				return b.index - a.index
			}
			return strings.Compare(a.name, b.name)
		})
	}
	ids := make([]string, 0, len(matches))
	for _, record := range matches {
		ids = append(ids, record.id)
	}
	return ids
}

func (d *viewState) tagSheetGroup(k desktopkit.Kit, key, title, hint string, ids func() []string) {
	ui.Show(func() bool { return len(ids()) > 0 }, func() {
		ui.Column().Key("sec-"+key).Style(style.Gap(2), style.NoShrink(true)).Children(func() {
			ui.Row().Key("head-"+key).Style(style.Padding(0, 10, 4, 10), style.Align(style.Center)).Children(func() {
				ui.DynamicOn(func() int { return len(ids()) }, func(count int) {
					k.Text(fmt.Sprintf("%s · %d", title, count), desktopkit.TextProps{
						Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Emphasized: true,
					}).Style(style.Grow(1))
				})
				k.Text(hint, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneTertiary})
			})
			ui.For(ids, func(id string) string { return id }, func(id string) {
				d.tagSheetRow(k, id)
			})
		})
	})
}

func (d *viewState) tagSheetRow(k desktopkit.Kit, id string) {
	c := ui.Current()
	m := &d.tagManager
	revision := d.viewRevision()
	tag := d.tagByID(id)
	if tag == nil {
		return
	}
	label := "#" + d.tagLabel(id)
	builtin := tag.builtin
	hovered := ui.NewSignal(false)
	selected := func() bool {
		revision.Get()
		return slices.Contains(m.selected, id)
	}
	showPalette := func() bool {
		revision.Get()
		return m.colorPop == id
	}
	showBusy := func() bool {
		revision.Get()
		return d.live.showBusy()
	}
	color := func() desktopkit.TagColor {
		revision.Get()
		return d.tagColor(id)
	}
	menuIDs := func() []string {
		if slices.Contains(m.selected, id) && len(m.selected) > 1 {
			return slices.Clone(m.selected)
		}
		return []string{id}
	}
	row := ui.Row().Key("row-"+id).Style(style.Height(40), style.Padding(0, 10), style.Radius(9), style.Gap(8), style.Align(style.Center), style.NoShrink(true)).
		Role(ui.RoleListItem).Label(label).AccessSelected(selected).OnHover(hovered.Set)
	row.Style(style.Background(func() style.Color {
		if selected() {
			if k.Dark {
				return k.Color("accent-500").Alpha(.18)
			}
			return k.Color("accent-500").Alpha(.10)
		}
		if hovered.Get() {
			if k.Dark {
				return k.Color("text-primary").Alpha(.05)
			}
			return k.Color("background-secondary-hover")
		}
		return style.Transparent
	}))
	k.AttachContextMenu(row, func() []desktopkit.MenuEntry { return d.tagMenu(menuIDs()) }, func(action string) {
		d.tagAction(action, menuIDs())
	})
	row.OnClick(func() {
		m.colorPop = ""
		if c.Modifiers()&(ui.Cmd|ui.Ctrl) == 0 {
			m.selected = []string{id}
		} else if slices.Contains(m.selected, id) {
			m.selected = slices.DeleteFunc(m.selected, func(tagID string) bool { return tagID == id })
		} else {
			m.selected = append(m.selected, id)
		}
		d.publishView()
	})
	row.Children(func() {
		sw := ui.ButtonBase().Key("swatch").Label(d.tr("修改颜色")+" "+label).Disabled(showBusy).
			Style(style.Width(22), style.Height(22), style.Radius(11), style.Justify(style.Center), style.Align(style.Center), style.NoShrink(true))
		edge := style.Of(style.BorderWidth(1.5), style.BorderColor(k.Color("border-button-hover")))
		sw.Style(style.Hover(edge), style.Dynamic(func() style.Attr {
			if showPalette() {
				return edge
			}
			return style.Of()
		})).Children(func() {
			ui.Box().Style(style.Width(9), style.Height(9), style.Radius(4.5), style.Background(func() style.Color { return k.SwatchColor(color()) }))
		}).OnClick(func() {
			if d.live.busy {
				return
			}
			if m.colorPop == id {
				m.colorPop = ""
			} else {
				m.colorPop = id
			}
			d.publishView()
		})
		ui.Show(showPalette, func() {
			d.tagSheetPalette(k, id, color, showBusy)
		})
		count := d.tagSheetName(k, id, label, builtin)
		d.tagSheetShowAction(k, id, func() bool { return !showPalette() && (hovered.Get() || selected()) })
		ui.DynamicOn(count.Get, func(count int) {
			k.Text(fmt.Sprintf(d.tr("%d 项"), count), desktopkit.TextProps{
				Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary,
			}).Key("count").Style(style.NoShrink(true))
		})
		d.tagSheetSidebarSwitch(k, id, showBusy)
	})
}

func (d *viewState) tagSheetSidebarSwitch(k desktopkit.Kit, id string, showBusy func() bool) {
	revision := d.viewRevision()
	visibilityKey := tagColorKey(id)
	inSidebar := func() bool {
		if saved, ok := d.live.config.Config.Desktop.TagSidebar[visibilityKey]; ok {
			return saved
		}
		if tag := d.tagByID(id); tag != nil {
			return tag.sidebar
		}
		return false
	}
	visible := ui.NewSignal(inSidebar())
	ui.Watch(func() bool {
		revision.Get()
		return inSidebar()
	}, func(on, _ bool) { visible.Set(on) })
	k.Switch(visible, desktopkit.SwitchProps{Label: d.tr("在侧边栏显示 #") + d.tagLabel(id)}).Key("sb").Disabled(showBusy).
		Style(style.Disabled(style.Opacity(.5))).OnChange(func() {
		if d.live.busy {
			if tag := d.tagByID(id); tag != nil {
				visible.Set(tag.sidebar)
			}
			return
		}
		d.setTagSidebar(id, visible.Peek())
		d.publishView()
	})
}

func (d *viewState) tagSheetShowAction(k desktopkit.Kit, id string, visible func() bool) {
	ui.Row().Key("inline-acts").Style(style.Width(24), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		ui.Show(visible, func() {
			action := d.tr("显示条目")
			buttonHover := ui.NewSignal(false)
			ui.ButtonBase().Key("act-show").Label(action).Tooltip(action).OnHover(buttonHover.Set).
				Style(style.Width(24), style.Height(24), style.Radius(6), style.Justify(style.Center), style.Align(style.Center),
					style.Hover(style.Background(k.Color("background-secondary-hover")))).
				Children(func() {
					k.Icon(desktopkit.IconSearch, 14).Style(style.TextColor(func() style.Color {
						if buttonHover.Get() {
							return k.Color("foreground-icon-primary")
						}
						return k.Color("foreground-icon-secondary")
					})).AccessHidden(true)
				}).OnClick(func() { d.tagAction("show", []string{id}) })
		})
	})
}

func (d *viewState) tagSheetName(k desktopkit.Kit, id, label string, builtin bool) *ui.Memo[int] {
	revision := d.viewRevision()
	count := ui.NewMemo(func() int {
		revision.Get()
		return d.tagCount(id)
	})
	ui.Row().Key("name-col").Style(style.Gap(6), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Children(func() {
		k.Text(label, desktopkit.TextProps{Emphasized: !builtin, Truncate: true}).Key("name").Style(style.MinWidth(0))
		ui.Show(func() bool { return builtin || count.Get() == 0 }, func() {
			badge := "未使用"
			if builtin {
				badge = "内置"
			}
			ui.Row().Key("badge").Style(style.Height(18), style.Padding(0, 6), style.Radius(5), style.Justify(style.Center), style.Align(style.Center),
				style.NoShrink(true), style.Background(k.Color("background-tertiary-default"))).Children(func() {
				k.Text(d.tr(badge), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary})
			})
		})
	})
	return count
}

func (d *viewState) tagSheetPalette(k desktopkit.Kit, id string, color func() desktopkit.TagColor, showBusy func() bool) {
	ui.Row().Key("color-pop").Style(style.Gap(2), style.Padding(2, 4), style.Radius(999), style.Align(style.Center), style.NoShrink(true),
		style.Background(k.Color("background-primary-default")), style.BorderWidth(1), style.BorderColor(k.Color("separator-border"))).Children(func() {
		for _, choice := range tagColorPalette {
			col := desktopkit.TagColor(choice[0])
			ui.ButtonBase().Key("cp-"+choice[0]).Label(d.tr(choice[1])).Disabled(showBusy).
				Style(style.Width(20), style.Height(20), style.Radius(10), style.Justify(style.Center), style.Align(style.Center),
					style.BorderWidth(func() float32 {
						if color() == col {
							return 1.5
						}
						return 0
					}), style.BorderColor(k.Color("text-primary"))).
				Children(func() {
					ui.Box().Style(style.Width(9), style.Height(9), style.Radius(4.5), style.Background(k.SwatchColor(col)))
				}).OnClick(func() {
				if !d.live.busy {
					d.setTagColor(id, col)
					d.tagManager.colorPop = ""
					d.publishView()
				}
			})
		}
	})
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
