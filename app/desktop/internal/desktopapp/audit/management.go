package audit

import (
	"context"
	"io"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

// Destination owns the native dialog and atomic publication. An empty path
// with no error means the user cancelled. Only the application sees the query.
type Destination func(context.Context, string, func(io.Writer) error) (string, error)

func (s *Session) canManage() bool {
	return s.Visible() && s.Page.Loaded && s.Page.Availability.Status != "unavailable"
}

func (s *Session) Export(format string, selected bool, finished func(string, bool)) {
	if !s.canManage() || s.Save == nil || !s.Page.ExportSince.IsZero() || (format != "jsonl" && format != "csv") {
		return
	}
	query := s.query()
	if selected {
		if s.Page.SelectedID == "" {
			return
		}
		query = engineapi.AuditListQuery{TraceID: s.Page.SelectedID}
	}
	s.Page.ExportSince = time.Now()
	s.publish(s.Page)
	visit, save := s.visit, s.Save
	// A native dialog must not occupy the serialized service queue.
	go func() {
		ctx, cancel := context.WithTimeout(visit, 5*time.Minute)
		defer cancel()
		if visit.Err() != nil {
			return
		}
		path, err := save(ctx, format, func(dst io.Writer) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			return s.client.ExportAudit(ctx, format, query, dst)
		})
		if visit.Err() != nil {
			return
		}
		s.post(func() {
			if visit.Err() != nil {
				return
			}
			s.Page.ExportSince = time.Time{}
			s.publish(s.Page)
			finished(path, err != nil)
		})
	}()
}

func (s *Session) SaveRetention(days int, finished func(bool)) {
	if days != 7 && days != 30 && days != 90 {
		return
	}
	s.write(func(ctx context.Context) (func(), error) {
		err := s.client.SetAuditRetention(ctx, days)
		return func() { s.Page.Availability.RetentionDays = days }, err
	}, finished)
}

// Clear is invoked only by the explicit confirmation action.
func (s *Session) Clear(finished func(bool)) {
	s.write(func(ctx context.Context) (func(), error) {
		receipt, err := s.client.ClearAudit(ctx)
		return func() { s.showReceipt(receipt) }, err
	}, finished)
}

func (s *Session) write(work func(context.Context) (func(), error), finished func(bool)) {
	if !s.canManage() || !s.Page.WriteSince.IsZero() {
		return
	}
	s.Page.WriteSince = time.Now()
	if !s.queue(s.visit, func(ctx context.Context) func() {
		apply, err := work(ctx)
		return func() {
			s.Page.WriteSince = time.Time{}
			if err == nil {
				s.cache, s.cacheOrder = nil, nil
				apply()
				s.refresh()
			}
			finished(err == nil)
		}
	}) {
		s.Page.WriteSince = time.Time{}
		finished(false)
	}
	s.publish(s.Page)
}

func (s *Session) showReceipt(receipt engineapi.AuditTraceDetail) {
	p := &s.Page
	p.Performance = desktopmodel.AuditPerformance{SinceMs: p.Performance.SinceMs, UntilMs: p.Performance.UntilMs}
	p.Traces = nil
	p.Availability.Gaps = nil
	p.Availability.DroppedCount = 0
	s.clearSelection()
	q := s.query()
	if (s.filter.Section == "all" || s.filter.Section == "system") && q.Search == "" && q.TargetID == "" {
		p.Traces = []engineapi.AuditTraceSummary{receipt.Trace}
		p.SelectedID, p.Detail = receipt.Trace.TraceID, &receipt
		s.CacheDetail(receipt, false)
	}
}
