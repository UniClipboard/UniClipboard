package audit

import (
	"context"
	"slices"
	"strings"
	"time"

	engineapi "github.com/uniclipboard/unic/engine/api"
)

func (s *Session) query() engineapi.AuditListQuery {
	q := engineapi.AuditListQuery{
		Search:   strings.TrimSpace(s.filter.Search),
		TargetID: strings.TrimSpace(s.filter.Target),
	}
	now := time.Now()
	switch s.filter.TimeRange {
	case "24h":
		q.SinceMs = now.Add(-24 * time.Hour).UnixMilli()
	case "7d":
		q.SinceMs = now.Add(-7 * 24 * time.Hour).UnixMilli()
	case "30d":
		q.SinceMs = now.Add(-30 * 24 * time.Hour).UnixMilli()
	}
	switch s.filter.Section {
	case "blocked", "synced", "failed", "unknown":
		q.Impact = s.filter.Section
	case "received":
		q.Origin = "remote"
	case "system":
		q.Kind = "system"
	}
	return q
}

func (s *Session) More() {
	if !s.Visible() || s.filter.Section == "perf" || s.Page.Loading || s.cursor == "" {
		return
	}
	s.readList(s.cursor)
	s.publish(s.Page)
}

func (s *Session) readList(cursor string) {
	q := s.query()
	q.Limit, q.Cursor = 50, cursor
	if cursor == "" {
		s.cursor, s.Page.HasMore = "", false
	}
	s.Page.Loading = true
	lifetime, cancel := context.WithCancel(s.visit)
	s.stopRead = cancel
	if !s.queue(lifetime, func(ctx context.Context) func() {
		ctx, done := context.WithTimeout(ctx, 10*time.Second)
		defer done()
		result, err := s.client.ListAuditTraces(ctx, q)
		return func() {
			cancel()
			s.Page.Loading, s.Page.Loaded = false, true
			s.Page.ListFailed = err != nil
			if err == nil {
				s.acceptList(result, cursor != "")
			}
		}
	}) {
		s.retryRead()
	}
}

func (s *Session) acceptList(result engineapi.AuditListResult, more bool) {
	p := &s.Page
	p.Availability = result.Availability
	s.cursor, p.HasMore = result.NextCursor, result.NextCursor != ""
	if more {
		p.Traces = append(p.Traces, result.Traces...)
	} else {
		p.Traces = result.Traces
		s.cache, s.cacheOrder = nil, nil
	}
	if p.SelectedID != "" && p.ReturnTraceID == "" && !slices.ContainsFunc(p.Traces, func(tr engineapi.AuditTraceSummary) bool { return tr.TraceID == p.SelectedID }) {
		s.clearSelection()
	}
	if p.SelectedID == "" && len(p.Traces) != 0 {
		p.SelectedID = p.Traces[0].TraceID
	}
	if p.SelectedID != "" {
		s.readDetail(p.SelectedID)
	}
}

const maxDetails = 64

type cachedDetail struct {
	detail           engineapi.AuditTraceDetail
	historyAvailable bool
}

func (s *Session) CacheDetail(detail engineapi.AuditTraceDetail, historyAvailable bool) {
	id := detail.Trace.TraceID
	if id == "" {
		return
	}
	if s.cache == nil {
		s.cache = make(map[string]cachedDetail)
	}
	if _, ok := s.cache[id]; !ok {
		s.cacheOrder = append(s.cacheOrder, id)
	}
	s.cache[id] = cachedDetail{detail, historyAvailable}
	if len(s.cacheOrder) > maxDetails {
		delete(s.cache, s.cacheOrder[0])
		s.cacheOrder = s.cacheOrder[1:]
	}
}

func (s *Session) clearSelection() {
	s.stopSelection()
	s.Page.SelectedID, s.Page.ReturnTraceID = "", ""
	s.Page.Detail = nil
	s.Page.DetailFailed, s.Page.DetailHistoryAvailable = false, false
}

// Select preserves the last successful detail while the new trace loads. A
// lineage jump may select a trace outside the filtered page.
func (s *Session) Select(id string, related bool) {
	if id == "" {
		return
	}
	p := &s.Page
	if !related {
		p.ReturnTraceID = ""
	} else if p.ReturnTraceID == "" {
		p.ReturnTraceID = p.SelectedID
	}
	defer func() { s.publish(s.Page) }()
	if id == p.SelectedID && (p.DetailLoading || p.Detail != nil && p.Detail.Trace.TraceID == id) {
		return
	}
	s.stopSelection()
	p.SelectedID, p.DetailFailed = id, false
	if cached, ok := s.cache[id]; ok {
		p.Detail, p.DetailHistoryAvailable = &cached.detail, cached.historyAvailable
		if sync := cached.detail.Trace.Stages.Sync; sync != "pending" && sync != "in_flight" {
			return
		}
	}
	if s.Visible() && s.filter.Section != "perf" {
		s.readDetail(id)
	}
}

func (s *Session) readDetail(id string) {
	s.stopSelection()
	s.Page.DetailLoading = true
	if s.Page.Detail == nil || s.Page.Detail.Trace.TraceID != id {
		s.Page.DetailLoadingSince = time.Now()
	}
	lifetime, cancel := context.WithCancel(s.visit)
	s.stopDetail = cancel
	if !s.queue(lifetime, func(ctx context.Context) func() {
		ctx, done := context.WithTimeout(ctx, 10*time.Second)
		defer done()
		detail, err := s.client.GetAuditTrace(ctx, id)
		available := false
		if err == nil && detail.Trace.HistoryID != "" && ctx.Err() == nil {
			_, historyErr := s.client.GetHistory(ctx, detail.Trace.HistoryID)
			available = historyErr == nil
		}
		return func() {
			s.stopSelection()
			s.Page.DetailFailed = err != nil
			if err != nil {
				s.Page.Detail = nil
				return
			}
			s.CacheDetail(detail, available)
			s.Page.Detail, s.Page.DetailHistoryAvailable = &detail, available
		}
	}) {
		s.retryRead()
	}
}
