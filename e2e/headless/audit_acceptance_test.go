package headless

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/sqldb"
)

func verifyReceiveTransferAudit(ctx context.Context, t *testing.T, c *api.Client, artifacts string, id engineapi.HistoryID, size int64) {
	t.Helper()
	query := engineapi.AuditListQuery{HistoryID: string(id), Origin: "remote"}
	var detail engineapi.AuditTraceDetail
	until(t, "receiver audit detail", func() bool {
		page, err := c.ListAuditTraces(ctx, query)
		if err != nil || len(page.Traces) != 1 {
			return false
		}
		detail, err = c.GetAuditTrace(ctx, page.Traces[0].TraceID)
		return err == nil && len(detail.Steps) > 0
	})
	var transfer *engineapi.AuditReceiveTransfer
	for _, step := range detail.Steps {
		if step.Type == "receive.admitted" && step.Meta != nil {
			transfer = step.Meta.ReceiveTransfer
			break
		}
	}
	if transfer == nil || transfer.Route != string(engineapi.RouteP2P) || transfer.DeliveryMode != string(engineapi.DeliveryLive) ||
		transfer.Relay != nil || transfer.P2P == nil || transfer.P2P.Bytes != size ||
		transfer.P2P.Chunks != nil || transfer.P2P.DurationMs == nil {
		t.Fatalf("missing P2P stream evidence: %+v", transfer)
	}
	var export bytes.Buffer
	need(t, c.ExportAudit(ctx, "jsonl", query, &export))
	var exported engineapi.AuditTraceDetail
	need(t, json.Unmarshal(export.Bytes(), &exported))
	for _, step := range exported.Steps {
		if step.Type != "receive.admitted" || step.Meta == nil {
			continue
		}
		want, err := json.Marshal(transfer)
		need(t, err)
		got, err := json.Marshal(step.Meta.ReceiveTransfer)
		need(t, err)
		if bytes.Equal(want, got) {
			need(t, os.WriteFile(filepath.Join(artifacts, "audit-receive-transfer.json"), got, 0o600))
			return
		}
	}
	t.Fatal("receiver audit export omitted P2P stream evidence")
}

func verifyAuditPhase2(ctx context.Context, t *testing.T, c *api.Client, home, artifacts string, historyID engineapi.HistoryID, sourceID, actionID string, setupGeneration func(string)) []string {
	t.Helper()
	checks := []string{}
	hasStep := func(d engineapi.AuditTraceDetail, stepType string) bool {
		return slices.ContainsFunc(d.Steps, func(step engineapi.AuditStep) bool { return step.Type == stepType })
	}
	find := func(q engineapi.AuditListQuery, match func(engineapi.AuditTraceDetail) bool) engineapi.AuditTraceDetail {
		t.Helper()
		var detail engineapi.AuditTraceDetail
		until(t, "audit evidence for "+q.HistoryID+" "+q.Kind, func() bool {
			page, err := c.ListAuditTraces(ctx, q)
			if err != nil {
				return false
			}
			for _, trace := range page.Traces {
				got, err := c.GetAuditTrace(ctx, trace.TraceID)
				if err == nil && match(got) {
					detail = got
					return true
				}
			}
			return false
		})
		return detail
	}
	applied := find(engineapi.AuditListQuery{HistoryID: string(historyID)}, func(d engineapi.AuditTraceDetail) bool {
		return hasStep(d, "use.apply_requested") && hasStep(d, "use.applied") && hasStep(d, "use.apply_failed")
	})
	parent := find(engineapi.AuditListQuery{HistoryID: sourceID}, func(d engineapi.AuditTraceDetail) bool {
		return hasStep(d, "use.action_invoked") && hasStep(d, "use.action_finished")
	})
	child := find(engineapi.AuditListQuery{HistoryID: actionID}, func(d engineapi.AuditTraceDetail) bool {
		return d.Trace.ParentTraceID == parent.Trace.TraceID && d.ParentTraceAvailable
	})
	if !slices.Contains(parent.ChildTraceIDs, child.Trace.TraceID) {
		t.Fatal("committed Action lineage is missing from its source")
	}
	trust := find(engineapi.AuditListQuery{Kind: "system"}, func(d engineapi.AuditTraceDetail) bool {
		return hasStep(d, "trust.device_approved")
	})
	checks = append(checks, "audit records reported local application, failed application, Action lineage and trust approval")

	sourceItem, err := c.GetHistory(ctx, sourceID)
	need(t, err)
	need(t, c.DeleteHistory(ctx, sourceID, sourceItem.Revision))
	parent = find(engineapi.AuditListQuery{HistoryID: sourceID}, func(d engineapi.AuditTraceDetail) bool {
		return hasStep(d, "end.history_deleted")
	})
	checks = append(checks, "history removal preserves its audit evidence")

	var jsonl, csvOutput, empty bytes.Buffer
	need(t, c.ExportAudit(ctx, "jsonl", engineapi.AuditListQuery{HistoryID: sourceID}, &jsonl))
	need(t, c.ExportAudit(ctx, "csv", engineapi.AuditListQuery{HistoryID: sourceID}, &csvOutput))
	need(t, c.ExportAudit(ctx, "jsonl", engineapi.AuditListQuery{TraceID: "trc_absent"}, &empty))
	if empty.Len() != 0 {
		t.Fatal("empty filtered export produced data")
	}
	for _, sensitive := range []string{"mail me@example.com", "MAIL ME@EXAMPLE.COM", home, "request_id"} {
		if bytes.Contains(jsonl.Bytes(), []byte(sensitive)) || bytes.Contains(csvOutput.Bytes(), []byte(sensitive)) {
			t.Fatal("audit export exposed a field outside the allowlist")
		}
	}
	var detail engineapi.AuditTraceDetail
	need(t, json.Unmarshal(jsonl.Bytes(), &detail))
	if detail.Trace.TraceID != parent.Trace.TraceID || !hasStep(detail, "use.action_finished") || !hasStep(detail, "end.history_deleted") {
		t.Fatal("JSONL export omitted selected trace evidence")
	}
	rows, err := csv.NewReader(bytes.NewReader(csvOutput.Bytes())).ReadAll()
	need(t, err)
	if len(rows) != 2 || rows[0][0] != "trace_id" || rows[0][6] != "detail_json" || rows[1][0] != detail.Trace.TraceID {
		t.Fatal("invalid CSV export")
	}
	var csvDetail engineapi.AuditTraceDetail
	need(t, json.Unmarshal([]byte(rows[1][6]), &csvDetail))
	if !hasStep(csvDetail, "use.action_finished") || csvDetail.Trace.TraceID != detail.Trace.TraceID {
		t.Fatal("CSV export omitted selected trace evidence")
	}
	need(t, os.WriteFile(filepath.Join(artifacts, "audit-export.jsonl"), jsonl.Bytes(), 0600))
	need(t, os.WriteFile(filepath.Join(artifacts, "audit-export.csv"), csvOutput.Bytes(), 0600))
	checks = append(checks, "filtered JSONL and CSV export with completion receipt and allowlist")

	need(t, c.SetAuditRetention(ctx, 90))
	old, err := c.RecordCaptureBlock(ctx, engineapi.CaptureBlockReport{
		OSMarker: "concealed", AtMs: time.Now().Add(-10 * 24 * time.Hour).UnixMilli(),
	})
	need(t, err)
	find(engineapi.AuditListQuery{TraceID: old}, func(engineapi.AuditTraceDetail) bool { return true })
	if err := c.SetAuditRetention(ctx, 14); api.ReasonOf(err) != "invalid_argument" {
		t.Fatalf("invalid audit retention: %v", err)
	}
	need(t, c.SetAuditRetention(ctx, 7))
	page, err := c.ListAuditTraces(ctx, engineapi.AuditListQuery{TraceID: old})
	need(t, err)
	if page.Availability.RetentionDays != 7 || len(page.Traces) != 0 {
		t.Fatalf("retention did not prune the old trace: %+v", page)
	}
	checks = append(checks, "invalid retention rejected and saved shorter retention prunes old audit data")

	db, err := sql.Open(sqldb.Driver, "file:"+filepath.Join(home, "audit-catalog.sqlite")+sqldb.WriteOptions)
	need(t, err)
	defer func() { _ = db.Close() }()
	_, err = db.ExecContext(ctx, `CREATE TRIGGER fail_audit_clear BEFORE UPDATE OF v ON audit_meta
		WHEN OLD.k = 'generation' BEGIN SELECT RAISE(ABORT, 'synthetic clear failure'); END`)
	need(t, err)
	var generationBefore, generationAfter string
	need(t, db.QueryRowContext(ctx, "SELECT v FROM audit_meta WHERE k = 'generation'").Scan(&generationBefore))
	if _, err := c.ClearAudit(ctx); api.ReasonOf(err) != "unavailable" {
		t.Fatalf("clear rollback error: %v", err)
	}
	need(t, db.QueryRowContext(ctx, "SELECT v FROM audit_meta WHERE k = 'generation'").Scan(&generationAfter))
	_, err = c.GetAuditTrace(ctx, parent.Trace.TraceID)
	need(t, err)
	if generationBefore != generationAfter {
		t.Fatal("failed clear advanced the audit generation")
	}
	_, err = db.ExecContext(ctx, "DROP TRIGGER fail_audit_clear")
	need(t, err)
	checks = append(checks, "failed clear retains data and generation")

	const slowExportTraceCount = 400
	const captureBatchSize = 40
	for recorded := 0; recorded < slowExportTraceCount; recorded += captureBatchSize {
		var lastCapture string
		for range captureBatchSize {
			lastCapture, err = c.RecordCaptureBlock(ctx, engineapi.CaptureBlockReport{OSMarker: "concealed"})
			need(t, err)
		}
		find(engineapi.AuditListQuery{TraceID: lastCapture}, func(d engineapi.AuditTraceDetail) bool {
			return hasStep(d, "end.terminated")
		})
	}
	var count int
	query := engineapi.AuditListQuery{Origin: "host_block", Limit: 50}
	for {
		page, err := c.ListAuditTraces(ctx, query)
		need(t, err)
		count += len(page.Traces)
		if count > slowExportTraceCount || page.NextCursor != "" && page.NextCursor == query.Cursor {
			t.Fatalf("invalid capture trace pagination: count=%d cursor=%q", count, page.NextCursor)
		}
		if page.NextCursor == "" {
			break
		}
		query.Cursor = page.NextCursor
	}
	if count != slowExportTraceCount {
		t.Fatalf("slow-export fixture committed %d of %d traces", count, slowExportTraceCount)
	}
	var adapterGeneration string
	need(t, c.AdapterCall(ctx, "", "register", nil, &adapterGeneration))
	setupGeneration(adapterGeneration)
	var late engineapi.ApplyTicket
	need(t, c.AdapterCall(ctx, adapterGeneration, "apply-history", engineapi.ApplyHistoryRequest{
		HistoryID: historyID, ExpectedEpoch: "fixture-" + adapterGeneration, ExpectedSequence: 1,
	}, &late))

	streamClient := &http.Client{
		Timeout: 25 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", c.Path)
			},
		},
	}
	defer streamClient.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://unic/v1/audit/export?origin=host_block", bytes.NewBufferString(`{"format":"jsonl"}`))
	need(t, err)
	resp, err := streamClient.Do(req)
	if err != nil {
		t.Fatalf("start slow export: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("slow export HTTP status: %s", resp.Status)
	}
	prefix := make([]byte, 64)
	if _, err := io.ReadFull(resp.Body, prefix); err != nil {
		t.Fatalf("read initial export data: %v", err)
	}
	started := time.Now()
	workCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err = c.Submit(workCtx, api.SubmitInput{RequestID: "during-slow-export", Snapshot: snapshot("audit fixture business submission")})
	need(t, err)
	submitMs := time.Since(started).Milliseconds()
	started = time.Now()
	cleared, err := c.ClearAudit(workCtx)
	need(t, err)
	clearMs := time.Since(started).Milliseconds()
	if !hasStep(cleared, "audit.cleared") {
		t.Fatal("clear did not return its durable receipt")
	}
	need(t, c.AdapterCall(ctx, adapterGeneration, "report", engineapi.ApplyResult{Token: late.Token, Outcome: engineapi.ApplyOutcomeFailed}, nil))
	need(t, c.AdapterCall(ctx, adapterGeneration, "close", nil, nil))
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		t.Fatalf("read export after clear: %v", err)
	}
	if resp.Trailer.Get(api.AuditExportStatusTrailer) != "conflict" {
		t.Fatalf("clear did not interrupt previous-generation export: %v", resp.Trailer)
	}
	page, err = c.ListAuditTraces(ctx, engineapi.AuditListQuery{})
	need(t, err)
	if len(page.Traces) != 1 || page.Traces[0].TraceID != cleared.Trace.TraceID {
		t.Fatal("old operation restored cleared evidence")
	}
	_, err = c.GetHistory(ctx, string(historyID))
	need(t, err)
	snapshot, err := json.MarshalIndent(map[string]any{
		"applied": applied, "action_child": child, "trust": trust, "clear": cleared,
		"slow_export_traces": slowExportTraceCount, "slow_export_status": resp.Trailer.Get(api.AuditExportStatusTrailer),
		"submit_during_slow_export_ms": submitMs, "clear_during_slow_export_ms": clearMs,
	}, "", "  ")
	need(t, err)
	need(t, os.WriteFile(filepath.Join(artifacts, "audit-evidence.json"), snapshot, 0600))
	return append(checks, "slow export allows primary submission, stops on atomic clear, and late application cannot restore cleared evidence")
}
