package desktopui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/desktopkeys"
)

func (d *viewState) pluginUpdateCount() int {
	if len(d.live.marketplace.Plugins) == 0 {
		return 0
	}
	count := 0
	for _, entry := range d.live.marketplace.Plugins {
		if inst, ok := d.installedExternalPlugin(entry.ID); ok && d.marketplaceUpdateAvailable(inst, entry) {
			count++
		}
	}
	return count
}

func (d *viewState) settingsHasWarning() bool {
	if d.shortcuts.status == "denied" || d.notifications.status == "denied" || d.storage.message != "" {
		return true
	}
	if d.hasGlobalShortcutConflicts() {
		return true
	}
	if d.diagnostics.loaded && (d.diagnostics.levels.Local.Expires != nil || d.diagnostics.levels.Remote.Expires != nil) {
		return true
	}
	return false
}

func (d *viewState) settingsIndicatorTone() *desktopkit.StatusTone {
	if d.hasGlobalShortcutConflicts() {
		crit := desktopkit.StatusCritical
		return &crit
	}
	if d.settingsHasWarning() {
		warn := desktopkit.StatusWarning
		return &warn
	}
	return nil
}

func (d *viewState) devicesUpdateIndicatorTone() *desktopkit.StatusTone {
	hasLocalUpdate := false
	for _, dev := range d.devices {
		if dev.syncCompatibility == nil {
			continue
		}
		switch dev.syncCompatibility.Status {
		case engineapi.SyncCompatibilityUpdatePeer:
			warn := desktopkit.StatusWarning
			return &warn
		case engineapi.SyncCompatibilityUpdateLocal:
			hasLocalUpdate = true
		}
	}
	if hasLocalUpdate {
		info := desktopkit.StatusInfo
		return &info
	}
	return nil
}

func (d *viewState) switchWorkspace(target string) {
	if target == "audit" && d.audit == nil {
		return
	}
	prevPage := d.page
	if prevPage == "" {
		prevPage = "history"
	}
	if target == "settings" && d.page != "settings" && d.page != "" {
		d.prevWorkspace = d.page
	}
	d.notice = ""
	d.shortcutEditor = shortcutEditor{}
	d.renaming = false
	d.deviceDetailOpen = false
	if prevPage != target {
		switch prevPage {
		case "history":
			d.dockPickerOpen = false
			d.historySendMenu = false
			d.historyActionsMenu = false
			d.quickLook = false

			d.live.releaseSelectedOriginal(d)

		case "devices":
			d.clearPairingQR()
		case "plugins":
			d.pluginSettings.form = nil
			d.pluginSettings.channelPair = weTypePairing{}
			d.toasts.Dismiss(toastIDPluginUnsaved)
		}
	}
	if d.deviceTask != "" && target != "devices" {
		d.setDeviceTask("")
	}
	switch target {
	case "history":
		d.setWorkspace("history")
	case "devices":
		if len(d.pending) > 0 && d.page != "devices" {
			d.openPendingDevice("")
		} else {
			d.setWorkspace("devices")
		}
	case "plugins":
		d.openPluginSettings("")
	case "audit":
		d.setWorkspace("audit")
		d.refreshAudit(true)
	case "settings":
		d.setWorkspace("settings")
		if d.settings.Value == "" || d.settings.Value == "plugins" {
			d.settings.Value = "general"
		}
	}
}

func (d *viewState) returnToHistory() {
	d.switchWorkspace("history")
	if d.compact {
		d.sidebarHidden = true
	}
}

func (d *viewState) returnFromSettings() {
	target := d.prevWorkspace
	if target == "" || target == "settings" {
		target = "history"
	}
	d.switchWorkspace(target)
	if d.compact {
		d.sidebarHidden = true
	}
}

func (d *viewState) workspaceSidebarBadge() *desktopkit.StatusTone {
	// Only aggregate status badges onto the top-bar sidebar toggle when the
	// docked ActivityRail itself is hidden (ultra-narrow < 540 DIP).
	if !d.ultraNarrow {
		return nil
	}
	if len(d.pending) > 0 {
		crit := desktopkit.StatusCritical
		return &crit
	}
	if tone := d.devicesUpdateIndicatorTone(); tone != nil {
		return tone
	}
	if tone := d.settingsIndicatorTone(); tone != nil {
		return tone
	}
	if d.pluginUpdateCount() > 0 {
		info := desktopkit.StatusInfo
		return &info
	}
	return nil
}

func (d *viewState) activityRailItems() ([]desktopkit.ActivityRailItem, []desktopkit.ActivityRailItem) {
	overrides := d.live.config.Config.Desktop.Shortcuts

	historyItem := desktopkit.ActivityRailItem{
		ID:     "history",
		Label:  d.tr("历史"),
		Icon:   desktopkit.IconHistory,
		Active: d.page == "" || d.page == "history",
	}

	devicesItem := desktopkit.ActivityRailItem{
		ID:     "devices",
		Label:  d.tr("设备"),
		Icon:   desktopkit.IconDevices,
		Active: d.page == "devices",
	}
	if n := len(d.pending); n > 0 {
		devicesItem.Badge = fmt.Sprint(n)
		devicesItem.BadgeTone = desktopkit.StatusCritical
	} else if tone := d.devicesUpdateIndicatorTone(); tone != nil {
		devicesItem.Indicator = tone
	}

	pluginsItem := desktopkit.ActivityRailItem{
		ID:     "plugins",
		Label:  d.tr("插件"),
		Icon:   desktopkit.IconPlugins,
		Active: d.page == "plugins",
	}
	if n := d.pluginUpdateCount(); n > 0 {
		pluginsItem.Badge = fmt.Sprint(n)
		pluginsItem.BadgeTone = desktopkit.StatusInfo
	}

	main := []desktopkit.ActivityRailItem{historyItem, devicesItem, pluginsItem}
	if d.audit != nil {
		auditItem := desktopkit.ActivityRailItem{
			ID:     "audit",
			Label:  d.tr("审计日志"),
			Icon:   desktopkit.IconShield,
			Active: d.page == "audit",
		}
		if d.audit.availability.Degraded {
			warn := desktopkit.StatusWarning
			auditItem.Indicator = &warn
		}

		main = append(main, auditItem)
	}
	settingsItem := desktopkit.ActivityRailItem{
		ID:           "settings",
		Label:        d.tr("设置"),
		Icon:         desktopkit.IconGear,
		ShortcutHint: shortcutHint(overrides, desktopkeys.Settings),
		Active:       d.page == "settings",
	}
	if tone := d.settingsIndicatorTone(); tone != nil {
		settingsItem.Indicator = tone
	}

	return main, []desktopkit.ActivityRailItem{settingsItem}
}

func (d *viewState) renderActivityRail(k desktopkit.Kit, compactStrip bool, position *ui.Animated) {
	k.ActivityRail(desktopkit.ActivityRailProps{
		Label: d.tr("工作区"),
		ReadItems: func() ([]desktopkit.ActivityRailItem, []desktopkit.ActivityRailItem) {
			d.viewRevision().Get()
			return d.activityRailItems()
		},
		CompactStrip: compactStrip, Position: position,
		OnSelect: func(clicked string) {
			defer d.publishView()
			if clicked == "settings" && d.page == "settings" {
				d.returnFromSettings()
				return
			}
			curPage := d.page
			if curPage == "" {
				curPage = "history"
			}
			if clicked == curPage && !compactStrip {
				// Clicking the active workspace icon toggles its contextual sidebar.
				d.sidebarHidden = !d.sidebarHidden
				return
			}
			d.switchWorkspace(clicked)
			if compactStrip {
				d.sidebarHidden = true
			}
		},
	})
}

func (d *viewState) ultraNarrowRailHeader(k desktopkit.Kit) func() {
	if !d.ultraNarrow {
		return nil
	}
	return func() {
		d.renderActivityRail(k, true, nil)
	}
}

func (d *viewState) pluginsWorkspace(k desktopkit.Kit) workspaceView {
	p := &d.pluginSettings
	if p.id == "" && p.view == "" {
		p.view = "marketplace"
	}

	var toolbar func()
	var detailOpen func() bool

	if p.showingMarketplace() {
		detailOpen = func() bool { d.viewRevision().Get(); return p.marketDetailOpen }
	} else {
		d.leaveMarketplace()
		d.ensureMarketplaceLoaded(false)
	}
	readTitle := func() string {
		d.viewRevision().Get()
		switch {
		case p.id != "":
			if entry, ok := builtinPluginByID(p.id); ok {
				return d.tr(entry.name)
			}
			if ext, ok := d.installedExternalPlugin(p.id); ok {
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
	toolbar = func() {
		d.pluginsToolbarActions(k)
	}

	switch {
	case p.id != "":
		d.pluginsNav.Value = p.id
	case p.view == "order":
		d.pluginsNav.Value = "order"
	case p.view == "advanced":
		d.pluginsNav.Value = "advanced"
	default:
		d.pluginsNav.Value = "marketplace"
	}

	title := ui.Untrack(readTitle)
	return workspaceView{
		props: desktopkit.SplitViewProps{
			Toolbar:   toolbar,
			ReadTitle: readTitle,
			ReadToolbarLoading: func() bool {
				d.viewRevision().Get()
				return d.live.showMarketplaceToolbarLoading()
			},
			DetailOpen: detailOpen,
			BackLabel:  d.tr("返回列表"),
			OnDetailBack: func() {
				p.marketDetailOpen = false
				d.publishView()
			},
			Sidebar: func() {
				k.SidebarNav(&d.pluginsNav, desktopkit.SidebarNavProps{
					Label: d.tr("插件"),
					ReadSections: func() []desktopkit.SidebarNavSection {
						return d.pluginSidebarSections()
					},
					ReadCount: d.pluginSidebarCount,
					RenderLeading: func(item desktopkit.SidebarNavItem) bool {
						return d.renderPluginSidebarLeading(k, item)
					},
					OnEvent: func() {
						if !d.pluginsNav.Changed() {
							return
						}
						defer d.publishView()
						p.form = nil
						d.toasts.Dismiss(toastIDPluginUnsaved)
						p.channelPair = weTypePairing{}
						p.detailTechOpen = false
						p.createInstanceOpen = false
						p.instanceName = ""
						p.marketDetailOpen = false
						switch d.pluginsNav.Value {
						case "marketplace":
							p.id = ""
							p.view = "marketplace"
							d.enterMarketplace()

						case "order":
							p.id = ""
							p.view = "order"
							d.leaveMarketplace()
						case "advanced":
							p.id = ""
							p.view = "advanced"
							d.leaveMarketplace()
						default:
							p.id = d.pluginsNav.Value
							p.view = ""
							d.leaveMarketplace()
						}
						if d.compact {
							d.sidebarHidden = true
						}
					},
				}).Key("plugins-nav").Style(style.Grow(1))
			},
		},
		body: func() {
			k.Pane(desktopkit.PaneProps{Kind: desktopkit.PaneMain, Label: title}, func() {
				if p.showingMarketplace() {
					d.pluginsMarketplaceWorkspace(k)
					return
				}
				k.SettingsContent(desktopkit.SettingsContentProps{FullWidth: true, Label: title}, func() {
					d.builtinPluginsContent(k)
				})
			})
		},
	}
}

func (d *viewState) pluginSidebarCount(id string) string {
	d.viewRevision().Get()
	if id != "marketplace" || d.pluginUpdateCount() > 0 || len(d.live.marketplace.Plugins) == 0 {
		return ""
	}
	return strconv.Itoa(len(d.live.marketplace.Plugins))
}

func (d *viewState) renderPluginSidebarLeading(k desktopkit.Kit, item desktopkit.SidebarNavItem) bool {
	tone, hasImg := strings.CutSuffix(item.LeadingKey, ":img")
	var img ui.ImageSource
	if hasImg {
		if ext, ok := d.installedExternalPlugin(item.ID); ok {
			cat, _ := d.installedPluginCatalog(ext)
			img = d.installedPluginImage(ext, cat)
		}
	}
	pluginSidebarIcon(k, item.Icon, tone, img, item.Muted)
	return true
}

func (d *viewState) pluginSidebarSections() []desktopkit.SidebarNavSection {
	d.viewRevision().Get()

	marketItem := desktopkit.SidebarNavItem{
		ID:    "marketplace",
		Label: d.tr("插件市场"),
		Icon:  desktopkit.IconGlobe,
	}
	if n := d.pluginUpdateCount(); n > 0 {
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

	cfg := d.live.config.Config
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

	extItems := make([]desktopkit.SidebarNavItem, 0, len(d.live.externalPlugins))
	for _, ext := range d.live.externalPlugins {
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
