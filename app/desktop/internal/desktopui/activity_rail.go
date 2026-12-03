package desktopui

import (
	"fmt"
	"strings"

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
		if entry.Version == "" {
			continue
		}
		if inst, ok := d.installedExternalPlugin(entry.ID); ok && inst.Version != "" && entry.Version != inst.Version {
			count++
		}
	}
	return count
}

func (d *viewState) installedPluginCount() int {
	if d.live == nil {
		return len(d.syncChannels)
	}
	return len(builtinPluginEntries) + len(d.live.externalPlugins)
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

	return []desktopkit.ActivityRailItem{historyItem, devicesItem, pluginsItem}, []desktopkit.ActivityRailItem{settingsItem}
}

func (d *viewState) renderActivityRail(c *ui.Context, k desktopkit.Kit, compactStrip bool) {
	top, bottom := d.activityRailItems()
	clicked := k.ActivityRail(c, desktopkit.ActivityRailProps{
		Label:        d.tr("工作区"),
		TopItems:     top,
		BottomItems:  bottom,
		CompactStrip: compactStrip,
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

func (d *viewState) pluginsPage(c *ui.Context, k desktopkit.Kit) {
	p := &d.pluginSettings
	title := d.tr("插件")
	var titleLeading func()
	var toolbar func()

	if d.live != nil {
		if p.id != "" || p.view != "" {
			if p.view == "marketplace" && p.id == "" {
				title = d.tr("插件市场")
				toolbar = func() {
					if k.ToolbarQuietButton(c.Key("market-refresh-tb"), d.tr("刷新目录"), desktopkit.ToolbarQuietButtonProps{
						Icon:     desktopkit.IconRetry,
						Busy:     d.live.marketplaceLoading,
						Disabled: d.live.marketplaceLoading,
					}).Clicked() {
						d.ensureMarketplaceLoaded(true)
					}
				}
			} else if p.view == "advanced" && p.id == "" {
				title = d.tr("执行顺序与高级设置")
			}
			titleLeading = func() {
				label := d.tr("返回插件列表")
				if k.ToolbarIconButton(c.Key("back-to-plugins"), desktopkit.ToolbarIconButtonProps{
					Icon:     desktopkit.IconBack,
					Label:    label,
					Tooltip:  label,
					Disabled: d.live.showBusy(),
				}).Clicked() && !d.live.busy {
					p.id = ""
					p.view = ""
					p.form = nil
					p.channelPair = weTypePairing{}
				}
			}
		} else {
			toolbar = func() {
				d.pluginsToolbarActions(c, k)
			}
		}
	}

	switch p.view {
	case "marketplace":
		d.pluginsNav.Value = "marketplace"
	case "advanced":
		d.pluginsNav.Value = "advanced"
	default:
		d.pluginsNav.Value = "installed"
	}

	marketItem := desktopkit.SidebarNavItem{ID: "marketplace", Label: d.tr("插件市场"), Icon: desktopkit.IconGlobe}
	if n := d.pluginUpdateCount(); n > 0 {
		marketItem.Badge = fmt.Sprint(n)
		marketItem.BadgeTone = desktopkit.StatusInfo
	}
	sections := []desktopkit.SidebarNavSection{
		{
			ID:    "plugins-main",
			Title: d.tr("插件"),
			Items: []desktopkit.SidebarNavItem{
				{ID: "installed", Label: d.tr("已安装"), Icon: desktopkit.IconPlugins, Count: fmt.Sprint(d.installedPluginCount())},
				marketItem,
			},
		},
	}
	if d.live != nil {
		sections = append(sections, desktopkit.SidebarNavSection{
			ID:    "plugins-manage",
			Title: d.tr("管理"),
			Items: []desktopkit.SidebarNavItem{
				{ID: "advanced", Label: d.tr("执行顺序与高级设置"), Icon: desktopkit.IconList},
			},
		})
	}

	k.SplitView(c, desktopkit.SplitViewProps{
		ContentScale:           zoomScale(d.zoomStep),
		Toolbar:                toolbar,
		ToolbarLeadingControls: d.leadingToolbar(c),
		ToolbarTrailing:        d.trailingToolbar(c),
		HostLeadingWidth:       d.hostLeadingW,
		HostTrailingWidth:      d.hostTrailingW,
		Title:                  title,
		TitleLeading:           titleLeading,
		ActivityRail:           func() { d.renderActivityRail(c.Key("activity-rail"), k, false) },
		ActivityRailHidden:     d.ultraNarrow,
		SidebarHidden:          &d.sidebarHidden,
		SidebarOverlay:         d.compact,
		SidebarToggleLabel:     d.tr("切换侧栏"),
		SidebarBadge:           d.workspaceSidebarBadge(),
		SidebarHeader:          d.ultraNarrowRailHeader(c, k),
		Sidebar: func() {
			k.SidebarNav(c.Key("plugins-nav"), &d.pluginsNav, desktopkit.SidebarNavProps{
				Label:    d.tr("插件"),
				Sections: sections,
				Announcement: func() desktopkit.AnnouncementResult {
					return d.sidebarAnnouncement(c.Key("sidebar-announcement"), k)
				},
			}).Grow(1)
			if d.pluginsNav.Changed() {
				p.id = ""
				p.form = nil
				p.channelPair = weTypePairing{}
				switch d.pluginsNav.Value {
				case "marketplace":
					p.view = "marketplace"
					if d.live != nil {
						d.ensureMarketplaceLoaded(false)
					}
				case "advanced":
					p.view = "advanced"
				default:
					p.view = ""
				}
				if d.compact {
					d.sidebarHidden = true
				}
			}
		},
	}, func() {
		k.Pane(c, desktopkit.PaneProps{Kind: desktopkit.PaneMain, Label: title}, func() {
			if d.live == nil {
				k.SettingsContent(c.Key("plugins-demo"), desktopkit.SettingsContentProps{Label: title}, func() {
					d.demoPluginsContent(c, k)
				})
				return
			}
			if p.view == "marketplace" && p.id == "" {
				d.pluginsMarketplaceWorkspace(c, k)
				return
			}
			k.SettingsContent(c.Key("plugins-live"), desktopkit.SettingsContentProps{Label: title}, func() {
				d.builtinPluginsContent(c, k)
			})
		})
	})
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

func (d *viewState) devicesSidebar(c *ui.Context, k desktopkit.Kit, singlePane bool) {
	pendingItem := desktopkit.SidebarNavItem{ID: "pending", Label: d.tr("待批准请求"), Icon: desktopkit.IconShield, Count: "0"}
	if n := len(d.pending); n > 0 {
		pendingItem.Count = ""
		pendingItem.Badge = fmt.Sprint(n)
		pendingItem.BadgeTone = desktopkit.StatusCritical
	}

	if strings.HasPrefix(d.deviceList.Value, "pending:") {
		d.devicesNav.Value = "pending"
	} else {
		d.devicesNav.Value = "overview"
	}

	sections := []desktopkit.SidebarNavSection{
		{
			ID:    "devices-overview",
			Title: d.tr("设备管理"),
			Items: []desktopkit.SidebarNavItem{
				{ID: "overview", Label: d.tr("全部设备"), Icon: desktopkit.IconDevices, Count: fmt.Sprint(len(d.devices))},
				pendingItem,
			},
		},
	}

	k.SidebarNav(c.Key("devices-nav"), &d.devicesNav, desktopkit.SidebarNavProps{
		Label:    d.tr("设备管理"),
		Sections: sections,
		Announcement: func() desktopkit.AnnouncementResult {
			return d.sidebarAnnouncement(c.Key("sidebar-announcement"), k)
		},
	}).Grow(1)

	if d.devicesNav.Changed() {
		switch d.devicesNav.Value {
		case "pending":
			if len(d.pending) > 0 {
				d.openPendingDevice("")
			}
		default:
			if strings.HasPrefix(d.deviceList.Value, "pending:") {
				d.deviceList.Value = "local"
			}
			d.deviceDetailOpen = false
		}
		if d.compact {
			d.sidebarHidden = true
		}
	}
}
