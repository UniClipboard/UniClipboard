package desktopui

import (
	"fmt"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/internal/desktopkeys"
)

func (d *viewState) settingsHasWarning() bool {
	if d.shortcuts.status == "denied" || d.notifications.Status == "denied" || d.storage.Failed {
		return true
	}
	if d.hasGlobalShortcutConflicts() {
		return true
	}
	if d.diagnostics.OverrideActive() {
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

func (d *viewState) switchWorkspace(target string) {
	if target == "audit" && d.audit == nil {
		return
	}
	if target == d.page {
		switch target {
		case "devices":
			d.peers.ResetNavigation()
		case "settings":
			d.endShortcutRecording()
		}
	}
	switch target {
	case "history":
		d.setWorkspace("history")
	case "devices":
		if len(d.live.Devices.Reviews()) > 0 && d.page != "devices" {
			d.openPendingDevice("")
		} else {
			d.setWorkspace("devices")
		}
	case "plugins":
		d.openPluginSettings("")
	case "audit":
		if d.page == "audit" {
			d.audit.Refresh()
		} else {
			d.setWorkspace("audit")
		}
	case "settings":
		d.visitSettings(d.settings.Value)
	}
}

// Select the section before publishing the visit. A deep link must
// not briefly mount the previously selected settings page.
func (d *viewState) visitSettings(section string) {
	if d.page != "settings" && d.page != "" {
		d.prevWorkspace = d.page
	}
	d.openSettingsSection(section)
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
	if len(d.live.Devices.Reviews()) > 0 {
		crit := desktopkit.StatusCritical
		return &crit
	}
	if tone := d.peers.UpdateIndicator(); tone != nil {
		return tone
	}
	if tone := d.settingsIndicatorTone(); tone != nil {
		return tone
	}
	if d.live.Market.Updates(nil) > 0 {
		info := desktopkit.StatusInfo
		return &info
	}
	return nil
}

func (d *viewState) activityRailItems() ([]desktopkit.ActivityRailItem, []desktopkit.ActivityRailItem) {
	overrides := d.live.Settings.View().Config.Desktop.Shortcuts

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
	if n := len(d.live.Devices.Reviews()); n > 0 {
		devicesItem.Badge = fmt.Sprint(n)
		devicesItem.BadgeTone = desktopkit.StatusCritical
	} else if tone := d.peers.UpdateIndicator(); tone != nil {
		devicesItem.Indicator = tone
	}

	pluginsItem := desktopkit.ActivityRailItem{
		ID:     "plugins",
		Label:  d.tr("插件"),
		Icon:   desktopkit.IconPlugins,
		Active: d.page == "plugins",
	}
	if n := d.live.Market.Updates(nil); n > 0 {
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
		if d.audit.Degraded() {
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

func (d *viewState) renderActivityRail(k desktopkit.Kit, compactStrip bool) {
	k.ActivityRail(desktopkit.ActivityRailProps{
		Label: d.tr("工作区"),
		ReadItems: func() ([]desktopkit.ActivityRailItem, []desktopkit.ActivityRailItem) {
			d.updates.shell.Signal().Get()
			return d.activityRailItems()
		},
		CompactStrip: compactStrip,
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
		d.renderActivityRail(k, true)
	}
}
