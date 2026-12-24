package settings

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	config "github.com/uniclipboard/unic/internal/preferences"
)

type backupSettingsState struct {
	busy, confirmOpen, scopeOpen bool
	preview                      *form.BackupPreview
}

func (d *Page) ShowBackup(preview *form.BackupPreview, err error) {
	s := &d.backup
	s.preview = nil
	s.confirmOpen = false
	if err != nil || preview == nil {
		d.host.Toasts.Error(d.tr("无法导入此配置备份。请检查格式、版本和设置值。"), desktopkit.ToastOptions{ID: "backup-feedback"})
		return
	}
	s.preview = preview
	if len(preview.Changes) == 0 {
		d.host.Toasts.Info(d.tr("备份与当前可移动设置相同。"), desktopkit.ToastOptions{ID: "backup-feedback"})
	}
}

func (d *Page) CancelBackupImport() { d.backup.preview = nil; d.backup.confirmOpen = false }

func (d *Page) ConfirmBackupImport() {
	s := &d.backup
	if d.host.Busy() || s.busy || s.preview == nil {
		return
	}
	preview := s.preview
	edit, err := preview.Confirm()
	if d.host.Reason(err) == "conflict" {
		d.host.Toasts.Warning(d.tr("设置已更改。请重新选择备份并检查预览。"), desktopkit.ToastOptions{ID: "backup-feedback"})
		s.confirmOpen = false
		return
	}
	if len(preview.Changes) == 0 {
		d.CancelBackupImport()
		return
	}
	if err != nil {
		d.host.Toasts.Error(d.tr("无法导入此配置备份。请检查格式、版本和设置值。"), desktopkit.ToastOptions{ID: "backup-feedback"})
		return
	}
	s.preview = nil
	s.confirmOpen = false
	d.host.Edit(edit, func() {
		d.host.Toasts.Success(d.tr("配置已导入。请检查需要重启的设置。"), desktopkit.ToastOptions{ID: "backup-feedback"})
	})
}

func (d *Page) runBackupAction(export bool) {
	s := &d.backup

	if !d.host.Loaded() || d.host.Busy() || s.busy || (export && d.host.Native.ExportBackup == nil) || (!export && d.host.Native.ReadBackup == nil) {
		return
	}
	current := d.sessions.Policy.Backup()
	if d.sessions.Policy.View().Error != "" {
		d.host.Toasts.Warning(d.tr("当前配置无效。请先修复配置。"), desktopkit.ToastOptions{ID: "backup-feedback"})
		return
	}
	var data []byte
	var err error
	if export {
		data, err = current.Export()
	}
	if err != nil {
		d.host.Toasts.Error(d.tr("无法导出当前设置。"), desktopkit.ToastOptions{ID: "backup-feedback"})
		return
	}
	s.busy = true
	s.preview = nil
	s.confirmOpen = false
	exportAction, readAction := d.host.Native.ExportBackup, d.host.Native.ReadBackup
	go func() {
		ctx, cancel := context.WithTimeout(d.host.Context, 5*time.Minute)
		defer cancel()
		var output string
		var loaded []byte
		var err error
		if export {
			output, err = exportAction(ctx, data)
		} else {
			loaded, err = readAction(ctx)
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		apply := func() {
			s.busy = false
			if err != nil {
				d.host.Toasts.Error(d.tr("配置文件操作失败。请重试。"), desktopkit.ToastOptions{ID: "backup-feedback"})
				return
			}
			if export {
				if output == "" {
					d.host.Toasts.Info(d.tr("已取消导出。"), desktopkit.ToastOptions{ID: "backup-feedback"})
				} else {
					d.host.Toasts.Success(d.tr("配置已导出"), desktopkit.ToastOptions{ID: "backup-feedback", Description: output})
				}
			} else if len(loaded) == 0 {
				d.host.Toasts.Info(d.tr("已取消导入。"), desktopkit.ToastOptions{ID: "backup-feedback"})
			} else {
				d.ShowBackup(current.Preview(loaded))
			}
		}
		d.host.Post(apply)
	}()
}

// Preview labels describe the user preference rather than exposing config keys.
var portableSettingLabels = map[string]string{
	"desktop.language": "界面语言", "desktop.color_mode": "颜色模式", "desktop.tray_icon": "托盘图标", "desktop.update_channel": "更新渠道",
	"desktop.system_window_frame": "使用系统原生边框", "desktop.mode": "运行模式", "desktop.start_in_background": "后台启动",
	"logging.level": "本机日志等级", "telemetry.enabled": "发送使用数据与诊断", "telemetry.logs.enabled": "上传诊断日志", "telemetry.logs.level": "上传日志等级",
	"telemetry.metrics.enabled": "上传性能指标", "telemetry.traces.enabled": "上传采样追踪", "telemetry.analytics.enabled": "上传匿名使用事件",
	"sync.enabled": "启用同步", "sync.automatic": "自动同步", "sync.on_restore": "使用历史时同步", "sync.files": "同步文件", "sync.directories.automatic": "自动同步目录",
	"sync.cross_network_file_max_bytes": "跨网文件同步上限", "sync.lan_direct.enabled": "局域网直传",
	"history.auto_cleanup": "自动清理历史", "history.retention_days": "历史保留时间", "history.max_items": "最大历史条目数",
	"storage.max_bytes": "应用存储上限",
}

func (d *Page) backupDisplayValue(key, value string) string {
	switch value {
	case "true":
		return d.tr("开启")
	case "false":
		return d.tr("关闭")
	}
	switch key {
	case "storage.max_bytes", "sync.cross_network_file_max_bytes":
		if value == "0" {
			if key == "sync.cross_network_file_max_bytes" {
				return d.tr("禁用（0）")
			}
			return d.tr("4 GiB（默认）")
		}
		if size, err := strconv.ParseInt(value, 10, 64); err == nil {
			return desktopkit.FormatBytes(size)
		}
	case "history.retention_days":
		if value == "0" {
			return d.tr("无限制")
		}
		return value + " " + d.tr("天")
	case "history.max_items":
		if value == "0" {
			return d.tr("无限制")
		}
		return value + " " + d.tr("条")
	}
	var text string
	if json.Unmarshal([]byte(value), &text) == nil {
		switch text {
		case "system":
			return d.tr("跟随系统")
		case "light":
			return d.tr("浅色")
		case "dark":
			return d.tr("深色")
		case "normal":
			return d.tr("常规模式")
		case "lightweight":
			return d.tr("轻量模式")
		case "stable":
			return d.tr("稳定版")
		case "alpha":
			return d.tr("内测版")
		}
		if config.IsValidTrayIcon(text) {
			return d.tr(trayIconOptionLabel(text))
		}
		return text
	}
	return value
}

func (d *Page) backupSettingsContent(k desktopkit.Kit) {
	s := &d.backup

	disabled := s.busy || d.host.ShowBusy() || !d.host.Loaded() || d.sessions.Policy.View().Error != ""

	k.SettingsGroup(desktopkit.SettingsGroupProps{
		Title: d.tr("配置备份"),
		Trailing: func() {
			settingsPill(k, d.tr("仅 26 项可移动偏好"), desktopkit.StatusNeutral, false, false)
		},
	}, func() {
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("导出配置"),
			Description: d.tr("生成可跨设备迁移的 JSON 偏好文件（绝不覆盖已有目标文件）。"),
		}, nil, func() {
			k.Button(d.tr("导出配置"), desktopkit.ButtonProps{
				Size:     desktopkit.SizeSmall,
				Icon:     desktopkit.IconDownload,
				Disabled: disabled || d.host.Native.ExportBackup == nil,
			}).Key("export-settings").OnClick(func() {
				defer d.host.Publish()
				d.runBackupAction(true)
			})
		}).Key("export-row")
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("导入配置"),
			Description: d.tr("读取后严格校验并展示逐项对比预览，二次确认后按原修订版本写入。"),
		}, nil, func() {
			k.Button(d.tr("导入配置"), desktopkit.ButtonProps{
				Size:     desktopkit.SizeSmall,
				Icon:     desktopkit.IconUpdate,
				Disabled: disabled || d.host.Native.ReadBackup == nil,
			}).Key("import-settings").OnClick(func() {
				defer d.host.Publish()
				d.runBackupAction(false)
			})
		}).Key("import-row")
		// Collapsible scope disclosure row matching prototype/settings.html.

		toggle := ui.ButtonBase().Key("scope-toggle").
			Label(d.tr("查看备份包含与排除范围")).
			Expanded(s.scopeOpen).
			Style(style.Width(style.Fill), style.Padding(9, 16), style.Background(k.SubtleCardSurface()), style.Align(style.Center), style.Justify(style.SpaceBetween))
		toggle.Children(func() {
			k.Text(d.tr("查看备份包含与排除范围"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("l")
			ic := desktopkit.IconChevronRight
			if s.scopeOpen {
				ic = desktopkit.IconChevronDown
			}
			k.Icon(ic, 14).Key("chev").Style(style.TextColor(k.Color("text-secondary")))
		})

		toggle.OnClick(func() {
			s.scopeOpen = !s.scopeOpen
			d.host.Publish()
		})

		if s.scopeOpen {
			ui.Row().Key("scope-cols").Style(style.Wrap(true), style.Gap(14), style.Background(k.SubtleCardSurface()), style.MinWidth(0)).Style(style.Padding(12, 16, 14)).Children(func() {
				ui.Column().Key("inc").Style(style.Basis(240), style.Grow(1), style.MinWidth(0), style.Gap(5)).Children(func() {
					ui.Text(d.tr("✓ 包含（26 项白名单偏好）")).Key("h").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(k.Color("status-lime-text")))
					k.Text(d.tr("界面语言、颜色模式、托盘图标、更新渠道、系统边框、运行模式、后台启动、日志等级、遥测开关、同步开关、历史保留与缓存配额、单文件/总大小上限。"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("p")
				})
				ui.Column().Key("exc").Style(style.Basis(240), style.Grow(1), style.MinWidth(0), style.Gap(5)).Children(func() {
					ui.Text(d.tr("✕ 明确排除（保留本机原值）")).Key("h").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(k.Color("text-secondary")))
					k.Text(d.tr("设备名称与身份密钥、配对凭据、插件配置与私有目录、数据/接收路径、系统登录注册、全局快捷键绑定、更新器独立偏好。"), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("p")
				})
			})
		}
	}).Key("configuration-backup")

	// Dedicated Import Preview Diff Card.

	if s.preview != nil {
		accentFg := k.Color("accent-600")
		if k.Dark {
			accentFg = k.Color("accent-400")
		}

		ui.Column().Key("preview-card").Style(style.Radius(12), style.Background(k.CardSurface()), style.BorderWidth(1.5), style.BorderColor(k.Color("accent-500").Alpha(.42)), style.Overflow(style.Clip), style.MinWidth(0)).Dividers(style.Rule{Width: 1, Color: k.Color("separator-border")}).Children(func() {
			ui.Row().Key("head").Style(style.Padding(11, 16), style.Gap(8), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Background(k.Color("accent-50")), style.MinWidth(0)).Children(func() {
				ui.Row().Key("left").Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					k.Text(d.tr("导入预览"), desktopkit.TextProps{Emphasized: true}).Key("title")

					settingsPill(k, fmt.Sprintf(d.tr("%d 项变更"), len(s.preview.Changes)), desktopkit.StatusInfo, false, false)
				})
			})
			for _, change := range s.preview.Changes {
				change := change
				var extra func()
				if change.Key == "desktop.system_window_frame" {
					extra = func() {
						settingsPill(k, d.tr("需重启"), desktopkit.StatusWarning, false, false)
					}
				}
				k.SettingsRow(desktopkit.SettingsRowProps{
					Label: d.tr(portableSettingLabels[change.Key]),
				}, extra, func() {
					ui.Row().Key("diff").Style(style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
						k.Text(d.backupDisplayValue(change.Key, change.Before), desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("old")
						k.Text("→", desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneTertiary}).Key("arr")

						ui.Text(d.backupDisplayValue(change.Key, change.After)).Key("new").Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(accentFg))
					})
				}).Key("ch-" + change.Key)
			}

			settingsFooterBar(k, d.tr("预览阶段尚未写入任何配置。确认后仅替换上方列出的可移动设置。"), false, func() {
				k.Button(d.tr("取消导入"), desktopkit.ButtonProps{
					Size:     desktopkit.SizeSmall,
					Disabled: s.busy || d.host.ShowBusy(),
				}).Key("cancel-settings-preview").OnClick(func() {
					if d.host.Busy() {
						return
					}
					defer d.host.Publish()
					d.CancelBackupImport()
				})
				k.Button(d.tr("应用导入"), desktopkit.ButtonProps{
					Variant:  desktopkit.Primary,
					Size:     desktopkit.SizeSmall,
					Disabled: disabled || len(s.preview.Changes) == 0,
				}).Key("confirm-settings-preview").OnClick(func() {
					if d.host.Busy() {
						return
					}
					defer d.host.Publish()
					s.confirmOpen = true
				})
			})
		})
	}

}

func (d *Page) backupImportDialog(k desktopkit.Kit) {
	s := &d.backup
	wantOpen := func() bool {
		d.host.ReadDialogs()
		return d.host.Active() && d.nav.Value == "storage" && s.confirmOpen
	}
	open := ui.NewSignal(ui.Untrack(wantOpen))
	ui.Watch(wantOpen, func(value, _ bool) { open.Set(value) })
	ui.Watch(open.Get, func(value, previous bool) {
		if !value && previous && s.confirmOpen {
			s.confirmOpen = false
			d.host.Publish()
		}
	})
	k.AlertDialog(desktopkit.AlertDialogProps{
		Open: open, Title: d.tr("导入配置？"),
		Description:  d.tr("导入将替换预览中的设置。部分设置需要重启。"),
		ConfirmLabel: d.tr("确认导入"), CancelLabel: d.tr("取消"), Destructive: true,
		ReadConfirmDisabled: func() bool {
			d.host.ReadDialogs()

			return s.busy || d.host.ShowBusy() || !d.host.Loaded() || d.sessions.Policy.View().Error != ""
		},
		OnConfirm: func() {
			d.ConfirmBackupImport()
			d.host.Publish()
		},
	}, nil)
}
