package engine_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/relayserver"
)

// Each route stores all of A before the client receives the last commit reply.
// The explicit send must finish without that reply and preserve both deliveries.
func TestExplicitSendPreservesRelayCommitE2E(t *testing.T) {
	for _, tc := range []struct {
		name   string
		text   string
		chunks int32
	}{
		{"single_chunk", "automatic A committed before its reply", 1},
		{"parallel_chunks", strings.Repeat("A", relaycrypto.SingleChunkThreshold+1), 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			relay := relayserver.New(relayserver.Config{MaxTransferBytes: 10 << 20})
			committed := make(chan struct{})
			replyCancelled := make(chan struct{})
			var commits, senderDeletes atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/transfers/") &&
					strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
					senderDeletes.Add(1)
				}
				if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/commit") {
					relay.ServeHTTP(w, r)
					return
				}
				response := httptest.NewRecorder()
				relay.ServeHTTP(response, r)
				if response.Code == http.StatusNoContent && commits.Add(1) == tc.chunks {
					close(committed)
					<-r.Context().Done()
					close(replyCancelled)
					return
				}
				w.WriteHeader(response.Code)
			}))
			t.Cleanup(relay.Close)
			t.Cleanup(server.Close)

			senderTransport, receiverTransport := newToggleTransport(), newToggleTransport()
			sender := startRelayTestEngine(t, "Commit sender", server.URL, true, 10<<20, senderTransport)
			receiver := startRelayTestEngine(t, "Commit receiver", server.URL, true, 10<<20, receiverTransport)
			senderID, receiverID := pairAndConnect(t, sender, receiver)
			waitUntil(t, 5*time.Second, "Relay route ready", func() bool {
				devices, err := sender.ListDevices(ctx)
				return err == nil && len(devices) == 1 && len(devices[0].Bindings) == 1 && devices[0].Bindings[0].RelayRouteReady
			})
			if err := receiver.SetRuntimeState(ctx, engineapi.RuntimeSuspended); err != nil {
				t.Fatal(err)
			}
			senderTransport.SetBlocked(true)
			receiverTransport.SetBlocked(true)
			waitUntil(t, 5*time.Second, "sender P2P disconnected", func() bool {
				devices, err := sender.ListDevices(ctx)
				return err == nil && len(devices) == 1 && len(devices[0].Bindings) == 1 &&
					devices[0].Bindings[0].Connection != engineapi.Connected
			})

			a, err := sender.CommitAutomaticText(ctx, engineapi.AutomaticTextRequest{RequestID: "automatic-a", Text: tc.text})
			if err != nil || a.OperationID == "" {
				t.Fatalf("queue automatic A: no operation=%t, err=%v", a.OperationID == "", err)
			}
			select {
			case <-committed:
				if relay.ActiveTransferCount() != 1 {
					t.Fatal("Relay did not retain A after committing every chunk")
				}
				t.Logf("Relay committed all %d chunks of A, with the last reply withheld", tc.chunks)
			case <-time.After(5 * time.Second):
				t.Fatal("expected Relay commits did not arrive")
			}

			const cText = "explicit C preempts the pending Relay reply"
			content, err := sender.ImportContent(ctx, engineapi.ContentInput{
				Representations: []engineapi.RepresentationInput{{MIME: engine.MimeText, Size: int64(len(cText)), Reader: strings.NewReader(cText)}},
			})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = sender.ReleaseContent(ctx, content.LeaseID) }()
			c, err := sender.CommitContent(ctx, engineapi.CommitRequest{
				RequestID: "explicit-c", LeaseID: content.LeaseID, DeviceIDs: []engineapi.DeviceID{engineapi.DeviceID(receiverID)},
			})
			if err != nil || c.OperationID == "" {
				t.Fatalf("queue explicit C: no operation=%t, err=%v", c.OperationID == "", err)
			}
			select {
			case <-replyCancelled:
			case <-time.After(5 * time.Second):
				t.Fatal("explicit C did not cancel the wait for A's Relay reply")
			}

			terminalTarget := func(id engineapi.OperationID) engine.TargetStatus {
				t.Helper()
				var op engine.Operation
				waitUntil(t, 5*time.Second, "terminal target", func() bool {
					op, err = sender.GetOperation(ctx, id)
					return err == nil && op.Done() && len(op.Targets) == 1
				})
				return op.Targets[0]
			}
			if target := terminalTarget(a.OperationID); target.State != engineapi.TargetSuperseded || target.ReceiptStage != "" {
				t.Fatalf("A has no verified receipt, got %+v", target)
			}
			if target := terminalTarget(c.OperationID); target.State != engineapi.TargetSent || target.ReceiptStage != engineapi.ReceiptStageRelayStored {
				t.Fatalf("C did not finish while A's reply was withheld: %+v", target)
			}
			if got := senderDeletes.Load(); got != 0 || relay.ActiveTransferCount() != 2 {
				t.Fatalf("sender DELETE count=%d, pending transfers=%d, want both committed transfers", got, relay.ActiveTransferCount())
			}
			t.Log("Explicit C reached Relay with no sender DELETE and both deliveries waiting")

			if err := receiver.SetRuntimeState(ctx, engineapi.RuntimeActive); err != nil {
				t.Fatal(err)
			}
			waitForHistoryText(t, receiver, senderID, cText, 1)
			waitUntil(t, 5*time.Second, "receiver acknowledged only the newest delivery", func() bool { return relay.ActiveTransferCount() == 1 })
			if err := receiver.RefreshRelay(ctx); err != nil {
				t.Fatal(err)
			}
			waitUntil(t, 15*time.Second, "receiver acknowledged both deliveries", func() bool { return relay.ActiveTransferCount() == 0 })
			waitForHistoryText(t, receiver, senderID, tc.text, 2)
			waitForHistoryText(t, receiver, senderID, cText, 2)
			t.Log("Receiver retained both payloads and consumed both mailbox entries")
		})
	}
}
