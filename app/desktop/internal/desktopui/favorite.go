package desktopui

import (
	"context"
	"fmt"
	"slices"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
)

func (d *viewState) togglePin() {
	d.live.toggleFavorites(d.list.Selection())
}

func (d *viewBinding) toggleFavorites(ids []string) {
	if len(ids) == 0 || d.busy {
		return
	}
	work, on := d.read.History.PrepareFavorites(ids, d.read.ApplyTags)
	if work == nil {
		d.historySelectionChanged()
		return
	}
	success := d.read.Tr("取消收藏")
	if on {
		success = d.read.Tr("已收藏")
	}
	d.mutate(refresh.History, work, success)
}

func (d *viewBinding) historySelectionChanged() {
	d.message = "历史已变化。请刷新后重试。"
	d.toastWarning(d.read.Tr(d.message), desktopkit.ToastOptions{ID: toastIDLiveMessage})
}

func (d *viewState) setEntryTags(id string, tags []string) {
	if work := d.live.read.History.PrepareTags(id, tags, d.live.read.ApplyTags); work != nil {
		d.live.mutate(refresh.History, work, "标签已保存")
	}
}

func (d *viewBinding) deleteLiveEntries(ids []string, onSuccess func()) {
	if len(ids) == 0 || d.busy {
		return
	}
	d.submitDeletion(d.read.History.PrepareDelete(ids), onSuccess)
}

func (d *viewBinding) submitDeletion(work func(context.Context) error, onSuccess func()) {
	if d.busy {
		return
	}
	if work == nil {
		d.historySelectionChanged()
		return
	}
	d.mutateOnSuccess(refresh.History, work, "已删除", onSuccess)
}

func (d *viewState) requestEntryDelete(id string) {
	if d.list.Has(id) {
		d.requestDelete(d.list.Selection())
		return
	}
	d.requestDelete([]string{id})
}

func (d *viewState) requestDelete(ids []string) {
	if len(ids) == 0 || d.live.busy {
		return
	}
	selection := slices.Clone(ids)
	work := d.live.read.History.PrepareDelete(selection)
	d.ask(desktopkit.AlertDialogProps{
		Title:        fmt.Sprintf(d.tr("删除 %d 条历史？"), len(selection)),
		Description:  d.tr("删除历史记录及应用管理的内容。此操作无法撤销。"),
		ConfirmLabel: d.tr("移除"), Destructive: true,
		OnConfirm: func() { d.live.submitDeletion(work, func() { d.live.read.History.ConfirmDeleted(selection) }) },
	})
}
