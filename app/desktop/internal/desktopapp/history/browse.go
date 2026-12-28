package history

import (
	"context"
	"slices"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/benchstartup"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/plugin"
)

// The worker owns this snapshot. It never reads the live viewport or an
// editable collection while walking service cursors.
type browseRequest struct {
	criteria                                     desktopmodel.HistoryCriteria
	query                                        engineapi.HistorySearchQuery
	key, kind                                    string
	direction                                    model.Direction
	traversal                                    traversal
	window                                       window
	serviceID                                    string
	selected                                     api.HistoryItem
	follow, early, expired, invalid, maintenance bool
}

func (q *browseRequest) capture(s *Session, v model.Viewport) {
	now := time.Now()
	q.early = s.panel && q.kind == "cold"
	q.serviceID, q.invalid = s.serviceID, s.invalid
	q.maintenance = !now.Before(s.nextRefresh) || s.invalid || s.serviceID == ""
	if q.maintenance {
		s.nextRefresh = now.Add(recoveryInterval)
	}
	if q.direction == model.Reconcile {
		s.dirty = false
	}
	for _, it := range s.items {
		if it.ExpiresAt > 0 && it.ExpiresAt <= now.UnixMilli() {
			q.expired = true
			break
		}
	}
	q.traversal.Revision = s.revision
	if q.kind != "" {
		return
	}
	q.selected = s.items[s.selected]
	q.window = s.window
	q.traversal = traversal{
		More: q.direction == model.Older, Previous: q.direction == model.Newer,
		Offset: s.offset, Target: min(windowLimit, max(PageSize, len(s.rows))),
		Count: len(s.rows), Revision: s.revision,
	}
	if q.direction != model.Reconcile {
		return
	}
	q.follow = s.followsHead(v)
	if q.follow {
		return
	}
	q.traversal.Anchors = slices.Clone(v.Visible[:min(PageSize, len(v.Visible))])
	if len(q.traversal.Anchors) == 0 && s.offset > 0 {
		for _, row := range s.rows[:min(PageSize, len(s.rows))] {
			q.traversal.Anchors = append(q.traversal.Anchors, row.ID)
		}
	}
}

func (s *Session) followsHead(v model.Viewport) bool {
	return !s.panel && s.offset == 0 && v.First == 0 && v.Single && len(s.rows) > 0 && s.rows[0].ID == s.selected
}

type result struct {
	status   api.Status
	raw      api.HistorySearchPage
	rows     []desktopmodel.HistoryRow
	selected api.HistoryItem
	offset   int
	window   window
	changed  bool
	timing   startup
}

func (q *browseRequest) fetch(ctx context.Context, client *api.Client, out output) (result, error) {
	var b result
	if q.kind == "cold" && !q.early {
		b.timing.started = benchstartup.Now()
	}
	var err error
	if !q.early {
		b.status, err = client.Status(ctx)
		if err != nil {
			return b, err
		}
	}
	b.changed = q.kind != "" || q.direction != model.Reconcile || q.invalid || q.expired || b.status.ID != q.serviceID
	if !q.early && q.direction == model.Reconcile {
		probe, e := client.QueryHistory(ctx, api.HistoryQuery{Limit: 1})
		if e != nil {
			return b, e
		}
		b.changed = b.changed || probe.Revision != q.traversal.Revision
	}
	if !b.changed {
		return b, nil
	}
	if !b.timing.started.IsZero() {
		b.timing.query = benchstartup.Now()
	}
	b.raw, b.offset, b.window, err = q.window.read(ctx, client, q.query, q.traversal)
	if !b.timing.started.IsZero() {
		b.timing.ready = benchstartup.Now()
	}
	if err != nil {
		return b, err
	}
	b.selected, err = q.retain(ctx, client)
	if err != nil {
		return b, err
	}
	b.rows = make([]desktopmodel.HistoryRow, len(b.raw.Hits))
	for i, hit := range b.raw.Hits {
		b.rows[i] = model.Row(hit.Item, hit.Preview)
	}
	if out.Prepare != nil {
		out.Prepare(b.rows, b.raw.Hits)
	}
	return b, nil
}

func (q *browseRequest) retain(ctx context.Context, client *api.Client) (api.HistoryItem, error) {
	if q.selected.ID == "" || q.direction == model.Older {
		return q.selected, nil
	}
	current, err := client.GetHistory(ctx, q.selected.ID)
	if api.ReasonOf(err) == "not_found" {
		return api.HistoryItem{}, nil
	}
	if err != nil {
		return api.HistoryItem{}, err
	}
	if q.query.TagMatch != "any" && slices.Contains(q.query.Tags, plugin.TagFavorite) && !slices.Contains(current.Tags, plugin.TagFavorite) {
		return api.HistoryItem{}, nil
	}
	return current, nil
}

// The panel can act on its first page while the ancillary reads run. The
// main window preserves its existing first-page barrier and error semantics.
func (q *browseRequest) run(s *Session, r *Read, out output) {
	b, err := q.fetch(r.Context, s.client, out)
	publishedEarly := q.early && err == nil
	if publishedEarly {
		early := b
		s.post(func() { s.publish(r, q, early, nil, out) })
		b.status, err = s.client.Status(r.Context)
	}
	full := q.maintenance || b.status.ID != q.serviceID
	var apply func()
	if err == nil && out.Barrier != nil && (full || b.changed && b.raw.HistoryRevision != q.traversal.Revision) {
		apply, err = out.Barrier(r.Context, b.status, full)
	}
	if !b.timing.started.IsZero() {
		b.timing.metadata = benchstartup.Now()
	}
	s.post(func() {
		defer r.Finish()
		if publishedEarly {
			if err != nil || !s.current(r, q, out) || s.displayed != q.key {
				return
			}
			s.serviceID = b.status.ID
		} else if !s.publish(r, q, b, err, out) {
			return
		}
		if apply != nil {
			apply()
		}
	})
}

func (s *Session) current(r *Read, q *browseRequest, out output) bool {
	return r.Current() && s.ctx.Err() == nil && (out.CurrentKey == nil || out.CurrentKey() == q.key)
}

func (s *Session) publish(r *Read, q *browseRequest, b result, err error, out output) bool {
	if !s.current(r, q, out) {
		return false
	}
	page := desktopmodel.HistoryPage{Criteria: q.criteria, Kind: q.kind, Connected: b.status.ID != "", Problem: problem(err)}
	if err != nil {
		if q.direction != model.Reconcile {
			s.invalid = true
		}
		s.retry = time.Now().Add(2 * time.Second)
		s.dirty = true
		out.Publish(page)
		return false
	}
	if b.changed && (q.invalid || q.expired || b.raw.HistoryRevision != s.revision || b.status.ID != s.serviceID) {
		s.InvalidateCatalogue()
		if b.status.ID != s.serviceID {
			s.sidebar.reset()
		} else {
			s.sidebar.invalidate()
		}
	}
	s.serviceID = b.status.ID
	s.retry = time.Time{}
	if !b.changed {
		page.Unchanged = true
		page.Selected = s.selected
		out.Publish(page)
		return true
	}
	page.Connected = true
	page.HasMore, page.IndexIncomplete, page.Revision = b.window.HasMore(), b.raw.IndexIncomplete, b.raw.HistoryRevision
	s.accept(q, b, &page, out.viewport())
	out.Publish(page)
	if len(page.Rows) > 0 && !b.timing.started.IsZero() {
		b.timing.record()
	}
	return true
}
