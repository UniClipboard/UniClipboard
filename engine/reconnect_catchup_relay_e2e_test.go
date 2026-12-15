package engine_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/relayserver"
)

func TestReconnectCatchupOverlappingRelayE2E(t *testing.T) {
	ctx := t.Context()
	var checks []string
	t.Cleanup(func() {
		receipt, err := json.MarshalIndent(map[string]any{
			"passed": !t.Failed(),
			"checks": checks,
			"scope":  "two paired Engines, authenticated loopback sessions, local Relay HTTP and gated object download",
			"replay": "go test -race ./engine -run '^TestReconnectCatchupOverlappingRelayE2E$' -count=1 -v -artifacts",
		}, "", "  ")
		if err != nil {
			t.Error(err)
			return
		}
		if err := os.WriteFile(filepath.Join(t.ArtifactDir(), "reconnect-catchup-overlapping-relay.json"), receipt, 0o600); err != nil {
			t.Error(err)
		}
	})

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
	receiver := startRelayTestEngine(t, "Receiver", server.URL, true, 10<<20, recvNet)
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
	const body = "synthetic original and reconnect copy"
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
	checks = append(checks, "original automatic clipboard send was stored in Relay and its receiver download was held")

	sendNet.SetBlocked(false)
	recvNet.SetBlocked(false)
	for _, peer := range []*engine.Engine{sender, receiver} {
		if err := peer.NotifyNetworkChanged(ctx); err != nil {
			t.Fatal(err)
		}
	}
	waitCatchupPeer(t, receiver, senderID, true)
	waitForHistoryText(t, receiver, senderID, body, 1)
	checks = append(checks, "reconnect committed one matching history item while the original Relay download remained blocked")

	releaseDownload()
	waitUntil(t, 5*time.Second, "late original Relay download was deduplicated and cleared", func() bool {
		page, err := receiver.ListAuditTraces(ctx, engineapi.AuditListQuery{ReasonCode: "deduplicated"})
		return err == nil && len(page.Traces) == 1 && relay.ActiveTransferCount() == 0
	})
	history := waitForHistoryText(t, receiver, senderID, body, 1)
	checks = append(checks, "late original Relay delivery was audited as a duplicate, cleared from the inbox and never committed a second history item")

	waitUntil(t, 5*time.Second, "unchanged receiver can apply the catch-up", func() bool {
		rows, err := receiver.ListReceived(ctx)
		return err == nil && len(rows) == 1 && rows[0].HistoryID == history && !rows[0].AutoApplySuperseded
	})
	if _, err := receiver.ObserveClipboard(ctx, engineapi.Observation{
		Epoch: receiverEpoch, Mode: engineapi.ObserveChange, Sequence: 2,
	}); err != nil {
		t.Fatal(err)
	}
	const deferStep = "use.apply_deferred:skipped:local_clipboard_changed"
	waitUntil(t, 5*time.Second, "clipboard change records one deferral before listing receipts", func() bool {
		return countAuditSteps(catchupApplyEvidence(ctx, receiver, history), deferStep) == 1
	})
	for range 2 {
		rows, err := receiver.ListReceived(ctx)
		if err != nil || len(rows) != 1 || !rows[0].AutoApplySuperseded {
			t.Fatalf("late clipboard change should leave the catch-up available for manual application: %v", err)
		}
	}
	if steps := catchupApplyEvidence(ctx, receiver, history); countAuditSteps(steps, deferStep) != 1 {
		t.Fatalf("listing receipts should leave the deferral unchanged: %v", steps)
	}
	checks = append(checks, "a later clipboard observation deferred an eligible receipt exactly once before any list request")
}

func countAuditSteps(steps []string, want string) int {
	count := 0
	for _, step := range steps {
		if step == want {
			count++
		}
	}
	return count
}
