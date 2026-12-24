package history

import (
	"slices"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func (s *Session) accept(q *browseRequest, b result, page *desktopmodel.HistoryPage, v model.Viewport) {
	previous := s.rows
	rows, items := s.combine(q, b)
	id, pending, follow := s.selection(q, b, rows, items, v)
	if id != "" {
		if _, ok := items[id]; !ok && b.selected.ID == id {
			items[id] = b.selected
		}
	}
	if q.direction == model.Older {
		b.offset += max(0, len(previous)+len(b.rows)-len(rows))
	}
	s.items, s.rows, s.selected = items, rows, id
	s.window, s.offset, s.revision = b.window, b.offset, b.raw.HistoryRevision
	s.invalid = false
	s.displayed, s.scope = q.key, q.criteria.Scope
	s.PendingID = ""
	if q.direction != model.Older {
		s.DeletedID = ""
	}
	s.counts.reset()
	page.Rows, page.Selected, page.OpenedPending, page.FollowedHead = rows, id, pending, follow
}

// A published slice is immutable. Keep only the bounded window and the
// active record when its row has scrolled out of that window.
func (s *Session) combine(q *browseRequest, b result) ([]desktopmodel.HistoryRow, map[string]api.HistoryItem) {
	rows := b.rows
	if q.direction == model.Older {
		drop := max(0, len(s.rows)+len(b.rows)-windowLimit)
		rows = slices.Concat(s.rows[drop:], b.rows)
	}
	items := make(map[string]api.HistoryItem, len(rows)+1)
	if q.direction == model.Older {
		for _, v := range rows[:len(rows)-len(b.rows)] {
			items[v.ID] = s.items[v.ID]
		}
	}
	for _, hit := range b.raw.Hits {
		items[hit.Item.ID] = hit.Item
	}
	return rows, items
}

func (s *Session) selection(q *browseRequest, b result, rows []desktopmodel.HistoryRow, items map[string]api.HistoryItem, v model.Viewport) (id string, pending, follow bool) {
	if _, ok := items[s.PendingID]; ok {
		return s.PendingID, true, false
	}
	if len(rows) > 0 && q.follow && s.selected == q.selected.ID && b.selected.ID != "" && s.followsHead(v) && s.PendingID == "" && rows[0].ID != s.selected {
		return rows[0].ID, false, true
	}
	if q.kind == "" || q.kind == "refine" && !s.panel {
		if _, ok := items[s.selected]; ok {
			return s.selected, false, false
		}
	}
	if q.kind == "" && !s.panel && s.selected != "" && s.selected == b.selected.ID {
		return s.selected, false, false
	}
	if len(rows) == 0 {
		return "", false, false
	}
	if q.kind != "" || s.selected == "" {
		return rows[0].ID, false, false
	}
	if s.panel || s.selected == s.DeletedID && q.direction != model.Older {
		return s.afterRemoval(rows, items), false, false
	}
	return "", false, false
}

func (s *Session) afterRemoval(rows []desktopmodel.HistoryRow, items map[string]api.HistoryItem) string {
	index := slices.IndexFunc(s.rows, func(row desktopmodel.HistoryRow) bool { return row.ID == s.selected })
	if index < 0 {
		if s.panel {
			return rows[0].ID
		}
		return ""
	}
	if !s.panel {
		for _, row := range s.rows[index+1:] {
			if _, ok := items[row.ID]; ok {
				return row.ID
			}
		}
	}
	return rows[min(index, len(rows)-1)].ID
}
