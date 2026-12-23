package history

import (
	"context"
	"slices"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	api "github.com/uniclipboard/unic/internal/localapi"
)

const (
	windowLimit      = 500
	recoveryInterval = 30 * time.Second
)

type Direction uint8

const (
	Reconcile Direction = iota
	Older
	Newer
)

// Session belongs to one serial owner for the lifetime of a window opening.
// The zero value represents a disconnected view with no background work.
type Session struct {
	ctx    context.Context
	client *api.Client
	panel  bool
	post   func(func())

	// These requests can arrive while the owner is waiting for a page.
	PendingID, DeletedID        string
	generation                  uint64
	active                      *Read
	pending                     func()
	requested, displayed, scope string
	selected, serviceID         string
	revision                    uint64
	window                      window
	offset                      int
	rows                        []desktopmodel.HistoryRow
	items                       map[string]api.HistoryItem
	nextRefresh, retry          time.Time
	dirty, invalid              bool

	catalogue       catalogue
	sidebar, counts countRequest
}

func New(ctx context.Context, client *api.Client, panel bool, post func(func())) Session {
	return Session{ctx: ctx, client: client, panel: panel, post: post}
}

func (s *Session) Busy() bool         { return s.active != nil }
func (s *Session) Generation() uint64 { return s.generation }
func (s *Session) ActiveID() string   { return s.selected }
func (s *Session) Select(id string)   { s.selected = id }
func (s *Session) HasMore() bool      { return s.window.HasMore() }
func (s *Session) ServiceID() string  { return s.serviceID }

// Items is the read-only input to the existing detail and action bindings.
// Its lifetime ends when the owner accepts the next window.
func (s *Session) Items() map[string]api.HistoryItem { return s.items }

func (s *Session) Schedule(at time.Time) { s.nextRefresh = at }
func (s *Session) Changed()              { s.dirty = true }
func (s *Session) Deadline() time.Time {
	if s.dirty || s.retry.After(s.nextRefresh) {
		return s.retry
	}
	return s.nextRefresh
}

func (s *Session) Invalidate() {
	s.generation++
	s.pending = nil
	s.requested = ""
	if s.active != nil {
		s.active.cancel()
	}
	s.counts.reset()
}

// Reload forces a new window after destructive edits or a manual retry.
func (s *Session) Reload() {
	s.Invalidate()
	s.invalid = true
	s.dirty = true
}

// Recover invalidates the disconnected service's reads before queued
// completions can reach the owner. The last good rows remain visible.
func (s *Session) Recover() {
	s.Reload()
	s.InvalidateCatalogue()
	s.sidebar.reset()
}

// A cancelled worker keeps the only read slot until the owner handles its
// completion. In particular an edit cannot race a retiring page traversal.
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

// Viewport contains stable IDs and selection facts from the last layout.
// The owner rechecks them before following the head of a changing list.
type Viewport struct {
	Visible []string
	First   int
	Single  bool
}

// Prepare converts the newly fetched batch for the existing preview binding.
// The optional barrier runs on the same worker. Its returned function and
// every other callback run on the owner. A headless owner needs only Publish.
type Output struct {
	Publish    func(desktopmodel.HistoryPage)
	CurrentKey func() string
	Viewport   func() Viewport
	Prepare    func([]desktopmodel.HistoryRow, []api.HistorySearchHit)
	Barrier    func(context.Context, api.Status, bool) (func(), error)
}

func (o Output) viewport() Viewport {
	if o.Viewport != nil {
		return o.Viewport()
	}
	return Viewport{First: -1}
}

// Range translates a layout observation to at most one page request.
func (s *Session) Range(first, last, total int) Direction {
	switch {
	case !s.panel && first >= 0 && first < 10 && s.offset > 0:
		return Newer
	case s.panel && last >= total-8 && s.HasMore():
		return Older
	case !s.panel && last >= 0 && last+10 >= total && s.HasMore():
		return Older
	default:
		return Reconcile
	}
}

func (s *Session) admit(key string, direction Direction, now time.Time) bool {
	if direction == Reconcile {
		return key != s.requested || !s.Busy() && !now.Before(s.Deadline())
	}
	if s.Busy() || now.Before(s.retry) || s.invalid || key != s.requested || key != s.displayed {
		return false
	}
	return direction == Newer && s.offset > 0 || direction == Older && s.HasMore()
}

// Browse coalesces repeated observations and keeps the newest edit while
// a cancelled worker releases its slot. Only an admitted read allocates a
// batch and binds callbacks. Repainting does neither.
func (s *Session) Browse(c desktopmodel.HistoryCriteria, direction Direction, bind func() Output) {
	if s.client == nil || s.ctx.Err() != nil {
		return
	}
	query := Query(c)
	key := Key(query)
	now := time.Now()
	if !s.admit(key, direction, now) {
		return
	}
	if s.Busy() && s.active.Current() {
		s.Invalidate()
	}
	c.Types = slices.Clone(c.Types)
	c.Tags = slices.Clone(c.Tags)
	c.Sources = slices.Clone(c.Sources)
	s.requested = key
	q := browseRequest{criteria: c, query: query, key: key, direction: direction, kind: s.kind(key, c.Scope)}
	out := bind()
	out.Publish(desktopmodel.HistoryPage{Criteria: c, Loading: true, Kind: q.kind})
	start := func() {
		r := s.BeginBrowse(s.ctx)
		if r == nil {
			return
		}
		q.capture(s, out.viewport())
		go q.run(s, r, out)
	}
	if s.Busy() {
		s.pending = start
		return
	}
	start()
}

func (s *Session) kind(key, scope string) string {
	switch {
	case s.displayed == "":
		return "cold"
	case key == s.displayed:
		return ""
	case s.scope != scope:
		return "scope"
	default:
		return "refine"
	}
}
