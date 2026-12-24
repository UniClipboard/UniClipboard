package desktopui

import (
	"time"

	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	engineapi "github.com/uniclipboard/unic/engine/api"
	config "github.com/uniclipboard/unic/internal/preferences"
	"github.com/uniclipboard/unic/plugin"
)

func (d *historyView) historySortMode() engineapi.HistorySearchSort {
	if d == nil || d.live == nil {
		return engineapi.HistorySearchSortRecentUse
	}
	if d.live.Settings.View().Config.Desktop.HistorySortOrDefault() == config.HistorySortCreatedAt {
		return engineapi.HistorySearchSortCreatedAt
	}
	return engineapi.HistorySearchSortRecentUse
}

func (d *historyView) setHistorySortMode(mode engineapi.HistorySearchSort, apply func(form.Edit, func())) {
	if d == nil || d.live == nil {
		return
	}
	next := config.HistorySortRecentUse
	if mode == engineapi.HistorySearchSortCreatedAt {
		next = config.HistorySortCreatedAt
	}
	if d.live.Settings.View().Config.Desktop.HistorySortOrDefault() == next {
		return
	}
	apply(d.live.Settings.HistorySort(next), nil)
}

func (d *historyView) entryDisplayDate(v entry) string {
	if d.historySortMode() == engineapi.HistorySearchSortRecentUse && v.lastUsedAt > 0 {
		return formatDate(max(v.lastUsedAt, v.createdAt))
	}
	return v.date
}

func searchQueryKey(q engineapi.HistorySearchQuery) string { return history.Key(q) }
func (d *historyView) historySearchQuery() engineapi.HistorySearchQuery {
	return d.searchSnapshot().Query()
}

func (l *viewBinding) loadCatalogue(d *historyView) {
	prefix := ""
	field := ""
	w, active := d.search.active()
	if !active {
		for _, word := range history.Words(d.search.buffer) {
			if word.Dimension != "" && word.Committed {
				w = word
				active = true
			}
		}
	}
	if active {
		field = map[string]string{"tag": "tag", "source": "source", "extension": "extension"}[w.Dimension]
		if field != "" {
			prefix = w.Partial
		}
	}
	l.History.LoadCatalogue(field, prefix, func(values map[string][]engineapi.HistorySearchCandidate) {
		l.catalogue = values
		d.refreshHistoryCompletions()
	})
}

func (d *historyView) liveSearchValues(dim string) []searchCandidate {
	var out []searchCandidate
	add := func(field, value, label string) {
		out = append(out, searchCandidate{dimension: field, value: value, label: label, kind: searchKinds[field]})
	}
	switch dim {
	case "type":
		for _, v := range searchTypes {
			add(dim, v[0], v[1])
		}
	case "time":
		for _, v := range searchTimes {
			add(dim, v[0], v[1])
		}
	case "extension":
		for _, v := range d.live.catalogue[dim] {
			if v.Value != "" {
				add(dim, v.Value, "."+v.Value)
			}
		}
	case "tag", "source":
		seen := make(map[string]bool, len(d.live.catalogue[dim]))
		unique := func(id, label string) {
			if id != "" && !seen[id] {
				seen[id] = true
				add(dim, id, label)
			}
		}
		if dim == "tag" {
			add("favorite", plugin.TagFavorite, "已收藏")
			seen[plugin.TagFavorite] = true
		}
		for _, v := range d.live.catalogue[dim] {
			unique(v.Value, v.Label)
		}
		if dim == "tag" {
			for _, tag := range d.tags {
				unique(tag.id, tag.name)
			}
		} else {
			for _, dev := range d.devices {
				unique(dev.id, dev.name)
			}
		}
	}
	return out
}

const foregroundLoadingIndicatorDelay = 120 * time.Millisecond

func (l *viewBinding) startForegroundLoading() {
	if !l.foregroundLoading {
		l.loadingSince = time.Now()
	}
	l.foregroundLoading = true
}

func (l *viewBinding) stopForegroundLoading() {
	l.foregroundLoading = false
	l.loadingSince = time.Time{}
}

func (l *viewBinding) showForegroundLoading() bool {
	return l.foregroundLoading && !l.loadingSince.IsZero() && time.Since(l.loadingSince) >= foregroundLoadingIndicatorDelay
}

func (l *viewBinding) showDetailLoading() bool {
	return !l.detailLoadingSince.IsZero() && time.Since(l.detailLoadingSince) >= foregroundLoadingIndicatorDelay
}

func (l *viewBinding) loadSidebarCounts(d *historyView) {
	var ids []string
	for _, tag := range d.tags {
		if tag.sidebar {
			ids = append(ids, tag.id)
		}
	}
	l.History.SidebarCounts(ids)
}

func (l *viewBinding) invalidateSearch() {
	l.History.Invalidate()
	l.loading = false
	l.stopForegroundLoading()
}
