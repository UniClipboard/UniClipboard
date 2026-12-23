package desktopui

import (
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/history"
	engineapi "github.com/uniclipboard/unic/engine/api"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/plugin"
)

func (d *viewState) historySortMode() engineapi.HistorySearchSort {
	if d == nil || d.live == nil {
		return engineapi.HistorySearchSortRecentUse
	}
	if d.live.config.Config.Desktop.HistorySortOrDefault() == config.HistorySortCreatedAt {
		return engineapi.HistorySearchSortCreatedAt
	}
	return engineapi.HistorySearchSortRecentUse
}

func (d *viewState) setHistorySortMode(mode engineapi.HistorySearchSort) {
	if d == nil || d.live == nil {
		return
	}
	next := config.HistorySortRecentUse
	if mode == engineapi.HistorySearchSortCreatedAt {
		next = config.HistorySortCreatedAt
	}
	if d.live.config.Config.Desktop.HistorySortOrDefault() == next {
		return
	}
	cfg := d.live.config.Config
	cfg.Desktop.HistorySort = next
	d.live.config.Config.Desktop.HistorySort = next
	if d.live.client != nil {
		d.saveLiveConfig(cfg)
	}
}

func (d *viewState) entryDisplayDate(v entry) string {
	if d.historySortMode() == engineapi.HistorySearchSortRecentUse && v.lastUsedAt > 0 {
		return formatDate(max(v.lastUsedAt, v.createdAt))
	}
	return v.date
}

func searchQueryKey(q engineapi.HistorySearchQuery) string { return history.Key(q) }
func (d *viewState) historySearchQuery() engineapi.HistorySearchQuery {
	return d.searchSnapshot().Query()
}

func (l *liveState) loadCatalogue(d *viewState) {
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
	l.history.LoadCatalogue(field, prefix, func(values map[string][]engineapi.HistorySearchCandidate) {
		l.catalogue = values
		d.refreshHistoryCompletions()
	})
}

func (d *viewState) liveSearchValues(dim string) []searchCandidate {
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

func (l *liveState) startForegroundLoading() {
	if !l.foregroundLoading {
		l.loadingSince = time.Now()
	}
	l.foregroundLoading = true
}

func (l *liveState) stopForegroundLoading() {
	l.foregroundLoading = false
	l.loadingSince = time.Time{}
}

func (l *liveState) showForegroundLoading() bool {
	return l.foregroundLoading && !l.loadingSince.IsZero() && time.Since(l.loadingSince) >= foregroundLoadingIndicatorDelay
}

func (l *liveState) showDetailLoading() bool {
	return !l.detailLoadingSince.IsZero() && time.Since(l.detailLoadingSince) >= foregroundLoadingIndicatorDelay
}

func (l *liveState) loadSidebarCounts(d *viewState) {
	var ids []string
	for _, tag := range d.tags {
		if tag.sidebar {
			ids = append(ids, tag.id)
		}
	}
	l.history.SidebarCounts(ids)
}

func (l *liveState) invalidateSearch() {
	l.history.Invalidate()
	l.loading = false
	l.stopForegroundLoading()
}
