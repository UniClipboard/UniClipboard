package desktopui

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/marketplace"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/plugins"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	"github.com/uniclipboard/unic/internal/localdata"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/settings"
)

func (d *viewState) externalPluginStatus(item localdata.PluginInfo) (string, desktopkit.StatusTone) {
	var backends []localdata.SyncBackendInfo
	if d.live != nil {
		backends = d.live.syncBackends
	}
	switch plugins.Status(item, backends) {
	case plugins.Incompatible:
		return d.tr("不兼容"), desktopkit.StatusWarning
	case plugins.NeedsSettings:
		return d.tr("需要配置"), desktopkit.StatusWarning
	case plugins.Running:
		return d.tr("运行中"), desktopkit.StatusPositive
	case plugins.Restarting:
		return d.tr("正在重启"), desktopkit.StatusWarning
	case plugins.BackendUnavailable:
		return d.tr("不可用"), desktopkit.StatusCritical
	case plugins.Suspended:
		return d.tr("已暂停"), desktopkit.StatusWarning
	case plugins.NeedsRestart:
		return d.tr("需要重启"), desktopkit.StatusWarning
	}
	return d.tr("已停用"), desktopkit.StatusNeutral
}

// pluginDisplay resolves the name and summary shown for an installed external
// plugin: the manifest text for the current language, then the marketplace
// entry, then the bare plugin ID. The summary may be empty.
func (d *viewState) pluginDisplay(item localdata.PluginInfo) (name, summary string) {
	name, summary = item.Name, item.Summary
	if text, ok := settings.Pick(item.I18N, d.currentLanguage()); ok {
		if text.Name != "" {
			name = text.Name
		}
		if text.Summary != "" {
			summary = text.Summary
		}
	}
	if cat, ok := d.marketplaceEntry(item.ID); ok {
		if name == "" {
			name = cat.Name
		}
		if summary == "" {
			summary = cat.Summary
		}
	}
	if name == "" {
		name = item.ID
	}
	return name, summary
}

// pluginSubtitle is the line under a plugin name. It never repeats the plugin
// ID when the ID is already the title.
func pluginSubtitle(item localdata.PluginInfo, summary string) string {
	if summary != "" {
		return summary
	}
	if item.ImplementationID != "" && item.ImplementationID != item.ID {
		return item.ImplementationID + " · v" + item.Version
	}
	return "v" + item.Version
}

func (d *viewState) externalPluginCapsLabel(item localdata.PluginInfo) string {
	var parts []string
	for _, capName := range item.Capabilities {
		switch capName {
		case plugin.CapSyncBackend:
			parts = append(parts, d.tr("同步后端")+" (Sync)")
		case plugin.CapProcessor:
			if item.ProcessorStage == plugin.ProcessorStageGuard {
				parts = append(parts, d.tr("前置拦截")+" (Guard)")
			} else {
				parts = append(parts, d.tr("内容处理")+" (Annotate)")
			}
		case plugin.CapEnricher:
			parts = append(parts, d.tr("异步富化")+" (Enricher)")
		case plugin.CapAction:
			parts = append(parts, d.tr("动作")+" (Action)")
		default:
			parts = append(parts, capName)
		}
	}
	if len(parts) == 0 {
		return "—"
	}
	return strings.Join(parts, " · ")
}

func (d *viewState) externalPluginUpdateButton(k desktopkit.Kit, cat localdata.MarketplaceEntry, title string, updateTask *marketplace.Task) {
	if updateTask != nil {
		cancelLabel := d.tr("取消更新")
		if updateTask.Cancelling {
			cancelLabel = d.tr("正在取消…")
		}

		k.Button(cancelLabel, desktopkit.ButtonProps{Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall, Busy: updateTask.Cancelling, Disabled: updateTask.Cancelling}).Key("update-cancel").OnClick(func() {
			defer d.publishView()
			d.cancelPluginInstall(updateTask.TrackID)
		})
		k.Button(d.tr("正在更新…"), desktopkit.ButtonProps{Variant: desktopkit.Primary, Size: desktopkit.SizeSmall, Busy: true, Disabled: true}).Key("update")
		return
	}
	dirty := d.pluginSettings.form != nil && d.pluginSettings.form.Dirty()
	props := desktopkit.ButtonProps{Variant: desktopkit.Primary, Size: desktopkit.SizeSmall, Disabled: dirty}
	if dirty {
		props.Tooltip = d.tr("有未保存的更改。")
	}
	k.Button(fmt.Sprintf(d.tr("更新至 v%s"), cat.Version), props).Key("update").Disabled(func() bool { return dirty || d.pluginBusy() }).OnClick(func() {
		if d.live.busy || dirty {
			return
		}
		defer d.publishView()
		d.updateMarketplacePlugin(cat, title)
	})
}

func (d *viewState) externalPluginProcessorPolicy(k desktopkit.Kit, item localdata.PluginInfo, cfg form.Fields, isGuard bool) {
	controlFooter := ""
	if isGuard {
		controlFooter = d.tr("此插件运行在前置拦截阶段，始终先于常规处理器与所有同步后端执行。")
	}

	k.SettingsGroup(desktopkit.SettingsGroupProps{Title: d.tr("处理策略"), Footer: controlFooter}, func() {
		instance := cfg.Plugins.Instances[item.ID]
		global := d.tr("继续处理")
		if cfg.Plugins.OnError == "block_sync" {
			global = d.tr("禁止同步此条目")
		}
		policy := instance.OnError
		if policy == "" {
			policy = "inherit"
		}
		errDesc := d.tr("当此插件运行出错或超时时，决定是否允许该条剪贴板继续同步。重启后生效。")
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("处理失败时"),
			Description: errDesc,
		}, nil, func() {
			items := []desktopkit.SelectItem{
				{Value: "inherit", Label: fmt.Sprintf(d.tr("跟随全局（%s）"), global)},
				{Value: "continue", Label: d.tr("继续处理")},
				{Value: "block_sync", Label: d.tr("禁止同步此条目")},
			}
			ui.Box().Key("on-error-box").Style(s.Width(220)).Children(func() {
				d.pluginSelect(policy, d.tr("处理失败时"), items, func(policy string) {
					d.editSettings(d.live.Settings.PluginErrorPolicy(item.ID, policy))
				}, k)
			})
		}).Key("external-plugin-on-error")
	}).Key("external-plugin-control")
}

func (d *viewState) externalPluginDetail(k desktopkit.Kit, item localdata.PluginInfo, cfg form.Fields) {
	cat, hasCat := d.installedPluginCatalog(item)
	title, summary := d.pluginDisplay(item)
	isProcessor := slices.Contains(item.Capabilities, plugin.CapProcessor)
	isGuard := isProcessor && item.ProcessorStage == plugin.ProcessorStageGuard
	isSyncBackend := slices.Contains(item.Capabilities, "sync_backend")
	updateTask := d.pluginInstallTask(pluginImplementationID(item))
	updating := updateTask != nil
	d.externalPluginHeader(k, item, cat, hasCat, title, summary, isGuard, updateTask)
	d.externalPluginFactStrip(k, item, cat, hasCat)
	if item.Incompatible != "" {
		d.marketplaceVersions(k, cat, item)
	}
	if isProcessor {
		d.externalPluginProcessorPolicy(k, item, cfg, isGuard)
	}
	if !item.HasSettings && len(item.Management) == 0 && !isSyncBackend {
		pluginZeroConfigCard(k, d.tr("免配置插件"), d.tr("此插件无需账号或参数设置。保持启用状态，即可在剪贴板条目的动作菜单中一键触发。"))
	}
	d.externalPluginActions(k, item)
	if hasCat && !item.HasSettings && len(item.Management) == 0 && !isSyncBackend {
		d.externalPluginIntro(k, cat)
	}
	d.externalPluginSettingsSections(k, item, cfg, isSyncBackend, updating)
	d.externalPluginSourceSection(k, item, isProcessor, isGuard)
	d.externalPluginManagement(k, item, title, updating)
}

func (d *viewState) externalPluginHeader(k desktopkit.Kit, item localdata.PluginInfo, cat localdata.MarketplaceEntry, hasCat bool, title, summary string, isGuard bool, updateTask *marketplace.Task) {
	l := d.live
	p := &d.pluginSettings
	desc := pluginSubtitle(item, summary)
	badge := d.tr("社区")
	badgeColor := desktopkit.TagColor("gray")
	if hasCat && cat.Official {
		badge = d.tr("官方")
		badgeColor = "blue"
	}
	stateText, stateTone := d.externalPluginStatus(item)
	statusColor := desktopkit.TagColor("gray")
	switch stateTone {
	case desktopkit.StatusPositive:
		statusColor = "green"
	case desktopkit.StatusWarning, desktopkit.StatusCritical:
		statusColor = "orange"
	}
	canUpdate := d.marketplaceUpdateAvailable(item, cat)
	updating := updateTask != nil

	icon, tone := pluginPresentationIcon(cat.Category, item.Capabilities, item.Icon, cat.Icon)
	badges := []pluginHeaderBadge{
		{text: badge, color: badgeColor},
	}
	if hasCat && cat.ZeroConfig {
		badges = append(badges, pluginHeaderBadge{text: d.tr("免配置"), color: "gray"})
	}
	if isGuard {
		badges = append(badges, pluginHeaderBadge{text: d.tr("前置拦截"), color: "purple"})
	}
	badges = append(badges, pluginHeaderBadge{text: stateText, color: statusColor})

	pluginDetailHeaderCard(
		k,
		icon,
		tone,
		d.installedPluginImage(item, cat),
		title,
		desc,
		badges,
		func() {
			if canUpdate || updating {
				ui.DynamicOn(func() bool {
					d.updates.plugins.Signal().Get()
					return p.form != nil && p.form.Dirty()
				}, func(_ bool) { d.externalPluginUpdateButton(k, cat, title, updateTask) })
			}
			on := ui.NewSignal(item.Configured)
			k.Switch(on, desktopkit.SwitchProps{Label: d.tr("启用")}).Key("header-enable").
				Disabled(func() bool { return updating || !item.Configured && item.Incompatible != "" || d.pluginBusy() }).OnChange(func() {
				if l.busy || updating {
					on.Set(item.Configured)
					return
				}
				d.setExternalPluginEnabled(item.ID, on.Peek())
				d.publishView()
			})
		},
	)
}

func (d *viewState) externalPluginFactStrip(k desktopkit.Kit, item localdata.PluginInfo, cat localdata.MarketplaceEntry, hasCat bool) {
	canUpdate := d.marketplaceUpdateAvailable(item, cat)
	verVal := "v" + item.Version
	if item.Version == "" {
		verVal = "—"
	} else if canUpdate {
		verVal = fmt.Sprintf("v%s → v%s", item.Version, cat.Version)
	}
	authorVal := "—"
	if hasCat && cat.Author != "" {
		authorVal = cat.Author
	} else if item.Source == "local" {
		authorVal = d.tr("本地")
	}
	capsVal := d.externalPluginCapsLabel(item)

	pluginFactStrip(k, []pluginFactCell{
		{label: d.tr("版本"), value: verVal},
		{label: d.tr("作者"), value: authorVal},
		{label: d.tr("能力与阶段"), value: capsVal},
	})
}

func (d *viewState) externalPluginActions(k desktopkit.Kit, item localdata.PluginInfo) {
	if len(item.Actions) > 0 {
		k.SettingsGroup(desktopkit.SettingsGroupProps{Title: d.tr("动作")}, func() {
			for _, a := range item.Actions {
				accepts := make([]string, 0, len(a.Accepts))
				for _, t := range a.Accepts {
					switch t {
					case "text":
						accepts = append(accepts, d.tr("文本"))
					case "image":
						accepts = append(accepts, d.tr("图片"))
					case "files":
						accepts = append(accepts, d.tr("文件"))
					default:
						accepts = append(accepts, t)
					}
				}
				k.SettingsRow(desktopkit.SettingsRowProps{
					Label:       a.Title,
					Description: d.tr("接受：") + strings.Join(accepts, " · "),
				}, nil, nil).Key("act-" + a.ID)
			}
		}).Key("external-plugin-actions")
	}
}

func (d *viewState) externalPluginIntro(k desktopkit.Kit, cat localdata.MarketplaceEntry) {
	if len(cat.HowTo) > 0 {
		ui.Column().Key("external-howto").Style(s.Gap(6)).Children(func() {
			k.Text(d.tr("如何使用"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Emphasized: true}).Key("h")

			pluginHowToCard(k, cat.HowTo)
		})
	}
	if cat.Privacy != "" {

		subtleInfoCard(k, d.tr("隐私与安全"), cat.Privacy)
	}
}

func (d *viewState) externalPluginSettingsSections(k desktopkit.Kit, item localdata.PluginInfo, cfg form.Fields, isSyncBackend, updating bool) {
	stateText, _ := d.externalPluginStatus(item)
	if plugins.CanManage(item) {

		if item.HasSettings {
			d.externalPluginSettings(k, item, updating)
		} else {
			d.managementGroup(k, item)
		}
	}
	weType := isWeType(item)
	canPair := plugins.CanPair(item, d.live.syncBackends)
	if weType {

		d.weTypePairingContent(k, item, stateText, canPair)
	} else if item.Kind == "go" && isSyncBackend {

		d.createPluginInstance(k, item)
	}
	if isSyncBackend {
		d.syncPluginPolicy(k, item.ID, cfg)
		if item.ExternalChannels && !weType {
			k.Text(d.tr("此后端使用外部渠道。请在插件设置中配置授权。无需设备指纹或设备配对码。"), footnote)
		} else if !item.ExternalChannels && item.TransportKind == "object_store" {
			k.Text(d.tr("对象存储设备协议尚未实现。此类型暂不可用。"), footnote)
		}
	}

	if item.HasSettings && !plugins.CanManage(item) {
		d.externalPluginSettings(k, item, updating)
	}

	if weType {

		d.weTypeConnectionOptions(k, item, canPair)
	}
}

func (d *viewState) externalPluginSourceSection(k desktopkit.Kit, item localdata.PluginInfo, isProcessor, isGuard bool) {
	p := &d.pluginSettings
	ui.DynamicOn(func() bool {
		d.updates.plugins.Signal().Get()
		return p.detailTechOpen
	}, func(open bool) {
		techIcon := desktopkit.IconChevronRight
		if open {
			techIcon = desktopkit.IconChevronDown
		}
		ui.Row().Key("detail-tech-row").Style(s.Align(s.Center)).Children(func() {
			k.Button(d.tr("查看来源与技术信息"), desktopkit.ButtonProps{Variant: desktopkit.Link, Icon: techIcon}).Key("detail-toggle-tech").OnClick(func() {
				defer d.publishView()
				p.detailTechOpen = !p.detailTechOpen
			})
		})
		if open {
			d.externalPluginSourceFacts(k, item, isProcessor, isGuard)
		}
	})
}

func (d *viewState) externalPluginSourceFacts(k desktopkit.Kit, item localdata.PluginInfo, isProcessor, isGuard bool) {
	runningVer := d.tr("未运行")
	if item.RunningVersion != "" {
		runningVer = "v" + item.RunningVersion
	}
	facts := []desktopkit.Fact{
		{ID: "id", Label: d.tr("插件标识"), Value: item.ID, Monospace: true},
		{ID: "ver", Label: d.tr("安装版本"), Value: "v" + item.Version, Monospace: true},
		{ID: "run", Label: d.tr("运行版本"), Value: runningVer, Monospace: true},
	}
	if isProcessor {
		stageLabel := d.tr("常规处理（annotate）")
		if isGuard {
			stageLabel = d.tr("前置拦截（guard）")
		}
		facts = append(facts, desktopkit.Fact{ID: "stage", Label: d.tr("处理阶段"), Value: stageLabel})
	}
	if item.Repository != "" {
		facts = append(facts, desktopkit.Fact{ID: "repo", Label: d.tr("开源仓库"), Value: item.Repository, Monospace: true})
	}
	if len(item.Commit) >= 12 {
		facts = append(facts, desktopkit.Fact{ID: "commit", Label: "Commit", Value: item.Commit[:12], Monospace: true})
	}
	k.FactList(desktopkit.FactListProps{Label: d.tr("来源信息"), Facts: facts}).Key("external-plugin-facts")
}

func (d *viewState) externalPluginManagement(k desktopkit.Kit, item localdata.PluginInfo, title string, updating bool) {
	l := d.live
	p := &d.pluginSettings
	if item.HasPrevious || item.Source != "local" {
		k.SettingsGroup(desktopkit.SettingsGroupProps{Title: d.tr("管理")}, func() {
			if item.HasPrevious {
				k.SettingsRow(desktopkit.SettingsRowProps{
					Label:       d.tr("回滚至上一版本"),
					Description: "v" + item.PreviousVersion,
				}, nil, func() {
					k.Button(d.tr("回滚"), desktopkit.ButtonProps{}).Key("rollback-btn").Disabled(func() bool { return updating || d.pluginBusy() }).OnClick(func() {
						if l.busy || updating {
							return
						}
						defer d.publishView()
						p.rollbackOpen = true
						p.rollbackID = item.ID
						p.rollbackName = title
						p.rollbackVer = item.PreviousVersion
					})
				}).Key("rollback-row")
			}
			if item.Source != "local" {
				k.SettingsRow(desktopkit.SettingsRowProps{
					Label:       d.tr("卸载插件"),
					Description: d.tr("重启时移除程序文件，保留剪贴板历史与本地配置。"),
				}, nil, func() {
					k.Button(d.tr("卸载"), desktopkit.ButtonProps{Variant: desktopkit.Destructive, Icon: desktopkit.IconDelete}).Key("uninstall-btn").Disabled(func() bool { return updating || d.pluginBusy() }).OnClick(func() {
						if l.busy || updating {
							return
						}
						defer d.publishView()
						p.uninstallOpen = true
						p.uninstallID = item.ID
						p.uninstallName = title
					})
				}).Key("uninstall-row")
			}
		}).Key("external-plugin-manage")
	}
}

func (d *viewState) externalPluginSettings(k desktopkit.Kit, item localdata.PluginInfo, updating bool) {
	p := &d.pluginSettings
	type mount struct {
		form       *plugins.Form
		generation uint64
	}
	ui.DynamicOn(func() mount {
		d.updates.plugins.Signal().Get()
		if p.form == nil {
			return mount{}
		}
		return mount{p.form, p.form.Generation()}
	}, func(state mount) {
		f := state.form
		disabled := func() bool { return updating || d.pluginFormBusy() }
		if f == nil || !f.Ready() {
			d.pluginSettingsRetry(k, item, disabled, updating)
			return
		}

		d.pluginFormTopLevel(k, item, f, disabled)
		d.pluginFormActions(k, item.ID, f, disabled, updating)
	})
}

func (d *viewState) pluginFormBusy() bool {
	if d.pluginBusy() {
		return true
	}
	started := d.live.Plugins.FormReadSince
	return !started.IsZero() && time.Since(started) >= foregroundLoadingIndicatorDelay
}

func (d *viewState) pluginSettingsRetry(k desktopkit.Kit, item localdata.PluginInfo, disabled func() bool, updating bool) {
	p := &d.pluginSettings
	k.SettingsGroup(desktopkit.SettingsGroupProps{Title: d.tr("插件设置")}, func() {
		d.managementButtons(k, item)
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("未能加载插件设置"),
			Description: d.tr("点击重试以重新读取当前插件配置。"),
		}, nil, func() {
			k.Button(d.tr("重试"), desktopkit.ButtonProps{}).Key("load-plugin-settings").Disabled(disabled).OnClick(func() {
				if current := p.form; current != nil && !updating {
					d.requestPluginForm(item.ID, current, false)
				}
			})
		}).Key("retry-row")
	}).Key("schema-loading")
}

func (d *viewState) pluginFormActions(k desktopkit.Kit, id string, f *plugins.Form, disabled func() bool, updating bool) {
	ui.Row().Key("schema-actions").Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12), s.MinWidth(0)).Children(func() {
		ui.Box().Key("status").Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			d.pluginFormStatus(k, f)
		})
		ui.Row().Key("buttons").Style(s.Gap(8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			k.Button(d.tr("重新加载"), desktopkit.ButtonProps{}).Key("reload-plugin-settings").Disabled(disabled).OnClick(func() {
				if !updating {
					d.requestPluginForm(id, f, false)
				}
			})
			k.Button(d.tr("保存"), desktopkit.ButtonProps{Variant: desktopkit.Primary}).Key("save-plugin-settings").
				Disabled(func() bool { d.updates.plugins.Signal().Get(); return !f.Valid() || disabled() }).OnClick(func() {
				if !updating {
					d.requestPluginForm(id, f, true)
				}
			})
		})
	})
}

func (d *viewState) pluginFormStatus(k desktopkit.Kit, f *plugins.Form) {
	ui.DynamicOn(func() string {
		d.updates.plugins.Signal().Get()
		dirty := f.Dirty()
		switch {
		case f.ShowInvalid():
			return "invalid"
		case f.RestartRequired():
			return "restart"
		case dirty:
			return "dirty"
		}
		return ""
	}, func(status string) {
		switch status {
		case "invalid":
			k.Text(d.tr("请修正无效配置项后再保存。"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneCritical}).Key(status)
		case "restart":
			k.Text(d.tr("配置已保存，退出并重新启动桌面端后生效。"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key(status)
		case "dirty":
			k.Text(d.tr("有未保存的更改。"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key(status)
		}
	})
}

func (d *viewState) syncPluginUnsavedToast() {
	p := &d.pluginSettings
	onPluginDetail := d.page == "plugins" && p.view == "" && p.id != ""
	if !onPluginDetail {
		d.toasts.Dismiss(toastIDPluginUnsaved)
		return
	}
	f := p.form
	if f == nil || !f.Ready() || !f.Dirty() {
		d.toasts.Dismiss(toastIDPluginUnsaved)
		return
	}
	item, ok := d.installedExternalPlugin(p.id)
	if !ok {
		d.toasts.Dismiss(toastIDPluginUnsaved)
		return
	}
	updating := d.pluginInstallTask(pluginImplementationID(item)) != nil
	busy := d.pluginFormBusy() || updating
	id := p.id
	title := d.tr("有未保存的更改，点击保存以应用设置。")
	if !f.Valid() {
		title = d.tr("请修正无效配置项后再保存。")
	}
	d.toasts.SyncPersistent(toastIDPluginUnsaved, title, desktopkit.ToastOptions{
		Status:         desktopkit.ToastInformation,
		NonDismissible: true,
		Actions: []desktopkit.ToastAction{
			{
				Label:    d.tr("放弃"),
				Variant:  "secondary",
				Disabled: busy,
				OnClick: func() {
					if d.pluginSettings.form == f && d.pluginSettings.id == id {
						d.requestPluginForm(id, f, false)
					}
				},
			},
			{
				Label:    d.tr("保存"),
				Variant:  "primary",
				Disabled: !f.Valid() || busy,
				KeepOpen: true,
				OnClick: func() {
					if d.pluginSettings.form == f && d.pluginSettings.id == id && f.Valid() {
						d.requestPluginForm(id, f, true)
					}
				},
			},
		},
	})
}

func (d *viewState) createPluginInstance(k desktopkit.Kit, item localdata.PluginInfo) {
	l := d.live
	p := &d.pluginSettings
	ui.DynamicOn(func() bool {
		d.updates.plugins.Signal().Get()
		return p.createInstanceOpen
	}, func(open bool) {
		toggleIcon := desktopkit.IconChevronRight
		if open {
			toggleIcon = desktopkit.IconChevronDown
		}
		ui.Row().Key("create-instance-toggle-row").Style(s.Align(s.Center)).Children(func() {
			k.Button(d.tr("新增同步实例"), desktopkit.ButtonProps{Variant: desktopkit.Link, Icon: toggleIcon}).Key("create-instance-toggle").OnClick(func() {
				p.createInstanceOpen = !open
				if p.createInstanceOpen && strings.TrimSpace(p.instanceName) == "" {
					p.instanceName = plugins.InstanceID(item.ImplementationID, "", l.Market.Installed)
				}
				d.publishView()
			})
		})
		if !open {
			return
		}
		suggested := plugins.InstanceID(item.ImplementationID, "", l.Market.Installed)
		draft := ui.NewSignal(p.instanceName)
		k.SettingsGroup(desktopkit.SettingsGroupProps{Title: d.tr("新增同步实例")}, func() {
			k.SettingsRow(desktopkit.SettingsRowProps{
				Label:       d.tr("实例 ID"),
				Description: d.tr("新实例使用独立设置和私有数据。配置并启用后重启生效。"),
			}, nil, func() {
				ui.Row().Key("create-instance-controls").Style(s.Gap(8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
					ui.Box().Key("instance-id").Style(s.Width(200)).Children(func() {
						field := k.TextField(desktopkit.TextFieldProps{Label: d.tr("实例 ID"), Value: draft, Placeholder: suggested, OnEdit: func(text string) {
							p.instanceName = text
						}})
						field.Input.Disabled(d.pluginBusy)
					})
					k.Button(d.tr("创建实例"), desktopkit.ButtonProps{}).Key("create-instance-btn").Disabled(d.pluginBusy).OnClick(func() {
						if l.busy {
							return
						}
						targetID := plugins.InstanceID(item.ImplementationID, draft.Peek(), l.Market.Installed)
						edit := d.live.Settings.CreateInstance(item.ImplementationID, targetID)
						original := draft.Peek()
						d.saveSettings(edit, refresh.Config|refresh.Plugins|refresh.Devices, "实例已创建。请配置并启用。", func() {
							if p.instanceName == original {
								p.instanceName = ""
								draft.Set("")
							}
						})
						d.publishView()
						l.scheduleWake(&d.historyView)
					})
				})
			}).Key("create-instance-row")
		})
	})
}

func schemaOrder(field *settings.Schema) int {
	if field.UI != nil {
		return field.UI.Order
	}
	return 0
}

func orderedSchemaGroups(schema *settings.Schema, lang string) ([]string, map[string][]string, map[string]settings.Text) {
	keys := make([]string, 0, len(schema.Properties))
	for key := range schema.Properties {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(a, b string) int {
		x, y := schemaOrder(schema.Properties[a]), schemaOrder(schema.Properties[b])
		if x < y {
			return -1
		}
		if x > y {
			return 1
		}
		return strings.Compare(a, b)
	})
	texts := make(map[string]settings.Text, len(keys))
	groups := make(map[string][]string)
	var names []string
	for _, key := range keys {
		text := schema.Properties[key].Localized(lang)
		texts[key] = text
		if _, exists := groups[text.Group]; !exists {
			names = append(names, text.Group)
		}
		groups[text.Group] = append(groups[text.Group], key)
	}
	return names, groups, texts
}

func isBlockSchemaField(field *settings.Schema) bool {
	if field.WriteOnly {
		return false
	}
	if field.Type == "array" || field.Type == "object" {
		return true
	}
	return field.Type == "string" && field.UI != nil && field.UI.Widget == "textarea"
}

// pluginFormTopLevel renders each x-unic-ui.group as its own settings card.
func (d *viewState) pluginFormTopLevel(k desktopkit.Kit, item localdata.PluginInfo, f *plugins.Form, disabled func() bool) {
	root := f.Root()
	names, groups, texts := orderedSchemaGroups(root.Schema, d.currentLanguage())
	settingsTitle := d.tr("插件设置")
	defaultGroup := len(names) == 1 && names[0] == ""
	if plugins.CanManage(item) && !defaultGroup && !slices.Contains(names, settingsTitle) {
		d.managementGroup(k, item)
	}
	for gi, group := range names {
		title := group
		if title == "" {
			if len(names) == 1 {
				title = settingsTitle
			} else {
				title = d.tr("常规")
			}
		}
		k.SettingsGroup(desktopkit.SettingsGroupProps{Title: title}, func() {
			if title == settingsTitle {
				d.managementButtons(k, item)
			}
			for _, key := range groups[group] {
				d.pluginFormProperty(k, root.Property(key), key, texts[key], disabled)
			}
		}).Key("schema-group-" + strconv.Itoa(gi))
	}
}

func (d *viewState) pluginFormNestedObject(k desktopkit.Kit, root plugins.Object, disabled func() bool) {
	names, groups, texts := orderedSchemaGroups(root.Schema, d.currentLanguage())
	ui.Column().Key("nested-card").Style(s.MinWidth(0), s.Radius(8), s.Background(deviceInsetBg(k, false)), s.BorderWidth(1), s.BorderColor(desktopkit.CardBorder(k)), s.Overflow(s.Clip)).Dividers(s.Rule{Width: 1, Color: desktopkit.CardBorder(k)}).Children(func() {
		for _, group := range names {
			if group != "" {
				ui.Box().Key("ng-" + group).Style(s.Padding(8, 14)).Children(func() {
					k.Text(group, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary, Emphasized: true})
				})
			}
			for _, key := range groups[group] {
				d.pluginFormProperty(k, root.Property(key), key, texts[key], disabled)
			}
		}
	})
}

func isDirectOptionalText(field *settings.Schema) bool {
	if field.WriteOnly || field.Type != "string" || len(field.Enum) > 0 {
		return false
	}
	return field.UI == nil || field.UI.Widget == "" || field.UI.Widget == "input"
}

func (d *viewState) pluginFormProperty(k desktopkit.Kit, property plugins.Property, key string, text settings.Text, disabled func() bool) {
	field, path := property.Schema, property.Path
	label := text.Title
	if label == "" {
		label = key
	}
	required := property.Required
	initial, exists := property.Value()
	present := ui.NewSignal(exists)
	row := desktopkit.SettingsRowProps{Label: label, Description: text.Description}
	set := func(value any) {
		property.Set(value)
		if !required {
			present.Set(true)
		}
		d.publishView()
	}
	unset := func() {
		property.Unset()
		present.Set(false)
		d.publishView()
	}
	if field.WriteOnly {
		k.SettingsRow(row, nil, func() {
			d.pluginSecretField(k, property, label, disabled, set)
		}).Key(path)
		return
	}
	if !required && isDirectOptionalText(field) {
		value, _ := initial.(string)
		d.pluginOptionalTextField(k, field, row, path, value, present, disabled, set, unset)
		return
	}
	ui.DynamicOn(present.Get, func(present bool) {
		if !required && !present {
			k.SettingsRow(row, nil, func() {
				k.Text(d.tr("未设置"), footnote).Key("unset")
				k.Button(d.tr("设置"), desktopkit.ButtonProps{Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall}).
					Key("set").Disabled(disabled).OnClick(func() { set(plugins.InitialValue(field)) })
			}).Key(path)
			return
		}
		value := property.EffectiveValue()
		if !isBlockSchemaField(field) {
			k.SettingsRow(row, nil, func() {
				d.pluginScalarControl(k, field, value, label, text.OptionLabels, present, disabled, set)
				if !required {
					d.pluginRemovePropertyButton(k, disabled, unset)
				}
			}).Key(path)
			return
		}
		d.pluginFormBlock(k, property, row, value, disabled, set, func() {
			if !required {
				d.pluginRemovePropertyButton(k, disabled, unset)
			}
		})
	})
}

func (d *viewState) pluginRemovePropertyButton(k desktopkit.Kit, disabled func() bool, action func()) {
	k.Button("", desktopkit.ButtonProps{
		Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall, Icon: desktopkit.IconDismiss,
		Label: d.tr("移除"), Tooltip: d.tr("移除"),
	}).Key("unset-btn").Disabled(disabled).OnClick(action)
}

func (d *viewState) pluginOptionalTextField(k desktopkit.Kit, field *settings.Schema, row desktopkit.SettingsRowProps, path, value string, present *ui.Signal[bool], disabled func() bool, set func(any), unset func()) {
	label := row.Label

	draft := ui.NewSignal(value)
	k.SettingsRow(row, nil, func() {
		ui.Box().Key("str-box").Style(s.Width(220)).Children(func() {
			d.pluginTextInput(k, draft, label, d.tr("未设置"), false, disabled, func() string {
				if !present.Get() {
					return ""
				}
				return d.pluginFieldError(field, draft.Get())
			}, func() { set(draft.Peek()) }).Key("str")
		})
		ui.Show(present.Get, func() {
			d.pluginRemovePropertyButton(k, disabled, func() { draft.Set(""); unset() })
		})
	}).Key(path)
}

func (d *viewState) pluginFormBlock(k desktopkit.Kit, property plugins.Property, row desktopkit.SettingsRowProps, value any, disabled func() bool, set func(any), remove func()) {
	field, path := property.Schema, property.Path
	label := row.Label
	ui.Column().Key(path).Style(s.Padding(12, 16), s.Gap(8), s.MinWidth(0)).Children(func() {
		var length *ui.Signal[int]
		if field.Type == "array" {
			length = ui.NewSignal(len(property.Items()))
		}
		d.pluginFormBlockHeader(k, row, length, func() {
			if length != nil {
				d.pluginArrayAddButton(k, property, length, disabled)
			}
			remove()
		})
		switch field.Type {
		case "array":
			d.pluginArrayItems(k, property, label, length, disabled)
		case "object":
			d.pluginFormNestedObject(k, property.Object(value), disabled)
		default:
			draft := ui.NewSignal(fmt.Sprint(value))
			ui.TextArea(draft).Key("textarea").Label(label).Disabled(disabled).Style(s.Height(88), s.Width(s.Fill)).
				OnChange(func() { set(draft.Peek()) })
			d.pluginSchemaError(k, func() string { return d.pluginFieldError(field, draft.Get()) })
		}
	})
}

func (d *viewState) pluginFormBlockHeader(k desktopkit.Kit, row desktopkit.SettingsRowProps, length *ui.Signal[int], actions func()) {
	ui.Row().Key("head").Style(s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(12), s.MinWidth(0)).Children(func() {
		ui.Column().Key("text").Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Row().Key("label").Style(s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
				k.Text(row.Label, desktopkit.TextProps{Emphasized: true}).Key("l")
				if length != nil {
					ui.DynamicOn(length.Get, func(n int) {
						if n > 0 {
							k.Tag(fmt.Sprintf(d.tr("%d 项"), n), desktopkit.TagProps{Color: "gray"}).Key("count")
						}
					})
				}
			})
			if row.Description != "" {
				k.Text(row.Description, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("d")
			}
		})
		ui.Row().Key("actions").Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			actions()
		})
	})
}

func (d *viewState) pluginArrayAddButton(k desktopkit.Kit, property plugins.Property, length *ui.Signal[int], disabled func() bool) {
	k.Button(d.tr("添加"), desktopkit.ButtonProps{Icon: desktopkit.IconAdd, Size: desktopkit.SizeSmall}).
		Key("add").Disabled(func() bool { return disabled() || !property.CanAppend(length.Get()) }).OnClick(func() {
		property.AppendItem()
		length.Set(len(property.Items()))
		d.publishView()
	})
}

func (d *viewState) pluginArrayItems(k desktopkit.Kit, property plugins.Property, label string, length *ui.Signal[int], disabled func() bool) {
	field := property.Schema
	ui.DynamicOn(length.Get, func(n int) {
		if n == 0 {
			k.Text(d.tr("暂无配置项"), footnote).Key("empty")
			return
		}
		ui.Column().Key("items").Style(s.Gap(6), s.MinWidth(0)).Children(func() {
			for i, value := range property.Items() {
				index := strconv.Itoa(i)
				ui.Row().Key(index).Style(s.Gap(8), s.Align(s.Center), s.Width(s.Fill), s.MinWidth(0)).Children(func() {
					ui.Box().Key("ctrl").Style(s.Grow(1), s.MinWidth(0)).Children(func() {
						d.pluginScalarControl(k, field.Items, value, label+" "+index, nil, true, disabled, func(value any) {
							property.SetItem(i, value)
							d.publishView()
						})
					})
					k.Button("", desktopkit.ButtonProps{
						Variant: desktopkit.Subtle, Icon: desktopkit.IconDelete, Size: desktopkit.SizeSmall,
						Label: d.tr("删除"), Tooltip: d.tr("删除"),
					}).Key("remove").Disabled(disabled).OnClick(func() {
						property.RemoveItem(i)
						length.Set(len(property.Items()))
						d.publishView()
					})
				})
			}
		})
	})
	d.pluginSchemaError(k, func() string {
		d.updates.plugins.Signal().Get()
		return d.pluginFieldError(field, property.Items())
	})
}

func (d *viewState) pluginSchemaError(k desktopkit.Kit, errorText func() string) {
	ui.Show(func() bool { return errorText() != "" }, func() {
		ui.Text(errorText).Key("err").Role(ui.RoleAlert).Style(s.Font(boardui.FontFamily), s.TextColor(k.Color("text-error-primary")))
	})
}

func (d *viewState) pluginSecretField(k desktopkit.Kit, property plugins.Property, label string, disabled func() bool, set func(any)) {
	field, required, saved := property.Schema, property.Required, property.HasSecret()
	value, edited := property.Value()
	initial, _ := value.(string)
	draft := ui.NewSignal(initial)
	hasEdit := ui.NewSignal(edited)
	cleared := ui.NewSignal(edited && value == nil)
	placeholder := d.tr("未设置")
	if saved && !edited {
		placeholder = d.tr("已加密保存")
	}
	ui.Box().Key("pw-box").Style(s.Width(220)).Children(func() {
		d.pluginTextInput(k, draft, label, placeholder, true, disabled, func() string {
			if !hasEdit.Get() || cleared.Get() {
				return ""
			}
			return d.pluginFieldError(field, draft.Get())
		}, func() {
			hasEdit.Set(true)
			cleared.Set(false)
			set(draft.Peek())
		}).Key("password")
	})
	if !required {
		ui.Show(func() bool { return !cleared.Get() && (saved || draft.Get() != "") }, func() {
			k.Button("", desktopkit.ButtonProps{
				Variant: desktopkit.Subtle, Size: desktopkit.SizeSmall, Icon: desktopkit.IconDismiss,
				Label: d.tr("清除"), Tooltip: d.tr("清除"),
			}).Key("clear").Disabled(disabled).OnClick(func() {
				cleared.Set(true)
				hasEdit.Set(true)
				draft.Set("")
				set(nil)
			})
		})
	}
}

func (d *viewState) pluginScalarControl(k desktopkit.Kit, field *settings.Schema, value any, label string, optionLabels []string, showError bool, disabled func() bool, set func(any)) {
	if len(field.Enum) > 0 {
		data, _ := json.Marshal(value)
		selected := ui.NewSignal(string(data))
		options := make([]desktopkit.SelectItem, 0, len(field.Enum))
		for i, option := range field.Enum {
			name := string(option)
			if len(optionLabels) == len(field.Enum) {
				name = optionLabels[i]
			} else if field.Type == "string" {
				_ = json.Unmarshal(option, &name)
			}
			options = append(options, desktopkit.SelectItem{Value: string(option), Label: name})
		}
		ui.Box().Key("enum-box").Style(s.Width(240)).Children(func() {
			k.Select(desktopkit.SelectProps{Label: label, Value: selected, Items: options}).Key("enum").Disabled(disabled).OnChange(func() {
				if value, ok := plugins.DecodeOption(selected.Peek()); ok {
					set(value)
				}
			})
		})
		return
	}
	switch field.Type {
	case "boolean":
		checked, _ := value.(bool)
		on := ui.NewSignal(checked)
		k.Switch(on, desktopkit.SwitchProps{Label: label}).Key("boolean").Disabled(disabled).OnChange(func() {
			set(on.Peek())
		})
	case "integer", "number":
		d.pluginNumberControl(k, field, fmt.Sprint(value), label, disabled, set)
	default:
		draft := ui.NewSignal(fmt.Sprint(value))
		show := ui.NewSignal(showError)
		ui.Box().Key("input-box").Style(s.Width(220)).Children(func() {
			d.pluginTextInput(k, draft, label, "", false, disabled, func() string {
				if !show.Get() {
					return ""
				}
				return d.pluginFieldError(field, draft.Get())
			}, func() {
				show.Set(true)
				set(draft.Peek())
			}).Key("input")
		})
	}
}

func (d *viewState) pluginTextInput(k desktopkit.Kit, draft *ui.Signal[string], label, placeholder string, password bool, disabled func() bool, errorText func() string, onChange func()) ui.Element {
	return (boardui.Kit{Dark: k.Dark, Colors: k.Colors}).Input(draft, boardui.InputProps{
		Label: label, Placeholder: placeholder, HideLabel: true, Password: password,
		DisabledValue: disabled, ErrorText: errorText, OnChange: onChange,
	})
}

func (d *viewState) pluginNumberControl(k desktopkit.Kit, field *settings.Schema, text, label string, disabled func() bool, set func(any)) {
	draft := ui.NewSignal(text)
	errorText := func() string { return d.pluginFieldError(field, json.Number(draft.Get())) }
	step := func(delta float64) (string, bool) { return plugins.StepNumber(field, draft.Get(), delta) }
	ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
		ui.Box().Key("num-box").Style(s.Width(132)).Children(func() {
			d.pluginTextInput(k, draft, label, "", false, disabled, errorText, func() {
				set(json.Number(draft.Peek()))
			}).Key("number")
		})
		button := func(key, name string, icon desktopkit.IconName, delta float64) {
			k.Button("", desktopkit.ButtonProps{Variant: desktopkit.Subtle, Icon: icon, Size: desktopkit.SizeSmall, Label: d.tr(name) + label}).
				Key(key).Disabled(func() bool { _, valid := step(delta); return disabled() || !valid }).OnClick(func() {
				next, valid := step(delta)
				if !valid {
					return
				}
				draft.Set(next)
				set(json.Number(next))
			})
		}
		button("dec", "减少", desktopkit.IconRemove, -1)
		button("inc", "增加", desktopkit.IconAdd, 1)
	})
}

func (d *viewState) pluginFieldError(field *settings.Schema, value any) string {
	err := plugins.ValidateField(field, value)
	if err == nil {
		return ""
	}
	var se *settings.Error
	if !errors.As(err, &se) {
		return d.tr("配置项格式无效。")
	}
	switch se.Code {
	case "range":
		if field.Minimum != nil && field.Maximum != nil {
			return fmt.Sprintf(d.tr("请输入 %g 到 %g 之间的数值。"), *field.Minimum, *field.Maximum)
		}
		if field.Minimum != nil {
			return fmt.Sprintf(d.tr("数值不能小于 %g。"), *field.Minimum)
		}
		if field.Maximum != nil {
			return fmt.Sprintf(d.tr("数值不能大于 %g。"), *field.Maximum)
		}
		return d.tr("请输入有效数值。")
	case "length":
		if field.MinLength != nil && field.MaxLength != nil {
			return fmt.Sprintf(d.tr("长度需在 %d 到 %d 个字符之间。"), *field.MinLength, *field.MaxLength)
		}
		if field.MinLength != nil {
			return fmt.Sprintf(d.tr("长度不能少于 %d 个字符。"), *field.MinLength)
		}
		if field.MaxLength != nil {
			return fmt.Sprintf(d.tr("长度不能超过 %d 个字符。"), *field.MaxLength)
		}
		return d.tr("内容长度不符合要求。")
	case "items":
		if field.MinItems != nil && field.MaxItems != nil {
			return fmt.Sprintf(d.tr("数量需在 %d 到 %d 项之间。"), *field.MinItems, *field.MaxItems)
		}
		if field.MinItems != nil {
			return fmt.Sprintf(d.tr("至少需要 %d 项。"), *field.MinItems)
		}
		if field.MaxItems != nil {
			return fmt.Sprintf(d.tr("最多允许 %d 项。"), *field.MaxItems)
		}
		return d.tr("列表数量不符合要求。")
	case "type":
		if field.Type == "integer" {
			return d.tr("请输入有效整数。")
		}
		if field.Type == "number" {
			return d.tr("请输入有效数值。")
		}
		return d.tr("配置项格式无效。")
	default:
		return d.tr("配置项格式无效。")
	}
}
