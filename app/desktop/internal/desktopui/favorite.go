package desktopui

import (
	"fmt"
	"slices"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
)

func (d *viewState) togglePin() {
	d.live.ToggleFavorites(d.list.Selection())
}

func (d *viewState) setEntryTags(id string, tags []string) {
	if work := d.live.Browse.History.PrepareTags(id, tags, d.live.Browse.ApplyTags); work != nil {
		d.live.Mutate(refresh.History, work, "标签已保存")
	}
}

func (d *viewState) requestEntryDelete(id string) {
	if d.list.Has(id) {
		d.requestDelete(d.list.Selection())
		return
	}
	d.requestDelete([]string{id})
}

func (d *viewState) requestDelete(ids []string) {
	if len(ids) == 0 || d.live.Busy {
		return
	}
	selection := slices.Clone(ids)
	work := d.live.Browse.History.PrepareDelete(selection)
	d.ask(desktopkit.AlertDialogProps{
		Title:        fmt.Sprintf(d.tr("删除 %d 条历史？"), len(selection)),
		Description:  d.tr("删除历史记录及应用管理的内容。此操作无法撤销。"),
		ConfirmLabel: d.tr("移除"), Destructive: true,
		OnConfirm: func() { d.live.SubmitDeletion(work, func() { d.live.Browse.History.ConfirmDeleted(selection) }) },
	})
}
