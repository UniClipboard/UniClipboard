package engine_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/relayserver"
)

func TestExplicitSendPriorityAndRelayCatchupE2E(t *testing.T) {
	ctx := t.Context()
	relay := relayserver.New(relayserver.Config{MaxTransferBytes: 10 << 20})
	uploadStarted := make(chan struct{})
	uploadCancelled := make(chan struct{})
	cleanupStarted := make(chan struct{})
	releaseCleanup := make(chan struct{})
	var uploads, cleanupRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/_s3/") && uploads.Add(1) == 1 {
			// Drain the body so the HTTP server observes a closed connection
			// even though this first storage PUT never sends a response.
			_, _ = io.Copy(io.Discard, r.Body)
			close(uploadStarted)
			<-r.Context().Done()
			close(uploadCancelled)
			return
		}
		if r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/transfers/") &&
			strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") && cleanupRequests.Add(1) == 1 {
			close(cleanupStarted)
			select {
			case <-releaseCleanup:
			case <-r.Context().Done():
				return
			}
		}
		relay.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(relay.Close)

	senderTransport, receiverTransport := newToggleTransport(), newToggleTransport()
	sender := startRelayTestEngine(t, "Sender", server.URL, true, 10<<20, senderTransport)
	receiver := startRelayTestEngine(t, "Receiver", server.URL, true, 10<<20, receiverTransport)
	senderID, receiverID := pairAndConnect(t, sender, receiver)
	waitUntil(t, 5*time.Second, "sender Relay route ready", func() bool {
		devices, _ := sender.ListDevices(ctx)
		return len(devices) == 1 && len(devices[0].Bindings) > 0 && devices[0].Bindings[0].RelayRouteReady
	})
	senderTransport.SetBlocked(true)
	receiverTransport.SetBlocked(true)
	waitUntil(t, 5*time.Second, "sender P2P disconnected", func() bool {
		devices, _ := sender.ListDevices(ctx)
		return len(devices) == 1 && len(devices[0].Bindings) > 0 && devices[0].Bindings[0].Connection != engineapi.Connected
	})

	waitGate := func(gate <-chan struct{}, description string) {
		t.Helper()
		select {
		case <-gate:
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for %s", description)
		}
	}
	capture := func(requestID, body string) engine.SubmissionResult {
		t.Helper()
		result, err := sender.CommitAutomaticText(ctx, engineapi.AutomaticTextRequest{
			RequestID: engineapi.RequestID(requestID), Text: body,
		})
		if err != nil || result.HistoryID == "" || result.OperationID == "" {
			t.Fatalf("capture %q: %+v, %v", requestID, result, err)
		}
		return result
	}
	submit := func(body string) engine.SubmissionResult {
		t.Helper()
		lease, err := sender.ImportContent(ctx, engineapi.ContentInput{
			Representations: []engineapi.RepresentationInput{{
				MIME: engine.MimeText, Size: int64(len(body)), Reader: strings.NewReader(body),
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = sender.ReleaseContent(ctx, lease.LeaseID) }()
		result, err := sender.CommitContent(ctx, engineapi.CommitRequest{
			RequestID: engineapi.RequestID(body), LeaseID: lease.LeaseID,
			DeviceIDs: []engineapi.DeviceID{engineapi.DeviceID(receiverID)},
		})
		if err != nil || result.OperationID == "" {
			t.Fatalf("send %q: %+v, %v", body, result, err)
		}
		return result
	}
	waitTarget := func(result engine.SubmissionResult, want engineapi.TargetState, label string) engine.TargetStatus {
		t.Helper()
		var target engine.TargetStatus
		waitUntil(t, 5*time.Second, label, func() bool {
			op, err := sender.GetOperation(ctx, result.OperationID)
			if err != nil || len(op.Targets) != 1 {
				return false
			}
			target = op.Targets[0]
			return target.State == want || op.Done()
		})
		if target.State != want {
			t.Fatalf("%s: got %+v, want %s", label, target, want)
		}
		return target
	}

	automatic := capture("automatic-in-flight", "automatic-in-flight")
	waitGate(uploadStarted, "first automatic upload to storage")

	const explicitText = "explicit-waits-for-cleanup"
	explicit := submit(explicitText)
	waitGate(uploadCancelled, "first automatic upload cancellation")
	waitGate(cleanupStarted, "sender cleanup request")

	rejected := capture("automatic-while-explicit-queued", "automatic-while-explicit-queued")
	waitTarget(rejected, engineapi.TargetSuperseded, "second automatic send superseded")
	waitTarget(explicit, engineapi.TargetQueued, "explicit send remains queued")
	close(releaseCleanup)

	waitTarget(automatic, engineapi.TargetSuperseded, "first automatic send superseded")
	target := waitTarget(explicit, engineapi.TargetSent, "explicit send delivered")
	if target.ReceiptStage != engineapi.ReceiptStageRelayStored || target.TransportRoute != engineapi.RouteRelay {
		t.Fatalf("expected explicit committed to Relay, got %+v", target)
	}
	waitForHistoryText(t, receiver, senderID, explicitText, 1)
	for _, id := range []engineapi.HistoryID{automatic.HistoryID, rejected.HistoryID} {
		if _, err := sender.GetItem(ctx, id); err != nil {
			t.Fatalf("automatic history %s: %v", id, err)
		}
	}
	t.Log("cancelled the active automatic upload and preserved the queued explicit send and both local captures")

	if err := receiver.SetRuntimeState(ctx, engineapi.RuntimeSuspended); err != nil {
		t.Fatal(err)
	}
	const offlineText = "stored-while-receiver-suspended"
	target = waitTarget(submit(offlineText), engineapi.TargetSent, "offline send stored")
	if target.ReceiptStage != engineapi.ReceiptStageRelayStored {
		t.Fatalf("expected offline Relay commit, got %+v", target)
	}
	if err := receiver.SetRuntimeState(ctx, engineapi.RuntimeActive); err != nil {
		t.Fatal(err)
	}
	waitForHistoryText(t, receiver, senderID, offlineText, 2)
	received, err := receiver.ListReceived(ctx)
	if err != nil || len(received) != 2 || received[0].DeliveryMode != engineapi.DeliveryCatchup {
		t.Fatalf("expected latest receipt from mailbox catch-up, got %+v, %v", received, err)
	}
	t.Log("published the offline send as catchup after receiver resume")

	senderTransport.SetBlocked(false)
	receiverTransport.SetBlocked(false)
	if err := sender.NotifyNetworkChanged(ctx); err != nil {
		t.Fatal(err)
	}
	if err := receiver.NotifyNetworkChanged(ctx); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 5*time.Second, "P2P reconnect before automatic body", func() bool {
		devices, _ := sender.ListDevices(ctx)
		return len(devices) == 1 && len(devices[0].Bindings) > 0 && devices[0].Bindings[0].Connection == engineapi.Connected
	})
	senderTransport.dialBlocked.Store(true)
	receiverTransport.dialBlocked.Store(true)
	bodyStarted := make(chan struct{})
	releaseBody := make(chan struct{})
	resumeBody := sync.OnceFunc(func() { close(releaseBody) })
	defer resumeBody()
	var observedBody atomic.Bool
	senderTransport.SetWriteHook(func(n int) {
		if n >= 16<<10 && observedBody.CompareAndSwap(false, true) {
			close(bodyStarted)
			<-releaseBody
		}
	})
	directAutomatic := capture("automatic-p2p-body", strings.Repeat("p2p-body", 8192))
	waitGate(bodyStarted, "automatic P2P body started")
	if active := waitTarget(directAutomatic, engineapi.TargetSending, "automatic send uses P2P"); active.TransportRoute != engineapi.RouteP2P {
		t.Fatalf("expected active automatic send over P2P, got %+v", active)
	}

	const recoveredExplicit = "explicit-recovers-after-p2p-cancel"
	afterDisconnect := submit(recoveredExplicit)
	target = waitTarget(afterDisconnect, engineapi.TargetQueued, "explicit queued behind the automatic send")
	if target.TransportRoute != "" {
		t.Fatalf("expected route selection to wait for the explicit send slot, got %+v", target)
	}
	waitUntil(t, 5*time.Second, "preempted body closes the P2P session", func() bool {
		devices, _ := sender.ListDevices(ctx)
		return len(devices) == 1 && len(devices[0].Bindings) > 0 && devices[0].Bindings[0].Connection != engineapi.Connected
	})
	resumeBody()
	waitTarget(directAutomatic, engineapi.TargetSuperseded, "P2P automatic send superseded")
	target = waitTarget(afterDisconnect, engineapi.TargetSent, "explicit recovered with Relay")
	if target.TransportRoute != engineapi.RouteRelay || target.ReceiptStage != engineapi.ReceiptStageRelayStored {
		t.Fatalf("expected explicit Relay receipt after session cancellation, got %+v", target)
	}
	// The cancelled P2P receive can hold the slot for five idle seconds.
	// Allow time after it yields for Relay catch-up and history commit.
	waitForHistoryTextWithin(t, receiver, senderID, recoveredExplicit, 3, 10*time.Second)
	t.Log("cancelled the P2P body and used Relay for the explicit send on the same operation")
}
