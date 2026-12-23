package desktopui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

type settingsSectionSpec struct {
	id, title string
	items     []desktopkit.SidebarNavItem
}

var settingsSections = []settingsSectionSpec{
	{
		id: "general-experience", title: "常规与体验",
		items: []desktopkit.SidebarNavItem{
			{ID: "general", Label: "通用", Icon: desktopkit.IconSettings},
			{ID: "appearance", Label: "外观", Icon: desktopkit.IconSun},
			{ID: "shortcuts", Label: "快捷键", Icon: desktopkit.IconKeyboard},
			{ID: "quickPanel", Label: "快捷面板", Icon: desktopkit.IconQuickPanel},
			{ID: "notifications", Label: "通知", Icon: desktopkit.IconChat},
		},
	},
	{
		id: "sync-data", title: "同步与数据",
		items: []desktopkit.SidebarNavItem{
			{ID: "cloud", Label: "云服务", Icon: desktopkit.IconGlobe},
			{ID: "sync", Label: "同步", Icon: desktopkit.IconRetry},
			{ID: "external-api", Label: "外部接口", Icon: desktopkit.IconCode},
			{ID: "storage", Label: "存储与备份", Icon: desktopkit.IconFolder},
		},
	},
	{
		id: "diagnostics-system", title: "排错与系统",
		items: []desktopkit.SidebarNavItem{
			{ID: "diagnostics", Label: "诊断与隐私", Icon: desktopkit.IconShield},
			{ID: "developer", Label: "开发者选项", Icon: desktopkit.IconGear},
			{ID: "about", Label: "关于", Icon: desktopkit.IconInfo},
		},
	},
}

func (d *viewState) settingsSidebarSections() ([]desktopkit.SidebarNavSection, string) {
	warnTone := desktopkit.StatusWarning
	critTone := desktopkit.StatusCritical
	qpWarn := d.shortcuts.status == "denied"
	shortcutConflict := d.hasGlobalShortcutConflicts()
	storageWarn := d.storage.message != ""
	diagActive := d.diagnostics.loaded && (d.diagnostics.levels.Local.Expires != nil || d.diagnostics.levels.Remote.Expires != nil)
	var cloudIndicator *desktopkit.StatusTone
	if d.cloud.reauthRequired {
		cloudIndicator = &warnTone
	} else if showsOfficialRelayQuota(d.live.config.Current().Config) && d.cloud.signedIn && d.cloud.usageLoaded && d.cloud.usage.QuotaBytes > 0 {
		m := d.relayUsageMetrics()
		if m.level == "err" {
			cloudIndicator = &critTone
		} else if m.pct >= 90 {
			cloudIndicator = &warnTone
		}
	}

	sections := make([]desktopkit.SidebarNavSection, 0, len(settingsSections))
	title := d.tr("通用")
	for _, spec := range settingsSections {
		items := make([]desktopkit.SidebarNavItem, len(spec.items))
		for i, it := range spec.items {
			it.Label = d.tr(it.Label)
			switch it.ID {
			case "cloud":
				if cloudIndicator != nil {
					it.Indicator = cloudIndicator
				}
			case "shortcuts":
				if shortcutConflict {
					it.Indicator = &critTone
				}
			case "quickPanel":
				if qpWarn {
					it.Indicator = &warnTone
				}
			case "notifications":
				if d.notifications.status == "denied" {
					it.Indicator = &warnTone
				}
			case "storage":
				if storageWarn {
					it.Indicator = &warnTone
				}
			case "diagnostics":
				if diagActive {
					it.Indicator = &warnTone
				}
			case "developer":
				if d.live.config.Current().Config.Sync.TransportPolicy.Enabled {
					it.Indicator = &warnTone
				}
			}
			if it.ID == d.settings.Value {
				title = it.Label
			}
			items[i] = it
		}
		sections = append(sections, desktopkit.SidebarNavSection{
			ID:    spec.id,
			Title: d.tr(spec.title),
			Items: items,
		})
	}
	return sections, title
}

func (d *viewState) openPluginSettings(instanceID string) {
	if d.deviceTask != "" {
		d.setDeviceTask("")
	}
	d.quickLook = false
	d.tagsOpen = false
	d.tagEditor = tagEditorState{}
	d.actionResult = actionResultState{}
	d.confirm = ""
	d.page = "plugins"
	d.renaming = false
	d.deviceDetailOpen = false
	done := d.pluginSettings.managementDone
	if old := d.pluginSettings.management; old != nil {
		old.stop()
		old.clear()
	}
	if instanceID == "" {
		d.pluginSettings = builtinPluginSettings{view: "marketplace", managementDone: done}
	} else {
		d.leaveMarketplace()
		d.pluginSettings = builtinPluginSettings{id: instanceID, managementDone: done}
	}
	d.publishView()
}

func (d *viewState) settingsWorkspace(k desktopkit.Kit) workspaceView {
	if d.settings.Value == "" || d.settings.Value == "plugins" {
		d.settings.Value = "general"
	}
	readSections := func() []desktopkit.SidebarNavSection {
		d.viewRevision().Get()
		sections, _ := d.settingsSidebarSections()
		return sections
	}
	readTitle := func() string {
		d.viewRevision().Get()
		_, title := d.settingsSidebarSections()
		return title
	}
	title := ui.Untrack(readTitle)
	return workspaceView{
		props: desktopkit.SplitViewProps{
			ReadTitle: readTitle, SidebarToggleLabel: d.tr("切换设置侧栏"),
			Sidebar: func() {
				k.SidebarNav(&d.settings, desktopkit.SidebarNavProps{
					Label: d.tr("设置"), ReadSections: readSections,
					OnEvent: func() {
						if !d.settings.Changed() {
							return
						}
						d.shortcutEditor = shortcutEditor{}
						d.shortcuts.wayland.sheetOpen = false
						if d.compact {
							d.sidebarHidden = true
						}
						d.publishView()
					},
				}).Style(style.Grow(1))
			},
		},
		body: func() {
			k.Pane(desktopkit.PaneProps{Kind: desktopkit.PaneMain, Label: title}, func() {
				ui.DynamicOn(func() string {
					d.viewRevision().Get()
					return d.settings.Value
				}, func(page string) {
					k.SettingsContent(desktopkit.SettingsContentProps{Label: ui.Untrack(readTitle)}, func() {
						if page == "general" {
							d.generalSettings(k)
							return
						}
						d.liveSettingsContent(k, page)
					}).Key(page)
				})
			})
		},
	}
}
