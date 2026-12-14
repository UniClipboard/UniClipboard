package usecase

import (
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/engine/internal/ids"
)

type HistorySearchType = history.SearchType
type HistoryTagMatch = history.TagMatch
type HistorySearchSort = history.Sort

const (
	HistorySearchSortCreatedAt = history.CreatedAt
	HistorySearchSortRecentUse = history.RecentUse
)

type HistorySearchSource = history.Source[ids.Device]
type HistorySearchQuery = history.Query[ids.Device]

type HistorySearchRequest struct {
	Query  HistorySearchQuery `json:"query"`
	Cursor string             `json:"cursor,omitempty"`
	Limit  int                `json:"limit,omitempty"`
}
type HistorySearchRange = history.Range
type HistorySearchPreview = history.Preview
type HistorySearchHit struct {
	Item    HistoryItem          `json:"item"`
	Preview HistorySearchPreview `json:"preview"`
}
type HistorySearchPage struct {
	Hits            []HistorySearchHit `json:"hits"`
	NextCursor      string             `json:"next_cursor,omitempty"`
	HistoryRevision uint64             `json:"history_revision,string"`
	EvaluatedAtMs   int64              `json:"evaluated_at_ms"`
	IndexIncomplete bool               `json:"index_incomplete,omitempty"`
}
type HistorySearchCandidatesRequest = history.CandidatesRequest
type HistorySearchCandidate struct {
	Value  string               `json:"value"`
	Label  string               `json:"label"`
	Source *HistorySearchSource `json:"source,omitempty"`
}
type HistorySearchCandidatesPage struct {
	Candidates      []HistorySearchCandidate `json:"candidates"`
	NextCursor      string                   `json:"next_cursor,omitempty"`
	HistoryRevision uint64                   `json:"history_revision,string"`
	EvaluatedAtMs   int64                    `json:"evaluated_at_ms"`
}
type HistorySearchCountsRequest struct {
	Queries []HistorySearchQuery `json:"queries"`
}
type HistorySearchCounts = history.Counts
