package e2e

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func TestLANDirectFileFaults(t *testing.T) {
	requireLANProcessFixture(t)
	t.Run("mismatched-control-pin", func(t *testing.T) {
		a, b, inbox := startLANFileFaultPeers(t, "pin")
		target := lanFixturePeer(t, a).ID
		source := filepath.Join(a.dir, "bad-pin.bin")
		if err := os.WriteFile(source, bytes.Repeat([]byte{'X'}, 1024), 0o600); err != nil {
			t.Fatal("create pin fault file fixture")
		}
		lanFileFault(t, a, "bad-pin")
		if lanCandidateCount(t, a) != 1 {
			t.Fatal("pin fault removed the candidate instead of changing its pin")
		}
		op, exit := lanFixtureSendOperation(t, a, []string{target}, "-f", source)
		if len(op.Targets) != 1 {
			t.Fatal("expected exactly one target for pin failure")
		}
		assertLANFailedFileTarget(t, op.Targets[0], engineapi.CodeLANUnreachable)
		if exit != 4 {
			t.Fatalf("pin fault returned CLI exit %d, want 4", exit)
		}
		assertTailcatDisconnected(t, a, b)
		assertLANFileCommitCount(t, b, 0)
		assertLANFileUnpublished(t, inbox, "bad-pin.bin")
		var operations []engine.Operation
		if json.Unmarshal(b.get(t, "/v1/operations"), &operations) != nil {
			t.Fatal("decode pin mismatch receiver operations")
		}
		for _, op := range operations {
			if op.Receive != nil {
				t.Fatal("mismatched pin reached file receive admission")
			}
		}
		requireLANFixtureAuditStep(t, a, "history_id="+string(op.HistoryID), func(s engineapi.AuditStep) bool {
			return s.Type == "sync.target_result" && s.OperationID == string(op.ID) &&
				s.Status == "failed" && s.ReasonCode == "lan_unreachable" && s.Meta != nil &&
				s.Meta.Route == string(engineapi.RouteLANDirect) && s.Meta.ReceiptStage == ""
		})
		t.Log("a mismatched TLS pin refused the candidate before receive admission, file publication or a delivery receipt")
	})

	t.Run("clear-audit-during-receive", func(t *testing.T) {
		a, b, _ := startLANFileFaultPeers(t, "audit-clear")
		target := lanFixturePeer(t, a).ID
		send, _ := beginHeldLANFile(t, a, b, target, "lan-file-audit-clear", "audit-clear.bin")
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		client := api.NewClient(b.sock)
		if _, err := client.ClearAudit(ctx); err != nil {
			t.Fatal("clear receiver audit while the file read is active")
		}
		lanFileFault(t, a, "release-body")
		status := waitLANFileTarget(t, a, send)
		if status.ReceiptStage != engineapi.ReceiptStageRemoteReceived {
			t.Fatal("clearing audit prevented the file delivery")
		}
		assertLANFileCommitCount(t, b, 1)
		// Read a later record to verify the audit writer has drained the
		// earlier commit before checking the new generation.
		id, err := client.RecordCaptureBlock(ctx, engineapi.CaptureBlockReport{})
		if err != nil || id == "" {
			t.Fatal("enqueue audit writer barrier")
		}
		b.eventually(t, func() bool {
			_, err := client.GetAuditTrace(ctx, id)
			return err == nil
		})
		var traces engineapi.AuditListResult
		if json.Unmarshal(b.get(t, "/v1/audit/traces?origin=remote"), &traces) != nil || len(traces.Traces) != 0 {
			t.Fatal("a file admitted before audit clear appeared in the new audit generation")
		}
	})

	t.Run("active-requests", func(t *testing.T) {
		a, b, inbox := startLANFileFaultPeers(t, "active")
		target := lanFixturePeer(t, a).ID
		source := lanFixturePeer(t, b).ID
		t.Run("discard-while-pulling", func(t *testing.T) {
			const name = "discard.bin"
			send, recv := beginHeldLANFile(t, a, b, target, "lan-file-discard", name)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := api.NewClient(b.sock).DiscardReceive(ctx, string(recv)); err != nil {
				t.Fatal("discard the active LAN receive")
			}
			assertLANFailedFileTarget(t, waitLANFileTarget(t, a, send), engineapi.CodeCancelled)
			if op := getLANFileOperation(t, b, recv); op.Receive == nil || op.Receive.State != engineapi.ReceiveDiscarded {
				t.Fatal("receiver operation did not retain the discarded state")
			}
			a.eventually(t, func() bool { return lanFileReaderStats(t, a).Active == 0 })
			assertLANFileCommitCount(t, b, 0)
			assertLANFileUnpublished(t, inbox, name)
			assertTailcatDisconnected(t, a, b)
			t.Log("discard cancelled an active HTTP/2 file read, left no output or receiver commit, and returned no receipt")
		})
		t.Run("commit-with-lost-first-receipt", func(t *testing.T) {
			const name = "receipt.bin"
			send, recv := beginHeldLANFile(t, a, b, target, "lan-file-receipt", name)
			lanFileFault(t, b, "hold-receipt")
			// Hold the body after admission so a commit timestamp alone cannot
			// satisfy the receive lifecycle duration.
			time.Sleep(200 * time.Millisecond)
			lanFileFault(t, a, "release-body")
			b.eventually(t, func() bool {
				op := getLANFileOperation(t, b, recv)
				return op.Receive != nil && op.Receive.State == engineapi.ReceiveCommitted
			})
			if getLANFileOperation(t, a, send).Done() {
				t.Fatal("sender finished before the original receipt connection closed")
			}
			before := lanFileReaderStats(t, a)
			if before.Active != 0 || before.Reads == 0 {
				t.Fatal("expected the original payload reads to finish before recovering the receipt")
			}
			lanFileFault(t, b, "drop-receipt")
			status := waitLANFileTarget(t, a, send)
			if status.State != engineapi.TargetSent || status.TransportRoute != engineapi.RouteLANDirect || status.ReceiptStage != engineapi.ReceiptStageRemoteReceived {
				t.Fatalf("lost receipt recovery returned state=%s route=%s receipt=%s", status.State, status.TransportRoute, status.ReceiptStage)
			}
			got, err := os.ReadFile(filepath.Join(inbox, name))
			wantHash := sha256.Sum256(bytes.Repeat([]byte{'Z'}, 5<<20+3))
			if err != nil || sha256.Sum256(got) != wantHash {
				t.Fatal("file changed after receipt recovery")
			}
			if after := lanFileReaderStats(t, a); after != before {
				t.Fatal("receipt recovery read the source file again")
			}
			assertLANFileCommitCount(t, b, 1)
			requireLANFixtureAuditStep(t, b, "origin=remote", func(s engineapi.AuditStep) bool {
				return s.Type == "receive.admitted" && s.DurationMs >= 200 && s.Meta != nil &&
					s.Meta.ReceiveTransfer != nil && s.Meta.ReceiveTransfer.Route == string(engineapi.RouteLANDirect)
			})
			assertTailcatDisconnected(t, a, b)
			t.Logf("recovered the original committed LAN result, source reads unchanged at %d, one receiver commit, file SHA-256 %x", before.Reads, wantHash)
		})
		t.Run("revoke-while-pulling", func(t *testing.T) {
			const name = "revoked.bin"
			send, recv := beginHeldLANFile(t, a, b, target, "lan-file-revoke", name)
			assertTailcatDisconnected(t, a, b)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := api.NewClient(b.sock).Unpair(ctx, source); err != nil {
				t.Fatal("revoke the active file sender")
			}
			status := waitLANFileTarget(t, a, send)
			if status.State != engineapi.TargetFailed || status.ReceiptStage != "" || status.TransportRoute != engineapi.RouteLANDirect {
				t.Fatal("revoked file send did not end without a delivery receipt")
			}
			b.eventually(t, func() bool {
				op := getLANFileOperation(t, b, recv)
				return op.Receive != nil && op.Receive.State == engineapi.ReceiveFailed
			})
			if lanCandidateCount(t, b) != 0 {
				t.Fatal("receiver retained the revoked sender's LAN candidate")
			}
			a.eventually(t, func() bool { return lanFileReaderStats(t, a).Active == 0 })
			assertLANFileCommitCount(t, b, 1)
			assertLANFileUnpublished(t, inbox, name)
			t.Log("revocation closed the active LAN read, evicted the candidate, and prevented a new commit or file publication")
		})
	})
}

func startLANFileFaultPeers(t *testing.T, scenario string) (a, b *observabilityRun, inbox string) {
	t.Helper()
	a, b = newObservabilityRun(t), newObservabilityRun(t)
	a.artifactName, b.artifactName = "lan-file-"+scenario+"-sender", "lan-file-"+scenario+"-receiver"
	inbox = filepath.Join(b.dir, "inbox")
	if err := os.Mkdir(inbox, 0o700); err != nil {
		t.Fatal("create isolated receiver inbox")
	}
	a.startConfig(t, "[audit]\nenabled=true\n[telemetry]\nenabled=false\n[sync]\ncross_network_file_max_bytes=64\n")
	b.startConfig(t, fmt.Sprintf("[audit]\nenabled=true\n[telemetry]\nenabled=false\n[storage]\ninbox=%q\n", inbox))
	t.Cleanup(func() { a.stop(t); b.stop(t) })
	pairSyncServices(t, a, b)
	cutTailcat(t, a, b)
	return a, b, inbox
}

func lanFileFault(t *testing.T, h *observabilityRun, fault string) {
	t.Helper()
	if code, _ := h.request(t, "POST", "/test/sync/lan-file/"+fault, ""); code != 200 {
		t.Fatalf("LAN fault %s returned HTTP %d", fault, code)
	}
}

type lanFileReadCounts struct{ Active, Reads int64 }

func lanFileReaderStats(t *testing.T, h *observabilityRun) lanFileReadCounts {
	t.Helper()
	var stats lanFileReadCounts
	if json.Unmarshal(h.get(t, "/test/sync/lan-file/readers"), &stats) != nil {
		t.Fatal("read file reader counts")
	}
	return stats
}

func beginHeldLANFile(t *testing.T, a, b *observabilityRun, target, requestID, name string) (send, recv engineapi.OperationID) {
	t.Helper()
	request, err := json.Marshal(map[string]string{"peer": target, "requestID": requestID, "name": name})
	if err != nil {
		t.Fatal("encode held file fixture request")
	}
	status, response := a.request(t, "POST", "/test/sync/lan-file/submit", string(request))
	var sub engine.SubmissionResult
	if status != 200 || json.Unmarshal(response, &sub) != nil || sub.Phase != engineapi.SubmissionCommitted || sub.OperationID == "" {
		t.Fatalf("expected committed held-file submission and send operation, HTTP %d", status)
	}
	b.eventually(t, func() bool {
		var operations []engine.Operation
		if json.Unmarshal(b.get(t, "/v1/operations"), &operations) != nil {
			t.Fatal("decode receiver operations")
		}
		for _, op := range operations {
			if op.Receive != nil && op.Receive.State == engineapi.ReceiveReceiving && op.Receive.TransportRoute == engineapi.RouteLANDirect {
				recv = op.ID
				return true
			}
		}
		return false
	})
	a.eventually(t, func() bool { return lanFileReaderStats(t, a).Active > 0 })
	return sub.OperationID, recv
}

func getLANFileOperation(t *testing.T, h *observabilityRun, id engineapi.OperationID) engine.Operation {
	t.Helper()
	var op engine.Operation
	if json.Unmarshal(h.get(t, "/v1/operations/"+string(id)), &op) != nil || op.ID != id {
		t.Fatal("decode LAN file operation")
	}
	return op
}

func waitLANFileTarget(t *testing.T, h *observabilityRun, id engineapi.OperationID) engine.TargetStatus {
	t.Helper()
	var op engine.Operation
	h.eventually(t, func() bool {
		op = getLANFileOperation(t, h, id)
		return op.Done()
	})
	if len(op.Targets) != 1 {
		t.Fatal("expected one target on the file operation")
	}
	return op.Targets[0]
}

func assertLANFailedFileTarget(t *testing.T, status engine.TargetStatus, code engineapi.Code) {
	t.Helper()
	if status.State != engineapi.TargetFailed || status.Error == nil || status.Error.Code != code || status.ReceiptStage != "" || status.TransportRoute != engineapi.RouteLANDirect {
		t.Fatalf("expected LAN failure code=%s without a receipt, got state=%s route=%s receipt=%s", code, status.State, status.TransportRoute, status.ReceiptStage)
	}
}

func assertLANFileUnpublished(t *testing.T, inbox, name string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(inbox, name)); !os.IsNotExist(err) {
		t.Fatal("receiver unexpectedly has a published file")
	}
}
