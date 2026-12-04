package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/uniclipboard/unic/engine"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

type fakeAuditBackend struct {
	fake
	listRes engine.AuditListResult
	detail  engine.AuditTraceDetail
	found   bool
	lastQ   engine.AuditListQuery
	lastRep engine.CaptureBlockReport
}

func (f *fakeAuditBackend) ListAuditTraces(_ context.Context, q engine.AuditListQuery) (engine.AuditListResult, error) {
	f.lastQ = q
	return f.listRes, nil
}

func (f *fakeAuditBackend) GetAuditTrace(_ context.Context, _ string) (engine.AuditTraceDetail, bool, error) {
	return f.detail, f.found, nil
}

func (f *fakeAuditBackend) RecordCaptureBlock(_ context.Context, rep engine.CaptureBlockReport) (string, error) {
	f.lastRep = rep
	return "trc_block_1", nil
}

func TestAuditHTTPRoutes(t *testing.T) {
	fb := &fakeAuditBackend{
		listRes: engine.AuditListResult{
			Traces: []engine.AuditTraceSummary{{
				TraceID:       "trc_1",
				Kind:          "copy",
				Origin:        "local_system",
				ContentType:   "text",
				SizeBytes:     12,
				Impact:        "blocked",
				PrimaryReason: "api_token",
			}},
			Availability: engine.AuditAvailability{Status: "healthy", RetentionDays: 30},
		},
		detail: engine.AuditTraceDetail{
			Trace: engine.AuditTraceSummary{TraceID: "trc_1", Kind: "copy", Origin: "local_system", Impact: "blocked"},
			Steps: []engine.AuditStep{{Seq: 1, Stage: "processing", Type: "processor.guard", Status: "blocked", ReasonCode: "api_token"}},
		},
		found: true,
	}

	ts := httptest.NewServer(Handler(fb, &config.Manager{}))
	defer ts.Close()

	// Use standard HTTP requests against the local server handler.
	resp, err := http.Get(ts.URL + "/v1/audit/traces?impact=blocked&reason=api_token&limit=25")
	if err != nil {
		t.Fatalf("GET /v1/audit/traces: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if fb.lastQ.Impact != "blocked" || fb.lastQ.ReasonCode != "api_token" || fb.lastQ.Limit != 25 {
		t.Fatalf("parsed query mismatch: %+v", fb.lastQ)
	}

	// Detail 200
	resp2, err := http.Get(ts.URL + "/v1/audit/traces/trc_1")
	if err != nil {
		t.Fatalf("GET /v1/audit/traces/trc_1: %v", err)
	}
	_ = resp2.Body.Close()
	if resp2.StatusCode != 200 {
		t.Fatalf("detail status = %d, want 200", resp2.StatusCode)
	}

	// Detail 404
	fb.found = false
	resp3, err := http.Get(ts.URL + "/v1/audit/traces/missing")
	if err != nil {
		t.Fatalf("GET missing: %v", err)
	}
	_ = resp3.Body.Close()
	if resp3.StatusCode != 404 {
		t.Fatalf("missing status = %d, want 404", resp3.StatusCode)
	}

	// Verify api.AuditBackend interface satisfaction at compile time.
	var _ api.AuditBackend = fb
}
