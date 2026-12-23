package history

import (
	"context"
	"errors"
	"slices"

	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

const historyCheckpointLimit = 128
const PageSize = 50

type historyCheckpoint struct {
	offset int
	cursor string
}

// Checkpoints contain no content. Thin older checkpoints instead of allowing
// cursor memory to grow with the number of pages visited. A missing checkpoint
// costs sequential cursor reads, never an unbounded allocation.
func rememberHistoryCheckpoint(points []historyCheckpoint, p historyCheckpoint) []historyCheckpoint {
	at := slices.IndexFunc(points, func(v historyCheckpoint) bool { return v.offset >= p.offset })
	if at >= 0 && points[at].offset == p.offset {
		points[at] = p
		return points
	}
	if at < 0 {
		points = append(points, p)
	} else {
		points = slices.Insert(points, at, p)
	}
	if len(points) > historyCheckpointLimit {
		compact := []historyCheckpoint{points[0]}
		for i := 2; i < len(points)-1; i += 2 {
			compact = append(compact, points[i])
		}
		compact = append(compact, points[len(points)-1])
		return compact
	}
	return points
}

// window keeps service cursors private. Copy it by value before starting
// a traversal so an obsolete read cannot change the displayed window.
type window struct {
	cursor string
	points []historyCheckpoint
}

func (w window) HasMore() bool { return w.cursor != "" }

// traversal describes the displayed range for an existing browsing session.
// The zero value reads the first page of a new query.
type traversal struct {
	More, Previous        bool
	Offset, Target, Count int
	Anchors               []string
	Revision              uint64
}

func (w window) read(ctx context.Context, client *api.Client, query engineapi.HistorySearchQuery, t traversal) (api.HistorySearchPage, int, window, error) {
	q := engineapi.HistorySearchRequest{Query: query, Limit: PageSize}
	var points []historyCheckpoint
	if t.More || t.Previous {
		points = slices.Clone(w.points)
	}
	if t.More {
		q.Cursor = w.cursor
		points = rememberHistoryCheckpoint(points, historyCheckpoint{t.Offset + t.Count, w.cursor})
	}
	page, start, points, err := readHistoryWindow(ctx, client, q, t, points)
	return page, start, window{cursor: page.NextCursor, points: points}, err
}

// readHistoryWindow consumes Engine cursors one page at a time. Older reads
// append one page. Newer reads start at the closest retained checkpoint.
// Reconciliation starts a fresh traversal and locates a surviving old anchor.
// It retains only one bounded window even while scanning a distant anchor.
func readHistoryWindow(ctx context.Context, client *api.Client, q engineapi.HistorySearchRequest, t traversal, points []historyCheckpoint) (api.HistorySearchPage, int, []historyCheckpoint, error) {
	var out api.HistorySearchPage
	start := 0
	if t.More {
		p, err := client.SearchHistory(ctx, q)
		if err == nil && p.HistoryRevision != t.Revision {
			return out, t.Offset, points, errors.New("history changed during pagination")
		}
		return p, t.Offset, points, err
	}
	wanted := t.Offset
	if t.Previous {
		wanted = max(0, (t.Offset-PageSize)/PageSize*PageSize)
		start, q.Cursor = historyWindowStart(points, wanted, q.Cursor)
	}
	found := t.Previous || len(t.Anchors) == 0
	for {
		points = rememberHistoryCheckpoint(points, historyCheckpoint{start, q.Cursor})
		page, err := client.SearchHistory(ctx, q)
		if err != nil {
			return out, t.Offset, points, err
		}
		if out.HistoryRevision != 0 && out.HistoryRevision != page.HistoryRevision {
			return out, t.Offset, points, errors.New("history changed during reconciliation")
		}
		if t.Previous && page.HistoryRevision != t.Revision {
			return out, t.Offset, points, errors.New("history changed during pagination")
		}
		out.HistoryRevision = page.HistoryRevision
		out.IndexIncomplete = out.IndexIncomplete || page.IndexIncomplete
		out.EvaluatedAtMs = page.EvaluatedAtMs
		if !found && slices.ContainsFunc(page.Hits, func(h api.HistorySearchHit) bool { return slices.Contains(t.Anchors, h.Item.ID) }) {
			found, wanted = true, start
		}
		if found && start >= wanted {
			out.Hits = append(out.Hits, page.Hits...)
		}
		start += len(page.Hits)
		out.NextCursor = page.NextCursor
		if found && (len(out.Hits) >= max(PageSize, t.Target) || page.NextCursor == "") {
			return out, wanted, points, nil
		}
		if page.NextCursor == "" {
			// Every anchor was removed. Return the final bounded page explicitly.
			out.Hits = page.Hits
			return out, max(0, start-len(page.Hits)), points, nil
		}
		q.Cursor = page.NextCursor
	}
}

func historyWindowStart(points []historyCheckpoint, wanted int, cursor string) (int, string) {
	for _, point := range slices.Backward(points) {
		if point.offset <= wanted {
			return point.offset, point.cursor
		}
	}
	return 0, cursor
}
