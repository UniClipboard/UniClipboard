package desktopui

import (
	"context"
	"encoding/json"
	"slices"
	"time"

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
		return formatDate(max(v.lastUsedAt, v.lastSeenAt))
	}
	return v.date
}

func searchQueryKey(q engineapi.HistorySearchQuery) string { b, _ := json.Marshal(q); return string(b) }
func (d *viewState) historySearchQuery() engineapi.HistorySearchQuery {
	return d.searchSnapshot().buildQuery()
}

func (c searchSnapshot) buildQuery() engineapi.HistorySearchQuery {
	q := engineapi.HistorySearchQuery{Tags: slices.Clone(c.tags), TagMatch: "all", Sort: c.order}
	terms, favorite := c.textTerms()
	q.TextTerms = terms
	favorite = favorite || c.scope == "pinned" || c.favorite
	if favorite && !slices.Contains(q.Tags, plugin.TagFavorite) {
		q.Tags = append(q.Tags, plugin.TagFavorite)
	}
	for _, kind := range c.types {
		switch kind {
		case "text", "richtext", "image":
			q.Types = append(q.Types, engineapi.HistorySearchType(kind))
		case "file":
			q.Types = append(q.Types, "files")
		case "folder":
			q.Types = append(q.Types, "directory", "directory_reference")
		}
	}
	for _, source := range c.sources {
		q.Sources = append(q.Sources, searchSource(source))
	}
	if c.extension != "" {
		q.Extensions = []string{c.extension}
	}
	if c.timeRange != "" {
		q.CreatedFromMs, q.CreatedBeforeMs = searchDateRange(c.timeRange)
	}
	return q
}

func searchDateRange(preset string) (from, before int64) {
	now := time.Now()
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	switch preset {
	case "today":
		from = start.UnixMilli()
	case "yesterday":
		from = start.AddDate(0, 0, -1).UnixMilli()
		before = start.UnixMilli()
	case "day_before_yesterday":
		from = start.AddDate(0, 0, -2).UnixMilli()
		before = start.AddDate(0, 0, -1).UnixMilli()
	case "last_week":
		days := (int(start.Weekday()) + 6) % 7
		end := start.AddDate(0, 0, -days)
		from = end.AddDate(0, 0, -7).UnixMilli()
		before = end.UnixMilli()
	case "last_month":
		end := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
		from = end.AddDate(0, -1, 0).UnixMilli()
		before = end.UnixMilli()
	case "last_7d":
		from = start.AddDate(0, 0, -6).UnixMilli()
	case "last_30d":
		from = start.AddDate(0, 0, -29).UnixMilli()
	case "this_week":
		days := (int(start.Weekday()) + 6) % 7
		from = start.AddDate(0, 0, -days).UnixMilli()
	case "this_month":
		from = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location()).UnixMilli()
	}
	return from, before
}

func searchSource(value string) engineapi.HistorySearchSource {
	switch value {
	case "local", "external", "migration":
		return engineapi.HistorySearchSource{Kind: value}
	default:
		return engineapi.HistorySearchSource{Kind: "device", DeviceID: engineapi.DeviceID(value)}
	}
}
func mergeSearchCandidates(base, extra []engineapi.HistorySearchCandidate) []engineapi.HistorySearchCandidate {
	if len(extra) == 0 {
		return slices.Clone(base)
	}
	out := slices.Clone(base)
	seen := make(map[string]bool, len(out))
	for _, c := range out {
		seen[c.Value] = true
	}
	for _, c := range extra {
		if !seen[c.Value] {
			seen[c.Value] = true
			out = append(out, c)
		}
	}
	return out
}

// Filter values describe history and devices, independently of which search
// page is visible. Retain the completed page across edits and page changes.
func (l *liveState) invalidateCatalogue() {
	l.catalogueBase = nil
	l.catalogueKey = ""
	if l.catalogueCancel != nil {
		l.catalogueCancel()
	}
}

func (l *liveState) loadCatalogue(d *viewState) {
	prefix := ""
	field := ""
	w, active := d.search.active()
	if !active {
		for _, word := range searchWords(d.search.buffer) {
			if word.dimension != "" && word.committed {
				w = word
				active = true
			}
		}
	}
	if active {
		field = map[string]string{"tag": "tag", "source": "source", "extension": "extension"}[w.dimension]
		if field != "" {
			prefix = w.partial
		}
	}
	// When the unfiltered base page for this serial is already complete (<=200 items),
	// keep all candidates in memory so local multilingual and Chinese pinyin matching
	// never loses matches due to backend raw-value prefix filtering.
	needBase := l.catalogueBase == nil
	if !needBase && (field == "" || prefix == "" || l.catalogueComplete[field]) {
		return
	}
	keyBytes, _ := json.Marshal([]any{needBase, field, prefix, l.appliedSerial})
	key := string(keyBytes)
	if key == l.catalogueKey {
		return
	}
	l.catalogueKey = key
	if l.catalogueCancel != nil {
		l.catalogueCancel()
	}
	ctx, cancel := context.WithTimeout(l.ctx, 6*time.Second)
	l.catalogueCancel = cancel
	client := l.client
	prevBase := l.catalogueBase
	prevComplete := l.catalogueComplete
	go func() {
		defer cancel()
		base := map[string][]engineapi.HistorySearchCandidate{}
		complete := map[string]bool{}
		values := map[string][]engineapi.HistorySearchCandidate{}
		for _, f := range []string{"tag", "source", "extension"} {
			if needBase {
				page, e := client.ListHistorySearchCandidates(ctx, engineapi.HistorySearchCandidatesRequest{Field: f, Prefix: "", Limit: 200})
				if e != nil {
					return
				}
				base[f] = page.Candidates
				complete[f] = page.NextCursor == ""
			} else {
				base[f] = prevBase[f]
				complete[f] = prevComplete[f]
			}
			values[f] = base[f]
			if !complete[f] && field == f && prefix != "" {
				page, e := client.ListHistorySearchCandidates(ctx, engineapi.HistorySearchCandidatesRequest{Field: f, Prefix: prefix, Limit: 200})
				if e != nil {
					return
				}
				values[f] = mergeSearchCandidates(base[f], page.Candidates)
			}
		}
		select {
		case l.results <- func() {
			if key != l.catalogueKey {
				return
			}
			l.catalogueBase = base
			l.catalogueComplete = complete
			l.catalogue = values
			d.refreshHistoryCompletions()
		}:
			l.wake()
		case <-l.ctx.Done():
		}
	}()
}

const maxSearchCounts = 32

func (l *liveState) requestCounts(queries []engineapi.HistorySearchQuery) {
	if len(queries) == 0 {
		return
	}
	if len(queries) > maxSearchCounts {
		queries = queries[:maxSearchCounts]
	}
	b, _ := json.Marshal(struct {
		Queries  []engineapi.HistorySearchQuery
		Revision uint64
	}{queries, l.appliedSerial})
	key := string(b)
	if key == l.countKey {
		return
	}
	l.countKey = key
	if l.countCancel != nil {
		l.countCancel()
	}
	ctx, cancel := context.WithTimeout(l.ctx, 4*time.Second)
	l.countCancel = cancel
	client := l.client
	go func() {
		defer cancel()
		out, e := client.CountHistorySearches(ctx, engineapi.HistorySearchCountsRequest{Queries: queries})
		select {
		case l.results <- func() {
			if key != l.countKey || e != nil {
				return
			}
			l.counts = map[string]uint64{}
			for i, n := range out.Counts {
				l.counts[searchQueryKey(queries[i])] = n
			}
		}:
			l.wake()
		case <-l.ctx.Done():
		}
	}()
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

func (d *viewState) liveScopeKey() string {
	return d.nav.Value
}

func tagHistoryQuery(tagID string) engineapi.HistorySearchQuery {
	return engineapi.HistorySearchQuery{Tags: []string{tagID}, TagMatch: "all"}
}

func (l *liveState) countFor(q engineapi.HistorySearchQuery) (uint64, bool) {
	k := searchQueryKey(q)
	if n, ok := l.sidebarCounts[k]; ok {
		return n, true
	}
	if n, ok := l.counts[k]; ok {
		return n, true
	}
	return 0, false
}

func (l *liveState) loadSidebarCounts(d *viewState) {
	if l.serviceID == "" {
		return
	}
	queries := make([]engineapi.HistorySearchQuery, 0, 2+len(d.tags))
	queries = append(queries, allHistoryQuery(), favoriteHistoryQuery())
	for _, tag := range d.tags {
		if !tag.sidebar {
			continue
		}
		if len(queries) >= maxSearchCounts {
			break
		}
		queries = append(queries, tagHistoryQuery(tag.id))
	}
	b, _ := json.Marshal(struct {
		ServiceID string
		Revision  uint64
		Queries   []engineapi.HistorySearchQuery
	}{l.serviceID, l.historyRevision, queries})
	key := string(b)
	if key == l.sidebarCountKey {
		return
	}
	l.sidebarCountKey = key
	if l.sidebarCountCancel != nil {
		l.sidebarCountCancel()
	}
	ctx, cancel := context.WithTimeout(l.ctx, 4*time.Second)
	l.sidebarCountCancel = cancel
	client := l.client
	go func() {
		defer cancel()
		out, e := client.CountHistorySearches(ctx, engineapi.HistorySearchCountsRequest{Queries: queries})
		select {
		case l.results <- func() {
			if key != l.sidebarCountKey || e != nil {
				return
			}
			next := make(map[string]uint64, len(out.Counts))
			for i, n := range out.Counts {
				next[searchQueryKey(queries[i])] = n
			}
			l.sidebarCounts = next
		}:
			l.wake()
		case <-l.ctx.Done():
		}
	}()
}

func (l *liveState) invalidateSearch() {
	l.loadGeneration++
	if l.searchCancel != nil {
		l.searchCancel()
	}
	l.loading = false
	l.stopForegroundLoading()
	l.countKey = ""
	l.counts = nil
	if l.countCancel != nil {
		l.countCancel()
	}
}
