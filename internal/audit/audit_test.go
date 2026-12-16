package audit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
)

func TestRecorderBasicLifecycleAndFilters(t *testing.T) {
	dir := t.TempDir()
	var notified atomic.Int32
	rec, err := Open(Config{
		DataDir:  dir,
		OnChange: func() { notified.Add(1) },
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = rec.Close() }()

	tid := NewID("trc_")
	nowMs := time.Now().UnixMilli()
	rec.UpsertTrace(TraceSummary{
		TraceID:           tid,
		Kind:              KindCopy,
		Origin:            "local_system",
		EntryType:         "observe",
		SourceAppID:       "com.apple.Safari",
		SourceAppName:     "Safari",
		SourceAppPlatform: "macos",
		ContentType:       "text",
		SizeBytes:         42,
		Impact:            ImpactSynced,
		CreatedMs:         nowMs,
		UpdatedMs:         nowMs,
		Stages: StageSummary{
			Capture:    StageOK,
			Processing: StageOK,
			Commit:     StageOK,
			Sync:       StagePending,
			Use:        StageUnavailable,
			End:        StageActive,
		},
	})
	rec.AppendStep(tid, StepRecord{
		Stage:      StageCapture,
		Type:       StepCaptureAdmitted,
		Status:     StepOK,
		AtMs:       nowMs,
		DurationMs: 2,
		Meta:       &api.AuditStepMeta{ContentType: "text"},
	})
	rec.UpdateTrace(tid, func(u *TraceUpdate) {
		u.HistoryID = "hist_123"
		u.StageSync = StageOK
	})
	attID := NewID("att_")
	rec.UpsertAttempt(tid, AttemptRecord{
		AttemptID:   attID,
		RequestID:   "req_1",
		OperationID: "op_1",
		Trigger:     "auto",
		Disposition: "queued",
		StartedMs:   nowMs,
		InFlight:    true,
	})
	// Record confirmed relay upload first, then P2P remote_received later:
	// relay_stored must remain visible alongside P2P remote_received!
	rec.UpsertTarget(tid, attID, TargetRecord{
		TargetID:     "dev_phone",
		TargetKind:   "device",
		BackendID:    "builtin.tailcat",
		Status:       "sent",
		ReceiptStage: ReceiptRelayStored,
		RelayOutcome: RouteRelayStored,
		UpdatedMs:    nowMs + 10,
	})
	rec.UpsertTarget(tid, attID, TargetRecord{
		TargetID:     "dev_phone",
		TargetKind:   "device",
		BackendID:    "builtin.tailcat",
		Status:       "sent",
		ReceiptStage: ReceiptRemoteReceived,
		P2POutcome:   RouteRemoteReceived,
		UpdatedMs:    nowMs + 20,
	})
	rec.UpsertAttempt(tid, AttemptRecord{
		AttemptID:   attID,
		OperationID: "op_1",
		Disposition: "queued",
		FinishedMs:  nowMs + 25,
		InFlight:    false,
	})

	if err := rec.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if notified.Load() == 0 {
		t.Fatalf("expected OnChange notification")
	}

	// Lookup by history_id
	foundID, ok := rec.FindTraceByHistoryID(context.Background(), "hist_123")
	if !ok || foundID != tid {
		t.Fatalf("FindTraceByHistoryID = (%q, %v), want (%q, true)", foundID, ok, tid)
	}

	// List with target filter
	res, err := rec.ListTraces(context.Background(), ListQuery{TargetID: "dev_phone"})
	if err != nil {
		t.Fatalf("ListTraces: %v", err)
	}
	if len(res.Traces) != 1 || res.Traces[0].TraceID != tid {
		t.Fatalf("ListTraces got %d traces, want 1 (%s)", len(res.Traces), tid)
	}
	if res.Availability.Status != "healthy" {
		t.Fatalf("availability status = %q, want healthy", res.Availability.Status)
	}

	// Detail check: relay_stored preserved alongside P2P remote_received
	detail, ok, err := rec.GetTrace(context.Background(), tid)
	if err != nil || !ok {
		t.Fatalf("GetTrace: ok=%v err=%v", ok, err)
	}
	if len(detail.Steps) != 1 {
		t.Fatalf("steps len = %d, want 1", len(detail.Steps))
	}
	if len(detail.Attempts) != 1 || len(detail.Attempts[0].Targets) != 1 {
		t.Fatalf("unexpected attempts/targets: %+v", detail.Attempts)
	}
	tg := detail.Attempts[0].Targets[0]
	if tg.ReceiptStage != ReceiptRemoteReceived {
		t.Fatalf("receipt_stage = %q, want remote_received", tg.ReceiptStage)
	}
	if tg.P2POutcome != RouteRemoteReceived {
		t.Fatalf("p2p_outcome = %q, want remote_received", tg.P2POutcome)
	}
	if tg.RelayOutcome != RouteRelayStored {
		t.Fatalf("relay_outcome = %q, want relay_stored (must stay visible!)", tg.RelayOutcome)
	}
}

func TestRecorderStepLimitAndMetaCap(t *testing.T) {
	rec, err := Open(Config{
		DataDir:           t.TempDir(),
		MaxStepsPerTrace:  5,
		MaxEventMetaBytes: 64,
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = rec.Close() }()

	tid := NewID("trc_")
	rec.UpsertTrace(TraceSummary{TraceID: tid, Kind: KindCopy, Origin: "explicit", SizeBytes: 10})
	for i := 0; i < 8; i++ {
		rec.AppendStep(tid, StepRecord{
			Stage:      StageProcessing,
			Type:       StepProcessorAnnotate,
			Status:     StepOK,
			ActorID:    fmt.Sprintf("plugin.%d", i),
			ReasonCode: "raw error text with secret sk-1234567890", // must normalize to unknown
			Meta: &api.AuditStepMeta{
				AddedTags: []string{"tag-1", "tag-2", "tag-3", "tag-4", "tag-5", "tag-6"},
			},
		})
	}
	if err := rec.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	detail, ok, err := rec.GetTrace(context.Background(), tid)
	if err != nil || !ok {
		t.Fatalf("GetTrace: ok=%v err=%v", ok, err)
	}
	if len(detail.Steps) != 5 {
		t.Fatalf("steps len = %d, want 5 (hard cap)", len(detail.Steps))
	}
	if !detail.Trace.Incomplete {
		t.Fatalf("expected trace to be marked incomplete")
	}
	for _, st := range detail.Steps {
		if st.ReasonCode != ReasonUnknown {
			t.Fatalf("expected raw reason to normalize to unknown, got %q", st.ReasonCode)
		}
		if strings.Contains(st.ReasonCode, "sk-1234567890") {
			t.Fatalf("secret leaked into reason code")
		}
	}
}

func TestRecorderRestartMarksInFlightUnknown(t *testing.T) {
	dir := t.TempDir()
	rec, err := Open(Config{DataDir: dir})
	if err != nil {
		t.Fatalf("Open 1: %v", err)
	}

	tid := NewID("trc_")
	attID := NewID("att_")
	nowMs := time.Now().UnixMilli()
	rec.UpsertTrace(TraceSummary{
		TraceID:   tid,
		Kind:      KindCopy,
		Origin:    "explicit",
		SizeBytes: 100,
		Impact:    ImpactPending,
		Stages: StageSummary{
			Capture: StageOK,
			Commit:  StageOK,
			Sync:    StagePending,
		},
	})
	rec.UpsertAttempt(tid, AttemptRecord{
		AttemptID:   attID,
		OperationID: "op_inflight",
		Trigger:     "explicit",
		Disposition: "queued",
		StartedMs:   nowMs,
		InFlight:    true,
	})
	rec.UpsertTarget(tid, attID, TargetRecord{
		TargetID:   "dev_win",
		TargetKind: "device",
		BackendID:  "builtin.tailcat",
		Status:     "sending",
		UpdatedMs:  nowMs,
	})
	rec.AppendStep(tid, StepRecord{
		Stage:     StageSync,
		Type:      StepSyncAttemptStart,
		Status:    StepInFlight,
		AttemptID: attID,
		AtMs:      nowMs,
	})
	if err := rec.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if err := rec.Close(); err != nil {
		t.Fatalf("Close 1: %v", err)
	}

	// Re-open simulating service restart.
	rec2, err := Open(Config{DataDir: dir})
	if err != nil {
		t.Fatalf("Open 2: %v", err)
	}
	defer func() { _ = rec2.Close() }()

	detail, ok, err := rec2.GetTrace(context.Background(), tid)
	if err != nil || !ok {
		t.Fatalf("GetTrace after restart: ok=%v err=%v", ok, err)
	}
	if !detail.Trace.Incomplete || detail.Trace.IncompleteReason != ReasonServiceRestart {
		t.Fatalf("trace incomplete = (%v, %q), want (true, service_restart)", detail.Trace.Incomplete, detail.Trace.IncompleteReason)
	}
	if detail.Trace.Stages.Sync != StageUnknown || detail.Trace.Impact != ImpactUnknown {
		t.Fatalf("sync=%q impact=%q, want unknown/unknown", detail.Trace.Stages.Sync, detail.Trace.Impact)
	}
	if len(detail.Attempts) != 1 || detail.Attempts[0].InFlight || detail.Attempts[0].Disposition != "unknown" {
		t.Fatalf("attempt after restart = %+v, want in_flight=false disposition=unknown", detail.Attempts)
	}
	if len(detail.Attempts[0].Targets) != 1 || detail.Attempts[0].Targets[0].Status != "unknown" {
		t.Fatalf("target after restart = %+v, want status=unknown", detail.Attempts[0].Targets)
	}
	if len(detail.Steps) != 1 || detail.Steps[0].Status != StepUnknown {
		t.Fatalf("step after restart = %+v, want status=unknown", detail.Steps)
	}
}

func TestRecorderQueueOverflowAndWriteFailureRecovery(t *testing.T) {
	stall := make(chan struct{})
	var failWrites atomic.Bool
	failWrites.Store(true)

	rec, err := Open(Config{
		DataDir:     t.TempDir(),
		MaxQueueLen: 4,
		BeforeWrite: func(ctx context.Context) error {
			select {
			case <-stall:
			case <-ctx.Done():
				return ctx.Err()
			}
			if failWrites.Load() {
				return errors.New("injected disk error")
			}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = rec.Close() }()

	// Enqueue more than MaxQueueLen while writer is stalled; must never block.
	tid := NewID("trc_")
	done := make(chan struct{})
	go func() {
		defer close(done)
		rec.UpsertTrace(TraceSummary{TraceID: tid, Kind: KindCopy, Origin: "local_system", SizeBytes: 10})
		for i := 0; i < 30; i++ {
			rec.AppendStep(tid, StepRecord{Stage: StageProcessing, Type: StepProcessorAnnotate, Status: StepOK})
		}
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatalf("enqueue blocked under stalled writer")
	}

	// Release stall while writes still fail.
	close(stall)
	if err := rec.Flush(context.Background()); err != nil {
		t.Fatalf("Flush during failure: %v", err)
	}
	avail := rec.Availability(context.Background())
	if !avail.Degraded || avail.DroppedCount == 0 {
		t.Fatalf("expected degraded availability with drops, got %+v", avail)
	}

	// Now recover writes and enqueue a new trace; gap marker must persist!
	failWrites.Store(false)
	tid2 := NewID("trc_")
	rec.UpsertTrace(TraceSummary{TraceID: tid2, Kind: KindCopy, Origin: "explicit", SizeBytes: 5})
	if err := rec.Flush(context.Background()); err != nil {
		t.Fatalf("Flush after recovery: %v", err)
	}
	res, err := rec.ListTraces(context.Background(), ListQuery{})
	if err != nil {
		t.Fatalf("ListTraces: %v", err)
	}
	if len(res.Availability.Gaps) == 0 {
		t.Fatalf("expected persisted gap window after recovery, got %+v", res.Availability)
	}
	if len(res.Traces) == 0 {
		t.Fatalf("expected trace after recovery")
	}
}

func TestRecorderPaginationAndRetention(t *testing.T) {
	rec, err := Open(Config{
		DataDir:   t.TempDir(),
		Retention: 24 * time.Hour,
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = rec.Close() }()

	now := time.Now()
	// Insert 1 old trace (outside retention) and 5 fresh traces.
	rec.UpsertTrace(TraceSummary{
		TraceID:   "trc_old",
		Kind:      KindCopy,
		Origin:    "local_system",
		SizeBytes: 1,
		CreatedMs: now.Add(-48 * time.Hour).UnixMilli(),
		UpdatedMs: now.Add(-48 * time.Hour).UnixMilli(),
	})
	for i := 0; i < 5; i++ {
		ts := now.Add(-time.Duration(5-i) * time.Minute).UnixMilli()
		rec.UpsertTrace(TraceSummary{
			TraceID:   fmt.Sprintf("trc_%02d", i),
			Kind:      KindCopy,
			Origin:    "explicit",
			SizeBytes: int64(i + 1),
			CreatedMs: ts,
			UpdatedMs: ts,
		})
	}
	if err := rec.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	deleted, err := rec.PruneNow(now)
	if err != nil || deleted != 1 {
		t.Fatalf("PruneNow = (%d, %v), want (1, nil)", deleted, err)
	}

	// Paginate 2 at a time.
	var seen []string
	cursor := ""
	for {
		page, err := rec.ListTraces(context.Background(), ListQuery{Limit: 2, Cursor: cursor})
		if err != nil {
			t.Fatalf("ListTraces: %v", err)
		}
		for _, tr := range page.Traces {
			seen = append(seen, tr.TraceID)
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	if len(seen) != 5 {
		t.Fatalf("paginated count = %d (%v), want 5", len(seen), seen)
	}
}

func TestTransportPathAllowlist(t *testing.T) {
	for _, valid := range []string{"direct", "derp", "peer_relay", "unknown"} {
		raw, truncated := encodeStepMeta(api.AuditStepMeta{
			Route:         "p2p",
			TransportPath: valid,
			ReceiveTransfer: &api.AuditReceiveTransfer{
				Route:        "hybrid",
				DeliveryMode: "live",
				P2P:          &api.AuditReceivePath{Bytes: 64, TransportPath: valid},
				Relay:        &api.AuditReceivePath{Bytes: 32, TransportPath: valid},
			},
		}, DefaultMaxEventMetaBytes)
		if truncated {
			t.Fatalf("Encode(%q) unexpectedly truncated", valid)
		}
		var got api.AuditStepMeta
		if err := json.Unmarshal([]byte(raw), &got); err != nil {
			t.Fatalf("Unmarshal(%q): %v", valid, err)
		}
		if got.TransportPath != valid {
			t.Fatalf("api.AuditStepMeta.TransportPath = %q, want %q", got.TransportPath, valid)
		}
		if got.ReceiveTransfer == nil || got.ReceiveTransfer.P2P == nil || got.ReceiveTransfer.P2P.TransportPath != valid {
			t.Fatalf("ReceiveTransfer.P2P.TransportPath = %+v, want %q", got.ReceiveTransfer, valid)
		}
		if got.ReceiveTransfer.Relay == nil || got.ReceiveTransfer.Relay.TransportPath != "" {
			t.Fatalf("ReceiveTransfer.Relay.TransportPath must be cleared, got %+v", got.ReceiveTransfer.Relay)
		}
	}

	// Sensitive or unknown strings must be stripped completely.
	raw, _ := encodeStepMeta(api.AuditStepMeta{
		Route:         "p2p",
		TransportPath: "192.168.1.5:41641",
		ReceiveTransfer: &api.AuditReceiveTransfer{
			Route: "p2p",
			P2P:   &api.AuditReceivePath{Bytes: 12, TransportPath: "derp-sfo-region-9"},
		},
	}, DefaultMaxEventMetaBytes)
	if strings.Contains(raw, "192.168.1.5") || strings.Contains(raw, "derp-sfo") {
		t.Fatalf("sensitive transport_path leaked into encoded meta: %s", raw)
	}
	var got api.AuditStepMeta
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if got.TransportPath != "" || got.ReceiveTransfer.P2P.TransportPath != "" {
		t.Fatalf("expected invalid transport_path values stripped, got %+v", got)
	}
}
