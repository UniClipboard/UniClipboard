package engine

import (
	"slices"
	"testing"

	"github.com/uniclipboard/unic/engine/api"
)

func applyHistoryItem(t *testing.T, e *Engine, hb *clipboardHost, id api.HistoryID) {
	t.Helper()
	tk, err := e.BeginApplyHistory(bg, api.ApplyHistoryRequest{
		HistoryID:        id,
		UserRestore:      true,
		ExpectedEpoch:    hb.epoch,
		ExpectedSequence: hb.seq,
	})
	if err != nil {
		t.Fatalf("BeginApplyHistory(%s): %v", id, err)
	}
	hb.seq++
	if err := e.ReportApplyResult(bg, api.ApplyResult{
		Token:           tk.Token,
		Outcome:         api.ApplyOutcomeApplied,
		BaselineLeaseID: tk.LeaseID,
		Epoch:           hb.epoch,
		Sequence:        hb.seq,
	}); err != nil {
		t.Fatalf("ReportApplyResult(%s): %v", id, err)
	}
	_ = e.ReleaseContent(bg, tk.LeaseID)
}

func searchHitIDs(t *testing.T, e *Engine, q api.HistorySearchQuery) []api.HistoryID {
	t.Helper()
	page, err := e.SearchHistory(bg, api.HistorySearchRequest{Query: q, Limit: 50})
	if err != nil {
		t.Fatalf("SearchHistory(%+v): %v", q, err)
	}
	ids := make([]api.HistoryID, len(page.Hits))
	for i, h := range page.Hits {
		ids[i] = h.Item.ID
	}
	return ids
}

func TestSearchHistoryRecentUseSortAndPersistence(t *testing.T) {
	n := newContentNode(t, withHost)
	start(t, n)
	hb := newHost(t, n.e)
	hb.must(api.ObserveBaseline, "")

	a := commitText(t, n.e, "sort-a", "item A")
	b := commitText(t, n.e, "sort-b", "item B")
	c := commitText(t, n.e, "sort-c", "item C")

	// Default (omitted) and created_at both return C -> B -> A.
	wantCreated := []api.HistoryID{c.HistoryID, b.HistoryID, a.HistoryID}
	if got := searchHitIDs(t, n.e, api.HistorySearchQuery{}); !slices.Equal(got, wantCreated) {
		t.Fatalf("default order = %v, want %v", got, wantCreated)
	}
	if got := searchHitIDs(t, n.e, api.HistorySearchQuery{Sort: api.HistorySearchSortCreatedAt}); !slices.Equal(got, wantCreated) {
		t.Fatalf("created_at order = %v, want %v", got, wantCreated)
	}
	// Before any apply, recent_use falls back to creation order.
	if got := searchHitIDs(t, n.e, api.HistorySearchQuery{Sort: api.HistorySearchSortRecentUse}); !slices.Equal(got, wantCreated) {
		t.Fatalf("initial recent_use order = %v, want %v", got, wantCreated)
	}

	// Applying A moves A to the front in recent_use while leaving created_at unchanged.
	applyHistoryItem(t, n.e, hb, a.HistoryID)
	wantRecent := []api.HistoryID{a.HistoryID, c.HistoryID, b.HistoryID}
	if got := searchHitIDs(t, n.e, api.HistorySearchQuery{Sort: api.HistorySearchSortRecentUse}); !slices.Equal(got, wantRecent) {
		t.Fatalf("after apply A, recent_use = %v, want %v", got, wantRecent)
	}
	if got := searchHitIDs(t, n.e, api.HistorySearchQuery{Sort: api.HistorySearchSortCreatedAt}); !slices.Equal(got, wantCreated) {
		t.Fatalf("after apply A, created_at = %v, want %v", got, wantCreated)
	}

	itemA, err := n.e.GetItem(bg, a.HistoryID)
	if err != nil {
		t.Fatal(err)
	}
	if itemA.LastUsedAtMs <= 0 {
		t.Fatalf("expected LastUsedAtMs > 0 for applied item A, got %d", itemA.LastUsedAtMs)
	}
	itemB, err := n.e.GetItem(bg, b.HistoryID)
	if err != nil {
		t.Fatal(err)
	}
	if itemB.LastUsedAtMs != 0 {
		t.Fatalf("expected LastUsedAtMs == 0 for unused item B, got %d", itemB.LastUsedAtMs)
	}

	// Cursor pagination under recent_use must return all items in exact order without gaps or duplicates.
	p1, err := n.e.SearchHistory(bg, api.HistorySearchRequest{
		Query: api.HistorySearchQuery{Sort: api.HistorySearchSortRecentUse},
		Limit: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(p1.Hits) != 2 || p1.Hits[0].Item.ID != a.HistoryID || p1.Hits[1].Item.ID != c.HistoryID || p1.NextCursor == "" {
		t.Fatalf("unexpected page 1: hits=%d cursor=%q", len(p1.Hits), p1.NextCursor)
	}
	p2, err := n.e.SearchHistory(bg, api.HistorySearchRequest{
		Query:  api.HistorySearchQuery{Sort: api.HistorySearchSortRecentUse},
		Limit:  2,
		Cursor: p1.NextCursor,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(p2.Hits) != 1 || p2.Hits[0].Item.ID != b.HistoryID || p2.NextCursor != "" {
		t.Fatalf("unexpected page 2: hits=%d cursor=%q", len(p2.Hits), p2.NextCursor)
	}

	// Reusing a recent_use cursor with created_at must fail with CodeConflict.
	if _, err := n.e.SearchHistory(bg, api.HistorySearchRequest{
		Query:  api.HistorySearchQuery{Sort: api.HistorySearchSortCreatedAt},
		Limit:  2,
		Cursor: p1.NextCursor,
	}); code(err) != api.CodeConflict {
		t.Fatalf("cross-sort cursor err = %v, want CodeConflict", err)
	}

	// Invalid sort value must return CodeInvalidArgument.
	if _, err := n.e.SearchHistory(bg, api.HistorySearchRequest{
		Query: api.HistorySearchQuery{Sort: "bogus"},
	}); code(err) != api.CodeInvalidArgument {
		t.Fatalf("invalid sort err = %v, want CodeInvalidArgument", err)
	}

	// Reopen the same profile and verify recent_use order persists across restarts.
	if err := n.e.Close(bg); err != nil {
		t.Fatal(err)
	}
	opts, f := newOpts(t, n.dir)
	reopenedEngine, err := New(bg, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopenedEngine.Close(bg) })
	start(t, node{reopenedEngine, f, n.dir})
	if got := searchHitIDs(t, reopenedEngine, api.HistorySearchQuery{Sort: api.HistorySearchSortRecentUse}); !slices.Equal(got, wantRecent) {
		t.Fatalf("after restart, recent_use = %v, want %v", got, wantRecent)
	}
}
