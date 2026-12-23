package desktopui

import (
	"context"
	"slices"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func (l *liveState) postHistory(f func()) {
	select {
	case l.results <- f:
		l.wake()
	case <-l.ctx.Done():
	}
}

func (l *liveState) searchFirst(d *viewState, search history.Search) {
	var status api.Status
	var metadata historyMetadata
	var window history.Window
	var hits []api.HistorySearchHit
	var entries []entry
	client := l.client
	l.history.Search(l.ctx, client, search, history.Output{
		Post: l.postHistory,
		Prepare: func(ctx context.Context, st api.Status, next history.Window, records []api.HistorySearchHit, rows []desktopmodel.HistoryRow) error {
			status, window, hits = st, next, records
			entries = make([]entry, len(rows))
			for i, row := range rows {
				entries[i] = projectHistoryRow(row)
				attachHistoryMetadata(&entries[i], records[i].Item)
			}
			return metadata.load(ctx, client)
		},
		Publish: func(page desktopmodel.HistoryPage) bool {
			if page.Loading {
				l.loading = true
				l.startForegroundLoading()
				l.key = search.Key
				l.nextRefresh = time.Now().Add(historyRecoveryInterval)
				return true
			}
			if !l.acceptHistory(d, search.Key, page.Problem, page.Connected) {
				return false
			}
			if l.historyInvalid || page.Revision != l.historyRevision || status.ID != l.serviceID || l.expiredHistory() {
				l.invalidateCatalogue()
			}
			l.serviceID = status.ID
			l.beginPage(d, page.IndexIncomplete, true)
			l.bindRows(d, hits, entries, "", false)
			l.windowOffset = 0
			l.window = window
			l.historyRevision = page.Revision
			l.historyInvalid = false
			l.pageRetry = time.Time{}
			l.selectFirst(d, search, page.Selected, page.OpenedPending)
			return true
		},
		AfterPage: func() { metadata.apply(l, d, status) },
	})
}

func (l *liveState) expiredHistory() bool {
	now := time.Now().UnixMilli()
	for _, it := range l.items {
		if it.ExpiresAt > 0 && it.ExpiresAt <= now {
			return true
		}
	}
	return false
}

func (l *liveState) acceptHistory(d *viewState, key string, problem desktopmodel.SearchProblem, connected bool) bool {
	l.loading = false
	l.stopForegroundLoading()
	if key != d.liveQueryKey() {
		l.nextRefresh = time.Time{}
		return false
	}
	if problem != "" {
		l.connected = connected
		l.readError = "无法完成搜索。请稍后重试。"
		if problem == desktopmodel.SearchInvalid {
			l.readError = "搜索条件无效或超过限制。"
		}
		l.pageRetry = time.Now().Add(2 * time.Second)
		l.nextRefresh = l.pageRetry
		return false
	}
	return true
}

func (l *liveState) beginPage(d *viewState, incomplete, changed bool) {
	l.appliedSerial++
	l.connected = true
	l.loaded = true
	l.readError = ""
	if incomplete {
		l.readError = "部分内容的搜索索引不可用。元数据仍可浏览。"
	}
	if !changed {
		return
	}
	l.detailEpoch++
	l.detailWindow = nil
	for _, read := range l.detailReads {
		read.obsolete = true
		read.cancel()
	}
	l.detailKey, l.detailBusy = "", false
	l.retained = nil
	d.quickLook = false
}

func (l *liveState) bindRows(d *viewState, hits []api.HistorySearchHit, entries []entry, selected string, more bool) {
	if !more {
		fresh := make(map[string]api.HistoryItem, len(hits))
		for _, hit := range hits {
			fresh[hit.Item.ID] = hit.Item
		}
		for id, old := range l.items {
			if it, ok := fresh[id]; (!ok && id != selected) || (ok && (historyContentChanged(old, it) || (old.Revision != it.Revision && l.details[id].contentError != ""))) {
				l.dropDetail(d, id)
			}
		}
		d.entries = nil
		l.items = fresh
	}
	l.countKey = ""
	l.counts = nil
	for i, hit := range hits {
		it := hit.Item
		if more {
			l.items[it.ID] = it
		}
		if cached, ok := l.details[it.ID]; ok {
			copyDetail(&entries[i], cached)
		}
		at := slices.IndexFunc(d.entries, func(e entry) bool { return e.id == it.ID })
		if at < 0 {
			d.entries = append(d.entries, entries[i])
		} else {
			d.entries[at] = entries[i]
		}
	}
	// Keep detail memory bounded by the visible page set.
	for id := range l.details {
		if _, ok := l.items[id]; !ok && id != selected {
			delete(l.details, id)
		}
	}
}

func (l *liveState) selectFirst(d *viewState, search history.Search, id string, pending bool) {
	l.lastResultKind = search.Kind()
	l.displayedKey = search.Key
	l.displayedScope = d.liveScopeKey()
	l.resultEpoch++
	l.deletedHistorySelectionID = ""
	d.selectEntry(id)
	if pending {
		d.detailOpen, d.inspector = true, true
		d.list.ScrollTo(id)
		return
	}
	d.list.ScrollToTop()
	if id == "" {
		l.detailKey = ""
		l.detailLoadingSince = time.Time{}
		d.quickLook, d.detailOpen, d.inspector = false, false, false
	}
}
