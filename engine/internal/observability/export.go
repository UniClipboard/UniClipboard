package observability

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/internal/audit"
)

const auditExportMaxBytes = 64 << 20

// ValidateExport checks export arguments before admission.
func ValidateExport(format string, q audit.ListQuery, dst io.Writer) *fault.Error {
	if format != "jsonl" && format != "csv" {
		return fault.New(api.CodeInvalidArgument, "audit export format must be jsonl or csv")
	}
	if dst == nil || q.SinceMs < 0 || q.UntilMs < 0 || q.UntilMs > 0 && q.SinceMs > q.UntilMs {
		return fault.New(api.CodeInvalidArgument, "invalid audit export options")
	}
	return nil
}

// ExportAudit streams allowlisted trace details to dst without holding Engine admission.
func ExportAudit(ctx context.Context, recorder *audit.Recorder, format string, q audit.ListQuery, dst io.Writer) error {
	if recorder == nil {
		return fault.New(api.CodeUnavailable, "audit collection is unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	generation := recorder.Generation()
	q.Cursor, q.Limit = "", 0
	q.ExportBeforeMs = time.Now().UnixMilli()
	var sent int
	var output bytes.Buffer
	for {
		batch, next, err := recorder.ExportBatch(ctx, generation, q)
		if err != nil {
			return auditManagementError(err)
		}
		if err := encodeAuditBatch(&output, format, batch, q.Cursor == ""); err != nil {
			return fault.New(api.CodeInternal, "could not encode the audit export")
		}
		if sent+output.Len() > auditExportMaxBytes {
			return fault.New(api.CodeLimitExceeded, "audit export exceeds the size limit")
		}
		if err := ctx.Err(); err != nil {
			return fault.Context(err)
		}
		if recorder.Generation() != generation {
			return auditManagementError(audit.ErrGenerationChanged)
		}
		n, err := output.WriteTo(dst)
		if err != nil {
			return auditManagementError(err)
		}
		sent += int(n)
		if next == "" {
			break
		}
		q.Cursor = next
	}
	if recorder.Generation() != generation {
		return auditManagementError(audit.ErrGenerationChanged)
	}
	return nil
}

func encodeAuditBatch(dst io.Writer, format string, batch []audit.TraceDetail, first bool) error {
	if format == "jsonl" {
		return encodeAuditJSONL(dst, batch)
	}
	return encodeAuditCSV(dst, batch, first)
}

func encodeAuditJSONL(dst io.Writer, batch []audit.TraceDetail) error {
	enc := json.NewEncoder(dst)
	for _, record := range batch {
		if err := enc.Encode(record); err != nil {
			return err
		}
	}
	return nil
}

func encodeAuditCSV(dst io.Writer, batch []audit.TraceDetail, first bool) error {
	cw := csv.NewWriter(dst)
	if first {
		if err := cw.Write([]string{"trace_id", "kind", "origin", "created_ms", "updated_ms", "impact", "detail_json"}); err != nil {
			return err
		}
	}
	for _, detail := range batch {
		payload, err := json.Marshal(detail)
		if err != nil {
			return err
		}
		t := detail.Trace
		if err := cw.Write([]string{
			t.TraceID, string(t.Kind), t.Origin, strconv.FormatInt(t.CreatedMs, 10),
			strconv.FormatInt(t.UpdatedMs, 10), string(t.Impact), string(payload),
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
		return fault.New(api.CodeConflict, "audit log was cleared during export")
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return fault.Context(err)
	default:
		return fault.New(api.CodeUnavailable, "audit operation failed")
	}
}
