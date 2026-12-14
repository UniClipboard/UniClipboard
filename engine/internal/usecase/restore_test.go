package usecase

import (
	"fmt"
	"testing"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/ids"
)

func TestSyncRestoredHistoryExcludesOriginDevice(t *testing.T) {
	ctx := t.Context()
	const epoch = "restore-origin-exclusion"

	newHost := func(t *testing.T, onRestore bool) node {
		t.Helper()
		return newContentNode(t, func(o *Options) {
			o.Settings = DefaultSettings()
			o.Settings.Sync.OnRestore = onRestore
			o.HostCapabilities = HostCapabilities{
				ReadFormats: []string{content.MimeText, content.MimeHTML, content.MimePNG}, WriteFormats: []string{content.MimeText, content.MimeHTML, content.MimePNG},
				ReadFiles: true, WriteFiles: true, Observe: AbilityAvailable, Apply: AbilityAvailable,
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

	if _, err := mac.e.ObserveClipboard(ctx, Observation{Epoch: epoch, Sequence: 1, Mode: ObserveBaseline}); err != nil {
		t.Fatal(err)
	}
	seq := uint64(1)

	stage := func(t *testing.T, n node, in content.Input) content.LeaseID {
		t.Helper()
		h, err := n.e.ImportContent(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = n.e.ReleaseContent(bg, h.LeaseID) })
		return h.LeaseID
	}

	restoreAndSync := func(t *testing.T, id HistoryID) RestoreSyncResult {
		t.Helper()
		tk, err := mac.e.BeginApplyHistory(ctx, ApplyHistoryRequest{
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
		if err := mac.e.ReportApplyResult(ctx, ApplyResult{
			Token:           tk.Token,
			Outcome:         ApplyOutcomeApplied,
			BaselineLeaseID: held.LeaseID,
			Epoch:           epoch,
			Sequence:        seq,
			CopyID:          fmt.Sprintf("restore-%d", seq),
		}); err != nil {
			t.Fatalf("ReportApplyResult: %v", err)
		}
		res, err := mac.e.SyncRestoredHistory(ctx, tk.Token, held.LeaseID)
		if err != nil {
			t.Fatalf("SyncRestoredHistory: %v", err)
		}
		return res
	}

	// 1. Phone sends a file to Mac; Mac restores it with only Phone paired -> excluded, no_targets.
	sendFile := content.Input{Files: []content.FileInput{fileIn("diag-logs.zip", "diagnostic-payload")}}
	phoneRes, err := phone.e.CommitContent(ctx, CommitRequest{
		RequestID: "phone-diag-send",
		LeaseID:   stage(t, phone, sendFile),
		DeviceIDs: []ids.Device{macID},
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

	res := restoreAndSync(t, remoteHistoryID)
	if !res.LocalApplied || res.SyncDisposition != SyncNoTargets || res.OperationID != "" || res.SyncError != nil {
		t.Fatalf("restore remote item with only origin paired = %+v, want LocalApplied=true SyncNoTargets", res)
	}
	if got := len(received(phone.e)); got != phoneRecvBefore {
		t.Fatalf("origin device received %d items after restore, want %d", got, phoneRecvBefore)
	}

	// 2. Pair a third device (win); restoring the same remote item from phone sends only to win, not phone.
	pairTwo(t, mac, win)
	winRecvBefore := len(received(win.e))

	res = restoreAndSync(t, remoteHistoryID)
	if !res.LocalApplied || res.SyncDisposition != SyncQueued || res.OperationID == "" || res.SyncError != nil {
		t.Fatalf("restore remote item with another peer paired = %+v, want SyncQueued", res)
	}
	op := waitSend(t, mac.e, res.OperationID)
	if len(op.Targets) != 1 || op.Targets[0].PeerID != winID || op.Targets[0].ReceiptStage != delivery.ReceiptStageRemoteReceived {
		t.Fatalf("restore targets = %+v, want only win (%s)", op.Targets, winID)
	}
	if got := len(received(win.e)); got != winRecvBefore+1 {
		t.Fatalf("win received %d items, want %d", got, winRecvBefore+1)
	}
	if got := len(received(phone.e)); got != phoneRecvBefore {
		t.Fatalf("origin phone received %d items after restore, want %d", got, phoneRecvBefore)
	}

	// 3. Restoring a locally created history item still syncs to all paired devices (both phone and win).
	localRes, err := mac.e.CommitContent(ctx, CommitRequest{
		RequestID: "mac-local-item",
		LeaseID:   stage(t, mac, content.Input{Representations: []content.RepresentationInput{rep(content.MimeText, "local-note")}}),
		LocalOnly: true,
	})
	if err != nil || localRes.HistoryID == "" {
		t.Fatalf("mac local commit failed: %+v (%v)", localRes, err)
	}
	res = restoreAndSync(t, localRes.HistoryID)
	if !res.LocalApplied || res.SyncDisposition != SyncQueued || res.OperationID == "" {
		t.Fatalf("restore local item = %+v, want SyncQueued", res)
	}
	op = waitSend(t, mac.e, res.OperationID)
	if len(op.Targets) != 2 {
		t.Fatalf("local restore targets = %+v, want 2 targets (phone and win)", op.Targets)
	}

	// 4. Explicit SendHistory back to the origin device still works.
	explicitRes, err := mac.e.SendHistory(ctx, SendHistoryRequest{
		RequestID: "explicit-back-to-phone",
		HistoryID: remoteHistoryID,
		DeviceIDs: []ids.Device{phoneID},
	})
	if err != nil || explicitRes.OperationID == "" {
		t.Fatalf("explicit SendHistory to origin failed: %+v (%v)", explicitRes, err)
	}
	op = waitSend(t, mac.e, explicitRes.OperationID)
	if len(op.Targets) != 1 || op.Targets[0].PeerID != phoneID || op.Targets[0].ReceiptStage != delivery.ReceiptStageRemoteReceived {
		t.Fatalf("explicit SendHistory targets = %+v, want phone (%s)", op.Targets, phoneID)
	}
}
