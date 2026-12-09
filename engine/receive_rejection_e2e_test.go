package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestReceiverSizeRejectionEndToEnd drives two paired Engines through the
// actual peer session and verifies the sender, receiver audit, and cache.
func TestReceiverSizeRejectionEndToEnd(t *testing.T) {
	a, b := pairedPair(t, nil)
	updateSettings(t, b.e, func(s *Settings) { s.Limits.MaxFileBytes = 64 })

	file := strings.Repeat("x", 65)
	h, err := a.e.ImportContent(bg, ContentInput{Files: []FileInput{{Name: "oversize.bin", Size: int64(len(file)), Reader: strings.NewReader(file)}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.e.ReleaseContent(bg, h.LeaseID) }()
	id, err := submit(a.e, h)
	if err != nil {
		t.Fatal(err)
	}
	op := waitSend(t, a.e, id)
	if op.Outcome != OutcomeFailed || len(op.Targets) != 1 || op.Targets[0].State != TargetDiscarded ||
		op.Targets[0].ReceiptStage != ReceiptStageRemoteDiscarded || op.Targets[0].Error == nil ||
		op.Targets[0].Error.Code != CodeLimitExceeded {
		t.Fatalf("sender did not receive the receiver's size rejection: %+v", op)
	}
	if got := received(b.e); len(got) != 0 {
		t.Fatalf("rejected file appeared in Received: %+v", got)
	}
	cache, err := b.e.GetFileCacheState(bg)
	if err != nil {
		t.Fatal(err)
	}
	if cache.StoredBytes != 0 || cache.ReservedBytes != 0 || len(cache.Files) != 0 {
		t.Fatalf("rejected file was retained in cache: %+v", cache)
	}
	if err := b.e.FlushAudit(bg); err != nil {
		t.Fatal(err)
	}
	page, err := b.e.ListAuditTraces(bg, AuditListQuery{Origin: "remote", Impact: "blocked"})
	if err != nil || len(page.Traces) != 1 {
		t.Fatalf("receiver rejection audit trace missing: page=%+v err=%v", page, err)
	}
	trace, found, err := b.e.GetAuditTrace(bg, page.Traces[0].TraceID)
	if err != nil || !found {
		t.Fatalf("receiver rejection audit detail missing: found=%v err=%v", found, err)
	}
	if trace.Trace.ContentType != "files" || trace.Trace.SizeBytes != 65 || trace.Trace.PrimaryReason != "size_limit" {
		t.Fatalf("receiver audit summary is incomplete: %+v", trace.Trace)
	}
	if len(trace.Steps) != 1 || trace.Steps[0].Type != "receive.rejected" || trace.Steps[0].Status != "blocked" || trace.Steps[0].ReasonCode != "size_limit" {
		t.Fatalf("receiver audit rejection step is missing: %+v", trace.Steps)
	}
	if later := sendText(t, a, b, "after rejection"); later.Outcome != OutcomeSuccess {
		t.Fatalf("rejection desynchronized the peer session: %+v", later)
	}
	waitReceived(t, b.e, 1)

	if dir := os.Getenv("UNIC_E2E_ARTIFACTS"); dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		receipt, err := json.MarshalIndent(map[string]any{
			"scenario":              "paired peer receiver size rejection",
			"declared_bytes":        65,
			"receiver_limit_bytes":  64,
			"sender_outcome":        op.Outcome,
			"sender_target_state":   op.Targets[0].State,
			"sender_error_code":     op.Targets[0].Error.Code,
			"receiver_audit_reason": trace.Trace.PrimaryReason,
			"receiver_audit_impact": trace.Trace.Impact,
			"receiver_audit_step":   trace.Steps[0].Type,
			"receiver_cache_bytes":  cache.StoredBytes,
			"followup_send":         "success",
		}, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "receive-rejection-e2e.json"), receipt, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
