package history

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
)

const searchTimeout = 2 * time.Second

type Range struct {
	Start int `json:"start"`
	End   int `json:"end"`
}
type Preview struct {
	Text       string  `json:"text"`
	Highlights []Range `json:"highlights"`
	MatchKind  string  `json:"match_kind,omitempty"`
}
type CandidatesRequest struct {
	Field  string `json:"field"`
	Prefix string `json:"prefix,omitempty"`
	Cursor string `json:"cursor,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}
type Counts struct {
	Counts          []uint64 `json:"counts"`
	HistoryRevision uint64   `json:"history_revision,string"`
	EvaluatedAtMs   int64    `json:"evaluated_at_ms"`
}

// List is metadata only. Search and catalogue access have a separate
// admission policy and deadline. All three use one extra row as lookahead.
type Page[T any] struct {
	Items         []T
	NextCursor    string
	Revision      uint64
	EvaluatedAtMs int64
}

// A window carries one clock sample and a fixed upper sequence through
// both the database read and the choice of a continuation key.
type window struct {
	cursor
	now   int64
	limit int
}

func (h *Records) window(query binding, token string, limit int) (window, *fault.Error) {
	now := Now().UnixMilli()
	c, err := h.resume(query, token)
	return window{cursor: c, limit: limit, now: now}, err
}

func (h *Records) searchWindow(scope string, query any, token string, n int) (window, *fault.Error) {
	limit, err := pageLimit(n, "search limit")
	if err != nil {
		return window{}, err
	}
	return h.window(searchBinding(scope, query), token, limit)
}

func page[T any](w window, rows []T, rev uint64) (Page[T], *T) {
	p := Page[T]{Items: rows, Revision: rev, EvaluatedAtMs: w.now}
	if len(rows) <= w.limit {
		return p, nil
	}
	p.Items = rows[:w.limit]
	return p, &rows[w.limit-1]
}

func pageLimit(n int, field string) (int, *fault.Error) {
	const maxLimit = 200
	if n == 0 {
		return 50, nil
	}
	if n < 1 || n > maxLimit {
		return 0, fault.Invalidf("%s must be between 1 and %d", field, maxLimit)
	}
	return n, nil
}

func (f Filter[D]) List(h *Records, token string, n int) (Page[store.HistoryItem], error) {
	limit, err := pageLimit(n, "Limit")
	if err != nil {
		return Page[store.HistoryItem]{}, err
	}
	filter, err := f.normalize()
	if err != nil {
		return Page[store.HistoryItem]{}, err
	}
	w, err := h.window(listBinding(f), token, limit)
	if err != nil {
		return Page[store.HistoryItem]{}, err
	}
	read := store.HistoryQuery{Filter: filter, Limit: w.limit + 1, NowMs: w.now, Upper: w.Upper, After: w.After, AfterTime: w.AfterTime}
	h.Visibility.RLock()
	items, rev, newest, dbErr := h.db.ListHistory(read)
	h.Visibility.RUnlock()
	if dbErr != nil {
		return Page[store.HistoryItem]{}, StoreError(dbErr)
	}
	p, last := page(w, items, rev)
	if last != nil {
		p.NextCursor = h.next(w.cursor, newest, *last, CreatedAt)
	}
	return p, nil
}

type Matches struct {
	Page[store.SearchHit]
	IndexIncomplete bool
	terms           []string
}

func searchError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return fault.Context(ctx.Err())
	}
	if errors.Is(err, store.ErrSearchIncomplete) {
		return fault.New(fault.Unavailable, "the search index is incomplete")
	}
	return fault.New(fault.Unavailable, "cannot read history search")
}

func (q Query[D]) Search(ctx context.Context, h *Records, token string, n int) (Matches, error) {
	ctx, cancel := context.WithTimeout(ctx, searchTimeout)
	defer cancel()
	filter, err := q.normalize()
	if err != nil {
		return Matches{}, err
	}
	w, err := h.searchWindow("search", q, token, n)
	if err != nil {
		return Matches{}, err
	}
	read := store.SearchRead{Filter: filter, NowMs: w.now, Limit: w.limit + 1, Upper: w.Upper, After: w.After, AfterTime: w.AfterTime}
	h.Visibility.RLock()
	hits, rev, newest, complete, dbErr := h.db.SearchHistory(ctx, read)
	h.Visibility.RUnlock()
	if dbErr != nil {
		return Matches{}, searchError(ctx, dbErr)
	}
	p, last := page(w, hits, rev)
	if last != nil {
		p.NextCursor = h.next(w.cursor, newest, last.Item, q.Sort)
	}
	return Matches{Page: p, IndexIncomplete: !complete, terms: filter.Terms}, nil
}

func (m Matches) Preview(hit store.SearchHit) Preview {
	p := Preview{Text: hit.Preview, MatchKind: hit.MatchKind, Highlights: []Range{}}
	if len(m.terms) == 0 {
		return p
	}
	lower := strings.ToLower(hit.Preview)
	start := 0
	for offset := range lower {
		for _, t := range m.terms {
			if !strings.HasPrefix(lower[offset:], t) {
				continue
			}
			end := start + utf8.RuneCountInString(t)
			last := len(p.Highlights) - 1
			if last >= 0 && start <= p.Highlights[last].End {
				p.Highlights[last].End = max(end, p.Highlights[last].End)
			} else {
				p.Highlights = append(p.Highlights, Range{Start: start, End: end})
			}
		}
		start++
	}
	return p
}

func Count[D ~string](ctx context.Context, h *Records, queries []Query[D]) (Counts, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if len(queries) > 32 {
		return Counts{}, fault.New(fault.InvalidArgument, "too many search count queries")
	}
	filters := make([]store.SearchFilter, 0, len(queries))
	for _, q := range queries {
		filter, eerr := q.normalize()
		if eerr != nil {
			return Counts{}, eerr
		}
		filters = append(filters, filter)
	}
	now := Now().UnixMilli()
	h.Visibility.RLock()
	counts, rev, serr := h.db.CountHistorySearches(ctx, filters, now)
	h.Visibility.RUnlock()
	if serr != nil {
		return Counts{}, searchError(ctx, serr)
	}
	if counts == nil {
		counts = []uint64{}
	}
	return Counts{Counts: counts, HistoryRevision: rev, EvaluatedAtMs: now}, nil
}

func (h *Records) Candidates(ctx context.Context, req CandidatesRequest) (Page[store.SearchCandidate], error) {
	ctx, cancel := context.WithTimeout(ctx, searchTimeout)
	defer cancel()
	if (req.Field != "tag" && req.Field != "source" && req.Field != "extension") || !validText(req.Prefix, 4096) {
		return Page[store.SearchCandidate]{}, fault.New(fault.InvalidArgument, "invalid search catalogue request")
	}
	prefix := strings.ToLower(req.Prefix)
	w, err := h.searchWindow("catalogue", []string{req.Field, prefix}, req.Cursor, req.Limit)
	if err != nil {
		return Page[store.SearchCandidate]{}, err
	}
	h.Visibility.RLock()
	vs, rev, serr := h.db.SearchCandidates(ctx, req.Field, prefix, w.SearchAfter, plugin.TagFavorite, w.limit+1, w.now)
	h.Visibility.RUnlock()
	if serr != nil {
		return Page[store.SearchCandidate]{}, searchError(ctx, serr)
	}
	p, last := page(w, vs, rev)
	if last != nil {
		w.SearchAfter = last.Key
		p.NextCursor = h.seal(w.cursor)
	}
	return p, nil
}
