package api

import (
	"context"

	engapi "github.com/uniclipboard/unic/engine/api"
)

type HistorySearchHit struct {
	Item    HistoryItem                 `json:"item"`
	Preview engapi.HistorySearchPreview `json:"preview"`
}
type HistorySearchPage struct {
	Hits            []HistorySearchHit `json:"hits"`
	NextCursor      string             `json:"next_cursor,omitempty"`
	HistoryRevision uint64             `json:"history_revision,string"`
	EvaluatedAtMs   int64              `json:"evaluated_at_ms"`
	IndexIncomplete bool               `json:"index_incomplete,omitempty"`
}
type HistorySearchBackend interface {
	SearchHistory(context.Context, engapi.HistorySearchRequest) (HistorySearchPage, error)
	ListHistorySearchCandidates(context.Context, engapi.HistorySearchCandidatesRequest) (engapi.HistorySearchCandidatesPage, error)
	CountHistorySearches(context.Context, engapi.HistorySearchCountsRequest) (engapi.HistorySearchCounts, error)
}

func (c *Client) SearchHistory(ctx context.Context, q engapi.HistorySearchRequest) (out HistorySearchPage, err error) {
	err = c.do(ctx, "POST", "/v1/history/search", q, &out)
	return
}
func (c *Client) ListHistorySearchCandidates(ctx context.Context, q engapi.HistorySearchCandidatesRequest) (out engapi.HistorySearchCandidatesPage, err error) {
	err = c.do(ctx, "POST", "/v1/history/search/candidates", q, &out)
	return
}
func (c *Client) CountHistorySearches(ctx context.Context, q engapi.HistorySearchCountsRequest) (out engapi.HistorySearchCounts, err error) {
	err = c.do(ctx, "POST", "/v1/history/search/counts", q, &out)
	return
}
