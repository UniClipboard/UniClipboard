package engine

import (
	"fmt"
	"testing"

	"github.com/uniclipboard/unic/engine/api"
)

func TestSyncRestoredHistoryExcludesOriginDevice(t *testing.T) {
	ctx := t.Context()
	const epoch = "restore-origin-exclusion"

	newHost := func(t *testing.T, onRestore bool) node {
		t.Helper()
		return newContentNode(t, func(o *Options) {
			o.Settings = DefaultSettings()
			o.Settings.Sync.OnRestore = onRestore
			o.HostCapabilities = api.HostCapabilities{
				ReadFormats: []string{MimeText, MimeHTML, MimePNG}, WriteFormats: []string{MimeText, MimeHTML, MimePNG},
				ReadFiles: true, WriteFiles: true, Observe: api.AbilityAvailable, Apply: api.AbilityAvailable,
			}
		})
	}

	mac := newHost(t, true)
	phone := newHost(t, false)
	win := newHost(t, false)
	start(t, mac)
	start(t, phone)
	start(t, win)
	pairTwo(t, mac, phone)

	macID := selfID(mac.e)
	phoneID := selfID(phone.e)
	winID := selfID(win.e)

	if _, err := mac.e.ObserveClipboard(ctx, api.Observation{Epoch: epoch, Sequence: 1, Mode: api.ObserveBaseline}); err != nil {
		t.Fatal(err)
	}
	seq := uint64(1)

	stage := func(t *testing.T, n node, in api.ContentInput) api.LeaseID {
		t.Helper()
		h, err := n.e.ImportContent(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = n.e.ReleaseContent(bg, h.LeaseID) })
		return h.LeaseID
	}

	restoreAndSync := func(t *testing.T, id api.HistoryID, afterApply func()) api.RestoreSyncResult {
		t.Helper()
		tk, err := mac.e.BeginApplyHistory(ctx, api.ApplyHistoryRequest{
			HistoryID:        id,
			UserRestore:      true,
			ExpectedEpoch:    epoch,
			ExpectedSequence: seq,
		})
		if err != nil {
			t.Fatalf("BeginApplyHistory: %v", err)
		}
		defer func() { _ = mac.e.ReleaseContent(bg, tk.LeaseID) }()
		held, err := mac.e.RetainContent(ctx, tk.ContentID)
		if err != nil {
			t.Fatalf("RetainContent: %v", err)
		}
		defer func() { _ = mac.e.ReleaseContent(bg, held.LeaseID) }()
		seq++
		if err := mac.e.ReportApplyResult(ctx, api.ApplyResult{
			Token:           tk.Token,
			Outcome:         api.ApplyOutcomeApplied,
			BaselineLeaseID: held.LeaseID,
			Epoch:           epoch,
			Sequence:        seq,
			CopyID:          fmt.Sprintf("restore-%d", seq),
		}); err != nil {
			t.Fatalf("ReportApplyResult: %v", err)
		}
		if afterApply != nil {
			afterApply()
		}
		res, err := mac.e.SyncRestoredHistory(ctx, tk.Token, held.LeaseID)
		if err != nil {
			t.Fatalf("SyncRestoredHistory: %v", err)
		}
		return res
	}

	// 1. Phone sends a file to Mac; Mac restores it with only Phone paired -> excluded, no_targets.
	sendFile := func() api.ContentInput {
		return api.ContentInput{Files: []api.FileInput{fileIn("diag-logs.zip", "diagnostic-payload")}}
	}
	phoneRes, err := phone.e.CommitContent(ctx, api.CommitRequest{
		RequestID: "phone-diag-send",
		LeaseID:   stage(t, phone, sendFile()),
		DeviceIDs: []api.DeviceID{macID},
	})
	if err != nil || phoneRes.OperationID == "" {
		t.Fatalf("phone send failed: %+v (%v)", phoneRes, err)
	}
	waitSend(t, phone.e, phoneRes.OperationID)

	macRecv := received(mac.e)
	if len(macRecv) != 1 || macRecv[0].HistoryID == "" {
		t.Fatalf("expected 1 received item with history on mac, got %+v", macRecv)
	}
	remoteHistoryID := macRecv[0].HistoryID
	phoneRecvBefore := len(received(phone.e))

	res := restoreAndSync(t, remoteHistoryID, nil)
	if !res.LocalApplied || res.SyncDisposition != api.SyncNoTargets || res.OperationID != "" || res.SyncError != nil {
		t.Fatalf("restore remote item with only origin paired = %+v, want LocalApplied=true SyncNoTargets", res)
	}
	if got := len(received(phone.e)); got != phoneRecvBefore {
		t.Fatalf("origin device received %d items after restore, want %d", got, phoneRecvBefore)
	}

	// 2. Pair a third device (win); restoring the same remote item from phone sends only to win, not phone.
	pairTwo(t, mac, win)
	winRecvBefore := len(received(win.e))

	res = restoreAndSync(t, remoteHistoryID, nil)
	if !res.LocalApplied || res.SyncDisposition != api.SyncQueued || res.OperationID == "" || res.SyncError != nil {
		t.Fatalf("restore remote item with another peer paired = %+v, want SyncQueued", res)
	}
	op := waitSend(t, mac.e, res.OperationID)
	if len(op.Targets) != 1 || op.Targets[0].PeerID != winID || op.Targets[0].ReceiptStage != api.ReceiptStageRemoteReceived {
		t.Fatalf("restore targets = %+v, want only win (%s)", op.Targets, winID)
	}
	if got := len(received(win.e)); got != winRecvBefore+1 {
		t.Fatalf("win received %d items, want %d", got, winRecvBefore+1)
	}
	if got := len(received(phone.e)); got != phoneRecvBefore {
		t.Fatalf("origin phone received %d items after restore, want %d", got, phoneRecvBefore)
	}

	// 3. Restoring a locally created history item still syncs to all paired devices (both phone and win).
	localRes, err := mac.e.CommitContent(ctx, api.CommitRequest{
		RequestID: "mac-local-item",
		LeaseID:   stage(t, mac, api.ContentInput{Representations: []api.RepresentationInput{rep(MimeText, "local-note")}}),
		LocalOnly: true,
	})
	if err != nil || localRes.HistoryID == "" {
		t.Fatalf("mac local commit failed: %+v (%v)", localRes, err)
	}
	res = restoreAndSync(t, localRes.HistoryID, nil)
	if !res.LocalApplied || res.SyncDisposition != api.SyncQueued || res.OperationID == "" {
		t.Fatalf("restore local item = %+v, want SyncQueued", res)
	}
	op = waitSend(t, mac.e, res.OperationID)
	if len(op.Targets) != 2 {
		t.Fatalf("local restore targets = %+v, want 2 targets (phone and win)", op.Targets)
	}

	// 4. Explicit SendHistory back to the origin device still works.
	explicitRes, err := mac.e.SendHistory(ctx, api.SendHistoryRequest{
		RequestID: "explicit-back-to-phone",
		HistoryID: remoteHistoryID,
		DeviceIDs: []api.DeviceID{phoneID},
	})
	if err != nil || explicitRes.OperationID == "" {
		t.Fatalf("explicit SendHistory to origin failed: %+v (%v)", explicitRes, err)
	}
	op = waitSend(t, mac.e, explicitRes.OperationID)
	if len(op.Targets) != 1 || op.Targets[0].PeerID != phoneID || op.Targets[0].ReceiptStage != api.ReceiptStageRemoteReceived {
		t.Fatalf("explicit SendHistory targets = %+v, want phone (%s)", op.Targets, phoneID)
	}

	// A later receipt changes the row, but the completed apply still belongs to the phone.
	before := len(received(phone.e))
	res = restoreAndSync(t, remoteHistoryID, func() {
		fresh, err := win.e.CommitContent(ctx, api.CommitRequest{
			RequestID: "same-file-from-another-peer",
			LeaseID:   stage(t, win, sendFile()),
			DeviceIDs: []api.DeviceID{macID},
		})
		if err != nil || fresh.OperationID == "" {
			t.Fatal("second peer could not send the same file")
		}
		waitSend(t, win.e, fresh.OperationID)
		current, err := mac.e.GetItem(ctx, remoteHistoryID)
		if err != nil || current.Origin.DeviceID != winID {
			t.Fatal("the repeated receipt did not refresh the original row")
		}
	})
	if res.SyncDisposition != api.SyncQueued || res.OperationID == "" {
		t.Fatal("the completed restore no longer had an eligible peer")
	}
	op = waitSend(t, mac.e, res.OperationID)
	if len(op.Targets) != 1 || op.Targets[0].PeerID != winID ||
		op.Targets[0].ReceiptStage != api.ReceiptStageRemoteReceived || len(received(phone.e)) != before {
		t.Fatal("the later receipt changed which sender the completed restore excluded")
	}
}
