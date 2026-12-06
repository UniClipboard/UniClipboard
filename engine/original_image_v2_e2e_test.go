package engine_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/internal/relayserver"
)

type originalImageV2Receipt struct {
	MIME          string `json:"mime"`
	SourceBytes   int    `json:"source_bytes"`
	SHA256        string `json:"sha256"`
	Kind          string `json:"kind"`
	DirectReceipt string `json:"direct_receipt"`
	RelayReceipt  string `json:"relay_receipt"`
}

// TestOriginalImageV2DirectAndRelayE2E exercises real Engine admission,
// history, direct peer receipt, offline Relay delivery, and retained-byte
// export for every new original-image format.
func TestOriginalImageV2DirectAndRelayE2E(t *testing.T) {
	fixtures := []struct {
		name, mime, file, sha256 string
	}{
		{"GIF", "image/gif", "animation.gif", "5dcd8ff1b5f50b22e905997e06e8495175b529e8ffc8f5ddea5823b4922cd193"},
		{"WebP", "image/webp", "animation.webp", "3bc4e476bd7fc7a376b41e631c8123864b2bd0f422dbad91ea78db115256d50e"},
		{"HEIC", "image/heic", "still.heic", "e8e6957ff26a95f03f6b691358cf126658a9e907901c73bab5fd690f0b9a2296"},
		{"HEIF", "image/heif", "still.heif", "4ab29d3bba5b9d57071be43cf83f0cc836caef29ba4519ea8bc5db52cdd10178"},
	}
	receipts := make([]originalImageV2Receipt, 0, len(fixtures))
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			ctx := t.Context()
			encoded, err := os.ReadFile(filepath.Join("testdata", "original-image-v2", fixture.file))
			if err != nil {
				t.Fatal(err)
			}
			digest := sha256.Sum256(encoded)
			if hex.EncodeToString(digest[:]) != fixture.sha256 {
				t.Fatal("the synthetic source fixture changed")
			}

			relay := relayserver.New(relayserver.Config{})
			server := httptest.NewServer(http.HandlerFunc(relay.ServeHTTP))
			t.Cleanup(server.Close)
			t.Cleanup(relay.Close)
			sendTransport, recvTransport := newToggleTransport(), newToggleTransport()
			sender := startRelayTestEngine(t, "v2 sender", server.URL, true, 2<<20, sendTransport)
			receiver := startRelayTestEngine(t, "v2 receiver", server.URL, true, 2<<20, recvTransport)
			senderID, receiverID := pairAndConnect(t, sender, receiver)
			waitUntil(t, 5*time.Second, "v2 relay route", func() bool {
				devices, err := sender.ListDevices(ctx)
				return err == nil && len(devices) == 1 && devices[0].Bindings[0].RelayRouteReady
			})

			lease, err := sender.ImportContent(ctx, engine.ContentInput{
				Representations: []engine.RepresentationInput{{MIME: fixture.mime, Size: int64(len(encoded)), Reader: bytes.NewReader(encoded)}},
			})
			if err != nil {
				t.Fatalf("import %s: %v", fixture.mime, err)
			}
			defer func() { _ = sender.ReleaseContent(ctx, lease.LeaseID) }()
			commit, err := sender.CommitContent(ctx, engine.CommitRequest{
				RequestID: engine.RequestID("v2-direct-" + fixture.name), LeaseID: lease.LeaseID,
				DeviceIDs: []engine.DeviceID{engine.DeviceID(receiverID)},
			})
			if err != nil || commit.SyncDisposition != engine.SyncQueued {
				t.Fatalf("direct commit: %v (%s)", err, commit.SyncDisposition)
			}
			checkOriginalV2History(t, sender, commit.HistoryID, fixture.mime, fixture.sha256, len(encoded))
			checkOriginalV2Operation(t, sender, commit.OperationID, engine.RouteP2P, engine.ReceiptStageRemoteReceived)
			directID := findOriginalV2Received(t, receiver, engine.DeviceID(senderID), "")
			checkOriginalV2History(t, receiver, directID, fixture.mime, fixture.sha256, len(encoded))

			item, err := receiver.GetItem(ctx, directID)
			if err != nil {
				t.Fatal(err)
			}
			if err := receiver.DeleteItem(ctx, engine.DeleteItemRequest{ID: directID, ExpectedRevision: item.Revision}); err != nil {
				t.Fatal(err)
			}
			sendTransport.SetBlocked(true)
			recvTransport.SetBlocked(true)
			waitUntil(t, 5*time.Second, "direct session closed", func() bool {
				devices, err := sender.ListDevices(ctx)
				return err == nil && len(devices) == 1 && devices[0].Bindings[0].Connection != engine.Connected
			})
			resent, err := sender.SendHistory(ctx, engine.SendHistoryRequest{
				RequestID: engine.RequestID("v2-relay-" + fixture.name), HistoryID: commit.HistoryID,
				DeviceIDs: []engine.DeviceID{engine.DeviceID(receiverID)},
			})
			if err != nil {
				t.Fatal(err)
			}
			checkOriginalV2Operation(t, sender, resent.OperationID, engine.RouteRelay, engine.ReceiptStageRelayStored)
			relayID := findOriginalV2Received(t, receiver, engine.DeviceID(senderID), directID)
			checkOriginalV2History(t, receiver, relayID, fixture.mime, fixture.sha256, len(encoded))

			receipts = append(receipts, originalImageV2Receipt{
				MIME: fixture.mime, SourceBytes: len(encoded), SHA256: fixture.sha256,
				Kind: string(engine.HistoryImage), DirectReceipt: string(engine.ReceiptStageRemoteReceived),
				RelayReceipt: string(engine.ReceiptStageRelayStored),
			})
		})
	}
	if t.Failed() {
		return
	}
	raw, err := json.Marshal(receipts)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("original image v2 receipt %s", raw)
	if out := os.Getenv("UNIC_ORIGINAL_IMAGE_V2_E2E_RECEIPT"); out != "" {
		if err := os.WriteFile(out, append(raw, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func checkOriginalV2Operation(t *testing.T, e *engine.Engine, id engine.OperationID, route engine.TransportRoute, stage engine.ReceiptStage) {
	t.Helper()
	var op engine.Operation
	waitUntil(t, 20*time.Second, "original image v2 operation", func() bool {
		var err error
		op, err = e.GetOperation(t.Context(), id)
		return err == nil && op.Done() && len(op.Targets) == 1
	})
	if op.Targets[0].State != engine.TargetSent || op.Targets[0].TransportRoute != route || op.Targets[0].ReceiptStage != stage {
		t.Fatalf("target state=%s route=%s receipt=%s error=%v", op.Targets[0].State, op.Targets[0].TransportRoute, op.Targets[0].ReceiptStage, op.Targets[0].Error)
	}
}

func findOriginalV2Received(t *testing.T, e *engine.Engine, source engine.DeviceID, previous engine.HistoryID) engine.HistoryID {
	t.Helper()
	var id engine.HistoryID
	waitUntil(t, 20*time.Second, "original image v2 receive", func() bool {
		page, err := e.ListHistory(t.Context(), engine.ListHistoryRequest{Limit: 20})
		if err != nil {
			return false
		}
		for _, item := range page.Items {
			if item.Origin.DeviceID == source && item.ID != previous {
				id = item.ID
				return true
			}
		}
		return false
	})
	return id
}

func checkOriginalV2History(t *testing.T, e *engine.Engine, id engine.HistoryID, mime, digest string, size int) {
	t.Helper()
	item, err := e.GetItem(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if item.Kind != engine.HistoryImage || len(item.Parts) != 1 || item.Parts[0].MIME != mime || item.Parts[0].Size != int64(size) {
		t.Fatalf("image metadata changed: kind=%s parts=%v", item.Kind, item.Parts)
	}
	lease, err := e.RetainHistoryContent(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e.ReleaseContent(t.Context(), lease.LeaseID) }()
	body, err := e.ReadContent(t.Context(), lease.LeaseID, lease.Content.Parts[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = body.Close() }()
	hash := sha256.New()
	count, err := io.Copy(hash, body)
	if err != nil || count != int64(size) || hex.EncodeToString(hash.Sum(nil)) != digest {
		t.Fatalf("history bytes changed: size=%d error=%v", count, err)
	}
}
