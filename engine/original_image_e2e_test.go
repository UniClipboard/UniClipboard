package engine_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/image/tiff"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/relayserver"
)

type originalImageReceipt struct {
	OriginalBytes int64  `json:"original_bytes"`
	SHA256        string `json:"sha256"`
	Direct        string `json:"direct_receipt"`
	Relay         string `json:"relay_receipt"`
	RelayBytes    int64  `json:"relay_upload_bytes"`
	RelayLimit    int64  `json:"relay_limit_bytes"`
}

func TestOriginalTIFFDirectAndRelayE2E(t *testing.T) {
	ctx := t.Context()
	file, err := os.Create(filepath.Join(t.TempDir(), "screenshot.tiff"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	pixels := image.NewNRGBA(image.Rect(0, 0, 4096, 4514))
	for y := range pixels.Rect.Dy() {
		for x := range pixels.Rect.Dx() {
			pixels.SetNRGBA(x, y, color.NRGBA{R: uint8(y), G: uint8(x / 64), B: uint8(y / 64), A: 255})
		}
	}
	if err := tiff.Encode(file, pixels, nil); err != nil {
		t.Fatal(err)
	}
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	size := info.Size()
	if size <= 64<<20 {
		t.Fatalf("fixture only has %d bytes, need to test above legacy cap", size)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil {
		t.Fatal(err)
	}
	digest := hex.EncodeToString(h.Sum(nil))

	relay := relayserver.New(relayserver.Config{})
	var uploadedBytes atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.ContentLength > 0 {
			uploadedBytes.Add(r.ContentLength)
		}
		relay.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(relay.Close)
	sendTransport, recvTransport := newToggleTransport(), newToggleTransport()
	const relayLimit = 2 << 20
	sender := startRelayTestEngine(t, "Original image sender", server.URL, true, relayLimit, sendTransport)
	receiver := startRelayTestEngine(t, "Original image receiver", server.URL, true, relayLimit, recvTransport)
	senderID, receiverID := pairAndConnect(t, sender, receiver)
	waitUntil(t, 5*time.Second, "relay route and direct connection", func() bool {
		devices, err := sender.ListDevices(ctx)
		return err == nil && len(devices) == 1 && devices[0].Bindings[0].RelayRouteReady &&
			devices[0].Bindings[0].Connection == engineapi.Connected
	})

	var localHistory engineapi.HistoryID
	var lease engineapi.ContentHandle
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	lease, err = sender.ImportContent(ctx, engineapi.ContentInput{Representations: []engineapi.RepresentationInput{{
		MIME: "image/tiff", Size: size, Reader: file,
	}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sender.ReleaseContent(ctx, lease.LeaseID) }()
	send := func(label string, route engineapi.TransportRoute, receipt engineapi.ReceiptStage) {
		t.Helper()
		var id engineapi.OperationID
		if localHistory == "" {
			result, err := sender.CommitContent(ctx, engineapi.CommitRequest{
				RequestID: engineapi.RequestID(label), LeaseID: lease.LeaseID, DeviceIDs: []engineapi.DeviceID{engineapi.DeviceID(receiverID)},
			})
			if err != nil || result.SyncDisposition != engineapi.SyncQueued {
				t.Fatalf("%s submission: %v (%s)", label, err, result.SyncDisposition)
			}
			id, localHistory = result.OperationID, result.HistoryID
		} else {
			result, err := sender.SendHistory(ctx, engineapi.SendHistoryRequest{
				RequestID: engineapi.RequestID(label), HistoryID: localHistory, DeviceIDs: []engineapi.DeviceID{engineapi.DeviceID(receiverID)},
			})
			if err != nil {
				t.Fatal(err)
			}
			id = result.OperationID
		}
		var op engine.Operation
		waitUntil(t, 20*time.Second, "final "+label, func() bool {
			op, err = sender.GetOperation(ctx, id)
			return err == nil && op.Done() && len(op.Targets) == 1
		})
		target := op.Targets[0]
		if target.State != engineapi.TargetSent || target.TransportRoute != route || target.ReceiptStage != receipt {
			t.Fatalf("%s state=%s, route=%s, receipt=%s, error=%v", label, target.State, target.TransportRoute, target.ReceiptStage, target.Error)
		}
	}
	verify := func(previous engineapi.HistoryID) engineapi.HistoryID {
		t.Helper()
		var item engineapi.HistoryItem
		waitUntil(t, 20*time.Second, "received original image", func() bool {
			page, err := receiver.ListHistory(ctx, engineapi.ListHistoryRequest{Limit: 20})
			if err != nil {
				return false
			}
			for _, candidate := range page.Items {
				if candidate.Origin.DeviceID == engineapi.DeviceID(senderID) && candidate.ID != previous {
					item = candidate
					return true
				}
			}
			return false
		})
		if item.Kind != engineapi.HistoryImage || len(item.Parts) != 1 || item.Parts[0].MIME != "image/tiff" || item.Parts[0].Size != size {
			t.Fatalf("received item does not preserve original image metadata: kind=%s parts=%v", item.Kind, item.Parts)
		}
		retained, err := receiver.RetainHistoryContent(ctx, item.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = receiver.ReleaseContent(ctx, retained.LeaseID) }()
		body, err := receiver.ReadContent(ctx, retained.LeaseID, retained.Content.Parts[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = body.Close() }()
		h := sha256.New()
		got, err := io.Copy(h, body)
		if err != nil || got != size || hex.EncodeToString(h.Sum(nil)) != digest {
			t.Fatalf("restored bytes differ: size=%d error=%v", got, err)
		}
		return item.ID
	}
	send("original-tiff-direct", engineapi.RouteP2P, engineapi.ReceiptStageRemoteReceived)
	directID := verify("")
	direct, err := receiver.GetItem(ctx, directID)
	if err != nil {
		t.Fatal(err)
	}
	if err := receiver.DeleteItem(ctx, engineapi.DeleteItemRequest{ID: directID, ExpectedRevision: direct.Revision}); err != nil {
		t.Fatal(err)
	}
	sendTransport.SetBlocked(true)
	recvTransport.SetBlocked(true)
	waitUntil(t, 5*time.Second, "receiver direct connection closed", func() bool {
		devices, err := sender.ListDevices(ctx)
		return err == nil && len(devices) == 1 && devices[0].Bindings[0].Connection != engineapi.Connected
	})
	send("original-tiff-relay", engineapi.RouteRelay, engineapi.ReceiptStageRelayStored)
	verify(directID)
	receipt := originalImageReceipt{
		OriginalBytes: size, SHA256: digest,
		Direct: string(engineapi.ReceiptStageRemoteReceived), Relay: string(engineapi.ReceiptStageRelayStored),
		RelayBytes: uploadedBytes.Load(), RelayLimit: relayLimit,
	}
	if receipt.RelayBytes <= 0 || receipt.RelayBytes >= relayLimit {
		t.Fatalf("expected a compressed Relay upload below %d bytes, got %d", relayLimit, receipt.RelayBytes)
	}
	raw, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("original image receipt %s", raw)
	if out := os.Getenv("UNIC_ORIGINAL_IMAGE_E2E_RECEIPT"); out != "" {
		if err := os.WriteFile(out, append(raw, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
