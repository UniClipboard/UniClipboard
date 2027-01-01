package settings

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cloud"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/frame"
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
			{ID: "drop", Label: "闪传", Icon: desktopkit.IconRadar},
			{ID: "copyFeedback", Label: "复制反馈", Icon: desktopkit.IconCopy},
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

func (d *Page) sectionIndicator(id string) *desktopkit.StatusTone {
	tone := desktopkit.StatusWarning
	var active bool
	switch id {
	case "cloud":
		switch d.sessions.Cloud.Indicator(d.sessions.Policy.View().Config.Sync.Relay) {
		case cloud.Warning:
			return &tone
		case cloud.Exhausted:
			tone = desktopkit.StatusCritical
			return &tone
		}
	case "shortcuts":
		active = d.hasGlobalShortcutConflicts()
		tone = desktopkit.StatusCritical
	case "quickPanel":
		active = d.sessions.Permission.Status == "denied"
	case "notifications":
		active = d.sessions.Notifications.Status == "denied"
	case "storage":
		active = d.sessions.Storage.Failed
	case "diagnostics":
		active = d.sessions.Diagnostics.OverrideActive()
	case "developer":
		active = d.sessions.Policy.View().Config.Sync.TransportPolicy.Enabled
	}
	if active {
		return &tone
	}
	return nil
}

func (d *Page) settingsSidebarSections() ([]desktopkit.SidebarNavSection, string) {
	sections := make([]desktopkit.SidebarNavSection, 0, len(settingsSections))
	title := d.tr("通用")
	for _, spec := range settingsSections {
		items := make([]desktopkit.SidebarNavItem, len(spec.items))
		for i, it := range spec.items {
			it.Label = d.tr(it.Label)
			it.Indicator = d.sectionIndicator(it.ID)
			if it.ID == d.nav.Value {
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

func (d *Page) Workspace(k desktopkit.Kit) frame.Workspace {
	readSections := func() []desktopkit.SidebarNavSection {
		d.revision.Signal().Get()
		sections, _ := d.settingsSidebarSections()
		return sections
	}
	readTitle := func() string {
		d.revision.Signal().Get()
		_, title := d.settingsSidebarSections()
		return title
	}
	title := ui.Untrack(readTitle)
	return frame.Workspace{
		MinimumWidth: func() float32 {
			d.revision.Signal().Get()
			if d.nav.Value == "copyFeedback" {
				return desktopkit.SettingsPreviewMinimum
			}
			return 0
		},
		Props: desktopkit.SplitViewProps{
			ReadTitle: readTitle, SidebarToggleLabel: d.tr("切换设置侧栏"),
			Sidebar: func() {
				k.SidebarNav(&d.nav, desktopkit.SidebarNavProps{
					Label: d.tr("设置"), ReadSections: readSections,
					OnEvent: func() {
						if !d.nav.Changed() {
							return
						}
						d.Leave()
						d.host.CollapseSidebar()
						d.host.Publish()
					},
				}).Style(style.Grow(1))
			},
		},
		Body: func() {
			k.Pane(desktopkit.PaneProps{Kind: desktopkit.PaneMain, Label: title}, func() {
				ui.DynamicOn(func() string {
					d.revision.Signal().Get()
					return d.nav.Value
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

func (d *Page) EndRecording() { d.shortcutEditor = shortcutEditor{} }

func (d *Page) OwnsKeys() bool {
	return d.sessions.Updates.ConfirmingAlpha || d.about.manualUpdateOpen || d.backup.confirmOpen || d.shortcutEditor.id != ""
}

func (d *Page) Indicator() *desktopkit.StatusTone {
	if d.hasGlobalShortcutConflicts() {
		crit := desktopkit.StatusCritical
		return &crit
	}
	if d.sessions.Permission.Status == "denied" || d.sessions.Notifications.Status == "denied" || d.sessions.Storage.Failed || d.sessions.Diagnostics.OverrideActive() {
		warn := desktopkit.StatusWarning
		return &warn
	}
	return nil
}

func (d *Page) Section() string { return d.nav.Value }

func (d *Page) Select(section string) {
	if section == "" || section == "plugins" {
		section = "general"
	}
	if d.nav.Value != section {
		d.Leave()
	}
	d.nav.SetValue(section)
}

func (d *Page) Leave() {
	d.EndRecording()
	d.wayland.sheetOpen = false
	d.backup.confirmOpen = false
	d.host.DismissConfirmation()
}

func (d *Page) Recording() bool { return d.shortcutEditor.id != "" }
