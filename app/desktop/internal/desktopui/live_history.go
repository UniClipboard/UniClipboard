package desktopui

import (
	"slices"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func (l *liveState) post(f func()) {
	select {
	case l.results <- f:
		l.wake()
	case <-l.ctx.Done():
	}
}

func (d *historyView) historyViewport() history.Viewport {
	first, _ := d.list.VisibleRange()
	ids := d.list.Selection()
	return history.Viewport{Visible: d.live.details.Window, First: first, Single: len(ids) == 1 && ids[0] == d.selected}
}

func (d *historyView) browseHistory(direction history.Direction) {
	l := d.live
	if l.busy {
		return
	}
	l.history.Browse(d.searchSnapshot().HistoryCriteria, direction, d.historyOutput)
}

func (d *historyView) historyOutput() history.Output {
	l := d.live
	var batch []entry
	return history.Output{
		CurrentKey: d.liveQueryKey, Viewport: d.historyViewport,
		Prepare: func(rows []desktopmodel.HistoryRow, hits []api.HistorySearchHit) {
			batch = make([]entry, len(rows))
			for i, row := range rows {
				batch[i] = projectHistoryRow(row)
				attachHistoryMetadata(&batch[i], hits[i].Item)
			}
		},
		Barrier: l.metadata.Barrier(l.client, d.applyMetadata),
		Publish: func(page desktopmodel.HistoryPage) {
			if page.Loading {
				l.key = d.liveQueryKey()
				l.loading = true
				if page.Kind != "" {
					l.startForegroundLoading()
				} else {
					l.stopForegroundLoading()
				}
				return
			}
			d.applyHistoryPage(page, batch)
		},
	}
}

func (d *historyView) applyHistoryPage(page desktopmodel.HistoryPage, batch []entry) {
	l := d.live
	l.loading = false
	l.stopForegroundLoading()
	l.connected = page.Connected
	l.readError = ""
	if page.Problem != "" {
		l.readError = "无法完成搜索。请稍后重试。"
		if page.Problem == desktopmodel.SearchInvalid {
			l.readError = "搜索条件无效或超过限制。"
		}
		return
	}
	if page.Unchanged {
		return
	}
	if page.IndexIncomplete {
		l.readError = "部分内容的搜索索引不可用。元数据仍可浏览。"
	}
	l.appliedSerial++
	l.loaded = true
	first, _ := d.list.VisibleRange()
	var anchor string
	if page.Kind != "" {
		l.resetDetail(d)
		l.lastResultKind = page.Kind
		l.displayedKey = l.key
		l.resultEpoch++
	} else if !page.FollowedHead && first >= 0 && first < len(d.entries) {
		anchor = d.entries[first].id
	}
	d.bindRows(page, batch)
	if anchor != "" && (first >= len(d.entries) || d.entries[first].id != anchor) {
		d.list.AnchorNextLayout(anchor)
	}
	if d.isQuickPanel {
		// Panel navigation and its delayed preview can point at different IDs.
		// The panel binding applies the active ID to its own keyboard cursor.
		if d.selected == "" || d.current() == nil {
			d.selected = page.Selected
		}
		return
	}
	if d.workspace != nil {
		d.workspace.applyListSelection(page)
	}
}

func (d *viewState) applyListSelection(page desktopmodel.HistoryPage) {
	l := d.live
	if page.Selected != d.selected || page.Kind != "" || page.OpenedPending {
		d.quickLook = false
		d.selectEntry(page.Selected)
	}
	if page.OpenedPending {
		d.detailOpen, d.inspector = true, true
		d.list.ScrollTo(page.Selected)
	} else if page.Kind != "" || page.FollowedHead {
		d.list.ScrollToTop()
	}
	if page.Selected == "" {
		l.detailKey = ""
		l.detailLoadingSince = time.Time{}
		d.quickLook, d.detailOpen, d.inspector = false, false, false
	}
}

func (l *liveState) resetDetail(d *historyView) {
	l.details.Reset()
	l.detailKey, l.detailBusy = "", false
	l.retained = nil
	d.quickLook = false
}

// Reuse retained row projections. Bind accepted content to new metadata.
func (d *historyView) bindRows(page desktopmodel.HistoryPage, batch []entry) {
	l := d.live
	items := l.history.Items()
	l.details.Reconcile(l.items, items, d.publishDetail)
	l.retained = d.retainedDetail(page, items)
	l.items = items
	for i := range batch {
		if cached, ok := l.details.Content[batch[i].id]; ok {
			projectDetail(&batch[i], cached, l.media[batch[i].id])
		}
	}
	reused := len(page.Rows) - len(batch)
	if reused == 0 {
		d.entries = batch
	} else {
		if reused < len(d.entries) {
			d.entries = slices.Concat(d.entries[len(d.entries)-reused:], batch)
			return
		}
		d.entries = append(d.entries, batch...)
	}
}

func (d *historyView) retainedDetail(page desktopmodel.HistoryPage, items map[string]api.HistoryItem) *entry {
	id := page.Selected
	it, ok := items[id]
	if !ok || slices.ContainsFunc(page.Rows, func(row desktopmodel.HistoryRow) bool { return row.ID == id }) {
		return nil
	}
	old := d.live.items[id]
	v := projectHistory(it)
	if prev := d.current(); prev != nil && prev.id == id && !history.ContentChanged(old, it) {
		v.title, v.preview, v.highlights = prev.title, prev.preview, prev.highlights
	}
	if cached, ok := d.live.details.Content[id]; ok {
		projectDetail(&v, cached, d.live.media[id])
	}
	return &v
}
