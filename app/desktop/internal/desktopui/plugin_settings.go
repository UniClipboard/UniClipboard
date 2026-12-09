package desktopui

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/engine"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/plugins/builtinexport"
	"github.com/uniclipboard/unic/internal/plugins/builtinpreview"
	"github.com/uniclipboard/unic/internal/plugins/builtinsecurity"
)

// Built-in settings are host policy, not plugin-specific Schema fields.
// Keep draft text separate from the authoritative service snapshot.
type builtinPluginSettings struct {
	id, revision, threshold, thresholdError string
	instanceName                            string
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
	{id: "builtin.tailcat", name: "Tailcat 同步", description: "在已配对设备间点对点同步剪贴板，支持文本、图片、文件与文件夹。", icon: desktopkit.IconRetry, tone: "teal", stage: "Sync", capabilities: []string{"同步后端"}},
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

func (d *viewState) pluginsToolbarActions(c *ui.Context, k desktopkit.Kit) {
	l := d.live
	p := &d.pluginSettings
	if k.ToolbarQuietButton(c.Key("tb-refresh-marketplace"), d.tr("检查更新"), desktopkit.ToolbarQuietButtonProps{
		Icon:     desktopkit.IconRetry,
		Busy:     l.marketplaceLoading,
		Disabled: l.marketplaceLoading,
	}).Clicked() {
		d.ensureMarketplaceLoaded(true)
	}
	_, cmd := k.ToolbarIconMenu(c.Key("tb-plugin-more"), desktopkit.ToolbarIconMenuProps{
		Label: d.tr("更多"),
		Icon:  desktopkit.IconMore,
		Items: []desktopkit.MenuEntry{
			{ID: "manual", Label: d.tr("从链接手动安装"), Icon: desktopkit.IconLink},
			{ID: "order", Label: d.tr("执行顺序"), Icon: desktopkit.IconList},
			{ID: "advanced", Label: d.tr("高级设置"), Icon: desktopkit.IconSettings},
		},
	})
	switch cmd {
	case "order":
		p.id = ""
		p.view = "order"
	case "advanced":
		p.id = ""
		p.view = "advanced"
	case "manual":
		p.manualOpen = true
		p.installError = ""
	}
}

func pluginIconColors(k desktopkit.Kit, tone string) (bg, border, fg ui.Color) {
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

func pluginIconTile(c *ui.Context, k desktopkit.Kit, icon desktopkit.IconName, tone string, size float32, image ui.ImageSource) {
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
	ui.Box(c).Size(size, size).Shrink(0).Radius(radius).Background(bg).Border(1, border).Center().Children(func() {
		if image != nil {
			inset := float32(6)
			if size <= 32 {
				inset = 4
			}
			ui.Image(c.Key("ico-image"), image).Size(size-inset, size-inset).Fit(ui.Contain).Radius(radius - 2).AccessHidden(true)
			return
		}
		k.Icon(c.Key("ico"), icon, iconSize).TextColor(fg)
	})
}

// pluginSidebarIcon renders an 18x18 sidebar icon honoring the plugin's own spec icon
// (spec PNG image first, falling back to spec glyph inside a subtle tinted tile).
func pluginSidebarIcon(c *ui.Context, k desktopkit.Kit, icon desktopkit.IconName, tone string, image ui.ImageSource, muted bool) {
	if image != nil {
		img := ui.Image(c.Key("img"), image).Size(18, 18).Fit(ui.Contain).Radius(5).Shrink(0).AccessHidden(true)
		if muted {
			img.Opacity(0.55)
		}
		return
	}
	bg, _, fg := pluginIconColors(k, tone)
	box := ui.Box(c.Key("tile")).Size(18, 18).Shrink(0).Radius(5).Background(bg).Center().AccessHidden(true)
	if muted {
		box.Opacity(0.55)
	}
	box.Children(func() {
		k.Icon(c.Key("ico"), icon, 12).TextColor(fg)
	})
}

type pluginHeaderBadge struct {
	text  string
	color desktopkit.TagColor
}

// pluginDetailHeaderCard renders the unified 14px-radius entity header card matching prototype/plugins-redesign.html.
func pluginDetailHeaderCard(c *ui.Context, k desktopkit.Kit, icon desktopkit.IconName, tone string, image ui.ImageSource, title, desc string, badges []pluginHeaderBadge, actions func()) {
	ui.Row(c).Padding(18, 20).Radius(14).Background(deviceCardBg(k)).Border(1, deviceCardBorder(k)).Gap(16).AlignItems(ui.Start).Children(func() {
		pluginIconTile(c.Key("ico"), k, icon, tone, 44, image)
		ui.Column(c.Key("meta")).Grow(1).MinWidth(0).Gap(5).Children(func() {
			ui.Row(c.Key("title-row")).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
				k.Text(c.Key("title"), title, desktopkit.TextProps{Role: desktopkit.RoleTitle, Emphasized: true})
				for i, b := range badges {
					if b.text == "" {
						continue
					}
					k.Tag(c.Key(fmt.Sprintf("b-%d", i)), b.text, desktopkit.TagProps{Color: b.color})
				}
			})
			if desc != "" {
				k.Text(c.Key("desc"), desc, secondary)
			}
		})
		if actions != nil {
			ui.Row(c.Key("actions")).Gap(8).AlignItems(ui.Center).Shrink(0).Padding(2, 0, 0, 0).Children(actions)
		}
	})
}

type pluginFactCell struct {
	label     string
	value     string
	monospace bool
}

// pluginFactStrip renders the 3-column metadata strip matching .fact-strip in prototype/plugins-redesign.html.
func pluginFactStrip(c *ui.Context, k desktopkit.Kit, cells []pluginFactCell) {
	if len(cells) == 0 {
		return
	}
	ui.Row(c).Radius(12).Background(deviceCardBg(k)).Border(1, deviceCardBorder(k)).AlignItems(ui.Stretch).Children(func() {
		for i, cell := range cells {
			if i > 0 {
				ui.Box(c.Key(fmt.Sprintf("div-%d", i))).Width(1).Shrink(0).Background(k.Color("separator-border"))
			}
			ui.Column(c.Key(fmt.Sprintf("cell-%d", i))).Grow(1).Basis(0).MinWidth(0).Padding(11, 14).Gap(3).Children(func() {
				k.Text(c.Key("l"), cell.label, footnote)
				props := desktopkit.TextProps{Emphasized: true}
				if cell.monospace {
					props.Monospace = true
					props.Role = desktopkit.RoleCaption
				}
				k.Text(c.Key("v"), cell.value, props)
			})
		}
	})
}

// pluginZeroConfigCard renders the green check zero-config info card matching .zero-config-box in prototype/plugins-redesign.html.
func pluginZeroConfigCard(c *ui.Context, k desktopkit.Kit, title, desc string) {
	ui.Row(c).Padding(16, 18).Radius(12).Background(deviceCardBg(k)).Border(1, deviceCardBorder(k)).Gap(14).AlignItems(ui.Center).Children(func() {
		ui.Box(c.Key("ico")).Size(36, 36).Shrink(0).Radius(10).Background(k.Color("notification-success-background")).Center().AccessHidden(true).Children(func() {
			k.Icon(c.Key("chk"), desktopkit.IconCheck, 16).TextColor(k.Color("notification-success-foreground"))
		})
		ui.Column(c.Key("body")).Grow(1).MinWidth(0).Gap(2).Children(func() {
			k.Text(c.Key("t"), title, desktopkit.TextProps{Emphasized: true})
			k.Text(c.Key("d"), desc, secondary)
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

func (d *viewState) builtinPluginsContent(c *ui.Context, k desktopkit.Kit) {
	l := d.live
	d.ensureMarketplaceLoaded(false)
	cfg := l.config.Config
	// Instances is a map in an otherwise value-copied Config. Never mutate the
	// service snapshot or the pointer fields while an asynchronous save is pending.
	cfg.Plugins.Instances = maps.Clone(cfg.Plugins.Instances)
	if cfg.Plugins.Instances == nil {
		cfg.Plugins.Instances = map[string]config.Instance{}
	}
	pending := false
	for _, key := range l.config.RestartRequired {
		if key == "plugins" || strings.HasPrefix(key, "plugins.") {
			pending = true
		}
	}
	p := &d.pluginSettings
	external, externalSelected := d.installedExternalPlugin(p.id)
	status := func(id string) (string, desktopkit.StatusTone) {
		switch {
		case pending:
			return d.tr("需要重启"), desktopkit.StatusWarning
		case cfg.PluginEnabled(id):
			return d.tr("已启用"), desktopkit.StatusPositive
		}
		return d.tr("已停用"), desktopkit.StatusNeutral
	}
	defer func() {
		d.pluginManualInstallDialog(c, k)
		d.pluginConfirmDialogs(c, k)
	}()

	if p.id == "" {
		switch p.view {
		case "order":
			d.pluginsOrderView(c, k, cfg)
			return
		case "advanced":
			d.pluginsAdvancedView(c, k, cfg)
			return
		default:
			d.pluginsMarketplaceWorkspace(c, k)
			return
		}
	}
	entry, foundBuiltin := builtinPluginByID(p.id)
	if !foundBuiltin {
		if externalSelected {
			d.externalPluginDetail(c, k, external, cfg)
			return
		}
		p.id = ""
		p.view = "marketplace"
		p.form = nil
		return
	}
	name := d.tr(entry.name)
	text, tone := status(entry.id)
	statusColor := desktopkit.TagColor("gray")
	switch tone {
	case desktopkit.StatusPositive:
		statusColor = "green"
	case desktopkit.StatusWarning, desktopkit.StatusCritical:
		statusColor = "orange"
	}
	enabled := cfg.PluginEnabled(entry.id)
	instance := cfg.Plugins.Instances[p.id]
	var actions func()
	if entry.id != "builtin.tailcat" {
		actions = func() {
			if k.Switch(c.Key("header-enable"), &enabled, desktopkit.SwitchProps{
				Label:    d.tr("启用") + name,
				Disabled: l.showBusy(),
			}).Changed() && !l.busy {
				instance.Enabled = &enabled
				cfg.Plugins.Instances[entry.id] = instance
				d.saveLiveConfig(cfg)
			}
		}
	}

	pluginDetailHeaderCard(
		c.Key("plugin-header"),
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

	events := "—"
	if len(entry.events) > 0 {
		events = strings.Join(entry.events, ", ")
	}
	pluginFactStrip(c.Key("plugin-facts"), k, []pluginFactCell{
		{label: d.tr("能力"), value: d.join(entry.capabilities)},
		{label: d.tr("流水线阶段"), value: entry.stage},
		{label: d.tr("订阅事件"), value: events, monospace: true},
	})

	if entry.zeroConfig {
		pluginZeroConfigCard(
			c.Key("plugin-zero-config"),
			k,
			d.tr("开箱即用 · 无需配置"),
			d.tr("启用后，在剪贴板历史中右键图片条目即可使用「导出」动作将其原样保存为本地文件。"),
		)
		return
	}

	if p.id == "builtin.tailcat" {
		d.syncPluginPolicy(c, k, p.id, cfg)
		return
	}
	if p.id == builtinpreview.ID {
		d.smartPreviewSettings(c, k, cfg, instance)
		return
	}
	if p.id == builtinsecurity.ID {
		d.securityGuardSettings(c, k, cfg, instance)
		return
	}

	changed := false
	k.SettingsGroup(c.Key("plugin-detail-"+p.id), desktopkit.SettingsGroupProps{Title: d.tr("分类策略"), Footer: d.tr("以下策略保存后立即生效，仍受全局同步设置限制。")}, func() {
		// One choice for inheritance and both overrides, as in the prototype.
		global := d.tr("继续处理")
		if cfg.Plugins.OnError == "block_sync" {
			global = d.tr("禁止同步此条目")
		}
		policy := instance.OnError
		if policy == "" {
			policy = "inherit"
		}
		k.SettingsRow(c.Key("failure"), desktopkit.SettingsRowProps{Label: d.tr("处理失败时"), Description: d.tr("重启后生效。")}, nil, func() {
			items := []desktopkit.SelectItem{
				{Value: "inherit", Label: fmt.Sprintf(d.tr("跟随全局（%s）"), global)},
				{Value: "continue", Label: d.tr("继续处理")},
				{Value: "block_sync", Label: d.tr("禁止同步此条目")},
			}
			if k.Select(c, desktopkit.SelectProps{Label: d.tr("处理失败时"), Value: &policy, Items: items, Disabled: l.showBusy()}).Changed && !l.busy {
				instance.OnError = policy
				if policy == "inherit" {
					instance.OnError = ""
				}
				changed = true
			}
		})
	})
	if changed {
		cfg.Plugins.Instances[p.id] = instance
		d.saveLiveConfig(cfg)
	}
	d.classificationRules(c, k, cfg, instance)
}

func (d *viewState) join(items []string) string {
	out := make([]string, len(items))
	for i, v := range items {
		out[i] = d.tr(v)
	}
	return strings.Join(out, " · ")
}

func (d *viewState) syncPluginPolicy(c *ui.Context, k desktopkit.Kit, id string, cfg config.Config) {
	l := d.live
	p := &d.pluginSettings
	instance := cfg.Plugins.Instances[id]
	changed := false
	toggle := func(key, label, desc string, on *bool) {
		k.SettingsRow(c.Key(key), desktopkit.SettingsRowProps{Label: d.tr(label), Description: d.tr(desc)}, nil, func() {
			if k.Switch(c, on, desktopkit.SwitchProps{Label: d.tr(label), Disabled: l.showBusy()}).Changed() && !l.busy {
				changed = true
			}
		})
	}
	name := d.tr("同步策略")

	hasPluginThreshold := id != string(engine.BackendTailcat)
	if hasPluginThreshold && p.revision != l.config.Revision {
		p.revision = l.config.Revision
		p.threshold = strconv.FormatFloat(float64(instance.Sync.AutoFileMaxBytes)/(1<<20), 'f', -1, 64)
		p.thresholdError = ""
	}
	k.SettingsGroup(c.Key("plugin-detail-"+p.id), desktopkit.SettingsGroupProps{Title: name}, func() {
		on := func(v *bool) bool { return v == nil || *v }
		text, images, files := on(instance.Sync.Text), on(instance.Sync.Images), on(instance.Sync.Files)
		toggle("text", "同步文本", "允许此后端发送和接收文本。", &text)
		toggle("images", "同步图片", "允许此后端发送和接收图片。", &images)
		toggle("files", "同步文件与文件夹", "文件夹作为完整内容传输。自动同步目录仍由全局同步设置控制。", &files)
		if changed {
			instance.Sync.Text = &text
			instance.Sync.Images = &images
			instance.Sync.Files = &files
		}
		if !hasPluginThreshold {
			return
		}
		k.SettingsRow(c.Key("threshold"), desktopkit.SettingsRowProps{Label: d.tr("自动文件传输阈值（MB）"), Description: d.tr("0 表示不增加限制。逐个文件检查。任一文件超限时跳过整次自动发送。主动发送不受此阈值限制。") + " " + d.tr("输入后按回车保存。")}, nil, func() {
			field := k.TextField(c, desktopkit.TextFieldProps{Label: d.tr("自动文件传输阈值（MB）"), Value: &p.threshold, Disabled: l.showBusy(), Error: d.tr(p.thresholdError)})
			if field.Submitted && !l.busy {
				value, err := strconv.ParseInt(strings.TrimSpace(p.threshold), 10, 64)
				if err != nil || value < 0 || value > 4096 {
					p.thresholdError = "请输入 0 到 4096 之间的整数。"
				} else {
					p.thresholdError = ""
					instance.Sync.AutoFileMaxBytes = config.Size(value * (1 << 20))
					changed = true
				}
			}
		})
	})
	if changed {
		cfg.Plugins.Instances[id] = instance
		d.saveLiveConfig(cfg)
	}
}
