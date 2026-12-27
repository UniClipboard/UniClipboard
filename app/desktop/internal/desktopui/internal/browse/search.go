package browse

import (
	"slices"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	engineapi "github.com/uniclipboard/unic/engine/api"
	config "github.com/uniclipboard/unic/internal/preferences"
	"github.com/uniclipboard/unic/plugin"
)

func (d *View) QueryKey() string { return searchQueryKey(d.Query()) }

func (d *View) UnsupportedSearch() bool {
	return slices.Contains(d.Search.Types, "code") || slices.Contains(d.Search.Types, "link")
}

func (d *View) SortMode() engineapi.HistorySearchSort {
	if d == nil || d.Settings == nil {
		return engineapi.HistorySearchSortRecentUse
	}
	if d.Settings.View().Config.Desktop.HistorySortOrDefault() == config.HistorySortCreatedAt {
		return engineapi.HistorySearchSortCreatedAt
	}
	return engineapi.HistorySearchSortRecentUse
}

func (d *View) SetSortMode(mode engineapi.HistorySearchSort, apply func(form.Edit, func())) {
	if d == nil || d.Settings == nil {
		return
	}
	next := config.HistorySortRecentUse
	if mode == engineapi.HistorySearchSortCreatedAt {
		next = config.HistorySortCreatedAt
	}
	if d.Settings.View().Config.Desktop.HistorySortOrDefault() == next {
		return
	}
	apply(d.Settings.HistorySort(next), nil)
}

func (d *View) EntryDisplayDate(v Entry) string {
	if d.SortMode() == engineapi.HistorySearchSortRecentUse && v.LastUsedAt > 0 {
		return FormatDate(max(v.LastUsedAt, v.LastSeenAt))
	}
	return v.Date
}

func searchQueryKey(q engineapi.HistorySearchQuery) string { return history.Key(q) }

func (d *View) Query() engineapi.HistorySearchQuery {
	return d.Filters().Query()
}

func (d *View) LoadCatalogue() {
	prefix := ""
	field := ""
	w, active := d.Search.Active()
	if !active {
		for _, word := range history.Words(d.Search.Buffer) {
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
	d.History.LoadCatalogue(field, prefix, func(values map[string][]engineapi.HistorySearchCandidate) {
		d.Catalogue = values
		d.refreshHistoryCompletions()
	})
}

func (d *View) liveSearchValues(dim string) []Candidate {
	var out []Candidate
	add := func(field, value, label string) {
		out = append(out, Candidate{Dimension: field, Value: value, Label: label, Kind: searchKinds[field]})
	}
	switch dim {
	case "type":
		for _, v := range Types {
			add(dim, v[0], v[1])
		}
	case "time":
		for _, v := range Times {
			add(dim, v[0], v[1])
		}
	case "extension":
		for _, v := range d.Catalogue[dim] {
			if v.Value != "" {
				add(dim, v.Value, "."+v.Value)
			}
		}
	case "tag", "source":
		seen := make(map[string]bool, len(d.Catalogue[dim]))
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
		for _, v := range d.Catalogue[dim] {
			unique(v.Value, v.Label)
		}
		if dim == "tag" {
			for _, tag := range d.Tags {
				unique(tag.ID, tag.Name)
			}
		} else {
			for _, dev := range d.Sources {
				unique(dev.ID, dev.Name)
			}
		}
	}
	return out
}

func (d *View) startForegroundLoading() {
	if !d.ForegroundLoading {
		d.LoadingSince = time.Now()
	}
	d.ForegroundLoading = true
}

func (d *View) stopForegroundLoading() {
	d.ForegroundLoading = false
	d.LoadingSince = time.Time{}
}

func (d *View) ShowForegroundLoading() bool {
	return d.ForegroundLoading && !d.LoadingSince.IsZero() && time.Since(d.LoadingSince) >= desktopkit.LazyLoadDelay
}

func (d *View) ShowDetailLoading() bool {
	return !d.DetailLoadingSince.IsZero() && time.Since(d.DetailLoadingSince) >= desktopkit.LazyLoadDelay
}

func (d *View) LoadSidebarCounts() {
	var ids []string
	for _, tag := range d.Tags {
		if tag.Sidebar {
			ids = append(ids, tag.ID)
		}
	}
	d.History.SidebarCounts(ids)
}

func (d *View) Invalidate() {
	d.History.Invalidate()
	d.Loading = false
	d.stopForegroundLoading()
}
