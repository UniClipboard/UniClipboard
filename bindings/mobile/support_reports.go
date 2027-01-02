package mobile

import (
	"context"
	"errors"
	"sync"

	"github.com/uniclipboard/unic/internal/logarchive"
	"github.com/uniclipboard/unic/internal/supportreports"
)

// SupportReports owns one foreground mobile session's frozen previews and retry
// state. Only the shared client writes owner credentials to its private journal.
type SupportReports struct {
	mu      sync.Mutex
	client  *supportreports.Client
	preview *supportreports.Preview
	records []supportreports.Record
}

func NewSupportReports(logDirectory, ownerDirectory, version, build string) *SupportReports {
	if reportPlatform != "ios" && reportPlatform != "android" && reportPlatform != "harmonyos" {
		return nil
	}
	app := supportreports.App{Platform: reportPlatform, Version: version, Build: build}
	return &SupportReports{client: supportreports.New(logarchive.Profile(logDirectory).ReadSegments, ownerDirectory, app, nil)}
}

type supportReportRow struct {
	ID       string `json:"report_id"`
	Created  int64  `json:"created_at_ms"`
	Expires  int64  `json:"expires_at_ms"`
	Deleting bool   `json:"deleting"`
	CanRetry bool   `json:"can_retry"`
}

type supportReportState struct {
	Records []supportReportRow `json:"records"`
	Index   int                `json:"index"`
	Problem string             `json:"problem"`
}

type supportReportPreview struct {
	Count   int    `json:"count"`
	Size    int    `json:"size"`
	Partial bool   `json:"partial"`
	Problem string `json:"problem"`
}

func (s *SupportReports) History() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	records, err := s.client.History()
	s.records = records
	return s.state(-1, err)
}

// Prepare flushes local logging briefly and freezes a summary of the exact
// snapshot to be approved. Neither this call nor History makes a request.
func (s *SupportReports) Prepare(token *CancelToken, engine *Engine) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, cancel := withToken(token)
	defer cancel()

	s.preview = nil
	if engine == nil || engine.diagnostics.isClosed() {
		return marshalJSON(supportReportPreview{Problem: "unavailable"})
	}
	d := engine.diagnostics
	flushCtx, stop := context.WithTimeout(ctx, mobileLogFlushTimeout)
	flushed := d.controller.FlushLocal(flushCtx)
	stop()
	p, err := s.client.PreviewWithRecentLogs(ctx, !flushed, d.recentLogs)
	if err != nil {
		return marshalJSON(supportReportPreview{Problem: supportReportProblem(err)})
	}
	s.preview = p
	return marshalJSON(supportReportPreview{Count: p.Count, Size: p.Size(), Partial: p.Partial})
}

// Update applies an explicit owner action. The row index is local to the last
// returned state. The owner credential and frozen bytes never cross the bridge.
func (s *SupportReports) Update(token *CancelToken, action string, index int) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, cancel := withToken(token)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return s.state(-1, err)
	}
	if action == "upload" {
		preview := s.preview
		s.preview = nil
		record, err := s.client.Upload(ctx, preview)
		if record.CreatedAt.IsZero() {
			return s.state(-1, err)
		}
		s.records = append([]supportreports.Record{record}, s.records...)
		return s.state(0, err)
	}
	if index < 0 || index >= len(s.records) {
		return s.state(-1, supportreports.ErrMissing)
	}
	record := s.records[index]
	var err error
	switch action {
	case "check":
		record, err = s.client.Check(ctx, record)
	case "retry":
		record, err = s.client.Retry(ctx, record)
	case "delete":
		record, err = s.client.Delete(ctx, record)
	default:
		return s.state(index, supportreports.ErrMissing)
	}
	if record.CreatedAt.IsZero() {
		s.records = append(s.records[:index], s.records[index+1:]...)
		return s.state(-1, err)
	}
	s.records[index] = record
	return s.state(index, err)
}

func (s *SupportReports) state(index int, err error) (string, error) {
	rows := make([]supportReportRow, 0, len(s.records))
	for _, r := range s.records {
		rows = append(rows, supportReportRow{
			ID: r.ID, Created: r.CreatedAt.UnixMilli(), Expires: r.Expires.UnixMilli(),
			Deleting: r.Deleting, CanRetry: r.CanRetry(),
		})
	}
	return marshalJSON(supportReportState{Records: rows, Index: index, Problem: supportReportProblem(err)})
}

func supportReportProblem(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, supportreports.ErrEmpty):
		return "empty"
	case errors.Is(err, supportreports.ErrExpired):
		return "expiredPreview"
	case errors.Is(err, supportreports.ErrStorage):
		return "storage"
	case errors.Is(err, supportreports.ErrDenied):
		return "denied"
	case errors.Is(err, supportreports.ErrLimited):
		return "limited"
	case errors.Is(err, supportreports.ErrMissing):
		return "missing"
	case errors.Is(err, supportreports.ErrRejected):
		return "rejected"
	case errors.Is(err, supportreports.ErrUnconfirmed):
		return "unconfirmed"
	default:
		return "unavailable"
	}
}
