package desktopui

import (
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/keycap"
	"github.com/uniclipboard/unic/app/desktop/internal/nativekey"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	"github.com/uniclipboard/unic/internal/downloadproxy"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

// showQuickPanelPositionSetting gates the Quick Panel placement selector to
// platforms that support following a text caret.
var showQuickPanelPositionSetting = runtime.GOOS == "windows" || runtime.GOOS == "darwin"

func (d *viewState) liveSettingsContent(k desktopkit.Kit, page string) {
	if page == "quickPanel" || page == "sync" {
		d.groupedSettings(k, page)
		return
	}
	ui.DynamicOn(d.viewRevision().Get, func(_ uint64) { d.renderLiveSettingsContent(k, page) })
}

func (d *viewState) renderLiveSettingsContent(k desktopkit.Kit, page string) {
	l := d.live
	if !l.loaded {
		k.Text(d.tr("正在读取设置…"), secondary)
		return
	}
	cfg := l.config.Config
	cfg.History.ExcludedTags = slices.Clone(cfg.History.ExcludedTags)
	save := func() {
		d.saveLiveConfig(cfg)
		d.publishView()
	}
	switch page {
	case "appearance":
		d.liveAppearanceContent(k, &cfg, save)

	case "external-api":
		d.liveExternalAPISettings(k, &cfg, save)

	case "diagnostics":
		d.diagnosticsSettings(k, &cfg, save)

	case "developer":
		d.developerSettings(k, &cfg, save)

	case "plugins":
		d.builtinPluginsContent(k)

	case "cloud":
		d.cloudSettingsContent(k, &cfg)

	case "storage":
		d.storageSettings(k, &cfg, save)

	case "shortcuts":
		d.editShortcuts(k, &cfg, save)

	case "notifications":
		d.notificationSettingsContent(k, &cfg, save)

	case "about":
		d.aboutContent(k)

	default:
		k.ContentUnavailable(desktopkit.ContentUnavailableProps{Title: d.tr("此设置暂不可用"), Description: d.tr("当前版本尚不支持此设置。")}, nil)
	}
}

func liveSettingsGroup(k desktopkit.Kit, id, title string, body func()) {
	k.SettingsGroup(desktopkit.SettingsGroupProps{Title: title}, body).Key(id)
}

func (d *viewState) liveSettingsToggle(k desktopkit.Kit, save func(), id, label, desc string, value *bool, dim, disabled bool) {
	l := d.live
	k.SettingsRow(desktopkit.SettingsRowProps{Label: label, Description: desc, Dim: dim}, nil, func() {
		k.Switch(settingsValue(*value, func(next bool) {
			if l.busy {
				return
			}
			*value = next
			save()
		}), desktopkit.SwitchProps{Label: label, Disabled: l.showBusy() || disabled})
	}).Key(id)
}

func (d *viewState) liveSettingsNumber(k desktopkit.Kit, save func(), id, label, desc string, value *int, values []int, unit string, dim, disabled bool) {
	l := d.live
	k.SettingsRow(desktopkit.SettingsRowProps{Label: label, Description: desc, Dim: dim}, nil, func() {
		opts := []desktopkit.SelectItem{}
		if !slices.Contains(values, *value) {
			values = append(slices.Clone(values), *value)
		}
		for _, n := range values {
			text := fmt.Sprintf("%d %s", n, unit)
			if n == 0 {
				text = d.tr("无限制")
			}
			opts = append(opts, desktopkit.SelectItem{Value: strconv.Itoa(n), Label: text})
		}
		v := strconv.Itoa(*value)
		k.Select(desktopkit.SelectProps{Label: label, Value: settingsValue(v, func(next string) {
			if l.busy {
				return
			}
			v = next
			*value, _ = strconv.Atoi(v)
			save()
		}), Items: opts, Disabled: l.showBusy() || disabled})
	}).Key(id)
}

func (d *viewState) generalSettings(k desktopkit.Kit) {
	revision := d.viewRevision()
	ui.DynamicOn(func() bool {
		revision.Get()
		return d.live.loaded
	}, func(loaded bool) {
		if !loaded {
			k.Text(d.tr("正在读取设置…"), secondary)
			return
		}
		// Keep the language picker and its popover mounted across unrelated refreshes.
		type languageAndDeviceView struct {
			language, deviceName string
			showBusy             bool
		}
		ui.DynamicOn(func() languageAndDeviceView {
			revision.Get()
			return languageAndDeviceView{
				language: d.currentLanguage(), deviceName: d.deviceName, showBusy: d.live.showBusy(),
			}
		}, func(_ languageAndDeviceView) { d.languageAndDeviceSettings(k) })
		d.startupSettings(k)
		ui.DynamicOn(revision.Get, func(_ uint64) { d.cliInstallSettingsGroup(k) })
		d.downloadProxySettings(k)
	})
}

// Keep drafts mounted when unrelated service snapshots arrive.
func (d *viewState) downloadProxySettings(k desktopkit.Kit) {
	type preference struct{ value, language string }
	ui.DynamicOn(func() preference {
		d.viewRevision().Get()
		return preference{d.live.config.Config.Desktop.DownloadProxy, d.currentLanguage()}
	}, func(p preference) {
		value := p.value
		if value == downloadproxy.Automatic {
			value = ""
		}
		draft := ui.NewSignal(value)
		var validationToast string
		clearError := func(string) {
			if validationToast != "" {
				d.toastDismiss(validationToast)
				validationToast = ""
			}
		}
		save := func() {
			if d.live.busy {
				return
			}
			next := strings.TrimSpace(draft.Peek())
			if next == "" {
				next = downloadproxy.Automatic
			}
			if downloadproxy.Validate(next) != nil {
				clearError("")
				validationToast = d.toastError(d.tr("请输入 HTTP 或 SOCKS5 代理地址和端口。请勿包含账号或密码。"))
				return
			}
			cfg := d.live.config.Config
			if cfg.Desktop.DownloadProxy == next {
				return
			}
			cfg.Desktop.DownloadProxy = next
			d.saveLiveConfig(cfg)
			d.publishView()
		}
		liveSettingsGroup(k, "downloads", d.tr("网络"), func() {
			label := d.tr("下载代理")
			k.SettingsRow(desktopkit.SettingsRowProps{Label: label, Description: d.tr("仅用于插件市场和应用更新。支持 HTTP 和 SOCKS5，留空使用自动设置。")}, nil, func() {
				ui.Box().Key("download-proxy-address").Style(s.Width(215)).Children(func() {
					k.TextField(desktopkit.TextFieldProps{Label: label, Value: draft, Placeholder: d.tr("自动"), MaxLength: 512, OnEdit: clearError, OnSubmit: save})
				})
				k.Button(d.tr("保存"), desktopkit.ButtonProps{Variant: desktopkit.Primary}).Key("save-download-proxy").OnClick(save)
			}).Key("download-proxy")
		})
	})
}

func (d *viewState) languageAndDeviceSettings(k desktopkit.Kit) {
	l := d.live
	liveSettingsGroup(k, "language-device", d.tr("语言与设备"), func() {
		d.languageRow(k)
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("设备名称"),
			Description: d.tr("其他已配对设备将看到此名称，按回车保存。"),
		}, nil, func() {
			ui.Box().Key("device-name-box").Style(s.Width(220)).Children(func() {
				k.TextField(settingsDraft(&d.deviceName, desktopkit.TextFieldProps{Label: d.tr("设备名称"), OnSubmit: func() {
					if !l.busy && strings.TrimSpace(d.deviceName) != "" {
						cfg := l.config.Config
						cfg.DeviceName = strings.TrimSpace(d.deviceName)
						d.saveLiveConfig(cfg)
						d.publishView()
					}
				}}))
			})
		}).Key("device-name")
	})
}

type startupSettingsView struct {
	mode, language, loginMessage          string
	launchAtLogin, startInBackground      bool
	hasLoginStatus, loginEnabled          bool
	busy, canStopService, stoppingService bool
}

func (d *viewState) startupSettings(k desktopkit.Kit) {
	l := d.live
	// Retain the controls through unrelated view publications so a press
	// and its release reach the same switch.
	ui.DynamicOn(func() startupSettingsView {
		d.viewRevision().Get()
		cfg := l.config.Config.Desktop
		state := startupSettingsView{
			mode: cfg.Mode, language: d.currentLanguage(),
			launchAtLogin: cfg.LaunchAtLogin, startInBackground: cfg.StartInBackground,
			busy: l.showBusy(), canStopService: l.stopServiceAndQuit != nil, stoppingService: l.stoppingService,
		}
		if l.loginStatus != nil {
			state.hasLoginStatus = true
			state.loginEnabled, state.loginMessage = l.loginStatus()
		}
		return state
	}, func(state startupSettingsView) {
		d.renderStartupSettings(k, state)
	})
}

func (d *viewState) renderStartupSettings(k desktopkit.Kit, state startupSettingsView) {
	l := d.live
	save := func() {
		cfg := l.config.Config
		cfg.Desktop.Mode = state.mode
		cfg.Desktop.LaunchAtLogin = state.launchAtLogin
		cfg.Desktop.StartInBackground = state.startInBackground
		d.saveLiveConfig(cfg)
		d.publishView()
	}
	var startupTrailing func()
	if state.hasLoginStatus {
		startupTrailing = func() {
			if state.loginEnabled {
				settingsPill(k, d.tr("系统登录启动已开启"), desktopkit.StatusPositive, true, false)
			} else {
				settingsPill(k, d.tr("系统登录启动已关闭"), desktopkit.StatusNeutral, true, false)
			}
		}
	}
	k.SettingsGroup(desktopkit.SettingsGroupProps{
		Title:    d.tr("启动与运行模式"),
		Trailing: startupTrailing,
	}, func() {
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("运行模式"),
			Description: d.tr("常规模式关闭主窗口后保留托盘与同步服务；轻量模式仅保留后台同步服务。"),
		}, nil, func() {
			k.Select(desktopkit.SelectProps{
				Label: d.tr("运行模式"),
				Value: settingsValue(state.mode, func(next string) {
					if l.busy {
						return
					}
					state.mode = next
					save()
				}),
				Disabled: state.busy,
				Items: []desktopkit.SelectItem{
					{Value: "normal", Label: d.tr("常规模式")},
					{Value: "lightweight", Label: d.tr("轻量模式")},
				},
			})
		}).Key("mode")
		d.liveSettingsToggle(k, save, "startup", d.tr("登录时启动"), d.tr("登录操作系统后自动启动 Unic。"), &state.launchAtLogin, false, false)
		lightweight := state.mode == "lightweight"
		d.liveSettingsToggle(k, save, "background", d.tr("后台启动"), d.tr("仅控制常规模式的登录启动；手动点击应用图标始终打开主窗口。"), &state.startInBackground, lightweight, lightweight)
		d.loginStatusSettingsNotice(k, state.hasLoginStatus, state.loginEnabled, state.launchAtLogin, state.loginMessage)
		d.stopServiceSettingsRow(k)
	}).Key("startup")
}

func (d *viewState) loginStatusSettingsNotice(k desktopkit.Kit, hasLoginStatus, loginEnabled, launchAtLogin bool, loginMsg string) {
	l := d.live
	if hasLoginStatus && (loginEnabled != launchAtLogin || loginMsg != "") {
		msg := loginMsg
		if msg == "" {
			msg = d.tr("系统登录注册状态与配置不一致，可重新应用。")
		}

		settingsFooterBar(k, msg, true, func() {
			k.Button(d.tr("重新应用登录启动设置"), desktopkit.ButtonProps{
				Size:     desktopkit.SizeSmall,
				Disabled: l.showBusy(),
			}).Key("retry-login").OnClick(func() {
				if l.busy || l.retryLogin == nil {
					return
				}
				defer d.publishView()
				l.retryLogin()
			})
		})
	}
}

func (d *viewState) stopServiceSettingsRow(k desktopkit.Kit) {
	l := d.live

	if l.stopServiceAndQuit != nil {
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("后台同步服务"),
			Description: d.tr("停止后台同步服务（unicd）并退出应用。"),
		}, nil, func() {
			k.Button(d.tr("停止服务并退出"), desktopkit.ButtonProps{
				Variant:  desktopkit.Destructive,
				Size:     desktopkit.SizeSmall,
				Disabled: l.showBusy() || l.stoppingService,
				Busy:     l.stoppingService,
			}).Key("stop").OnClick(func() {
				if l.showBusy() || l.stoppingService {
					return
				}
				defer d.publishView()
				d.requestStopServiceAndQuit()
			})
		}).Key("stop-service")
	}
}

func (d *viewState) syncSettings(k desktopkit.Kit, cfg *config.Config, save func()) {
	l := d.live
	liveSettingsGroup(k, "sync", d.tr("同步行为"), func() {
		if l.clipboardUnavailable != nil && l.clipboardUnavailable() {
			settingsNoteRow(k, d.tr("此桌面会话不支持后台剪贴板监听。仍可手动复制历史内容。"))
		}
		d.liveSettingsToggle(k, save, "enabled", d.tr("启用同步"), d.tr("控制所有同步后端的发送与接收。"), &cfg.Sync.Enabled, false, false)
		dim := !cfg.Sync.Enabled
		d.liveSettingsToggle(k, save, "automatic", d.tr("自动同步"), d.tr("复制内容后自动发送给已授权设备。"), &cfg.Sync.Automatic, dim, false)
		d.liveSettingsToggle(k, save, "lan-direct", d.tr("局域网直传"), d.tr("在局域网内与已授权设备同步剪贴板或发送大文件。"), &cfg.Sync.LanDirect.Enabled, dim, false)
		d.liveSettingsToggle(k, save, "restore", d.tr("使用历史时同步"), d.tr("再次应用本机历史条目后发送一次。"), &cfg.Sync.OnRestore, dim, false)
		d.liveSettingsToggle(k, save, "files", d.tr("同步文件"), d.tr("允许在设备之间发送和接收文件。"), &cfg.Sync.Files, dim, false)
		d.liveSettingsToggle(k, save, "directoryAutomatic", d.tr("自动同步目录"), d.tr("默认关闭。开启后，每次复制目录都会扫描并发送。"), &cfg.Sync.Directories.Automatic, dim, false)
		if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
			settingsNoteRow(k, d.tr("此平台无法识别同一路径的重复复制。请使用主动发送。"))
		}
	})
}

func (d *viewState) developerTransportSummary(cfg *config.Config) (string, desktopkit.StatusTone) {
	tp := cfg.Sync.TransportPolicy
	if !tp.Enabled {
		return d.tr("默认路由"), desktopkit.StatusNeutral
	}
	if tp.Cloud && !cfg.Sync.Relay.Enabled && !tp.P2P && !tp.LanDirect {
		return d.tr("云中继未启用"), desktopkit.StatusWarning
	}
	parts := make([]string, 0, 3)
	if tp.P2P {
		parts = append(parts, d.tr("跨网络同步"))
	}
	if tp.Cloud {
		parts = append(parts, d.tr("Cloud"))
	}
	if tp.LanDirect {
		parts = append(parts, d.tr("局域网直连"))
	}
	tone := desktopkit.StatusPositive
	if tp.Cloud && !cfg.Sync.Relay.Enabled {
		tone = desktopkit.StatusWarning
	}
	return strings.Join(parts, " + "), tone
}

func (d *viewState) developerSettings(k desktopkit.Kit, cfg *config.Config, save func()) {
	l := d.live
	tp := &cfg.Sync.TransportPolicy
	selectedCount := 0
	if tp.P2P {
		selectedCount++
	}
	if tp.Cloud {
		selectedCount++
	}
	if tp.LanDirect {
		selectedCount++
	}
	summary, tone := d.developerTransportSummary(cfg)

	k.SettingsGroup(desktopkit.SettingsGroupProps{
		Title: d.tr("传输策略"),
		Trailing: func() {
			settingsPill(k, summary, tone, true, false)
			k.Button(d.tr("恢复默认"), desktopkit.ButtonProps{
				Variant:  desktopkit.Subtle,
				Size:     desktopkit.SizeSmall,
				Disabled: l.showBusy() || !tp.Enabled,
			}).Key("transport-policy-reset").OnClick(func() {
				if l.busy || !tp.Enabled {
					return
				}
				tp.Enabled = false
				tp.P2P = true
				tp.Cloud = true
				tp.LanDirect = true
				save()
			})
		},
	}, func() {
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("自定义传输策略"),
			Description: d.tr("开启后，本机出站发送仅使用下方勾选的传输通道，可自由组合，重启后保持生效。"),
		}, nil, func() {
			k.Switch(settingsValue(tp.Enabled, func(next bool) {
				if l.busy {
					return
				}
				if next && !tp.P2P && !tp.Cloud && !tp.LanDirect {
					tp.P2P = true
					tp.Cloud = true
					tp.LanDirect = true
				}
				tp.Enabled = next
				save()
			}), desktopkit.SwitchProps{Label: d.tr("自定义传输策略"), Disabled: l.showBusy()})
		}).Key("transport-policy-enabled")

		dim := !tp.Enabled
		d.liveSettingsToggle(k, save, "transport-policy-p2p", d.tr("跨网络同步"), d.tr("允许跨网络发送内容。关闭后仍可交换连接信息。"), &tp.P2P, dim, dim || (tp.P2P && selectedCount <= 1))
		d.liveSettingsToggle(k, save, "transport-policy-cloud", d.tr("Cloud（云中继）"), d.tr("允许通过云中继发送内容；需在同步设置中启用云中继。"), &tp.Cloud, dim, dim || (tp.Cloud && selectedCount <= 1))
		d.liveSettingsToggle(k, save, "transport-policy-lan", d.tr("局域网直连"), d.tr("允许通过同局域网直连通道发送内容。"), &tp.LanDirect, dim, dim || (tp.LanDirect && selectedCount <= 1))
	}).Key("developer-transport-policy")
}

func (d *viewState) syncFileLimitSettings(k desktopkit.Kit) {
	l := d.live
	type limitView struct {
		limit                  config.Size
		language               string
		writePending, disabled bool
	}
	// Keep the open list and its keyboard focus across unrelated refreshes.
	ui.DynamicOn(func() limitView {
		d.viewRevision().Get()
		return limitView{limit: l.config.Config.Sync.CrossNetworkFileMaxBytes, language: d.currentLanguage(), writePending: l.busy, disabled: l.showBusy()}
	}, func(state limitView) {
		liveSettingsGroup(k, "limits", d.tr("文件传输"), func() {
			label := d.tr("跨网文件同步上限")
			k.SettingsRow(desktopkit.SettingsRowProps{Label: label, Description: d.tr("超限文件不会自动同步。可在局域网内手动发送。")}, nil, func() {
				presets := []int64{0, 10 << 20, 25 << 20, 50 << 20, 100 << 20}
				items := make([]desktopkit.SelectItem, 0, len(presets)+1)
				for _, size := range presets {
					text := fmt.Sprintf("%d MiB", size>>20)
					switch size {
					case 0:
						text = d.tr("禁用（0）")
					case 100 << 20:
						text = d.tr("100 MiB（默认）")
					}
					items = append(items, desktopkit.SelectItem{Value: strconv.FormatInt(size, 10), Label: text})
				}
				current := int64(state.limit)
				value := strconv.FormatInt(current, 10)
				if !slices.Contains(presets, current) {
					items = append(items, desktopkit.SelectItem{Value: value, Label: value + " B"})
				}
				k.Select(desktopkit.SelectProps{Label: label, Value: settingsValue(value, func(next string) {
					if l.busy {
						return
					}
					if size, err := strconv.ParseInt(next, 10, 64); err == nil {
						cfg := l.config.Config
						cfg.Sync.CrossNetworkFileMaxBytes = config.Size(size)
						d.saveLiveConfig(cfg)
						d.publishView()
					}
				}), Items: items, Disabled: state.disabled})
			}).Key("limit")
		})
	})
}

func (d *viewState) storageSettings(k desktopkit.Kit, cfg *config.Config, save func()) {
	d.storageBudgetGroup(k, cfg, save)

	liveSettingsGroup(k, "history", d.tr("历史保留"), func() {
		d.liveSettingsToggle(k, save, "cleanup", d.tr("自动清理历史"), d.tr("定期清理过期历史记录及应用管理的关联文件。"), &cfg.History.AutoCleanup, false, false)
		dim := !cfg.History.AutoCleanup
		d.liveSettingsNumber(k, save, "days", d.tr("历史保留时间"), d.tr("按最近记录时间计算。"), &cfg.History.RetentionDays, []int{7, 30, 90, 180, 365, 0}, d.tr("天"), dim, dim)
		d.liveSettingsNumber(k, save, "count", d.tr("最大历史条目数"), d.tr("排除标签命中的记录不计入上限。"), &cfg.History.MaxItems, []int{100, 500, 1000, 5000, 0}, d.tr("条"), dim, dim)
		d.historyExcludedTagsSettingsRow(k, cfg, dim, save)
		d.clearHistorySettingsRow(k)
	})

	d.backupSettingsContent(k)
	d.storageLocalDataGroup(k)
	d.storageCacheGroup(k)
}

func (d *viewState) historyExcludedTagsSettingsRow(k desktopkit.Kit, cfg *config.Config, dim bool, save func()) {
	k.SettingsRow(desktopkit.SettingsRowProps{
		Label:       d.tr("清理时保留标签"),
		Description: d.tr("命中以下任一标签的历史将不会被自动清理。"),
		Dim:         dim,
	}, nil, func() {
		ui.Row().Key("tag-pills").Style(s.Wrap(true), s.Gap(6), s.Justify(s.End), s.MaxWidth(440), s.MinWidth(0)).Children(func() {
			for _, tag := range d.tags {
				d.historyExcludedTagPill(k, cfg, tag, dim, save)
			}
		})
	}).Key("excluded-tags")
}

func (d *viewState) historyExcludedTagPill(k desktopkit.Kit, cfg *config.Config, tag historyTag, dim bool, save func()) {
	l := d.live
	selected := slices.Contains(cfg.History.ExcludedTags, tag.id)
	label := "#" + d.tagLabel(tag.id)
	pill := ui.ButtonBase().Key("tag-"+tag.id).
		Label(d.tr("保留 ")+label).
		Selected(selected).
		Disabled(l.showBusy() || dim).
		Style(s.Height(26), s.Padding(0, 9), s.Radius(13), s.Gap(5), s.Align(s.Center)).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(1)
	if selected {
		bg, fg := k.TagTint(tag.color)

		pill.Style(s.Background(bg)).Style(s.TextColor(fg))
	} else {
		pill.Style(s.Background(k.SubtleCardSurface())).
			Style(s.BorderWidth(1), s.BorderColor(k.Color("border-button-default"))).
			Style(s.TextColor(k.ControlInk()))
	}
	pill.Children(func() {
		ui.Box().Key("dot").Style(s.Width(7), s.Height(7), s.Radius(3.5), s.NoShrink(true), s.Background(k.SwatchColor(tag.color))).AccessHidden(true)
		w := 500
		if selected {
			w = 600
		}
		ui.Text(label).Key("name").Style(s.FontSize(12), s.FontWeight(s.Weight(w)), s.SingleLine(true))
		if selected {
			ui.Text("✓").Key("chk").Style(s.FontSize(11), s.FontWeight(700), s.SingleLine(true)).AccessHidden(true)
		}
	})

	pill.OnClick(func() {
		if l.busy || dim {
			return
		}
		defer d.publishView()
		if selected {
			cfg.History.ExcludedTags = slices.DeleteFunc(cfg.History.ExcludedTags, func(t string) bool { return t == tag.id })
		} else {
			cfg.History.ExcludedTags = append(cfg.History.ExcludedTags, tag.id)
		}
		save()
	})
}

func (d *viewState) clearHistorySettingsRow(k desktopkit.Kit) {
	l := d.live

	k.SettingsRow(desktopkit.SettingsRowProps{
		Label:       d.tr("清空历史"),
		Description: d.tr("删除本机全部历史记录及应用管理的图片和文件。"),
	}, nil, func() {
		k.Button(d.tr("清空历史"), desktopkit.ButtonProps{
			Size:     desktopkit.SizeSmall,
			Disabled: l.showBusy() || d.storage.clearing,
			Busy:     d.storage.clearing,
		}).Key("clear").OnClick(func() {
			if l.busy || d.storage.clearing {
				return
			}
			defer d.publishView()
			d.confirm = d.tr("删除本机全部历史记录？")
			d.confirmID = "history:clear-all"
			d.confirmEntries = nil
			d.confirmDesc = d.tr("将删除全部本机历史记录及应用管理的图片和文件。此操作无法撤销。源文件和接收目录中的文件会保留。")
			d.confirmLabel = d.tr("确认清空")
		})
	}).Key("clear-history")
}

func (d *viewState) groupedSettings(k desktopkit.Kit, page string) {
	revision := d.viewRevision()
	ui.DynamicOn(func() bool {
		revision.Get()
		return d.live.loaded
	}, func(loaded bool) {
		if !loaded {
			k.Text(d.tr("正在读取设置…"), secondary)
			return
		}
		render := func(body func(*config.Config, func())) {
			ui.DynamicOn(revision.Get, func(_ uint64) {
				cfg := d.live.config.Config
				body(&cfg, func() {
					d.saveLiveConfig(cfg)
					d.publishView()
				})
			})
		}
		if page == "sync" {
			render(func(cfg *config.Config, save func()) { d.syncSettings(k, cfg, save) })
			d.syncFileLimitSettings(k)
			render(func(cfg *config.Config, save func()) { d.relaySettingsGroup(k, cfg, save) })
			return
		}
		render(func(cfg *config.Config, save func()) { d.quickPanelShortcutSettings(k, cfg, save) })
		d.quickPanelBehaviorSettings(k)
		render(func(cfg *config.Config, save func()) {
			d.floatingStackSettings(k, cfg, save)
			d.actionCueSettings(k, cfg, save)
			d.quickOpenSettings(k, cfg, save)
			d.shortcutPermissionSettings(k)
		})
	})
}

func (d *viewState) quickPanelShortcutSettings(k desktopkit.Kit, cfg *config.Config, save func()) {
	l := d.live
	liveSettingsGroup(k, "shortcut", d.tr("全局快捷键"), func() {
		d.quickPanelShortcutPresetRow(k, cfg, save)
		altLabel := "Option / Alt"
		if runtime.GOOS == "darwin" {
			altLabel = nativekey.DisplayLabel("Alt")
		}
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label: d.tr("双击修饰键打开快捷面板"),
		}, nil, func() {
			k.Select(desktopkit.SelectProps{
				Shortcut: true, Label: d.tr("双击修饰键打开快捷面板"), Value: settingsValue(cfg.Desktop.QuickPanelDoubleTap, func(next string) {
					if l.busy {
						return
					}
					cfg.Desktop.QuickPanelDoubleTap = next
					save()
				}), Disabled: l.showBusy(),
				Items: []desktopkit.SelectItem{
					{Value: "", Label: d.tr("关闭")}, {Value: "alt", Label: altLabel},
					{Value: "control", Label: nativekey.DisplayLabel("Ctrl")}, {Value: "meta", Label: shortcutText("⌘", "Command / Win / Super")},
				},
			})
		}).Key("double-tap")
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("后台缓存"),
			Description: d.tr("热缓存会尽量释放窗口、查询和预览资源，只保留快速打开所需的最小预热状态。"),
		}, nil, func() {
			k.Select(desktopkit.SelectProps{
				Label: d.tr("后台缓存"),
				Value: settingsValue(cfg.Desktop.QuickPanelCacheOrDefault(), func(next string) {
					if l.busy {
						return
					}
					cfg.Desktop.QuickPanelCache = next
					save()
				}),
				Disabled: l.showBusy(),
				Items: []desktopkit.SelectItem{
					{Value: config.QuickPanelCacheLow, Label: d.tr("低占用")},
					{Value: config.QuickPanelCacheHot, Label: d.tr("热缓存")},
				},
			})
		}).Key("quick-panel-cache")
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("预览快捷面板"),
			Description: d.tr("立即打开快捷面板查看当前外观与键盘交互。"),
		}, nil, func() {
			k.Button(d.tr("打开快捷面板"), desktopkit.ButtonProps{
				Size:     desktopkit.SizeSmall,
				Disabled: d.openQuickPanel == nil,
			}).Key("open-quick-panel").OnClick(func() {
				if d.openQuickPanel == nil {
					return
				}
				defer d.publishView()
				d.openQuickPanel()
			})
		}).Key("preview-quick-panel")
	})
}

func (d *viewState) quickPanelBehaviorSettings(k desktopkit.Kit) {
	l := d.live
	type behaviorView struct {
		doubleClick, position, language             string
		copyOnly, flipAbove, writePending, disabled bool
	}
	// Keep the menu mounted when background updates do not change these controls.
	ui.DynamicOn(func() behaviorView {
		d.viewRevision().Get()
		desktop := l.config.Config.Desktop
		return behaviorView{
			copyOnly:     desktop.QuickPanelCopyOnly,
			doubleClick:  desktop.QuickPanelDoubleClickOrDefault(),
			language:     d.currentLanguage(),
			position:     desktop.QuickPanelPositionOrDefault(),
			flipAbove:    desktop.QuickPanelFlipAboveOrDefault(),
			writePending: l.busy,
			disabled:     l.showBusy(),
		}
	}, func(state behaviorView) {
		liveSettingsGroup(k, "quick-panel-behavior", d.tr("面板行为"), func() {
			k.SettingsRow(desktopkit.SettingsRowProps{
				Label: d.tr("仅复制"), Description: d.tr("选择条目时只更新剪贴板，由你手动粘贴。"),
			}, nil, func() {
				checked := ui.NewSignal(state.copyOnly)
				ui.Watch(checked.Get, func(next, _ bool) {
					if next == state.copyOnly {
						return
					}
					if l.busy {
						// Reject the click in the control as well as in the save callback.
						checked.Set(state.copyOnly)
						return
					}
					cfg := l.config.Config
					cfg.Desktop.QuickPanelCopyOnly = next
					d.saveLiveConfig(cfg)
					d.publishView()
				})
				k.Switch(checked, desktopkit.SwitchProps{Label: d.tr("仅复制"), Disabled: state.disabled}).Key("quick-panel-copy-only-switch")
			}).Key("quick-panel-copy-only")
			label := d.tr("双击行为")
			if state.copyOnly {
				state.doubleClick = config.QuickPanelDoubleClickCopy
			}
			k.SettingsRow(desktopkit.SettingsRowProps{
				Label: label, Description: d.tr("在单选模式下双击历史条目或图片时执行。"),
			}, nil, func() {
				k.Select(desktopkit.SelectProps{
					Label: label,
					Value: settingsValue(state.doubleClick, func(next string) {
						if l.busy {
							return
						}
						cfg := l.config.Config
						cfg.Desktop.QuickPanelDoubleClick = next
						d.saveLiveConfig(cfg)
						d.publishView()
					}),
					Disabled: state.disabled || state.copyOnly,
					Items: []desktopkit.SelectItem{
						{Value: config.QuickPanelDoubleClickCopy, Label: d.tr("复制并关闭")},
						{Value: config.QuickPanelDoubleClickPaste, Label: d.tr("粘贴并关闭")},
						{Value: config.QuickPanelDoubleClickPasteReopen, Label: d.tr("粘贴后重新打开面板")},
					},
				}).Style(s.Width(220))
			}).Key("quick-panel-double-click")
			if !showQuickPanelPositionSetting {
				return
			}
			k.SettingsRow(desktopkit.SettingsRowProps{
				Label:       d.tr("弹出位置"),
				Description: d.tr("选择快捷面板打开时的位置。选“跟随输入框”时，无法获取光标则锚定输入框下方或跟随鼠标。"),
			}, nil, func() {
				k.Select(desktopkit.SelectProps{
					Label: d.tr("弹出位置"),
					Value: settingsValue(state.position, func(next string) {
						if l.busy {
							return
						}
						cfg := l.config.Config
						cfg.Desktop.QuickPanelPosition = next
						d.saveLiveConfig(cfg)
						d.publishView()
					}),
					Disabled: state.disabled,
					Items: []desktopkit.SelectItem{
						{Value: quickpanel.PositionCenter, Label: d.tr("屏幕中央")},
						{Value: quickpanel.PositionCursor, Label: d.tr("跟随鼠标")},
						{Value: quickpanel.PositionCaret, Label: d.tr("跟随输入框")},
					},
				})
			}).Key("quick-panel-position")
			k.SettingsRow(desktopkit.SettingsRowProps{
				Label:       d.tr("向上弹出时反转布局"),
				Description: d.tr("跟随鼠标或输入框在屏幕下方向上弹出时，将搜索框与最新条目贴近光标，列表由下往上排列。"),
			}, nil, func() {
				k.Switch(settingsValue(state.flipAbove, func(next bool) {
					if l.busy {
						return
					}
					cfg := l.config.Config
					cfg.Desktop.QuickPanelFlipAbove = &next
					d.saveLiveConfig(cfg)
					d.publishView()
				}), desktopkit.SwitchProps{Label: d.tr("向上弹出时反转布局"), Disabled: state.disabled}).Key("quick-panel-flip-above-switch")
			}).Key("quick-panel-flip-above")
		})
	})
}

func (d *viewState) floatingStackSettings(k desktopkit.Kit, cfg *config.Config, save func()) {
	l := d.live
	liveSettingsGroup(k, "floating-stack", d.tr("悬浮模式"), func() {
		stackMode := cfg.Desktop.Stack.DisplayModeOrDefault()

		d.renderStackModeSelector(k, func() string { return stackMode }, func(next string) {
			if !l.busy {
				stackMode = next
				cfg.Desktop.Stack.DisplayMode = next
				save()
			}
		})
		if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
			interceptOn := cfg.Desktop.Stack.InterceptPasteOrDefault()
			k.SettingsRow(desktopkit.SettingsRowProps{
				Label: d.tr("临时接管系统粘贴键"),

				Description: fmt.Sprintf(d.tr("悬浮队列非空时按 %s 直接顺序粘贴，空栈或退出自动恢复；关闭后仅使用专用粘贴键。"), shortcutText("⌘V", "⌘V / Ctrl+V")),
			}, nil, func() {
				k.Switch(settingsValue(interceptOn, func(next bool) {
					if l.busy {
						return
					}
					interceptOn = next
					v := interceptOn
					cfg.Desktop.Stack.InterceptPaste = &v
					save()
				}), desktopkit.SwitchProps{Disabled: l.showBusy()}).Key("stack-intercept-paste-switch")
			}).Key("stack-intercept-paste")
		}
	})
}

func (d *viewState) actionCueSettings(k desktopkit.Kit, cfg *config.Config, save func()) {
	l := d.live
	liveSettingsGroup(k, "action-cue", d.tr("动作轻提示"), func() {
		cueOn := cfg.Desktop.Cue.EnabledOrDefault()
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("启用动作轻提示"),
			Description: d.tr("匹配已启用的轻提示插件动作时，在屏幕下方弹出不抢占焦点的胶囊提示。"),
		}, nil, func() {
			k.Switch(settingsValue(cueOn, func(next bool) {
				if l.busy {
					return
				}
				cueOn = next
				v := cueOn
				cfg.Desktop.Cue.Enabled = &v
				save()
			}), desktopkit.SwitchProps{Disabled: l.showBusy()}).Key("cue-enabled-switch")
		}).Key("cue-enabled")
		d.actionCueDurationRow(k, cfg, cueOn, save)
		cueKey := cfg.Desktop.Cue.Shortcut
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("临时触发快捷键"),
			Description: d.tr("仅在轻提示可见期间临时生效，消失后立即释放。"),
		}, nil, func() {
			k.Select(desktopkit.SelectProps{
				Shortcut: true,
				Label:    d.tr("临时触发快捷键"),
				Value: settingsValue(cueKey, func(next string) {
					if l.busy {
						return
					}
					cueKey = next
					cfg.Desktop.Cue.Shortcut = cueKey
					save()
				}),
				Disabled: l.showBusy() || !cueOn,
				Items: []desktopkit.SelectItem{
					{Value: "Space", Label: "Space"},
					{Value: "Alt+Space", Label: nativekey.DisplayLabel("Alt+Space")},
					{Value: "", Label: d.tr("关闭")},
				},
			}).Key("cue-shortcut-select")
		}).Key("cue-shortcut")
		allowLocal := cfg.Desktop.Cue.AllowLocalCopyOrDefault()
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("允许本机复制触发轻提示"),
			Description: d.tr("默认仅对其他设备同步的内容弹出轻提示；开启后，声明支持本机复制的插件也会在复制时提示。"),
			Dim:         !cueOn,
		}, nil, func() {
			k.Switch(settingsValue(allowLocal, func(next bool) {
				if l.busy {
					return
				}
				allowLocal = next
				v := allowLocal
				cfg.Desktop.Cue.AllowLocalCopy = &v
				save()
			}), desktopkit.SwitchProps{Disabled: l.showBusy() || !cueOn}).Key("cue-allow-local-switch")
		}).Key("cue-allow-local")
	})
}

func (d *viewState) quickOpenSettings(k desktopkit.Kit, cfg *config.Config, save func()) {
	l := d.live
	liveSettingsGroup(k, "quick-open", d.tr("快捷打开"), func() {
		qo := &cfg.Desktop.QuickOpen
		quickToggle := func(key, label, desc string, val bool, set func(bool)) {
			v := val
			k.SettingsRow(desktopkit.SettingsRowProps{
				Label:       d.tr(label),
				Description: d.tr(desc),
			}, nil, func() {
				k.Switch(settingsValue(v, func(next bool) {
					if l.busy {
						return
					}
					v = next
					set(v)
					save()
				}), desktopkit.SwitchProps{Disabled: l.showBusy()}).Key(key + "-switch")
			}).Key(key)
		}
		quickToggle("qo-url", "网页链接", "收到其他设备同步的网页链接时，提示在默认浏览器中打开。", qo.URLOrDefault(), func(v bool) { qo.URL = &v })
		quickToggle("qo-reveal", "在文件夹中显示", "收到文件或文件夹时，提示在系统文件管理器中定位。", qo.RevealOrDefault(), func(v bool) { qo.Reveal = &v })
		quickToggle("qo-file", "打开文件", "收到安全类型的文件时，提示用系统默认应用直接打开。", qo.FileOrDefault(), func(v bool) { qo.File = &v })
		quickToggle("qo-app", "应用深链", "收到白名单内的应用链接（如 VS Code、Obsidian）时提示打开。", qo.AppOrDefault(), func(v bool) { qo.App = &v })
		quickToggle("qo-reveal-path", "本地路径文本", "收到本机存在的绝对路径文本时，提示在文件夹中显示。", qo.RevealPathOrDefault(), func(v bool) { qo.RevealPath = &v })
		quickToggle("qo-email", "邮件地址", "收到邮箱地址时，提示调用默认邮件客户端写信。", qo.EmailOrDefault(), func(v bool) { qo.Email = &v })
	})
}

func (d *viewState) quickPanelShortcutPresetRow(k desktopkit.Kit, cfg *config.Config, save func()) {
	l := d.live

	k.SettingsRow(desktopkit.SettingsRowProps{
		Label:       d.tr("打开快捷面板"),
		Description: d.tr("在常规模式运行时生效。切换后由托盘进程原子替换注册。"),
	}, nil, func() {
		if _, custom := cfg.Desktop.Shortcuts[desktopkeys.TogglePanel]; custom {
			k.Button(d.tr("编辑快捷键"), desktopkit.ButtonProps{Size: desktopkit.SizeSmall}).Key("shortcut-settings").OnClick(func() {
				defer d.publishView()
				d.settings.Value = "shortcuts"
			})
			return
		}
		items := []desktopkit.SelectItem{
			{Value: "Ctrl+Alt+V", Label: nativekey.DisplayLabel("Ctrl+Alt+V")},
			{Value: "Cmd+Ctrl+V", Label: shortcutText(keycap.Bindings([]string{"Cmd+Ctrl+V"}), "Command+Ctrl+V")},
			{Value: "Ctrl+`", Label: nativekey.DisplayLabel("Ctrl+`")},
			{Value: "CmdOrCtrl+Shift+Space", Label: shortcutText("Command+Shift+Space", "Command/Ctrl+Shift+Space")},
		}
		if runtime.GOOS == "windows" {
			items = append(items, desktopkit.SelectItem{Value: "Win+V", Label: "Win+V"})
		}
		items = append(items, desktopkit.SelectItem{Value: "", Label: d.tr("关闭")})
		preset := cfg.Desktop.QuickPanelShortcutForPlatform()
		k.Select(desktopkit.SelectProps{
			Label:    d.tr("全局快捷键"),
			Shortcut: true,
			Value: settingsValue(preset, func(next string) {
				if l.busy {
					return
				}
				preset = next
				cfg.Desktop.QuickPanelShortcut = preset
				save()
			}),
			Disabled: l.showBusy(),
			Items:    items,
		})
	}).Key("shortcut-select")
}

func (d *viewState) actionCueDurationRow(k desktopkit.Kit, cfg *config.Config, cueOn bool, save func()) {
	l := d.live

	durVal := strconv.Itoa(cfg.Desktop.Cue.DurationOrDefault())
	k.SettingsRow(desktopkit.SettingsRowProps{
		Label:       d.tr("显示时长"),
		Description: d.tr("未悬停时自动消失前的倒计时长度。"),
	}, nil, func() {
		k.Select(desktopkit.SelectProps{
			Label: d.tr("显示时长"),
			Value: settingsValue(durVal, func(next string) {
				if l.busy {
					return
				}
				durVal = next
				var ms int
				if _, err := fmt.Sscanf(durVal, "%d", &ms); err == nil && ms >= config.MinCueDurationMS && ms <= config.MaxCueDurationMS {
					cfg.Desktop.Cue.DurationMS = ms
					save()
				}
			}),
			Disabled: l.showBusy() || !cueOn,
			Items: []desktopkit.SelectItem{
				{Value: "3000", Label: d.tr("3 秒")},
				{Value: "5000", Label: d.tr("5 秒")},
				{Value: "8000", Label: d.tr("8 秒")},
				{Value: "10000", Label: d.tr("10 秒")},
				{Value: "15000", Label: d.tr("15 秒")},
			},
		}).Key("cue-duration-select")
	}).Key("cue-duration")
}

func (d *viewState) requestRestart(restartService bool) {
	if d.live.restartApp == nil || d.live.restarting {
		return
	}
	defer d.publishView()
	l := d.live
	l.restarting = true
	l.message = ""
	d.toastDismiss(toastIDRestartError)
	l.restartApp(restartService, func(err error) {
		select {
		case <-l.ctx.Done():
		case l.results <- func() {
			l.restarting = false
			if err != nil {
				l.message = "无法重启应用。请手动退出并重新启动桌面端。"
				d.toastError(d.tr(l.message), desktopkit.ToastOptions{ID: toastIDRestartError})
			}
		}:
			l.wake()
		}
	})
}

func (d *viewState) requestStopServiceAndQuit() {
	if d.live.stopServiceAndQuit == nil || d.live.stoppingService {
		return
	}
	l := d.live
	l.stoppingService = true
	l.stopServiceAndQuit(func(err error) {
		select {
		case <-l.ctx.Done():
		case l.results <- func() {
			l.stoppingService = false
			if err != nil {
				d.toastError(d.tr("无法停止后台服务，请重试或运行 unic daemon stop。"))
			}
		}:
			l.wake()
		}
	})
}
