// Package audit owns one audit workspace and its visible visit.
package audit

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	port "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/audit"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// Session is driven on the owner thread. Workers capture a request and a
// lifetime. Only their posted completions can change the current page.
type Session struct {
	Save    port.Destination
	owner   context.Context
	client  *api.Client
	enqueue func(func(context.Context) func()) bool
	post    func(func())
	publish func(desktopmodel.AuditPage)

	visit                context.Context
	leave                context.CancelFunc
	stopRead, stopDetail context.CancelFunc
	deadline             time.Time
	filter               desktopmodel.AuditFilter
	window, runtime      string
	cursor               string
	dirty                bool
	cache                map[string]cachedDetail
	cacheOrder           []string
	Page                 desktopmodel.AuditPage
}

func New(ctx context.Context, client *api.Client, enqueue func(func(context.Context) func()) bool, post func(func()), publish func(desktopmodel.AuditPage)) *Session {
	return &Session{owner: ctx, client: client, enqueue: enqueue, post: post, publish: publish}
}

func (s *Session) Visible() bool { return s.visit != nil && s.visit.Err() == nil }

func (s *Session) Show(filter desktopmodel.AuditFilter, window, runtime string) {
	if s.Visible() || s.owner.Err() != nil {
		return
	}
	s.visit, s.leave = context.WithCancel(s.owner)
	s.filter, s.window, s.runtime = filter, window, runtime
	s.refresh()
}

func (s *Session) Hide() {
	if s.leave == nil {
		return
	}
	s.leave()
	s.visit, s.leave = nil, nil
	s.stopReads()
	s.Page.ExportSince, s.Page.WriteSince = time.Time{}, time.Time{}
	s.publish(s.Page)
}

func (s *Session) stopReads() {
	if s.stopRead != nil {
		s.stopRead()
		s.stopRead = nil
	}
	s.stopSelection()
	s.Page.Loading, s.Page.Performance.Loading = false, false
	s.Page.Performance.LoadingSince = time.Time{}
	s.deadline = time.Time{}
	s.dirty = false
}

func (s *Session) stopSelection() {
	if s.stopDetail != nil {
		s.stopDetail()
		s.stopDetail = nil
	}
	s.Page.DetailLoading = false
	s.Page.DetailLoadingSince = time.Time{}
}

// Changed coalesces service events until the owner drains its current batch.
// A replacement service retires even completions already queued on the owner.
func (s *Session) Changed(recovery bool) {
	if !s.Visible() {
		return
	}
	if recovery {
		s.Hide()
		s.Show(s.filter, s.window, s.runtime)
		return
	}
	if s.filter.Section != "perf" {
		s.dirty = true
	}
}

func (s *Session) Deadline() time.Time { return s.deadline }

func (s *Session) Update() {
	if !s.Visible() || s.Page.Loading || s.Page.Performance.Loading {
		return
	}
	if s.dirty || (!s.deadline.IsZero() && !time.Now().Before(s.deadline)) {
		s.refresh()
	}
}

// Refresh is an explicit filter, navigation or refresh action. A view revision
// alone cannot initiate service work.
func (s *Session) Refresh(filter desktopmodel.AuditFilter, window, runtime string) {
	if !s.Visible() {
		return
	}
	if filter == s.filter && window == s.window && runtime == s.runtime &&
		(s.Page.Loading || s.Page.Performance.Loading) {
		return
	}
	if s.filter.Section != filter.Section {
		s.clearSelection()
	}
	s.filter, s.window, s.runtime = filter, window, runtime
	s.refresh()
}

func (s *Session) refresh() {
	s.stopReads()
	if s.filter.Section == "perf" {
		s.readPerformance()
	} else {
		s.readList("")
	}
	s.publish(s.Page)
}

// A cancelled visit or superseded read cannot start queued work or apply a
// result. The queue supplies its own request budget once the worker starts.
func (s *Session) queue(lifetime context.Context, job func(context.Context) func()) bool {
	return s.enqueue(func(parent context.Context) func() {
		if lifetime.Err() != nil {
			return func() {}
		}
		ctx, cancel := context.WithCancel(parent)
		defer cancel()
		detach := context.AfterFunc(lifetime, cancel)
		defer detach()
		apply := job(ctx)
		return func() {
			if lifetime.Err() == nil {
				apply()
				s.publish(s.Page)
			}
		}
	})
}

// Retry an admission failure on the next bounded wake. Never replay a write.
func (s *Session) retryRead() {
	s.stopReads()
	s.deadline = time.Now().Add(250 * time.Millisecond)
}

func (s *Session) SetDestination(save port.Destination) { s.Save = save }
