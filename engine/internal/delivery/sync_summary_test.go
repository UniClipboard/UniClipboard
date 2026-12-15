package delivery

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/internal/store"
)

func TestSummaryForHistoryMergesSingleTargetRetry(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	nowMs := time.Now().UnixMilli()
	item := store.HistoryItem{
		ID:         "hist-merge-1",
		Kind:       "text",
		OriginKind: "explicit",
		CreatedMs:  nowMs,
		UpdatedMs:  nowMs,
		SyncState:  "not_requested",
		TotalBytes: 4,
		Parts:      []store.HistoryPart{{Kind: "rep", MIME: "text/plain", Size: 4, Inline: []byte("body")}},
	}
	if _, _, err := st.InsertHistory(item); err != nil {
		t.Fatal(err)
	}

	applySummary := func(results []operations.BackendSubmissionResult, targets []operations.TargetStatus) store.HistoryItem {
		t.Helper()
		cur, err := st.GetHistory(item.ID, nowMs, false)
		if err != nil {
			t.Fatal(err)
		}
		updates := SyncTargetUpdates(targets, nowMs)
		state, backends := SummaryForHistory(cur, results, updates)
		if _, err := st.SetSyncState(item.ID, string(state), backends, updates, nowMs); err != nil {
			t.Fatal(err)
		}
		got, err := st.GetHistory(item.ID, nowMs, false)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	// Initial partial result: dev-a sent, dev-b failed.
	got := applySummary(
		[]operations.BackendSubmissionResult{{BackendID: "test.persist", Disposition: api.BackendQueued}},
		[]operations.TargetStatus{
			{
				BackendID:      "test.persist",
				TargetKind:     api.TargetDevice,
				TargetID:       "dev-a",
				PeerID:         "dev-a",
				State:          api.TargetSent,
				ReceiptStage:   api.ReceiptStageRemoteReceived,
				TransportRoute: api.RouteP2P,
			},
			{
				BackendID:  "test.persist",
				TargetKind: api.TargetDevice,
				TargetID:   "dev-b",
				PeerID:     "dev-b",
				State:      api.TargetFailed,
				Error:      fault.New(api.CodeUnavailable, "offline"),
			},
		},
	)
	if got.SyncState != "partial" || len(got.SyncTargets) != 2 {
		t.Fatalf("after initial partial sync: %+v", got)
	}

	// Single-target retry for dev-b must preserve dev-a and promote overall state to sent.
	got = applySummary(
		[]operations.BackendSubmissionResult{{BackendID: "test.persist", Disposition: api.BackendQueued}},
		[]operations.TargetStatus{{
			BackendID:      "test.persist",
			TargetKind:     api.TargetDevice,
			TargetID:       "dev-b",
			PeerID:         "dev-b",
			State:          api.TargetSent,
			ReceiptStage:   api.ReceiptStageRemoteReceived,
			TransportRoute: api.RouteP2P,
		}},
	)
	if got.SyncState != "sent" || len(got.SyncTargets) != 2 {
		t.Fatalf("expected merged sent state after single-target retry: %+v", got)
	}
	if got.SyncTargets[0].TargetID != "dev-a" || got.SyncTargets[0].State != string(api.TargetSent) ||
		got.SyncTargets[0].ReceiptStage != string(api.ReceiptStageRemoteReceived) ||
		got.SyncTargets[1].TargetID != "dev-b" || got.SyncTargets[1].State != string(api.TargetSent) ||
		got.SyncTargets[1].ReceiptStage != string(api.ReceiptStageRemoteReceived) ||
		got.SyncTargets[1].TransportRoute != string(api.RouteP2P) {
		t.Fatalf("unexpected merged sync targets: %+v", got.SyncTargets)
	}
}
