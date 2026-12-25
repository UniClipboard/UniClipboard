package browse

import (
	"slices"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	"github.com/uniclipboard/unic/internal/localdata"
)

func (d *View) ApplyTags(changed map[string][]string) {
	apply := func(row *Entry) {
		if tags, ok := changed[row.ID]; ok {
			row.Tags, row.Pinned = history.VisibleTags(tags), history.IsFavorite(tags)
		}
	}
	for i := range d.Rows {
		apply(&d.Rows[i])
	}
	if d.retained != nil {
		apply(d.retained)
	}
	if d.Multiple && len(changed) > 0 {
		d.ContentRevision++
	}
}

func (d *View) historyViewport() history.Viewport {
	if d.Viewport != nil {
		return d.Viewport()
	}
	return history.Viewport{Visible: d.Details.Viewport()}
}
func (d *View) Browse(direction history.Direction) {
	if d.Busy() {
		return
	}
	d.History.Browse(d.Filters().HistoryCriteria, direction, d.historyOutput)
}

func (d *View) historyOutput() history.Output {
	var batch []Entry
	return history.Output{
		CurrentKey: d.QueryKey, Viewport: d.historyViewport,
		Prepare: func(rows []desktopmodel.HistoryRow, hits []localdata.HistorySearchHit) {
			batch = make([]Entry, len(rows))
			for i, row := range rows {
				batch[i] = ProjectRow(row)
				attachHistoryMetadata(&batch[i], hits[i].Item)
			}
		},
		Publish: func(page desktopmodel.HistoryPage) {
			if page.Loading {
				d.RequestedKey = d.QueryKey()
				d.Loading = true
				if page.Kind != "" {
					d.startForegroundLoading()
				} else {
					d.stopForegroundLoading()
				}
				return
			}
			d.ApplyPage(page, batch)
		},
	}
}

// ApplyPage presents an accepted result and the batch prepared for it.
// Unchanged or failed results update the status without moving the cursor.
func (d *View) ApplyPage(page desktopmodel.HistoryPage, batch []Entry) {
	d.Loading = false
	d.stopForegroundLoading()
	d.Connected = page.Connected
	d.Problem = ""
	if page.Problem != "" {
		d.Problem = "无法完成搜索。请稍后重试。"
		if page.Problem == desktopmodel.SearchInvalid {
			d.Problem = "搜索条件无效或超过限制。"
		}
		return
	}
	if page.Unchanged {
		return
	}
	if page.IndexIncomplete {
		d.Problem = "部分内容的搜索索引不可用。元数据仍可浏览。"
	}
	d.Revision++
	d.Loaded = true
	if page.Kind != "" {
		d.resetDetail()
		d.LastResultKind = page.Kind
		d.DisplayedKey = d.RequestedKey
		d.ResultEpoch++
	}
	previous := d.Rows
	d.bindRows(page, batch)
	if d.OnPage != nil {
		d.OnPage(page, previous)
	}
}

func (d *View) resetDetail() {
	d.Details.Reset()
	d.DetailKey, d.DetailBusy = "", false
	d.retained = nil
}

// Reuse retained row projections. Bind accepted content to new metadata.
func (d *View) bindRows(page desktopmodel.HistoryPage, batch []Entry) {
	items := d.History.Items()
	d.Details.Reconcile(d.Items, items, d.publishDetail)
	d.retained = d.retainedDetail(page, items)
	d.Items = items
	for i := range batch {
		if cached, ok := d.Details.Cached(batch[i].ID); ok {
			ProjectDetail(&batch[i], cached, d.media[batch[i].ID])
		}
	}
	reused := len(page.Rows) - len(batch)
	if reused == 0 {
		d.Rows = batch
	} else {
		if reused < len(d.Rows) {
			d.Rows = slices.Concat(d.Rows[len(d.Rows)-reused:], batch)
			return
		}
		d.Rows = append(d.Rows, batch...)
	}
}

func (d *View) retainedDetail(page desktopmodel.HistoryPage, items map[string]localdata.HistoryItem) *Entry {
	id := page.Selected
	it, ok := items[id]
	if !ok || slices.ContainsFunc(page.Rows, func(row desktopmodel.HistoryRow) bool { return row.ID == id }) {
		return nil
	}
	old := d.Items[id]
	v := ProjectHistory(it)
	if prev := d.Current(); prev != nil && prev.ID == id && !history.ContentChanged(old, it) {
		v.Title, v.Preview, v.Highlights = prev.Title, prev.Preview, prev.Highlights
	}
	if cached, ok := d.Details.Cached(id); ok {
		ProjectDetail(&v, cached, d.media[id])
	}
	return &v
}

func (d *View) BrowseRange(first, last, total int) {
	if direction := d.History.Range(first, last, total); direction != history.Reconcile {
		d.Browse(direction)
	}
}

// VisibleRows omits stale rows when an edit cannot be represented by
// the service. The underlying page remains available when the edit clears.
func (d *View) VisibleRows() []Entry {
	if d.UnsupportedSearch() {
		return nil
	}
	return d.Rows
}
