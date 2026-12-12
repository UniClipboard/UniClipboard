package desktopui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

// Storage settings retain aggregate ledger data and host-owned UI actions.
// Configuration owns the saved and active receive paths.
type storageSettingsState struct {
	requested, loaded, loading bool
	storedBytes, reservedBytes int64
	fileCount, heldCount       int
	message                    string
	openDirectory              func() error
	opening                    bool
	openMessage                string
	clearing                   bool
	pickReceiveDirectory       func(title, start string) (string, error)
	pickingReceiveDirectory    bool
}

// clearHistorySnapshot resolves the complete current history before deleting
// any record. Entries committed after the first page do not join this action.
func clearHistorySnapshot(ctx context.Context, client *api.Client) (deleted, total int, err error) {
	type target struct {
		id       string
		revision uint64
	}
	var targets []target
	cursor := ""
	for {
		page, listErr := client.QueryHistory(ctx, api.HistoryQuery{Limit: 200, Cursor: cursor})
		if listErr != nil {
			return 0, 0, listErr
		}
		for _, item := range page.Items {
			targets = append(targets, target{id: item.ID, revision: item.Revision})
		}
		if page.NextCursor == "" {
			break
		}
		if page.NextCursor == cursor {
			return 0, 0, errors.New("history cursor did not advance")
		}
		cursor = page.NextCursor
	}
	total = len(targets)
	for _, item := range targets {
		deleteErr := client.DeleteHistory(ctx, item.id, item.revision)
		if api.ReasonOf(deleteErr) == "conflict" {
			current, getErr := client.GetHistory(ctx, item.id)
			if getErr == nil {
				deleteErr = client.DeleteHistory(ctx, item.id, current.Revision)
			} else {
				deleteErr = getErr
			}
		}
		if deleteErr != nil && api.ReasonOf(deleteErr) != "not_found" {
			return deleted, total, deleteErr
		}
		deleted++
	}
	return deleted, total, nil
}

func (d *viewState) clearAllHistory() {
	l := d.live
	if l == nil || l.busy || d.storage.clearing {
		return
	}
	d.storage.clearing = true
	l.startBusy("正在处理…")
	client := l.client
	if !l.enqueueWithin(func(ctx context.Context) func() {
		deleted, total, err := clearHistorySnapshot(ctx, client)
		return func() {
			d.storage.clearing = false
			l.stopBusy()
			l.historyInvalid = true
			l.nextRefresh = time.Time{}
			if deleted > 0 {
				d.refreshStorageUsage()
			}
			switch {
			case err != nil && total > 0:
				d.toastError(fmt.Sprintf(d.tr("清空历史失败。已处理 %d/%d 条，请重试。"), deleted, total), desktopkit.ToastOptions{ID: "history-clear"})
			case err != nil:
				d.toastError(d.tr("无法清空历史。请重试。"), desktopkit.ToastOptions{ID: "history-clear"})
			case total == 0:
				d.toastInfo(d.tr("没有可清空的历史记录。"), desktopkit.ToastOptions{ID: "history-clear"})
			default:
				d.toastSuccess(fmt.Sprintf(d.tr("已删除 %d 条历史记录。"), deleted), desktopkit.ToastOptions{ID: "history-clear"})
			}
		}
	}, 10*time.Minute) {
		d.storage.clearing = false
		l.stopBusy()
	}
}

// SetStorageDirectoryOpener binds the host-owned profile directory action.
// Configure the callback on the view thread; it runs on the existing I/O worker.
func (s *Desktop) SetStorageDirectoryOpener(open func() error) {
	s.d.storage.openDirectory = open
}

// SetReceiveDirectoryPicker binds the host-owned folder picker. An empty path
// with no error means the user canceled.
func (s *Desktop) SetReceiveDirectoryPicker(pick func(title, start string) (string, error)) {
	s.d.storage.pickReceiveDirectory = pick
}

func (d *viewState) chooseReceiveDirectory() {
	l, s := d.live, &d.storage
	if l == nil || !l.loaded || l.busy || s.pickingReceiveDirectory || s.pickReceiveDirectory == nil {
		return
	}
	pick := s.pickReceiveDirectory
	current := l.config.Config.Storage.Inbox
	start := current
	if start == "" && !slices.Contains(l.config.RestartRequired, "storage.inbox") {
		start = l.config.ResolvedInbox
	}
	title := d.tr("接收文件保存目录")
	s.pickingReceiveDirectory = true
	go func() {
		selected, err := pick(title, start)
		select {
		case <-l.ctx.Done():
		case l.results <- func() {
			s.pickingReceiveDirectory = false
			switch {
			case err != nil:
				d.toastError(d.tr("无法选择接收目录。请选择应用数据目录之外的可用文件夹。"))
			case selected == "":
			case l.busy || l.config.Config.Storage.Inbox != current:
				d.toastWarning(d.tr("无法保存接收目录。请重新选择。"))
			default:
				d.setReceiveDirectory(selected)
			}
		}:
			l.wake()
		}
	}()
}

func (d *viewState) setReceiveDirectory(directory string) {
	l := d.live
	if l == nil || !l.loaded || l.busy || d.storage.pickingReceiveDirectory || l.config.Config.Storage.Inbox == directory {
		return
	}
	cfg := l.config.Config
	cfg.Storage.Inbox = directory
	d.saveLiveConfig(cfg)
}

func (d *viewState) refreshStorageUsage() {
	l := d.live
	if l == nil || d.storage.loading {
		return
	}
	d.storage.requested, d.storage.loading = true, true
	client := l.client
	if !l.enqueueWithin(func(ctx context.Context) func() {
		state, err := client.FileCache(ctx)
		return func() {
			d.storage.loading = false
			if err != nil {
				d.storage.message = "无法刷新缓存用量。请重试。"
				msg := d.tr(d.storage.message)
				if d.storage.loaded {
					msg += " " + d.tr("下方显示上次成功读取的用量。")
				}
				d.toastWarning(msg, desktopkit.ToastOptions{ID: "storage-usage"})
				return
			}
			held := 0
			for _, file := range state.Files {
				if file.Held {
					held++
				}
			}
			d.storage.storedBytes, d.storage.reservedBytes = state.StoredBytes, state.ReservedBytes
			d.storage.fileCount, d.storage.heldCount = len(state.Files), held
			d.storage.loaded, d.storage.message = true, ""
		}
	}, 5*time.Second) {
		d.storage.loading = false
		d.storage.message = "无法刷新缓存用量。请重试。"
		d.toastWarning(d.tr(d.storage.message), desktopkit.ToastOptions{ID: "storage-usage"})
	}
}

func (d *viewState) openStorageDirectory() {
	l := d.live
	open := d.storage.openDirectory
	if l == nil || open == nil || d.storage.opening {
		return
	}
	d.storage.opening, d.storage.openMessage = true, ""
	if !l.enqueue(func(context.Context) func() {
		err := open()
		return func() {
			d.storage.opening = false
			if err != nil {
				d.storage.openMessage = "无法打开数据目录。请重试。"
				d.toastError(d.tr(d.storage.openMessage), desktopkit.ToastOptions{ID: "storage-open"})
			}
		}
	}) {
		d.storage.opening = false
		d.storage.openMessage = "无法打开数据目录。请重试。"
		d.toastError(d.tr(d.storage.openMessage), desktopkit.ToastOptions{ID: "storage-open"})
	}
}

func (d *viewState) storageBudgetGroup(k desktopkit.Kit, cfg *config.Config, save func()) {
	l := d.live

	k.SettingsGroup(desktopkit.SettingsGroupProps{Title: d.tr("应用存储")}, func() {
		label := d.tr("应用存储上限")
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       label,
			Description: d.tr("限制历史记录、图片和应用管理的缓存总量。"),
		}, nil, func() {
			presets := []int64{1 << 30, 2 << 30, 4 << 30, 8 << 30}
			items := make([]desktopkit.SelectItem, 0, len(presets)+1)
			for _, size := range presets {
				text := fmt.Sprintf("%d GiB", size>>30)
				if size == 4<<30 {
					text = d.tr("4 GiB（默认）")
				}
				items = append(items, desktopkit.SelectItem{Value: strconv.FormatInt(size, 10), Label: text})
			}
			current := int64(cfg.Storage.MaxBytes)
			if current == 0 {
				current = 4 << 30
			}
			value := strconv.FormatInt(current, 10)
			if !slices.Contains(presets, current) {
				items = append(items, desktopkit.SelectItem{Value: value, Label: value + " B"})
			}
			k.Select(desktopkit.SelectProps{Label: label, Value: settingsValue(value, func(next string) {
				if l.busy {
					return
				}
				value = next
				if size, err := strconv.ParseInt(value, 10, 64); err == nil {
					cfg.Storage.MaxBytes = config.Size(size)
					save()
				}
			}), Items: items, Disabled: l.showBusy()})
		}).Key("quota")

		pending := slices.Contains(l.config.RestartRequired, "storage.inbox")
		inbox := cfg.Storage.Inbox
		if inbox == "" && !pending {
			inbox = l.config.ResolvedInbox
		}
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
			disabled := l.showBusy() || d.storage.pickingReceiveDirectory
			ui.Column().Key("inbox-actions").Style(style.Align(style.End), style.Gap(4)).Children(func() {
				k.Button(d.tr("选择文件夹…"), desktopkit.ButtonProps{
					Size: desktopkit.SizeSmall, Disabled: disabled || d.storage.pickReceiveDirectory == nil,
				}).Key("choose-receive-directory").OnClick(func() {
					defer d.publishView()
					d.chooseReceiveDirectory()
				})
				label := d.tr("使用默认目录")
				resetDisabled := disabled || cfg.Storage.Inbox == ""
				ui.ButtonBase().Key("reset-receive-directory").Label(label).
					Disabled(resetDisabled).DimDisabled(false).Style(style.MinHeight(22), style.Radius(4)).
					FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2).OnClick(func() {
					defer d.publishView()
					d.setReceiveDirectory("")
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

func (d *viewState) storageCacheGroup(k desktopkit.Kit) {
	if !d.storage.requested {
		d.refreshStorageUsage()
	}
	s := &d.storage

	k.SettingsGroup(desktopkit.SettingsGroupProps{
		Title: d.tr("接收文件缓存"),
		Trailing: func() {
			k.Button(d.tr("刷新缓存用量"), desktopkit.ButtonProps{
				Variant:  desktopkit.Subtle,
				Size:     desktopkit.SizeSmall,
				Icon:     desktopkit.IconRetry,
				Disabled: s.loading,
				Busy:     s.loading,
			}).Key("refresh-storage").OnClick(func() {
				defer d.publishView()
				d.refreshStorageUsage()
			})
		},
		Footer: d.tr("仅显示应用管理的接收文件缓存。"),
	}, func() {
		ui.Column().Key("cache-metrics").Style(style.Padding(14, 16), style.Gap(10), style.MinWidth(0)).Children(func() {
			if s.loaded {
				ui.Row().Key("facts").Style(style.Wrap(true), style.Gap(8), style.MinWidth(0)).Children(func() {
					for _, tile := range []struct{ id, label, value string }{
						{"stored", d.tr("已存储文件"), humanBytes(s.storedBytes)},
						{"reserved", d.tr("传输预留空间"), humanBytes(s.reservedBytes)},
						{"files", d.tr("缓存文件数"), fmt.Sprint(s.fileCount)},
						{"held", d.tr("使用中文件数"), fmt.Sprint(s.heldCount)},
					} {
						ui.Column().Key(tile.id).Style(style.Basis(140), style.Grow(1), style.MinWidth(120), style.Padding(9, 11), style.Gap(2), style.Radius(9), style.Background(k.SubtleCardSurface()), style.BorderWidth(1), style.BorderColor(k.Color("border-button-default"))).Children(func() {
							k.Text(tile.label, desktopkit.TextProps{Role: desktopkit.RoleCaption, Tone: desktopkit.ToneSecondary}).Key("l")

							ui.Text(tile.value).Key("v").Style(style.FontSize(14), style.FontWeight(600), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
						})
					}
				})
			} else if s.loading {
				k.Text(d.tr("正在读取缓存用量…"), footnote).Key("loading")
			}
		})
	}).Key("storage-usage")
}

func (d *viewState) storageLocalDataGroup(k desktopkit.Kit) {
	s := &d.storage
	l := d.live

	k.SettingsGroup(desktopkit.SettingsGroupProps{Title: d.tr("本机数据与迁移")}, func() {
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("数据目录"),
			Description: d.tr("在系统文件管理器中查看当前配置的数据目录。"),
		}, nil, func() {
			k.Button(d.tr("打开数据目录"), desktopkit.ButtonProps{
				Size:     desktopkit.SizeSmall,
				Icon:     desktopkit.IconFolder,
				Disabled: s.openDirectory == nil || s.opening,
			}).Key("open-data-directory").OnClick(func() {
				defer d.publishView()
				d.openStorageDirectory()
			})
		}).Key("data-dir")
		if l.openMigration != nil {
			k.SettingsRow(desktopkit.SettingsRowProps{
				Label:       d.tr("从 v1 迁移"),
				Description: d.tr("迁移前会停止当前同步和剪贴板捕获，旧数据会保留。"),
			}, nil, func() {
				k.Button(d.tr("从 v1 迁移"), desktopkit.ButtonProps{
					Size:     desktopkit.SizeSmall,
					Disabled: l.showBusy(),
				}).Key("open-migration").OnClick(func() {
					if l.busy {
						return
					}
					defer d.publishView()
					l.openMigration()
				})
			}).Key("migration")
		}
	}).Key("storage-directory")
}
