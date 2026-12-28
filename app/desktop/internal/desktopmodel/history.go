// Package desktopmodel contains the values shared by Desktop workflows and views.
package desktopmodel

import engineapi "github.com/uniclipboard/unic/engine/api"

// HistoryCriteria excludes the active completion, edit buffer and caret.
type HistoryCriteria struct {
	Text, TimeRange, Extension string
	Types, Tags, Sources       []string
	Favorite                   bool
	Scope                      string
	Order                      engineapi.HistorySearchSort
}

// HistoryRow contains only facts needed to render a search match. Payload
// parts, transport cursors and operation records stay with the reader.
type HistoryRow struct {
	ID, Kind, Source, SourceBackendID  string
	LastSeenAt, LastUsedAt, TotalBytes int64
	Tags                               []string
	Preview                            engineapi.HistorySearchPreview
}

type SearchProblem string

const (
	SearchFailed  SearchProblem = "failed"
	SearchInvalid SearchProblem = "invalid"
)

// HistoryPage is a read-only observation of one session. Kind is set only
// for a cold open, scope change or refinement. An unchanged revision carries
// no replacement rows. The binding keeps the composed list and detail.
type HistoryPage struct {
	Criteria                 HistoryCriteria
	Kind                     string
	Unchanged, FollowedHead  bool
	Loading, Connected       bool
	Problem                  SearchProblem
	Rows                     []HistoryRow
	Selected                 string
	OpenedPending            bool
	HasMore, IndexIncomplete bool
	Revision                 uint64
}
