package desktopui

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/plugins/builtinexport"
	"github.com/uniclipboard/unic/internal/plugins/builtinpreview"
	"github.com/uniclipboard/unic/internal/plugins/builtinsecurity"
)

// Built-in settings are host policy, not plugin-specific Schema fields.
// Keep draft text separate from the authoritative service snapshot.
type builtinPluginSettings struct {
	availability                            *ui.Async[managementAvailability]
	management                              *managementDialog
	managementDone                          <-chan struct{}
	id, revision, threshold, thresholdError string
	instanceName, thresholdID               string
	channelPair                             weTypePairing
	view                                    string // "marketplace" | "order" | "advanced" ("" defaults to marketplace)
	marketQuery                             string
	marketCategory                          string
	marketSelected                          string
	marketDetailOpen                        bool
	marketTechOpen                          bool
	detailTechOpen                          bool
	createInstanceOpen                      bool
	installNotice                           string
	installError                            string
	manualOpen                              bool
	manualRepo, manualRef, manualPath       string
	manualBuild, manualEnable               bool
	uninstallOpen                           bool
	uninstallID, uninstallName              string
	rollbackOpen                            bool
	rollbackID, rollbackName, rollbackVer   string
	mirrorCustomOpen                        bool
	mirrorDraft, mirrorSynced, mirrorError  string
	form                                    *pluginSettingsForm
	classification                          classificationSettings
	preview                                 previewSettingsState
	security                                securitySettingsState
}

func (p *builtinPluginSettings) showingMarketplace() bool {
	return p.id == "" && (p.view == "" || p.view == "marketplace")
}

type builtinPluginEntry struct {
	id, name, description string
	icon                  desktopkit.IconName
	tone                  string
	stage                 string
	zeroConfig            bool
	capabilities, events  []string
}

var builtinPluginEntries = []builtinPluginEntry{
	{id: "builtin.tailcat", name: "跨网络同步", description: "在已配对设备间点对点同步剪贴板，支持文本、图片、文件与文件夹。", icon: desktopkit.IconRetry, tone: "teal", stage: "Sync", capabilities: []string{"同步后端"}},
	{id: builtinsecurity.ID, name: "敏感内容拦截", description: "自动识别剪贴板中的密钥、密码管理器内容与敏感文件，默认拦截不入库且不同步。", icon: desktopkit.IconShield, tone: "purple", stage: "Guard",
		capabilities: []string{"前置拦截", "自动标注"}, events: []string{"clipboard.captured", "clipboard.received"}},
	{id: builtinpreview.ID, name: "智能预览", description: "预览网页链接、验证码、颜色、JSON 和二维码。", icon: desktopkit.IconLink, tone: "accent", stage: "Enricher",
		capabilities: []string{"异步富化"}, events: []string{"clipboard.saved"}},
	{id: "builtin.classify", name: "内容分类", description: "自动为文本、图片、文件、文件夹和链接添加基础类型标签。", icon: desktopkit.IconTag, tone: "accent", stage: "Annotate",
		capabilities: []string{"自动标注"}, events: []string{"clipboard.captured", "clipboard.received"}},
	{id: builtinexport.ID, name: "导出", description: "将剪贴板中的图片原样导出为本地图片文件。", icon: desktopkit.IconDownload, tone: "accent", stage: "Action", zeroConfig: true,
		capabilities: []string{"动作"}},
}

func builtinPluginByID(id string) (builtinPluginEntry, bool) {
	for _, e := range builtinPluginEntries {
		if e.id == id {
			return e, true
		}
	}
	return builtinPluginEntry{}, false
}

func (d *viewState) pluginsToolbarActions(k desktopkit.Kit) {
	l := d.live
	p := &d.pluginSettings
	ui.DynamicOn(func() bool {
		d.viewRevision().Get()
		return l.showMarketplaceRefreshBusy()
	}, func(loading bool) {
		k.ToolbarQuietButton(d.tr("检查更新"), desktopkit.ToolbarQuietButtonProps{
			Icon: desktopkit.IconRetry, Busy: loading, Disabled: loading,
		}).Key("tb-refresh-marketplace").OnClick(func() {
			d.ensureMarketplaceLoaded(true)
		})
	})
	k.ToolbarIconMenu(desktopkit.ToolbarIconMenuProps{
		Label: d.tr("更多"),
		Icon:  desktopkit.IconMore,
		Items: []desktopkit.MenuEntry{
			{ID: "manual", Label: d.tr("从链接手动安装"), Icon: desktopkit.IconLink},
			{ID: "order", Label: d.tr("执行顺序"), Icon: desktopkit.IconList},
			{ID: "advanced", Label: d.tr("高级设置"), Icon: desktopkit.IconSettings},
		},
		OnChoose: func(cmd string) {
			switch cmd {
			case "order", "advanced":
				p.id = ""
				p.view = cmd
				p.form = nil
				p.channelPair = weTypePairing{}
				p.detailTechOpen, p.createInstanceOpen, p.marketDetailOpen = false, false, false
				p.instanceName = ""
			case "manual":
				p.manualOpen = true
				p.installError = ""
			}
			d.publishView()
		},
	}).Key("tb-plugin-more")
}

func pluginIconColors(k desktopkit.Kit, tone string) (bg, border, fg s.Color) {
	bg = deviceInsetBg(k, false)
	border = deviceCardBorder(k)
	fg = k.Color("text-primary")
	switch tone {
	case "accent":
		bg, border = deviceAccentSurface(k)
		fg = k.Color("accent-600")
		if k.Dark {
			fg = k.Color("accent-400")
		}
	case "purple":
		bg = k.Color("status-purple-background")
		fg = k.Color("status-purple-text")
		border = bg
	case "teal":
		bg = k.Color("status-cyan-background")
		fg = k.Color("status-cyan-text")
		border = bg
	}
	return bg, border, fg
}

func pluginIconTile(k desktopkit.Kit, icon desktopkit.IconName, tone string, size float32, image ui.ImageSource) {
	radius := float32(10)
	iconSize := float32(18)
	if size >= 44 {
		radius = 12
		iconSize = 20
	} else if size <= 32 {
		radius = 8
		iconSize = 15
	}
	bg, border, fg := pluginIconColors(k, tone)

	ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true), s.Radius(radius), s.Background(bg), s.BorderWidth(1), s.BorderColor(border), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		if image != nil {
			inset := float32(6)
			if size <= 32 {
				inset = 4
			}
			ui.Image(func() ui.ImageSource { return image }).Fit(ui.Contain).Key("ico-image").Style(s.Width(size-inset), s.Height(size-inset), s.Radius(radius-2)).AccessHidden(true)
			return
		}

		k.Icon(icon, iconSize).Key("ico").Style(s.TextColor(fg))
	})
}

// pluginSidebarIcon renders an 18x18 sidebar icon honoring the plugin's own spec icon
// (spec PNG image first, falling back to spec glyph inside a subtle tinted tile).
func pluginSidebarIcon(k desktopkit.Kit, icon desktopkit.IconName, tone string, image ui.ImageSource, muted bool) {
	if image != nil {
		img := ui.Image(func() ui.ImageSource { return image }).Fit(ui.Contain).Key("img").Style(s.Width(18), s.Height(18), s.Radius(5), s.NoShrink(true)).AccessHidden(true)
		if muted {

			img.Style(ui.LiveOpacity(0.55))
		}
		return
	}
	bg, _, fg := pluginIconColors(k, tone)

	box := ui.Box().Key("tile").Style(s.Width(18), s.Height(18), s.NoShrink(true), s.Radius(5), s.Background(bg), s.Align(s.Center), s.Justify(s.Center)).AccessHidden(true)
	if muted {

		box.Style(ui.LiveOpacity(0.55))
	}
	box.Children(func() {
		k.Icon(icon, 12).Key("ico").Style(s.TextColor(fg))
	})
}

type pluginHeaderBadge struct {
	text  string
	color desktopkit.TagColor
}

// pluginDetailHeaderCard renders the unified 14px-radius entity header card matching prototype/plugins-redesign.html.
func pluginDetailHeaderCard(k desktopkit.Kit, icon desktopkit.IconName, tone string, image ui.ImageSource, title, desc string, badges []pluginHeaderBadge, actions func()) {
	ui.Row().Role(ui.RoleGroup).Label(title).Style(s.Padding(18, 20), s.Radius(14), s.Background(deviceCardBg(k)), s.BorderWidth(1), s.BorderColor(deviceCardBorder(k)), s.Gap(16), s.Align(s.Start)).Children(func() {

		pluginIconTile(k, icon, tone, 44, image)
		ui.Column().Key("meta").Style(s.Grow(1), s.MinWidth(0), s.Gap(5)).Children(func() {
			ui.Row().Key("title-row").Style(s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {

				k.Text(title, desktopkit.TextProps{Role: desktopkit.RoleTitle, Emphasized: true}).Key("title")
				for i, b := range badges {
					if b.text == "" {
						continue
					}
					k.Tag(b.text, desktopkit.TagProps{Color: b.color}).Key(fmt.Sprintf("b-%d", i))
				}
			})
			if desc != "" {
				k.Text(desc, secondary).Key("desc")
			}
		})

		if actions != nil {
			ui.Row().Key("actions").Style(s.Gap(8), s.Align(s.Center), s.NoShrink(true), s.Padding(2, 0, 0, 0)).Children(actions)
		}
	})
}

type pluginFactCell struct {
	label     string
	value     string
	monospace bool
}

// pluginFactStrip renders the 3-column metadata strip matching .fact-strip in prototype/plugins-redesign.html.
func pluginFactStrip(k desktopkit.Kit, cells []pluginFactCell) {
	if len(cells) == 0 {
		return
	}
	ui.Row().Style(s.Radius(12), s.Background(deviceCardBg(k)), s.BorderWidth(1), s.BorderColor(deviceCardBorder(k)), s.Align(s.Stretch)).Children(func() {
		for i, cell := range cells {
			if i > 0 {

				ui.Box().Key(fmt.Sprintf("div-%d", i)).Style(s.Width(1), s.NoShrink(true), s.Background(k.Color("separator-border")))
			}
			ui.Column().Key(fmt.Sprintf("cell-%d", i)).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Padding(11, 14), s.Gap(3)).Children(func() {

				k.Text(cell.label, footnote).Key("l")
				props := desktopkit.TextProps{Emphasized: true}
				if cell.monospace {
					props.Monospace = true
					props.Role = desktopkit.RoleCaption
				}
				k.Text(cell.value, props).Key("v")
			})
		}
	})
}

// pluginZeroConfigCard renders the green check zero-config info card matching .zero-config-box in prototype/plugins-redesign.html.
func pluginZeroConfigCard(k desktopkit.Kit, title, desc string) {
	ui.Row().Style(s.Padding(16, 18), s.Radius(12), s.Background(deviceCardBg(k)), s.BorderWidth(1), s.BorderColor(deviceCardBorder(k)), s.Gap(14), s.Align(s.Center)).Children(func() {

		ui.Box().Key("ico").Style(s.Width(36), s.Height(36), s.NoShrink(true), s.Radius(10), s.Background(k.Color("notification-success-background")), s.Align(s.Center), s.Justify(s.Center)).AccessHidden(true).Children(func() {

			k.Icon(desktopkit.IconCheck, 16).Key("chk").Style(s.TextColor(k.Color("notification-success-foreground")))
		})
		ui.Column().Key("body").Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			k.Text(title, desktopkit.TextProps{Emphasized: true}).Key("t")
			k.Text(desc, secondary).Key("d")
		})
	})
}

func pluginIconForCategory(category string, caps []string) (desktopkit.IconName, string) {
	if slices.Contains(caps, "sync_backend") || category == "sync" {
		return desktopkit.IconGlobe, "teal"
	}
	switch category {
	case "share":
		return desktopkit.IconSend, "purple"
	case "text":
		return desktopkit.IconEdit, "accent"
	case "organize":
		return desktopkit.IconTag, "accent"
	}
	if slices.Contains(caps, "action") {
		return desktopkit.IconSend, "purple"
	}
	return desktopkit.IconPackage, "accent"
}

func pluginPresentationIcon(category string, caps []string, declared ...string) (desktopkit.IconName, string) {
	fallback, tone := pluginIconForCategory(category, caps)
	for _, name := range declared {
		if isPluginGlyph(name) {
			return desktopkit.IconName(name), tone
		}
	}
	return fallback, tone
}

func isPluginGlyph(name string) bool {
	switch desktopkit.IconName(name) {
	case desktopkit.IconChat, desktopkit.IconCode, desktopkit.IconDevices, desktopkit.IconEdit,
		desktopkit.IconFile, desktopkit.IconFilter, desktopkit.IconFolder, desktopkit.IconGlobe,
		desktopkit.IconImage, desktopkit.IconLink, desktopkit.IconLock, desktopkit.IconPackage,
		desktopkit.IconSend, desktopkit.IconShield, desktopkit.IconTag, desktopkit.IconText:
		return true
	}
	return false
}

// pluginConfigForEdit isolates the mutable instance map from the service snapshot.
func (d *viewState) pluginConfigForEdit() config.Config {
	cfg := d.live.config.Config
	cfg.Plugins.Instances = maps.Clone(cfg.Plugins.Instances)
	if cfg.Plugins.Instances == nil {
		cfg.Plugins.Instances = make(map[string]config.Instance)
	}
	return cfg
}

func (d *viewState) savePluginConfig(cfg config.Config) {
	d.saveLiveConfig(cfg)
	d.live.scheduleWake(d)
	d.publishView()
}

func (d *viewState) pluginBusy() bool {
	d.viewRevision().Get()
	return d.live.showBusy()
}

func (d *viewState) builtinPluginsContent(k desktopkit.Kit) {
	d.pluginManualInstallDialog(k)
	d.pluginConfirmDialogs(k)
	p := &d.pluginSettings
	ui.DynamicOn(func() [2]string {
		d.viewRevision().Get()
		return [2]string{p.id, p.view}
	}, func(route [2]string) {
		if p.showingMarketplace() {
			d.marketplaceWorkspace(k)
			return
		}
		d.leaveMarketplace()
		d.ensureMarketplaceLoaded(false)
		d.pluginSettingsContent(k, route[0], route[1])
	})
}

func (d *viewState) pluginSettingsContent(k desktopkit.Kit, id, view string) {
	l := d.live
	// Service snapshots can arrive for unrelated workspaces. Compare the settings
	// and plugin data used here before rebuilding the current details.
	type snapshot struct {
		config           config.Plugins
		restart          bool
		item             api.PluginInfo
		catalog          api.MarketplaceEntry
		task, cancelling bool
		plugins          []api.PluginInfo
		marketplace      []api.MarketplaceEntry
	}
	state := ui.NewMemoFunc(func() snapshot {
		d.viewRevision().Get()
		cfg := l.config.Config
		var next snapshot
		next.config = cfg.Plugins
		for _, key := range l.config.RestartRequired {
			if key == "plugins" || strings.HasPrefix(key, "plugins.") {
				next.restart = true
				break
			}
		}
		if view == "order" {
			next.plugins = l.externalPlugins
			next.marketplace = l.marketplace.Plugins
		}
		if item, ok := d.installedExternalPlugin(id); ok {
			next.item = item
			next.catalog, _ = d.installedPluginCatalog(item)
			if task := d.pluginInstallTask(pluginImplementationID(item)); task != nil {
				next.task, next.cancelling = true, task.cancelling
			}
		}
		return next
	}, func(a, b snapshot) bool { return reflect.DeepEqual(a, b) })
	ui.Dynamic(func() {
		state.Get()
		d.renderPluginSettingsContent(k)
	})
}

func (d *viewState) renderPluginSettingsContent(k desktopkit.Kit) {
	l := d.live
	cfg := d.pluginConfigForEdit()
	pending := false
	for _, key := range l.config.RestartRequired {
		if key == "plugins" || strings.HasPrefix(key, "plugins.") {
			pending = true
		}
	}
	p := &d.pluginSettings
	external, externalSelected := d.installedExternalPlugin(p.id)

	if p.id == "" {
		switch p.view {
		case "order":
			d.pluginsOrderView(k, cfg)
			return
		case "advanced":
			d.pluginsAdvancedView(k, cfg)
			return
		default:
			d.marketplaceWorkspace(k)
			return
		}
	}
	entry, foundBuiltin := builtinPluginByID(p.id)
	if !foundBuiltin {
		if externalSelected {
			d.externalPluginDetail(k, external, cfg)
			return
		}
		d.marketplaceWorkspace(k)
		return
	}
	enabled := cfg.PluginEnabled(entry.id)
	text, tone := d.builtinPluginStatus(pending, enabled)
	d.builtinPluginHeader(k, entry, enabled, text, tone)
	instance := cfg.Plugins.Instances[p.id]

	events := "—"
	if len(entry.events) > 0 {
		events = strings.Join(entry.events, ", ")
	}

	pluginFactStrip(k, []pluginFactCell{
		{label: d.tr("能力"), value: d.join(entry.capabilities)},
		{label: d.tr("流水线阶段"), value: entry.stage},
		{label: d.tr("订阅事件"), value: events, monospace: true},
	})

	if entry.zeroConfig {

		pluginZeroConfigCard(
			k,
			d.tr("开箱即用 · 无需配置"),
			d.tr("启用后，在剪贴板历史中右键图片条目即可使用「导出」动作将其原样保存为本地文件。"),
		)
		return
	}

	if p.id == "builtin.tailcat" {
		d.syncPluginPolicy(k, p.id, cfg)
		return
	}
	if p.id == builtinpreview.ID {
		d.smartPreviewSettings(k, cfg, instance)
		return
	}
	if p.id == builtinsecurity.ID {
		d.securityGuardSettings(k, cfg, instance)
		return
	}

	k.SettingsGroup(desktopkit.SettingsGroupProps{Title: d.tr("分类策略"), Footer: d.tr("以下策略保存后立即生效，仍受全局同步设置限制。")}, func() {
		// One choice for inheritance and both overrides, as in the prototype.
		global := d.tr("继续处理")
		if cfg.Plugins.OnError == "block_sync" {
			global = d.tr("禁止同步此条目")
		}
		policy := instance.OnError
		if policy == "" {
			policy = "inherit"
		}
		k.SettingsRow(desktopkit.SettingsRowProps{Label: d.tr("处理失败时"), Description: d.tr("重启后生效。")}, nil, func() {
			items := []desktopkit.SelectItem{
				{Value: "inherit", Label: fmt.Sprintf(d.tr("跟随全局（%s）"), global)},
				{Value: "continue", Label: d.tr("继续处理")},
				{Value: "block_sync", Label: d.tr("禁止同步此条目")},
			}
			d.pluginSelect(policy, d.tr("处理失败时"), items, func(next string) {
				cfg := d.pluginConfigForEdit()
				instance := cfg.Plugins.Instances[entry.id]
				instance.OnError = ""
				if next != "inherit" {
					instance.OnError = next
				}
				cfg.Plugins.Instances[entry.id] = instance
				d.savePluginConfig(cfg)
			}, k)

		}).Key("failure")
	}).Key("plugin-detail-" + p.id)
	d.classificationRules(k, cfg, instance)
}

func (d *viewState) builtinPluginStatus(pending, enabled bool) (string, desktopkit.StatusTone) {
	switch {
	case pending:
		return d.tr("需要重启"), desktopkit.StatusWarning
	case enabled:
		return d.tr("已启用"), desktopkit.StatusPositive
	}
	return d.tr("已停用"), desktopkit.StatusNeutral
}

func (d *viewState) builtinPluginHeader(k desktopkit.Kit, entry builtinPluginEntry, enabled bool, text string, tone desktopkit.StatusTone) {
	l := d.live
	name := d.tr(entry.name)
	statusColor := desktopkit.TagColor("gray")
	switch tone {
	case desktopkit.StatusPositive:
		statusColor = "green"
	case desktopkit.StatusWarning, desktopkit.StatusCritical:
		statusColor = "orange"
	}
	var actions func()
	if entry.id != "builtin.tailcat" {
		actions = func() {
			on := ui.NewSignal(enabled)
			k.Switch(on, desktopkit.SwitchProps{Label: d.tr("启用") + name}).Key("header-enable").
				Disabled(d.pluginBusy).OnChange(func() {
				if l.busy {
					on.Set(d.live.config.Config.PluginEnabled(entry.id))
					return
				}
				next := d.pluginConfigForEdit()
				value := on.Peek()
				current := next.Plugins.Instances[entry.id]
				current.Enabled = &value
				next.Plugins.Instances[entry.id] = current
				d.savePluginConfig(next)
				d.publishView()
			})
		}
	}

	pluginDetailHeaderCard(
		k,
		entry.icon,
		entry.tone,
		nil,
		name,
		d.tr(entry.description),
		[]pluginHeaderBadge{
			{text: d.tr("内置"), color: "gray"},
			{text: text, color: statusColor},
		},
		actions,
	)
}

func (d *viewState) join(items []string) string {
	out := make([]string, len(items))
	for i, v := range items {
		out[i] = d.tr(v)
	}
	return strings.Join(out, " · ")
}

func (d *viewState) pluginSelect(initial, label string, items []desktopkit.SelectItem, change func(string), k desktopkit.Kit) ui.Element {
	value := ui.NewSignal(initial)
	return k.Select(desktopkit.SelectProps{Label: label, Value: value, Items: items}).Disabled(d.pluginBusy).
		OnChange(func() {
			if d.live.busy {
				value.Set(initial)
				return
			}
			change(value.Peek())
			d.publishView()
		})
}

func (d *viewState) syncPluginPolicy(k desktopkit.Kit, id string, cfg config.Config) {
	l := d.live
	p := &d.pluginSettings
	instance := cfg.Plugins.Instances[id]
	update := func(change func(*config.Instance)) {
		next := d.pluginConfigForEdit()
		current := next.Plugins.Instances[id]
		change(&current)
		next.Plugins.Instances[id] = current
		d.savePluginConfig(next)
	}
	toggle := func(key, label, desc string, current *bool, change func(*config.Instance, *bool)) {
		k.SettingsRow(desktopkit.SettingsRowProps{Label: d.tr(label), Description: d.tr(desc)}, nil, func() {
			initial := current == nil || *current
			on := ui.NewSignal(initial)
			k.Switch(on, desktopkit.SwitchProps{Label: d.tr(label)}).Disabled(d.pluginBusy).Style(s.Disabled(s.Opacity(.5))).OnChange(func() {
				if l.busy {
					on.Set(initial)
					return
				}
				value := on.Peek()
				update(func(next *config.Instance) { change(next, &value) })
			})
		}).Key(key)
	}
	hasPluginThreshold := id != string(engineapi.BackendTailcat)
	if hasPluginThreshold && (p.revision != l.config.Revision || p.thresholdID != id) {
		p.revision, p.thresholdID = l.config.Revision, id
		p.threshold = strconv.FormatFloat(float64(instance.Sync.AutoFileMaxBytes)/(1<<20), 'f', -1, 64)
		p.thresholdError = ""
	}
	k.SettingsGroup(desktopkit.SettingsGroupProps{Title: d.tr("同步策略")}, func() {
		toggle("text", "同步文本", "允许此后端发送和接收文本。", instance.Sync.Text, func(next *config.Instance, on *bool) { next.Sync.Text = on })
		toggle("images", "同步图片", "允许此后端发送和接收图片。", instance.Sync.Images, func(next *config.Instance, on *bool) { next.Sync.Images = on })
		toggle("files", "同步文件与文件夹", "文件夹作为完整内容传输。自动同步目录仍由全局同步设置控制。", instance.Sync.Files, func(next *config.Instance, on *bool) { next.Sync.Files = on })
		if !hasPluginThreshold {
			return
		}
		label := d.tr("自动文件传输阈值（MB）")
		k.SettingsRow(desktopkit.SettingsRowProps{Label: label, Description: d.tr("0 表示不增加限制。逐个文件检查。任一文件超限时跳过整次自动发送。主动发送不受此阈值限制。") + " " + d.tr("输入后按回车保存。")}, nil, func() {
			draft := ui.NewSignal(p.threshold)
			errText := ui.NewSignal(d.tr(p.thresholdError))
			ui.Box().Key("threshold-box").Style(s.Width(180)).Children(func() {
				field := k.TextField(desktopkit.TextFieldProps{Label: label, Value: draft, OnEdit: func(text string) { p.threshold = text }, OnSubmit: func() {
					if l.busy {
						return
					}
					value, err := strconv.ParseInt(strings.TrimSpace(draft.Peek()), 10, 64)
					if err != nil || value < 0 || value > 4096 {
						p.thresholdError = "请输入 0 到 4096 之间的整数。"
						errText.Set(d.tr(p.thresholdError))
						return
					}
					p.thresholdError = ""
					errText.Set("")
					update(func(next *config.Instance) { next.Sync.AutoFileMaxBytes = config.Size(value * (1 << 20)) })
				}})
				field.Input.Disabled(d.pluginBusy).Error(errText)
			})
		}).Key("threshold")
	}).Key("plugin-detail-" + id)
}
