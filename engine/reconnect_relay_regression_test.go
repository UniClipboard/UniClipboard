package engine_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/plugins/tailcat"
	"github.com/uniclipboard/unic/internal/relayserver"
	"github.com/uniclipboard/unic/plugin"
)

func TestCatchupTemporaryReceiptRetainsRelayCopy(t *testing.T) {
	ctx := t.Context()

	relay := relayserver.New(relayserver.Config{MaxTransferBytes: 10 << 20})
	downloadStarted, downloadGate := make(chan struct{}), make(chan struct{})
	markDownload := sync.OnceFunc(func() { close(downloadStarted) })
	releaseDownload := sync.OnceFunc(func() { close(downloadGate) })
	defer releaseDownload()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/_s3/") {
			markDownload()
			select {
			case <-downloadGate:
			case <-r.Context().Done():
				return
			}
		}
		relay.ServeHTTP(w, r)
	}))
	t.Cleanup(relay.Close)
	t.Cleanup(server.Close)

	sendNet, recvNet := newToggleTransport(), newToggleTransport()
	sender := startRelayTestEngine(t, "Sender", server.URL, true, 10<<20, sendNet)
	receiver := openTransientCatchupReceiver(t, server.URL, recvNet)
	const receiverEpoch = "test-catchup-receiver"
	if _, err := receiver.ObserveClipboard(ctx, engineapi.Observation{
		Epoch: receiverEpoch, Mode: engineapi.ObserveBaseline, Sequence: 1,
	}); err != nil {
		t.Fatal(err)
	}
	senderID, receiverID := pairAndConnect(t, sender, receiver)
	waitCatchupPeer(t, receiver, senderID, true)
	waitUntil(t, 5*time.Second, "sender Relay route ready", func() bool {
		devices, err := sender.ListDevices(ctx)
		return err == nil && len(devices) == 1 && len(devices[0].Bindings) == 1 && devices[0].Bindings[0].RelayRouteReady
	})

	sendNet.SetBlocked(true)
	recvNet.SetBlocked(true)
	waitCatchupPeer(t, sender, receiverID, false)
	waitCatchupPeer(t, receiver, senderID, false)
	const body = "transient-receipt"
	_, err := sender.ObserveClipboard(ctx, engineapi.Observation{Epoch: "test-catchup-relay", Mode: engineapi.ObserveBaseline, Sequence: 1})
	if err != nil {
		t.Fatal(err)
	}
	content, err := sender.ImportContent(ctx, engineapi.ContentInput{Representations: []engineapi.RepresentationInput{
		{MIME: engine.MimeText, Size: int64(len(body)), Reader: strings.NewReader(body)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sender.ReleaseContent(ctx, content.LeaseID) }()
	observation, err := sender.ObserveClipboard(ctx, engineapi.Observation{
		Epoch: "test-catchup-relay", Mode: engineapi.ObserveChange, Sequence: 2, LeaseID: content.LeaseID,
	})
	if err != nil || observation.OperationID == "" {
		t.Fatalf("offline clipboard capture did not queue: %v", err)
	}
	waitUntil(t, 5*time.Second, "Relay stored the original clipboard capture", func() bool {
		op, err := sender.GetOperation(ctx, observation.OperationID)
		return err == nil && op.Done() && len(op.Targets) == 1 && op.Targets[0].ReceiptStage == engineapi.ReceiptStageRelayStored
	})
	select {
	case <-downloadStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("receiver did not start downloading the original Relay object")
	}
	sendNet.SetBlocked(false)
	recvNet.SetBlocked(false)
	for _, peer := range []*engine.Engine{sender, receiver} {
		if err := peer.NotifyNetworkChanged(ctx); err != nil {
			t.Fatal(err)
		}
	}
	waitCatchupPeer(t, receiver, senderID, true)
	waitUntil(t, 5*time.Second, "P2P catch-up produces only a temporary receipt", func() bool {
		rows, err := receiver.ListReceived(ctx)
		return err == nil && len(rows) == 1 && rows[0].HistoryID == ""
	})
	releaseDownload()
	waitUntil(t, 5*time.Second, "Relay duplicate is processed", func() bool {
		traces, err := receiver.ListAuditTraces(ctx, engineapi.AuditListQuery{ReasonCode: "deduplicated"})
		return err == nil && len(traces.Traces) == 1
	})
	if err := receiver.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if n := relay.ActiveTransferCount(); n != 1 {
		t.Fatalf("a temporary catch-up has no history commit; Relay pending transfers=%d, want 1 until TTL", n)
	}
}

func openTransientCatchupReceiver(t *testing.T, relayURL string, network *toggleTransport) *engine.Engine {
	t.Helper()
	s := engine.DefaultSettings()
	s.DeviceName = "Receiver"
	s.Sync.LanDirect.Enabled = false
	s.Sync.Relay = engineapi.RelaySyncSettings{Enabled: true, URL: relayURL, MaxBytes: 10 << 20}
	eng, err := engine.New(context.Background(), engine.Options{Audit: &engineapi.AuditOptions{Enabled: true},
		DataDir: t.TempDir(), Settings: s,
		Plugins: []engineapi.PluginInstance{
			{Plugin: tailcat.NewOn(network), Builtin: true},
			{Plugin: relayTransientProcessor{}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close(context.Background()) })
	if err := eng.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	return eng
}

// Check that the review test exercises the same processor capability as the ordinary buffer test.
var _ plugin.Processor = relayTransientProcessor{}
