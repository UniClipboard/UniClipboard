package settings

import (
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/storage"
	config "github.com/uniclipboard/unic/internal/preferences"
)

func (d *Page) requestClearHistory() {
	d.host.Confirm(desktopkit.AlertDialogProps{
		Title:        d.tr("删除本机全部历史记录？"),
		Description:  d.tr("将删除全部本机历史记录及应用管理的图片和文件。此操作无法撤销。源文件和接收目录中的文件会保留。"),
		ConfirmLabel: d.tr("确认清空"), Destructive: true, OnConfirm: func() { d.host.ClearHistory(d.storageReadFailed) },
	})
}

func (d *Page) ChooseReceiveDirectory() {
	if !d.host.Loaded() || d.host.Busy() {
		return
	}
	d.sessions.Storage.Choose(d.host.Context, d.host.Post, d.tr("接收文件保存目录"), func(edit form.Edit, err error) {
		switch {
		case errors.Is(err, storage.ErrPick):
			d.host.Toasts.Error(d.tr("无法选择接收目录。请选择应用数据目录之外的可用文件夹。"))
		case err != nil || d.host.Busy() || !d.host.Loaded():
			d.host.Toasts.Warning(d.tr("无法保存接收目录。请重新选择。"))
		default:
			d.editSettings(edit)
		}
	})
}

func (d *Page) SetReceiveDirectory(directory string) {
	if !d.host.Loaded() || d.host.Busy() || d.sessions.Storage.Picking || d.sessions.Policy.View().Config.Storage.Inbox == directory {
		return
	}
	d.editSettings(d.sessions.Policy.Inbox(directory))
}

func (d *Page) RefreshStorageUsage() {
	d.sessions.Storage.Refresh(d.host.EnqueueWithin, d.storageReadFailed)
}

func (d *Page) storageReadFailed() {
	msg := d.tr("无法刷新缓存用量。请重试。")
	if d.sessions.Storage.Loaded {
		msg += " " + d.tr("下方显示上次成功读取的用量。")
	}
	d.host.Toasts.Warning(msg, desktopkit.ToastOptions{ID: "storage-usage"})
}

func (d *Page) OpenStorageDirectory() {
	d.sessions.Storage.Open(d.host.Enqueue, func() {
		d.host.Toasts.Error(d.tr("无法打开数据目录。请重试。"), desktopkit.ToastOptions{ID: "storage-open"})
	})
}

func (d *Page) budgetPresets(current int64) (string, []desktopkit.SelectItem) {
	presets := []int64{1 << 30, 2 << 30, 4 << 30, 8 << 30}
	items := make([]desktopkit.SelectItem, 0, len(presets)+1)
	for _, size := range presets {
		text := fmt.Sprintf("%d GiB", size>>30)
		if size == 4<<30 {
			text = d.tr("4 GiB（默认）")
		}
		items = append(items, desktopkit.SelectItem{Value: strconv.FormatInt(size, 10), Label: text})
	}

	if current == 0 {
		current = 4 << 30
	}
	value := strconv.FormatInt(current, 10)
	if !slices.Contains(presets, current) {
		items = append(items, desktopkit.SelectItem{Value: value, Label: value + " B"})
	}

	return value, items
}

func (d *Page) storageBudgetGroup(k desktopkit.Kit, cfg *form.Fields, save func()) {
	k.SettingsGroup(desktopkit.SettingsGroupProps{Title: d.tr("应用存储")}, func() {
		label := d.tr("应用存储上限")
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       label,
			Description: d.tr("限制历史记录、图片和应用管理的缓存总量。"),
		}, nil, func() {
			value, items := d.budgetPresets(int64(cfg.Storage.MaxBytes))
			k.Select(desktopkit.SelectProps{Label: label, Value: desktopkit.SettingValue(value, func(next string) {
				if d.host.Busy() {
					return
				}
				value = next
				if size, err := strconv.ParseInt(value, 10, 64); err == nil {
					cfg.Storage.MaxBytes = config.Size(size)
					save()
				}
			}), Items: items, Disabled: d.host.ShowBusy()})
		}).Key("quota")

		inbox, pending := storage.ReceiveDirectory(d.sessions.Policy.View())
		if inbox == "" {
			inbox = d.tr("系统默认目录")
		}
		description := inbox + "\n" + d.tr("接收文件归用户管理，不占用应用存储额度，也不会自动清理。")
		if pending {
			description += "\n" + d.tr("重启同步服务后生效。")
		}
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:              d.tr("接收文件保存目录"),
			Description:        description,
			KeepControlsInline: true,
		}, nil, func() {
			disabled := d.host.ShowBusy() || d.sessions.Storage.Picking
			ui.Column().Key("inbox-actions").Style(style.Align(style.End), style.Gap(4)).Children(func() {
				k.Button(d.tr("选择文件夹…"), desktopkit.ButtonProps{
					Size: desktopkit.SizeSmall, Disabled: disabled || d.sessions.Storage.PickDirectory == nil,
				}).Key("choose-receive-directory").OnClick(func() {
					defer d.host.Publish()
					d.ChooseReceiveDirectory()
				})
				label := d.tr("使用默认目录")
				resetDisabled := disabled || cfg.Storage.Inbox == ""
				ui.ButtonBase().Key("reset-receive-directory").Label(label).
					Disabled(resetDisabled).DimDisabled(false).Style(style.MinHeight(22), style.Radius(4)).
					FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2).OnClick(func() {
					defer d.host.Publish()
					d.SetReceiveDirectory("")
				}).Children(func() {
					tone := desktopkit.ToneSecondary
					if resetDisabled {
						tone = desktopkit.ToneTertiary
					}
					k.Text(label, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: tone}).Key("reset-label").
						Style(style.SingleLine(true), style.Underline(true)).AccessHidden(true)
				})
			})
		}).Key("inbox")
	}).Key("app-storage")
}

func (d *Page) storageCacheGroup(k desktopkit.Kit) {
	s := &d.sessions.Storage

	k.SettingsGroup(desktopkit.SettingsGroupProps{
		Title: d.tr("接收文件缓存"),
		Trailing: func() {
			k.Button(d.tr("刷新缓存用量"), desktopkit.ButtonProps{
				Variant:  desktopkit.Subtle,
				Size:     desktopkit.SizeSmall,
				Icon:     desktopkit.IconRetry,
				Disabled: s.Loading,
				Busy:     s.Loading,
			}).Key("refresh-storage").OnClick(func() {
				defer d.host.Publish()
				d.RefreshStorageUsage()
			})
		},
		Footer: d.tr("仅显示应用管理的接收文件缓存。"),
	}, func() {
		ui.Column().Key("cache-metrics").Style(style.Padding(14, 16), style.Gap(10), style.MinWidth(0)).Children(func() {
			if s.Loaded {
				ui.Row().Key("facts").Style(style.Wrap(true), style.Gap(8), style.MinWidth(0)).Children(func() {
					for _, tile := range []struct{ id, label, value string }{
						{"stored", d.tr("已存储文件"), desktopkit.FormatBytes(s.StoredBytes)},
						{"reserved", d.tr("传输预留空间"), desktopkit.FormatBytes(s.ReservedBytes)},
						{"files", d.tr("缓存文件数"), strconv.Itoa(s.FileCount)},
						{"held", d.tr("使用中文件数"), strconv.Itoa(s.HeldCount)},
					} {
						ui.Column().Key(tile.id).Style(style.Basis(140), style.Grow(1), style.MinWidth(120), style.Padding(9, 11), style.Gap(2), style.Radius(9), style.Background(k.SubtleCardSurface()), style.BorderWidth(1), style.BorderColor(k.Color("border-button-default"))).Children(func() {
							k.Text(tile.label, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("l")

							ui.Text(tile.value).Key("v").Style(style.FontSize(14), style.FontWeight(600), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
						})
					}
				})
			} else if s.Loading {
				k.Text(d.tr("正在读取缓存用量…"), footnote).Key("loading")
			}
		})
	}).Key("storage-usage")
}

func (d *Page) storageLocalDataGroup(k desktopkit.Kit) {
	s := &d.sessions.Storage

	k.SettingsGroup(desktopkit.SettingsGroupProps{Title: d.tr("本机数据与迁移")}, func() {
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("数据目录"),
			Description: d.tr("在系统文件管理器中查看当前配置的数据目录。"),
		}, nil, func() {
			k.Button(d.tr("打开数据目录"), desktopkit.ButtonProps{
				Size:     desktopkit.SizeSmall,
				Icon:     desktopkit.IconFolder,
				Disabled: s.OpenDirectory == nil || s.Opening,
			}).Key("open-data-directory").OnClick(func() {
				defer d.host.Publish()
				d.OpenStorageDirectory()
			})
		}).Key("data-dir")
		if d.host.Native.OpenMigration != nil {
			k.SettingsRow(desktopkit.SettingsRowProps{
				Label:       d.tr("从 v1 迁移"),
				Description: d.tr("迁移前会停止当前同步和剪贴板捕获，旧数据会保留。"),
			}, nil, func() {
				k.Button(d.tr("从 v1 迁移"), desktopkit.ButtonProps{
					Size:     desktopkit.SizeSmall,
					Disabled: d.host.ShowBusy(),
				}).Key("open-migration").OnClick(func() {
					if d.host.Busy() {
						return
					}
					defer d.host.Publish()
					d.host.Native.OpenMigration()
				})
			}).Key("migration")
		}
	}).Key("storage-directory")
}
