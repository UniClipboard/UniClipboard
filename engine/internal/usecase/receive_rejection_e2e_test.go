package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
)

func TestUnavailableHostFileStorageEndToEnd(t *testing.T) {
	const secretDestination = "/test/missing-downloads"
	a, b := pairedPair(t, func(o *Options) {
		o.StoreReceivedFile = func(_ context.Context, _ content.ReceivedFile) (content.PersistentFileSource, error) {
			return nil, errors.New(secretDestination)
		}
	})
	file, err := a.e.ImportContent(bg, content.Input{Files: []content.FileInput{fileIn("download.bin", "test")}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.e.ReleaseContent(bg, file.LeaseID) }()
	id, err := submit(a.e, file)
	if err != nil {
		t.Fatal(err)
	}
	op := waitSend(t, a.e, id)
	if op.Outcome != delivery.OutcomeFailed || len(op.Targets) != 1 || op.Targets[0].State != delivery.TargetFailed ||
		op.Targets[0].ReceiptStage == delivery.ReceiptStageRemoteReceived || op.Targets[0].Error == nil {
		t.Fatalf("sender received a false acknowledgement: %+v", op)
	}
	if err := b.e.FlushAudit(bg); err != nil {
		t.Fatal(err)
	}
	page, err := b.e.ListAuditTraces(bg, AuditListQuery{Origin: "remote", Impact: "failed"})
	if err != nil || len(page.Traces) != 1 || page.Traces[0].HistoryID != "" || len(received(b.e)) != 0 {
		t.Fatalf("host storage failure should be audited without a history entry: %+v, %v", page, err)
	}
	detail, found, err := b.e.GetAuditTrace(bg, page.Traces[0].TraceID)
	if err != nil || !found {
		t.Fatalf("host storage failure audit detail missing: found=%v err=%v", found, err)
	}
	raw, err := json.Marshal(detail)
	if err != nil || strings.Contains(string(raw), secretDestination) || strings.Contains(op.Targets[0].Error.Message, secretDestination) {
		t.Fatal("host error details escaped the engine")
	}
	writeReceiveE2EReceipt(t, "host-file-storage-failure-e2e.json", map[string]any{
		"scenario":              "paired peer host file storage failure",
		"sender_outcome":        op.Outcome,
		"sender_receipt_stage":  op.Targets[0].ReceiptStage,
		"sender_error_code":     op.Targets[0].Error.Code,
		"receiver_audit_reason": detail.Trace.PrimaryReason,
	})
}

// TestReceiverSizeRejectionEndToEnd drives two paired Engines through the
// actual peer session and verifies the sender, receiver audit, and cache.
func TestReceiverSizeRejectionEndToEnd(t *testing.T) {
	a, b := pairedPair(t, nil)
	updateSettings(t, b.e, func(s *Settings) { s.Sync.CrossNetworkFileMaxBytes = 64 })

	// Each file fits the receiver's limit on its own. The batch does not.
	h, err := a.e.ImportContent(bg, content.Input{Files: []content.FileInput{
		{Name: "first.bin", Size: 32, Reader: strings.NewReader(strings.Repeat("x", 32))},
		{Name: "second.bin", Size: 33, Reader: strings.NewReader(strings.Repeat("y", 33))},
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.e.ReleaseContent(bg, h.LeaseID) }()
	id, err := submit(a.e, h)
	if err != nil {
		t.Fatal(err)
	}
	op := waitSend(t, a.e, id)
	if op.Outcome != delivery.OutcomeFailed || len(op.Targets) != 1 || op.Targets[0].State != delivery.TargetDiscarded ||
		op.Targets[0].ReceiptStage != delivery.ReceiptStageRemoteDiscarded || op.Targets[0].Error == nil ||
		op.Targets[0].Error.Code != fault.LimitExceeded {
		t.Fatalf("sender did not receive the receiver's size rejection: %+v", op)
	}
	if got := received(b.e); len(got) != 0 {
		t.Fatalf("rejected file appeared in Received: %+v", got)
	}
	cache := b.e.cs.Cache.State()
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
	if trace.Trace.ContentType != "files" || trace.Trace.SizeBytes != 65 || trace.Trace.ItemCount != 2 || trace.Trace.PrimaryReason != "size_limit" {
		t.Fatalf("receiver audit summary is incomplete: %+v", trace.Trace)
	}
	if len(trace.Steps) != 1 || trace.Steps[0].Type != "receive.rejected" || trace.Steps[0].Status != "blocked" || trace.Steps[0].ReasonCode != "size_limit" {
		t.Fatalf("receiver audit rejection step is missing: %+v", trace.Steps)
	}
	if later := sendText(t, a, b, "after rejection"); later.Outcome != delivery.OutcomeSuccess {
		t.Fatalf("rejection desynchronized the peer session: %+v", later)
	}
	waitReceived(t, b.e, 1)

	writeReceiveE2EReceipt(t, "receive-rejection-e2e.json", map[string]any{
		"scenario":              "paired peer receiver size rejection",
		"declared_bytes":        65,
		"declared_files":        2,
		"receiver_limit_bytes":  64,
		"sender_outcome":        op.Outcome,
		"sender_target_state":   op.Targets[0].State,
		"sender_error_code":     op.Targets[0].Error.Code,
		"receiver_audit_reason": trace.Trace.PrimaryReason,
		"receiver_audit_impact": trace.Trace.Impact,
		"receiver_audit_step":   trace.Steps[0].Type,
		"receiver_cache_bytes":  cache.StoredBytes,
		"followup_send":         "success",
	})
}

func TestManagedStorageBudgetEndToEnd(t *testing.T) {
	const budget, fileBytes, textBytes = 100, 65, 40
	a, b := pairedPair(t, func(o *Options) {
		o.Settings = DefaultSettings()
		o.Settings.Limits.MaxTotalBytes = budget
		o.Resources.MaxStoredBytes = budget
	})
	file, err := a.e.ImportContent(bg, content.Input{Files: []content.FileInput{fileIn("cached.bin", strings.Repeat("x", fileBytes))}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.e.ReleaseContent(bg, file.LeaseID) }()
	id, err := submit(a.e, file)
	if err != nil {
		t.Fatal(err)
	}
	if op := waitSend(t, a.e, id); op.Outcome != delivery.OutcomeSuccess {
		t.Fatalf("file transfer failed: %+v", op)
	}
	received := waitReceived(t, b.e, 1)[0]
	if received.HistoryID == "" {
		t.Fatal("received file did not commit to history")
	}
	cache := b.e.cs.Cache.State()
	if cache.StoredBytes != fileBytes {
		t.Fatalf("received file bytes were not charged to the managed cache: %+v", cache)
	}

	text := content.Input{Representations: []content.RepresentationInput{rep(content.MimeText, strings.Repeat("y", textBytes))}}
	if _, err := b.e.ImportContent(bg, text); code(err) != fault.ResourceExhausted {
		t.Fatalf("expected the shared budget to reject text while the cached file is pinned, got %v", err)
	}
	if err := b.e.DismissReceived(bg, received.ReceiptID); err != nil {
		t.Fatal(err)
	}
	h, err := b.e.ImportContent(bg, text)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.e.ReleaseContent(bg, h.LeaseID) }()
	result, err := b.e.CommitContent(bg, CommitRequest{RequestID: "shared-storage-e2e", LeaseID: h.LeaseID, LocalOnly: true})
	if err != nil || result.HistoryID == "" {
		t.Fatalf("local text did not commit after reclaiming cache storage: %+v, %v", result, err)
	}
	history, err := b.e.ListHistory(bg, ListHistoryRequest{Limit: 10})
	if err != nil || len(history.Items) != 1 || history.Items[0].ID != result.HistoryID || history.Items[0].TotalBytes != textBytes {
		t.Fatalf("history must contain only the replacement text: %+v, %v", history, err)
	}
	cache = b.e.cs.Cache.State()
	if cache.StoredBytes != 0 || cache.ReservedBytes != 0 {
		t.Fatalf("cache bytes were not reclaimed: %+v", cache)
	}
	writeReceiveE2EReceipt(t, "managed-storage-budget-e2e.json", map[string]any{
		"scenario":                "paired peer private cache and local history share a budget",
		"effective_budget_bytes":  budget,
		"received_cache_bytes":    fileBytes,
		"committed_history_bytes": textBytes,
		"remaining_cache_bytes":   cache.StoredBytes,
		"while_pinned_error":      fault.ResourceExhausted,
	})
}

func writeReceiveE2EReceipt(t *testing.T, filename string, data map[string]any) {
	t.Helper()
	dir := os.Getenv("UNIC_E2E_ARTIFACTS")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	receipt, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, filename), receipt, 0o600); err != nil {
		t.Fatal(err)
	}
}
