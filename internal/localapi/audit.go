package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/uniclipboard/unic/engine"
	engapi "github.com/uniclipboard/unic/engine/api"
)

// AuditBackend is the optional local-service backend interface for local audit queries.
type AuditBackend interface {
	ListAuditTraces(context.Context, engine.AuditListQuery) (engine.AuditListResult, error)
	GetAuditTrace(context.Context, string) (engine.AuditTraceDetail, bool, error)
	RecordCaptureBlock(context.Context, engine.CaptureBlockReport) (string, error)
}

// AuditManagementBackend is the optional local-service interface for audit management.
type AuditManagementBackend interface {
	ExportAudit(context.Context, string, engine.AuditListQuery, io.Writer) error
	ClearAudit(context.Context) (engine.AuditTraceDetail, error)
	SetAuditRetention(context.Context, int) error
}

// AuditPerfBackend is the optional local-service interface for plugin performance statistics.
type AuditPerfBackend interface {
	GetAuditPluginPerf(context.Context, engine.AuditPluginPerfQuery) (engine.AuditPluginPerfResult, error)
	GetAuditBackgroundPerf(context.Context, engine.AuditBackgroundPerfQuery) (engapi.AuditBackgroundPerfResult, error)
	RegisterAuditPerfProcess(role string, pid int) bool
	UnregisterAuditPerfProcess(role string, expectedPID int) bool
}

const AuditExportStatusTrailer = "Unic-Audit-Export-Status"

// ListAuditTraces queries paginated local audit traces and collection availability.
func (c *Client) ListAuditTraces(ctx context.Context, q engine.AuditListQuery) (out engine.AuditListResult, err error) {
	err = c.do(ctx, "GET", auditQueryPath("/v1/audit/traces", q), nil, &out)
	return out, err
}

// GetAuditPluginPerf queries per-plugin CPU and memory statistics for the given window.
func (c *Client) GetAuditPluginPerf(ctx context.Context, q engine.AuditPluginPerfQuery) (out engine.AuditPluginPerfResult, err error) {
	vals := url.Values{}
	if v := strings.TrimSpace(q.Window); v != "" {
		vals.Set("window", v)
	}
	if v := strings.TrimSpace(q.Runtime); v != "" {
		vals.Set("runtime", v)
	}
	if q.SinceMs > 0 {
		vals.Set("since_ms", strconv.FormatInt(q.SinceMs, 10))
	}
	if q.UntilMs > 0 {
		vals.Set("until_ms", strconv.FormatInt(q.UntilMs, 10))
	}
	path := "/v1/audit/perf"
	if encoded := vals.Encode(); encoded != "" {
		path += "?" + encoded
	}
	err = c.do(ctx, "GET", path, nil, &out)
	return out, err
}

// GetAuditBackgroundPerf queries historical GUI-free performance sessions.
func (c *Client) GetAuditBackgroundPerf(ctx context.Context, q engine.AuditBackgroundPerfQuery) (out engapi.AuditBackgroundPerfResult, err error) {
	vals := url.Values{}
	if q.SinceMs > 0 {
		vals.Set("since_ms", strconv.FormatInt(q.SinceMs, 10))
	}
	if q.UntilMs > 0 {
		vals.Set("until_ms", strconv.FormatInt(q.UntilMs, 10))
	}
	if q.Limit > 0 {
		vals.Set("limit", strconv.Itoa(q.Limit))
	}
	path := "/v1/audit/perf/background"
	if encoded := vals.Encode(); encoded != "" {
		path += "?" + encoded
	}
	err = c.do(ctx, "GET", path, nil, &out)
	return out, err
}

// RegisterAuditPerfProcess registers a local Desktop process with unicd's
// performance panel. A nonpositive PID retains unconditional removal for callers.
func (c *Client) RegisterAuditPerfProcess(ctx context.Context, role string, pid int) error {
	return c.doWithStatus(ctx, "POST", "/v1/audit/perf/process", struct {
		Role string `json:"role"`
		PID  int    `json:"pid"`
	}{Role: role, PID: pid}, nil, http.StatusNoContent)
}

// UnregisterAuditPerfProcess removes only the matching role generation.
func (c *Client) UnregisterAuditPerfProcess(ctx context.Context, role string, expectedPID int) error {
	return c.doWithStatus(ctx, "POST", "/v1/audit/perf/process", struct {
		Role        string `json:"role"`
		PID         int    `json:"pid"`
		ExpectedPID int    `json:"expected_pid"`
	}{Role: role, ExpectedPID: expectedPID}, nil, http.StatusNoContent)
}

func auditQueryPath(path string, q engine.AuditListQuery) string {
	vals := url.Values{}
	for _, kv := range []struct{ k, v string }{
		{"kind", q.Kind},
		{"trace_id", q.TraceID},
		{"history_id", q.HistoryID},
		{"origin", q.Origin},
		{"content_type", q.ContentType},
		{"target", q.TargetID},
		{"impact", q.Impact},
		{"reason", q.ReasonCode},
		{"q", q.Search},
		{"cursor", q.Cursor},
	} {
		if kv.v != "" {
			vals.Set(kv.k, kv.v)
		}
	}
	if q.SinceMs > 0 {
		vals.Set("since_ms", strconv.FormatInt(q.SinceMs, 10))
	}
	if q.UntilMs > 0 {
		vals.Set("until_ms", strconv.FormatInt(q.UntilMs, 10))
	}
	if q.Limit > 0 {
		vals.Set("limit", strconv.Itoa(q.Limit))
	}
	if encoded := vals.Encode(); encoded != "" {
		path += "?" + encoded
	}
	return path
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

// ExportAudit streams matching trace details to dst. Callers must discard dst on error.
func (c *Client) ExportAudit(ctx context.Context, format string, q engine.AuditListQuery, dst io.Writer) error {
	if (format != "csv" && format != "jsonl") || dst == nil {
		return &Error{Message: "invalid audit export options", Reason: "invalid_argument"}
	}
	q.Cursor, q.Limit = "", 0
	path := auditQueryPath("/v1/audit/export", q)
	body := strings.NewReader(`{"format":"` + format + `"}`)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://unic"+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		if isNoDaemon(err) {
			return ErrNoDaemon
		}
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		var body errBody
		_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&body)
		if body.Error == "" {
			body.Error = resp.Status
		}
		return &Error{Message: body.Error, Reason: body.Reason, Status: resp.StatusCode}
	}
	if _, err := io.Copy(dst, resp.Body); err != nil {
		return err
	}
	switch status := resp.Trailer.Get(AuditExportStatusTrailer); status {
	case "complete":
		return nil
	case "":
		return &Error{Message: "audit export ended without a completion receipt", Reason: "incomplete"}
	default:
		return &Error{Message: "audit export was interrupted", Reason: status}
	}
}

// ClearAudit clears the log and returns the committed receipt.
func (c *Client) ClearAudit(ctx context.Context) (out engine.AuditTraceDetail, err error) {
	err = c.do(ctx, "POST", "/v1/audit/clear", nil, &out)
	return out, err
}

// SetAuditRetention saves the audit retention period for this profile.
func (c *Client) SetAuditRetention(ctx context.Context, days int) error {
	return c.do(ctx, "PUT", "/v1/audit/retention", map[string]int{"days": days}, nil)
}
