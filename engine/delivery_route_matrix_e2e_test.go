//go:build unic_e2e

package engine_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/localcontent"
	"github.com/uniclipboard/unic/internal/plugins/tailcat"
	"github.com/uniclipboard/unic/internal/relayserver"
	"github.com/uniclipboard/unic/plugin/rpc"
)

type deliveryRow struct {
	name, mime   string
	size         int
	relayLimit   int64
	manual       bool
	networkLimit int64
	want         [5]api.TransportRoute
}

// Each cell has fresh grants, profiles, sockets, content and Relay counters.
// The reported path is controlled. Pairing, probes, payloads and receipts use
// the real protocols over loopback TCP, an approved LAN and a local Relay.
func TestDeliveryRouteMatrix(t *testing.T) {
	const (
		lan   = api.RouteLANDirect
		p2p   = api.RouteP2P
		relay = api.RouteRelay
	)
	columns := [...]string{"lan", "direct", "derp-relay", "derp-only", "offline"}
	eligible := [5]api.TransportRoute{lan, p2p, relay, p2p, relay}
	overRelay := [5]api.TransportRoute{lan, p2p, p2p, p2p, ""}
	for _, row := range []deliveryRow{
		{"01-short-text", engine.MimeText, 128, 16 << 20, false, 0, eligible},
		{"02-long-text", engine.MimeText, 6400, 16 << 20, false, 0, eligible},
		{"03-text-over-relay", engine.MimeText, 96 << 10, 64 << 10, true, 0, overRelay},
		{"04-small-png", engine.MimePNG, 16, 16 << 20, false, 0, eligible},
		{"05-large-png", engine.MimePNG, 384, 16 << 20, false, 0, eligible},
		{"06-png-over-relay", engine.MimePNG, 384, 64 << 10, true, 0, overRelay},
		// A JPEG-only view is filtered by the LAN backend before probes race.
		{"07-original", engine.MimeJPEG, 384, 16 << 20, true, 0, [5]api.TransportRoute{p2p, p2p, relay, p2p, relay}},
		{"08-original-over-relay", engine.MimeJPEG, 384, 64 << 10, true, 0, [5]api.TransportRoute{p2p, p2p, p2p, p2p, ""}},
		{"09-small-file", "", 10 << 10, 16 << 20, true, 0, eligible},
		{"10-large-file", "", 10 << 20, 16 << 20, true, 0, eligible},
		{"11-file-over-relay", "", 1 << 20, 64 << 10, true, 0, overRelay},
		{"12-explicit-over-network", "", (64 << 10) + 1, 16 << 20, true, 64 << 10, [5]api.TransportRoute{lan, "", "", "", ""}},
		{"13-automatic-over-network", "", (64 << 10) + 1, 16 << 20, false, 64 << 10, [5]api.TransportRoute{}},
	} {
		for i, column := range columns {
			t.Run(row.name+"/"+column, func(t *testing.T) {
				if (column == "lan" || row.manual && row.networkLimit != 0) && os.Getenv("UNIC_LAN_E2E") != "1" {
					t.Skip("set UNIC_LAN_E2E=1 on a host with a private LAN interface")
				}
				data := matrixPayload(t, row.mime, row.size)
				if (int64(len(data)) > row.relayLimit) != (row.relayLimit == 64<<10) ||
					row.mime == engine.MimePNG && (len(data) <= 32<<10) != (row.size == 16) {
					t.Fatalf("fixture is outside its size class: bytes=%d", len(data))
				}
				f := newDeliveryPair(t, column, row, nil)
				f.deliver(t, data, row, row.want[i])
			})
		}
	}
}

func (f *deliveryPair) deliver(t *testing.T, data []byte, row deliveryRow, want api.TransportRoute) {
	t.Helper()
	input := api.ContentInput{}
	switch row.mime {
	case "":
		source := filepath.Join(t.TempDir(), "item.bin")
		if err := os.WriteFile(source, data, 0600); err != nil {
			t.Fatal(err)
		}
		input.Files = []api.FileInput{{Name: "item.bin", Size: int64(len(data)), Source: localcontent.PathSource{Path: source}}}
	default:
		input.Representations = []api.RepresentationInput{{MIME: row.mime, Size: int64(len(data)), Reader: bytes.NewReader(data)}}
	}
	t.Logf("input_bytes=%d relay_limit=%d manual=%t expected_route=%q", len(data), row.relayLimit, row.manual, want)
	f.send(t, input, row, want)
	f.verify(t, data, row, want)
}

func matrixPayload(t *testing.T, mime string, size int) []byte {
	t.Helper()
	switch mime {
	case engine.MimeText:
		return bytes.Repeat([]byte("x"), size)
	case "":
		return nearbyPayload("route-matrix", size)
	}
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	rng := rand.NewChaCha8([32]byte{65})
	if _, err := rng.Read(img.Pix); err != nil {
		t.Fatal(err)
	}
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255
	}
	var data bytes.Buffer
	var err error
	if mime == engine.MimePNG {
		err = png.Encode(&data, img)
	} else {
		err = jpeg.Encode(&data, img, &jpeg.Options{Quality: 90})
	}
	if err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

type matrixTransport struct {
	*toggleTransport
	path  string
	probe *matrixProbe
}

func (tr matrixTransport) Path(net.Conn, bool) string { return tr.path }

// Only the transport's classification is controlled. The authenticated
// session, freshness check, Relay requests and receiver use the real drivers.
type matrixProbe struct {
	initial, result string
	calls           atomic.Int32
	left            atomic.Int64
}

func (tr matrixTransport) SendPathEvidence(net.Conn, bool) string {
	if p := tr.probe; p != nil {
		if p.calls.Load() != 0 && p.result != "timeout" {
			return p.result
		}
		return p.initial
	}
	return tr.path
}

func (tr matrixTransport) ProbePath(ctx context.Context, conn net.Conn, outgoing bool) string {
	p := tr.probe
	if p == nil {
		return tr.path
	}
	p.calls.Add(1)
	deadline, _ := ctx.Deadline()
	p.left.Store(int64(time.Until(deadline)))
	if p.result == "timeout" {
		<-ctx.Done()
		return rpc.LinkPathDirect // An answer after the deadline cannot win.
	}
	return p.result
}

func TestDeliveryStalePath(t *testing.T) {
	const (
		peer  = api.RouteP2P
		cloud = api.RouteRelay
	)
	for _, tc := range []struct {
		name, mime, initial, result, column string
		size                                int
		want                                api.TransportRoute
		probes                              int32
	}{
		{"text-recovers", engine.MimeText, "stale", "direct", "direct", 128, peer, 1},
		{"image-recovers", engine.MimePNG, "stale", "direct", "direct", 16, peer, 1},
		{"file-recovers", "", "stale", "direct", "direct", 10 << 10, peer, 1},
		{"derp-reply", engine.MimeText, "stale", "derp", "direct", 128, cloud, 1},
		{"unknown-reply", engine.MimeText, "stale", "unknown", "direct", 128, cloud, 1},
		{"peer-relay-reply", engine.MimeText, "stale", "peer_relay", "direct", 128, cloud, 1},
		{"timeout", engine.MimeText, "stale", "timeout", "direct", 128, cloud, 1},
		{"fresh", engine.MimeText, "direct", "derp", "direct", 128, peer, 0},
		{"known-derp", engine.MimeText, "derp", "direct", "derp-relay", 128, cloud, 0},
		{"unclassified", engine.MimeText, "unknown", "direct", "direct", 128, cloud, 0},
		{"no-cloud", engine.MimeText, "stale", "direct", "derp-only", 128, peer, 0},
		{"cloud-only", engine.MimeText, "stale", "direct", "direct", 128, cloud, 0},
		{"over-limit", engine.MimeText, "stale", "direct", "direct", 96 << 10, peer, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := deliveryRow{mime: tc.mime, size: tc.size, manual: tc.mime == "" || tc.name == "over-limit", relayLimit: 16 << 20}
			if tc.name == "over-limit" {
				row.relayLimit = 64 << 10
			}
			p := &matrixProbe{initial: tc.initial, result: tc.result}
			f := newDeliveryPair(t, tc.column, row, p)
			f.path = tc.initial
			if tc.initial == "stale" {
				f.path = rpc.LinkPathUnknown
				f.detail = "stale"
			}
			if tc.name == "cloud-only" {
				if err := updateRelayEngineSettings(t, f.sender, func(s *engine.Settings) {
					s.Sync.TransportPolicy = api.TransportPolicy{Enabled: true, Cloud: true}
				}); err != nil {
					t.Fatal(err)
				}
				f.path, f.detail = "", ""
			}
			f.deliver(t, matrixPayload(t, row.mime, row.size), row, tc.want)
			left := time.Duration(p.left.Load())
			t.Logf("path_probes=%d remaining=%s", p.calls.Load(), left)
			if p.calls.Load() != tc.probes || tc.probes != 0 && (left <= 0 || left > 100*time.Millisecond) {
				t.Fatalf("want %d probes within one 100 ms deadline", tc.probes)
			}
			if tc.name == "cloud-only" && f.peerBytes.Load() != 0 {
				t.Fatal("disabled peer received traffic")
			}
		})
	}
}

type deliveryPair struct {
	sender, receiver          *engine.Engine
	senderID, receiverID      string
	receiverNet               *toggleTransport
	approved                  bool
	peerBytes                 atomic.Int64
	path, inbox, logPath      string
	detail                    string
	relay                     *relayserver.Server
	creates, uploads, commits atomic.Int32
}

func newDeliveryPair(t *testing.T, column string, row deliveryRow, probe *matrixProbe) *deliveryPair {
	limit := row.relayLimit
	t.Helper()
	ctx := t.Context()
	f := &deliveryPair{path: rpc.LinkPathDirect, approved: column == "lan"}
	if column == "derp-relay" || column == "derp-only" {
		f.path = rpc.LinkPathDERP
	}
	f.relay = relayserver.New(relayserver.Config{MaxTransferBytes: limit})
	t.Cleanup(f.relay.Close)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && (strings.HasSuffix(r.URL.Path, "/transfers") || strings.HasSuffix(r.URL.Path, "/reserved-transfers")) {
			f.creates.Add(1)
		}
		// Mailbox sender registration is also a PUT. Count only object writes.
		if r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/_s3/") {
			f.uploads.Add(1)
		}
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/commit") {
			rec := httptest.NewRecorder()
			f.relay.ServeHTTP(rec, r)
			if rec.Code == http.StatusNoContent {
				f.commits.Add(1)
			}
			for k, v := range rec.Header() {
				w.Header()[k] = v
			}
			w.WriteHeader(rec.Code)
			_, _ = w.Write(rec.Body.Bytes())
			return
		}
		f.relay.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	log, err := os.CreateTemp(t.TempDir(), "sender")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = log.Close() })
	f.logPath = log.Name()
	peer := newToggleTransport()
	f.receiverNet = newToggleTransport()
	opts := engine.Options{Logger: slog.New(slog.NewJSONHandler(log, nil))}
	formats := []string{engine.MimeText, engine.MimePNG, engine.MimeJPEG}
	opts.HostCapabilities = api.HostCapabilities{ReadFiles: true, ReadFormats: formats, Observe: api.AbilityAvailable}
	f.sender = startRelayTestEngineWithPlugin(t, "Sender", ts.URL, true, limit, tailcat.NewOn(matrixTransport{peer, f.path, probe}), opts)
	opts = engine.Options{}
	f.inbox = configureNearbyInbox(t, &opts)
	opts.HostCapabilities = api.HostCapabilities{WriteFiles: true, WriteFormats: formats, Apply: api.AbilityAvailable}
	f.receiver = startRelayTestEngineWithPlugin(t, "Receiver", ts.URL, true, limit, tailcat.NewOn(matrixTransport{f.receiverNet, f.path, nil}), opts)
	if f.approved || row.networkLimit != 0 {
		if err := updateRelayEngineSettings(t, f.sender, func(s *engine.Settings) {
			// Explicit over-limit targets need a separate LAN grant. Outside the
			// LAN column the sender enables LAN but the peer has no such grant.
			s.Sync.LanDirect.Enabled = f.approved || row.manual
			if row.networkLimit != 0 {
				s.Sync.CrossNetworkFileMaxBytes = row.networkLimit
			}
		}); err != nil {
			t.Fatal(err)
		}
	}
	if f.approved {
		if err := updateRelayEngineSettings(t, f.receiver, func(s *engine.Settings) { s.Sync.LanDirect.Enabled = true }); err != nil {
			t.Fatal(err)
		}
	}
	f.senderID, f.receiverID = pairAndConnect(t, f.sender, f.receiver)
	waitFleetRoute(t, f.sender, f.receiverID, true, true)
	switch column {
	case "lan":
		pairPolicyLAN(t, f.sender, f.receiver, f.senderID, f.receiverID)
		waitPolicyBindings(t, f.sender, true, true)
	case "offline":
		peer.SetBlocked(true)
		f.receiverNet.SetBlocked(true)
		f.path = ""
	case "derp-only":
		if err := updateRelayEngineSettings(t, f.receiver, func(s *engine.Settings) { s.Sync.Relay.Enabled = false }); err != nil {
			t.Fatal(err)
		}
	}
	// Verify the snapshot even for cells that reject before route selection.
	waitUntil(t, 5*time.Second, "initial peer path and Relay eligibility", func() bool {
		devices, err := f.sender.ListDevices(ctx)
		if err != nil || len(devices) != 1 || devices[0].ID != f.receiverID {
			return false
		}
		for _, b := range devices[0].Bindings {
			if b.InstanceID == string(api.BackendTailcat) {
				return (b.Connection == api.Connected) == (f.path != "") && b.ConnectionPath == f.path &&
					b.RelayRouteReady == (column != "derp-only")
			}
		}
		return false
	})
	t.Logf("initial_path=%s relay_ready=%t lan_approved=%t", f.path, column != "derp-only", f.approved)
	peer.SetWriteHook(func(n int) { f.peerBytes.Add(int64(n)) })
	if page, err := f.receiver.ListHistory(ctx, api.ListHistoryRequest{Limit: 1}); err != nil || len(page.Items) != 0 {
		t.Fatal("receiver did not start empty")
	}
	return f
}

func (f *deliveryPair) send(t *testing.T, input api.ContentInput, row deliveryRow, want api.TransportRoute) {
	t.Helper()
	ctx := t.Context()
	lease, err := f.sender.ImportContent(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.sender.ReleaseContent(ctx, lease.LeaseID) }()
	var opID api.OperationID
	limited := row.networkLimit != 0
	if f.approved && !limited && row.mime != engine.MimeJPEG {
		defer holdPeerReplies(f.receiverNet)()
	}
	if row.manual {
		got, err := f.sender.CommitContent(ctx, api.CommitRequest{RequestID: "route-matrix", LeaseID: lease.LeaseID, DeviceIDs: []api.DeviceID{api.DeviceID(f.receiverID)}})
		if err != nil || got.HistoryID == "" {
			t.Fatalf("commit failed: %v", err)
		}
		if f.approved && row.mime == engine.MimeJPEG {
			var filtered, queued bool
			for _, b := range got.BackendResults {
				t.Logf("backend=%s disposition=%s", b.BackendID, b.Disposition)
				switch b.BackendID {
				case api.LANInstance:
					filtered = b.Disposition == api.BackendPolicyFiltered
				case api.BackendTailcat:
					queued = b.Disposition == api.BackendQueued
				}
			}
			if !filtered || !queued {
				t.Fatal("expected LAN to filter the original and Tailcat to queue it")
			}
		}
		if want == "" && !limited && got.OperationID == "" {
			if got.SyncDisposition != api.SyncFailed || got.SyncError == nil || got.SyncError.Code != api.CodeLimitExceeded {
				t.Fatalf("expected offline size refusal, got %s", got.SyncDisposition)
			}
			t.Log("rejection=limit_exceeded")
			return
		}
		if got.SyncDisposition != api.SyncQueued {
			t.Fatalf("expected a queued send, got %s", got.SyncDisposition)
		}
		opID = got.OperationID
	} else {
		if _, err := f.sender.ObserveClipboard(ctx, api.Observation{Epoch: "matrix", Sequence: 1, Mode: api.ObserveBaseline}); err != nil {
			t.Fatal(err)
		}
		got, err := f.sender.ObserveClipboard(ctx, api.Observation{Epoch: "matrix", Sequence: 2, Mode: api.ObserveChange, CopyID: "matrix", LeaseID: lease.LeaseID})
		if err != nil || got.HistoryID == "" {
			t.Fatalf("observation failed: %v", err)
		}
		if limited {
			if got.Disposition != api.DispDisabled || got.OperationID != "" || f.sender.FlushAudit(ctx) != nil {
				t.Fatalf("automatic dispatch: %s", got.Disposition)
			}
			page, err := f.sender.ListAuditTraces(ctx, api.AuditListQuery{HistoryID: string(got.HistoryID), ReasonCode: "large_file_auto_sync_blocked"})
			if err != nil || len(page.Traces) != 1 {
				t.Fatal("missing automatic file limit audit")
			}
			t.Log("rejection=large_file_auto_sync_blocked")
			return
		}
		if got.Disposition != api.DispSubmitted {
			t.Fatalf("observation disposition=%s", got.Disposition)
		}
		opID = got.OperationID
	}
	if opID == "" {
		t.Fatal("missing operation")
	}
	var op engine.Operation
	waitUntil(t, 20*time.Second, "terminal target", func() bool {
		op, err = f.sender.GetOperation(ctx, opID)
		return err == nil && op.Done()
	})
	if len(op.Targets) != 1 || op.Targets[0].TargetID != f.receiverID {
		t.Fatalf("unexpected targets=%d", len(op.Targets))
	}
	dst := op.Targets[0]
	t.Logf("state=%s route=%s receipt=%s", dst.State, dst.TransportRoute, dst.ReceiptStage)
	if want == "" {
		code := api.CodeLimitExceeded
		if limited {
			code = api.CodePermissionDenied
			if dst.TransportRoute != api.RouteLANDirect || dst.BackendID != api.LANInstance {
				t.Fatal("expected independent LAN authorization check")
			}
		}
		if op.Outcome != api.OutcomeFailed || dst.State != api.TargetFailed || dst.Error == nil || dst.Error.Code != code || dst.ReceiptStage != "" {
			t.Fatalf("expected %s without receipt, outcome=%s", code, op.Outcome)
		}
		t.Logf("rejection=%s", code)
		return
	}
	f.checkRoute(t, want)
	final, receipt := want, api.ReceiptStageRemoteReceived
	if want == api.RouteRelay {
		receipt = api.ReceiptStageRelayStored
		// One verified P2P chunk makes the result hybrid even if HTTP
		// finishes before an authenticated whole-delivery receipt arrives.
		if dst.TransportRoute == api.RouteHybrid && row.mime == "" && row.size == 10<<20 && f.path == rpc.LinkPathDERP {
			final = api.RouteHybrid
			if dst.ReceiptStage == api.ReceiptStageRemoteReceived {
				receipt = api.ReceiptStageRemoteReceived
			}
			if f.peerBytes.Load() == 0 || f.uploads.Load() == 0 {
				t.Fatal("hybrid completion requires both peer and Relay traffic")
			}
		}
		if receipt == api.ReceiptStageRelayStored && f.commits.Load() == 0 {
			t.Fatal("Relay storage requires a successful HTTP chunk commit")
		}
	}
	if op.Outcome != api.OutcomeSuccess || dst.State != api.TargetSent || dst.TransportRoute != final || dst.ReceiptStage != receipt {
		t.Fatalf("want %s with %s, outcome=%s", final, receipt, op.Outcome)
	}
}

func (f *deliveryPair) verify(t *testing.T, data []byte, row deliveryRow, want api.TransportRoute) {
	t.Helper()
	mime := row.mime
	ctx := t.Context()
	var count int
	if want != "" {
		count = 1
		var id api.HistoryID
		waitUntil(t, 20*time.Second, "receiver history and Relay cleanup", func() bool {
			page, err := f.receiver.ListHistory(ctx, api.ListHistoryRequest{Limit: 2})
			if err != nil || len(page.Items) != 1 || page.Items[0].Origin.DeviceID != api.DeviceID(f.senderID) {
				return false
			}
			id = page.Items[0].ID
			return f.relay.ActiveTransferCount() == 0 && f.relay.StoredObjectCount() == 0
		})
		lease, err := f.receiver.RetainHistoryContent(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.receiver.ReleaseContent(ctx, lease.LeaseID) }()
		if len(lease.Content.Parts) != 1 {
			t.Fatal("expected exactly one part")
		}
		part := lease.Content.Parts[0]
		if part.Size != int64(len(data)) || mime == "" && (part.Kind != api.PartFile || part.Name != "item.bin") ||
			mime != "" && (part.Kind != api.PartRepresentation || part.MIME != mime) {
			t.Fatal("receiver part differs from source")
		}
		body, err := f.receiver.ReadContent(ctx, lease.LeaseID, part.ID)
		if err != nil {
			t.Fatal(err)
		}
		h := sha256.New()
		n, err := io.Copy(h, body)
		_ = body.Close()
		digest := sha256.Sum256(data)
		if err != nil || n != int64(len(data)) || !bytes.Equal(h.Sum(nil), digest[:]) {
			t.Fatal("content bytes changed")
		}
		if row.networkLimit != 0 {
			saved, err := os.ReadFile(filepath.Join(f.inbox, "item.bin"))
			if err != nil || !bytes.Equal(saved, data) {
				t.Fatal("LAN inbox file missing or changed")
			}
		}
		t.Logf("receiver_bytes=%d sha256=%x", n, digest)
	}
	// Check from a fresh profile through a quiet window after completion.
	// The receiver is subscribed even when the peer stream is disconnected.
	for until := time.Now().Add(250 * time.Millisecond); ; {
		page, err := f.receiver.ListHistory(ctx, api.ListHistoryRequest{Limit: 2})
		if err != nil || len(page.Items) != count {
			t.Fatalf("history count=%d want=%d err=%v", len(page.Items), count, err)
		}
		if want == api.RouteRelay {
			if f.creates.Load() != 1 {
				t.Fatalf("Relay creates=%d want=1", f.creates.Load())
			}
		} else if f.creates.Load() != 0 || f.uploads.Load() != 0 {
			t.Fatalf("unexpected Relay traffic: creates=%d uploads=%d", f.creates.Load(), f.uploads.Load())
		}
		if !time.Now().Before(until) {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Logf("peer_writes_bytes=%d", f.peerBytes.Load())
	if want == api.RouteP2P && f.peerBytes.Load() == 0 {
		t.Fatal("no peer bytes on a P2P send")
	}
	if want == "" {
		if f.peerBytes.Load() != 0 {
			t.Fatal("unexpected peer writes after refusal")
		}
		entries, err := os.ReadDir(f.inbox)
		receipts, e := f.receiver.ListReceived(ctx)
		if err != nil || e != nil || len(entries) != 0 || len(receipts) != 0 {
			t.Fatal("unexpected file or receipt after refusal")
		}
	}
	t.Logf("receiver_history=%d relay_creates=%d uploads=%d commits=%d", count, f.creates.Load(), f.uploads.Load(), f.commits.Load())
}

func (f *deliveryPair) checkRoute(t *testing.T, want api.TransportRoute) {
	t.Helper()
	// The last receipt alone cannot distinguish Relay-first from a fallback.
	log, err := os.ReadFile(f.logPath)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, line := range bytes.Split(bytes.TrimSpace(log), []byte("\n")) {
		var rec struct {
			Msg, Stage, Reason string
			Route              api.TransportRoute
			Path               string `json:"initial_p2p_path"`
			Detail             string `json:"initial_p2p_detail"`
		}
		if err := json.Unmarshal(line, &rec); err != nil {
			t.Fatal(err)
		}
		if rec.Msg != "sync.peer_send" || rec.Stage != "route" {
			continue
		}
		t.Logf("selected=%s peer_path=%s reason=%s detail=%s", rec.Route, rec.Path, rec.Reason, rec.Detail)
		if found || rec.Route != want || (want != api.RouteLANDirect && (rec.Path != f.path || rec.Detail != f.detail)) {
			t.Fatal("unexpected initial route or path")
		}
		if want == api.RouteRelay && (f.path == rpc.LinkPathDERP || f.detail == "stale") && rec.Reason != "no_direct_session" {
			t.Fatal("expected Relay-first on the live indirect session")
		}
		found = true
	}
	if !found {
		t.Fatal("no initial route evidence")
	}
}
