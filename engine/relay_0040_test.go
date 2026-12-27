package engine_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/plugins/tailcat"
	"github.com/uniclipboard/unic/internal/relayserver"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// handoffProbeTestPlugin wraps tailcat.Plugin to inspect and control 0040
// P2P handoff probe behavior (slow/stalled P2P, missing CapRelayChunkAck,
// duplicate chunk acks, and chunk count bounds).
type handoffProbeTestPlugin struct {
	*tailcat.Plugin
	disableChunkAckCap atomic.Bool
	forceDuplicateAck  atomic.Bool
	probeWriteError    bool
	probeAttempted     func()
	priorReceipt       chan string
	fullOffer          bool
	delayedCommit      bool
	failRegistration   atomic.Bool
	probeDisconnected  chan struct{}
	probeAcks          chan plugin.RelayChunkAck
	bufferedStatus     string
	loseSessionOnWrite bool
	reconnecting       atomic.Bool
	failNextOffer      atomic.Bool
	chunkDelay         time.Duration
	offerCalls         atomic.Int32
	chunkCalls         atomic.Int32
}

func (p *handoffProbeTestPlugin) PeerHandoffCaps(peerID string) (connected, handoffCap, clipAckCap, chunkAckCap bool) {
	if p.reconnecting.Swap(false) {
		// Only the first capability check sees the session replacement.
		return false, false, false, false
	}
	connected, handoffCap, clipAckCap, chunkAckCap = p.Plugin.PeerHandoffCaps(peerID)
	if p.disableChunkAckCap.Load() {
		chunkAckCap = false
	}
	return connected, handoffCap, clipAckCap, chunkAckCap
}

func (p *handoffProbeTestPlugin) SendRelayHandoffOffer(ctx context.Context, peerID string, offer plugin.RelayHandoffOffer) (plugin.RelayHandoffAck, error) {
	p.offerCalls.Add(1)
	if p.failNextOffer.Swap(false) {
		return plugin.RelayHandoffAck{}, rpc.NewError(rpc.CodeUnavailable)
	}
	ack, err := p.Plugin.SendRelayHandoffOffer(ctx, peerID, offer)
	if p.fullOffer && err == nil && ack.Accept {
		// HTTP is blocked before its first commit. Report every requested
		// chunk as staged, independently of the actual clip receipt.
		ack.HaveBitmap, ack.WantP2PBitmap = ack.WantP2PBitmap, ack.HaveBitmap
		if p.delayedCommit {
			// Keep HTTP pending until the delayed receipt arrives so an HTTP
			// success cannot legitimately end the probe before the replay.
			time.AfterFunc(20*time.Millisecond, func() {
				p.priorReceipt <- wire.ClipAckReceived
				p.probeAttempted()
			})
		} else {
			p.probeAttempted()
		}
	}
	return ack, err
}

func (p *handoffProbeTestPlugin) SendRelayChunk(ctx context.Context, peerID, transferID string, index int, ciphertext []byte) error {
	attempt := p.chunkCalls.Add(1)
	if p.chunkDelay > 0 {
		t := time.NewTimer(p.chunkDelay)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		}
	}
	if attempt == 1 && p.probeAttempted != nil {
		defer p.probeAttempted()
	}
	err := p.Plugin.SendRelayChunk(ctx, peerID, transferID, index, ciphertext)
	if attempt == 1 && err == nil {
		// A transport failure can arrive after the peer received the bytes.
		if p.loseSessionOnWrite {
			p.reconnecting.Store(true)
			return rpc.NewError(rpc.CodeUnavailable)
		}
		if p.probeAcks != nil {
			p.probeAcks <- plugin.RelayChunkAck{TransferID: transferID, Index: index, Status: wire.RelayChunkAckProgress}
			p.probeAcks <- plugin.RelayChunkAck{TransferID: transferID, Index: index, Status: p.bufferedStatus}
			return rpc.NewError(rpc.CodeUnavailable)
		}
		if p.probeWriteError {
			return rpc.NewError(rpc.CodeUnavailable)
		}
		if p.probeDisconnected != nil {
			close(p.probeDisconnected)
		}
	}
	return err
}

func (p *handoffProbeTestPlugin) RegisterRelayClipAckWaiter(peerID, transferID string) (<-chan string, <-chan struct{}, func(), bool) {
	if p.fullOffer || p.failRegistration.Load() {
		return p.priorReceipt, nil, func() {}, true
	}
	return p.Plugin.RegisterRelayClipAckWaiter(peerID, transferID)
}

func (p *handoffProbeTestPlugin) RegisterRelayChunkAckWaiter(peerID, transferID string) (<-chan plugin.RelayChunkAck, <-chan struct{}, func(), bool) {
	if p.failRegistration.Swap(false) {
		p.priorReceipt <- wire.ClipAckDiscarded
		p.probeAttempted()
		return nil, nil, func() {}, false
	}
	if p.disableChunkAckCap.Load() {
		return nil, nil, func() {}, false
	}
	ch, done, cleanup, ok := p.Plugin.RegisterRelayChunkAckWaiter(peerID, transferID)
	if ok && p.probeAcks != nil {
		return p.probeAcks, done, cleanup, true
	}
	if ok && p.probeDisconnected != nil && p.chunkCalls.Load() == 0 {
		return nil, p.probeDisconnected, cleanup, true
	}
	if !ok || !p.forceDuplicateAck.Load() {
		return ch, done, cleanup, ok
	}
	out := make(chan plugin.RelayChunkAck, 16)
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case ack := <-ch:
				ack.Status = wire.RelayChunkAckDuplicate
				select {
				case out <- ack:
				case <-stop:
					return
				}
			case <-done:
				return
			case <-stop:
				return
			}
		}
	}()
	return out, done, func() {
		close(stop)
		cleanup()
	}, true
}

func verifySingleHistoryFileHash(t *testing.T, ctx context.Context, eng *engine.Engine, senderID string, wantHash [32]byte) {
	t.Helper()
	waitUntil(t, 5*time.Second, "receiver committed single history file with matching hash", func() bool {
		page, err := eng.ListHistory(ctx, engineapi.ListHistoryRequest{Limit: 10})
		if err != nil {
			return false
		}
		matches := 0
		for _, it := range page.Items {
			if it.Kind != engineapi.HistoryFiles || it.Origin.DeviceID != engineapi.DeviceID(senderID) {
				continue
			}
			matches++
			ret, rerr := eng.RetainHistoryContent(ctx, it.ID)
			if rerr != nil {
				return false
			}
			if len(ret.Content.Parts) == 0 {
				_ = eng.ReleaseContent(ctx, ret.LeaseID)
				return false
			}
			rc, oerr := eng.ReadContent(ctx, ret.LeaseID, ret.Content.Parts[0].ID)
			if oerr != nil {
				_ = eng.ReleaseContent(ctx, ret.LeaseID)
				return false
			}
			got, readErr := io.ReadAll(rc)
			_ = rc.Close()
			_ = eng.ReleaseContent(ctx, ret.LeaseID)
			if readErr != nil {
				return false
			}
			if sha256.Sum256(got) != wantHash {
				t.Fatalf("received file SHA-256 mismatch")
			}
		}
		if matches > 1 {
			t.Fatalf("duplicate history items committed: %d", matches)
		}
		return matches == 1
	})
}

func send8MiBRelayFile(ctx context.Context, t *testing.T, a *engine.Engine, bID, reqID, name string) (engineapi.OperationID, [32]byte) {
	t.Helper()
	payload := bytes.Repeat([]byte("0040-qualified-handoff-payload-012345678"), (8<<20)/40)
	wantHash := sha256.Sum256(payload)
	tmpFile := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(tmpFile, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	lease, err := a.ImportContent(ctx, engineapi.ContentInput{
		Files: []engineapi.FileInput{{Name: name, Size: int64(len(payload)), Source: &memFileSource{path: tmpFile, size: int64(len(payload))}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.CommitContent(ctx, engineapi.CommitRequest{
		RequestID: engineapi.RequestID(reqID),
		LeaseID:   lease.LeaseID,
		DeviceIDs: []engineapi.DeviceID{engineapi.DeviceID(bID)},
	})
	if err != nil || res.SyncDisposition != engineapi.SyncQueued {
		t.Fatalf("CommitContent: res=%+v err=%v", res, err)
	}
	return res.OperationID, wantHash
}

// TestHybridRelay0040SlowP2PProbeKeepsRelay verifies that when P2P connects
// mid-transfer but the single-chunk probe is slower than Relay, the sender
// keeps Relay running, caps probe work at 1 chunk, and commits once.
func TestHybridRelay0040SlowP2PProbeKeepsRelay(t *testing.T) {
	ctx := context.Background()
	srv := relayserver.New(relayserver.Config{MaxTransferBytes: 20 << 20})

	var httpPutChunks atomic.Int32
	chunk2Reached := make(chan struct{})
	var reachOnce sync.Once
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/_s3/") {
			if httpPutChunks.Add(1) >= 2 {
				reachOnce.Do(func() { close(chunk2Reached) })
			}
			// Small steady delay so Relay is clearly making healthy progress (~25ms/chunk).
			time.Sleep(25 * time.Millisecond)
		}
		srv.ServeHTTP(w, r)
	})
	ts := httptest.NewServer(handler)
	defer func() {
		srv.Close()
		ts.Close()
	}()

	trA, trB := newToggleTransport(), newToggleTransport()
	probePlugin := &handoffProbeTestPlugin{
		Plugin:     tailcat.NewOn(trA),
		chunkDelay: 450 * time.Millisecond, // Much slower than Relay's ~25ms/chunk.
	}
	a := startRelayTestEngineWithPlugin(t, "PhoneSlowP2P", ts.URL, true, 20<<20, probePlugin, engine.Options{})
	b := startRelayTestEngine(t, "MacSlowP2P", ts.URL, true, 20<<20, trB)
	aID, bID := pairAndConnect(t, a, b)

	waitUntil(t, 5*time.Second, "relay route ready", func() bool {
		ds, _ := a.ListDevices(ctx)
		for _, d := range ds {
			if d.ID == bID && len(d.Bindings) > 0 && d.Bindings[0].RelayRouteReady {
				return true
			}
		}
		return false
	})

	trA.SetBlocked(true)
	trB.SetBlocked(true)
	waitUntil(t, 5*time.Second, "p2p offline", func() bool {
		ds, _ := a.ListDevices(ctx)
		for _, d := range ds {
			if d.ID == bID && len(d.Bindings) > 0 && d.Bindings[0].Connection != engineapi.Connected {
				return true
			}
		}
		return false
	})

	opID, wantHash := send8MiBRelayFile(ctx, t, a, bID, "req-0040-slow-p2p", "slowp2p8m.bin")

	select {
	case <-chunk2Reached:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for HTTP upload to start")
	}

	// Restore slow P2P mid-transfer.
	trA.SetBlocked(false)
	trB.SetBlocked(false)
	_ = a.NotifyNetworkChanged(ctx)
	_ = b.NotifyNetworkChanged(ctx)

	waitUntil(t, 15*time.Second, "transfer completes via Relay despite slow P2P", func() bool {
		op, err := a.GetOperation(ctx, opID)
		if err != nil || !op.Done() || len(op.Targets) != 1 {
			return false
		}
		return op.Targets[0].State == engineapi.TargetSent &&
			op.Targets[0].ReceiptStage == engineapi.ReceiptStageRelayStored
	})

	if chunks := probePlugin.chunkCalls.Load(); chunks > 1 {
		t.Fatalf("expected bounded probe to send at most 1 P2P chunk, sent %d", chunks)
	}
	verifySingleHistoryFileHash(t, ctx, b, aID, wantHash)
}

// TestHybridRelay0040DuplicateProbeAckAbandonsProbe verifies that when Relay
// delivers the probed chunk first (relay_chunk_ack status="duplicate"), the
// sender abandons the probe and finishes over Relay with at most 1 probe chunk.
func TestHybridRelay0040DuplicateProbeAckAbandonsProbe(t *testing.T) {
	testInterruptedProbe(t, "duplicate")
}

func TestHybridRelay0040InterruptedProbeKeepsRelay(t *testing.T) {
	for _, fault := range []string{"disconnect", "write-error", "buffered-discard", "staged-only", "registration-discard", "full-staged", "full-replay"} {
		t.Run(fault, func(t *testing.T) { testInterruptedProbe(t, fault) })
	}
}

func testInterruptedProbe(t *testing.T, fault string) {
	t.Helper()
	ctx := context.Background()
	srv := relayserver.New(relayserver.Config{MaxTransferBytes: 20 << 20})

	chunk1Reached := make(chan struct{})
	probeAttempted := make(chan struct{})
	var reachOnce sync.Once
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/_s3/") {
			reachOnce.Do(func() { close(chunk1Reached) })
			// Keep the HTTP batch active until the first probe has run.
			select {
			case <-probeAttempted:
			case <-r.Context().Done():
				return
			case <-time.After(5 * time.Second):
				t.Error("P2P probe did not run during HTTP upload")
			}
		}
		srv.ServeHTTP(w, r)
	})
	ts := httptest.NewServer(handler)
	defer func() {
		srv.Close()
		ts.Close()
	}()

	trA, trB := newToggleTransport(), newToggleTransport()
	probePlugin := &handoffProbeTestPlugin{Plugin: tailcat.NewOn(trA), probeAttempted: sync.OnceFunc(func() { close(probeAttempted) })}
	// Make a repeated write visible even if the real peer responds immediately.
	probePlugin.forceDuplicateAck.Store(true)
	switch fault {
	case "full-staged", "full-replay":
		probePlugin.fullOffer = true
		probePlugin.delayedCommit = fault == "full-replay"
		probePlugin.priorReceipt = make(chan string, 1)
	case "registration-discard":
		probePlugin.priorReceipt = make(chan string, 1)
		probePlugin.failRegistration.Store(true)
	case "disconnect":
		probePlugin.probeDisconnected = make(chan struct{})
	case "write-error":
		probePlugin.probeWriteError = true
	case "buffered-discard", "staged-only":
		probePlugin.probeAcks = make(chan plugin.RelayChunkAck, 2)
		probePlugin.bufferedStatus = wire.RelayChunkAckDiscarded
		if fault == "staged-only" {
			// Older peers can report completed before admitting the file.
			probePlugin.bufferedStatus = wire.RelayChunkAckCompleted
		}
	}
	a := startRelayTestEngineWithPlugin(t, "PhoneDupProbe", ts.URL, true, 20<<20, probePlugin, engine.Options{})
	b := startRelayTestEngine(t, "MacDupProbe", ts.URL, true, 20<<20, trB)
	aID, bID := pairAndConnect(t, a, b)

	waitUntil(t, 5*time.Second, "relay route ready", func() bool {
		ds, _ := a.ListDevices(ctx)
		for _, d := range ds {
			if d.ID == bID && len(d.Bindings) > 0 && d.Bindings[0].RelayRouteReady {
				return true
			}
		}
		return false
	})

	trA.SetBlocked(true)
	trB.SetBlocked(true)
	waitUntil(t, 5*time.Second, "p2p offline", func() bool {
		ds, _ := a.ListDevices(ctx)
		for _, d := range ds {
			if d.ID == bID && len(d.Bindings) > 0 && d.Bindings[0].Connection != engineapi.Connected {
				return true
			}
		}
		return false
	})

	opID, wantHash := send8MiBRelayFile(ctx, t, a, bID, "req-0040-dup-probe", "dupprobe8m.bin")

	select {
	case <-chunk1Reached:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for HTTP upload")
	}

	trA.SetBlocked(false)
	trB.SetBlocked(false)
	_ = a.NotifyNetworkChanged(ctx)
	_ = b.NotifyNetworkChanged(ctx)

	waitUntil(t, 15*time.Second, "probe outcome", func() bool {
		op, err := a.GetOperation(ctx, opID)
		if err != nil || !op.Done() || len(op.Targets) != 1 {
			return false
		}
		if fault == "full-replay" {
			if op.Targets[0].ReceiptStage != engineapi.ReceiptStageRemoteReceived {
				t.Fatalf("missed replayed clip receipt: %s", op.Targets[0].ReceiptStage)
			}
			return true
		}
		if (fault == "staged-only" || fault == "full-staged") && op.Targets[0].ReceiptStage == engineapi.ReceiptStageRemoteReceived {
			t.Fatal("a chunk acknowledgement alone was reported as a receive commit")
		}
		if fault == "buffered-discard" || fault == "registration-discard" {
			if op.Targets[0].State != engineapi.TargetDiscarded || op.Targets[0].ReceiptStage != engineapi.ReceiptStageRemoteDiscarded {
				t.Fatalf("buffered discard lost: %s", op.Targets[0].ReceiptStage)
			}
			return true
		}
		return op.Targets[0].State == engineapi.TargetSent &&
			op.Targets[0].ReceiptStage == engineapi.ReceiptStageRelayStored
	})

	if probePlugin.fullOffer {
		if probePlugin.chunkCalls.Load() != 0 {
			t.Fatal("full bitmap must not trigger another P2P chunk")
		}
		if !probePlugin.delayedCommit {
			verifySingleHistoryFileHash(t, ctx, b, aID, wantHash)
		}
		return
	}
	if fault == "registration-discard" {
		if chunks := probePlugin.chunkCalls.Load(); chunks != 0 {
			t.Fatalf("sent %d chunks despite a queued discard before registration", chunks)
		}
		return
	}
	if chunks := probePlugin.chunkCalls.Load(); chunks != 1 {
		t.Fatalf("expected exactly 1 P2P probe chunk on %s, sent %d", fault, chunks)
	}
	if fault != "buffered-discard" {
		verifySingleHistoryFileHash(t, ctx, b, aID, wantHash)
	}
}

// TestHybridRelay0040PeerWithoutChunkAckCapKeepsRelay verifies that when a peer
// has CapRelayHandoff but lacks CapRelayChunkAck, P2P reconnection does not
// interrupt an active Relay transfer.
func TestHybridRelay0040PeerWithoutChunkAckCapKeepsRelay(t *testing.T) {
	ctx := context.Background()
	srv := relayserver.New(relayserver.Config{MaxTransferBytes: 20 << 20})

	chunk1Reached := make(chan struct{})
	var reachOnce sync.Once
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/_s3/") {
			reachOnce.Do(func() { close(chunk1Reached) })
			time.Sleep(35 * time.Millisecond)
		}
		srv.ServeHTTP(w, r)
	})
	ts := httptest.NewServer(handler)
	defer func() {
		srv.Close()
		ts.Close()
	}()

	trA, trB := newToggleTransport(), newToggleTransport()
	probePlugin := &handoffProbeTestPlugin{Plugin: tailcat.NewOn(trA)}
	probePlugin.disableChunkAckCap.Store(true)
	a := startRelayTestEngineWithPlugin(t, "PhoneNoCap", ts.URL, true, 20<<20, probePlugin, engine.Options{})
	b := startRelayTestEngine(t, "MacNoCap", ts.URL, true, 20<<20, trB)
	aID, bID := pairAndConnect(t, a, b)

	waitUntil(t, 5*time.Second, "relay route ready", func() bool {
		ds, _ := a.ListDevices(ctx)
		for _, d := range ds {
			if d.ID == bID && len(d.Bindings) > 0 && d.Bindings[0].RelayRouteReady {
				return true
			}
		}
		return false
	})

	trA.SetBlocked(true)
	trB.SetBlocked(true)
	waitUntil(t, 5*time.Second, "p2p offline", func() bool {
		ds, _ := a.ListDevices(ctx)
		for _, d := range ds {
			if d.ID == bID && len(d.Bindings) > 0 && d.Bindings[0].Connection != engineapi.Connected {
				return true
			}
		}
		return false
	})

	opID, wantHash := send8MiBRelayFile(ctx, t, a, bID, "req-0040-no-cap", "nocap8m.bin")

	select {
	case <-chunk1Reached:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for HTTP upload")
	}

	trA.SetBlocked(false)
	trB.SetBlocked(false)
	_ = a.NotifyNetworkChanged(ctx)
	_ = b.NotifyNetworkChanged(ctx)

	waitUntil(t, 15*time.Second, "transfer completes purely over Relay without chunk_ack cap", func() bool {
		op, err := a.GetOperation(ctx, opID)
		if err != nil || !op.Done() || len(op.Targets) != 1 {
			return false
		}
		tg := op.Targets[0]
		return tg.State == engineapi.TargetSent &&
			tg.TransportRoute == engineapi.RouteRelay &&
			tg.ReceiptStage == engineapi.ReceiptStageRelayStored
	})

	if offers := probePlugin.offerCalls.Load(); offers != 0 {
		t.Fatalf("expected 0 elective handoff offers without CapRelayChunkAck, got %d", offers)
	}
	if chunks := probePlugin.chunkCalls.Load(); chunks != 0 {
		t.Fatalf("expected 0 P2P chunks without CapRelayChunkAck, got %d", chunks)
	}
	verifySingleHistoryFileHash(t, ctx, b, aID, wantHash)
}

// TestHybridRelay0040TerminalRelayFailureRecoversViaP2P verifies that a terminal
// Relay failure can still recover over an authorized P2P session with
// CapRelayHandoff even without CapRelayChunkAck.
func TestHybridRelay0040TerminalRelayFailureRecoversViaP2P(t *testing.T) {
	testHybridRelay0040TerminalRelayFailure(t, false, false)
}

func TestHybridRelay0040TerminalRelayFailureKeepsP2PProbe(t *testing.T) {
	testHybridRelay0040TerminalRelayFailure(t, true, false)
}

func TestHybridRelay0040TerminalRelayFailureWaitsForReplacement(t *testing.T) {
	testHybridRelay0040TerminalRelayFailure(t, true, true)
}

func testHybridRelay0040TerminalRelayFailure(t *testing.T, activeProbe, replaceSession bool) {
	t.Helper()
	ctx := context.Background()
	srv := relayserver.New(relayserver.Config{MaxTransferBytes: 20 << 20})

	var httpPuts atomic.Int32
	failGate := make(chan struct{})
	timeoutReady := make(chan struct{})
	siblingReady := make(chan struct{})
	httpStopped := make(chan struct{})
	var siblingOnce, httpOnce sync.Once
	fail := sync.OnceFunc(func() { close(failGate) })
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/_s3/") {
			if count := httpPuts.Add(1); count >= 3 {
				if activeProbe {
					_, _ = io.Copy(io.Discard, r.Body)
				}
				if count == 3 {
					close(timeoutReady)
				}
				if activeProbe && count > 3 {
					siblingOnce.Do(func() { close(siblingReady) })
					<-r.Context().Done()
					httpOnce.Do(func() { close(httpStopped) })
					return
				}
				select {
				case <-failGate:
					http.Error(w, "simulated relay storage timeout", http.StatusGatewayTimeout)
				case <-r.Context().Done():
				}
				return
			}
		}
		srv.ServeHTTP(w, r)
	})
	ts := httptest.NewServer(handler)
	defer func() {
		fail()
		srv.Close()
		ts.Close()
	}()

	trA, trB := newToggleTransport(), newToggleTransport()
	probeWriting, releaseProbe := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(releaseProbe) })
	defer release()
	if activeProbe {
		var firstWrite atomic.Bool
		trA.SetWriteHook(func(n int) {
			if n >= 256<<10 && !firstWrite.Swap(true) {
				close(probeWriting)
				select {
				case <-releaseProbe:
				case <-time.After(4 * time.Second):
				}
			}
		})
	}
	probePlugin := &handoffProbeTestPlugin{Plugin: tailcat.NewOn(trA)}
	probePlugin.disableChunkAckCap.Store(!activeProbe)
	probePlugin.loseSessionOnWrite = replaceSession
	a := startRelayTestEngineWithPlugin(t, "PhoneRelayFail", ts.URL, true, 20<<20, probePlugin, engine.Options{})
	b := startRelayTestEngine(t, "MacRelayFail", ts.URL, true, 20<<20, trB)
	aID, bID := pairAndConnect(t, a, b)

	waitUntil(t, 5*time.Second, "relay route ready", func() bool {
		ds, _ := a.ListDevices(ctx)
		for _, d := range ds {
			if d.ID == bID && len(d.Bindings) > 0 && d.Bindings[0].RelayRouteReady {
				return true
			}
		}
		return false
	})

	trA.SetBlocked(true)
	trB.SetBlocked(true)
	waitUntil(t, 5*time.Second, "p2p offline", func() bool {
		ds, _ := a.ListDevices(ctx)
		for _, d := range ds {
			if d.ID == bID && len(d.Bindings) > 0 && d.Bindings[0].Connection != engineapi.Connected {
				return true
			}
		}
		return false
	})

	opID, wantHash := send8MiBRelayFile(ctx, t, a, bID, "req-0040-relay-fail", "relayfail8m.bin")

	// PUTs can finish reading their bodies out of order. Before reconnecting,
	// require both the request that will fail and a sibling to cancel.
	deadline := time.After(10 * time.Second)
	select {
	case <-timeoutReady:
	case <-deadline:
		t.Fatal("timed out waiting for the third PUT")
	}
	if activeProbe {
		select {
		case <-siblingReady:
		case <-deadline:
			t.Fatal("timed out waiting for an in-flight sibling PUT")
		}
	}

	// Restore one P2P session. A simultaneous dial can legitimately replace
	// the probe's session independently of the Relay timeout under test.
	trB.dialBlocked.Store(true)
	trA.SetBlocked(false)
	trB.SetBlocked(false)
	_ = a.NotifyNetworkChanged(ctx)
	waitUntil(t, 5*time.Second, "p2p reconnected", func() bool {
		conn, hCap, _, _ := probePlugin.PeerHandoffCaps(bID)
		return conn && hCap
	})
	var probedSessionDone <-chan struct{}
	if activeProbe {
		select {
		case <-probeWriting:
		case <-time.After(5 * time.Second):
			t.Fatal("the P2P probe did not start writing a chunk")
		}
		_, done, cleanup, ok := probePlugin.RegisterRelayClipAckWaiter(bID, "0123456789abcdef0123456789abcdef")
		if !ok {
			t.Fatal("could not observe the probe's authenticated session")
		}
		defer cleanup()
		probedSessionDone = done
	} else {
		probePlugin.failNextOffer.Store(true)
	}
	fail()
	if activeProbe {
		select {
		case <-httpStopped:
		case <-time.After(2 * time.Second):
			t.Fatal("Relay did not stop the sibling uploads after the timeout")
		}
		select {
		case <-probedSessionDone:
			t.Fatal("Relay timeout closed the active P2P session")
		case <-time.After(100 * time.Millisecond):
		}
		release()
	}

	waitUntil(t, 15*time.Second, "terminal Relay failure recovers via P2P", func() bool {
		op, err := a.GetOperation(ctx, opID)
		if err != nil || !op.Done() || len(op.Targets) != 1 {
			return false
		}
		tg := op.Targets[0]
		if replaceSession && tg.State != engineapi.TargetSent {
			t.Fatalf("recovery stopped before session replacement: %s", tg.State)
		}
		return tg.State == engineapi.TargetSent &&
			tg.TransportRoute == engineapi.RouteHybrid &&
			tg.ReceiptStage == engineapi.ReceiptStageRemoteReceived
	})

	if offers := probePlugin.offerCalls.Load(); !activeProbe && offers < 2 {
		t.Fatalf("expected recovery offer retry after initial unavailable error, got %d offer call(s)", offers)
	}
	verifySingleHistoryFileHash(t, ctx, b, aID, wantHash)
	if activeProbe {
		select {
		case <-probedSessionDone:
			t.Fatal("the probe session did not survive recovery")
		default:
		}
	}
}

// TestHybridRelay0040ReceiptBeforeRelayCleanup verifies that after Engine
// commits a hybrid receive, clip_ack(received) is queued and delivered to the
// sender BEFORE the Relay HTTP POST .../ack cleanup response returns (and also
// when cleanup times out).
func TestHybridRelay0040ReceiptBeforeRelayCleanup(t *testing.T) {
	ctx := context.Background()
	srv := relayserver.New(relayserver.Config{MaxTransferBytes: 20 << 20})

	var httpPutChunks atomic.Int32
	chunk2Gate := make(chan struct{})
	chunk2Reached := make(chan struct{})
	ackHold := make(chan struct{})
	ackStarted := make(chan struct{})
	var reachOnce, releaseChunkOnce, ackStartOnce, releaseAckOnce sync.Once
	releaseChunks := func() { releaseChunkOnce.Do(func() { close(chunk2Gate) }) }
	releaseAck := func() { releaseAckOnce.Do(func() { close(ackHold) }) }

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/_s3/") {
			if httpPutChunks.Add(1) >= 3 {
				reachOnce.Do(func() { close(chunk2Reached) })
				select {
				case <-chunk2Gate:
				case <-r.Context().Done():
					return
				}
			}
		}
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/ack") {
			ackStartOnce.Do(func() { close(ackStarted) })
			select {
			case <-ackHold:
			case <-r.Context().Done():
				return
			}
		}
		srv.ServeHTTP(w, r)
	})
	ts := httptest.NewServer(handler)
	defer func() {
		releaseChunks()
		releaseAck()
		srv.Close()
		ts.Close()
	}()

	trA, trB := newToggleTransport(), newToggleTransport()
	a := startRelayTestEngine(t, "PhoneAckOrder", ts.URL, true, 20<<20, trA)
	b := startRelayTestEngine(t, "MacAckOrder", ts.URL, true, 20<<20, trB)
	aID, bID := pairAndConnect(t, a, b)

	waitUntil(t, 5*time.Second, "relay route ready", func() bool {
		ds, _ := a.ListDevices(ctx)
		for _, d := range ds {
			if d.ID == bID && len(d.Bindings) > 0 && d.Bindings[0].RelayRouteReady {
				return true
			}
		}
		return false
	})

	trA.SetBlocked(true)
	trB.SetBlocked(true)
	waitUntil(t, 5*time.Second, "p2p offline", func() bool {
		ds, _ := a.ListDevices(ctx)
		for _, d := range ds {
			if d.ID == bID && len(d.Bindings) > 0 && d.Bindings[0].Connection != engineapi.Connected {
				return true
			}
		}
		return false
	})

	opID, wantHash := send8MiBRelayFile(ctx, t, a, bID, "req-0040-ack-order", "ackorder8m.bin")

	select {
	case <-chunk2Reached:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for HTTP upload to reach chunk 3")
	}

	// HTTP is held until handoff. Keep the single probe on one session:
	// a simultaneous reverse dial could replace it before its receipt.
	trB.dialBlocked.Store(true)
	trB.SetBlocked(false)
	trA.SetBlocked(false)
	_ = a.NotifyNetworkChanged(ctx)

	// Wait for Relay cleanup request to arrive and be HELD, AND assert sender
	// ALREADY receives clip_ack(received) while POST .../ack is still blocked!
	waitUntil(t, 15*time.Second, "sender receives remote_received while Relay cleanup HTTP is held", func() bool {
		op, err := a.GetOperation(ctx, opID)
		if err != nil || !op.Done() || len(op.Targets) != 1 {
			return false
		}
		tg := op.Targets[0]
		return tg.State == engineapi.TargetSent &&
			tg.TransportRoute == engineapi.RouteHybrid &&
			tg.ReceiptStage == engineapi.ReceiptStageRemoteReceived
	})

	select {
	case <-ackStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("expected receiver to attempt Relay POST .../ack cleanup after queuing clip_ack")
	}

	// Only now release the held HTTP cleanup response and verify cleanup completes.
	releaseAck()
	releaseChunks()
	verifySingleHistoryFileHash(t, ctx, b, aID, wantHash)
	waitUntil(t, 5*time.Second, "relay server cleaned transfer after ack released", func() bool {
		return srv.ActiveTransferCount() == 0
	})
}
