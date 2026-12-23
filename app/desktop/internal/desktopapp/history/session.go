package history

import (
	"context"
	"slices"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/benchstartup"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// Session is confined to one serial owner. A cancelled worker still holds
// the read slot until its completion is dispatched to that owner.
type Session struct {
	// PendingID is set on the owner thread by activation and action handlers.
	// A request can arrive after a search has started.
	PendingID  string
	generation uint64
	active     *Read
	pending    func()
}

func (s *Session) Busy() bool         { return s.active != nil }
func (s *Session) Generation() uint64 { return s.generation }

func (s *Session) Invalidate() {
	s.generation++
	s.pending = nil
	if s.active != nil {
		s.active.cancel()
	}
}

// Read also admits existing background and panel traversals while those
// callers still own viewport and metadata reconciliation.
type Read struct {
	Context    context.Context
	cancel     context.CancelFunc
	session    *Session
	generation uint64
}

func (s *Session) BeginBrowse(ctx context.Context) *Read {
	if s.Busy() || ctx.Err() != nil {
		return nil
	}
	s.generation++
	work, cancel := context.WithTimeout(ctx, 10*time.Second)
	s.active = &Read{Context: work, cancel: cancel, session: s, generation: s.generation}
	return s.active
}

func (r *Read) Current() bool { return r.generation == r.session.generation }

func (r *Read) Finish() {
	s := r.session
	if s.active != r {
		return
	}
	r.cancel()
	s.active = nil
	if next := s.pending; next != nil {
		s.pending = nil
		next()
	}
}

// Previous describes the displayed page when the edit was submitted.
type Previous struct {
	Loaded               bool
	Key, Scope, Selected string
}

type Search struct {
	criteria desktopmodel.HistoryCriteria
	previous Previous
	Query    engineapi.HistorySearchQuery
	Key      string
}

func NewSearch(criteria desktopmodel.HistoryCriteria, previous Previous) Search {
	q := Query(criteria)
	return Search{criteria: criteria, previous: previous, Query: q, Key: Key(q)}
}

func (q Search) Changed() bool { return !q.previous.Loaded || q.Key != q.previous.Key }

func (q Search) Kind() string {
	if !q.previous.Loaded {
		return "cold"
	}
	if q.previous.Scope != q.criteria.Scope {
		return "scope"
	}
	return "refine"
}

// Post delivers work to the serial owner. Publish returns false if the
// editor has already moved on. Prepare and AfterPage are the existing
// detail and metadata binding. Only Prepare runs on the worker.
type Output struct {
	Post      func(func())
	Publish   func(desktopmodel.HistoryPage) bool
	Prepare   func(context.Context, api.Status, Window, []api.HistorySearchHit, []desktopmodel.HistoryRow) error
	AfterPage func()
}

// Search keeps only the latest accepted edit. A queued edit starts on slot
// release even when no renderer or periodic timer exists.
func (s *Session) Search(ctx context.Context, client *api.Client, q Search, out Output) {
	if ctx.Err() != nil {
		return
	}
	if s.Busy() {
		s.Invalidate()
	}
	q.criteria.Types = slices.Clone(q.criteria.Types)
	q.criteria.Sources = slices.Clone(q.criteria.Sources)
	q.criteria.Tags = slices.Clone(q.criteria.Tags)
	if !out.Publish(desktopmodel.HistoryPage{Criteria: q.criteria, Loading: true}) {
		return
	}
	start := func() {
		read := s.BeginBrowse(ctx)
		if read == nil {
			return
		}
		go func() {
			page, timing := q.first(read.Context, client, out)
			out.Post(func() {
				current := read.Current()
				read.Finish()
				if !current || ctx.Err() != nil {
					return
				}
				pending := s.PendingID
				page.Selected, page.OpenedPending = q.Selection(page.Rows, pending)
				if !out.Publish(page) || page.Problem != "" {
					return
				}
				if s.PendingID == pending {
					s.PendingID = ""
				}
				if len(page.Rows) > 0 && !timing.started.IsZero() {
					timing.record()
				}
				if out.AfterPage != nil {
					out.AfterPage()
				}
			})
		}()
	}
	if s.Busy() {
		s.pending = start
		return
	}
	start()
}

type startup struct {
	started, query, ready, metadata time.Time
}

func (t startup) record() {
	applied := benchstartup.Now()
	benchstartup.Record(benchstartup.HistoryStart, t.started)
	benchstartup.Record(benchstartup.QueryStart, t.query)
	benchstartup.Record(benchstartup.QueryReady, t.ready)
	benchstartup.Record(benchstartup.MetadataReady, t.metadata)
	benchstartup.Record(benchstartup.HistoryApplied, applied)
}

func (q Search) first(ctx context.Context, client *api.Client, out Output) (desktopmodel.HistoryPage, startup) {
	page := desktopmodel.HistoryPage{Criteria: q.criteria}
	var timing startup
	if !q.previous.Loaded {
		timing.started = benchstartup.Now()
	}
	status, err := client.Status(ctx)
	page.Connected = status.ID != ""
	if err == nil {
		_, err = client.QueryHistory(ctx, api.HistoryQuery{Limit: 1})
	}
	if err != nil {
		page.Problem = Problem(err)
		return page, timing
	}
	if !timing.started.IsZero() {
		timing.query = benchstartup.Now()
	}
	raw, _, window, err := (Window{}).Read(ctx, client, q.Query, Traversal{})
	if !timing.started.IsZero() {
		timing.ready = benchstartup.Now()
	}
	if err != nil {
		page.Problem = Problem(err)
		return page, timing
	}
	page.Revision = raw.HistoryRevision
	page.IndexIncomplete = raw.IndexIncomplete
	page.HasMore = window.HasMore()
	page.Rows = make([]desktopmodel.HistoryRow, len(raw.Hits))
	for i, hit := range raw.Hits {
		page.Rows[i] = Row(hit.Item, hit.Preview)
	}
	if out.Prepare != nil {
		if err := out.Prepare(ctx, status, window, raw.Hits, page.Rows); err != nil {
			return desktopmodel.HistoryPage{Criteria: q.criteria, Connected: page.Connected, Problem: Problem(err)}, timing
		}
	}
	if !timing.started.IsZero() {
		timing.metadata = benchstartup.Now()
	}
	return page, timing
}

func Problem(err error) desktopmodel.SearchProblem {
	if err == nil {
		return ""
	}
	if api.ReasonOf(err) == "invalid_argument" {
		return desktopmodel.SearchInvalid
	}
	return desktopmodel.SearchFailed
}

func (q Search) Selection(rows []desktopmodel.HistoryRow, pending string) (string, bool) {
	has := func(id string) bool {
		return id != "" && slices.ContainsFunc(rows, func(row desktopmodel.HistoryRow) bool { return row.ID == id })
	}
	if has(pending) {
		return pending, true
	}
	if q.Kind() == "refine" && has(q.previous.Selected) {
		return q.previous.Selected, false
	}
	if len(rows) > 0 {
		return rows[0].ID, false
	}
	return "", false
}

func Row(item api.HistoryItem, preview engineapi.HistorySearchPreview) desktopmodel.HistoryRow {
	source := item.DeviceID
	if source == "" {
		source = "local"
	}
	if item.Origin == "external" || item.Origin == "migration" {
		source = item.Origin
	}
	row := desktopmodel.HistoryRow{
		ID: item.ID, Kind: item.Kind, Source: source,
		CreatedAt: item.CreatedAt, LastUsedAt: item.LastUsedAt, TotalBytes: item.TotalBytes,
		Tags: item.Tags, Preview: preview,
	}
	if item.Origin == string(engineapi.OriginKindExternal) {
		row.SourceBackendID = item.PluginID
	}
	return row
}
