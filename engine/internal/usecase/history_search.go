package usecase

import (
	"context"

	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"

	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/engine/internal/ids"
)

func (e *Node) SearchHistory(ctx context.Context, req HistorySearchRequest) (HistorySearchPage, error) {
	release, err := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryContent)
	if err != nil {
		return HistorySearchPage{}, err
	}
	defer release()
	matches, failure := req.Query.Search(ctx, e.hist, req.Cursor, req.Limit)
	if failure != nil {
		return HistorySearchPage{}, failure
	}
	page := HistorySearchPage{Hits: make([]HistorySearchHit, len(matches.Items)), NextCursor: matches.NextCursor,
		HistoryRevision: matches.Revision, EvaluatedAtMs: matches.EvaluatedAtMs, IndexIncomplete: matches.IndexIncomplete}
	for i, hit := range matches.Items {
		page.Hits[i] = HistorySearchHit{Item: e.historyItem(hit.Item), Preview: matches.Preview(hit)}
	}
	return page, nil
}

func (e *Node) CountHistorySearches(ctx context.Context, req HistorySearchCountsRequest) (HistorySearchCounts, error) {
	release, err := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryContent)
	if err != nil {
		return HistorySearchCounts{}, err
	}
	defer release()
	return history.Count(ctx, e.hist, req.Queries)
}

func (e *Node) ListHistorySearchCandidates(ctx context.Context, req HistorySearchCandidatesRequest) (HistorySearchCandidatesPage, error) {
	release, err := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryContent)
	if err != nil {
		return HistorySearchCandidatesPage{}, err
	}
	defer release()
	values, failure := e.hist.Candidates(ctx, req)
	if failure != nil {
		return HistorySearchCandidatesPage{}, failure
	}
	page := HistorySearchCandidatesPage{Candidates: make([]HistorySearchCandidate, len(values.Items)),
		HistoryRevision: values.Revision, EvaluatedAtMs: values.EvaluatedAtMs, NextCursor: values.NextCursor}
	for i, v := range values.Items {
		c := HistorySearchCandidate{Value: v.Value, Label: v.Label}
		if v.Kind != "" {
			c.Source = &HistorySearchSource{Kind: v.Kind, DeviceID: ids.Device(v.DeviceID)}
		}
		page.Candidates[i] = c
	}
	return page, nil
}
