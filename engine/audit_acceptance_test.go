package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/internal/plugins/builtinsecurity"
	"github.com/uniclipboard/unic/sourceapp"
)

type auditFakeBackend struct {
	id     api.PluginID
	onSend func(v delivery.BackendView, h delivery.DispatchReporter)
}

func (f *auditFakeBackend) ID() api.PluginID        { return f.id }
func (f *auditFakeBackend) Kind() api.TransportKind { return api.TransportPeerSessions }
func (f *auditFakeBackend) Submit(_ context.Context, v delivery.BackendView, h delivery.DispatchReporter) (bool, *fault.Error) {
	if f.onSend != nil {
		f.onSend(v, h)
	}
	return true, nil
}

func TestAuditPhase1EndToEndAcceptance(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	secPlugin, err := builtinsecurity.New(builtinsecurity.Settings{
		Mode: builtinsecurity.ModeBlock,
	})
	if err != nil {
		t.Fatalf("builtinsecurity.New: %v", err)
	}

	var sendMode atomic.Int32 // 0=remote_received after relay_stored, 1=relay_stored only, 2=local_written only
	fb := &auditFakeBackend{
		id: "test.sync",
		onSend: func(v delivery.BackendView, h delivery.DispatchReporter) {
			k := delivery.Target{Backend: "test.sync", Kind: api.TargetDevice, ID: "peer-alpha"}
			if err := h.Register([]delivery.Target{k}); err != nil {
				return
			}
			switch sendMode.Load() {
			case 0:
				h.Report(k, delivery.Update{Route: api.RouteRelay})
				h.Report(k, delivery.Update{Receipt: api.ReceiptStageRelayStored, Progress: &api.TransferProgress{BytesSent: 10, TotalBytes: 10}})
				h.Report(k, delivery.Update{Route: api.RouteP2P})
				h.Report(k, delivery.Update{State: api.TargetSent, Receipt: api.ReceiptStageRemoteReceived})
			case 1:
				h.Report(k, delivery.Update{Route: api.RouteRelay})
				h.Report(k, delivery.Update{State: api.TargetSent, Receipt: api.ReceiptStageRelayStored})
			case 2:
				h.Report(k, delivery.Update{Route: api.RouteP2P})
				h.Report(k, delivery.Update{State: api.TargetSent, Receipt: api.ReceiptStageLocalWritten})
			}
		},
	}

	cfg := DefaultSettings()
	cfg.Sync.Enabled = true
	cfg.Sync.Automatic = true
	cfg.BackendPolicies = map[api.PluginID]api.BackendSyncPolicy{
		"test.sync": DefaultBackendPolicy(),
	}

	e, err := New(ctx, Options{
		Audit:         &api.AuditOptions{Enabled: true},
		DataDir:       dir,
		Settings:      cfg,
		Plugins:       []api.PluginInstance{{Plugin: secPlugin, Builtin: true}},
		extraBackends: []delivery.Backend{fb},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := e.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = e.Close(context.Background()) }()

	dev, err := e.st.AddDevice("peer-alpha", make([]byte, 32), "Alpha")
	if err != nil {
		t.Fatalf("AddDevice: %v", err)
	}
	if _, err := e.st.TrustDevice(dev.ID, dev.Revision); err != nil {
		t.Fatalf("TrustDevice: %v", err)
	}

	// 1. Policy block produces NO history row, records blocked audit trace, and NEVER leaks secret sentinel.
	secretSentinel := "ghp_SYNTHETICSECRET0123456789abcdefghij"
	hSecret, err := e.ImportContent(ctx, api.ContentInput{
		Representations: []api.RepresentationInput{{MIME: MimeText, Size: int64(len(secretSentinel)), Reader: strings.NewReader(secretSentinel)}},
		SourceApplication: &sourceapp.Application{
			Platform:    "darwin",
			Identifier:  "com.agilebits.onepassword7",
			Name:        "1Password",
			Attribution: "foreground",
		},
	})
	if err != nil {
		t.Fatalf("ImportContent secret: %v", err)
	}
	resSecret, err := e.CommitContent(ctx, api.CommitRequest{
		RequestID: "req-secret-1",
		LeaseID:   hSecret.LeaseID,
	})
	if err != nil {
		t.Fatalf("CommitContent secret: %v", err)
	}
	if resSecret.HistoryID != "" {
		t.Fatalf("expected no history row for blocked secret, got %q", resSecret.HistoryID)
	}

	// 2. Pre-read host capture block (no content read).
	blockTraceID, err := e.RecordCaptureBlock(ctx, api.CaptureBlockReport{
		SourceApplication: &sourceapp.Application{Platform: "darwin", Identifier: "com.bitwarden.desktop", Name: "Bitwarden"},
		OSMarker:          "concealed",
	})
	if err != nil || blockTraceID == "" {
		t.Fatalf("RecordCaptureBlock: id=%q err=%v", blockTraceID, err)
	}

	// 3. Normal text commit: relay_stored + P2P remote_received (both preserved), then replay vs retry, then delete history.
	normalSentinel := "SYNTHETIC-NORMAL-CLIPBOARD-BODY-DO-NOT-AUDIT"
	hNorm, err := e.ImportContent(ctx, api.ContentInput{
		Representations: []api.RepresentationInput{{MIME: MimeText, Size: int64(len(normalSentinel)), Reader: strings.NewReader(normalSentinel)}},
	})
	if err != nil {
		t.Fatalf("ImportContent normal: %v", err)
	}
	sendMode.Store(0)
	res1, err := e.CommitContent(ctx, api.CommitRequest{
		RequestID: "req-norm-1",
		LeaseID:   hNorm.LeaseID,
	})
	if err != nil || res1.HistoryID == "" || res1.OperationID == "" {
		t.Fatalf("CommitContent normal: res=%+v err=%v", res1, err)
	}

	// 3a. Request replay with identical RequestID reuses original result and does NOT create a duplicate trace/attempt.
	resReplay, err := e.CommitContent(ctx, api.CommitRequest{
		RequestID: "req-norm-1",
		LeaseID:   hNorm.LeaseID,
	})
	if err != nil || resReplay.HistoryID != res1.HistoryID {
		t.Fatalf("replay failed: res=%+v err=%v", resReplay, err)
	}

	// 3b. Intentional retry with a NEW RequestID on the same history appends a second attempt (relay_stored only).
	sendMode.Store(1)
	res2, err := e.SendHistory(ctx, api.SendHistoryRequest{
		RequestID: "req-retry-2",
		HistoryID: res1.HistoryID,
		DeviceIDs: []api.DeviceID{"peer-alpha"},
	})
	if err != nil || res2.OperationID == "" {
		t.Fatalf("SendHistory retry: res=%+v err=%v", res2, err)
	}

	// 3c. Third attempt with local_written only.
	sendMode.Store(2)
	res3, err := e.SendHistory(ctx, api.SendHistoryRequest{
		RequestID: "req-retry-3",
		HistoryID: res1.HistoryID,
		DeviceIDs: []api.DeviceID{"peer-alpha"},
	})
	if err != nil || res3.OperationID == "" {
		t.Fatalf("SendHistory local_written: res=%+v err=%v", res3, err)
	}

	// 4. Delete history item and verify weak reference survives in audit log.
	item, err := e.GetItem(ctx, res1.HistoryID)
	if err != nil {
		t.Fatalf("GetItem: %v", err)
	}
	if err := e.DeleteItem(ctx, api.DeleteItemRequest{ID: res1.HistoryID, ExpectedRevision: item.Revision}); err != nil {
		t.Fatalf("DeleteItem: %v", err)
	}

	if err := e.FlushAudit(ctx); err != nil {
		t.Fatalf("FlushAudit: %v", err)
	}

	// Verify blocked secret trace
	blockedList, err := e.ListAuditTraces(ctx, api.AuditListQuery{Impact: "blocked"})
	if err != nil {
		t.Fatalf("ListAuditTraces blocked: %v", err)
	}
	if len(blockedList.Traces) < 2 {
		t.Fatalf("expected at least 2 blocked traces (guard + pre-read), got %d", len(blockedList.Traces))
	}

	// Verify normal trace: 1 trace (replay didn't duplicate), 3 attempts (initial + 2 retries), weak history ref preserved & stage_end=deleted.
	histList, err := e.ListAuditTraces(ctx, api.AuditListQuery{HistoryID: string(res1.HistoryID)})
	if err != nil {
		t.Fatalf("ListAuditTraces history: %v", err)
	}
	if len(histList.Traces) != 1 {
		t.Fatalf("expected 1 trace for history %s, got %d", res1.HistoryID, len(histList.Traces))
	}
	det, ok, err := e.GetAuditTrace(ctx, histList.Traces[0].TraceID)
	if err != nil || !ok {
		t.Fatalf("GetAuditTrace: ok=%v err=%v", ok, err)
	}
	if det.Trace.Stages.End != "deleted" {
		t.Fatalf("expected stage_end=deleted after history removal, got %q", det.Trace.Stages.End)
	}
	if len(det.Attempts) != 3 {
		t.Fatalf("expected 3 attempts (1 initial + 2 retries, replay excluded), got %d", len(det.Attempts))
	}
	// Attempts from the same millisecond can appear in either order.
	targetsByOperation := make(map[api.OperationID]api.AuditTarget, len(det.Attempts))
	for _, attempt := range det.Attempts {
		if len(attempt.Targets) != 1 {
			t.Fatalf("expected one target for operation %q, got %d", attempt.OperationID, len(attempt.Targets))
		}
		targetsByOperation[api.OperationID(attempt.OperationID)] = attempt.Targets[0]
	}
	// Attempt 1: confirmed relay upload stayed visible even after P2P remote_received!
	if tg := targetsByOperation[res1.OperationID]; tg.ReceiptStage != "remote_received" || tg.P2POutcome != "remote_received" || tg.RelayOutcome != "relay_stored" {
		t.Fatalf("attempt 0 target mismatch: %+v", tg)
	}
	// Attempt 2: relay_stored without remote receipt
	if tg := targetsByOperation[res2.OperationID]; tg.ReceiptStage != "relay_stored" || tg.RelayOutcome != "relay_stored" {
		t.Fatalf("attempt 1 target mismatch: %+v", tg)
	}
	// Attempt 3: local_written
	if tg := targetsByOperation[res3.OperationID]; tg.ReceiptStage != "local_written" || tg.P2POutcome != "local_written" {
		t.Fatalf("attempt 2 target mismatch: %+v", tg)
	}

	// 5. Clipboard content sentinels must stay out of the API and audit storage.
	allList, err := e.ListAuditTraces(ctx, api.AuditListQuery{Limit: 100})
	if err != nil {
		t.Fatalf("ListAuditTraces all: %v", err)
	}
	apiBytes, _ := json.Marshal(allList)
	detBytes, _ := json.Marshal(det)
	for _, sentinel := range []string{secretSentinel, normalSentinel} {
		if bytes.Contains(apiBytes, []byte(sentinel)) || bytes.Contains(detBytes, []byte(sentinel)) {
			t.Fatalf("clipboard sentinel %q leaked into audit API response!", sentinel)
		}
	}
	segments, err := filepath.Glob(filepath.Join(dir, "audit-segments", "*.sqlite*"))
	if err != nil || len(segments) == 0 {
		t.Fatalf("inspect audit segment files: paths=%v err=%v", segments, err)
	}
	catalogFiles, err := filepath.Glob(filepath.Join(dir, "audit-catalog.sqlite*"))
	if err != nil || len(catalogFiles) == 0 {
		t.Fatalf("inspect audit catalog files: paths=%v err=%v", catalogFiles, err)
	}
	for _, path := range append(segments, catalogFiles...) {
		dbBytes, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read audit file %s: %v", filepath.Base(path), err)
		}
		for _, sentinel := range []string{secretSentinel, normalSentinel} {
			if bytes.Contains(dbBytes, []byte(sentinel)) {
				t.Fatalf("clipboard sentinel leaked into audit file %s", filepath.Base(path))
			}
		}
	}
}

func TestAuditWriteFailureDoesNotBlockPrimaryOperation(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	var failWrites atomic.Bool
	failWrites.Store(true)

	e, err := New(ctx, Options{
		DataDir: dir,
		Audit: &api.AuditOptions{
			Enabled: true, MaxQueueLen: 8,
			BeforeWrite: func(context.Context) error {
				if failWrites.Load() {
					return errors.New("simulated audit disk failure")
				}
				return nil
			},
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := e.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = e.Close(context.Background()) }()

	dev, err := e.st.AddDevice("peer-alpha", make([]byte, 32), "Alpha")
	if err != nil {
		t.Fatalf("AddDevice: %v", err)
	}
	if _, err := e.st.TrustDevice(dev.ID, dev.Revision); err != nil {
		t.Fatalf("TrustDevice: %v", err)
	}

	// Primary business commit must succeed cleanly even while audit writer fails!
	h, err := e.ImportContent(ctx, api.ContentInput{
		Representations: []api.RepresentationInput{{MIME: MimeText, Size: 5, Reader: strings.NewReader("hello")}},
	})
	if err != nil {
		t.Fatalf("ImportContent: %v", err)
	}
	res, err := e.CommitContent(ctx, api.CommitRequest{
		RequestID: "req-fault-1",
		LeaseID:   h.LeaseID,
	})
	if err != nil || res.HistoryID == "" {
		t.Fatalf("CommitContent should succeed despite audit failure: res=%+v err=%v", res, err)
	}
	_ = e.FlushAudit(ctx)

	list, err := e.ListAuditTraces(ctx, api.AuditListQuery{})
	if err != nil {
		t.Fatalf("ListAuditTraces: %v", err)
	}
	if !list.Availability.Degraded || list.Availability.DroppedCount == 0 {
		t.Fatalf("expected degraded audit availability during write failure, got %+v", list.Availability)
	}

	// Recover writer and verify gap marker persists.
	failWrites.Store(false)
	_, _ = e.RecordCaptureBlock(ctx, api.CaptureBlockReport{OSMarker: "concealed"})
	_ = e.FlushAudit(ctx)

	list2, err := e.ListAuditTraces(ctx, api.AuditListQuery{})
	if err != nil {
		t.Fatalf("ListAuditTraces after recovery: %v", err)
	}
	if len(list2.Availability.Gaps) == 0 {
		t.Fatalf("expected persisted gap window after recovery, got %+v", list2.Availability)
	}
}

func TestAuditRestartMarksUnfinishedAttemptUnknown(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	// Backend registers a target and intentionally leaves it in-flight until shutdown.
	registered := make(chan struct{})
	fb := &auditFakeBackend{
		id: "test.hang",
		onSend: func(v delivery.BackendView, h delivery.DispatchReporter) {
			k := delivery.Target{Backend: "test.hang", Kind: api.TargetDevice, ID: "peer-offline"}
			_ = h.Register([]delivery.Target{k})
			close(registered)
		},
	}

	cfg := DefaultSettings()
	cfg.Sync.Enabled = true
	cfg.BackendPolicies = map[api.PluginID]api.BackendSyncPolicy{
		"test.hang": DefaultBackendPolicy(),
	}

	e1, err := New(ctx, Options{Audit: &api.AuditOptions{Enabled: true},
		DataDir:       dir,
		Settings:      cfg,
		extraBackends: []delivery.Backend{fb},
	})
	if err != nil {
		t.Fatalf("New 1: %v", err)
	}
	if err := e1.Start(ctx); err != nil {
		t.Fatalf("Start 1: %v", err)
	}
	h, err := e1.ImportContent(ctx, api.ContentInput{
		Representations: []api.RepresentationInput{{MIME: MimeText, Size: 4, Reader: strings.NewReader("ping")}},
	})
	if err != nil {
		t.Fatalf("ImportContent: %v", err)
	}
	res, err := e1.CommitContent(ctx, api.CommitRequest{
		RequestID: "req-restart-1",
		LeaseID:   h.LeaseID,
	})
	if err != nil || res.HistoryID == "" {
		t.Fatalf("CommitContent: %+v err=%v", res, err)
	}
	select {
	case <-registered:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for backend Register")
	}
	_ = e1.FlushAudit(ctx)
	_ = e1.Close(context.Background())

	// Re-open Engine (simulated restart).
	e2, err := New(ctx, Options{Audit: &api.AuditOptions{Enabled: true}, DataDir: dir, Settings: DefaultSettings()})
	if err != nil {
		t.Fatalf("New 2: %v", err)
	}
	defer func() { _ = e2.Close(context.Background()) }()

	list, err := e2.ListAuditTraces(ctx, api.AuditListQuery{HistoryID: string(res.HistoryID)})
	if err != nil || len(list.Traces) != 1 {
		t.Fatalf("ListAuditTraces after restart: len=%d err=%v", len(list.Traces), err)
	}
	det, ok, err := e2.GetAuditTrace(ctx, list.Traces[0].TraceID)
	if err != nil || !ok {
		t.Fatalf("GetAuditTrace after restart: ok=%v err=%v", ok, err)
	}
	if !det.Trace.Incomplete || det.Trace.IncompleteReason != "service_restart" {
		t.Fatalf("expected incomplete=true reason=service_restart, got %+v", det.Trace)
	}
	if len(det.Attempts) != 1 || det.Attempts[0].InFlight || det.Attempts[0].Disposition != "unknown" {
		t.Fatalf("expected attempt unknown after restart, got %+v", det.Attempts)
	}
}

func TestAuditOffEndToEnd(t *testing.T) {
	for name, opt := range map[string]*api.AuditOptions{"default": nil, "zero": {}, "disabled": {Disabled: true}} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			e, err := New(ctx, Options{DataDir: dir, Audit: opt})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = e.Close(ctx) }()
			if err = e.Start(ctx); err != nil {
				t.Fatal(err)
			}
			h := importText(t, e, "offline")
			defer func() { _ = e.ReleaseContent(ctx, h.LeaseID) }()
			res, err := e.CommitContent(ctx, api.CommitRequest{RequestID: "audit-off", LeaseID: h.LeaseID})
			if err != nil || res.HistoryID == "" {
				t.Fatalf("commit failed: %v", err)
			}
			if !e.RegisterHostProcess("gui", os.Getpid()) {
				t.Fatal("valid registration must be a no-op")
			}
			list, err := e.ListAuditTraces(ctx, api.AuditListQuery{})
			if err != nil || len(list.Traces) != 0 || list.Availability.Status != "unavailable" {
				t.Errorf("unexpected collection status: %s, %v", list.Availability.Status, err)
			}
			if _, err = e.GetAuditPluginPerf(ctx, api.AuditPluginPerfQuery{Window: "1h"}); err == nil {
				t.Error("live samples available")
			}
			if _, err = e.GetAuditBackgroundPerf(ctx, api.AuditBackgroundPerfQuery{}); err == nil {
				t.Error("background samples available")
			}
			if paths, err := filepath.Glob(filepath.Join(dir, "audit-*")); err != nil || len(paths) != 0 {
				t.Errorf("audit files created: %d, %v", len(paths), err)
			}
		})
	}
}
