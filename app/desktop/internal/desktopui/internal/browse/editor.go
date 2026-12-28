package browse

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	"github.com/uniclipboard/unic/plugin"
)

type Candidate struct {
	Dimension, Value, Label string
	Kind                    desktopkit.SearchTokenKind
}

// Accepted filters use stable catalogue IDs. Query text excludes an active
// completion and may differ from the editable buffer.
type Conditions struct {
	Query, TimeRange, Extension string
	Types, Tags, Sources        []string
	Favorite                    bool
}

func (d *View) Filters() history.Filters {
	s := d.Search.Conditions
	criteria := desktopmodel.HistoryCriteria{
		Text: s.Query, TimeRange: s.TimeRange, Extension: s.Extension,
		Types: s.Types, Tags: s.Tags, Sources: s.Sources, Favorite: s.Favorite,
		Scope: d.Scope.Value, Order: d.SortMode(),
	}
	return history.Filters{HistoryCriteria: criteria, Multiple: d.Multiple}
}

func (d *View) ApplyFilters(next history.Filters) {
	d.Scope.Value = next.Scope
	d.Search.Conditions = Conditions{Query: next.Text, TimeRange: next.TimeRange, Extension: next.Extension, Types: next.Types, Tags: next.Tags, Sources: next.Sources, Favorite: next.Favorite}
}

type Editor struct {
	Conditions
	Buffer, Last                          string
	Start, End, Highlight                 int
	Open, Initialized, Restore, Dismissed bool
	WasFocused, HadActivity, ReturnFocus  bool
	FocusHistory                          bool
	Options                               []Candidate
}

var Labels = map[string]string{"type": "类型", "favorite": "收藏", "tag": "标签", "source": "设备", "time": "时间", "extension": "扩展名"}

var searchKinds = map[string]desktopkit.SearchTokenKind{"type": desktopkit.SearchKindType, "favorite": desktopkit.SearchKindOther, "tag": desktopkit.SearchKindTag, "source": desktopkit.SearchKindSource, "time": desktopkit.SearchKindTime, "extension": desktopkit.SearchKindOther}

// Use parsed free text while the service has no current highlight ranges.
// An active or unresolved filter word must not highlight a partial label.
func HighlightTerms(query string) []string {
	var terms []string
	for _, word := range history.Words(query) {
		if word.Dimension == "" {
			if term := history.Literal(word.Raw); term != "" {
				terms = append(terms, term)
			}
		}
	}
	return terms
}

var Types = [][2]string{{"text", "文本"}, {"richtext", "富文本"}, {"image", "图片"}, {"file", "文件"}, {"folder", "文件夹"}}

var Times = [][2]string{{"today", "今天"}, {"yesterday", "昨天"}, {"day_before_yesterday", "前天"}, {"last_7d", "最近 7 天"}, {"last_30d", "最近 30 天"}, {"this_week", "本周"}, {"last_week", "上周"}, {"this_month", "本月"}, {"last_month", "上月"}}

func SearchChoiceLabel(choices [][2]string, id string) string {
	for _, choice := range choices {
		if choice[0] == id {
			return choice[1]
		}
	}
	return id
}

func (c Conditions) KindLabel() string {
	if len(c.Types) == 1 {
		return SearchChoiceLabel(Types, c.Types[0])
	}
	return ""
}

func (c Conditions) SourceID() string {
	if len(c.Sources) == 1 {
		return c.Sources[0]
	}
	return ""
}

func (d *View) searchCandidates(dim, partial string) []Candidate {
	type rankedCandidate struct {
		c    Candidate
		rank int
	}
	var ranked []rankedCandidate
	for _, c := range d.liveSearchValues(dim) {
		rank, ok := MatchSearchCandidate(c.Dimension, c.Value, d.CandidateLabel(c), c.Label, partial)
		if !ok {
			continue
		}
		if dim == "tag" && strings.TrimSpace(partial) == "" && c.Dimension == "favorite" {
			rank = -1
		}
		ranked = append(ranked, rankedCandidate{c: c, rank: rank})
	}
	slices.SortStableFunc(ranked, func(a, b rankedCandidate) int { return a.rank - b.rank })
	out := make([]Candidate, len(ranked))
	for i, r := range ranked {
		out[i] = r.c
	}
	return out
}

func (s *Editor) Active() (history.Word, bool) {
	for _, w := range history.Words(s.Buffer) {
		if w.Dimension != "" && w.Start <= s.Start && w.End >= s.End {
			return w, true
		}
	}
	return history.Word{}, false
}

func (s *Editor) WithoutWord(w history.Word) string {
	r := []rune(s.Buffer)
	return string(r[:w.Start]) + string(r[w.End:])
}

func (s *Editor) removeWord(w history.Word) {
	s.Buffer = s.WithoutWord(w)
	s.Start = w.Start
	s.End = s.Start
	if strings.TrimSpace(s.Buffer) == "" {
		s.Buffer = ""
		s.Start, s.End = 0, 0
	}
	s.Restore = true
	s.Last = s.Buffer
}

func (s *Editor) Refresh(d *View) {
	if !s.Initialized {
		s.Buffer = s.Query
		s.Last = s.Buffer
		s.Start = len([]rune(s.Buffer))
		s.End = s.Start
		s.Highlight = -1
		s.Initialized = true
	}
	w, typed := s.Active()
	if typed {
		s.Options = d.searchCandidates(w.Dimension, w.Partial)
		if d.Multiple {
			s.Options = slices.DeleteFunc(s.Options, func(c Candidate) bool {
				return d.Filters().Selected(c.Dimension, c.Value)
			})
		}
	} else {
		s.Options = nil
	}
	s.Query = s.Buffer
	literalFavorite := w.Dimension == "tag" && w.Partial == plugin.TagFavorite
	if s.Open && len(s.Options) > 0 && !literalFavorite {
		s.Query = strings.TrimSpace(s.WithoutWord(w))
	}
	if s.Highlight >= len(s.Options) {
		s.Highlight = len(s.Options) - 1
	}
}

func (d *View) EditFilter(dim, value string) {
	d.ApplyFilters(d.Filters().Edit(dim, value))
}

func (s *Editor) Apply(d *View, index int) {
	if index < 0 || index >= len(s.Options) {
		return
	}
	c := s.Options[index]
	d.EditFilter(c.Dimension, c.Value)
	if w, ok := s.Active(); ok {
		s.removeWord(w)
	}
	s.Open = false
	s.Highlight = -1
	s.Last = s.Buffer
	s.Restore = true
	s.Refresh(d)
}

func (s *Editor) Change(d *View, start, end int) {
	s.Initialized = true
	s.Start, s.End = start, end
	// Completed exact words commit left-to-right, including pasted conditions.
	var removed []history.Word
	for _, w := range history.Words(s.Buffer) {
		if w.Dimension == "" || !w.Committed || w.End >= s.Start || w.Partial == "" {
			continue
		}
		for _, c := range d.searchCandidates(w.Dimension, w.Partial) {
			if isExactCandidateCommit(c.Dimension, c.Value, d.CandidateLabel(c), c.Label, w.Partial) {
				if !d.Filters().Selected(c.Dimension, c.Value) && (c.Dimension != "favorite" || d.Scope.Value != "pinned") {
					d.EditFilter(c.Dimension, c.Value)
				}
				removed = append(removed, w)
				break
			}
		}
	}
	for _, w := range slices.Backward(removed) {
		a, b := s.Start, s.End
		s.removeWord(w)
		s.Start = a - (w.End - w.Start)
		s.End = b - (w.End - w.Start)
	}
	if strings.TrimSpace(s.Buffer) == "" {
		s.Buffer = ""
		s.Start, s.End = 0, 0
	}
	s.Last = s.Buffer
	s.complete(d)
}

// A late catalogue can resolve pasted filters. Keep a dismissed flyout closed
// and preserve keyboard navigation when the current choice still exists.
func (d *View) refreshHistoryCompletions() {
	s := &d.Search
	if !s.Initialized || s.Buffer == "" {
		return
	}
	wasOpen := s.Open
	var choice Candidate
	if s.Highlight >= 0 && s.Highlight < len(s.Options) {
		choice = s.Options[s.Highlight]
	}
	dismissed := s.Dismissed
	s.Change(d, s.Start, s.End)
	if !wasOpen && dismissed {
		s.Dismissed = true
		s.Open = false
		s.Query = s.Buffer
	} else if choice.Value != "" {
		if index := slices.Index(s.Options, choice); index >= 0 {
			s.Highlight = index
		}
	}
}

func (s *Editor) complete(d *View) {
	s.Dismissed = false
	s.Open = true
	s.Refresh(d)
	s.Open = len(s.Options) != 0
	s.Highlight = -1
	if s.Open {
		s.Highlight = 0
	}
}

func (s *Editor) Clear(d *View) {
	for _, dim := range history.Dimensions() {
		d.EditFilter(dim, "")
	}
	s.Favorite = false
	s.Buffer, s.Last = "", ""
	s.Start, s.End = 0, 0
	s.Highlight = -1
	s.Open = false
	s.Restore = true
	s.Refresh(d)
}

// A badge is one filter dimension, including every tag in a multi-tag badge.
func (s *Editor) RemoveBadge(d *View, dimension string) {
	d.EditFilter(dimension, "")
	s.Restore = true
	s.Refresh(d)
}

func (s *Editor) Tokens(d *View) []desktopkit.SearchFieldToken {
	var out []desktopkit.SearchFieldToken
	add := func(dim, value string) {
		if value != "" && value != "all" {
			out = append(out, desktopkit.SearchFieldToken{ID: dim, Field: d.Tr(Labels[dim]), Value: value, Kind: searchKinds[dim], RemoveLabel: fmt.Sprintf(d.Tr("移除%s条件"), d.Tr(Labels[dim]))})
		}
	}
	if s.Favorite && d.Scope.Value != "pinned" {
		add("favorite", "★ "+d.Tr("已收藏"))
	}
	add("type", d.Tr(d.Search.KindLabel()))
	tags := d.Search.Tags
	if len(tags) > 0 {
		labels := make([]string, len(tags))
		for i, id := range tags {
			labels[i] = d.TagLabel(id)
		}
		add("tag", "#"+strings.Join(labels, ", #"))
	}
	if d.Search.SourceID() != "" && d.Search.SourceID() != "all" {
		add("source", d.SourceName(d.Search.SourceID()))
	}
	if d.Search.TimeRange != "" && d.Search.TimeRange != "all" {
		add("time", d.TimeRangeLabel(s.TimeRange))
	}
	if s.Extension != "" {
		add("extension", "."+s.Extension)
	}
	return out
}

func (s *Editor) Key(d *View, key desktopkit.SearchFieldKey) bool {
	s.Buffer = key.Text
	s.Start, s.End = key.Start, key.End
	s.Refresh(d)
	switch key.Key {
	case ui.KeyEscape:
		if s.Buffer != "" || len(s.Tokens(d)) > 0 {
			s.Clear(d)
			return true
		}
		return false
	case ui.KeyBackspace:
		chips := s.Tokens(d)
		if s.Buffer != "" || len(chips) == 0 {
			return false
		}
		s.RemoveBadge(d, chips[len(chips)-1].ID)
		return true
	case ui.KeyDown, ui.KeyUp:
		if len(s.Options) == 0 {
			return false
		}
		s.Open = true
		if s.Highlight < 0 && key.Key == ui.KeyUp {
			s.Highlight = len(s.Options) - 1
		} else if key.Key == ui.KeyDown {
			s.Highlight = (s.Highlight + 1) % len(s.Options)
		} else {
			s.Highlight = (s.Highlight - 1 + len(s.Options)) % len(s.Options)
		}
		s.Refresh(d)
		return true
	case ui.KeyTab:
		if key.Shift() {
			return false
		}
		if _, ok := s.Active(); !ok || len(s.Options) == 0 {
			return false
		}
		s.Apply(d, max(s.Highlight, 0))
		return true
	case ui.KeyEnter:
		if s.Open && s.Highlight >= 0 {
			s.Apply(d, s.Highlight)
		} else {
			s.Open = false
			s.Refresh(d)
		}
		return true
	}
	return false
}

func (s *Editor) WatchHistorySearchFilter(takeover bool, open *ui.Signal[bool], checkLeave func()) {
	if takeover {
		ui.Watch(open.Get, func(visible, _ bool) {
			if visible {
				s.HadActivity = true
			} else {
				checkLeave()
			}
		})
	}
}

func (d *View) UpdateHistorySearchInput(value *ui.Signal[string], editor *ui.TextInputElement, publish func()) {
	model := &d.Search
	model.Buffer = value.Peek()
	if model.Buffer == model.Last {
		return
	}
	start, end := editor.TextSelection()
	model.Change(d, start, end)
	if value.Peek() != model.Buffer {
		value.Set(model.Buffer)
		editor.SetTextSelection(model.Start, model.End)
	}
	publish()
}

func (d *View) UpdateHistorySearchSelection(start, end int, publish func()) {
	model := &d.Search
	if !model.Restore && (model.Start != start || model.End != end) {
		model.Start, model.End = start, end
		model.complete(d)
		publish()
	}
}

func (d *View) ActiveFilterCount() int {
	n := 0
	if d.Filters().HasExtraFavoriteFilter() {
		n++
	}
	n += len(d.Search.Types) + len(d.Search.Sources) + len(d.Search.Tags)
	if d.Search.TimeRange != "" && d.Search.TimeRange != "all" {
		n++
	}
	if d.Search.Extension != "" {
		n++
	}
	return n
}
