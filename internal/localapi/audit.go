package api

import (
	"context"
	"net/url"
	"strconv"

	"github.com/uniclipboard/unic/engine"
)

// AuditBackend is the optional local-service backend interface for local audit queries.
type AuditBackend interface {
	ListAuditTraces(context.Context, engine.AuditListQuery) (engine.AuditListResult, error)
	GetAuditTrace(context.Context, string) (engine.AuditTraceDetail, bool, error)
	RecordCaptureBlock(context.Context, engine.CaptureBlockReport) (string, error)
}

// ListAuditTraces queries paginated local audit traces and collection availability.
func (c *Client) ListAuditTraces(ctx context.Context, q engine.AuditListQuery) (out engine.AuditListResult, err error) {
	vals := url.Values{}
	if q.SinceMs > 0 {
		vals.Set("since_ms", strconv.FormatInt(q.SinceMs, 10))
	}
	if q.UntilMs > 0 {
		vals.Set("until_ms", strconv.FormatInt(q.UntilMs, 10))
	}
	if q.Kind != "" {
		vals.Set("kind", q.Kind)
	}
	if q.TraceID != "" {
		vals.Set("trace_id", q.TraceID)
	}
	if q.HistoryID != "" {
		vals.Set("history_id", q.HistoryID)
	}
	if q.Origin != "" {
		vals.Set("origin", q.Origin)
	}
	if q.ContentType != "" {
		vals.Set("content_type", q.ContentType)
	}
	if q.TargetID != "" {
		vals.Set("target", q.TargetID)
	}
	if q.Impact != "" {
		vals.Set("impact", q.Impact)
	}
	if q.ReasonCode != "" {
		vals.Set("reason", q.ReasonCode)
	}
	if q.Search != "" {
		vals.Set("q", q.Search)
	}
	if q.Cursor != "" {
		vals.Set("cursor", q.Cursor)
	}
	if q.Limit > 0 {
		vals.Set("limit", strconv.Itoa(q.Limit))
	}
	path := "/v1/audit/traces"
	if encoded := vals.Encode(); encoded != "" {
		path += "?" + encoded
	}
	err = c.do(ctx, "GET", path, nil, &out)
	return out, err
}

// GetAuditTrace fetches the ordered steps, attempts, and evidence completeness for one trace.
func (c *Client) GetAuditTrace(ctx context.Context, traceID string) (out engine.AuditTraceDetail, err error) {
	err = c.do(ctx, "GET", "/v1/audit/traces/"+url.PathEscape(traceID), nil, &out)
	return out, err
}

// RecordCaptureBlock reports a content-free host pre-read capture block.
func (c *Client) RecordCaptureBlock(ctx context.Context, rep engine.CaptureBlockReport) (string, error) {
	var out struct {
		TraceID string `json:"trace_id"`
	}
	if err := c.do(ctx, "POST", "/v1/audit/capture-block", rep, &out); err != nil {
		return "", err
	}
	return out.TraceID, nil
}
