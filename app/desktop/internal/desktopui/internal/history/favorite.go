package history

import (
	"fmt"
	"slices"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
)

func (d *Page) TogglePin() {
	d.host.Writer.ToggleFavorites(d.list.Selection())
}

func (d *Page) SetTags(id string, tags []string) {
	if work := d.browser.History.PrepareTags(id, tags, d.browser.ApplyTags); work != nil {
		d.host.Writer.MutateOnSuccess(refresh.History, work, "标签已保存", nil)
	}
}

func (d *Page) RequestEntryDelete(id string) {
	if d.list.Has(id) {
		d.requestDelete(d.list.Selection())
		return
	}
	d.requestDelete([]string{id})
}

func (d *Page) requestDelete(ids []string) {
	if len(ids) == 0 || d.browser.Busy() {
		return
	}
	selection := slices.Clone(ids)
	work := d.browser.History.PrepareDelete(selection)
	d.host.Confirm(desktopkit.AlertDialogProps{
		Title:        fmt.Sprintf(d.tr("删除 %d 条历史？"), len(selection)),
		Description:  d.tr("删除历史记录及应用管理的内容。此操作无法撤销。"),
		ConfirmLabel: d.tr("移除"), Destructive: true,
		OnConfirm: func() { d.host.Writer.SubmitDeletion(work, func() { d.browser.History.ConfirmDeleted(selection) }) },
	})
}

// Clear runs after confirmation without changing the active workspace.
func (d *Page) Clear(failedRead func()) {
	if d.browser.Busy() {
		return
	}
	if d.host.Clear(failedRead, func(deleted, total int, failed bool) {
		d.host.Writer.StopBusy()
		switch {
		case failed && total > 0:
			d.browser.Toasts.Error(fmt.Sprintf(d.tr("清空历史失败。已处理 %d/%d 条，请重试。"), deleted, total), desktopkit.ToastOptions{ID: "history-clear"})
		case failed:
			d.browser.Toasts.Error(d.tr("无法清空历史。请重试。"), desktopkit.ToastOptions{ID: "history-clear"})
		case total == 0:
			d.browser.Toasts.Info(d.tr("没有可清空的历史记录。"), desktopkit.ToastOptions{ID: "history-clear"})
		default:
			d.browser.Toasts.Success(fmt.Sprintf(d.tr("已删除 %d 条历史记录。"), deleted), desktopkit.ToastOptions{ID: "history-clear"})
		}
	}) {
		d.host.Writer.StartBusy("正在处理…")
	}
}
