package desktopui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	"github.com/uniclipboard/unic/plugin"
)

// Both history editors use mygo rune offsets for selection and replacement.
type searchWord struct {
	start, end              int
	dimension, partial, raw string
	committed               bool
}
type searchCandidate struct {
	dimension, value, label string
	kind                    desktopkit.SearchTokenKind
}

// Accepted filters use stable catalogue IDs. Query text excludes an active
// completion and may differ from the editable buffer.
type searchConditions struct {
	query, timeRange, extension string
	types, tags, sources        []string
	favorite                    bool
}

// A preview and the edit it represents use the same conditions and sidebar
// scope. The window keeps focus, timing and the editable selection separately.
type searchSnapshot struct {
	searchConditions
	scope    string
	order    engineapi.HistorySearchSort
	multiple bool
}

func (d *viewState) searchSnapshot() searchSnapshot {
	return searchSnapshot{
		searchConditions: d.search.searchConditions, scope: d.nav.Value,
		order: d.historySortMode(), multiple: d.isQuickPanel,
	}
}

func (d *viewState) applySearchSnapshot(next searchSnapshot) {
	d.nav.Value = next.scope
	d.search.searchConditions = next.searchConditions
}

type historySearchState struct {
	searchConditions
	buffer, last                          string
	start, end, highlight                 int
	open, initialized, restore, dismissed bool
	wasFocused, hadActivity, returnFocus  bool
	focusHistory                          bool
	options                               []searchCandidate
}

var searchDimensions = []string{"type", "tag", "source", "time", "extension"}
var searchPrefixes = map[string]string{"type": "/", "tag": "#", "source": "@", "time": "on:", "extension": "ext:"}
var searchLabels = map[string]string{"type": "类型", "favorite": "收藏", "tag": "标签", "source": "设备", "time": "时间", "extension": "扩展名"}
var searchKinds = map[string]desktopkit.SearchTokenKind{"type": desktopkit.SearchKindType, "favorite": desktopkit.SearchKindOther, "tag": desktopkit.SearchKindTag, "source": desktopkit.SearchKindSource, "time": desktopkit.SearchKindTime, "extension": desktopkit.SearchKindOther}

func searchWords(buffer string) []searchWord {
	r := []rune(buffer)
	var out []searchWord
	for i := 0; i < len(r); {
		if unicode.IsSpace(r[i]) {
			i++
			continue
		}
		start := i
		var quote rune
		for i < len(r) {
			ch := r[i]
			if ch == '\\' && i+1 < len(r) {
				i += 2
				continue
			}
			if quote != 0 {
				if ch == quote {
					quote = 0
				}
				i++
				continue
			}
			if ch == '"' || ch == '\'' {
				quote = ch
				i++
				continue
			}
			if unicode.IsSpace(ch) {
				break
			}
			i++
		}
		raw := string(r[start:i])
		w := searchWord{start: start, end: i, raw: raw, committed: i < len(r) && unicode.IsSpace(r[i])}
		if r[start] != '"' && r[start] != '\'' && r[start] != '\\' {
			for _, dim := range searchDimensions {
				prefix := searchPrefixes[dim]
				if strings.HasPrefix(strings.ToLower(raw), prefix) {
					w.dimension = dim
					w.partial = literalSearchWord(raw[len(prefix):])
					break
				}
			}
			if w.dimension == "type" && strings.ContainsAny(w.partial, "/\\") {
				w.dimension = ""
			}
		}
		out = append(out, w)
	}
	return out
}

func (c searchConditions) textTerms() (terms []string, favorite bool) {
	for _, word := range searchWords(c.query) {
		if word.dimension == "tag" && word.partial == plugin.TagFavorite {
			favorite = true
			continue
		}
		terms = append(terms, literalSearchWord(word.raw))
	}
	return terms, favorite
}

// Use parsed free text while the service has no current highlight ranges.
// An active or unresolved filter word must not highlight a partial label.
func searchHighlightTerms(query string) []string {
	var terms []string
	for _, word := range searchWords(query) {
		if word.dimension == "" {
			if term := literalSearchWord(word.raw); term != "" {
				terms = append(terms, term)
			}
		}
	}
	return terms
}

func literalSearchWord(s string) string {
	if strings.HasPrefix(s, "\"") {
		if v, err := strconv.Unquote(s); err == nil {
			return v
		}
	}
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		s = s[1 : len(s)-1]
	}
	var out strings.Builder
	escape := false
	for _, r := range s {
		if escape {
			out.WriteRune(r)
			escape = false
		} else if r == '\\' {
			escape = true
		} else {
			out.WriteRune(r)
		}
	}
	if escape {
		out.WriteRune('\\')
	}
	return out.String()
}

var searchTypes = [][2]string{{"text", "文本"}, {"richtext", "富文本"}, {"image", "图片"}, {"file", "文件"}, {"folder", "文件夹"}}
var searchTimes = [][2]string{{"today", "今天"}, {"yesterday", "昨天"}, {"day_before_yesterday", "前天"}, {"last_7d", "最近 7 天"}, {"last_30d", "最近 30 天"}, {"this_week", "本周"}, {"last_week", "上周"}, {"this_month", "本月"}, {"last_month", "上月"}}

func searchChoiceLabel(choices [][2]string, id string) string {
	for _, choice := range choices {
		if choice[0] == id {
			return choice[1]
		}
	}
	return id
}

func (c searchConditions) kindLabel() string {
	if len(c.types) == 1 {
		return searchChoiceLabel(searchTypes, c.types[0])
	}
	return ""
}

func singleSearchValue(value string) []string {
	if value == "" {
		return nil
	}
	return []string{value}
}

func (c searchConditions) sourceID() string {
	if len(c.sources) == 1 {
		return c.sources[0]
	}
	return ""
}

func (d *viewState) searchCandidates(dim, partial string) []searchCandidate {
	type rankedCandidate struct {
		c    searchCandidate
		rank int
	}
	var ranked []rankedCandidate
	for _, c := range d.liveSearchValues(dim) {
		rank, ok := matchSearchCandidate(c.dimension, c.value, d.searchCandidateLabel(c), c.label, partial)
		if !ok {
			continue
		}
		if dim == "tag" && strings.TrimSpace(partial) == "" && c.dimension == "favorite" {
			rank = -1
		}
		ranked = append(ranked, rankedCandidate{c: c, rank: rank})
	}
	slices.SortStableFunc(ranked, func(a, b rankedCandidate) int { return a.rank - b.rank })
	out := make([]searchCandidate, len(ranked))
	for i, r := range ranked {
		out[i] = r.c
	}
	return out
}
func (s *historySearchState) active() (searchWord, bool) {
	for _, w := range searchWords(s.buffer) {
		if w.dimension != "" && w.start <= s.start && w.end >= s.end {
			return w, true
		}
	}
	return searchWord{}, false
}
func (s *historySearchState) withoutWord(w searchWord) string {
	r := []rune(s.buffer)
	return string(r[:w.start]) + string(r[w.end:])
}
func (s *historySearchState) removeWord(w searchWord) {
	s.buffer = s.withoutWord(w)
	s.start = w.start
	s.end = s.start
	if strings.TrimSpace(s.buffer) == "" {
		s.buffer = ""
		s.start, s.end = 0, 0
	}
	s.restore = true
	s.last = s.buffer
}
func (s *historySearchState) refresh(d *viewState) {
	if !s.initialized {
		s.buffer = s.query
		s.last = s.buffer
		s.start = len([]rune(s.buffer))
		s.end = s.start
		s.highlight = -1
		s.initialized = true
	}
	w, typed := s.active()
	if typed {
		s.options = d.searchCandidates(w.dimension, w.partial)
		if d.isQuickPanel {
			s.options = slices.DeleteFunc(s.options, func(c searchCandidate) bool {
				return s.selected(c.dimension, c.value)
			})
		}
	} else {
		s.options = nil
	}
	s.query = s.buffer
	literalFavorite := w.dimension == "tag" && w.partial == plugin.TagFavorite
	if s.open && len(s.options) > 0 && !literalFavorite {
		s.query = strings.TrimSpace(s.withoutWord(w))
	}
	if s.highlight >= len(s.options) {
		s.highlight = len(s.options) - 1
	}
}
func (c searchConditions) selected(dim, value string) bool {
	switch dim {
	case "favorite":
		return c.favorite
	case "type":
		return slices.Contains(c.types, value)
	case "source":
		return slices.Contains(c.sources, value)
	case "tag":
		return slices.Contains(c.tags, value)
	case "time":
		return c.timeRange == value
	case "extension":
		return c.extension == value
	}
	return false
}

// Never mutate a slice shared with a trial count, the previous edit or a
// dismissed panel. A blank value removes the entire dimension.
func editSearchValues(values []string, value string, multiple bool) []string {
	if value == "" || !multiple {
		return singleSearchValue(value)
	}
	if i := slices.Index(values, value); i >= 0 {
		if len(values) == 1 {
			return nil
		}
		return slices.Delete(slices.Clone(values), i, i+1)
	}
	return append(slices.Clip(values), value)
}

func (c searchSnapshot) edited(dim, value string) searchSnapshot {
	switch dim {
	case "type":
		c.types = editSearchValues(c.types, value, c.multiple)
	case "favorite":
		if value != "" && c.scope == "pinned" {
			c.scope = "all"
			c.favorite = false
		} else {
			c.favorite = value != "" && !c.favorite
		}
	case "tag":
		c.tags = editSearchValues(c.tags, value, true)
	case "source":
		c.sources = editSearchValues(c.sources, value, c.multiple)
	case "time":
		c.timeRange = value
	case "extension":
		c.extension = strings.TrimPrefix(strings.ToLower(value), ".")
	}
	if (dim == "tag" && strings.HasPrefix(c.scope, "tag:")) || (dim == "source" && strings.HasPrefix(c.scope, "device:")) {
		c.scope = "all"
	}
	return c
}

func (d *viewState) setSearchCondition(dim, value string) {
	d.applySearchSnapshot(d.searchSnapshot().edited(dim, value))
}

// The filter popover toggles a selected value off. A suggestion replaces a
// single-choice value, while a selected tag can be toggled in either control.
func (c searchSnapshot) toggled(dim, value string) searchSnapshot {
	if dim != "tag" && dim != "favorite" && c.selected(dim, value) {
		value = ""
	}
	return c.edited(dim, value)
}

func (s *historySearchState) apply(d *viewState, index int) {
	if index < 0 || index >= len(s.options) {
		return
	}
	c := s.options[index]
	d.setSearchCondition(c.dimension, c.value)
	if w, ok := s.active(); ok {
		s.removeWord(w)
	}
	s.open = false
	s.highlight = -1
	s.last = s.buffer
	s.restore = true
	s.refresh(d)
}
func (s *historySearchState) change(d *viewState, start, end int) {
	s.initialized = true
	s.start, s.end = start, end
	// Completed exact words commit left-to-right, including pasted conditions.
	var removed []searchWord
	for _, w := range searchWords(s.buffer) {
		if w.dimension == "" || !w.committed || w.end >= s.start || w.partial == "" {
			continue
		}
		for _, c := range d.searchCandidates(w.dimension, w.partial) {
			if isExactCandidateCommit(c.dimension, c.value, d.searchCandidateLabel(c), c.label, w.partial) {
				if !s.selected(c.dimension, c.value) && (c.dimension != "favorite" || d.nav.Value != "pinned") {
					d.setSearchCondition(c.dimension, c.value)
				}
				removed = append(removed, w)
				break
			}
		}
	}
	for i := len(removed) - 1; i >= 0; i-- {
		w := removed[i]
		a, b := s.start, s.end
		s.removeWord(w)
		s.start = a - (w.end - w.start)
		s.end = b - (w.end - w.start)
	}
	if strings.TrimSpace(s.buffer) == "" {
		s.buffer = ""
		s.start, s.end = 0, 0
	}
	s.last = s.buffer
	s.complete(d)
}

// A late catalogue can resolve pasted filters. Keep a dismissed flyout closed
// and preserve keyboard navigation when the current choice still exists.
func (d *viewState) refreshHistoryCompletions() {
	s := &d.search
	if !s.initialized || s.buffer == "" {
		return
	}
	wasOpen := s.open
	var choice searchCandidate
	if s.highlight >= 0 && s.highlight < len(s.options) {
		choice = s.options[s.highlight]
	}
	dismissed := s.dismissed
	s.change(d, s.start, s.end)
	if !wasOpen && dismissed {
		s.dismissed = true
		s.open = false
		s.query = s.buffer
	} else if choice.value != "" {
		if index := slices.Index(s.options, choice); index >= 0 {
			s.highlight = index
		}
	}
}

func (s *historySearchState) complete(d *viewState) {
	s.dismissed = false
	s.open = true
	s.refresh(d)
	s.open = len(s.options) != 0
	s.highlight = -1
	if s.open {
		s.highlight = 0
	}
}

func (s *historySearchState) clear(d *viewState) {
	for _, dim := range searchDimensions {
		d.setSearchCondition(dim, "")
	}
	s.favorite = false
	s.buffer, s.last = "", ""
	s.start, s.end = 0, 0
	s.highlight = -1
	s.open = false
	s.restore = true
	s.refresh(d)
}

// A badge is one filter dimension, including every tag in a multi-tag badge.
func (s *historySearchState) removeBadge(d *viewState, dimension string) {
	d.setSearchCondition(dimension, "")
	s.restore = true
	s.refresh(d)
}
func (s *historySearchState) tokens(d *viewState) []desktopkit.SearchFieldToken {
	var out []desktopkit.SearchFieldToken
	add := func(dim, value string) {
		if value != "" && value != "all" {
			out = append(out, desktopkit.SearchFieldToken{ID: dim, Field: d.tr(searchLabels[dim]), Value: value, Kind: searchKinds[dim], RemoveLabel: fmt.Sprintf(d.tr("移除%s条件"), d.tr(searchLabels[dim]))})
		}
	}
	if s.favorite && d.nav.Value != "pinned" {
		add("favorite", "★ "+d.tr("已收藏"))
	}
	add("type", d.tr(d.search.kindLabel()))
	tags := d.search.tags
	if len(tags) > 0 {
		labels := make([]string, len(tags))
		for i, id := range tags {
			labels[i] = d.tagLabel(id)
		}
		add("tag", "#"+strings.Join(labels, ", #"))
	}
	if d.search.sourceID() != "" && d.search.sourceID() != "all" {
		add("source", d.sourceName(d.search.sourceID()))
	}
	if d.search.timeRange != "" && d.search.timeRange != "all" {
		add("time", d.timeRangeLabel(s.timeRange))
	}
	if s.extension != "" {
		add("extension", "."+s.extension)
	}
	return out
}
func (s *historySearchState) key(d *viewState, key desktopkit.SearchFieldKey) bool {
	s.buffer = key.Text
	s.start, s.end = key.Start, key.End
	s.refresh(d)
	switch key.Key {
	case ui.KeyEscape:
		if s.buffer != "" || len(s.tokens(d)) > 0 {
			s.clear(d)
			return true
		}
		return false
	case ui.KeyBackspace:
		chips := s.tokens(d)
		if s.buffer != "" || len(chips) == 0 {
			return false
		}
		s.removeBadge(d, chips[len(chips)-1].ID)
		return true
	case ui.KeyDown, ui.KeyUp:
		if len(s.options) == 0 {
			return false
		}
		s.open = true
		if s.highlight < 0 && key.Key == ui.KeyUp {
			s.highlight = len(s.options) - 1
		} else if key.Key == ui.KeyDown {
			s.highlight = (s.highlight + 1) % len(s.options)
		} else {
			s.highlight = (s.highlight - 1 + len(s.options)) % len(s.options)
		}
		s.refresh(d)
		return true
	case ui.KeyTab:
		if key.Shift() {
			return false
		}
		if _, ok := s.active(); !ok || len(s.options) == 0 {
			return false
		}
		s.apply(d, max(s.highlight, 0))
		return true
	case ui.KeyEnter:
		if s.open && s.highlight >= 0 {
			s.apply(d, s.highlight)
		} else {
			s.open = false
			s.refresh(d)
		}
		return true
	}
	return false
}

type historySearchPresentation struct {
	suggestions []desktopkit.SearchSuggestion
	feedback    string
}

func (d *viewState) historySearchPresentation() historySearchPresentation {
	s := &d.search
	var suggestions []desktopkit.SearchSuggestion
	var prospective []engineapi.HistorySearchQuery
	previous := ""
	base := d.searchSnapshot()
	// Accepting a suggestion also removes its input word. This includes a
	// pending #favorite, which already filters the live results.
	active, completing := s.active()
	if completing && len(s.options) > 0 {
		base.query = s.withoutWord(active)
	}
	for _, candidate := range s.options {
		group := ""
		if candidate.dimension != previous {
			group = d.tr(searchLabels[candidate.dimension])
			previous = candidate.dimension
		}
		selected := s.selected(candidate.dimension, candidate.value) || (candidate.dimension == "favorite" && d.nav.Value == "pinned")
		var detail string
		muted := false
		if len(prospective) < maxSearchCounts {
			q := base.edited(candidate.dimension, candidate.value).buildQuery()
			prospective = append(prospective, q)
			if count, known := d.live.counts[searchQueryKey(q)]; known {
				detail = fmt.Sprintf(d.tr("%d 项"), count)
				muted = count == 0
			}
		}

		suggestions = append(suggestions, desktopkit.SearchSuggestion{ID: candidate.dimension + ":" + candidate.value, Label: d.searchCandidateLabel(candidate), Kind: candidate.kind, Group: group, Detail: detail, Selected: selected, Muted: muted})
	}

	if d.filterOpen && len(prospective) == 0 {
		prospective = d.filterPopoverProspectiveQueries()
	}
	if len(d.entries) == 0 && !d.live.foregroundLoading && d.hasActiveSearchOrFilter() && !d.unsupportedSearch() && d.live.readError == "" {
		prospective = append(prospective, d.searchRelaxationQueries()...)
	}
	if len(prospective) > 0 && d.live.ctx != nil {
		d.live.requestCounts(prospective)
	}

	feedback := ""
	if completing {
		if len(s.options) > 0 {
			feedback = d.tr("按 Enter 或 Tab 选择") + d.tr(searchLabels[active.dimension]) + d.tr("条件，保留已有搜索文字。")
		} else {
			feedback = d.tr("没有匹配的") + d.tr(searchLabels[active.dimension]) + d.tr("条件，按原文字搜索。")
		}
	}
	return historySearchPresentation{suggestions, feedback}
}

func (d *viewState) historySearch(k desktopkit.Kit, tm desktopkit.ToolbarMetrics) {
	ctx := ui.Current()
	model := &d.search
	model.refresh(d)
	revision := d.viewRevision()
	value := ui.NewSignal(model.buffer)
	open := ui.NewSignal(model.open)
	highlight := ui.NewSignal(model.highlight)
	filterOpen := ui.NewSignal(d.filterOpen)
	presentation := ui.NewSignalFunc(historySearchPresentation{}, func(a, b historySearchPresentation) bool {
		return a.feedback == b.feedback && slices.Equal(a.suggestions, b.suggestions)
	})
	var mounted desktopkit.TokenSearchResult
	restore := func() {
		if !model.restore || mounted.Editor == nil || !mounted.Input.Valid() {
			return
		}
		model.restore = false
		mounted.Editor.SetTextSelection(model.start, model.end)
		mounted.Input.Focus()
	}
	refresh := func() {
		model.refresh(d)
		value.Set(model.buffer)
		open.Set(model.open)
		highlight.Set(model.highlight)
		filterOpen.Set(d.filterOpen)
		presentation.Set(d.historySearchPresentation())
		restore()
	}
	publish := func() {
		d.nav.SetValue(d.nav.Value)
		d.publishView()
		d.live.wake()
	}
	ui.Watch(revision.Get, func(_, _ uint64) { refresh() })
	ui.Watch(highlight.Get, func(index, _ int) { model.highlight = index })
	ui.Watch(open.Get, func(visible, _ bool) {
		if model.open != visible {
			model.dismissed = !visible
			model.open = visible
			publish()
		}
	})
	ui.Watch(filterOpen.Get, func(visible, _ bool) {
		if d.filterOpen != visible {
			d.filterOpen = visible
			publish()
		}
	})
	ui.DynamicOn(func() bool {
		revision.Get()
		return tm.Narrow && !d.narrowSearchOpen
	}, func(collapsed bool) {
		if collapsed {
			model.wasFocused = false
			model.hadActivity = false
		}
		takeover := tm.Narrow && !collapsed
		returnFocus := collapsed && model.returnFocus
		if returnFocus {
			model.returnFocus = false
		}
		checkLeave := d.scheduleHistorySearchCollapse(ctx, takeover, &mounted, publish)
		model.watchHistorySearchFilter(takeover, filterOpen, checkLeave)
		mounted = k.TokenSearchField(desktopkit.TokenSearchFieldProps{
			ExternalShortcut: true, Toolbar: true, Unified: true, Compact: tm.Compact,
			Collapsed: collapsed, NarrowTakeover: takeover, ReturnFocus: returnFocus,
			ReadActiveTooltip: func() string {
				revision.Get()
				return d.historySearchTooltip()
			},
			OnExpand: func() {
				d.narrowSearchOpen = true
				model.restore = true
				model.hadActivity = false
				publish()
			},
			OnExit: func() {
				d.narrowSearchOpen = false
				model.returnFocus = takeover
				model.focusHistory = !takeover
				publish()
			},
			Label: d.tr("搜索历史"), Value: value, Placeholder: d.tr("搜索或筛选…"),
			ShortcutHint: shortcutHint(d.live.config.Config.Desktop.Shortcuts, desktopkeys.Search),
			Open:         open, Highlighted: highlight, FilterOpen: filterOpen,
			ReadTokens: func() []desktopkit.SearchFieldToken {
				revision.Get()
				return model.tokens(d)
			},
			ReadSuggestions:   func() []desktopkit.SearchSuggestion { return presentation.Get().suggestions },
			ReadFeedback:      func() string { return presentation.Get().feedback },
			ClearLabel:        d.tr("清除搜索"),
			SuggestionsFooter: d.tr("↑↓ 选择 · Enter 或 Tab 转为筛选条件 · 输入框为空时退格删除最后一个条件"),
			ReadFilterCount: func() int {
				revision.Get()
				return d.activeFilterCount()
			},
			FilterLabel: d.tr("筛选条件"),
			FilterPanel: func(hidden []desktopkit.SearchFieldToken) {
				revision.Get()
				d.filterPopover(k, hidden)
			},
			ReadLoading: func() bool {
				revision.Get()
				return d.live.showForegroundLoading()
			},
			OnKey: func(key desktopkit.SearchFieldKey) bool {
				handled := model.key(d, key)
				if handled {
					publish()
				}
				return handled
			},
			OnChange: func() {
				d.updateHistorySearchInput(value, mounted.Editor, publish)
			},
			OnFocus: func(focused bool) {
				model.wasFocused = focused
				if takeover && focused {
					model.hadActivity = true
				}
				if !focused {
					checkLeave()
				}
			},
			OnSelectionChange: func(start, end int) {
				d.updateHistorySearchSelection(start, end, publish)
			},
			OnSelect:      func(index int) { model.apply(d, index); publish() },
			OnRemoveToken: func(id string) { model.removeBadge(d, id); publish() },
			OnClear: func() {
				model.clear(d)
				d.filterOpen = false
				publish()
			},
		})
		// The editor is retained while the toolbar's other content changes.
		restore()
	})
}

func (s *historySearchState) watchHistorySearchFilter(takeover bool, open *ui.Signal[bool], checkLeave func()) {
	if takeover {
		ui.Watch(open.Get, func(visible, _ bool) {
			if visible {
				s.hadActivity = true
			} else {
				checkLeave()
			}
		})
	}
}

func (d *viewState) scheduleHistorySearchCollapse(ctx *ui.Context, takeover bool, mounted *desktopkit.TokenSearchResult, publish func()) func() {
	model := &d.search
	var cancelLeave func()
	checkLeave := func() {
		if !takeover || cancelLeave != nil || !model.hadActivity {
			return
		}
		cancelLeave = ctx.After(0, func() {
			cancelLeave = nil
			if mounted.Input.Valid() && !mounted.Input.Focused() && !d.filterOpen && !model.restore {
				d.narrowSearchOpen = false
				publish()
			}
		})
	}
	ui.OnCleanup(func() {
		if cancelLeave != nil {
			cancelLeave()
		}
	})
	return checkLeave
}

func (d *viewState) updateHistorySearchInput(value *ui.Signal[string], editor *ui.TextInputElement, publish func()) {
	model := &d.search
	model.buffer = value.Peek()
	if model.buffer == model.last {
		return
	}
	start, end := editor.TextSelection()
	model.change(d, start, end)
	if value.Peek() != model.buffer {
		value.Set(model.buffer)
		editor.SetTextSelection(model.start, model.end)
	}
	publish()
}

func (d *viewState) updateHistorySearchSelection(start, end int, publish func()) {
	model := &d.search
	if !model.restore && (model.start != start || model.end != end) {
		model.start, model.end = start, end
		model.complete(d)
		publish()
	}
}

func (d *viewState) historySearchTooltip() string {
	var parts []string
	if query := strings.TrimSpace(d.search.buffer); query != "" {
		parts = append(parts, query)
	}
	if count := d.activeFilterCount(); count > 0 {
		parts = append(parts, fmt.Sprintf("%s (%d)", d.tr("筛选条件"), count))
	}
	if len(parts) == 0 {
		return ""
	}
	return d.tr("搜索历史") + " · " + strings.Join(parts, " · ")
}

func (d *viewState) activeFilterCount() int {
	n := 0
	if d.hasExtraFavoriteFilter() {
		n++
	}
	n += len(d.search.types) + len(d.search.sources) + len(d.search.tags)
	if d.search.timeRange != "" && d.search.timeRange != "all" {
		n++
	}
	if d.search.extension != "" {
		n++
	}
	return n
}

func (d *viewState) filterPopoverSources() [][2]string {
	out := make([][2]string, 0, len(d.devices))
	seen := make(map[string]bool, len(d.devices))
	for _, dev := range d.devices {
		out = append(out, [2]string{dev.id, d.sourceName(dev.id)})
		seen[dev.id] = true
	}

	for _, cand := range d.live.catalogue["source"] {
		if cand.Value == "" || seen[cand.Value] {
			continue
		}
		label := d.historyOriginLabel(cand.Value, cand.Label)
		if label == "" {
			label = d.sourceName(cand.Value)
		}
		out = append(out, [2]string{cand.Value, label})
		seen[cand.Value] = true
	}

	return out
}

func (d *viewState) filterPopoverTags() []historyTag {
	var custom []historyTag
	for _, tag := range d.tags {
		if !tag.builtin {
			custom = append(custom, tag)
		}
	}
	return custom
}

func filterPopoverTimes() [][2]string {
	return [][2]string{{"today", "今天"}, {"yesterday", "昨天"}, {"last_7d", "最近 7 天"}, {"last_30d", "最近 30 天"}}
}

func (d *viewState) filterPopoverProspectiveQueries() []engineapi.HistorySearchQuery {
	var queries []engineapi.HistorySearchQuery
	base := d.searchSnapshot()
	add := func(dim, value string) {
		if len(queries) < maxSearchCounts {
			queries = append(queries, base.toggled(dim, value).buildQuery())
		}
	}
	add("favorite", plugin.TagFavorite)
	for _, k := range searchTypes {
		add("type", k[0])
	}
	for _, src := range d.filterPopoverSources() {
		add("source", src[0])
	}
	for _, tag := range d.filterPopoverTags() {
		add("tag", tag.id)
	}
	for _, tm := range filterPopoverTimes() {
		add("time", tm[0])
	}
	return queries
}

// filterPopover renders the U1 integrated chip-based filter popover anchored to the
// unified omnibar's trailing filter button.
func (d *viewState) renderFilterChip(k desktopkit.Kit, dim, value, label string, swatch *desktopkit.TagColor) {
	base := d.searchSnapshot()
	active := base.selected(dim, value) || (dim == "favorite" && base.scope == "pinned")
	badgeCount, hasCount := d.live.counts[searchQueryKey(base.toggled(dim, value).buildQuery())]
	key := value
	if dim == "favorite" {
		key = dim
	}
	btn := ui.ButtonBase().Key(key).Style(style.Height(26), style.Padding(0, 9, 0, 9), style.Radius(7), style.Gap(5), style.Align(style.Center)).
		Label(label).KeepFocus()
	fg := k.Color("text-primary")
	cntFg := k.Color("text-tertiary")
	if active {
		bgAlpha := float32(.11)
		borderAlpha := float32(.48)
		if k.Dark {
			bgAlpha = .20
			borderAlpha = .62
		}
		btn.Style(style.Background(k.Color("accent-500").Alpha(bgAlpha))).Style(style.BorderWidth(1), style.BorderColor(k.Color("accent-500").Alpha(borderAlpha)))
		fg = k.Color("accent-500")
		cntFg = k.Color("accent-500").Alpha(.78)
	} else {
		btn.Style(style.Hover(style.Background(k.Color("background-tertiary-default")), style.BorderColor(k.Color("border-button-hover"))))
		btn.Style(style.Background(k.SubtleCardSurface())).Style(style.BorderWidth(1), style.BorderColor(k.Color("separator-border")))
	}
	btn.Children(func() {
		if swatch != nil {
			ui.Box().Key("dot").Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(k.SwatchColor(*swatch)), style.NoShrink(true)).AccessHidden(true)
		}
		w := 500
		if active {
			w = 600
		}
		ui.Text(label).Key("l").Style(style.FontSize(12), style.FontWeight(style.Weight(w)), style.TextColor(fg), style.SingleLine(true))
		if hasCount {
			ui.Text(strconv.FormatUint(badgeCount, 10)).Key("c").Style(style.FontSize(10.5), style.TextColor(cntFg), style.SingleLine(true)).AccessHidden(true)
		}
	})
	btn.OnClick(func() {
		d.applySearchSnapshot(d.searchSnapshot().toggled(dim, value))
		d.search.refresh(d)
		d.publishView()
	})
}

func (d *viewState) filterPopover(k desktopkit.Kit, hidden []desktopkit.SearchFieldToken) {
	section := func(key, title string, body func()) {
		ui.Column().Key(key).Style(style.Gap(6)).Children(func() {
			ui.Text(title).Key("h").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
			ui.Row().Key("chips").Style(style.Gap(6), style.Wrap(true)).Children(body)
		})
	}

	ui.Column().Style(style.Padding(12, 14), style.Gap(12)).Children(func() {
		d.renderFilterPopoverHeader(k, hidden)
		section("scope", d.tr("快捷筛选"), func() {
			d.renderFilterChip(k, "favorite", plugin.TagFavorite, "★ "+d.tr("仅看已收藏"), nil)
		})
		section("type", d.tr("内容类型"), func() {
			for _, kind := range searchTypes {
				d.renderFilterChip(k, "type", kind[0], d.tr(kind[1]), nil)
			}
		})
		if sources := d.filterPopoverSources(); len(sources) > 0 {
			section("source", d.tr("来源设备"), func() {
				for _, src := range sources {
					d.renderFilterChip(k, "source", src[0], src[1], nil)
				}
			})
		}
		if tags := d.filterPopoverTags(); len(tags) > 0 {
			section("tag", d.tr("标签"), func() {
				for _, tag := range tags {
					d.renderFilterChip(k, "tag", tag.id, d.tagLabel(tag.id), &tag.color)
				}
			})
		}
		section("time", d.tr("时间范围"), func() { d.renderHistoryTimeFilters(k) })
	})
}

func (d *viewState) renderHistoryTimeFilters(k desktopkit.Kit) {
	for _, preset := range filterPopoverTimes() {
		d.renderFilterChip(k, "time", preset[0], d.tr(preset[1]), nil)
	}
}

func (d *viewState) renderFilterPopoverHeader(k desktopkit.Kit, hidden []desktopkit.SearchFieldToken) {
	ui.Row().Key("head").Style(style.Align(style.Center), style.Gap(8)).Children(func() {
		ui.Text(d.tr("筛选条件")).Key("t").Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(k.Color("text-primary")), style.Grow(1))
		if d.activeFilterCount() > 0 {
			clr := ui.ButtonBase().Key("clear-all").Style(style.Height(22), style.Padding(0, 7, 0, 7), style.Radius(5), style.Align(style.Center), style.Justify(style.Center)).
				Label(d.tr("清除全部")).KeepFocus()
			clr.Style(style.Hover(style.Background(k.Color("background-secondary-hover"))))
			clr.Children(func() {
				ui.Text(d.tr("清除全部")).Style(style.FontSize(11.5), style.FontWeight(500), style.TextColor(k.Color("accent-500")), style.SingleLine(true))
			})
			clr.OnClick(func() {
				d.search.clear(d)
				d.filterOpen = false
				d.publishView()
			})
		}
	})

	if len(hidden) > 0 {
		ui.Row().Key("active").Style(style.Gap(6), style.Wrap(true)).Children(func() {
			for _, token := range hidden {
				k.SearchToken(desktopkit.SearchTokenProps{
					Field: token.Field, Value: token.Value, Kind: token.Kind, RemoveLabel: token.RemoveLabel,
					OnRemove: func() {
						d.search.removeBadge(d, token.ID)
						d.search.restore = false
						d.publishView()
					},
				}).Key("active:" + token.ID).Style(style.MaxWidth(300))
			}
		})
	}
}
