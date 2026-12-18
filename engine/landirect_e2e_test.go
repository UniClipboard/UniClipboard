package engine

import (
	"testing"

	"github.com/uniclipboard/unic/engine/api"
)

// A ticket grants cross-network access only. Neither value of the plugin
// file policy may turn it into an independent LAN grant.
func TestLANDirectFilePolicyEndToEnd(t *testing.T) {
	a, b := pairedPair(t, nil)
	peer := selfID(b.e)
	for _, tc := range []struct {
		name  string
		files bool
	}{{"disabled", false}, {"enabled", true}} {
		t.Run(tc.name, func(t *testing.T) {
			updateSettings(t, a.e, func(s *Settings) {
				s.Sync.CrossNetworkFileMaxBytes = 1
				policy(api.BackendTailcat, func(p *api.BackendSyncPolicy) { p.Files = tc.files })(s)
			})
			h, err := a.e.ImportContent(bg, api.ContentInput{Files: []api.FileInput{fileIn("batch.bin", "ab")}})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = a.e.ReleaseContent(bg, h.LeaseID) }()
			result, err := a.e.CommitContent(bg, api.CommitRequest{
				RequestID: api.RequestID("lan-file-policy-" + tc.name), LeaseID: h.LeaseID, DeviceIDs: []api.DeviceID{peer},
			})
			requireDisposition(t, result, err, api.SyncQueued)
			op := waitSend(t, a.e, result.OperationID)
			if op.Outcome != api.OutcomeFailed || len(op.Targets) != 1 {
				t.Fatalf("outcome=%s targets=%d", op.Outcome, len(op.Targets))
			}
			dst := op.Targets[0]
			if dst.BackendID != api.LANInstance || dst.PeerID != peer || dst.TransportRoute != api.RouteLANDirect ||
				dst.State != api.TargetFailed || dst.ReceiptStage != "" || dst.Error == nil || dst.Error.Code != api.CodePermissionDenied {
				t.Fatal("expected permission denial without an independent LAN grant")
			}
			items, err := b.e.ListHistory(bg, api.ListHistoryRequest{Limit: 1})
			if err != nil || len(items.Items) != 0 || len(received(b.e)) != 0 {
				t.Fatal("expected no receiver history or receipt")
			}
		})
	}
	if !t.Failed() {
		writeReceiveE2EReceipt(t, "lan-file-policy.json", map[string]any{
			"route": api.RouteLANDirect, "rejection": api.CodePermissionDenied,
			"tailcat_files": []bool{false, true}, "receiver_items": 0,
		})
	}
}

// The independent pair driver runs in the external Engine test package.
func WriteLANFileReceiptForTest(t *testing.T, data map[string]any) {
	t.Helper()
	writeReceiveE2EReceipt(t, "lan-direct-explicit-transfer.json", data)
}
