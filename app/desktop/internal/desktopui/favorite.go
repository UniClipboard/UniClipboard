package desktopui

import (
	"context"
	"fmt"
	"slices"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
)

func (d *viewState) togglePin() {
	d.toggleFavorites(d.list.Selection())
}

func (d *historyView) toggleFavorites(ids []string) {
	if len(ids) == 0 || d.live.busy {
		return
	}
	work, on := d.live.History.PrepareFavorites(ids, d.applyHistoryTags)
	if work == nil {
		d.historySelectionChanged()
		return
	}
	success := d.tr("取消收藏")
	if on {
		success = d.tr("已收藏")
	}
	d.mutate(refresh.History, work, success)
}

func (d *historyView) historySelectionChanged() {
	d.live.message = "历史已变化。请刷新后重试。"
	d.toastWarning(d.tr(d.live.message), desktopkit.ToastOptions{ID: toastIDLiveMessage})
}

func (d *historyView) applyHistoryTags(changed map[string][]string) {
	apply := func(row *entry) {
		if tags, ok := changed[row.id]; ok {
			row.tags, row.pinned = history.VisibleTags(tags), history.IsFavorite(tags)
		}
	}
	for i := range d.entries {
		apply(&d.entries[i])
	}
	if d.live.retained != nil {
		apply(d.live.retained)
	}
	if d.isQuickPanel && len(changed) > 0 {
		d.live.contentSerial++
	}
}

func (d *viewState) setEntryTags(id string, tags []string) {
	if work := d.live.History.PrepareTags(id, tags, d.applyHistoryTags); work != nil {
		d.mutate(refresh.History, work, "标签已保存")
	}
}

func (d *historyView) deleteLiveEntries(ids []string, onSuccess func()) {
	if len(ids) == 0 || d.live.busy {
		return
	}
	d.submitDeletion(d.live.History.PrepareDelete(ids), onSuccess)
}

func (d *historyView) submitDeletion(work func(context.Context) error, onSuccess func()) {
	if d.live.busy {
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
	work := d.live.History.PrepareDelete(selection)
	d.ask(desktopkit.AlertDialogProps{
		Title:        fmt.Sprintf(d.tr("删除 %d 条历史？"), len(selection)),
		Description:  d.tr("删除历史记录及应用管理的内容。此操作无法撤销。"),
		ConfirmLabel: d.tr("移除"), Destructive: true,
		OnConfirm: func() { d.submitDeletion(work, func() { d.live.History.ConfirmDeleted(selection) }) },
	})
}
