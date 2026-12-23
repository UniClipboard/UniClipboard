package engine_test

import (
	"context"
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
	"github.com/uniclipboard/unic/internal/clipboardintegration"
	"github.com/uniclipboard/unic/internal/plugins/tailcat"
	"github.com/uniclipboard/unic/internal/relayserver"
	"github.com/uniclipboard/unic/internal/testboard"
)

func TestAutomaticClipboardIgnoresStaleReceiptFromAnotherPeerE2E(t *testing.T) {
	ctx := t.Context()
	var steps []string
	record := func(step string) {
		steps = append(steps, step)
		t.Log(step)
	}
	t.Cleanup(func() {
		receipt, err := json.MarshalIndent(map[string]any{
			"passed": !t.Failed(),
			"steps":  steps,
			"scope":  "three Engine profiles, local Relay, real clipboard adapter with directory board",
			"replay": "go test -race ./engine -run '^TestAutomaticClipboardIgnoresStaleReceiptFromAnotherPeerE2E$' -count=1 -v -artifacts",
		}, "", "  ")
		if err != nil {
			t.Error(err)
			return
		}
		if err := os.WriteFile(filepath.Join(t.ArtifactDir(), "clipboard-peer-order.json"), receipt, 0o600); err != nil {
			t.Error(err)
		}
	})

	relay := relayserver.New(relayserver.Config{})
	downloadStarted := make(chan struct{})
	downloadHeld := sync.OnceFunc(func() { close(downloadStarted) })
	downloadGate := make(chan struct{})
	releaseDownload := sync.OnceFunc(func() { close(downloadGate) })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/_s3/") {
			downloadHeld()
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
	t.Cleanup(releaseDownload)

	senderNetwork, receiverNetwork := newToggleTransport(), newToggleTransport()
	sender := startRelayTestEngine(t, "First sender", server.URL, true, 10<<20, senderNetwork)
	receiver := startRelayTestEngineWithPlugin(t, "Receiver", server.URL, true, 10<<20, tailcat.NewOn(receiverNetwork), engine.Options{
		HostCapabilities: engineapi.HostCapabilities{
			ReadFormats: []string{engine.MimeText}, WriteFormats: []string{engine.MimeText},
			Observe: engineapi.AbilityAvailable, Apply: engineapi.AbilityAvailable,
		},
	})
	other := startRelayTestEngine(t, "Other sender", server.URL, true, 10<<20, newToggleTransport())
	senderID, receiverID := pairAndConnect(t, sender, receiver)
	otherID, _ := pairAndConnect(t, other, receiver)
	waitUntil(t, 5*time.Second, "sender Relay route", func() bool {
		devices, err := sender.ListDevices(ctx)
		return err == nil && len(devices) == 1 && len(devices[0].Bindings) > 0 && devices[0].Bindings[0].RelayRouteReady
	})
	send := func(source *engine.Engine, body string, route engineapi.TransportRoute, receipt engineapi.ReceiptStage) {
		t.Helper()
		content, err := source.ImportContent(ctx, engineapi.ContentInput{Representations: []engineapi.RepresentationInput{
			{MIME: engine.MimeText, Size: int64(len(body)), Reader: strings.NewReader(body)},
		}})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = source.ReleaseContent(ctx, content.LeaseID) }()
		result, err := source.CommitContent(ctx, engineapi.CommitRequest{
			RequestID: engineapi.RequestID(body), LeaseID: content.LeaseID, DeviceIDs: []engineapi.DeviceID{engineapi.DeviceID(receiverID)},
		})
		if err != nil {
			t.Fatal(err)
		}
		var targets []engine.TargetStatus
		waitUntil(t, 8*time.Second, body+" send", func() bool {
			op, err := source.GetOperation(ctx, result.OperationID)
			targets = op.Targets
			return err == nil && op.Done()
		})
		if len(targets) != 1 || targets[0].TransportRoute != route || targets[0].ReceiptStage != receipt {
			t.Fatalf("%s: expected %s / %s, got %+v", body, route, receipt, targets)
		}
	}

	const older, newer, otherText = "peer-order-A", "peer-order-C", "peer-order-D"
	senderNetwork.SetBlocked(true)
	if err := receiver.SetRuntimeState(ctx, engineapi.RuntimeSuspended); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 5*time.Second, "sender offline with Relay ready", func() bool {
		devices, err := sender.ListDevices(ctx)
		return err == nil && len(devices) == 1 && len(devices[0].Bindings) > 0 &&
			devices[0].Bindings[0].RelayRouteReady && devices[0].Bindings[0].Connection != engineapi.Connected
	})
	send(sender, older, engineapi.RouteRelay, engineapi.ReceiptStageRelayStored)
	record("A stored on Relay before either P2P send")

	senderNetwork.SetBlocked(false)
	if err := receiver.SetRuntimeState(ctx, engineapi.RuntimeActive); err != nil {
		t.Fatal(err)
	}
	if err := sender.NotifyNetworkChanged(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-downloadStarted:
	case <-time.After(8 * time.Second):
		t.Fatal("Relay download of A did not start")
	}
	for _, source := range []*engine.Engine{sender, other} {
		waitUntil(t, 5*time.Second, "P2P reconnected", func() bool {
			devices, err := source.ListDevices(ctx)
			return err == nil && len(devices) == 1 && len(devices[0].Bindings) > 0 && devices[0].Bindings[0].Connection == engineapi.Connected
		})
	}

	boardDir := t.TempDir()
	// Exercise receipt notification and resume reconciliation without a polling fallback.
	adapter := clipboardintegration.New(clipboardintegration.Local{Engine: receiver}, testboard.Dir(boardDir), time.Hour, nil)
	adapter.Initialize(ctx)
	startAdapter := func() func() {
		runCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); adapter.Run(runCtx) }()
		stop := sync.OnceFunc(func() { cancel(); <-done })
		t.Cleanup(stop)
		return stop
	}
	waitClipboard := func(text string) {
		t.Helper()
		waitUntil(t, 4*time.Second, "clipboard to contain "+text, func() bool {
			got, err := os.ReadFile(filepath.Join(boardDir, "text"))
			return err == nil && string(got) == text
		})
	}
	stopAfterC := startAdapter()
	send(sender, newer, engineapi.RouteP2P, engineapi.ReceiptStageRemoteReceived)
	waitClipboard(newer)
	waitUntil(t, 4*time.Second, "C applied and dismissed", func() bool {
		receipts, err := receiver.ListReceived(ctx)
		return err == nil && len(receipts) == 0
	})
	stopAfterC()
	record("C applied over P2P and dismissed; adapter paused without restarting the receiver")

	send(other, otherText, engineapi.RouteP2P, engineapi.ReceiptStageRemoteReceived)
	waitForHistoryText(t, receiver, otherID, otherText, 2)
	releaseDownload()
	waitForHistoryText(t, receiver, senderID, older, 3)
	receipts, err := receiver.ListReceived(ctx)
	if err != nil || len(receipts) != 2 || !receipts[0].AutoApplySuperseded || receipts[0].PeerID != engineapi.DeviceID(senderID) ||
		receipts[0].ApplyState != engineapi.ApplyAvailable || receipts[1].AutoApplySuperseded || receipts[1].PeerID != engineapi.DeviceID(otherID) {
		t.Fatalf("expected stale A at the head and eligible D next, got %+v (%v)", receipts, err)
	}
	record("late A remains in history and is first in received order; the other device's D is eligible")

	startAdapter()
	waitClipboard(otherText)
	waitUntil(t, 4*time.Second, "D applied and A retained", func() bool {
		remaining, err := receiver.ListReceived(ctx)
		return err == nil && len(remaining) == 1 && remaining[0].ReceiptID == receipts[0].ReceiptID && remaining[0].ApplyState == engineapi.ApplyAvailable
	})
	record("D applied to the clipboard; A remains available for manual apply")
}
