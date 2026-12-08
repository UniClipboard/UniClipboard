package desktopui

import (
	"fmt"
	"strconv"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/internal/desktopkeys"
)

func (d *viewState) pluginUpdateCount() int {
	if d.live == nil || len(d.live.marketplace.Plugins) == 0 {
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
	if d.quickShortcutStatus != nil {
		if _, msg := d.quickShortcutStatus(); msg != "" {
			return true
		}
	}
	if d.diagnostics.loaded && (d.diagnostics.levels.Local.Expires != nil || d.diagnostics.levels.Remote.Expires != nil) {
		return true
	}
	return false
}

func (d *viewState) switchWorkspace(target string) {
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
			if d.live != nil {
				d.live.releaseSelectedOriginal(d)
			}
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
		d.page = "history"
	case "devices":
		if d.live != nil && len(d.pending) > 0 && d.page != "devices" {
			d.openPendingDevice("")
		} else {
			d.page = "devices"
		}
	case "plugins":
		d.openPluginSettings("")
	case "audit":
		d.page = "audit"
		d.refreshAudit(true)
	case "settings":
		d.page = "settings"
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
	if tone := d.transferSidebarBadgeTone(); tone != nil {
		return tone
	}
	if d.settingsHasWarning() {
		warn := desktopkit.StatusWarning
		return &warn
	}
	if d.pluginUpdateCount() > 0 {
		info := desktopkit.StatusInfo
		return &info
	}
	return nil
}

func (d *viewState) activityRailItems() ([]desktopkit.ActivityRailItem, []desktopkit.ActivityRailItem) {
	var overrides map[string][]string
	if d.live != nil {
		overrides = d.live.config.Config.Desktop.Shortcuts
	}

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

	settingsItem := desktopkit.ActivityRailItem{
		ID:           "settings",
		Label:        d.tr("设置"),
		Icon:         desktopkit.IconGear,
		ShortcutHint: shortcutHint(overrides, desktopkeys.Settings),
		Active:       d.page == "settings",
	}
	if d.settingsHasWarning() {
		warn := desktopkit.StatusWarning
		settingsItem.Indicator = &warn
	}

	return []desktopkit.ActivityRailItem{historyItem, devicesItem, pluginsItem, auditItem}, []desktopkit.ActivityRailItem{settingsItem}
}

func (d *viewState) renderActivityRail(c *ui.Context, k desktopkit.Kit, compactStrip bool) {
	top, bottom := d.activityRailItems()
	transferVisible := d.sidebarTransferVisible()
	var transferSlot func()
	if transferVisible {
		transferSlot = func() {
			d.sidebarTransferCenter(c.Key("transfer-center"), k, compactStrip)
		}
	}
	clicked := k.ActivityRail(c, desktopkit.ActivityRailProps{
		Label:             d.tr("工作区"),
		TopItems:          top,
		BottomItems:       bottom,
		BottomSlot:        transferSlot,
		BottomSlotVisible: transferVisible,
		CompactStrip:      compactStrip,
	})
	if clicked == "" {
		return
	}
	if clicked == "settings" && d.page == "settings" {
		// Zero-travel toggle back to the previous workspace.
		d.returnFromSettings()
		return
	}
	curPage := d.page
	if curPage == "" {
		curPage = "history"
	}
	if clicked == curPage && !compactStrip {
		// Clicking the already-active workspace icon toggles the contextual sidebar.
		d.sidebarHidden = !d.sidebarHidden
		return
	}
	d.switchWorkspace(clicked)
	if compactStrip {
		d.sidebarHidden = true
	}
}

func (d *viewState) ultraNarrowRailHeader(c *ui.Context, k desktopkit.Kit) func() {
	if !d.ultraNarrow {
		return nil
	}
	return func() {
		d.renderActivityRail(c.Key("ultra-rail"), k, true)
	}
}

func (d *viewState) pluginsWorkspace(c *ui.Context, k desktopkit.Kit) workspaceView {
	p := &d.pluginSettings
	if d.live != nil && p.id == "" && p.view == "" {
		p.view = "marketplace"
	}

	title := d.tr("插件市场")
	var toolbar func()
	var detailOpen *bool

	if d.live != nil {
		d.ensureMarketplaceLoaded(false)
		if p.showingMarketplace() {
			detailOpen = &p.marketDetailOpen
		}
		switch {
		case p.id != "":
			if entry, ok := builtinPluginByID(p.id); ok {
				title = d.tr(entry.name)
			} else if ext, ok := d.installedExternalPlugin(p.id); ok {
				title, _ = d.pluginDisplay(ext)
			} else {
				title = d.tr("插件")
			}
		case p.view == "order":
			title = d.tr("执行顺序")
		case p.view == "advanced":
			title = d.tr("高级设置")
		default:
			title = d.tr("插件市场")
		}
		toolbar = func() {
			d.pluginsToolbarActions(c, k)
		}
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

	marketItem := desktopkit.SidebarNavItem{
		ID:     "marketplace",
		Label:  d.tr("插件市场"),
		Icon:   desktopkit.IconGlobe,
		Accent: true,
	}
	if n := d.pluginUpdateCount(); n > 0 {
		marketItem.Badge = fmt.Sprintf(d.tr("%d 更新"), n)
		marketItem.BadgeTone = desktopkit.StatusInfo
	} else if d.live != nil && len(d.live.marketplace.Plugins) > 0 {
		marketItem.Count = strconv.Itoa(len(d.live.marketplace.Plugins))
	}

	sections := []desktopkit.SidebarNavSection{
		{
			ID:    "plugins-market",
			Icon:  desktopkit.IconGlobe,
			Items: []desktopkit.SidebarNavItem{marketItem},
		},
	}

	if d.live != nil {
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
				ID:        e.id,
				Label:     d.tr(e.name),
				Icon:      e.icon,
				Muted:     !enabled,
				Indicator: &ind,
				Leading: func() {
					pluginSidebarIcon(c.Key("sb-ico-"+e.id), k, e.icon, e.tone, nil, !enabled)
				},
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
			extItems = append(extItems, desktopkit.SidebarNavItem{
				ID:        item.ID,
				Label:     displayName,
				Icon:      icon,
				Muted:     !item.Configured,
				Indicator: &ind,
				Leading: func() {
					pluginSidebarIcon(c.Key("sb-ico-"+item.ID), k, icon, tone, img, !item.Configured)
				},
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
	}

	return workspaceView{
		props: desktopkit.SplitViewProps{
			Toolbar:    toolbar,
			Title:      title,
			DetailOpen: detailOpen,
			BackLabel:  d.tr("返回列表"),
			Sidebar: func() {
				k.SidebarNav(c.Key("plugins-nav"), &d.pluginsNav, desktopkit.SidebarNavProps{
					Label:    d.tr("插件"),
					Sections: sections,
					Announcement: func() desktopkit.AnnouncementResult {
						return d.sidebarAnnouncement(c.Key("sidebar-announcement"), k)
					},
				}).Grow(1)
				if d.pluginsNav.Changed() {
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
						if d.live != nil {
							d.ensureMarketplaceLoaded(false)
						}
					case "order":
						p.id = ""
						p.view = "order"
					case "advanced":
						p.id = ""
						p.view = "advanced"
					default:
						p.id = d.pluginsNav.Value
						p.view = ""
					}
					if d.compact {
						d.sidebarHidden = true
					}
				}
			},
		},
		body: func() {
			k.Pane(c, desktopkit.PaneProps{Kind: desktopkit.PaneMain, Label: title}, func() {
				if d.live == nil {
					k.SettingsContent(c.Key("plugins-demo"), desktopkit.SettingsContentProps{Label: title}, func() {
						d.demoPluginsContent(c, k)
					})
					return
				}
				if p.showingMarketplace() {
					d.pluginsMarketplaceWorkspace(c, k)
					return
				}
				k.SettingsContent(c.Key("plugins-live"), desktopkit.SettingsContentProps{Label: title}, func() {
					d.builtinPluginsContent(c, k)
				})
			})
		},
	}
}

func (d *viewState) demoPluginsContent(c *ui.Context, k desktopkit.Kit) {
	k.SettingsGroup(c.Key("sync-channels"), desktopkit.SettingsGroupProps{Title: d.tr("同步渠道")}, func() {
		for i := range d.syncChannels {
			ch := &d.syncChannels[i]
			desc := ch.implementationID
			if ch.policy != "" {
				desc += " · " + ch.policy
			}
			k.SettingsRow(c.Key("demo-ch-"+ch.id), desktopkit.SettingsRowProps{Label: d.channelDisplayName(ch.id), Description: desc}, nil, func() {
				on := ch.state == "running"
				if k.Switch(c.Key("en-"+ch.id), &on, desktopkit.SwitchProps{Label: d.tr("启用") + d.channelDisplayName(ch.id)}).Changed() {
					if on {
						ch.state = "running"
					} else {
						ch.state = "disabled"
					}
				}
			})
		}
	})
}
