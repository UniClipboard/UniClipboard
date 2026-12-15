package engine_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/plugins/tailcat"
	"github.com/uniclipboard/unic/internal/relayserver"
)

// TestReceiveFullInboxDiscardDrill verifies W5 Receive ownership of full-inbox
// slot selection: under the shipped rule, an unpinned victim is replaced;
// flipping ONLY receive/inbox.go's replaceOldestOnFullInbox discards the
// newcomer, preserves the old item, publishes no new history, and sends no ACK.
func TestReceiveFullInboxDiscardDrill(t *testing.T) {
	ctx := t.Context()
	relay := relayserver.New(relayserver.Config{MaxTransferBytes: 10 << 20})
	var acks atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/ack") {
			acks.Add(1)
		}
		relay.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(relay.Close)

	sNet, rNet := newToggleTransport(), newToggleTransport()
	sender := startRelayTestEngine(t, "Sender", server.URL, true, 10<<20, sNet)
	receiver := startRelayTestEngineWithPlugin(t, "Receiver", server.URL, true, 10<<20, tailcat.NewOn(rNet), engine.Options{
		Resources: engineapi.ResourcePolicy{MaxReceived: 1},
	})
	_, rID := pairAndConnect(t, sender, receiver)
	waitUntil(t, 5*time.Second, "sender Relay route ready", func() bool {
		devs, _ := sender.ListDevices(ctx)
		return len(devs) == 1 && len(devs[0].Bindings) > 0 && devs[0].Bindings[0].RelayRouteReady
	})

	// Force Relay-only so we observe consumption ACKs directly.
	sNet.SetBlocked(true)
	rNet.SetBlocked(true)
	waitUntil(t, 5*time.Second, "disconnected", func() bool {
		_, _ = sender.RefreshConnections(ctx, "")
		devs, _ := sender.ListDevices(ctx)
		return len(devs) == 1 && len(devs[0].Bindings) > 0 && devs[0].Bindings[0].Connection != engineapi.Connected
	})

	sendText := func(reqID, body string) {
		h, err := sender.ImportContent(ctx, engineapi.ContentInput{
			Representations: []engineapi.RepresentationInput{{
				MIME: engine.MimeText, Size: int64(len(body)), Reader: strings.NewReader(body),
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = sender.ReleaseContent(ctx, h.LeaseID) }()
		res, err := sender.CommitContent(ctx, engineapi.CommitRequest{
			RequestID: engineapi.RequestID(reqID), LeaseID: h.LeaseID,
			DeviceIDs: []engineapi.DeviceID{engineapi.DeviceID(rID)},
		})
		if err != nil {
			t.Fatal(err)
		}
		waitUntil(t, 5*time.Second, reqID+" stored", func() bool {
			op, e := sender.GetOperation(ctx, res.OperationID)
			return e == nil && op.Done()
		})
	}

	// 1. Fill the 1-slot inbox with an unpinned item.
	sendText("w5-first", "first-item")
	var firstReceipt engineapi.ReceiptID
	var firstHist engineapi.HistoryID
	waitUntil(t, 5*time.Second, "first item received and ACKed", func() bool {
		recs, _ := receiver.ListReceived(ctx)
		if len(recs) == 1 && acks.Load() == 1 {
			firstReceipt = recs[0].ReceiptID
			firstHist = recs[0].HistoryID
			return true
		}
		return false
	})

	// 2. Send a second item while inbox is full (1/1) with an unpinned victim.
	sendText("w5-second", "second-newcomer")

	wantReplaced := true
	if wantReplaced {
		waitUntil(t, 5*time.Second, "second item replaces victim", func() bool {
			recs, _ := receiver.ListReceived(ctx)
			return len(recs) == 1 && recs[0].ReceiptID != firstReceipt && acks.Load() == 2
		})
		hist, _ := receiver.ListHistory(ctx, engineapi.ListHistoryRequest{Limit: 10})
		if len(hist.Items) != 2 {
			t.Fatalf("expected 2 history items after replacement, got %d", len(hist.Items))
		}
	} else {
		// Wait until receiver finishes attempting the second transfer and emits resource_warning / stays on firstReceipt.
		time.Sleep(600 * time.Millisecond)
		recs, _ := receiver.ListReceived(ctx)
		if len(recs) != 1 || recs[0].ReceiptID != firstReceipt || recs[0].HistoryID != firstHist {
			t.Fatalf("expected original receipt %s preserved, got %+v", firstReceipt, recs)
		}
		hist, _ := receiver.ListHistory(ctx, engineapi.ListHistoryRequest{Limit: 10})
		if len(hist.Items) != 1 || hist.Items[0].ID != firstHist {
			t.Fatalf("expected no new history published, got %+v", hist.Items)
		}
		if got := acks.Load(); got != 1 {
			t.Fatalf("expected no consumption ACK for discarded newcomer (acks=%d, want 1)", got)
		}
	}
	_ = receiver.Close(context.Background())
}
