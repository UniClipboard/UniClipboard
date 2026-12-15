package desktopui

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/uniclipboard/unic/engine"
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

func searchQueryKey(q engineapi.HistorySearchQuery) string { b, _ := json.Marshal(q); return string(b) }
func (d *viewState) historySearchQuery() engineapi.HistorySearchQuery {
	if d.queryOverride != nil {
		return d.queryOverride()
	}
	base := d.liveQuery()
	q := engineapi.HistorySearchQuery{Tags: selectedSearchTags(d.tag), TagMatch: "all", CreatedFromMs: base.FromMs, CreatedBeforeMs: base.BeforeMs, Sort: d.historySortMode()}
	favorite := d.nav.Value == "pinned" || d.search.favorite
	for _, w := range searchWords(d.query) {
		if w.dimension == "tag" && w.partial == plugin.TagFavorite {
			favorite = true
			continue
		}
		q.TextTerms = append(q.TextTerms, literalSearchWord(w.raw))
	}
	if favorite && !slices.Contains(q.Tags, plugin.TagFavorite) {
		q.Tags = append(q.Tags, plugin.TagFavorite)
	}
	switch d.kind {
	case "文本", "text":
		q.Types = []engineapi.HistorySearchType{"text"}
	case "富文本", "richtext":
		q.Types = []engineapi.HistorySearchType{"richtext"}
	case "图片", "image":
		q.Types = []engineapi.HistorySearchType{"image"}
	case "文件", "file":
		q.Types = []engineapi.HistorySearchType{"files"}
	case "文件夹", "folder":
		q.Types = []engineapi.HistorySearchType{"directory", "directory_reference"}
	}
	if d.source != "" && d.source != "all" {
		q.Sources = []engineapi.HistorySearchSource{searchSource(d.source)}
	}
	if d.search.extension != "" {
		q.Extensions = []string{d.search.extension}
	}
	return q
}
func searchSource(value string) engineapi.HistorySearchSource {
	switch value {
	case "local", "external", "migration":
		return engineapi.HistorySearchSource{Kind: value}
	default:
		return engineapi.HistorySearchSource{Kind: "device", DeviceID: engineapi.DeviceID(value)}
	}
}
func mergeSearchCandidates(base, extra []engine.HistorySearchCandidate) []engine.HistorySearchCandidate {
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
	needBase := l.catalogueBase == nil || l.catalogueBaseSerial != l.appliedSerial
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
	serial := l.appliedSerial
	prevBase := l.catalogueBase
	prevComplete := l.catalogueComplete
	go func() {
		defer cancel()
		base := map[string][]engine.HistorySearchCandidate{}
		complete := map[string]bool{}
		values := map[string][]engine.HistorySearchCandidate{}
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
			l.catalogueBaseSerial = serial
			l.catalogue = values
			l.suggestionSourcesRevision++
			if d.queryOverride == nil && d.search.initialized {
				d.search.change(d, d.search.start, d.search.end)
			}
		}:
			l.wake()
		case <-l.ctx.Done():
		}
	}()
}
func (l *liveState) requestCounts(queries []engineapi.HistorySearchQuery) {
	if len(queries) > 32 {
		queries = queries[:32]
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
		out, e := client.CountHistorySearches(ctx, engine.HistorySearchCountsRequest{Queries: queries})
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
func (d *viewState) liveSearchValues() []searchCandidate {
	out := []searchCandidate{}
	add := func(dim, value, label string) {
		out = append(out, searchCandidate{dimension: dim, value: value, label: label, kind: searchKinds[dim]})
	}
	for _, v := range [][2]string{{"text", "文本"}, {"richtext", "富文本"}, {"image", "图片"}, {"file", "文件"}, {"folder", "文件夹"}} {
		add("type", v[0], v[1])
	}
	add("favorite", plugin.TagFavorite, "已收藏")
	for _, f := range []struct{ field, dim string }{{"tag", "tag"}, {"source", "source"}, {"extension", "extension"}} {
		for _, v := range d.live.catalogue[f.field] {
			label := v.Label
			if f.field == "tag" {
				label = d.tagLabel(v.Value)
			}
			if f.field == "extension" {
				label = "." + v.Value
			}
			add(f.dim, v.Value, label)
		}
	}
	for _, tag := range d.tags {
		if !slices.ContainsFunc(out, func(v searchCandidate) bool { return v.dimension == "tag" && v.value == tag.id }) {
			add("tag", tag.id, d.tagLabel(tag.id))
		}
	}
	for _, v := range [][2]string{{"today", "今天"}, {"yesterday", "昨天"}, {"day_before_yesterday", "前天"}, {"last_7d", "最近 7 天"}, {"last_30d", "最近 30 天"}, {"this_week", "本周"}, {"last_week", "上周"}, {"this_month", "本月"}, {"last_month", "上月"}} {
		add("time", v[0], v[1])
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
		if len(queries) >= 32 {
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
		out, e := client.CountHistorySearches(ctx, engine.HistorySearchCountsRequest{Queries: queries})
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
func copySearchQuery(q engineapi.HistorySearchQuery) engineapi.HistorySearchQuery {
	q.TextTerms = slices.Clone(q.TextTerms)
	q.Tags = slices.Clone(q.Tags)
	q.Types = slices.Clone(q.Types)
	q.Sources = slices.Clone(q.Sources)
	q.Extensions = slices.Clone(q.Extensions)
	return q
}
func queryLiteral(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return []string{strings.TrimSpace(s)}
}
