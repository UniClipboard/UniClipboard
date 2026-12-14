package usecase

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"time"

	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"

	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/internal/audit"
)

const auditExportMaxBytes = 64 << 20

func (e *Node) enterAudit(ctx context.Context) (func(), *fault.Error) {
	release, err := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if err != nil {
		return nil, err
	}
	if e.audit == nil {
		release()
		return nil, fault.New(fault.Unavailable, "audit collection is unavailable")
	}
	return release, nil
}

// ClearAudit atomically replaces local audit data with a durable clear receipt.
func (e *Node) ClearAudit(ctx context.Context) (AuditTraceDetail, error) {
	release, err := e.enterAudit(ctx)
	if err != nil {
		return AuditTraceDetail{}, err
	}
	defer release()
	receipt, clearErr := e.audit.Clear(ctx)
	if clearErr != nil {
		return AuditTraceDetail{}, auditManagementError(clearErr)
	}
	if e.perf != nil {
		e.perf.resetAfterAuditClear(e.auditGeneration())
	}
	e.commit(EventAudit)
	return toPublicTraceDetail(receipt), nil
}

// SetAuditRetention persists the selected audit retention period and prunes old records.
func (e *Node) SetAuditRetention(ctx context.Context, days int) error {
	if days != 7 && days != 30 && days != 90 {
		return fault.New(fault.InvalidArgument, "audit retention must be 7, 30, or 90 days")
	}
	release, err := e.enterAudit(ctx)
	if err != nil {
		return err
	}
	defer release()
	if setErr := e.audit.SetRetention(ctx, days); setErr != nil {
		return auditManagementError(setErr)
	}
	e.commit(EventAudit)
	return nil
}

// ExportAudit sends one allowlisted trace detail per JSONL line or CSV row.
// Cursor and Limit are ignored. Each read batch completes before writing to dst.
func (e *Node) ExportAudit(ctx context.Context, format string, q AuditListQuery, dst io.Writer) error {
	if format != "jsonl" && format != "csv" {
		return fault.New(fault.InvalidArgument, "audit export format must be jsonl or csv")
	}
	if dst == nil || q.SinceMs < 0 || q.UntilMs < 0 || q.UntilMs > 0 && q.SinceMs > q.UntilMs {
		return fault.New(fault.InvalidArgument, "invalid audit export options")
	}
	release, err := e.enterAudit(ctx)
	if err != nil {
		return err
	}
	recorder := e.audit
	// The caller controls dst. Release the Engine before any external writes.
	release()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	generation := recorder.Generation()
	query := toAuditListQuery(q)
	query.Cursor, query.Limit = "", 0
	query.ExportBeforeMs = time.Now().UnixMilli()
	var sent int
	var output bytes.Buffer
	for {
		batch, next, err := recorder.ExportBatch(ctx, generation, query)
		if err != nil {
			return auditManagementError(err)
		}
		if err := encodeAuditBatch(&output, format, batch, query.Cursor == ""); err != nil {
			return fault.New(fault.Internal, "could not encode the audit export")
		}
		if sent+output.Len() > auditExportMaxBytes {
			return fault.New(fault.LimitExceeded, "audit export exceeds the size limit")
		}
		if err := ctx.Err(); err != nil {
			return fault.Context(err)
		}
		if recorder.Generation() != generation {
			return auditManagementError(audit.ErrGenerationChanged)
		}
		// A successful WriteTo drains the buffer for the next batch.
		n, err := output.WriteTo(dst)
		if err != nil {
			return auditManagementError(err)
		}
		sent += int(n)
		if next == "" {
			break
		}
		query.Cursor = next
	}
	if recorder.Generation() != generation {
		return auditManagementError(audit.ErrGenerationChanged)
	}
	return nil
}

func encodeAuditBatch(dst io.Writer, format string, batch []audit.TraceDetail, first bool) error {
	if format == "jsonl" {
		enc := json.NewEncoder(dst)
		for _, record := range batch {
			if err := enc.Encode(toPublicTraceDetail(record)); err != nil {
				return err
			}
		}
		return nil
	}

	cw := csv.NewWriter(dst)
	if first {
		if err := cw.Write([]string{"trace_id", "kind", "origin", "created_ms", "updated_ms", "impact", "detail_json"}); err != nil {
			return err
		}
	}
	for _, record := range batch {
		detail := toPublicTraceDetail(record)
		payload, err := json.Marshal(detail)
		if err != nil {
			return err
		}
		t := detail.Trace
		if err := cw.Write([]string{
			t.TraceID, t.Kind, t.Origin, strconv.FormatInt(t.CreatedMs, 10),
			strconv.FormatInt(t.UpdatedMs, 10), t.Impact, string(payload),
		}); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

func auditManagementError(err error) error {
	switch {
	case errors.Is(err, audit.ErrGenerationChanged):
		return fault.New(fault.Conflict, "audit log was cleared during export")
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return fault.Context(err)
	default:
		return fault.New(fault.Unavailable, "audit operation failed")
	}
}

func toAuditListQuery(q AuditListQuery) audit.ListQuery {
	return audit.ListQuery{
		SinceMs: q.SinceMs, UntilMs: q.UntilMs, Kind: audit.TraceKind(q.Kind),
		TraceID: q.TraceID, HistoryID: q.HistoryID, Origin: q.Origin,
		ContentType: q.ContentType, TargetID: q.TargetID, Impact: audit.Impact(q.Impact),
		ReasonCode: q.ReasonCode, Search: q.Search, Cursor: q.Cursor, Limit: q.Limit,
	}
}
