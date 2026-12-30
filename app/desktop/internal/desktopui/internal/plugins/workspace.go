package plugins

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/frame"
)

func (d *Page) Workspace(k desktopkit.Kit, layout frame.Layout) frame.Workspace {
	p := &d.state
	readTitle := func() string {
		d.revision.Signal().Get()
		switch {
		case p.id != "":
			if entry, ok := builtinPluginByID(p.id); ok {
				return d.tr(entry.name)
			}
			if ext, ok := d.market.Find(p.id); ok {
				title, _ := d.pluginDisplay(ext)
				return title
			}
			return d.tr("插件")
		case p.view == "order":
			return d.tr("执行顺序")
		case p.view == "advanced":
			return d.tr("高级设置")
		default:
			return d.tr("插件市场")
		}
	}
	title := ui.Untrack(readTitle)
	return frame.Workspace{
		MinimumWidth: func() float32 {
			d.revision.Signal().Get()
			if p.showingMarketplace() {
				return marketGrid.Width(2) + 2*desktopkit.WorkspaceInset
			}
			return 0
		},
		Props: desktopkit.SplitViewProps{
			Toolbar:   func() { d.pluginsToolbarActions(k, layout) },
			ReadTitle: readTitle,
			ReadToolbarLoading: func() bool {
				d.revision.Signal().Get()
				return d.showMarketplaceToolbarLoading()
			},
			DetailOpen: func() bool {
				d.revision.Signal().Get()
				return p.showingMarketplace() && p.marketDetailOpen
			},
			BackLabel: d.tr("返回列表"),
			OnDetailBack: func() {
				p.marketDetailOpen = false
				d.host.Publish()
			},
			Sidebar: func() {
				k.SidebarNav(&d.nav, desktopkit.SidebarNavProps{
					Label: d.tr("插件"),
					ReadSections: func() []desktopkit.SidebarNavSection {
						return d.pluginSidebarSections()
					},
					ReadCount: d.pluginSidebarCount,
					RenderLeading: func(item desktopkit.SidebarNavItem) bool {
						return d.renderPluginSidebarLeading(k, item)
					},
					OnEvent: func() {
						if !d.nav.Changed() {
							return
						}
						defer d.host.Publish()
						switch d.nav.Value {
						case "marketplace", "order", "advanced":
							d.selectView("", d.nav.Value)
						default:
							d.selectView(d.nav.Value, "")
						}
						d.host.CollapseSidebar()
					},
				}).Key("plugins-nav").Style(style.Grow(1))
			},
		},
		Body: func() {
			k.Pane(desktopkit.PaneProps{Kind: desktopkit.PaneMain, Label: title}, func() {
				d.pluginManualInstallDialog(k)
				d.pluginConfirmDialogs(k)
				ui.DynamicOn(func() [2]string {
					d.revision.Signal().Get()
					return [2]string{p.id, p.view}
				}, func(route [2]string) {
					if p.showingMarketplace() {
						d.marketplaceWorkspace(k)
						return
					}
					k.SettingsContent(desktopkit.SettingsContentProps{FullWidth: true, Label: ui.Untrack(readTitle)}, func() {
						d.pluginSettingsContent(k, route[0], route[1])
					})
				})
			})
		},
	}
}

func (d *Page) pluginSidebarCount(id string) string {
	d.revision.Signal().Get()
	if id != "marketplace" || d.market.Updates(nil) > 0 || len(d.market.Catalog.Plugins) == 0 {
		return ""
	}
	return strconv.Itoa(len(d.market.Catalog.Plugins))
}

func (d *Page) renderPluginSidebarLeading(k desktopkit.Kit, item desktopkit.SidebarNavItem) bool {
	tone, hasImg := strings.CutSuffix(item.LeadingKey, ":img")
	var img ui.ImageSource
	if hasImg {
		if ext, ok := d.market.Find(item.ID); ok {
			cat, _ := d.installedPluginCatalog(ext)
			img = d.installedPluginImage(ext, cat)
		}
	}
	pluginSidebarIcon(k, item.Icon, tone, img, item.Muted)
	return true
}

func (d *Page) pluginSidebarSections() []desktopkit.SidebarNavSection {
	d.revision.Signal().Get()

	marketItem := desktopkit.SidebarNavItem{
		ID:    "marketplace",
		Label: d.tr("插件市场"),
		Icon:  desktopkit.IconGlobe,
	}
	if n := d.market.Updates(nil); n > 0 {
		marketItem.Badge = fmt.Sprintf(d.tr("%d 更新"), n)
		marketItem.BadgeTone = desktopkit.StatusInfo
	}

	sections := []desktopkit.SidebarNavSection{
		{
			ID:    "plugins-market",
			Icon:  desktopkit.IconGlobe,
			Items: []desktopkit.SidebarNavItem{marketItem},
		},
	}

	cfg := d.policy.View().Config
	builtinItems := make([]desktopkit.SidebarNavItem, 0, len(builtinPluginEntries))
	for _, entry := range builtinPluginEntries {
		e := entry
		enabled := cfg.PluginEnabled(e.id)
		ind := desktopkit.StatusNeutral
		if enabled {
			ind = desktopkit.StatusPositive
		}
		builtinItems = append(builtinItems, desktopkit.SidebarNavItem{
			ID:         e.id,
			Label:      d.tr(e.name),
			Icon:       e.icon,
			Muted:      !enabled,
			Indicator:  &ind,
			LeadingKey: e.tone,
		})
	}
	builtinSection := desktopkit.SidebarNavSection{
		ID:    "plugins-builtin",
		Title: d.tr("内置插件"),
		Count: strconv.Itoa(len(builtinItems)),
		Icon:  desktopkit.IconPackage,
		Items: builtinItems,
	}

	extItems := make([]desktopkit.SidebarNavItem, 0, len(d.market.Installed))
	for _, ext := range d.market.Installed {
		item := ext
		cat, _ := d.installedPluginCatalog(item)
		displayName, _ := d.pluginDisplay(item)
		if item.ID != pluginImplementationID(item) && displayName != item.ID {
			displayName += " · " + item.ID
		}
		icon, tone := pluginPresentationIcon(cat.Category, item.Capabilities, item.Icon, cat.Icon)
		img := d.installedPluginImage(item, cat)
		ind := desktopkit.StatusNeutral
		switch {
		case d.marketplaceUpdateAvailable(item, cat):
			ind = desktopkit.StatusInfo
		case item.Configured:
			ind = desktopkit.StatusPositive
		}
		leadingKey := tone
		if img != nil {
			leadingKey += ":img"
		}
		extItems = append(extItems, desktopkit.SidebarNavItem{
			ID:         item.ID,
			Label:      displayName,
			Icon:       icon,
			Muted:      !item.Configured,
			Indicator:  &ind,
			LeadingKey: leadingKey,
		})
	}
	sections = append(sections,
		builtinSection,
		desktopkit.SidebarNavSection{
			ID:    "plugins-external",
			Title: d.tr("第三方插件"),
			Count: strconv.Itoa(len(extItems)),
			Icon:  desktopkit.IconPlugins,
			Items: extItems,
			Placeholder: &desktopkit.NavPlaceholder{
				Text: d.tr("尚未安装第三方插件，可在上方「插件市场」一键安装。"),
			},
		},
		desktopkit.SidebarNavSection{
			ID:        "plugins-manage",
			Title:     d.tr("管理"),
			Separator: true,
			Icon:      desktopkit.IconSettings,
			Items: []desktopkit.SidebarNavItem{
				{ID: "order", Label: d.tr("执行顺序"), Icon: desktopkit.IconList},
				{ID: "advanced", Label: d.tr("高级设置"), Icon: desktopkit.IconSettings},
			},
		},
	)

	return sections
}
